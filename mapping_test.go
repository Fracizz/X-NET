package main

import (
	"net"
	"net/netip"
	"testing"

	"x-net/internal/relay"
)

func TestAliasGrants(t *testing.T) {
	p := netip.MustParsePrefix("192.168.252.0/24")
	alias := netip.MustParsePrefix("10.201.252.0/24")
	c := runConfig{invite: relay.Invite{Overlay: defaultOverlay}, shared: []Prefix{p}, accepted: []Prefix{p}}
	if c.checkGrants() == nil {
		t.Fatal("overlapping local and accepted subnet")
	}
	s := State{Shared: c.shared, Offered: c.accepted}
	if suggestions(s, defaultOverlay)[p.String()] != alias.String() {
		t.Fatal("missing suggested alias")
	}
	s.Candidates = []Candidate{{CIDR: alias}}
	if suggestions(s, defaultOverlay)[p.String()] == alias.String() {
		t.Fatal("suggestion shadows local route")
	}
	c.mappings = []Mapping{{p, alias}}
	if e := c.checkGrants(); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"8.8.8.0/24", "10.88.0.0/24", "10.222.0.0/16", "192.168.252.0/24", "10.111.2.1/24"} {
		c.mappings = []Mapping{{p, netip.MustParsePrefix(bad)}}
		if c.checkGrants() == nil {
			t.Fatalf("accepted invalid mapped grant %s", bad)
		}
	}
	c.mappings = []Mapping{{alias, p}}
	if c.checkGrants() == nil {
		t.Fatal("unrelated alias")
	}
}
func TestProbeScope(t *testing.T) {
	d := newDesk()
	d.state.Offered = []Prefix{netip.MustParsePrefix("192.168.252.0/24")}
	for _, args := range [][]string{{"probe", "192.168.252.17", "80"}, {"probe", "127.0.0.1", "80"}, {"probe", "host", "443"}, {"probe", "10.0.0.1", "65536"}, {"probe", "10.0.0.1", "0"}, {"probe", "10.0.0.1"}} {
		if _, err := d.run(args); err == nil {
			t.Fatalf("probe outside a grant: %v", args)
		}
	}
}
func TestDirectRoutePolicy(t *testing.T) {
	ignore := []Prefix{defaultOverlay, netip.MustParsePrefix("10.201.252.0/24")}
	for _, addr := range []string{"127.0.0.1", "224.0.0.1", "::1", "169.254.1.1", "10.88.0.2", "10.201.252.17"} {
		if allowedDirect(net.ParseIP(addr), ignore) {
			t.Fatalf("invalid direct candidate %q", addr)
		}
	}
	if !allowedDirect(net.ParseIP("192.168.10.25"), ignore) {
		t.Fatal("missing real interface")
	}
}
