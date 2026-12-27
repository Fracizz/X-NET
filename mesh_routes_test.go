package main

import (
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestMeshAutomaticRouteSelection(t *testing.T) {
	lan := netip.MustParsePrefix("192.168.252.0/24")
	host := netip.MustParsePrefix("192.168.252.17/32")
	local := netip.MustParsePrefix("192.168.23.0/24")
	relay := netip.MustParsePrefix("192.168.5.0/24")
	direct := netip.MustParsePrefix("192.168.10.0/24")
	other := netip.MustParsePrefix("172.16.2.0/24")
	c := MeshConfig{Endpoints: []string{"192.168.10.25:16007"}, Relays: []string{testRelayCode("192.168.5.6:16009")}}
	transports, err := c.transportAddrs()
	if err != nil {
		t.Fatal(err)
	}
	a := &meshLink{last: time.Now(), offered: []Prefix{host, local, relay, direct, other}}
	b := &meshLink{last: time.Now(), offered: []Prefix{lan}, active: []Prefix{lan}, spec: MeshPeer{Shared: []Prefix{local}}}
	m := meshNetwork{peers: []*meshLink{a, b}, transports: transports}
	plans := m.planRoutes()
	if !slices.Equal(plans[a].routes, []Prefix{other}) || !slices.Equal(plans[b].routes, []Prefix{lan}) {
		t.Fatal("auto route displaced a live owner or overlapped a local destination", plans[a], plans[b])
	}
	for _, r := range []Prefix{host, local, relay, direct} {
		if plans[a].skipped[r.String()] == "" {
			t.Fatal("missing route diagnostic", r)
		}
	}
	b.last = time.Time{}
	plans = m.planRoutes()
	if len(plans[b].routes) != 0 || !slices.Equal(plans[a].routes, []Prefix{host, other}) {
		t.Fatal("expired offer still owns the route")
	}
	b.spec.Accepted = []Prefix{lan}
	plans = m.planRoutes()
	if len(plans[b].routes) != 0 || slices.Contains(plans[a].routes, host) {
		t.Fatal("saved owner bypassed while offline")
	}
}

func TestMeshDropSurvivesOfferRefresh(t *testing.T) {
	r := netip.MustParsePrefix("192.168.252.0/24")
	c := testMeshConfig(t, 1)
	card := testMeshCard(t, testMeshConfig(t, 2))
	if err := c.edit([]string{"add", card}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := saveMesh(dir, MeshConfig{}, c); err != nil {
		t.Fatal(err)
	}
	link := &meshLink{last: time.Now(), offered: []Prefix{r}}
	m := meshManager{dir: dir, c: c, net: &meshNetwork{peers: []*meshLink{link}}}
	check := func(want bool) {
		t.Helper()
		link.spec = m.c.Peers[0]
		peer := m.view().Peers[0]
		if !slices.Equal(peer.Offered, []Prefix{r}) || slices.Contains(peer.Accepted, r) != want ||
			slices.Contains(m.net.planRoutes()[link].routes, r) != want {
			t.Fatalf("wanted access %v, got %+v", want, peer)
		}
	}
	check(true)
	for _, cmd := range [][]string{{"drop", "10.89.0.2", r.String()}, {"add", card}, {"accept", "10.89.0.2", r.String()}} {
		if _, _, err := meshEdit(dir, m.c, cmd); err != nil {
			t.Fatal(err)
		}
		var err error
		m.c, err = loadMesh(dir)
		if err != nil {
			t.Fatal(err)
		}
		check(cmd[0] == "accept")
	}
}
