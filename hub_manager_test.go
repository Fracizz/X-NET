package main

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"x-net/internal/relay"
)

func TestHubDesktopManager(t *testing.T) {
	h := testDesktopHub(t)
	var err error
	var m hubManager
	ctx := context.Background()
	if _, err = m.manage(ctx, "status"); err == nil {
		t.Fatal("status before login")
	}
	if _, err = m.login(ctx, h.Codes[0].String(), false); err == nil {
		t.Fatal("ordinary invite authorized")
	}
	status, err := m.login(ctx, h.AdminCode(), false)
	if err != nil || status.Invite != "" || status.Slots[0].Slot != "A" {
		t.Fatal("login failed")
	}
	for _, a := range []string{"invite-a", "rotate-b"} {
		r, e := m.manage(ctx, a)
		if e != nil || r.Invite == "" {
			t.Fatal(a)
		}
		code, e := relay.Parse(r.Invite)
		if e != nil || a == "rotate-b" && code.Token == h.Codes[1].Token {
			t.Fatal("invalid invite")
		}
	}
	m.logout()
	if _, err = m.manage(ctx, "invite-a"); err == nil {
		t.Fatal("session persisted after logout")
	}
}

func testDesktopHub(t *testing.T) *relay.Hub {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	h, err := relay.Load(filepath.Join(t.TempDir(), "hub.json"), srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler, srv.TLS = h, h.TLS
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return h
}

func TestRememberHub(t *testing.T) {
	h := testDesktopHub(t)
	ctx, dir := t.Context(), t.TempDir()
	reopen := func() *hubManager {
		m := new(hubManager)
		m.initStore(dir, fakeProtection, fakeProtection)
		return m
	}
	m := reopen()
	code := h.AdminCode()
	if _, err := m.login(ctx, code, true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(m.file)
	if err != nil || bytes.Contains(b, []byte(code)) {
		t.Fatal("unprotected management code", err)
	}
	if _, err = m.login(ctx, "invalid", true); err == nil {
		t.Fatal("invalid login accepted")
	}
	m = reopen()
	if _, err = m.manage(ctx, "rotate-admin"); err == nil {
		t.Fatal("mutation before revalidation")
	}
	if _, err = m.manage(ctx, "status"); err != nil {
		t.Fatal("restart", err)
	}
	for _, action := range []string{"rotate-admin", "rotate-revoke"} {
		if _, err = m.manage(ctx, action); err != nil {
			t.Fatal(action, err)
		}
		m = reopen()
		if _, err = m.manage(ctx, "status"); err != nil || m.code != h.AdminCode() {
			t.Fatal("stale code", err)
		}
	}
	if err = m.logout(); err != nil || reopen().remember {
		t.Fatal("logout did not clear login", err)
	}
	if _, err = m.login(ctx, h.AdminCode(), false); err != nil || reopen().remember {
		t.Fatal("temporary login persisted", err)
	}
	if _, err = m.login(ctx, h.AdminCode(), true); err != nil {
		t.Fatal(err)
	}
	m.protect = func([]byte) ([]byte, error) { return nil, errors.New("unavailable") }
	result, err := m.manage(ctx, "rotate-admin")
	if !errors.Is(err, errHubSave) || result.Invite != h.AdminCode() {
		t.Fatal("lost rotated credential on disk failure")
	}
	if _, err = reopen().manage(ctx, "status"); err == nil {
		t.Fatal("stale credential accepted")
	}
	if err = os.WriteFile(m.file, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = reopen().manage(ctx, "status"); !errors.Is(err, errHubRead) {
		t.Fatal("corrupt file", err)
	}
	if err = reopen().logout(); err != nil || reopen().remember {
		t.Fatal("offline forget", err)
	}
}
