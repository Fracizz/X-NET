package meshrelay

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.json")
	const host = "relay.example.org:16006"
	var workers sync.WaitGroup
	codes := make(chan string, 4)
	for range 4 {
		workers.Go(func() {
			id, e := loadIdentity(path)
			if e != nil {
				t.Error(e)
				return
			}
			codes <- id.code(host)
		})
	}
	workers.Wait()
	close(codes)
	first := <-codes
	for c := range codes {
		if c != first {
			t.Fatal("identity changed")
		}
	}
	if actual, e := Validate(first); e != nil || actual != host {
		t.Fatal("parse relay code")
	}
	for _, input := range []string{"", first[:len(first)-3], "xn1." + first[len(prefix):], "xna1." + first[len(prefix):]} {
		if _, e := Validate(input); e == nil {
			t.Error("accepted invalid code")
		}
	}
	for _, input := range []string{"", "host", "user@host:1", "h:65536", ":1", "h:0", "[::]:1", "h bad:1", "host/path:2", "a..b:80"} {
		if validHost(input) {
			t.Errorf("accepted invalid host %q", input)
		}
	}
	if e := os.WriteFile(path, []byte("invalid"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := loadIdentity(path); e == nil {
		t.Fatal("identity was silently replaced")
	}
}

func startServer(t *testing.T, addr string, id identity) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, id) }()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("server cancellation stalled")
		}
	})
	t.Cleanup(stop)
	return ln.Addr().String(), stop
}

func newServer(t *testing.T) (identity, credential, func()) {
	t.Helper()
	id, err := newIdentity()
	if err != nil {
		t.Fatal(err)
	}
	addr, stop := startServer(t, "127.0.0.1:0", id)
	c, err := parse(id.code(addr))
	if err != nil {
		t.Fatal(err)
	}
	return id, c, stop
}

func TestWireGuardRoundTrip(t *testing.T) {
	id, c, _ := newServer(t)
	testPair(t, id.code(c.Host))
}

func login(t *testing.T, cred credential, self key, accept bool) *tls.Conn {
	t.Helper()
	d := &net.Dialer{Timeout: time.Second}
	c, err := tls.DialWithDialer(d, "tcp", cred.Host, cred.clientTLS())
	if err != nil {
		t.Fatal("handshake failed")
	}
	t.Cleanup(func() { c.NetConn().Close() })
	c.SetDeadline(time.Now().Add(2 * time.Second))
	if _, e := c.Write(append(cred.Secret, self[:]...)); e != nil {
		t.Fatal(e)
	}
	var ack [1]byte
	_, e := io.ReadFull(c, ack[:])
	if accept && (e != nil || ack[0] != 1) || !accept && e == nil {
		t.Fatal("unexpected server admission")
	}
	return c
}

func TestAdmissionAndFrames(t *testing.T) {
	_, cred, _ := newServer(t)
	badPin := cred
	badPin.Pin = make([]byte, 32)
	d := tls.Dialer{Config: badPin.clientTLS()}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if c, e := d.DialContext(ctx, "tcp", cred.Host); e == nil {
		c.Close()
		t.Fatal("accepted wrong certificate")
	} else if ctx.Err() != nil {
		t.Fatal("pin verification timed out")
	}
	badAuth := cred
	badAuth.Secret = make([]byte, 32)
	login(t, badAuth, key{1}, false)
	login(t, cred, key{}, false)
	login(t, cred, key{1}, true)
	login(t, cred, key{1}, false)
	for _, frame := range [][]byte{{0, 1}, {0xff, 0xff}, append([]byte{0, 32}, make([]byte, 64)...)} {
		c := login(t, cred, key{2, frame[1]}, true)
		if _, err := c.Write(frame); err != nil {
			t.Fatal(err)
		}
		if _, e := c.Read(make([]byte, 2)); e == nil {
			t.Fatal("invalid frame accepted")
		} else if ne, ok := e.(net.Error); ok && ne.Timeout() {
			t.Fatal("invalid frame did not close connection")
		}
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("state transition timed out")
		}
		time.Sleep(time.Millisecond * 5)
	}
}

