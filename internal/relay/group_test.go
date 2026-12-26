package relay

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"x-net/internal/meshrelay"
	"x-net/internal/wire"
)

func TestGroupEnrollment(t *testing.T) {
	h := managedHub(t)
	ctx := t.Context()
	code := operation(t, h, "group").Invite
	if code != h.GroupCode() || !ValidGroupCode(code) {
		t.Fatal("missing group code")
	}
	for _, bad := range []string{h.AdminCode(), h.Codes[0].String(), code[:len(code)-3]} {
		if ValidGroupCode(bad) {
			t.Fatal("accepted wrong credential")
		}
	}
	if _, err := Manage(ctx, code, "status"); err == nil {
		t.Fatal("group credential granted administration")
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
	if len(first) != 1 || !slices.Equal(first, sync("电脑", code, false)) {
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
	if !slices.Equal(status.Members, second) || status.Invite != "" || strings.Contains(string(raw), h.group) || strings.Contains(string(raw), enc.EncodeToString(token)) {
		t.Fatal("wrong public status")
	}
	operation(t, h, "rotate-a")
	reloaded, err := Load(h.path, h.Codes[0].Host)
	if err != nil || !slices.Equal(reloaded.roster(), second) || reloaded.GroupCode() != code || !reloaded.AllowRelay(key, token) {
		t.Fatal("identity lost on rotation/restart")
	}
	if len(sync("", "", true)) != 0 || h.AllowRelay(key, token) {
		t.Fatal("leave did not revoke device")
	}
}

func TestGroupConcurrentCapacity(t *testing.T) {
	h := managedHub(t)
	code := h.GroupCode()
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
