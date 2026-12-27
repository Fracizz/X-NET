package main

import (
	"io"
	"testing"

	"golang.org/x/sys/windows/svc"
)

func TestServiceScope(t *testing.T) {
	root, err := serviceDir()
	if err != nil {
		t.Fatal(err)
	}
	if !machineScope((&meshManager{dir: root}).groupDir()) || machineScope((&meshManager{dir: t.TempDir()}).groupDir()) {
		t.Fatal("wrong key scope")
	}
	for _, args := range [][]string{nil, {"mesh"}, {"join", "a", "xn1."}, {"disconnect"}, {"share", "192.168.1.0/24"}, {"mesh", "init", "a", "10.89.0.1"}, {"mesh", "relay", "add", "x"}, {"mesh", "add", "x"}} {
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
	service := &profile{mesh: meshManager{open: fakeMeshNetwork}}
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
