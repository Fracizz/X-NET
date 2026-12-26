package main

import (
	"bytes"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"x-net/internal/relay"
)

func TestServiceSnapshot(t *testing.T) {
	h, err := relay.Load(filepath.Join(t.TempDir(), "hub.json"), "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	cfg := savedProfile{
		Name: "office", Code: h.Codes[0].String(),
		Shared:   []Prefix{netip.MustParsePrefix("192.168.252.0/24")},
		Accepted: []Prefix{netip.MustParsePrefix("192.168.111.0/24")},
	}
	cfg.Mappings = []Mapping{{Remote: cfg.Accepted[0], Local: netip.MustParsePrefix("10.201.111.0/24")}}
	if _, err := serviceSnapshot(cfg); err == nil {
		t.Fatal("service accepted unremembered profile")
	}
	cfg.Remember = true
	bare, err := serviceSnapshot(cfg)
	if err != nil || len(bare.Shared)+len(bare.Accepted)+len(bare.Mappings) != 0 {
		t.Fatal("service accepted implicit grants")
	}
	cfg.RememberRoutes = true
	saved, err := serviceSnapshot(cfg)
	if err != nil || len(saved.Shared) != 1 || len(saved.Accepted) != 1 || len(saved.Mappings) != 1 {
		t.Fatal("explicit grants missing")
	}
	cfg.Mappings[0].Local = cfg.Shared[0]
	if _, err := serviceSnapshot(cfg); err == nil {
		t.Fatal("service accepted overlapping aliases")
	}
	cfg.Code = "invalid"
	if _, err := serviceSnapshot(cfg); err == nil {
		t.Fatal("service accepted invalid identity")
	}
}

func TestServiceReport(t *testing.T) {
	d := newDesk()
	d.state = State{Phase: "online", Address: "10.88.0.1", PeerAddress: "10.88.0.2", Path: "direct", VirtualReady: true, Name: "sensitive", PeerName: "sensitive", Problem: "sensitive", Hub: "sensitive"}
	b, err := json.Marshal(networkReport(d, 23))
	if err != nil || bytes.Contains(b, []byte("sensitive")) {
		t.Fatal("private fields in service report")
	}
	f := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(f, b, 0600); err != nil {
		t.Fatal(err)
	}
	var s ServiceStatus
	s.readReport(f, 23)
	if s.Phase != "" {
		t.Fatal("accepted stopped service")
	}
	s.Running = true
	s.readReport(f, 24)
	if s.Phase != "" {
		t.Fatal("accepted stale process report")
	}
	s.readReport(f, 23)
	if s.Phase != "online" || s.Address != "10.88.0.1" || s.Path != "direct" {
		t.Fatal("wrong runtime status")
	}
}
