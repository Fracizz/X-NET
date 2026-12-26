package meshrelay

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"time"

	"golang.org/x/time/rate"
	"golang.zx2c4.com/wireguard/device"
)

const (
	maxDatagram      = 1280 + device.MessageTransportSize
	queueDepth       = 128
	handshakeTimeout = 7 * time.Second
	writeTimeout     = 5 * time.Second
	heartbeat        = 10 * time.Second
)

type key = [32]byte
type receiver = func(from key, data []byte)

type packet struct {
	key  key // destination in client->relay frames, source in relay->client frames
	data []byte
}

type queue chan packet

func (q queue) push(p packet) bool {
	select {
	case q <- p:
		return true
	default:
		return false
	}
}

// Check public WireGuard framing only. The relay has no tunnel keys and
// cannot verify authenticity or inspect the inner network packet.
func validPacket(data []byte) bool {
	if len(data) < device.MinMessageSize || len(data) > maxDatagram {
		return false
	}
	switch binary.LittleEndian.Uint32(data) {
	case device.MessageInitiationType:
		return len(data) == device.MessageInitiationSize
	case device.MessageResponseType:
		return len(data) == device.MessageResponseSize
	case device.MessageCookieReplyType:
		return len(data) == device.MessageCookieReplySize
	case device.MessageTransportType:
		return len(data) >= device.MessageTransportSize
	}
	return false
}

func writeFrame(c net.Conn, b []byte) bool {
	if c.SetWriteDeadline(time.Now().Add(writeTimeout)) != nil {
		return false
	}
	n, err := c.Write(b)
	return err == nil && n == len(b)
}

func writeLoop(ctx context.Context, c net.Conn, q queue, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var buf [2 + 32 + maxDatagram]byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !writeFrame(c, []byte{0, 0}) {
				return
			}
		case p := <-q:
			binary.BigEndian.PutUint16(buf[:], uint16(len(p.data)))
			copy(buf[2:34], p.key[:])
			copy(buf[34:], p.data)
			if !writeFrame(c, buf[:34+len(p.data)]) {
				return
			}
		}
	}
}

// A single allowance for all traffic from a sender, plus a separate
// allowance per destination so fan-in cannot starve the receiver.
type bandwidth struct {
	packets, bytes *rate.Limiter
}

func newBandwidth() bandwidth {
	return bandwidth{rate.NewLimiter(12000, 512), rate.NewLimiter(8<<20, 256<<10)}
}
func (b bandwidth) allow(size int) bool {
	return b.packets.Allow() && b.bytes.AllowN(time.Now(), size)
}

// One reader and one writer per connection. A zero length is a heartbeat.
// A stuck destination cannot block any other endpoint's packet reader.
func exchange(parent context.Context, c *tls.Conn, q queue, receive receiver, interval time.Duration) {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { c.NetConn().Close() })
	go func() {
		defer close(done)
		writeLoop(ctx, c, q, interval)
		c.NetConn().Close()
	}()
	defer func() {
		cancel()
		<-done
		stop()
	}()
	budget := newBandwidth()
	keepalives := rate.NewLimiter(4, 8)
	for ctx.Err() == nil {
		var n [2]byte
		if c.SetReadDeadline(time.Now().Add(3*interval+writeTimeout)) != nil {
			return
		}
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return
		}
		size := int(binary.BigEndian.Uint16(n[:]))
		if size == 0 {
			if !keepalives.Allow() {
				return
			}
			continue
		}
		if size < device.MinMessageSize || size > maxDatagram {
			return
		}
		var addr key
		if _, err := io.ReadFull(c, addr[:]); err != nil || addr == (key{}) {
			return
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(c, data); err != nil || !validPacket(data) {
			return
		}
		if budget.allow(size) && ctx.Err() == nil {
			receive(addr, data)
		}
	}
}
