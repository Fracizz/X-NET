package main

import (
	"net/netip"
	"slices"
	"testing"
)

func TestCandidates(t *testing.T) {
	s := candidateSet{overlay: netip.MustParsePrefix("10.89.0.0/24"), best: make(map[Prefix]candidateRoute)}
	add := func(n, p, gw string, cost uint64) {
		s.add(n, netip.MustParsePrefix(p), netip.MustParseAddr(gw), cost)
	}
	add("eth0", "192.168.10.0/24", "0.0.0.0", 1)
	add("wifi", "192.168.252.0/24", "192.168.15.1", 100)
	add("eth0", "192.168.252.0/24", "192.168.10.1", 20)
	add("wifi", "192.168.252.0/24", "192.168.15.1", 30)
	add("eth0", "192.168.253.17/32", "192.168.10.1", 20)
	for _, p := range []string{"0.0.0.0/0", "127.0.0.0/8", "169.254.0.0/16", "10.0.0.0/7", "172.32.0.0/16", "198.18.0.0/24", "fd00::/64", "10.89.0.2/32", "10.89.0.0/16", "192.168.10.1/24"} {
		add("eth0", p, "0.0.0.0", 0)
	}
	for _, iface := range []string{"", "X-Net", "x-net", "X-Net 2", "x-net 3", "X-Net 4"} {
		add(iface, "192.168.15.0/24", "0.0.0.0", 0)
	}
	add("eth0", "192.168.15.0/24", "10.89.0.2", 10)
	want := []Candidate{
		{netip.MustParsePrefix("192.168.10.0/24"), "eth0", ""},
		{netip.MustParsePrefix("192.168.252.0/24"), "eth0", "192.168.10.1"},
		{netip.MustParsePrefix("192.168.253.17/32"), "eth0", "192.168.10.1"},
	}
	if got := s.list(); !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
