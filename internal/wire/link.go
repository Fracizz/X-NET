// Package wire carries IPv4 packets between two WireGuard peers via an
// existing framed transport. It opens no UDP socket or operating-system TUN.
package wire

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

const MTU = 1280
const queueSize = 256

func Generate() (private, public [32]byte, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return private, public, err
	}
	return [32]byte(k.Bytes()), [32]byte(k.PublicKey().Bytes()), nil
}

func Public(private [32]byte) ([32]byte, error) {
	if private == [32]byte{} {
		return [32]byte{}, errors.New("wire: missing private key")
	}
	k, err := ecdh.X25519().NewPrivateKey(private[:])
	if err != nil {
		return [32]byte{}, err
	}
	return [32]byte(k.PublicKey().Bytes()), nil
}

type Link struct {
	peer             [32]byte
	device           *device.Device
	plain, encrypted chan []byte
	done             chan struct{}
	once             sync.Once
}

// New configures a single peer. Allowed prefixes select outbound destinations
// and authenticate inbound sources. Callers must authorize inbound destinations
// separately. Each callback runs serially on its own goroutine, may call Close,
// and borrows its packet until it returns. A send error stops the link.
func New(private, peer [32]byte, allowed []netip.Prefix, send func([]byte) error, receive func([]byte)) (*Link, error) {
	self, err := Public(private)
	if err != nil {
		return nil, err
	}
	if peer == [32]byte{} || peer == self || send == nil || receive == nil {
		return nil, errors.New("wire: invalid peer or callback")
	}
	var config strings.Builder
	fmt.Fprintf(&config, "private_key=%x\npublic_key=%x\nendpoint=%s\n", private, peer, endpoint)
	for _, p := range allowed {
		if !p.IsValid() || !p.Addr().Is4() || p != p.Masked() {
			return nil, errors.New("wire: expected masked IPv4 prefix")
		}
		fmt.Fprintf(&config, "allowed_ip=%s\n", p)
	}
	l := &Link{peer: peer,
		plain:     make(chan []byte, queueSize),
		encrypted: make(chan []byte, queueSize),
		done:      make(chan struct{}),
	}
	out := make(chan []byte, queueSize)
	in := make(chan []byte, queueSize)
	nic := &memoryTUN{read: l.plain, write: in, events: make(chan tun.Event)}
	relay := &bind{read: l.encrypted, write: out}
	l.device = device.NewDevice(nic, relay, device.NewLogger(device.LogLevelSilent, ""))
	if err = l.device.IpcSet(config.String()); err == nil {
		err = l.device.Up()
	}
	if err != nil {
		l.Close()
		return nil, err
	}
	// Keep callbacks off WireGuard workers. Device.Close waits for those
	// workers and must also be safe from inside a transport callback.
	go l.pump(out, send)
	go l.pump(in, func(p []byte) error { receive(p); return nil })
	return l, nil
}

func (l *Link) pump(q <-chan []byte, f func([]byte) error) {
	for {
		select {
		case <-l.done:
			return
		case packet := <-q:
			select {
			case <-l.done:
				return
			default:
			}
			if f(packet) != nil {
				l.Close()
				return
			}
		}
	}
}

// Close is idempotent and does not wait for application callbacks in progress.
func (l *Link) Close() {
	l.once.Do(func() { close(l.done); l.device.Close() })
}

// In copies one WireGuard datagram. Like UDP, all queues drop on overload.
func (l *Link) In(packet []byte) {
	if len(packet) >= device.MinMessageSize && len(packet) <= MTU+device.MessageTransportSize {
		l.submit(l.encrypted, packet)
	}
}

func (l *Link) Write(packet []byte) {
	if ipv4(packet) {
		l.submit(l.plain, packet)
	}
}

func ipv4(p []byte) bool {
	if len(p) < 20 || len(p) > MTU || p[0]>>4 != 4 {
		return false
	}
	h := int(p[0]&15) * 4
	return h >= 20 && h <= len(p) && int(binary.BigEndian.Uint16(p[2:4])) == len(p)
}

func (l *Link) submit(q chan []byte, p []byte) {
	select {
	case <-l.done:
		return
	default:
		enqueue(q, p)
	}
}

// Packet slices from wireguard-go are backed by pooled memory.
func enqueue(q chan []byte, p []byte) {
	select {
	case q <- bytes.Clone(p):
	default:
	}
}

// UpdateAllowed changes the existing peer in place, preserving its session.
func (l *Link) UpdateAllowed(allowed []netip.Prefix) error {
	var config strings.Builder
	fmt.Fprintf(&config, "public_key=%x\nupdate_only=true\nreplace_allowed_ips=true\n", l.peer)
	for _, p := range allowed {
		if !p.Addr().Is4() || p.Masked() != p {
			return errors.New("wire: expected masked IPv4 prefix")
		}
		fmt.Fprintf(&config, "allowed_ip=%s\n", p)
	}
	return l.device.IpcSet(config.String())
}
