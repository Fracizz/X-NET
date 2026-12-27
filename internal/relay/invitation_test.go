package relay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"x-net/internal/meshrelay"
	"x-net/internal/wire"
)

type testDevice struct {
	code string
	key  [32]byte
}

func enroll(t *testing.T, code string, admin bool) testDevice {
	t.Helper()
	device, err := NewDeviceCode(code)
	if err != nil {
		t.Fatal(err)
	}
	_, key, _ := wire.Generate()
	list, err := SyncGroup(t.Context(), device, key, "电脑", code, false)
	if err != nil || len(list) == 0 || list[len(list)-1].Admin != admin {
		t.Fatal("enrollment role", err)
	}
	return testDevice{device, key}
}
func (d testDevice) manage(t *testing.T, action string) Management {
	t.Helper()
	result, err := ManageDevice(t.Context(), d.code, d.key, action)
	if err != nil {
		t.Fatal(action, err)
	}
	return result
}
func rejectJoin(t *testing.T, code string) {
	t.Helper()
	device, _ := NewDeviceCode(code)
	_, key, _ := wire.Generate()
	if _, err := SyncGroup(t.Context(), device, key, "new", code, false); err == nil {
		t.Fatal("retired or invalid code accepted")
	}
}

func TestInvitationRolesAndRotation(t *testing.T) {
	h := managedHub(t)
	root := h.AdminCode()
	if _, err := Manage(t.Context(), root, "issue-5-1"); !errors.Is(err, errNoAdmin) {
		t.Fatal(err)
	}
	a := enroll(t, root, true)
	b := enroll(t, root, true)
	issued := a.manage(t, "issue-5-1")
	if len(issued.Invitations) != 1 || issued.Invitations[0].Remaining != 1 || !strings.HasPrefix(issued.Invite, "xni1.") || issued.Invitations[0].Expires-time.Now().Unix() > 300 || issued.Invitations[0].Expires-time.Now().Unix() < 295 {
		t.Fatal("wrong default invite")
	}
	secret, _ := parseGroup(issued.Invite)
	raw, _ := os.ReadFile(h.path)
	status, _ := json.Marshal(operation(t, h, "status"))
	for _, data := range [][]byte{raw, status} {
		if bytes.Contains(data, []byte(secret.Key)) || bytes.Contains(data, []byte(issued.Invite)) {
			t.Fatal("secret leaked")
		}
	}
	if _, err := Manage(t.Context(), issued.Invite, "status"); err == nil {
		t.Fatal("invite can manage")
	}
	c := enroll(t, issued.Invite, false)
	rejectJoin(t, issued.Invite)
	for _, act := range []string{"status", "issue-5-1", "rotate-admin", "rotate-revoke", "invite-a", issued.Members[0].RemoveAction(), issued.Members[0].DemoteAction()} {
		if _, err := ManageDevice(t.Context(), c.code, c.key, act); err == nil {
			t.Fatal("member could manage", act)
		}
	}
	if _, err := ManageDevice(t.Context(), c.code, a.key, "status"); err == nil {
		t.Fatal("spoofed administrator")
	}
	members, err := SyncGroup(t.Context(), c.code, c.key, "", root, false)
	if err != nil || !members[2].Admin || members[2].Address != groupAddress(2) {
		t.Fatal("upgrade", err)
	}
	outstanding := c.manage(t, "issue-30-2")
	b.manage(t, members[2].DemoteAction())
	rejectJoin(t, outstanding.Invite)
	if _, err := ManageDevice(t.Context(), c.code, c.key, "status"); err == nil {
		t.Fatal("demotion ineffective")
	}
	old := a.manage(t, "issue-1440-3")
	newRoot := b.manage(t, "rotate-admin").Invite
	rejectJoin(t, root)
	rejectJoin(t, old.Invite)
	if h.AdminCode() != newRoot {
		t.Fatal("unexpected rotation")
	}
	final := a.manage(t, "rotate-revoke").Invite
	for _, d := range []testDevice{a, b, c} {
		if _, err := ManageDevice(t.Context(), d.code, d.key, "status"); err == nil {
			t.Fatal("revoked role usable")
		}
		if roster, err := SyncGroup(t.Context(), d.code, d.key, "", "", false); err != nil || roster[0].Admin || roster[1].Admin {
			t.Fatal("membership lost", err)
		}
	}
	reloaded, err := Load(h.path, h.Codes[0].Host)
	if err != nil || reloaded.AdminCode() != final || reloaded.members[0].Admin {
		t.Fatal("restart after rotation", err)
	}
	enroll(t, final, true)
}

