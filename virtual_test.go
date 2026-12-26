package main

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"x-net/internal/relay"
)

type testNIC struct{ closed bool }

func (n *testNIC) Closed() bool { return n.closed }
func (n *testNIC) Close()       { n.closed = true }
func (n *testNIC) Write([]byte) {}

func TestVirtualNetwork(t *testing.T) {
	i := relay.Invite{Overlay: netip.MustParsePrefix("10.93.1.8/30"), Slot: 0}
	peer := netip.MustParsePrefix("10.93.1.10/32")
	lan := netip.MustParsePrefix("192.168.1.0/24")
	var current *testNIC
	var opens int
	v := virtualNetwork{invite: i, open: func(local netip.Addr, routes []Prefix, _ func([]byte)) (virtualPort, error) {
		if current != nil && !current.closed {
			t.Fatal("previous adapter still running")
		}
		if local.String() != "10.93.1.9" || len(routes) == 0 || routes[0] != peer {
			t.Fatalf("wrong virtual route: %v %v", local, routes)
		}
		if len(routes) > 1 && routes[1] != lan {
			return nil, errors.New("overlap")
		}
		opens++
		current = &testNIC{}
		return current, nil
	}}
	var state State
	v.configure(nil)
	v.publish(&state)
	if !state.VirtualReady || len(state.Active) != 0 || state.Problem != "" {
		t.Fatal(state)
	}
	v.configure(nil)
	if opens != 1 {
		t.Fatal("unnecessary adapter restart")
	}
	v.configure([]Prefix{lan})
	v.publish(&state)
	if !slices.Equal(state.Active, []Prefix{lan}) {
		t.Fatal(state)
	}
	v.configure([]Prefix{netip.MustParsePrefix("192.168.99.0/24")})
	v.publish(&state)
	if !state.VirtualReady || !strings.Contains(state.Problem, "overlap") || len(state.Active) != 0 {
		t.Fatal(state)
	}
	v.close()
	if v.ready() || !current.closed {
		t.Fatal("leaked device")
	}
	if check([]Prefix{peer}, i.Overlay) == nil || !valid(defaultOverlay, i.Overlay) {
		t.Fatal("wrong reserved range")
	}
}
func TestPeerTarget(t *testing.T) {
	s := State{Phase: "online", VirtualReady: true, PeerAddress: "10.88.0.2", PeerName: "office"}
	if _, e := readyPeer(s, ""); e == nil {
		t.Fatal("peer adapter missing")
	}
	s.PeerReady = true
	for _, v := range []string{"", "office", "10.88.0.2"} {
		if p, e := readyPeer(s, v); e != nil || p != s.PeerAddress {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"-n", "127.0.0.1", "10.88.0.1"} {
		if _, e := readyPeer(s, v); e == nil {
			t.Fatal(v)
		}
	}
	s.Phase = "waiting"
	if _, e := readyPeer(s, "office"); e == nil {
		t.Fatal("offline peer")
	}
}

func TestProtectHubRoute(t *testing.T) {
	v := virtualNetwork{invite: relay.Invite{Overlay: defaultOverlay}, hub: netip.MustParseAddr("10.88.0.2"), open: func(netip.Addr, []Prefix, func([]byte)) (virtualPort, error) {
		t.Fatal("must not route the Hub into its own tunnel")
		return nil, nil
	}}
	v.configure(nil)
	if v.ready() || !strings.Contains(v.problem, "Hub") {
		t.Fatal(v.problem)
	}
}
