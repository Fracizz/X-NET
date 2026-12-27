package main

import (
	"errors"
	"io"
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

func TestServiceScope(t *testing.T) {
	root, err := serviceDir()
	if err != nil {
		t.Fatal(err)
	}
	if !machineScope((&meshManager{dir: root}).groupDir()) || machineScope((&meshManager{dir: t.TempDir()}).groupDir()) {
		t.Fatal("wrong key scope")
	}
	for _, args := range [][]string{nil, {"mesh"}, {"join", "a", "xn1."}, {"disconnect"}, {"mesh", "init", "a", "10.89.0.1"}, {"mesh", "relay", "add", "x"}, {"mesh", "add", "x"}} {
		if serviceAccepts(args) {
			t.Fatal("service accepts", args)
		}
	}
}

// Run the service on a copy of a joined device, control it, then hand the
// network back. No service is registered and no adapter is created.
func TestMeshServiceLifecycle(t *testing.T) {
	r := newJoinRig(t)
	desktop := r.client(t.TempDir())
	joined := r.mesh(desktop, "join", r.hub.AdminCode())
	dir := t.TempDir()
	if err := saveMesh((&meshManager{dir: dir}).groupDir(), MeshConfig{}, desktop.mesh.c); err != nil {
		t.Fatal(err)
	}
	desktop.closeMesh()

	var call func([]string) (any, error)
	service := &profile{d: newDesk(), mesh: meshManager{open: fakeMeshNetwork}}
	requests, changes := make(chan svc.ChangeRequest, 1), make(chan svc.Status, 4)
	done := make(chan uint32, 1)
	go func() {
		_, code := serveMesh(service, dir, func(handle func([]string) (any, error)) (io.Closer, error) {
			call = handle
			return io.NopCloser(nil), nil
		}, requests, changes)
		done <- code
	}()
	if st := <-changes; st.State != svc.Running {
		t.Fatal(st)
	}
	v, err := call([]string{"status"})
	if err != nil {
		t.Fatal(err)
	}
	st := v.(State)
	if st.Version != appVersion || st.Mesh == nil || !st.Mesh.Running || st.Mesh.Fingerprint != joined.Fingerprint {
		t.Fatal("service did not resume the network", st.Mesh)
	}
	if _, err = call([]string{"mesh", "rename", "机房电脑"}); err != nil {
		t.Fatal(err)
	}
	if _, err = call([]string{"mesh", "share", "all", "192.168.77.0/24"}); err != nil {
		t.Fatal(err)
	}
	if _, err = call([]string{"mesh", "init", "x", "10.89.0.9"}); err == nil {
		t.Fatal("manual network accepted by service")
	}
	requests <- svc.ChangeRequest{Cmd: svc.Stop}
	if st := <-changes; st.State != svc.StopPending {
		t.Fatal(st)
	}
	if code := <-done; code != 0 || service.mesh.net != nil {
		t.Fatal("service did not stop cleanly", code)
	}
	if err = desktop.reclaimMesh(dir); err != nil {
		t.Fatal(err)
	}
	if err = desktop.resumeMesh(); err != nil {
		t.Fatal(err)
	}
	back := r.mesh(desktop, "status")
	if !back.Running || back.Name != "机房电脑" || back.Fingerprint != joined.Fingerprint || len(back.SharedAll) != 1 {
		t.Fatal("changes made through the service were lost", back)
	}
}
