package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// brokenBuild at the end of the program makes the service exit at once.
const brokenBuild = "X-Net broken build"

// The test program registers copies of itself as services. They find their
// name and directory next to the program and never create an adapter.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "service" {
		exe, err := os.Executable()
		if err != nil {
			os.Exit(10)
		}
		dir := filepath.Dir(exe)
		if filepath.Base(dir) == "hub-network" {
			dir = filepath.Dir(dir)
		}
		name, err := os.ReadFile(filepath.Join(dir, "test-name"))
		program, e := os.ReadFile(exe)
		if err != nil || e != nil {
			os.Exit(11)
		}
		if os.Args[2] == runMesh && bytes.HasSuffix(program, []byte(brokenBuild)) {
			os.Exit(12)
		}
		serviceName, serviceRoot = string(name), func() (string, error) { return dir, nil }
		serviceProfile = func() *profile { return &profile{mesh: meshManager{open: fakeMeshNetwork}} }
		if serviceCommand(os.Args[2:]) != nil {
			os.Exit(13)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fileHash(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

// Uses the real service manager under a name of its own.
func TestServiceUpgrade(t *testing.T) {
	if os.Getenv("XNET_TEST_SERVICE") != "1" {
		t.Skip("requires an elevated Windows session and registers a temporary service")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("run elevated")
	}
	dir := filepath.Join(t.TempDir(), "service")
	oldName, oldRoot := serviceName, serviceRoot
	serviceName, serviceRoot = fmt.Sprintf("XNetTunnelTest%d", os.Getpid()), func() (string, error) { return dir, nil }
	t.Cleanup(func() { serviceName, serviceRoot = oldName, oldRoot })
	m, err := mgr.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect()
	if err = upgradeService(os.Args[0]); err == nil || !strings.Contains(err.Error(), "尚未安装") {
		t.Fatal("upgraded a missing service", err)
	}

	r := newJoinRig(t)
	desktop := r.client(t.TempDir())
	joined := r.mesh(desktop, "join", r.hub.AdminCode())
	t.Cleanup(func() {
		for _, name := range []string{serviceName, upgradeServiceName()} {
			if s, err := m.OpenService(name); err == nil {
				_ = stopService(s)
				_ = s.Delete()
				s.Close()
			}
		}
	})
	// Installation creates the directory itself, so the name can only be
	// added between registration and start.
	if err = createServiceDir(dir); err != nil {
		t.Fatal(err)
	}
	store := meshManager{dir: dir}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	exe := serviceBinary(dir)
	for name, content := range map[string]string{"test-name": serviceName, "owner.sid": user.User.Sid.String()} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = saveMesh(store.groupDir(), MeshConfig{}, desktop.mesh.c); err != nil {
		t.Fatal(err)
	}
	desktop.closeMesh()
	if err = copyServiceBinary(exe); err != nil {
		t.Fatal(err)
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{StartType: mgr.StartManual}, "service", runMesh)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 0}}, 60); err != nil {
		t.Fatal(err)
	}
	if err = startService(s); err != nil {
		t.Fatal(err)
	}
	healthy := func() {
		t.Helper()
		st := serviceState(dir)
		if st == nil || st.Mesh == nil || !st.Mesh.Running || st.Mesh.Fingerprint != joined.Fingerprint || st.Version != appVersion {
			t.Fatalf("service unhealthy: %+v", st)
		}
	}
	if err = retryFile(func() error {
		if st := serviceState(dir); st == nil || !st.Mesh.Running {
			return os.ErrDeadlineExceeded
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	healthy()

	build := func(name, suffix string) string {
		b, err := os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), name)
		if err = os.WriteFile(path, append(b, suffix...), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	next := build("next.exe", "second build")
	if err = upgradeService(next); err != nil {
		t.Fatal(err, "\n", readEvents(store.groupDir()))
	}
	healthy()
	if fileHash(t, exe) != fileHash(t, next) {
		t.Fatal("program was not replaced")
	}

	// A version that does not start leaves the previous one running.
	config := fileHash(t, filepath.Join(store.groupDir(), meshFilename))
	broken := build("broken.exe", brokenBuild)
	if err = upgradeService(broken); err == nil || !strings.Contains(err.Error(), "已恢复原版本") {
		t.Fatal("broken version accepted", err)
	}
	healthy()
	if fileHash(t, exe) != fileHash(t, next) || fileHash(t, filepath.Join(store.groupDir(), meshFilename)) != config {
		t.Fatal("previous version not restored")
	}
	// And the next attempt is not blocked by what the failed one left.
	if err = upgradeService(next); err != nil {
		t.Fatal(err)
	}
	healthy()
	if _, err = m.OpenService(upgradeServiceName()); err == nil {
		t.Fatal("temporary service left behind")
	}
	files := upgradePaths(dir)
	for _, path := range []string{files.worker, files.next, files.previous, files.result} {
		if fileExists(path) {
			t.Error("left behind", path)
		}
	}
	if log := readEvents(store.groupDir()); !strings.Contains(log, "服务升级失败") || !strings.Contains(log, "服务已升级") {
		t.Error(log)
	}

	// Uninstalling hands the network back and removes logs as well.
	if err = os.Remove(filepath.Join(dir, "test-name")); err != nil {
		t.Fatal(err)
	}
	if err = desktop.removeService(m, dir); err != nil {
		t.Fatal(err)
	}
	if fileExists(dir) || !desktop.mesh.managed {
		t.Fatal("uninstall incomplete")
	}
	if st, err := s.Query(); err == nil && st.State != svc.Stopped {
		t.Fatal("service still running")
	}
}

func TestUpgradeAcceptance(t *testing.T) {
	good := func() *State {
		return &State{Version: appVersion, Mesh: &MeshView{Managed: true, Running: true, VirtualReady: true, Address: "10.89.0.1", Relays: []MeshRelayView{{Online: true}}}}
	}
	if err := upgraded(good(), good()); err != nil {
		t.Fatal(err)
	}
	if err := upgraded(nil, &State{Version: appVersion}); err != nil {
		t.Fatal("service that was stopped before", err)
	}
	stopped := good()
	stopped.Mesh.Running, stopped.Mesh.VirtualReady, stopped.Mesh.Relays = false, false, nil
	if err := upgraded(stopped, stopped); err != nil {
		t.Fatal("network the user had stopped", err)
	}
	for name, change := range map[string]func(*State){
		"version":  func(s *State) { s.Version = "0.1" },
		"no mesh":  func(s *State) { s.Mesh = nil },
		"identity": func(s *State) { s.Mesh.Managed = false },
		"address":  func(s *State) { s.Mesh.Address = "10.89.0.2" },
		"stopped":  func(s *State) { s.Mesh.Running = false },
		"adapter":  func(s *State) { s.Mesh.VirtualReady = false },
		"hub":      func(s *State) { s.Mesh.Relays[0].Online = false },
	} {
		s := good()
		change(s)
		if upgraded(good(), s) == nil {
			t.Error("accepted", name)
		}
	}
}
