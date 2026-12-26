package main

import (
	"net/netip"
	"testing"

	"x-net/internal/relay"
	"x-net/internal/wire"
)

func TestHubGrantsFollowKeyAndAddress(t *testing.T) {
	c := testMeshConfig(t, 1)
	self, _ := wire.Public(c.Private)
	_, peer, _ := wire.Generate()
	_, other, _ := wire.Generate()
	addr := netip.MustParseAddr("10.89.0.2")
	c.Peers = []MeshPeer{{Name: "旧名称", Address: addr, Key: peer, Shared: []Prefix{netip.MustParsePrefix("192.168.1.0/24")}, Accepted: []Prefix{netip.MustParsePrefix("192.168.2.0/24")}}}
	roster := []relay.Member{{Name: "本机", Key: self, Address: c.Address}, {Name: "新名称", Key: peer, Address: addr}}
	next, restart, err := groupConfig(c, roster)
	if err != nil || restart || next.Name != "本机" || next.Peers[0].Name != "新名称" || len(next.Peers[0].Shared) != 1 || len(next.Peers[0].Accepted) != 1 {
		t.Fatal("rename did not preserve grants", err)
	}
	roster[1].Key = other
	next, restart, err = groupConfig(c, roster)
	if err != nil || !restart || len(next.Peers[0].Shared)+len(next.Peers[0].Accepted) != 0 {
		t.Fatal("address reuse transferred grants", err)
	}
	p := profile{mesh: meshManager{managed: true, c: next}}
	if _, err = p.meshCommand([]string{"share", addr.String(), "192.168.1.0/24", meshFingerprint(peer)}); err == nil || err.Error() != "设备身份已变更，请重新确认授权" {
		t.Fatal("stale confirmation allowed", err)
	}
	if _, _, err = groupConfig(c, roster[1:]); err == nil {
		t.Fatal("missing own identity")
	}
	roster[0].Address = netip.MustParseAddr("10.89.0.3")
	if _, _, err = groupConfig(c, roster); err == nil {
		t.Fatal("silently reassigned local address")
	}
}
