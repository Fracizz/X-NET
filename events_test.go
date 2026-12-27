package main

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"x-net/internal/wire"
)

func logTo(t *testing.T, dir string) {
	previous := events
	l := openEvents(dir)
	t.Cleanup(func() { events = previous; l.Close() })
}

func TestEventRotation(t *testing.T) {
	dir := t.TempDir()
	logTo(t, dir)
	line := strings.Repeat("x", 1000)
	for i := range 3 * eventLimit / 1000 {
		events.Info(line, "n", i)
	}
	events.Info("最后一行")
	for _, name := range []string{eventFile, eventFile + ".1"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Size() > eventLimit {
			t.Fatal(name, info, err)
		}
	}
	files, _ := os.ReadDir(dir)
	got := readEvents(dir)
	if len(files) != 2 || len(got) > eventTail || !strings.HasPrefix(got, "time=") || !strings.Contains(got, "最后一行") {
		t.Fatal(len(files), len(got))
	}
}

// The report is meant to be sent to other people.
func TestDiagnosisHasNoSecrets(t *testing.T) {
	r := newJoinRig(t)
	dir := t.TempDir()
	logTo(t, dir)
	admin := r.client(dir)
	r.mesh(admin, "join", r.hub.AdminCode())
	invite := r.invite(admin)
	guest := r.client(t.TempDir())
	r.mesh(guest, "join", invite)
	r.fails(guest, "", "join", invite)
	value, err := admin.dispatch([]string{"diagnose"})
	if err != nil {
		t.Fatal(err)
	}
	text := value.(string)
	for _, want := range []string{appVersion, `"Address": "10.89.0.1"`, "网络已启动", r.host} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	c := admin.mesh.c
	pub, _ := wire.Public(c.Private)
	for _, secret := range []string{"xna1.", "xni1.", "xnr1.", "xnp1.", c.Relays[0], hex.EncodeToString(c.Private[:]), hex.EncodeToString(pub[:])} {
		if strings.Contains(text, secret) {
			t.Fatal("report contains a credential")
		}
	}
	path := filepath.Join(dir, "report.txt")
	if err = writeDiagnosis(path, text); err != nil {
		t.Fatal(err)
	}
	if writeDiagnosis(path, "other") == nil {
		t.Fatal("overwrote an existing file")
	}
}