func TestSingleUseConcurrent(t *testing.T) {
	h := managedHub(t)
	a := enroll(t, h.AdminCode(), true)
	code := a.manage(t, "issue-5-1").Invite
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			d, _ := NewDeviceCode(code)
			_, k, _ := wire.Generate()
			if _, err := SyncGroup(t.Context(), d, k, "new", code, false); err == nil {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	if successes.Load() != 1 || len(operation(t, h, "status").Members) != 2 {
		t.Fatal("wrong number of consumers", successes.Load())
	}
}

func TestInvitationExpiryRevocationAndRestart(t *testing.T) {
	h := managedHub(t)
	a := enroll(t, h.AdminCode(), true)
	for _, action := range []string{"group", "rotate-group", "issue-0-1", "issue-5-0", "issue-5-17", "issue-1-1", "issue-5-1-"} {
		if _, err := Manage(t.Context(), h.AdminCode(), action); err == nil {
			t.Fatal(action)
		}
	}
	v := a.manage(t, "issue-60-2")
	d := enroll(t, v.Invite, false)
	if _, err := SyncGroup(t.Context(), d.code, d.key, "电脑", v.Invite, false); err != nil {
		t.Fatal(err)
	}
	h2, err := Load(h.path, h.Codes[0].Host)
	if err != nil || len(h2.invitations) != 1 || h2.invitations[0].Remaining != 1 || !h2.members[0].Admin {
		t.Fatal("wrong persisted quota", err)
	}
	enroll(t, v.Invite, false)
	rejectJoin(t, v.Invite)
	v = a.manage(t, "issue-5-1")
	replacement := a.manage(t, "issue-5-1-"+v.Invitations[0].ID)
	rejectJoin(t, v.Invite)
	a.manage(t, "revoke-"+replacement.Invitations[0].ID)
	rejectJoin(t, replacement.Invite)
	v = a.manage(t, "issue-5-2")
	permanent := enroll(t, v.Invite, false)
	h.mu.Lock()
	expired := append([]invitationRecord{}, h.invitations...)
	expired[0].Expires = time.Now().Unix()
	err = h.saveGroup(h.members, expired, h.admin)
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	rejectJoin(t, v.Invite)
	if _, err := SyncGroup(t.Context(), permanent.code, permanent.key, "", "", false); err != nil {
		t.Fatal("invitation expiry terminated membership", err)
	}
	if len(a.manage(t, "status").Invitations) != 0 {
		t.Fatal("expired invitation still listed")
	}
}

func TestPermanentCodeMigration(t *testing.T) {
	h := managedHub(t)
	legacy := newSecret()
	a := enroll(t, h.AdminCode(), true)
	raw, _ := os.ReadFile(h.path)
	var cfg config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Group = legacy
	cfg.Members[0].Admin = false
	if err := storeIdentity(h.path, cfg); err != nil {
		t.Fatal(err)
	}
	migrated, err := Load(h.path, h.Codes[0].Host)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(h.path)
	_, _, token, _ := meshrelay.DeviceCredentials(a.code)
	if bytes.Contains(raw, []byte(legacy)) || !migrated.AllowRelay(a.key, token) || migrated.members[0].Admin {
		t.Fatal("unsafe migration")
	}
	_, key, _ := wire.Generate()
	body, _ := json.Marshal(groupRequest{Key: key, Name: "old", Invite: legacy})
	req := httptest.NewRequest(http.MethodPost, groupPath, bytes.NewReader(body))
	req.TLS = &tls.ConnectionState{}
	req.Header.Set("Authorization", "Bearer "+newSecret())
	w := httptest.NewRecorder()
	migrated.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatal("old client could enroll")
	}
}

