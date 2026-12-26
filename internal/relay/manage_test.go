package relay

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func managedHub(t *testing.T) *Hub {
	t.Helper()
	s := httptest.NewUnstartedServer(nil)
	h, err := LoadNetwork(filepath.Join(t.TempDir(), "identity.json"), s.Listener.Addr().String(), custom)
	if err != nil {
		t.Fatal(err)
	}
	s.TLS = h.TLS
	s.Config.Handler = h
	s.StartTLS()
	t.Cleanup(s.Close)
	return h
}

func operation(t *testing.T, h *Hub, action string) Management {
	t.Helper()
	m, err := Manage(t.Context(), h.AdminCode(), action)
	if err != nil {
		t.Fatal(action, err)
	}
	return m
}

func TestManageAuthorization(t *testing.T) {
	h := managedHub(t)
	admin := h.AdminCode()
	if _, err := Parse(admin); err == nil {
		t.Fatal("admin code accepted as a client")
	}
	ordinary := h.Codes[0]
	wrong := credential{Host: ordinary.Host, Pin: ordinary.Pin, Key: ordinary.Token}
	raw, _ := json.Marshal(wrong)
	fake := adminPrefix + enc.EncodeToString(raw)
	for _, code := range []string{ordinary.String(), fake, "", strings.Repeat("x", 1601)} {
		if _, err := Manage(t.Context(), code, "rotate-a"); err == nil || strings.Contains(err.Error(), ordinary.Token) {
			t.Fatal("unsafe authorization handling")
		}
	}
	// An otherwise valid credential must not be sent if the certificate changes.
	wrong.Key, wrong.Pin = h.admin, ordinary.Token
	raw, _ = json.Marshal(wrong)
	if _, err := Manage(t.Context(), adminPrefix+enc.EncodeToString(raw), "rotate-b"); err == nil {
		t.Fatal("accepted wrong pin")
	}
	if _, err := Manage(t.Context(), admin, "delete"); err == nil {
		t.Fatal("unsupported action accepted")
	}
	for _, kind := range []string{"plain", "origin", "query", "body", "get", "duplicate", "status"} {
		r := httptest.NewRequest(http.MethodPost, managePath+"rotate-b", nil)
		r.TLS = &tls.ConnectionState{}
		r.Header.Set("Authorization", "Bearer "+h.admin)
		switch kind {
		case "plain":
			r.TLS = nil
		case "origin":
			r.Header.Set("Origin", "https://example.org")
		case "query":
			r.URL.RawQuery = "key=secret"
		case "body":
			r.ContentLength = 123
		case "get":
			r.Method = http.MethodGet
		case "duplicate":
			r.Header.Add("Authorization", "Bearer "+ordinary.Token)
		case "status":
			r.URL.Path = managePath + "status"
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if kind == "status" {
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("status response")
			}
		} else if w.Code != 403 {
			t.Fatal("unexpected authorization", kind)
		}
		for _, secret := range []string{"Invite", ordinary.Token, h.Codes[1].Token, h.admin, admin} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("sensitive field leaked")
			}
		}
	}
	if operation(t, h, "invite-a").Invite != ordinary.String() || operation(t, h, "invite-b").Invite != h.Codes[1].String() {
		t.Fatal("unexpected rotation")
	}
}

