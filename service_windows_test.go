package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"

	"x-net/internal/relay"
)

// Exercise the service handler with test-only credentials, without registering
// a real service. A non-TLS listener prevents a successful join or adapter start.
func TestServiceHandler(t *testing.T) {
	dir := t.TempDir()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			c.Close()
		}
	}()
	h, err := relay.Load(filepath.Join(dir, "test-hub.json"), listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	p := &profile{file: filepath.Join(dir, "tunnel.dpapi"), protect: func(b []byte) ([]byte, error) { return protectBlob(b, true, true) }}
	s := savedProfile{Remember: true, Name: "isolated", Code: h.Codes[0].String()}
	if err := p.save(s); err != nil {
		t.Fatal(err)
	}
	requests := make(chan svc.ChangeRequest, 1)
	defer close(requests)
	changes := make(chan svc.Status, 4)
	done := make(chan uint32, 1)
	go func() { _, code := serveTunnel(dir, requests, changes); done <- code }()
	expect := func(want svc.State) {
		t.Helper()
		select {
		case st := <-changes:
			if st.State != want {
				t.Fatalf("got %v, want %v", st.State, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("SCM state timeout")
		}
	}
	expect(svc.Running)
	file := filepath.Join(dir, "status.json")
	st := ServiceStatus{Running: true}
	st.readReport(file, uint32(os.Getpid()))
	if st.Address != h.Codes[0].Address().String() || st.Phase == "online" {
		t.Fatal("wrong service report")
	}
	requests <- svc.ChangeRequest{Cmd: svc.Interrogate}
	expect(svc.Running)
	requests <- svc.ChangeRequest{Cmd: svc.Shutdown}
	expect(svc.StopPending)
	select {
	case code := <-done:
		if code != 0 {
			t.Fatal("handler failure", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("handler shutdown timeout")
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale status")
	}
	if err := os.Remove(p.file); err != nil {
		t.Fatal(err)
	}
	if _, code := serveTunnel(dir, requests, changes); code != 2 {
		t.Fatal("missing snapshot accepted")
	}
}
