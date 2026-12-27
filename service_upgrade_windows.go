package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"x-net/internal/control"
)

// Replacing the program interrupts the network for a moment. Whoever asked for
// it may be connected through that very network, and everything started from
// their session can end with it. A temporary service therefore does the work.
// It either finishes or puts the previous version back.
const runUpgrade = "run-upgrade"

func upgradeServiceName() string { return serviceName + "Upgrade" }

// All files of an upgrade live next to the service's identity. That directory
// is private to SYSTEM and administrators, and uninstalling removes it.
type upgradeFiles struct{ worker, next, previous, result string }

func upgradePaths(dir string) upgradeFiles {
	group := (&meshManager{dir: dir}).groupDir()
	return upgradeFiles{
		worker: filepath.Join(group, "x-net-upgrade.exe"), next: filepath.Join(group, "x-net-service.next"),
		previous: filepath.Join(group, "x-net-service.previous"), result: filepath.Join(group, "upgrade.json"),
	}
}

type upgradeResult struct{ Error string }

func copyBinary(source, dest string) error {
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, f)
	return errors.Join(err, out.Sync(), out.Close())
}

// checkService returns the registered service if it is ours to change.
func checkService(m *mgr.Mgr, dir string) (*mgr.Service, error) {
	s, err := m.OpenService(serviceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil, errors.New("尚未安装开机服务")
	}
	if err != nil {
		return nil, err
	}
	cfg, err := s.Config()
	switch want := syscall.EscapeArg(serviceBinary(dir)) + " service "; {
	case err != nil:
	case strings.EqualFold(cfg.BinaryPathName, want+runRetired):
		err = errors.New("旧版双端网络的服务不能升级，请先卸载，再加入多设备网络")
	case !strings.EqualFold(cfg.BinaryPathName, want+runMesh):
		err = errors.New("服务路径与 X-Net 不符，已取消操作")
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// upgradeService replaces the boot service's program with source, normally
// this executable. The identity, grants and registration stay in place.
func upgradeService(source string) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("请以管理员身份运行 X-Net 来升级 Windows 服务")
	}
	dir, err := serviceDir()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	target, err := checkService(m, dir)
	if err != nil {
		return err
	}
	target.Close()
	if !sameInstaller(dir) {
		return errors.New("请使用安装该服务的 Windows 管理员账户升级")
	}
	files := upgradePaths(dir)
	if old, err := m.OpenService(upgradeServiceName()); err == nil {
		st, err := old.Query()
		if err == nil && st.State != svc.Stopped {
			err = errors.New("另一项升级正在进行，请稍候")
		}
		if err == nil {
			err = old.Delete()
		}
		old.Close()
		if err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return err
		}
	}
	if err = removeFiles(files.worker, files.result); err != nil {
		return fmt.Errorf("无法清理上次升级的文件：%w", err)
	}
	if err = copyBinary(source, files.worker); err != nil {
		return fmt.Errorf("无法准备新版本：%w", err)
	}
	var worker *mgr.Service
	for i := 0; ; i++ {
		worker, err = m.CreateService(upgradeServiceName(), files.worker, mgr.Config{
			DisplayName: "X-Net Tunnel Upgrade", Description: "临时服务，升级完成后自动删除", StartType: mgr.StartManual, ErrorControl: mgr.ErrorNormal,
		}, "service", runUpgrade)
		// A deleted registration goes away once its last handle is closed.
		if err == nil || i == 20 || !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return errors.Join(err, os.Remove(files.worker))
	}
	defer worker.Close()
	if err = worker.Start(); err != nil {
		return errors.Join(fmt.Errorf("无法启动升级：%w", err), worker.Delete(), os.Remove(files.worker))
	}
	for until := time.Now().Add(3 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		st, err := worker.Query()
		if err != nil {
			return err
		}
		if st.State == svc.Stopped {
			break
		}
		if time.Now().After(until) {
			return errors.New("升级仍在后台进行，请稍后查看服务状态")
		}
	}
	raw, err := os.ReadFile(files.result)
	var result upgradeResult
	if err == nil {
		err = json.Unmarshal(raw, &result)
	}
	if err != nil {
		return fmt.Errorf("升级程序意外退出，请检查服务状态：%w", err)
	}
	// The worker's own file stays locked for a moment. A later upgrade or
	// uninstall removes it otherwise.
	_ = retryFile(func() error { return removeFiles(files.worker, files.result) })
	if result.Error != "" {
		return errors.New(result.Error)
	}
	return nil
}

