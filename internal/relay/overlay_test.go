package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const custom = "172.23.4.252/30"

func TestNetworkPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	host := "hub.example:16003"
	h, err := LoadNetwork(path, host, custom)
	if err != nil {
		t.Fatal(err)
	}
	for n, c := range h.Codes {
		if !strings.HasPrefix(c.String(), "xn1.") {
			t.Fatal("wrong invite version")
		}
		i, err := Parse(c.String())
		if err != nil || i != c || i.Overlay.String() != custom || i.Address().String() != []string{"172.23.4.253", "172.23.4.254"}[n] || i.PeerAddress() != h.Codes[1-n].Address() {
			t.Errorf("slot %d: invalid network assignment (%v)", n, err)
		}
	}
	if _, err = LoadNetwork(path, host, DefaultOverlay); err == nil {
		t.Fatal("allowed network change")
	}
	for _, value := range []string{"", custom} {
		reloaded, err := LoadNetwork(path, host, value)
		if err != nil || reloaded.Codes != h.Codes {
			t.Fatal("saved assignments changed", err)
		}
	}
}

func TestNetworkValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	for _, bad := range []string{"192.168.2.1/30", "8.8.8.0/30", "192.168.2.0/24", "10.0.0.0/31", "172.32.0.0/30", "100.64.0.0/30", "fd00::/30", "::ffff:192.168.1.0/126", "10.1.0.1"} {
		if _, err := LoadNetwork(path, "localhost:1234", bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("bad network created a file")
	}
}

func TestNetworkLegacy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	host := "localhost:1234"
	h, err := Load(path, host)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if err = json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy, "Overlay")
	b, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	old, err := Load(path, host)
	if err != nil || old.Codes != h.Codes {
		t.Fatal("legacy identity lost", err)
	}
	if _, err := LoadNetwork(path, host, custom); err == nil {
		t.Fatal("allowed change for old identity")
	}
	for n, i := range h.Codes {
		b, _ := json.Marshal(map[string]any{"Host": i.Host, "Pin": i.Pin, "Token": i.Token, "Slot": n})
		if from, err := Parse("qn1." + enc.EncodeToString(b)); err != nil || from != i || from.Overlay.String() != DefaultOverlay {
			t.Errorf("old code slot %d: %v", n, err)
		}
		if _, err := Parse("xn1." + enc.EncodeToString(b)); err == nil {
			t.Error("accepted missing network in new code")
		}
		i.Overlay = netip.MustParsePrefix(custom)
		if _, err := Parse("qn1." + i.String()[4:]); err == nil {
			t.Error("accepted custom network under old version")
		}
	}
}

func TestNetworkHandshake(t *testing.T) {
	for _, overlay := range []string{DefaultOverlay, custom} {
		t.Run(overlay, func(t *testing.T) {
			server := httptest.NewUnstartedServer(nil)
			defer server.Close()
			h, err := LoadNetwork(filepath.Join(t.TempDir(), "hub.json"), server.Listener.Addr().String(), overlay)
			if err != nil {
				t.Fatal(err)
			}
			server.Config.Handler = h
			server.TLS = h.TLS
			server.StartTLS()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			for _, invite := range h.Codes {
				// Simulate a pre-X-Net client with no network metadata.
				r := httptest.NewRequest("GET", "/v1/link", nil)
				r.Header.Set("Authorization", "Bearer "+invite.Token)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				// No upgrade request, so an authorized request gets a 400
				// from the upgrader. Unauthorized legacy use gets a 403.
				if (w.Code == http.StatusForbidden) != (overlay != DefaultOverlay) {
					t.Fatalf("legacy result: %d", w.Code)
				}
				badSlot, badNetwork := invite, invite
				badSlot.Slot = 1 - invite.Slot
				badNetwork.Overlay = netip.MustParsePrefix("192.168.222.0/30")
				for _, bad := range []Invite{badSlot, badNetwork} {
					altered, err := Parse(bad.String())
					if err != nil {
						t.Fatal(err)
					}
					if _, err = Dial(ctx, altered, Hello{Name: "bad"}); err == nil || ctx.Err() != nil {
						t.Fatal("expected immediate rejection", err)
					}
				}
				s, err := Dial(ctx, invite, Hello{Name: "ok"})
				if err != nil {
					t.Fatal(err)
				}
				typ, msg, err := s.Read()
				if err != nil || typ != websocket.TextMessage || string(msg) != "ok" {
					t.Fatal("valid session denied", err)
				}
			}
		})
	}
}
