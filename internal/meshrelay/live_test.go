package meshrelay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"flag"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"x-net/internal/wire"
)

// The live test is opt-in. Never put the relay credential into arguments,
// logs, errors or test names. Both peers are temporary in-memory endpoints.
func TestLiveRelay(t *testing.T) {
	path := os.Getenv("XNET_RELAY_TEST_FILE")
	if path == "" || flag.Lookup("test.run").Value.String() != "^TestLiveRelay$" {
		t.Skip("explicit relay test not enabled")
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 2048 {
		t.Fatal("expected a private relay code file (0600)")
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(strings.Fields(string(raw))) != 1 {
		t.Fatal("expected one relay code")
	}
	code := strings.TrimSpace(string(raw))
	if _, err = Validate(code); err != nil {
		t.Fatal("invalid relay code")
	}
	testPair(t, code)
}

func testPair(t *testing.T, code string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var private, public [2]key
	ips := [2]netip.Addr{netip.MustParseAddr("10.88.0.1"), netip.MustParseAddr("10.88.0.2")}
	var clients [2]*Client
	var links [2]atomic.Pointer[wire.Link]
	var recv [2]chan []byte
	for i := range 2 {
		var err error
		private[i], public[i], err = wire.Generate()
		if err != nil {
			t.Fatal("key generation failed")
		}
		recv[i] = make(chan []byte, 1)
	}
	for i := range 2 {
		clients[i] = Start(ctx, code, public[i], func(from key, data []byte) {
			if l := links[i].Load(); l != nil && from == public[1-i] {
				l.In(data)
			}
		})
		link, e := wire.New(private[i], public[1-i], []netip.Prefix{netip.PrefixFrom(ips[1-i], 32)}, func(data []byte) error {
			clients[i].Send(public[1-i], data)
			return nil
		}, func(data []byte) {
			select {
			case recv[i] <- slices.Clone(data):
			case <-ctx.Done():
			}
		})
		if e != nil {
			t.Fatal("WireGuard initialization failed")
		}
		links[i].Store(link)
		defer link.Close()
	}
	defer cancel()
	ready := time.Now().Add(15 * time.Second)
	for !clients[0].Online() || !clients[1].Online() {
		if time.Now().After(ready) {
			t.Fatal("relay admission failed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	send := func(i int) {
		b := make([]byte, wire.MTU)
		b[0], b[8], b[9] = 0x45, 64, 253
		binary.BigEndian.PutUint16(b[2:4], uint16(len(b)))
		copy(b[12:16], ips[i].AsSlice())
		copy(b[16:20], ips[1-i].AsSlice())
		rand.Read(b[20:])
		links[i].Load().Write(b)
		select {
		case got := <-recv[1-i]:
			if !bytes.Equal(got, b) {
				t.Fatal("WireGuard payload mismatch")
			}
		case <-time.After(12 * time.Second):
			t.Fatal("WireGuard relay timeout")
		case <-ctx.Done():
			t.Fatal("test timed out")
		}
	}
	send(0)
	send(1)
	start := time.Now()
	for i := range 3 {
		send(i % 2)
		send(1 - i%2)
	}
	t.Logf("relayed bidirectional 1280-byte WireGuard packets, mean RTT over three warm samples %s", (time.Since(start) / 3).Round(time.Microsecond))
}
