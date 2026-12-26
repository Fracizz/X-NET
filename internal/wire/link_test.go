package wire

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func keys(t *testing.T) ([32]byte, [32]byte) {
	t.Helper()
	priv, pub, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Public(priv)
	if err != nil || got != pub {
		t.Fatal("public key mismatch", err)
	}
	return priv, pub
}

func packet(src, dst string, size int) []byte {
	p := make([]byte, size)
	p[0] = 0x45
	p[8] = 64
	p[9] = 253
	binary.BigEndian.PutUint16(p[2:4], uint16(size))
	copy(p[12:16], netip.MustParseAddr(src).AsSlice())
	copy(p[16:20], netip.MustParseAddr(dst).AsSlice())
	copy(p[20:], "test traffic")
	return p
}

func expect(t *testing.T, q chan []byte, want []byte) {
	t.Helper()
	select {
	case got := <-q:
		if !bytes.Equal(got, want) {
			t.Fatalf("unexpected packet: %x", got[:20])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not receive packet")
	}
}

func TestRelay(t *testing.T) {
	aPriv, aPub := keys(t)
	bPriv, bPub := keys(t)
	atA, atB := make(chan []byte, 10), make(chan []byte, 10)
	var a, b *Link
	var err error
	ready := make(chan struct{})
	relay := func(dst **Link) func([]byte) error {
		return func(p []byte) error {
			<-ready
			if bytes.Contains(p, []byte("test traffic")) {
				t.Error("plaintext sent on relay")
			}
			(*dst).In(p)
			clear(p)
			return nil
		}
	}
	a, err = New(aPriv, bPub, []netip.Prefix{netip.MustParsePrefix("192.168.2.0/24")}, relay(&b), func(p []byte) { atA <- bytes.Clone(p) })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err = New(bPriv, aPub, []netip.Prefix{netip.MustParsePrefix("10.88.0.1/32")}, relay(&a), func(p []byte) { atB <- bytes.Clone(p) })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	close(ready)

	forward := packet("10.88.0.1", "192.168.2.77", MTU)
	first := bytes.Clone(forward)
	a.Write(first)
	clear(first)
	expect(t, atB, forward)
	back := packet("192.168.2.77", "10.88.0.1", 33)
	b.Write(back)
	expect(t, atA, back)

	// A cannot route the first packet. B must reject the second source.
	a.Write(packet("10.88.0.1", "192.168.3.12", 72))
	a.Write(packet("10.88.0.2", "192.168.2.77", 72))
	a.Write(packet("10.88.0.1", "192.168.2.77", MTU+1))
	a.Write(forward)
	expect(t, atB, forward)
}

func TestReentrantClose(t *testing.T) {
	priv, _ := keys(t)
	_, peer := keys(t)
	var l *Link
	var err error
	ready, closing, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	l, err = New(priv, peer, []netip.Prefix{netip.MustParsePrefix("10.88.0.2/32")}, func([]byte) error {
		<-ready
		close(closing)
		l.Close()
		close(done)
		return nil
	}, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	close(ready)
	p := packet("10.88.0.1", "10.88.0.2", 68)
	l.Write(p)
	select {
	case <-closing:
	case <-time.After(3 * time.Second):
		t.Fatal("no callback")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				l.In(p)
				l.Write(p)
				l.Close()
			}
		})
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("callback deadlock")
	}
	wg.Wait()
}

func TestBadConfiguration(t *testing.T) {
	priv, self := keys(t)
	_, peer := keys(t)
	send := func([]byte) error { return nil }
	receive := func([]byte) {}
	if _, err := New(priv, self, nil, send, receive); err == nil {
		t.Error("accepted self")
	}
	for _, invalid := range []netip.Prefix{{}, netip.MustParsePrefix("::1/128"), netip.MustParsePrefix("10.0.1.1/16")} {
		if _, err := New(priv, peer, []netip.Prefix{invalid}, send, receive); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
}
