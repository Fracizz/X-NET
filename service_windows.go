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
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"x-net/internal/control"
)

const serviceName = "XNetTunnel"

func serviceDir() (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "X-Net Tunnel"), nil
}

func serviceBinary(dir string) string { return filepath.Join(dir, "x-net-service.exe") }

func queryService() (ServiceStatus, error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return ServiceStatus{}, err
	}
	defer windows.CloseServiceHandle(scm)
	handle, err := windows.OpenService(scm, windows.StringToUTF16Ptr(serviceName), windows.SERVICE_QUERY_STATUS)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return ServiceStatus{State: "未安装"}, nil
	}
	if err != nil {
		return ServiceStatus{}, err
	}
	s := mgr.Service{Name: serviceName, Handle: handle}
	defer s.Close()
	q, err := s.Query()
	if err != nil {
		return ServiceStatus{}, err
	}
	state := "状态变更中"
	switch q.State {
	case svc.Stopped:
		state = "已停止"
	case svc.Running:
		state = "运行中"
	case svc.StartPending:
		state = "正在启动"
	case svc.StopPending:
		state = "正在停止"
	}
	status := ServiceStatus{Installed: true, Running: q.State == svc.Running, State: state}
	if status.Running && windows.GetCurrentProcessToken().IsElevated() {
		if dir, e := serviceDir(); e == nil && sameInstaller(dir) {
			status.readReport(filepath.Join(dir, "status.json"), q.ProcessId)
		}
	}
	return status, nil
}

func sameInstaller(dir string) bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	owner, err := os.ReadFile(filepath.Join(dir, "owner.sid"))
	return err == nil && string(owner) == user.User.Sid.String()
}

func desktopAllowed() error {
	st, err := queryService()
	if err != nil {
		return fmt.Errorf("检查 Windows 服务失败：%w", err)
	}
	if st.Installed {
		return errors.New("Windows 服务已接管组网，请先在设置中卸载服务")
	}
	return nil
}

func (p *Panel) ServiceStatus() (ServiceStatus, error) { return queryService() }
func (p *Panel) ServiceAction(action string) (ServiceStatus, error) {
	return p.profile.changeService(action)
}

func serviceCommand(args []string) error {
	if len(args) != 1 {
		return errors.New("用法：x-net service install|status|uninstall")
	}
	switch args[0] {
	case "run":
		ok, err := svc.IsWindowsService()
		if err != nil || !ok {
			return errors.New("仅供 Windows 服务管理器调用")
		}
		return svc.Run(serviceName, tunnelService{})
	case "status":
		s, err := queryService()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(s)
	case "install", "uninstall":
		dir, err := configDir()
		if err != nil {
			return err
		}
		// Match the normal desktop's per-user IPC ownership. Do not hand
		// off a stale copy of another running process's profile.
		lock, err := control.Serve(dir, func([]string) (any, error) { return nil, errors.New("服务配置中") })
		if err != nil {
			return errors.New("请先从托盘退出 X-Net 及本机 daemon，或直接从设置管理服务")
		}
		defer lock.Close()
		st, err := newProfile(newDesk(), dir).changeService(args[0])
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(st)
	}
	return errors.New("用法：x-net service install|status|uninstall")
}

func (p *profile) changeService(action string) (ServiceStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !windows.GetCurrentProcessToken().IsElevated() {
		return ServiceStatus{}, errors.New("请以管理员身份运行 X-Net 来管理 Windows 服务")
	}
	dir, err := serviceDir()
	if err != nil {
		return ServiceStatus{}, err
	}
	m, err := mgr.Connect()
	if err != nil {
		return ServiceStatus{}, err
	}
	defer m.Disconnect()
	switch action {
	case "install":
		if err = desktopAllowed(); err == nil {
			err = p.installService(m, dir)
		}
	case "uninstall":
		err = removeService(m, dir)
	default:
		return ServiceStatus{}, errors.New("不支持的服务操作")
	}
	if err != nil {
		return ServiceStatus{}, err
	}
	return queryService()
}

func createServiceDir(dir string) error {
	// Never execute a binary at a user-writable path as LocalSystem.
	// Require a fresh, private directory with inheritable ACLs.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(path, &sa)
}