func TestRoutingReconnectAndClose(t *testing.T) {
	id, cred, stop := newServer(t)
	code := id.code(cred.Host)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var clients [3]*Client
	var input [3]queue
	for i := range clients {
		input[i] = make(queue, 32)
		clients[i] = Start(ctx, code, key{byte(i + 1)}, func(k key, b []byte) { input[i].push(packet{k, b}) })
	}
	ready := func() bool { return clients[0].Online() && clients[1].Online() && clients[2].Online() }
	waitFor(t, ready)
	if ip := clients[0].Remote(); !ip.IsLoopback() || clients[0].Problem() != "" {
		t.Fatal(ip, clients[0].Problem())
	}
	send := func() {
		t.Helper()
		var wg sync.WaitGroup
		for _, i := range []int{0, 2} {
			wg.Go(func() {
				b := make([]byte, 32)
				b[0], b[4] = 4, byte(i+1)
				if !clients[i].Send(key{2}, b) {
					t.Error("enqueue failed")
				}
				clear(b)
			})
		}
		wg.Wait()
		got := make(map[key]bool)
		for range 2 {
			select {
			case p := <-input[1]:
				if p.data[4] != p.key[0] {
					t.Error("payload or sender changed")
				}
				got[p.key] = true
			case <-time.After(2 * time.Second):
				t.Fatal("missing packet")
			}
		}
		if !got[key{1}] || !got[key{3}] || len(input[0]) != 0 || len(input[2]) != 0 {
			t.Fatal("wrong recipient")
		}
	}
	send()
	stop()
	waitFor(t, func() bool { return !clients[0].Online() && !clients[1].Online() && !clients[2].Online() })
	waitFor(t, func() bool { return clients[0].Problem() != "" })
	startServer(t, cred.Host, id)
	waitFor(t, ready)
	send()
	cancel()
	waitFor(t, func() bool {
		return clients[0].current.Load() == nil && clients[1].current.Load() == nil && clients[2].current.Load() == nil
	})
	replacement := Start(t.Context(), code, key{1}, func(key, []byte) {})
	waitFor(t, replacement.Online)
}

func TestBackpressure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q := make(queue, 1)
	c := &Client{ctx: ctx, self: key{1}}
	good := make([]byte, 32)
	good[0] = 4
	if c.Send(key{2}, good) {
		t.Fatal("queued offline")
	}
	c.current.Store(&q)
	if c.Send(key{}, good) || c.Send(c.self, good) || c.Send(key{2}, nil) || c.Send(key{2}, make([]byte, maxDatagram+1)) || c.Send(key{2}, make([]byte, 32)) {
		t.Fatal("bad packet queued")
	}
	if !c.Send(key{2}, good) || c.Send(key{2}, good) {
		t.Fatal("queue not bounded")
	}
	<-q
	cancel()
	if c.Send(key{2}, good) || c.Online() {
		t.Fatal("used canceled transport")
	}
}

func TestHeartbeat(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	local, remote := net.Pipe()
	defer remote.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer local.Close()
		writeLoop(parent, local, make(queue), time.Millisecond)
	}()
	remote.SetReadDeadline(time.Now().Add(time.Second))
	var heartbeat [4]byte
	if _, err := io.ReadFull(remote, heartbeat[:]); err != nil || heartbeat != ([4]byte{}) {
		t.Fatal("missing heartbeat")
	}
	cancel()
	remote.Close()
	<-done
}

func TestBudget(t *testing.T) {
	b := newBandwidth()
	if !b.allow(maxDatagram) || b.allow(1<<20) {
		t.Fatal("byte budget not enforced")
	}
	b.packets.SetBurst(0)
	if b.allow(32) {
		t.Fatal("packet budget not enforced")
	}
}
