package main

import (
	"bytes"
	"image/png"
	"os"
	"testing"
)

func TestWindowsProfile(t *testing.T) {
	raw := []byte("synthetic credential for Windows test")
	cipher, err := protectProfile(raw)
	if err != nil || bytes.Contains(cipher, raw) {
		t.Fatalf("DPAPI protect: %v", err)
	}
	b, err := unprotectProfile(cipher)
	if err != nil || !bytes.Equal(b, raw) {
		t.Fatalf("DPAPI read: %v", err)
	}
	cipher[len(cipher)/2] ^= 1
	if _, err := unprotectProfile(cipher); err == nil {
		t.Fatal("tampered profile accepted")
	}
}

func TestTrayImage(t *testing.T) {
	cfg, err := png.DecodeConfig(bytes.NewReader(iconFrame(appIcons, 32)))
	if err != nil || cfg.Width != 32 || cfg.Height != 32 {
		t.Fatal("invalid tray icon")
	}
}

func TestServiceDPAPISeparation(t *testing.T) {
	raw := []byte("synthetic service credential")
	enc, err := protectBlob(raw, true, true)
	if err != nil || bytes.Contains(enc, raw) {
		t.Fatal("unprotected service credential")
	}
	data, err := protectBlob(enc, false, true)
	if err != nil || !bytes.Equal(data, raw) {
		t.Fatal("invalid service credential")
	}
	if _, err := unprotectProfile(enc); err == nil {
		t.Fatal("service blob accepted as desktop profile")
	}
	user, err := protectProfile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := protectBlob(user, false, true); err == nil {
		t.Fatal("desktop profile accepted by service")
	}
}

func TestWindowsHubLoginRestart(t *testing.T) {
	dir := t.TempDir()
	h := testDesktopHub(t)
	var m, fresh hubManager
	m.initStore(dir, protectProfile, unprotectProfile)
	if _, err := m.login(t.Context(), h.AdminCode(), true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(m.file)
	if err != nil || bytes.Contains(data, []byte(h.AdminCode())) {
		t.Fatal("unprotected credential", err)
	}
	if !fresh.initStore(dir, protectProfile, unprotectProfile) {
		t.Fatal("missing saved credential")
	}
	if _, err = fresh.manage(t.Context(), "status"); err != nil {
		t.Fatal(err)
	}
	if err = fresh.logout(); err != nil {
		t.Fatal(err)
	}
}
