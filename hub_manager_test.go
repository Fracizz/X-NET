package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"x-net/internal/relay"
)

func TestHubDesktopManager(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	defer srv.Close()
	h, err := relay.Load(filepath.Join(t.TempDir(), "hub.json"), srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.TLS = h.TLS
	srv.StartTLS()
	var m hubManager
	ctx := context.Background()
	if _, err = m.manage(ctx, "status"); err == nil {
		t.Fatal("status before login")
	}
	if _, err = m.login(ctx, h.Codes[0].String()); err == nil {
		t.Fatal("ordinary invite authorized")
	}
	status, err := m.login(ctx, h.AdminCode())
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

// Test-only adapter for Playwright. It receives JSON over stdio, not a network port.
func TestDesktopPipe(t *testing.T) {
	if os.Getenv("XNET_UI_PIPE") != "1" {
		t.Skip("used only by UI test")
	}
	runTestPipe(t)
}
