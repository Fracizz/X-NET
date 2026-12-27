package main

import (
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestSubnetSafety(t *testing.T) {
	for _, value := range []string{"0.0.0.0/0", "10.0.0.0/7", "10.0.0.0/8", "172.16.0.0/11", "192.168.2.1/24", "192.168.0.0/15", "8.8.8.8/32", "10.89.0.1/32", "fc00::/8"} {
		if valid(netip.MustParsePrefix(value), meshOverlay) {
			t.Fatal(value)
		}
	}
	for _, value := range []string{"10.1.0.0/16", "192.168.1.0/24", "172.16.0.1/32"} {
		if !valid(netip.MustParsePrefix(value), meshOverlay) {
			t.Fatal(value)
		}
	}
}

func TestDirectRoutePolicy(t *testing.T) {
	ignore := []Prefix{meshOverlay, netip.MustParsePrefix("10.201.252.0/24")}
	for _, addr := range []string{"127.0.0.1", "224.0.0.1", "::1", "169.254.1.1", "10.89.0.2", "10.201.252.17"} {
		if allowedDirect(net.ParseIP(addr), ignore) {
			t.Fatalf("invalid direct candidate %q", addr)
		}
	}
	if !allowedDirect(net.ParseIP("192.168.10.25"), ignore) {
		t.Fatal("missing real interface")
	}
}

// A mapping may only name another valid range of the same size, and it is
// checked like any other local destination.
func TestMappingValidation(t *testing.T) {
	lan, alias := netip.MustParsePrefix("192.168.252.0/24"), "10.201.252.0/24"
	c := testMeshConfig(t, 1)
	for n := 2; n <= 3; n++ {
		if err := c.edit([]string{"add", testMeshCard(t, testMeshConfig(t, n))}); err != nil {
			t.Fatal(err)
		}
	}
	try := func(commands ...[]string) error {
		next := c
		next.Peers = slices.Clone(c.Peers)
		for _, cmd := range commands {
			if err := next.edit(cmd); err != nil {
				return err
			}
		}
		return validateMesh(next)
	}
	share := []string{"share", "10.89.0.3", lan.String()}
	accept := []string{"accept", "10.89.0.2", lan.String()}
	mapped := []string{"map", "10.89.0.2", lan.String(), alias}
	if try(share, accept) == nil {
		t.Fatal("accepted a LAN that this device shares")
	}
	if err := try(share, mapped, accept); err != nil {
		t.Fatal("mapping did not resolve the overlap", err)
	}
	if err := try(mapped, []string{"map", "10.89.0.3", lan.String(), "10.202.252.0/24"}); err != nil {
		t.Fatal("two devices with the same LAN", err)
	}
	for _, bad := range []string{"8.8.8.0/24", "10.89.0.0/24", "10.222.0.0/16", lan.String(), "10.111.2.1/24", "text"} {
		if try([]string{"map", "10.89.0.2", lan.String(), bad}) == nil {
			t.Fatal("invalid mapping", bad)
		}
	}
	for _, other := range [][]string{{"map", "10.89.0.3", lan.String(), alias}, {"share", "10.89.0.3", alias}, {"accept", "10.89.0.3", alias}} {
		if try(mapped, other) == nil {
			t.Fatal("mapped range used twice", other)
		}
	}
	if err := try(mapped, []string{"map", "10.89.0.2", lan.String(), "off"}, []string{"accept", "10.89.0.3", alias}); err != nil {
		t.Fatal("removed mapping still reserves its range", err)
	}
}

// Both devices use 192.168.252.0/24 at home. The offer is skipped, a free
// range is suggested, and the mapping activates it under that range only.
func TestMappedRoutePlanAndSuggestion(t *testing.T) {
	lan, alias := netip.MustParsePrefix("192.168.252.0/24"), netip.MustParsePrefix("10.201.252.0/24")
	link := &meshLink{last: time.Now(), offered: []Prefix{lan}}
	c := testMeshConfig(t, 1)
	if err := c.edit([]string{"add", testMeshCard(t, testMeshConfig(t, 2))}); err != nil {
		t.Fatal(err)
	}
	link.spec = c.Peers[0]
	n := &meshNetwork{peers: []*meshLink{link}, conflicts: []Prefix{lan}}
	m := meshManager{c: c, net: n}
	view := func(local ...Prefix) MeshPeerView {
		v := m.view()
		var found []Candidate
		for _, p := range local {
			found = append(found, Candidate{CIDR: p})
		}
		v.VirtualReady = true
		for i := range v.Peers {
			v.Peers[i].RouteProblems = nil
			v.Peers[i].routeProblems(v, n.conflicts)
		}
		v.suggestMappings(found)
		return v.Peers[0]
	}
	if got := view(lan).Suggested[lan.String()]; got != alias.String() {
		t.Fatal("suggested", got)
	}
	if got := view(lan, alias).Suggested[lan.String()]; got != "10.202.252.0/24" {
		t.Fatal("suggestion collides with a local route", got)
	}
	m.c.Peers[0].Mapped = []Mapping{{lan, alias}}
	link.spec = m.c.Peers[0]
	n.conflicts = nil
	if plan := n.planRoutes()[link]; !slices.Equal(plan.routes, []Prefix{lan}) || len(plan.skipped) != 0 {
		t.Fatal("mapped route not planned", plan)
	}
	link.active = []Prefix{lan}
	if !link.routesLocal(netip.MustParseAddr("10.201.252.17")) || link.routesLocal(netip.MustParseAddr("192.168.252.17")) {
		t.Fatal("local traffic captured under the original range")
	}
	if v := view(lan); len(v.Suggested) != 0 || !slices.Equal(v.Mapped, m.c.Peers[0].Mapped) {
		t.Fatal("suggestion for a working mapping", v)
	}
	other := &meshLink{last: time.Now(), offered: []Prefix{netip.MustParsePrefix("10.201.0.0/16")}}
	n.peers = append(n.peers, other)
	if plan := n.planRoutes()[other]; len(plan.routes) != 0 {
		t.Fatal("another device took over the mapped range")
	}
}

// Packets keep valid checksums in both directions, and only the remote
// address changes.
func TestTranslateRoundTrip(t *testing.T) {
	maps := []Mapping{{netip.MustParsePrefix("192.168.252.0/24"), netip.MustParsePrefix("10.201.252.0/24")}}
	sum := func(b []byte, start uint32) uint16 {
		for i := 0; i+1 < len(b); i += 2 {
			start += uint32(binary.BigEndian.Uint16(b[i:]))
		}
		if len(b)%2 == 1 {
			start += uint32(b[len(b)-1]) << 8
		}
		for start > 65535 {
			start = start>>16 + start&65535
		}
		return ^uint16(start)
	}
	build := func(src, dst string, proto byte) []byte {
		b := make([]byte, 20+20+5)
		b[0], b[8], b[9] = 0x45, 64, proto
		binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
		copy(b[12:], netip.MustParseAddr(src).AsSlice())
		copy(b[16:], netip.MustParseAddr(dst).AsSlice())
		copy(b[40:], "x-net")
		binary.BigEndian.PutUint16(b[10:], sum(b[:20], 0))
		field := 20 + 16
		if proto == 17 {
			field = 20 + 6
			binary.BigEndian.PutUint16(b[24:], 25)
		}
		pseudo := uint32(proto) + 25
		for _, i := range []int{12, 14, 16, 18} {
			pseudo += uint32(binary.BigEndian.Uint16(b[i:]))
		}
		binary.BigEndian.PutUint16(b[field:], sum(b[20:], pseudo))
		return b
	}
	for _, proto := range []byte{6, 17} {
		out := translate(build("10.89.0.1", "10.201.252.17", proto), maps, false)
		if !slices.Equal(out, build("10.89.0.1", "192.168.252.17", proto)) {
			t.Fatal("outbound", proto)
		}
		in := translate(build("192.168.252.17", "10.89.0.1", proto), maps, true)
		if !slices.Equal(in, build("10.201.252.17", "10.89.0.1", proto)) {
			t.Fatal("inbound", proto)
		}
	}
	plain := build("10.89.0.1", "10.89.0.2", 6)
	if !slices.Equal(translate(slices.Clone(plain), maps, false), plain) {
		t.Fatal("changed unrelated traffic")
	}
	if translate(append([]byte{0x4f}, build("10.89.0.1", "10.201.252.17", 6)[1:30]...), maps, false) != nil {
		t.Fatal("forwarded a truncated header")
	}
}