// retryFile waits for Windows to release the image of a process that ended.
func retryFile(work func() error) (err error) {
	for range 40 {
		if err = work(); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

type upgradeWorker struct{}

func (upgradeWorker) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	// Stop requests are not accepted: a half-finished replacement would leave
	// the machine without its network.
	changes <- svc.Status{State: svc.Running}
	done := make(chan error, 1)
	go func() { done <- runServiceUpgrade() }()
	for {
		select {
		case req := <-requests:
			if req.Cmd == svc.Interrogate {
				changes <- req.CurrentStatus
			}
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		}
	}
}

// runServiceUpgrade runs as LocalSystem in the temporary service.
func runServiceUpgrade() error {
	dir, err := serviceDir()
	if err != nil {
		return err
	}
	log := openEvents((&meshManager{dir: dir}).groupDir())
	defer log.Close()
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	err = replaceService(m, dir)
	var result upgradeResult
	if err != nil {
		result.Error = err.Error()
		events.Error("服务升级失败", "version", appVersion, "error", err)
	} else {
		events.Info("服务已升级", "version", appVersion)
	}
	raw, _ := json.Marshal(result)
	err = errors.Join(err, os.WriteFile(upgradePaths(dir).result, raw, 0600))
	if s, e := m.OpenService(upgradeServiceName()); e == nil {
		_ = s.Delete()
		s.Close()
	}
	return err
}

func replaceService(m *mgr.Mgr, dir string) error {
	s, err := checkService(m, dir)
	if err != nil {
		return err
	}
	defer s.Close()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	exe, files := serviceBinary(dir), upgradePaths(dir)
	if err = removeFiles(files.next, files.previous); err != nil {
		return err
	}
	// Everything that can fail for lack of space happens before the stop.
	if err = errors.Join(copyBinary(self, files.next), copyBinary(exe, files.previous)); err != nil {
		return errors.Join(fmt.Errorf("无法准备升级，服务未更改：%w", err), removeFiles(files.next, files.previous))
	}
	before := serviceState(dir)
	config := filepath.Join((&meshManager{dir: dir}).groupDir(), meshFilename)
	if err = stopService(s); err != nil {
		return errors.Join(fmt.Errorf("无法停止服务，未更改：%w", err), startService(s), removeFiles(files.next, files.previous))
	}
	saved, err := os.ReadFile(config)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.Join(err, startService(s), removeFiles(files.next, files.previous))
	}
	// Rename replaces the file in one step, so a power failure never leaves
	// the registration without a program.
	if err = retryFile(func() error { return os.Rename(files.next, exe) }); err != nil {
		return errors.Join(fmt.Errorf("无法替换服务程序，未更改：%w", err), startService(s), removeFiles(files.next, files.previous))
	}
	if err = startService(s); err == nil {
		err = waitUpgraded(dir, before)
	}
	if err == nil {
		return removeFiles(files.previous)
	}
	err = fmt.Errorf("新版本未能正常运行，已恢复原版本：%w", err)
	// Recovery actions may be restarting the failed version meanwhile.
	restore := retryFile(func() error {
		if e := stopService(s); e != nil {
			return e
		}
		return os.Rename(files.previous, exe)
	})
	if restore == nil && saved != nil {
		// An older version cannot read a configuration written by a newer one.
		restore = os.WriteFile(config, saved, 0600)
	}
	if e := errors.Join(restore, startService(s)); e != nil {
		return fmt.Errorf("升级失败，且未能恢复原版本，请在「设置」重新安装服务：%w", errors.Join(err, e))
	}
	return err
}

func startService(s *mgr.Service) error {
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	return waitService(s, svc.Running)
}

// serviceState is nil if the service does not answer.
func serviceState(dir string) *State {
	raw, err := control.CallService(dir, []string{"status"})
	var s State
	if err != nil || json.Unmarshal(raw, &s) != nil {
		return nil
	}
	return &s
}

// waitUpgraded requires the new version to do everything the old one did:
// answer, run the network with its adapter, and reach the relay.
func waitUpgraded(dir string, before *State) error {
	const limit = 45 * time.Second
	err := errors.New("服务没有响应")
	for until := time.Now().Add(limit); time.Now().Before(until); time.Sleep(300 * time.Millisecond) {
		now := serviceState(dir)
		if now == nil {
			continue
		}
		if err = upgraded(before, now); err == nil {
			return nil
		}
	}
	return err
}

func upgraded(before, now *State) error {
	if now.Version != appVersion {
		return errors.New("服务版本未更新")
	}
	if before == nil || before.Mesh == nil {
		return nil
	}
	online := func(m *MeshView) bool {
		for _, r := range m.Relays {
			if r.Online {
				return true
			}
		}
		return false
	}
	old, m := before.Mesh, now.Mesh
	switch {
	case m == nil || old.Managed && !m.Managed || old.Address != m.Address:
		return errors.New("网络身份未恢复")
	case old.Running && !m.Running:
		return errors.New("网络未启动：" + m.Problem)
	case old.VirtualReady && !m.VirtualReady:
		return errors.New("虚拟网卡未就绪：" + m.Problem)
	case online(old) && !online(m):
		return errors.New("未能重新连接 Hub")
	}
	return nil
}
