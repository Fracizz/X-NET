package meshrelay

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"
)

type Client struct {
	ctx     context.Context
	self    key
	current atomic.Pointer[queue]
	remote  atomic.Pointer[netip.Addr]
	problem atomic.Pointer[string]
}

// Start returns immediately. Invalid credentials leave the client offline.
// Call Validate to show an actionable configuration error. receive is called
// serially on the read loop and must return promptly.
func Start(ctx context.Context, code string, self [32]byte, receive func(from [32]byte, data []byte)) *Client {
	c := &Client{ctx: ctx, self: self}
	cred, err := parse(code)
	if err == nil && self != (key{}) && receive != nil {
		go c.connect(cred, receive)
	}
	return c
}

func (c *Client) Online() bool {
	return c != nil && c.current.Load() != nil && c.ctx.Err() == nil
}

// Remote is the address this device last reached the relay at, which may be
// configured by name. It is invalid before the first connection.
func (c *Client) Remote() netip.Addr {
	if c != nil {
		if ip := c.remote.Load(); ip != nil {
			return *ip
		}
	}
	return netip.Addr{}
}

// Problem explains why the client is offline, empty if it is not known.
func (c *Client) Problem() string {
	if c != nil && !c.Online() {
		if s := c.problem.Load(); s != nil {
			return *s
		}
	}
	return ""
}

// Send copies data into the current session only. true means enqueued, not
// delivered. Datagrams are dropped during reconnect and on backpressure.
func (c *Client) Send(to [32]byte, data []byte) bool {
	if c == nil || to == (key{}) || to == c.self || !validPacket(data) {
		return false
	}
	q := c.current.Load()
	return q != nil && c.ctx.Err() == nil && q.push(packet{to, slices.Clone(data)})
}

func (c *Client) connect(cred credential, receive receiver) {
	delay := 300 * time.Millisecond
	for c.ctx.Err() == nil {
		start := time.Now()
		if err := c.session(cred, receive); err != nil && c.ctx.Err() == nil {
			text := err.Error()
			c.problem.Store(&text)
		}
		if time.Since(start) > 2*heartbeat {
			delay = 300 * time.Millisecond
		}
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(delay + rand.N(delay/2)):
		}
		delay = min(delay*2, 10*time.Second)
	}
}

func (c *Client) session(cred credential, receive receiver) error {
	dialCtx, cancel := context.WithTimeout(c.ctx, handshakeTimeout)
	defer cancel()
	d := tls.Dialer{Config: cred.clientTLS()}
	raw, err := d.DialContext(dialCtx, "tcp", cred.Host)
	if err != nil {
		return err
	}
	conn := raw.(*tls.Conn)
	defer conn.NetConn().Close()
	if addr, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
		ip := addr.AddrPort().Addr().Unmap()
		c.remote.Store(&ip)
	}
	stop := context.AfterFunc(c.ctx, func() { conn.NetConn().Close() })
	defer stop()
	var hello [64]byte
	copy(hello[:32], cred.Secret)
	copy(hello[32:], c.self[:])
	deadline, _ := dialCtx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err := conn.Write(hello[:]); err != nil {
		return err
	}
	var ack [1]byte
	if _, err := io.ReadFull(conn, ack[:]); err != nil || ack[0] != 1 {
		return errors.New("中继拒绝了本机，凭据可能已失效")
	}
	if c.ctx.Err() != nil {
		return c.ctx.Err()
	}
	cancel()
	q := make(queue, queueDepth)
	c.current.Store(&q)
	defer c.current.Store(nil)
	exchange(c.ctx, conn, q, receive, heartbeat)
	return errors.New("与中继的连接中断")
}
