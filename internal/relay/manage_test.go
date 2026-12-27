package relay

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func managedHub(t *testing.T) *Hub {
	t.Helper()
	s := httptest.NewUnstartedServer(nil)
	h, err := Load(filepath.Join(t.TempDir(), "identity.json"), s.Listener.Addr().String())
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
	stranger := newSecret()
	wrong := credential{Host: h.Host, Pin: h.Pin, Key: stranger}
	raw, _ := json.Marshal(wrong)
	fake := adminPrefix + enc.EncodeToString(raw)
	for _, code := range []string{"xni1." + admin[5:], fake, "", strings.Repeat("x", 1601)} {
		if _, err := Manage(t.Context(), code, "rotate-admin"); err == nil || strings.Contains(err.Error(), stranger) {
			t.Fatal("unsafe authorization handling")
		}
	}
	// An otherwise valid credential must not be sent if the certificate changes.
	wrong.Key, wrong.Pin = h.admin, stranger
	raw, _ = json.Marshal(wrong)
	if _, err := Manage(t.Context(), adminPrefix+enc.EncodeToString(raw), "rotate-admin"); err == nil {
		t.Fatal("accepted wrong pin")
	}
	for _, action := range []string{"delete", "invite-a", "rotate-b"} {
		if _, err := Manage(t.Context(), admin, action); err == nil {
			t.Fatal("unsupported action accepted", action)
		}
	}
	for _, kind := range []string{"plain", "origin", "query", "body", "get", "duplicate", "status"} {
		r := httptest.NewRequest(http.MethodPost, managePath+"rotate-admin", nil)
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
			r.Header.Add("Authorization", "Bearer "+stranger)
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
		for _, secret := range []string{"\"Invite\"", h.admin, admin} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("sensitive field leaked")
			}
		}
	}
	if h.AdminCode() != admin {
		t.Fatal("unexpected rotation")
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
	if _, err := Manage(t.Context(), h.AdminCode(), "rotate-admin"); err == nil || operation(t, h, "status").Host != h.Host {
		t.Fatal("rotation failed open")
	}
	var codes [8]string
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			migrated, err := Load(h.path, h.Host)
			if err != nil || migrated.Pin != h.Pin {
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

func TestManageConcurrent(t *testing.T) {
	h := managedHub(t)
	enroll(t, h.AdminCode(), true)
	var wg sync.WaitGroup
	for range 3 {
		for _, action := range []string{"status", "issue-5-1", "issue-30-2", "reload"} {
			wg.Go(func() {
				if action == "reload" {
					current, err := Load(h.path, h.Host)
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
	reloaded, err := Load(h.path, h.Host)
	if err != nil || len(reloaded.invitations) != 6 || len(operation(t, h, "status").Invitations) != 6 {
		t.Fatal("invitation lost", err)
	}
}

// A Hub upgraded from the two-device mode keeps its identity and members. It
// refuses the old credentials, preserves them for a downgrade, and still
// answers desktops that expect two slots in the status.
func TestRetiredTwoDeviceHub(t *testing.T) {
	h := managedHub(t)
	device := enroll(t, h.AdminCode(), true)
	raw, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]json.RawMessage
	if err = json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if file["Tokens"] != nil || file["Overlay"] != nil {
		t.Fatal("new Hub created two-device credentials")
	}
	token := newSecret()
	tokens, _ := json.Marshal([2]string{token, newSecret()})
	file["Tokens"], file["Overlay"] = tokens, json.RawMessage(`"10.93.1.8/30"`)
	raw, _ = json.Marshal(file)
	if err = os.WriteFile(h.path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Load(h.path, h.Host)
	if err != nil || upgraded.AdminCode() != h.AdminCode() || len(upgraded.members) != 1 {
		t.Fatal("identity lost on upgrade", err)
	}
	status, err := upgraded.manage("issue-5-1", "Bearer "+upgraded.admin)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(h.path)
	file = nil
	if json.Unmarshal(raw, &file) != nil || string(file["Tokens"]) != string(tokens) || string(file["Overlay"]) != `"10.93.1.8/30"` {
		t.Fatal("retired fields not preserved")
	}
	var old struct{ Slots [2]struct{ Slot string } }
	raw, _ = json.Marshal(status)
	if json.Unmarshal(raw, &old) != nil || old.Slots[0].Slot != "A" || old.Slots[1].Slot != "B" || strings.Contains(string(raw), token) {
		t.Fatal("status rejected by older desktops")
	}
	r := httptest.NewRequest(http.MethodGet, "/v1/link", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	if upgraded.ServeHTTP(w, r); w.Code != http.StatusForbidden {
		t.Fatal("two-device credential accepted", w.Code)
	}
	if device.manage(t, "status").Host != h.Host {
		t.Fatal("member lost access")
	}
}

func TestLoadChecksAddress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	for _, bad := range []string{"", "hub.example.com", "hub.example.com:0", "https://hub:1"} {
		if _, err := Load(path, bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("bad address created an identity")
	}
}
