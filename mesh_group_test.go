package main

import (
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	c.Peers[0].Dropped = []Prefix{netip.MustParsePrefix("192.168.3.0/24")}
	roster := []relay.Member{{Name: "本机", Key: self, Address: c.Address}, {Name: "新名称", Key: peer, Address: addr}}
	next, restart, err := groupConfig(c, roster)
	if err != nil || restart || next.Name != "本机" || next.Peers[0].Name != "新名称" || len(next.Peers[0].Shared) != 1 || len(next.Peers[0].Accepted) != 1 || len(next.Peers[0].Dropped) != 1 {
		t.Fatal("rename did not preserve grants", err)
	}
	roster[1].Key = other
	next, restart, err = groupConfig(c, roster)
	if err != nil || !restart || len(next.Peers[0].Shared)+len(next.Peers[0].Accepted)+len(next.Peers[0].Dropped) != 0 {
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

func TestOfflineForgetKeepsManualNetwork(t *testing.T) {
	dir := t.TempDir()
	manual := testMeshConfig(t, 1)
	group := testMeshConfig(t, 3)
	p := profile{mesh: meshManager{dir: dir, c: group, managed: true}}
	if err := saveMesh(dir, MeshConfig{}, manual); err != nil {
		t.Fatal(err)
	}
	if err := saveMesh(p.mesh.groupDir(), MeshConfig{}, group); err != nil {
		t.Fatal(err)
	}
	if _, err := p.meshCommand([]string{"forget"}); err != nil {
		t.Fatal(err)
	}
	saved, err := loadMesh(p.mesh.groupDir())
	if err != nil || saved.Address.IsValid() || p.mesh.managed || p.mesh.c.Private != manual.Private {
		t.Fatal("wrong local identity", err)
	}
}

func TestMeshProbeScopeAndRouteProblems(t *testing.T) {
	m := *meshFixture().Mesh
	peer := &m.Peers[0]
	peer.Active = nil
	peer.routeProblems(m, peer.Accepted)
	if peer.RouteProblems["192.168.252.0/24"] != "本机路由冲突，自动重试" {
		t.Fatal(peer.RouteProblems)
	}
	args := []string{"probe", "192.168.252.17", "443"}
	if _, err := testMeshService(m, args); err == nil {
		t.Fatal("inactive target accepted")
	}
	peer.Active = peer.Accepted
	for _, scope := range [][]string{{"stale", "tunnel", "192.168.252.0/24"}, {peer.Fingerprint, "local", "192.168.252.0/24"}, {peer.Fingerprint, "tunnel", "192.168.253.0/24"}} {
		if _, err := testMeshService(m, append(args, scope...)); err == nil {
			t.Fatal("wrong target allowed")
		}
	}
}

// Opt-in test uses a genuine adapter but a loopback Hub, disposable profiles
// and an in-memory second registration. No external Hub or LAN host is used.
func TestManagedLifecycle(t *testing.T) {
	if os.Getenv("XNET_TEST_ADAPTER") != "1" {
		t.Skip("requires permission for an isolated virtual adapter")
	}
	t.Setenv("XNET_RELAY_ONLY", "1")
	root := t.TempDir()
	server := httptest.NewUnstartedServer(nil)
	h, err := relay.Load(filepath.Join(root, "hub.json"), server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = h
	server.Config.TLSConfig = h.TLS
	h.AttachRelay(server.Config)
	server.TLS = server.Config.TLSConfig
	server.StartTLS()
	defer server.Close()
	p := &profile{d: newDesk()}
	p.setupMesh(filepath.Join(root, "client"))
	defer p.closeMesh()
	call := func(args ...string) MeshView {
		t.Helper()
		v, e := p.dispatch(append([]string{"mesh"}, args...))
		if e != nil {
			t.Fatal(args[0], e)
		}
		return v.(MeshView)
	}
	wait := func(check func(MeshView) bool) {
		t.Helper()
		limit := time.Now().Add(12 * time.Second)
		for {
			v := call("status")
			if check(v) {
				return
			}
			if time.Now().After(limit) {
				t.Fatal("unexpected state", v)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	var manager hubManager
	manager.initStore(p.mesh.dir, fakeProtection, fakeProtection)
	if _, err := manager.login(t.Context(), h.AdminCode(), true); err != nil {
		t.Fatal(err)
	}
	if err := manager.join(p); err != nil {
		t.Fatal(err)
	}
	if err := manager.logout(); err != nil {
		t.Fatal(err)
	}
	self := call("status")
	if !self.VirtualReady || !self.Admin {
		t.Fatal("missing adapter")
	}
	wait(func(v MeshView) bool { return v.Relays[0].Online })
	_, other, _ := wire.Generate()
	v, err := p.dispatch([]string{"mesh", "invite"})
	if err != nil {
		t.Fatal(err)
	}
	code := v.(string)
	device, _ := relay.NewDeviceCode(code)
	members, err := relay.SyncGroup(t.Context(), device, other, "other", code, false)
	if err != nil {
		t.Fatal(err)
	}
	wait(func(v MeshView) bool { return len(v.Peers) == 1 })
	call("share", members[1].Address.String(), "192.168.77.17/32")
	call("rename", "重启测试")
	p.closeMesh()
	reopened := &profile{d: newDesk()}
	reopened.setupMesh(filepath.Join(root, "client"))
	defer reopened.closeMesh()
	p = reopened
	wait(func(v MeshView) bool { return v.Running && v.VirtualReady && v.Relays[0].Online })
	resumed := call("status")
	if !resumed.Admin || !resumed.AutoStart || resumed.Name != "重启测试" || resumed.Address != self.Address || resumed.Fingerprint != self.Fingerprint || len(resumed.Peers) != 1 || len(resumed.Peers[0].Shared) != 1 || resumed.Peers[0].Shared[0].String() != "192.168.77.17/32" {
		t.Fatal("failed to restore Hub identity, peers or grants", resumed)
	}
	nic := p.mesh.net.tun.Load()
	for _, action := range []string{"rotate-admin", members[1].RemoveAction()} {
		if _, err = relay.Manage(t.Context(), h.AdminCode(), action); err != nil {
			t.Fatal(err)
		}
	}
	wait(func(v MeshView) bool { return len(v.Peers) == 0 })
	if nic.Closed() || p.mesh.net.tun.Load() != nic {
		t.Fatal("unrelated changes replaced adapter")
	}
	if _, err = relay.Manage(t.Context(), h.AdminCode(), members[0].RemoveAction()); err != nil {
		t.Fatal(err)
	}
	wait(func(v MeshView) bool { return !v.Running && strings.Contains(v.Problem, "移除") })
	if !nic.Closed() {
		t.Fatal("removed client did not release adapter")
	}
	server.Close()
	if v := call("forget"); v.Managed || v.Address != "" {
		t.Fatal("offline cleanup failed")
	}
}
