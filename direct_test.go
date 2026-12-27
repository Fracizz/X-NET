package main

import (
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStunServer(t *testing.T) {
	if old, ok := os.LookupEnv("XNET_STUN"); ok {
		os.Unsetenv("XNET_STUN")
		t.Cleanup(func() { os.Setenv("XNET_STUN", old) })
	}
	for _, v := range []struct{ host, relay, server, problem string }{
		{"203.0.113.7:16004", "203.0.113.7", "203.0.113.7:16005", ""},
		// A Hub configured by name is known by the address it was reached at.
		{"hub.example.com:16004", "203.0.113.7", "203.0.113.7:16005", ""},
		{"hub.example.com:16004", "198.18.0.9", "", "代理"},
		{"198.18.0.9:16004", "198.18.0.9", "198.18.0.9:16005", ""},
		{"hub.example.com:16004", "2001:db8::1", "", "IPv6"},
		{"127.0.0.1:16004", "127.0.0.1", "", ""},
		{"hub.example.com:16004", "", "", ""},
	} {
		ip, _ := netip.ParseAddr(v.relay)
		server, problem := stunServer(v.host, ip)
		if server != v.server || (problem == "") != (v.problem == "") || !strings.Contains(problem, v.problem) {
			t.Errorf("%s via %s: %q %q", v.host, v.relay, server, problem)
		}
	}
	hub := netip.MustParseAddr("203.0.113.7")
	for value, want := range map[string]string{"": "", "off": "", "192.0.2.1:0": "", "192.0.2.1:3478": "192.0.2.1:3478", "stun.example.com:3478": "stun.example.com:3478"} {
		t.Setenv("XNET_STUN", value)
		if server, problem := stunServer("hub.example.com:16004", hub); server != want || (want == "") != (problem != "") {
			t.Errorf("XNET_STUN=%q: %q %q", value, server, problem)
		}
	}
}

// A relayed peer always carries a reason, an offline or direct one does not.
func TestPathReason(t *testing.T) {
	n := &meshNetwork{}
	p := &meshLink{last: time.Now()}
	n.relays = append(n.relays, nil)
	if path, reason := n.path(p); path != "relay" || !strings.Contains(reason, "仅使用中继") {
		t.Fatal(path, reason)
	}
	p.last = time.Time{}
	if path, reason := n.path(p); path != "offline" || reason != "" {
		t.Fatal(path, reason)
	}
	var d directPath
	if d.reason() == "" {
		t.Fatal("no initial reason")
	}
	d.fail("原因")
	if d.reason() != "原因" {
		t.Fatal(d.reason())
	}
}
