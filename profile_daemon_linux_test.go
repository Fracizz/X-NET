package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"x-net/internal/control"
)

// Only for tests/netns.py. This process exercises the desktop profile and
// local CLI with the real adapter. A throwaway key under the temporary test
// directory stands in for Windows DPAPI across process restarts.
func TestProfileDaemon(t *testing.T) {
	if os.Getenv("XNET_PROFILE_TEST") != "1" {
		t.Skip("only for isolated namespace tests")
	}
	home := os.Getenv("XNET_HOME")
	if !filepath.IsAbs(home) {
		t.Fatal("isolated XNET_HOME required")
	}
	dir := filepath.Join(home, "test-profile")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "test.key")
	key, err := os.ReadFile(keyPath)
	first := errors.Is(err, os.ErrNotExist)
	if first {
		key = make([]byte, 32)
		rand.Read(key)
		err = os.WriteFile(keyPath, key, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	g, err := cipher.NewGCMWithRandomNonce(b)
	if err != nil {
		t.Fatal(err)
	}
	d := newDesk()
	p := readProfile(d, dir,
		func(raw []byte) ([]byte, error) { return g.Seal(nil, nil, raw, nil), nil },
		func(data []byte) ([]byte, error) { return g.Open(nil, nil, data, nil) })
	if first {
		if err := p.set(true, true, true); err != nil {
			t.Fatal(err)
		}
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	p.restore()
	defer d.run([]string{"disconnect"})
	if problem := p.preferences().Problem; problem != "" {
		t.Fatal(problem)
	}
	srv, err := control.Serve(home, p.run)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	fmt.Println("ready")
	<-stop
}
