//go:build !windows

package control

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestPrivate(t *testing.T) {
	dir := t.TempDir()
	private, err := checkedDir(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(private, 0755); err != nil {
		t.Fatal(err)
	}
	handler := func([]string) (any, error) { return nil, nil }
	if ln, err := Serve(dir, handler); err == nil {
		ln.Close()
		t.Fatal("accepted public IPC directory")
	}
	if err = os.Chmod(private, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(private, "ctl")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	ln, err := Serve(dir, handler)
	if err != nil {
		t.Fatal(err)
	}
	if err = ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("left socket file")
	}
	if _, err = Call(dir, nil); err == nil {
		t.Fatal("closed endpoint reachable")
	}
	if err = os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if ln, err = Serve(dir, handler); err == nil {
		ln.Close()
		t.Fatal("overwrote non-socket file")
	}
}
