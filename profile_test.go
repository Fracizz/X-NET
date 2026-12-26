package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"x-net/internal/relay"
)

// Fake protector for portable persistence tests. Real DPAPI has a Windows test.
func fakeProtection(b []byte) ([]byte, error) {
	out := bytes.Clone(b)
	for i := range out {
		out[i] ^= 0xaa
	}
	return out, nil
}

func TestProfile(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	defer srv.Close()
	dir := t.TempDir()
	h, err := relay.Load(filepath.Join(dir, "hub.json"), srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler, srv.TLS = h, h.TLS
	srv.StartTLS()
	desk := newDesk()
	desk.open = nil
	defer desk.run([]string{"disconnect"})
	load := func() *profile { return readProfile(desk, dir, fakeProtection, fakeProtection) }
	p := load()
	if p.preferences() != (Preferences{Tray: true}) {
		t.Fatal("unexpected startup defaults")
	}
	code := h.Codes[0].String()
	join := []string{"join", "我的电脑", code}
	if _, err := p.run(join); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("implicit cache created")
	}
	if _, err := p.run([]string{"share", "192.168.33.0/24"}); err != nil {
		t.Fatal(err)
	}
	desk.ops.Lock()
	desk.cfg.accepted = []Prefix{netip.MustParsePrefix("192.168.99.0/24")}
	desk.ops.Unlock()
	if err := p.set(true, true, false); err != nil {
		t.Fatal(err)
	}
	encrypted, err := os.ReadFile(p.file)
	if err != nil || bytes.Contains(encrypted, []byte(code)) {
		t.Fatal("unprotected cache")
	}
	raw, _ := fakeProtection(encrypted)
	if bytes.Contains(raw, []byte("192.168.")) {
		t.Fatal("profile contains routes")
	}
	ui, _ := json.Marshal(p.preferences())
	if bytes.Contains(ui, []byte(code)) || bytes.Contains(ui, []byte(h.Codes[0].Token)) {
		t.Fatal("secret exposed to desktop view")
	}
	if _, err := desk.run([]string{"disconnect"}); err != nil {
		t.Fatal(err)
	}
	p = load()
	if !p.preferences().Remember || desk.Status().Phase != "idle" {
		t.Fatal("loading settings should not trigger a join")
	}
	p.restore()
	s := desk.Status()
	if s.Phase == "idle" || s.Name != join[1] || len(s.Shared)+len(s.Accepted) > 0 {
		t.Fatal("wrong automatic restore")
	}
	if _, err := p.run([]string{"disconnect"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cache not removed")
	}
	if err := p.set(true, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.run(join); err != nil {
		t.Fatal(err)
	}
	if got := load().saved; got.Code != code || got.Tray {
		t.Fatal("remember before join failed")
	}
	p = load()
	if _, err := p.run([]string{"disconnect"}); err != nil {
		t.Fatal(err)
	}
	p.restore()
	if desk.Status().Phase != "idle" || load().preferences() != (Preferences{}) || load().saved.Code != "" {
		t.Fatal("explicit disconnect did not take precedence")
	}
	if err := p.set(true, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := p.run(join); err != nil {
		t.Fatal(err)
	}
	if err := p.set(false, true, false); err != nil {
		t.Fatal(err)
	}
	if load().saved.Code != "" || desk.Status().Phase == "idle" {
		t.Fatal("forget must clear credentials while keeping the current session")
	}
}

func TestProfileInvalidCache(t *testing.T) {
	d := newDesk()
	dir := t.TempDir()
	p := readProfile(d, dir, fakeProtection, fakeProtection)
	if err := os.WriteFile(p.file, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	p = readProfile(d, dir, fakeProtection, fakeProtection)
	p.restore()
	if p.preferences().Problem == "" || p.preferences().Remember || d.Status().Phase != "idle" {
		t.Fatal("corrupt cache was trusted")
	}
	p.protect = func([]byte) ([]byte, error) { return nil, errors.New("sensitive detail") }
	if err := p.set(true, false, false); err == nil || err.Error() == "sensitive detail" {
		t.Fatal("unprotected fallback or detailed error")
	}
	if _, err := os.Stat(p.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed save left cache")
	}
}

func TestProfileRouteConsent(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	defer srv.Close()
	dir := t.TempDir()
	h, err := relay.Load(filepath.Join(dir, "hub.json"), srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler, srv.TLS = h, h.TLS
	srv.StartTLS()
	d := newDesk()
	d.open = func(netip.Addr, []Prefix, func([]byte)) (virtualPort, error) { return &testNIC{}, nil }
	defer d.run([]string{"disconnect"})
	load := func() *profile { return readProfile(d, dir, fakeProtection, fakeProtection) }
	p := load()
	run := func(args ...string) {
		t.Helper()
		if _, err := p.run(args); err != nil {
			t.Fatal(err)
		}
	}
	set := func(remember, grants bool) {
		t.Helper()
		if err := p.set(remember, true, grants); err != nil {
			t.Fatal(err)
		}
	}
	set(false, true)
	if p.preferences().RememberRoutes {
		t.Fatal("route consent requires remember")
	}
	set(true, true)
	run("join", "home", h.Codes[0].String())
	own := netip.MustParsePrefix("192.168.23.0/24")
	remote := netip.MustParsePrefix("192.168.252.0/24")
	alias := netip.MustParsePrefix("10.201.252.0/24")
	run("share", own.String())
	// Inject a previously accepted mapping. netns.py separately covers
	// the online, live-grant path with two clients.
	d.ops.Lock()
	d.cfg.accepted = []Prefix{remote}
	d.cfg.mappings = []Mapping{{Remote: remote, Local: alias}}
	d.ops.Unlock()
	set(true, true)
	raw, err := os.ReadFile(p.file)
	if err != nil || bytes.Contains(raw, []byte(own.String())) || bytes.Contains(raw, []byte(h.Codes[0].String())) {
		t.Fatal("unprotected grants")
	}
	if _, err := d.run([]string{"disconnect"}); err != nil {
		t.Fatal(err)
	}
	p = load()
	p.restore()
	state := d.Status()
	if !p.preferences().RememberRoutes || len(state.Shared) != 1 || state.Shared[0] != own || len(state.Accepted) != 1 || state.Accepted[0] != remote || len(state.Mappings) != 1 || state.Mappings[0] != (Mapping{Remote: remote, Local: alias}) || len(state.Active) != 0 {
		t.Fatal("grants failed to restore, or were activated without a peer")
	}
	run("drop", remote.String())
	run("unshare", own.String())
	if s := load().saved; !s.RememberRoutes || len(s.Shared)+len(s.Accepted)+len(s.Mappings) != 0 {
		t.Fatal("revocation not persisted")
	}
	run("share", own.String())
	set(true, false)
	if s := load().saved; !s.Remember || s.RememberRoutes || len(s.Shared) != 0 || len(d.Status().Shared) != 1 {
		t.Fatal("forgetting should remove only the persisted grant")
	}
	set(true, true)
	run("join", "changed", h.Codes[1].String())
	if s := load().saved; s.Code != h.Codes[1].String() || s.RememberRoutes || len(s.Shared) != 0 {
		t.Fatal("carried grants into another invitation")
	}
	set(true, true)
	run("share", own.String())
	run("disconnect")
	if s := load().saved; s.Code != "" || s.RememberRoutes || s.Remember || len(s.Shared) != 0 {
		t.Fatal("disconnect failed to forget")
	}
}

func TestProfileRefusesUnsafeRestore(t *testing.T) {
	h, err := relay.Load(filepath.Join(t.TempDir(), "hub.json"), "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	d := newDesk()
	defer d.run([]string{"disconnect"})
	dir := t.TempDir()
	load := func() *profile { return readProfile(d, dir, fakeProtection, fakeProtection) }
	s := savedProfile{Remember: true, RememberRoutes: true, Code: h.Codes[0].String(), Name: "home", Shared: []Prefix{netip.MustParsePrefix("0.0.0.0/0")}}
	if err := load().save(s); err != nil {
		t.Fatal(err)
	}
	p := load()
	p.restore()
	if p.preferences().Problem == "" || d.Status().Phase != "idle" {
		t.Fatal("unvalidated grants activated")
	}
	s.Shared = nil
	if err := p.save(s); err != nil {
		t.Fatal(err)
	}
	p = load()
	p.guard = func() error { return errors.New("owned by service") }
	p.restore()
	if p.preferences().Problem == "" || d.Status().Phase != "idle" {
		t.Fatal("service lock bypass")
	}
	if _, err := p.run([]string{"join", "other", h.Codes[1].String()}); err == nil {
		t.Fatal("manual join bypassed service lock")
	}
}