func TestInviteAtomicWriteAndEmptyNetwork(t *testing.T) {
	h := managedHub(t)
	root := h.AdminCode()
	first := enroll(t, root, true)
	issued := first.manage(t, "issue-5-1")
	before, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a concurrent identity change. No in-memory use or role may commit.
	if err = os.WriteFile(h.path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	rejectJoin(t, issued.Invite)
	if _, err = ManageDevice(t.Context(), first.code, first.key, "rotate-revoke"); err == nil {
		t.Fatal("unpersisted rotation")
	}
	if err = os.WriteFile(h.path, before, 0600); err != nil {
		t.Fatal(err)
	}
	status := first.manage(t, "status")
	if h.AdminCode() != root || len(status.Members) != 1 || len(status.Invitations) != 1 || status.Invitations[0].Remaining != 1 {
		t.Fatal("state changed after failed write")
	}
	if _, err = SyncGroup(t.Context(), first.code, first.key, "", "", true); err != nil {
		t.Fatal(err)
	}
	rejectJoin(t, issued.Invite)
	if _, err = ManageDevice(t.Context(), first.code, first.key, "status"); err == nil {
		t.Fatal("departed admin retained authority")
	}
	enroll(t, root, true)
	rejectJoin(t, issued.Invite)
}

func TestPromotionAndOwnRole(t *testing.T) {
	h := managedHub(t)
	a := enroll(t, h.AdminCode(), true)
	issued := a.manage(t, "issue-5-1")
	if !issued.Promotion {
		t.Fatal("capability missing")
	}
	b := enroll(t, issued.Invite, false)
	members := a.manage(t, "status").Members
	if members[0].Invite != "" || members[1].Invite != issued.Invitations[0].ID {
		t.Fatal("issuer cannot tell who used the invitation")
	}
	refused := func(d testDevice, action string) {
		t.Helper()
		if _, err := ManageDevice(t.Context(), d.code, d.key, action); !errors.Is(err, errOwnRole) {
			t.Fatal(action, err)
		}
	}
	refused(a, members[0].RemoveAction())
	refused(a, members[0].DemoteAction())
	if _, err := ManageDevice(t.Context(), b.code, b.key, members[1].PromoteAction()); err == nil {
		t.Fatal("member promoted itself")
	}
	a.manage(t, members[1].PromoteAction())
	reloaded, err := Load(h.path, h.Codes[0].Host)
	if err != nil || !reloaded.members[1].Admin || reloaded.members[1].Invite == "" {
		t.Fatal("promotion not saved", err)
	}
	if !h.AllowRelay(b.key, mustToken(t, b.code)) {
		t.Fatal("promotion disconnected the device")
	}
	// With another administrator present, giving up the role is fine.
	refused(b, members[1].RemoveAction())
	a.manage(t, members[0].DemoteAction())
	refused(b, members[1].DemoteAction())
	// The management code from the server remains the way out.
	if v := operation(t, h, members[1].RemoveAction()); len(v.Members) != 1 {
		t.Fatal("recovery blocked")
	}
	if _, err = ManageDevice(t.Context(), b.code, b.key, "promote-"+strings.Repeat("0", 64)); err == nil {
		t.Fatal("unknown device promoted")
	}
}

func mustToken(t *testing.T, code string) []byte {
	t.Helper()
	_, _, token, err := meshrelay.DeviceCredentials(code)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// The pinned fingerprint identifies the Hub. Reaching the certificate's end
// date must not disconnect every enrolled device.
func TestPinOutlivesCertificateDates(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	old := time.Now().AddDate(-6, 0, 0)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: old, NotAfter: old.AddDate(5, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}}}
	srv.StartTLS()
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	c, err := tls.Dial("tcp", addr, pinnedTLS(pin(der)))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if c, err = tls.Dial("tcp", addr, pinnedTLS(newSecret())); err == nil {
		c.Close()
		t.Fatal("wrong fingerprint accepted")
	}
}
