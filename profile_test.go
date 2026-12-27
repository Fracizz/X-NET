package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"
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
	dir := t.TempDir()
	load := func() *profile { return readProfile(dir, fakeProtection, fakeProtection) }
	p := load()
	if p.preferences() != (Preferences{Tray: true}) {
		t.Fatal("unexpected startup defaults")
	}
	if err := p.setTray(false); err != nil || load().preferences() != (Preferences{}) {
		t.Fatal("setting not saved", err)
	}
	if err := p.setTray(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("defaults left a file")
	}
	if err := os.WriteFile(p.file, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	p = load()
	if p.preferences().Problem == "" {
		t.Fatal("corrupt file was trusted")
	}
	p.protect = func([]byte) ([]byte, error) { return nil, errors.New("sensitive detail") }
	if err := p.setTray(false); err == nil || err.Error() == "sensitive detail" {
		t.Fatal("unprotected fallback or detailed error")
	}
}

// Someone upgrading from the two-device mode is told to join again. The old
// credentials survive changed settings, so that going back is possible, and
// are erased once the device has started a multi-device network.
func TestRetiredTwoDeviceProfile(t *testing.T) {
	r := newJoinRig(t)
	dir := t.TempDir()
	old := []byte(`{"Remember":true,"Tray":false,"RememberRoutes":true,"Name":"home","Code":"xn1.secret","Shared":["192.168.23.0/24"],"Accepted":null,"Mappings":[{"Remote":"192.168.252.0/24","Local":"10.201.252.0/24"}]}`)
	sealed, _ := fakeProtection(old)
	p := readProfile(dir, fakeProtection, fakeProtection)
	if err := os.WriteFile(p.file, sealed, 0600); err != nil {
		t.Fatal(err)
	}
	p = readProfile(dir, fakeProtection, fakeProtection)
	if got := p.preferences(); got != (Preferences{Retired: true}) {
		t.Fatal("retired network not reported", got)
	}
	if err := p.setTray(true); err != nil {
		t.Fatal(err)
	}
	sealed, err := os.ReadFile(p.file)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := fakeProtection(sealed)
	var before, after map[string]any
	if json.Unmarshal(old, &before) != nil || json.Unmarshal(raw, &after) != nil {
		t.Fatal("unreadable profile")
	}
	for _, key := range []string{"Remember", "RememberRoutes", "Name", "Code", "Shared", "Mappings"} {
		a, _ := json.Marshal(before[key])
		b, _ := json.Marshal(after[key])
		if !bytes.Equal(a, b) {
			t.Fatal("lost", key)
		}
	}
	p.mesh = meshManager{dir: t.TempDir(), open: fakeMeshNetwork}
	t.Cleanup(p.closeMesh)
	r.mesh(p, "join", r.hub.AdminCode())
	if got := readProfile(dir, fakeProtection, fakeProtection).preferences(); got != (Preferences{Tray: true}) {
		t.Fatal("retired credentials kept after joining", got)
	}
}