func TestManageRotateLive(t *testing.T) {
	h := managedHub(t)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var peers [2]Session
	for i, code := range h.Codes {
		hello := Hello{Name: []string{"office", "home"}[i], VirtualIP: i == 0, Shared: []netip.Prefix{netip.MustParsePrefix("10.10.1.0/24")}}
		s, err := Dial(ctx, code, hello)
		if err != nil {
			t.Fatal(err)
		}
		peers[i] = s
		if _, b, err := s.Read(); err != nil || string(b) != "ok" {
			t.Fatal("join failed", err)
		}
	}
	for _, s := range peers {
		if _, _, err := s.Read(); err != nil {
			t.Fatal(err)
		}
	}
	if err := peers[0].Send([]byte("payload")); err != nil {
		t.Fatal(err)
	}
	if _, b, err := peers[1].Read(); err != nil || string(b) != "payload" {
		t.Fatal("missing relay")
	}
	m := operation(t, h, "status")
	a, b := m.Slots[0], m.Slots[1]
	if m.Overlay != custom || m.Host != h.Codes[0].Host || m.Invite != "" || !a.Online || a.Slot != "A" || a.Address != "172.23.4.253" || a.Name != "office" || !a.VirtualIP || a.Since <= 0 || len(a.Shared) != 1 || a.Shared[0] != "10.10.1.0/24" || a.TxBytes != 7 || b.RxBytes != 7 || !b.Online || b.Slot != "B" || b.Name != "home" {
		t.Fatal("incorrect live status")
	}

	m = operation(t, h, "rotate-a")
	replacement, err := Parse(m.Invite)
	if err != nil || replacement.Slot != 0 || replacement.Token == h.Codes[0].Token || m.Slots[0].Online || !m.Slots[1].Online {
		t.Fatal("incorrect rotation")
	}
	if _, _, err := peers[0].Read(); err == nil || ctx.Err() != nil {
		t.Fatal("old session still usable")
	}
	if _, b, err := peers[1].Read(); err != nil || string(b) != "offline" {
		t.Fatal("other peer not notified")
	}
	if _, err := Dial(ctx, h.Codes[0], Hello{}); err == nil || ctx.Err() != nil {
		t.Fatal("old token accepted")
	}
	fresh, err := Dial(ctx, replacement, Hello{Name: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if _, b, err := fresh.Read(); err != nil || string(b) != "ok" {
		t.Fatal("new invite rejected", err)
	}
	reloaded, err := Load(h.path, h.Codes[0].Host)
	if err != nil || reloaded.Codes[0] != replacement || reloaded.Codes[1] != h.Codes[1] || reloaded.AdminCode() != h.AdminCode() {
		t.Fatal("restart lost credentials", err)
	}
}

func TestManagePendingHandshake(t *testing.T) {
	h := managedHub(t)
	i := h.Codes[1]
	d := websocket.Dialer{TLSClientConfig: pinnedTLS(i.Pin)}
	c, _, err := d.DialContext(t.Context(), "wss://"+i.Host+"/v1/link", http.Header{"Authorization": {"Bearer " + i.Token}, pairHeader: {i.pair()}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	operation(t, h, "rotate-b")
	c.SetReadDeadline(time.Now().Add(time.Second))
	if c.WriteJSON(Hello{Name: "late"}) == nil {
		if _, _, err := c.ReadMessage(); err == nil {
			t.Fatal("revoked pending connection completed handshake")
		}
	}
	if operation(t, h, "status").Slots[1].Online {
		t.Fatal("stale session")
	}
}

func TestManageConcurrent(t *testing.T) {
	h := managedHub(t)
	var wg sync.WaitGroup
	for range 4 {
		for _, action := range []string{"status", "rotate-a", "rotate-b", "invite-a", "invite-b", "reload"} {
			wg.Go(func() {
				if action == "reload" {
					current, err := Load(h.path, h.Codes[0].Host)
					if err != nil || current.AdminCode() != h.AdminCode() {
						t.Error("concurrent local load", err)
					}
					return
				}
				m, err := Manage(t.Context(), h.AdminCode(), action)
				if err != nil || (m.Invite == "") != (action == "status") {
					t.Error("concurrent management", action, err)
				}
			})
		}
	}
	wg.Wait()
	reloaded, err := Load(h.path, h.Codes[0].Host)
	if err != nil || reloaded.Codes[0].String() != operation(t, h, "invite-a").Invite || reloaded.Codes[1].String() != operation(t, h, "invite-b").Invite {
		t.Fatal("credential loss", err)
	}
}

func TestManageLegacyMigration(t *testing.T) {
	h := managedHub(t)
	b, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if json.Unmarshal(b, &legacy) != nil {
		t.Fatal("config")
	}
	delete(legacy, "Admin")
	b, _ = json.Marshal(legacy)
	if err := os.WriteFile(h.path, b, 0600); err != nil {
		t.Fatal(err)
	}
	// A running process must not overwrite a changed identity.
	if _, err := Manage(t.Context(), h.AdminCode(), "rotate-a"); err == nil || operation(t, h, "invite-a").Invite != h.Codes[0].String() {
		t.Fatal("rotation failed open")
	}
	var codes [8]string
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			migrated, err := Load(h.path, h.Codes[0].Host)
			if err != nil || migrated.Codes != h.Codes {
				t.Error("migration", err)
				return
			}
			codes[i] = migrated.AdminCode()
		})
	}
	wg.Wait()
	for _, code := range codes {
		if code == "" || code != codes[0] || code == h.AdminCode() {
			t.Fatal("admin key not generated exactly once")
		}
	}
}
