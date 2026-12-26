package wire

import (
	"net"
	"net/netip"
	"os"
	"sync"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
)

// Each link has its own transport so this endpoint only labels its peer.
var endpoint = netip.MustParseAddrPort("192.0.2.1:1")

type bind struct {
	read  <-chan []byte
	write chan []byte
	mu    sync.Mutex
	done  chan struct{}
}

func (*bind) BatchSize() int       { return 1 }
func (*bind) SetMark(uint32) error { return nil }
func (*bind) ParseEndpoint(s string) (conn.Endpoint, error) {
	addr, err := netip.ParseAddrPort(s)
	return &conn.StdNetEndpoint{AddrPort: addr}, err
}

func (b *bind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	done := make(chan struct{})
	b.done = done
	read := func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		select {
		case <-done:
			return 0, net.ErrClosed
		case packet := <-b.read:
			sizes[0] = copy(bufs[0], packet)
			eps[0] = &conn.StdNetEndpoint{AddrPort: endpoint}
			return 1, nil
		}
	}
	return []conn.ReceiveFunc{read}, port, nil
}

func (b *bind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done != nil {
		close(b.done)
		b.done = nil
	}
	return nil
}

func (b *bind) Send(bufs [][]byte, _ conn.Endpoint) error {
	for _, p := range bufs {
		enqueue(b.write, p)
	}
	return nil
}

type memoryTUN struct {
	read   <-chan []byte
	write  chan []byte
	events chan tun.Event
}

func (*memoryTUN) Name() (string, error)      { return "X-Net", nil }
func (*memoryTUN) File() *os.File             { return nil }
func (*memoryTUN) MTU() (int, error)          { return MTU, nil }
func (*memoryTUN) BatchSize() int             { return 1 }
func (t *memoryTUN) Events() <-chan tun.Event { return t.events }
func (t *memoryTUN) Close() error             { close(t.events); return nil }

func (t *memoryTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case <-t.events:
		return 0, os.ErrClosed
	case packet := <-t.read:
		sizes[0] = copy(bufs[0][offset:], packet)
		return 1, nil
	}
}
func (t *memoryTUN) Write(bufs [][]byte, offset int) (int, error) {
	for _, buf := range bufs {
		if p := buf[offset:]; ipv4(p) {
			enqueue(t.write, p)
		}
	}
	return len(bufs), nil
}
