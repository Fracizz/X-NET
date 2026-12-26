package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"x-net/internal/relay"
)

func TestSubnetSafety(t *testing.T) {
	for _, value := range []string{"0.0.0.0/0", "10.0.0.0/7", "10.0.0.0/8", "172.16.0.0/11", "192.168.2.1/24", "192.168.0.0/15", "8.8.8.8/32", "10.88.0.1/32", "fc00::/8"} {
		if valid(netip.MustParsePrefix(value), defaultOverlay) {
			t.Fatal(value)
		}
	}
	for _, value := range []string{"10.1.0.0/16", "192.168.1.0/24", "172.16.0.1/32"} {
		if !valid(netip.MustParsePrefix(value), defaultOverlay) {
			t.Fatal(value)
		}
	}
}
func TestPair(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	defer srv.Close()
	h, err := relay.Load(filepath.Join(t.TempDir(), "hub.json"), srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.TLS = h.TLS
	srv.StartTLS()
	a, b := newDesk(), newDesk()
	a.open, b.open = nil, nil
	run := func(d *Desk, args ...string) {
		t.Helper()
		if _, e := d.run(args); e != nil {
			t.Fatal(e)
		}
	}
	defer run(a, "disconnect")
	defer run(b, "disconnect")
	wait := func(d *Desk, phase string, n int) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); {
			s := d.Status()
			if s.Phase == phase && len(s.Offered) == n {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("waiting for %s, got %+v", phase, d.Status())
	}
	run(a, "join", "甲", h.Codes[0].String())
	wait(a, "waiting", 0)
	run(b, "join", "乙", h.Codes[1].String())
	wait(a, "online", 0)
	wait(b, "online", 0)
	if _, err := a.run([]string{"accept", "10.2.0.0/24"}); err == nil {
		t.Fatal("unadvertised route")
	}
	run(a, "share", "10.2.0.0/24")
	wait(b, "online", 1)
	run(b, "share", "192.168.31.0/24")
	wait(a, "online", 1)
	wait(b, "online", 1)
	if _, err := b.run([]string{"share", "192.168.31.1/32"}); err == nil {
		t.Fatal("overlap")
	}
	out, _ := json.Marshal(a.Status())
	if strings.Contains(string(out), h.Codes[0].Token) {
		t.Fatal("secret in status")
	}
	run(b, "unshare", "192.168.31.0/24")
	wait(a, "online", 0)
	run(b, "disconnect")
	wait(a, "waiting", 0)
	if b.Status().Phase != "idle" || len(b.Status().Shared) != 0 {
		t.Fatal("stale grants")
	}
}
