package relay_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"x-net/internal/relay"
	"x-net/internal/wire"
)

// TestLiveHub is only for a dedicated, idle test deployment. Deliberately
// require both a private file and an explicit test selection. Never print
// remote data, credentials, underlying errors, or command line secrets.
//
// XNET_TEST_ADMIN_FILE=/private/admin.txt go test -count=1 -v -run '^TestLiveHub$' ./internal/relay
func TestLiveHub(t *testing.T) {
	path := os.Getenv("XNET_TEST_ADMIN_FILE")
	if path == "" {
		t.Skip("live Hub test not enabled")
	}
	switch flag.Lookup("test.run").Value.String() {
	case "TestLiveHub", "^TestLiveHub$":
	default:
		t.Skip("select only TestLiveHub to enable deployment testing")
	}
	f, err := os.Lstat(path)
	if err != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0077 != 0 || f.Size() > 4096 {
		t.Fatal("expected a private regular administrator code file (0600)")
	}
	data, err := os.ReadFile(path)
	if err != nil || len(strings.Fields(string(data))) != 1 {
		t.Fatal("expected exactly one administrator code")
	}
	code := strings.TrimSpace(string(data))
	// Keep both data sessions on the exact endpoint explicitly selected
	// in the local file, even if the server advertises another address.
	var target struct{ Host, Pin string }
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(code, "xna1."))
	if err != nil || json.Unmarshal(raw, &target) != nil {
		t.Fatal("invalid administrator code")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	manage := func(action string) relay.Management {
		t.Helper()
		result, err := relay.Manage(ctx, code, action)
		if err != nil {
			t.Fatalf("administrative %s failed", action)
		}
		return result
	}
	idle := func() relay.Management {
		t.Helper()
		status := manage("status")
		for _, slot := range status.Slots {
			if slot.Online {
				t.Fatal("test Hub occupied, refusing to connect")
			}
		}
		return status
	}
	status := idle()
	var invites [2]relay.Invite
	for i, action := range []string{"invite-a", "invite-b"} {
		invite, err := relay.Parse(manage(action).Invite)
		if err != nil || invite.Host != status.Host || invite.Host != target.Host || invite.Pin != target.Pin || invite.Slot != i || invite.Overlay.String() != status.Overlay ||
			invite.Address().String() != status.Slots[i].Address {
			t.Fatal("invitation and status do not match")
		}
		invites[i] = invite
	}
	if invites[0].Token == invites[1].Token {
		t.Fatal("inconsistent pair of invitations")
	}
	for round := 1; round <= 2; round++ {
		idle()
		exerciseLivePair(t, ctx, invites, func() relay.Management { return manage("status") }, round)
		deadline := time.Now().Add(8 * time.Second)
		for {
			s := manage("status").Slots
			if !s[0].Online && !s[1].Online {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("slots not released after disconnect")
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Logf("round %d: both slots offline", round)
	}
}

// Probe two fresh WireGuard endpoints entirely in memory. No OS adapter,
// system routes, LAN targets or shared networks are involved.
func exerciseLivePair(t *testing.T, parent context.Context, invites [2]relay.Invite, status func() relay.Management, round int) {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	var sessions [2]relay.Session
	var keys [2][32]byte
	var hello [2]relay.Hello
	var links [2]*wire.Link
	var received [2]chan []byte
	defer func() {
		cancel()
		wg.Wait()
		for _, l := range links {
			if l != nil {
				l.Close()
			}
		}
	}()
	for i, invite := range invites {
		var err error
		hello[i].Name = []string{"X-Net Test A", "X-Net Test B"}[i]
		hello[i].Direct = true
		keys[i], hello[i].Key, err = wire.Generate()
		if err != nil {
			t.Fatal("ephemeral key generation failed")
		}
		sessions[i], err = relay.Dial(ctx, invite, hello[i])
		if err != nil {
			t.Fatalf("slot %d connection failed", i)
		}
		if typ, msg, err := sessions[i].Read(); err != nil || typ != websocket.TextMessage || string(msg) != "ok" {
			t.Fatalf("slot %d rejected, stopping", i)
		}
	}
	for i, s := range sessions {
		typ, msg, err := s.Read()
		var peer relay.Hello
		if err != nil || typ != websocket.TextMessage || json.Unmarshal(msg, &peer) != nil ||
			!peer.Direct || peer.Name != hello[1-i].Name || peer.Key != hello[1-i].Key || len(peer.Shared) != 0 {
			t.Fatal("unexpected peer, stopping")
		}
		allowed := []netip.Prefix{netip.PrefixFrom(invites[i].PeerAddress(), 32)}
		received[i] = make(chan []byte, 1)
		links[i], err = wire.New(keys[i], peer.Key, allowed, s.Send, func(p []byte) {
			select {
			case received[i] <- bytes.Clone(p):
			case <-ctx.Done():
			}
		})
		if err != nil {
			t.Fatal("WireGuard startup failed")
		}
		wg.Go(func() {
			for {
				typ, p, err := s.Read()
				if err != nil {
					cancel()
					return
				}
				if typ == websocket.BinaryMessage {
					links[i].In(p)
				} else if string(p) != "pong" {
					cancel()
					return
				}
			}
		})
	}
	snapshot := func() [2]relay.SlotStatus {
		t.Helper()
		slots := status().Slots
		for i, s := range slots {
			if !s.Online || s.Name != hello[i].Name || s.Address != invites[i].Address().String() ||
				s.Since <= 0 || s.VirtualIP || len(s.Shared) > 0 {
				t.Fatalf("slot %d metadata mismatch", i)
			}
		}
		return slots
	}
	before := snapshot()
	exchange := func(from int) {
		t.Helper()
		nonce := make([]byte, 1024)
		rand.Read(nonce)
		dst := netip.AddrPortFrom(invites[from].PeerAddress(), 24001)
		request := datagram(invites[from].Address(), dst, nonce)
		links[from].Write(request)
		select {
		case got := <-received[1-from]:
			if !bytes.Equal(got, request) {
				t.Fatal("decrypted datagram mismatch")
			}
		case <-ctx.Done():
			t.Fatal("session ended early")
		case <-time.After(12 * time.Second):
			t.Fatal("encrypted datagram timeout")
		}
	}
	// Exclude the handshake from steady-state timings. Verify counters
	// increase again after warmup on both the sending and receiving side.
	for i := range 2 {
		exchange(i)
		exchange(1 - i)
	}
	warm := snapshot()
	for from := range 2 {
		start := time.Now()
		for range 3 {
			exchange(from)
			exchange(1 - from)
		}
		t.Logf("round %d: slot %d, mean encrypted RTT (3 samples) %s", round, from, (time.Since(start) / 3).Round(time.Microsecond))
	}
	after := snapshot()
	for i, s := range after {
		if warm[i].TxBytes <= before[i].TxBytes || warm[i].RxBytes <= before[i].RxBytes ||
			s.TxBytes <= warm[i].TxBytes || s.RxBytes <= warm[i].RxBytes || s.TxBytes != after[1-i].RxBytes {
			t.Fatalf("slot %d traffic counters inconsistent", i)
		}
		t.Logf("round %d: slot %d transmitted %d, received %d bytes", round, i, s.TxBytes, s.RxBytes)
	}
}
