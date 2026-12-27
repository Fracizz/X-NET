package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"x-net/internal/meshrelay"
	"x-net/internal/relay"
	"x-net/internal/wire"
)

// joinRig runs real enrollment against a loopback Hub, without an adapter.
type joinRig struct {
	*testing.T
	hub  *relay.Hub
	file string
	host string
	lose atomic.Bool // complete the request, then drop the reply
}

func newJoinRig(t *testing.T) *joinRig {
	t.Setenv("XNET_RELAY_ONLY", "1")
	r := &joinRig{T: t, file: filepath.Join(t.TempDir(), "hub.json")}
	r.host = r.serve()
	return r
}

// serve starts the Hub's identity at a new address.
func (r *joinRig) serve() string {
	r.Helper()
	srv := httptest.NewUnstartedServer(nil)
	host := srv.Listener.Addr().String()
	h, err := relay.Load(r.file, host)
	if err != nil {
		r.Fatal(err)
	}
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if r.lose.Load() && q.URL.Path == "/v1/group" {
			h.ServeHTTP(httptest.NewRecorder(), q)
			panic(http.ErrAbortHandler)
		}
		h.ServeHTTP(w, q)
	})
	srv.TLS = h.TLS
	srv.StartTLS()
	r.Cleanup(srv.Close)
	r.hub = h
	return host
}

func fileExists(path string) bool { _, err := os.Stat(path); return err == nil }

func fakeMeshNetwork(c MeshConfig) (*meshNetwork, error) {
	ctx, cancel := context.WithCancel(context.Background())
	n := &meshNetwork{ctx: ctx, cancel: cancel, c: c, keys: make(map[[32]byte]*meshLink), wake: make(chan struct{}, 1), relays: make([]*meshrelay.Client, len(c.Relays))}
	n.pub, _ = wire.Public(c.Private)
	return n, n.updatePeers(c)
}

func (r *joinRig) client(dir string) *profile {
	p := &profile{d: newDesk(), mesh: meshManager{open: fakeMeshNetwork}}
	p.mesh.mu.Lock()
	p.setupMesh(dir)
	p.mesh.mu.Unlock()
	r.Cleanup(p.closeMesh)
	return p
}

func (r *joinRig) mesh(p *profile, args ...string) MeshView {
	r.Helper()
	v, err := p.dispatch(append([]string{"mesh"}, args...))
	if err != nil {
		r.Fatal(args[0], err)
	}
	return v.(MeshView)
}

func (r *joinRig) fails(p *profile, want string, args ...string) {
	r.Helper()
	if _, err := p.dispatch(append([]string{"mesh"}, args...)); err == nil || !strings.Contains(err.Error(), want) {
		r.Fatalf("%s: got %v, want %q", args[0], err, want)
	}
}

func (r *joinRig) manage(action string) relay.Management {
	r.Helper()
	v, err := relay.Manage(r.Context(), r.hub.AdminCode(), action)
	if err != nil {
		r.Fatal(action, err)
	}
	return v
}

func (r *joinRig) invite(p *profile) string {
	r.Helper()
	v, err := p.dispatch([]string{"mesh", "invite"})
	if err != nil {
		r.Fatal(err)
	}
	return v.(string)
}

func TestJoinSurvivesLostReply(t *testing.T) {
	r := newJoinRig(t)
	admin := r.client(t.TempDir())
	r.mesh(admin, "join", r.hub.AdminCode())
	code, dir := r.invite(admin), t.TempDir()
	laptop := r.client(dir)
	r.lose.Store(true)
	r.fails(laptop, "不会重复占用名额", "join", code)
	r.lose.Store(false)
	if n := len(r.manage("status").Members); n != 2 {
		t.Fatal("test did not reproduce a completed registration", n)
	}
	// The identity survives even if the program was closed in between.
	laptop = r.client(dir)
	v := r.mesh(laptop, "join", code)
	members := r.manage("status").Members
	if len(members) != 2 || !v.Managed || v.Admin || v.Address != members[1].Address.String() || v.Fingerprint != meshFingerprint(members[1].Key) {
		t.Fatal("retry left a second registration", len(members), v)
	}
	if m := &laptop.mesh; fileExists(m.pendingFile()) {
		t.Fatal("pending identity kept after joining")
	}
	other := r.client(t.TempDir())
	r.fails(other, "用完", "join", code)
	if fileExists(other.mesh.pendingFile()) {
		t.Fatal("pending identity kept after a definite refusal")
	}
}

