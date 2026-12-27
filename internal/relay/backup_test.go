package relay

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRestore(t *testing.T) {
	const host = "hub.example.com:16004"
	dir := t.TempDir()
	path, copy := filepath.Join(dir, "hub.json"), filepath.Join(dir, "copy.json")
	if _, err := Backup(path, copy); err == nil || fileExists(path+".lock") {
		t.Fatal("backed up a missing identity", err)
	}
	h, err := Load(path, host)
	if err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(path)
	s, err := Backup(path, copy)
	if err != nil || s.Pin != h.Pin {
		t.Fatal(s, err)
	}
	if b, _ := os.ReadFile(copy); !bytes.Equal(b, original) {
		t.Fatal("backup differs")
	}
	if _, err = Backup(path, copy); err == nil {
		t.Fatal("overwrote an existing backup")
	}

	// Another Hub took the place of the lost one.
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	other, err := Load(path, host)
	if err != nil || other.Pin == h.Pin {
		t.Fatal("expected a new identity", err)
	}
	replaced, _ := os.ReadFile(path)
	bad := filepath.Join(dir, "bad.json")
	for _, raw := range []string{"", "{}", `{"Key":"AAAA"}`} {
		if err = os.WriteFile(bad, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err = Restore(path, bad); err == nil {
			t.Fatal("restored an invalid file", raw)
		}
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, replaced) {
		t.Fatal("a refused restore changed the identity")
	}
	s, kept, err := Restore(path, copy)
	if err != nil || s.Pin != h.Pin {
		t.Fatal(s, err)
	}
	if b, _ := os.ReadFile(kept); !bytes.Equal(b, replaced) {
		t.Fatal("previous identity lost")
	}
	again, err := Load(path, host)
	if err != nil || again.Pin != h.Pin || again.AdminCode() != h.AdminCode() {
		t.Fatal("identity not restored", err)
	}
	// The Hub that was running during the restore must not overwrite it.
	other.mu.Lock()
	err = other.saveGroup(nil, nil, newSecret())
	other.mu.Unlock()
	if err == nil {
		t.Fatal("stale Hub overwrote the restored identity")
	}
	// Restoring to a new machine has nothing to keep.
	if _, kept, err = Restore(filepath.Join(dir, "new.json"), copy); err != nil || kept != "" {
		t.Fatal(kept, err)
	}
}

func fileExists(path string) bool { _, err := os.Stat(path); return err == nil }
