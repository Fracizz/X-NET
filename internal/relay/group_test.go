package relay

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"x-net/internal/meshrelay"
	"x-net/internal/wire"
)

func TestGroupEnrollment(t *testing.T) {
	h := managedHub(t)
	ctx := t.Context()
	code := h.AdminCode()
	if !ValidGroupCode(code) {
		t.Fatal("missing group code")
	}
	for _, bad := range []string{"xnh1." + code[5:], h.Codes[0].String(), code[:len(code)-3]} {
		if ValidGroupCode(bad) {
			t.Fatal("accepted wrong credential")
		}
	}
	_, key, err := wire.Generate()
	if err != nil {
		t.Fatal(err)
	}
	device, err := NewDeviceCode(code)
	if err != nil {
		t.Fatal(err)
	}
	sync := func(name, invite string, leave bool) []Member {
		t.Helper()
		v, e := SyncGroup(ctx, device, key, name, invite, leave)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if _, err := SyncGroup(ctx, device, key, "no invite", "", false); err == nil {
		t.Fatal("missing invitation accepted")
	}
	if _, err := SyncGroup(ctx, device, [32]byte{}, "bad key", code, false); err == nil {
		t.Fatal("invalid key allowed")
	}
	if _, err := SyncGroup(ctx, device, key, strings.Repeat("家", 33), code, false); err == nil {
		t.Fatal("invalid name allowed")
	}
	first := sync("电脑", code, false)
	if len(first) != 1 || !first[0].Admin || !slices.Equal(first, sync("电脑", code, false)) {
		t.Fatal("duplicate registration")
	}
	_, _, token, _ := meshrelay.DeviceCredentials(device)
	if !h.AllowRelay(key, token) || h.AllowRelay([32]byte{}, token) {
		t.Fatal("relay authorization not bound to device")
	}
	imposter, _ := NewDeviceCode(code)
	for _, leave := range []bool{true, false} {
		if _, err := SyncGroup(ctx, imposter, key, "假冒", code, leave); err == nil {
			t.Fatal("invite allowed impersonation")
		}
	}
	second := sync("公司", "", false)
	if len(second) != 1 || second[0].Address != first[0].Address || second[0].Name != "公司" {
		t.Fatal("rename changed identity")
	}
	status := operation(t, h, "status")
	raw, _ := json.Marshal(status)
	if !slices.Equal(status.Members, second) || status.Invite != "" || strings.Contains(string(raw), h.admin) || strings.Contains(string(raw), enc.EncodeToString(token)) {
		t.Fatal("wrong public status")
	}
	operation(t, h, "rotate-a")
	reloaded, err := Load(h.path, h.Codes[0].Host)
	if err != nil || !slices.Equal(reloaded.roster(), second) || reloaded.AdminCode() != code || !reloaded.AllowRelay(key, token) {
		t.Fatal("identity lost on rotation/restart")
	}
	if len(sync("", "", true)) != 0 || h.AllowRelay(key, token) {
		t.Fatal("leave did not revoke device")
	}
}

func TestGroupConcurrentCapacity(t *testing.T) {
	h := managedHub(t)
	code := h.AdminCode()
	var wg sync.WaitGroup
	for range maxMembers {
		wg.Go(func() {
			device, _ := NewDeviceCode(code)
			_, key, _ := wire.Generate()
			if _, err := SyncGroup(t.Context(), device, key, "同名设备", code, false); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	status := operation(t, h, "status")
	if len(status.Members) != maxMembers {
		t.Fatal("membership lost")
	}
	for i, m := range status.Members {
		if m.Address != groupAddress(i) {
			t.Fatal("unexpected address")
		}
	}
	device, _ := NewDeviceCode(code)
	_, key, _ := wire.Generate()
	if _, err := SyncGroup(t.Context(), device, key, "超额", code, false); err == nil {
		t.Fatal("exceeded network capacity")
	}
}

func TestGroupAdminRotationAndRemoval(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	h, err := Load(filepath.Join(t.TempDir(), "hub.json"), srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Config.TLSConfig = h.TLS
	h.AttachRelay(srv.Config)
	srv.TLS = srv.Config.TLSConfig
	srv.StartTLS()
	defer srv.Close()
	code := h.AdminCode()
	device, _ := NewDeviceCode(code)
	_, key, _ := wire.Generate()
	ctx := t.Context()
	members, err := SyncGroup(ctx, device, key, "office", code, false)
	if err != nil {
		t.Fatal(err)
	}
	action := members[0].RemoveAction()
	client := meshrelay.Start(ctx, device, key, func([32]byte, []byte) {})
	online := func(want bool) {
		t.Helper()
		stop := time.Now().Add(4 * time.Second)
		for client.Online() != want {
			if time.Now().After(stop) {
				t.Fatalf("relay online != %v", want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	online(true)
	rotated := operation(t, h, "rotate-admin")
	if rotated.Invite == code || !ValidGroupCode(rotated.Invite) || !rotated.GroupAdmin || rotated.LastSeen[members[0].Address.String()] <= 0 {
		t.Fatal("missing rotation or presence")
	}
	if _, err = SyncGroup(ctx, device, key, "", "", false); err != nil || !client.Online() {
		t.Fatal("rotation disrupted existing member")
	}
	other, _ := NewDeviceCode(code)
	_, key2, _ := wire.Generate()
	if _, err = SyncGroup(ctx, other, key2, "office", code, false); err == nil {
		t.Fatal("retired invitation accepted")
	}
	if _, err = Manage(ctx, code, action); err == nil {
		t.Fatal("non-admin could remove device")
	}
	result := operation(t, h, action)
	if len(result.Members) != 0 || result.Invite != "" || len(result.LastSeen) != 0 {
		t.Fatal("stale member state")
	}
	online(false)
	if _, err = SyncGroup(ctx, device, key, "", "", false); !errors.Is(err, ErrDeviceRemoved) {
		t.Fatal("old device still authorized", err)
	}
	updated, err := SyncGroup(ctx, other, key2, "office", rotated.Invite, false)
	if err != nil || updated[0].Address != members[0].Address {
		t.Fatal("address not reclaimed", err)
	}
	if _, err = Manage(ctx, h.AdminCode(), action); !errors.Is(err, errStaleMember) {
		t.Fatal("stale confirmation succeeded")
	}
	h2, err := Load(h.path, h.Codes[0].Host)
	if err != nil || h2.AdminCode() != rotated.Invite || !slices.Equal(updated, h2.roster()) || h2.members[0].LastSeen == 0 {
		t.Fatal("restart lost management changes", err)
	}
}