func TestJoinAgain(t *testing.T) {
	r := newJoinRig(t)
	admin := r.client(t.TempDir())
	r.mesh(admin, "join", r.hub.AdminCode())
	dir := t.TempDir()
	laptop := r.client(dir)
	before := r.mesh(laptop, "join", r.invite(admin))
	peer := r.mesh(admin, "status").Address
	r.mesh(laptop, "share", peer, "192.168.77.0/24")

	// A current member never spends an invitation by accident.
	code := r.invite(admin)
	r.fails(laptop, "无需重复加入", "join", code)
	if left := r.manage("status").Invitations; len(left) != 1 || left[0].Remaining != 1 {
		t.Fatal("invitation spent", left)
	}
	foreign := newJoinRig(t)
	r.fails(laptop, "其他 Hub", "join", foreign.hub.AdminCode())

	// A removed device needs only the new code, also after a restart.
	r.mesh(laptop, "down")
	r.manage(r.manage("status").Members[1].RemoveAction())
	laptop = r.client(dir)
	after := r.mesh(laptop, "join", code)
	if after.Fingerprint == before.Fingerprint || !after.Running || after.Revoked || len(r.manage("status").Members) != 2 {
		t.Fatal("removed device could not rejoin", after)
	}
	if len(after.Peers) != 1 || len(after.Peers[0].Shared) != 0 {
		t.Fatal("grants of the removed identity were kept")
	}

	// The running client notices a removal by itself and can rejoin as well.
	r.manage(r.manage("status").Members[1].RemoveAction())
	for limit := time.Now().Add(12 * time.Second); !r.mesh(laptop, "status").Revoked; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(limit) {
			t.Fatal("removal not noticed")
		}
	}
	if v := r.mesh(laptop, "join", r.hub.AdminCode()); !v.Admin || v.Revoked || v.Problem != "" {
		t.Fatal("rejoin with the management code", v)
	}
}

func TestHubMove(t *testing.T) {
	r := newJoinRig(t)
	dir := t.TempDir()
	p := r.client(dir)
	before := r.mesh(p, "join", r.hub.AdminCode())
	moved := r.serve()
	other := newJoinRig(t)
	for _, bad := range []string{other.host, "not-an-address", "127.0.0.1:1"} {
		if _, err := p.dispatch([]string{"mesh", "hub", bad}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if v := r.mesh(p, "status"); v.Relays[0].Host != r.host {
		t.Fatal("failed move changed the address", v.Relays)
	}
	v := r.mesh(p, "hub", moved)
	if v.Relays[0].Host != moved || v.Fingerprint != before.Fingerprint || v.Address != before.Address || !v.Running {
		t.Fatal("identity changed", v)
	}
	// Pasting any code of the same Hub works too and does not use it up.
	again := r.serve()
	v = r.mesh(p, "join", r.manage("issue-5-1").Invite)
	if v.Relays[0].Host != again || v.Fingerprint != before.Fingerprint || len(r.manage("status").Invitations) != 1 {
		t.Fatal("code did not update the address", v)
	}
	if saved := r.mesh(r.client(dir), "status"); saved.Relays[0].Host != again {
		t.Fatal("address not saved")
	}
}

func TestShareWithEveryone(t *testing.T) {
	r := newJoinRig(t)
	p := r.client(t.TempDir())
	r.mesh(p, "join", r.hub.AdminCode())
	r.mesh(r.client(t.TempDir()), "join", r.invite(p))
	peers := func(n int) MeshView {
		t.Helper()
		for limit := time.Now().Add(12 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if v := r.mesh(p, "status"); len(v.Peers) == n {
				return v
			} else if time.Now().After(limit) {
				t.Fatal("roster not updated", len(v.Peers))
			}
		}
	}
	lan := netip.MustParsePrefix("192.168.77.0/24")
	r.mesh(p, "share", peers(1).Peers[0].Address, "192.168.77.9/32")
	r.mesh(p, "share", "all", lan.String())
	r.mesh(r.client(t.TempDir()), "join", r.invite(p))
	for _, peer := range peers(2).Peers {
		if len(peer.Shared) != 1 || peer.Shared[0] != lan {
			t.Fatal("range missing or duplicated", peer.Shared)
		}
	}
	for _, link := range p.mesh.net.peers {
		if len(link.spec.Shared) != 1 || link.gw == nil {
			t.Fatal("grant not in effect")
		}
	}
	r.fails(p, "已共享给全部设备", "share", peers(2).Peers[0].Address, lan.String())
	r.fails(p, "没有共享给全部设备", "unshare", "all", "192.168.78.0/24")
	r.fails(p, "仅支持", "share", "all", "8.8.8.0/24")
	v := r.mesh(p, "unshare", "all", lan.String())
	if len(v.SharedAll)+len(v.Peers[0].Shared)+len(v.Peers[1].Shared) != 0 {
		t.Fatal("grant not withdrawn", v)
	}
}