func copyServiceBinary(dest string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	f, err := os.Open(exe)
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

func (p *profile) installService(m *mgr.Mgr, dir string) (err error) {
	if p.problem != "" {
		return errors.New(p.problem)
	}
	snapshot, err := serviceSnapshot(p.saved)
	if err != nil {
		return err
	}
	if err = createServiceDir(dir); err != nil {
		return fmt.Errorf("创建专用服务目录失败：%w", err)
	}
	exe := serviceBinary(dir)
	file := filepath.Join(dir, "tunnel.dpapi")
	cleanup := true
	defer func() {
		if cleanup {
			for _, path := range []string{file, filepath.Join(dir, "owner.sid"), filepath.Join(dir, "status.json"), exe, dir} {
				if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
					err = errors.Join(err, e)
				}
			}
		}
	}()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "owner.sid"), []byte(user.User.Sid.String()), 0600); err != nil {
		return err
	}
	if err = copyServiceBinary(exe); err != nil {
		return err
	}
	protected := &profile{file: file, protect: func(b []byte) ([]byte, error) { return protectBlob(b, true, true) }}
	if err = protected.save(snapshot); err != nil {
		return err
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "X-Net Tunnel", Description: "X-Net 虚拟网络与已授权网段",
		StartType: mgr.StartAutomatic, ErrorControl: mgr.ErrorNormal,
	}, "service", "run")
	if err != nil {
		return err
	}
	defer s.Close()
	p.restored = true
	// There is exactly one owner of the grants. Record the hand-off before
	// starting the service so a subsequent desktop launch cannot re-share.
	if _, err = p.d.run([]string{"disconnect"}); err == nil {
		err = p.update(false, p.saved.Tray, false)
	}
	if err == nil {
		err = s.Start()
	}
	if err == nil {
		err = waitService(s, svc.Running)
	}
	if err != nil {
		if e := stopService(s); e != nil {
			cleanup = false
			return errors.Join(err, e, errors.New("服务状态异常，请检查并卸载"))
		}
		if e := s.Delete(); e != nil {
			err = errors.Join(err, e)
		}
		return fmt.Errorf("服务启用失败，请在桌面重新加入网络：%w", err)
	}
	cleanup = false
	return nil
}

func waitService(s *mgr.Service, want svc.State) error {
	until := time.Now().Add(20 * time.Second)
	for time.Now().Before(until) {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == want {
			return nil
		}
		if st.State == svc.Stopped && want == svc.Running {
			return errors.New("服务启动后退出，请检查服务配置")
		}
		time.Sleep(150 * time.Millisecond)
	}
	return errors.New("等待 Windows 服务状态变更超时")
}

func stopService(s *mgr.Service) error {
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	if st.State != svc.StopPending {
		_, err = s.Control(svc.Stop)
		if err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return err
		}
	}
	return waitService(s, svc.Stopped)
}

func removeService(m *mgr.Mgr, dir string) error {
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	cfg, err := s.Config()
	if err != nil {
		return err
	}
	exe := serviceBinary(dir)
	if !strings.EqualFold(cfg.BinaryPathName, syscall.EscapeArg(exe)+" service run") {
		return errors.New("服务路径与 X-Net 不符，已取消操作")
	}
	if !sameInstaller(dir) {
		return errors.New("请使用安装该服务的 Windows 管理员账户卸载")
	}
	if err = stopService(s); err != nil {
		return err
	}
	// Destroy the snapshot before deleting the service registration.
	// A partial cleanup cannot reactivate grants on a later boot.
	if err = os.Remove(filepath.Join(dir, "tunnel.dpapi")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// SCM can briefly report STOPPED before process teardown completes.
	for i := 0; i < 40; i++ {
		err = os.Remove(exe)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = s.Delete(); err != nil {
		return err
	}
	for _, f := range []string{"owner.sid", "status.json"} {
		if err = os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err = os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

type tunnelService struct{}

func (tunnelService) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending, WaitHint: 10000}
	dir, err := serviceDir()
	if err != nil {
		return true, 1
	}
	return serveTunnel(dir, requests, changes)
}

func serveTunnel(dir string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	b, err := os.ReadFile(filepath.Join(dir, "tunnel.dpapi"))
	if err != nil || len(b) == 0 || len(b) > 16384 {
		return true, 2
	}
	raw, err := protectBlob(b, false, true)
	if err != nil {
		return true, 3
	}
	var config savedProfile
	err = json.Unmarshal(raw, &config)
	clear(raw)
	if err != nil {
		return true, 4
	}
	snap, err := serviceSnapshot(config)
	if err != nil {
		return true, 5
	}
	desk := newDesk()
	if err = desk.restoreGrants(snap.Name, snap.Code, snap.Shared, snap.Accepted, snap.Mappings); err != nil {
		return true, 6
	}
	defer desk.run([]string{"disconnect"})
	file := filepath.Join(dir, "status.json")
	defer os.Remove(file)
	var last serviceReport
	publish := func() {
		r := networkReport(desk, uint32(os.Getpid()))
		if r == last {
			return
		}
		// A reader ignores incomplete records and retries on the next poll.
		b, err := json.Marshal(r)
		if err == nil && os.WriteFile(file, b, 0600) == nil {
			last = r
		}
	}
	publish()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	changes <- running
	for {
		select {
		case <-tick.C:
			publish()
		case req, ok := <-requests:
			if !ok {
				return false, 0
			}
			switch req.Cmd {
			case svc.Interrogate:
				changes <- running
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending, WaitHint: 15000}
				return false, 0
			}
		}
	}
}
