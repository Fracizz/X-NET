package main

import (
	"context"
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

// Variables only so that tests can register a separate service.
var (
	serviceName = "XNetTunnel"
	serviceRoot = func() (string, error) {
		root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
		return filepath.Join(root, "X-Net Tunnel"), err
	}
	serviceProfile = func() *profile { return new(profile) }
)

// The registered argument tells the desktop which mode the service runs. The
// service directory itself cannot be read without elevation. runRetired marks
// a service of the removed two-device mode, which can only be uninstalled.
const runRetired, runMesh = "run", "run-mesh"

// serviceCall forwards a command to a boot service that owns the Hub network.
// The second result is false if the current user's own process should handle it.
func serviceCall(args []string) (json.RawMessage, bool, error) {
	st, err := queryService()
	if err != nil || !st.Mesh {
		return nil, false, nil
	}
	if !serviceAccepts(args) {
		return nil, true, errors.New("开机服务正在管理 Hub 网络，请先卸载服务再使用此功能")
	}
	dir, err := serviceDir()
	if err != nil {
		return nil, true, err
	}
	raw, err := control.CallService(dir, args)
	return raw, true, err
}

func serviceDir() (string, error) {
	return serviceRoot()
}

func serviceBinary(dir string) string { return filepath.Join(dir, "x-net-service.exe") }

func queryService() (ServiceStatus, error) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return ServiceStatus{}, err
	}
	defer windows.CloseServiceHandle(scm)
	handle, err := windows.OpenService(scm, windows.StringToUTF16Ptr(serviceName), windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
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
	if cfg, err := s.Config(); err == nil {
		status.Mesh = strings.HasSuffix(cfg.BinaryPathName, " service "+runMesh)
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
		if !st.Mesh {
			return errors.New("旧版双端网络已移除，请先在「设置」卸载它的开机服务")
		}
		return errors.New("Windows 服务已接管组网，请先在设置中卸载服务")
	}
	return nil
}

func (p *Panel) ServiceStatus() (ServiceStatus, error) { return queryService() }
func (p *Panel) ServiceAction(action string) (ServiceStatus, error) {
	if action == "upgrade" {
		if err := upgradeFromSelf(); err != nil {
			return ServiceStatus{}, err
		}
		return queryService()
	}
	st, err := p.profile.changeService(action)
	if err == nil && action == "uninstall" {
		err = p.profile.resumeMesh()
	}
	return st, err
}

// resumeMesh continues on the desktop with the network handed back.
func (p *profile) resumeMesh() error {
	p.mesh.mu.Lock()
	defer p.mesh.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.mesh.managed || !p.mesh.c.AutoStart {
		return nil
	}
	if err := p.upMesh(); err != nil {
		return fmt.Errorf("服务已卸载，网络身份和授权已交还桌面，但未能启动：%w", err)
	}
	return nil
}

func serviceCommand(args []string) error {
	if len(args) != 1 {
		return errors.New("用法：x-net service install|upgrade|status|uninstall")
	}
	switch args[0] {
	case runMesh, runUpgrade:
		ok, err := svc.IsWindowsService()
		if err != nil || !ok {
			return errors.New("仅供 Windows 服务管理器调用")
		}
		if args[0] == runUpgrade {
			return svc.Run(upgradeServiceName(), upgradeWorker{})
		}
		return svc.Run(serviceName, tunnelService{})
	case "upgrade":
		// The desktop may keep running: it owns nothing of the service.
		if err := upgradeFromSelf(); err != nil {
			return err
		}
		s, err := queryService()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(s)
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
		p := newProfile(dir)
		if err := p.mesh.load(dir); err != nil {
			return err
		}
		st, err := p.changeService(args[0])
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(st)
	}
	return errors.New("用法：x-net service install|upgrade|status|uninstall")
}

func (p *profile) changeService(action string) (ServiceStatus, error) {
	p.mesh.mu.Lock()
	defer p.mesh.mu.Unlock()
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
			err = p.installMeshService(m, dir)
		}
	case "uninstall":
		err = p.removeService(m, dir)
	default:
		return ServiceStatus{}, errors.New("不支持的服务操作")
	}
	if err != nil {
		return ServiceStatus{}, err
	}
	return queryService()
}

func upgradeFromSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return upgradeService(exe)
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
	return copyBinary(exe, dest)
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

// installMeshService moves the Hub identity and its grants to the service.
// Two processes must never use one identity, so exactly one copy remains.
func (p *profile) installMeshService(scm *mgr.Mgr, dir string) (err error) {
	m := &p.mesh
	if !m.managed || m.revoked || !m.c.Address.IsValid() {
		return errors.New("请先加入 Hub 网络，再安装开机服务")
	}
	if err = createServiceDir(dir); err != nil {
		return fmt.Errorf("创建专用服务目录失败：%w", err)
	}
	store := meshManager{dir: dir}
	exe, owner := serviceBinary(dir), filepath.Join(dir, "owner.sid")
	installed, running := false, m.net != nil
	defer func() {
		if installed {
			return
		}
		err = errors.Join(err, os.RemoveAll(store.groupDir()), removeFiles(exe, owner, dir))
		if running {
			err = errors.Join(err, p.upMesh())
		}
	}()
	next := m.c
	next.AutoStart = true
	if err = saveMesh(store.groupDir(), MeshConfig{}, next); err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if err = os.WriteFile(owner, []byte(user.User.Sid.String()), 0600); err != nil {
		return err
	}
	if err = copyServiceBinary(exe); err != nil {
		return err
	}
	s, err := scm.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "X-Net Tunnel", Description: "X-Net 虚拟网络与已授权网段",
		StartType: mgr.StartAutomatic, ErrorControl: mgr.ErrorNormal,
	}, "service", runMesh)
	if err != nil {
		return err
	}
	defer s.Close()
	restart := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 5 * time.Second}
	err = s.SetRecoveryActions([]mgr.RecoveryAction{restart, restart, restart}, 86400)
	if err == nil {
		m.stop()
		err = s.Start()
	}
	if err == nil {
		err = waitService(s, svc.Running)
	}
	if err != nil {
		if e := stopService(s); e != nil {
			installed, running = true, false
			return errors.Join(err, e, errors.New("服务状态异常，请检查并卸载"))
		}
		return errors.Join(fmt.Errorf("服务启用失败，网络仍由桌面管理：%w", err), s.Delete())
	}
	installed = true
	manual, err := loadMesh(m.dir)
	if err == nil {
		err = saveMesh(m.groupDir(), m.c, MeshConfig{})
	}
	if err != nil {
		return fmt.Errorf("开机服务已启用，但未能清除桌面端的旧副本：%w", err)
	}
	m.c, m.managed, m.problem = manual, false, ""
	return nil
}

func removeFiles(paths ...string) (err error) {
	for _, path := range paths {
		if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// reclaimMesh takes the network back before the service's copy is deleted.
func (p *profile) reclaimMesh(dir string) error {
	m := &p.mesh
	c, err := loadMesh((&meshManager{dir: dir}).groupDir())
	if err != nil || !c.Address.IsValid() {
		return err // the device left the network while the service ran it
	}
	old, err := loadMesh(m.groupDir())
	if err != nil {
		return err
	}
	if err = saveMesh(m.groupDir(), old, c); err != nil {
		return fmt.Errorf("未能取回网络身份，服务尚未卸载：%w", err)
	}
	m.c, m.managed, m.revoked, m.problem = c, true, false, ""
	return nil
}

func (p *profile) removeService(m *mgr.Mgr, dir string) error {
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
	mesh := strings.EqualFold(cfg.BinaryPathName, syscall.EscapeArg(exe)+" service "+runMesh)
	if !mesh && !strings.EqualFold(cfg.BinaryPathName, syscall.EscapeArg(exe)+" service "+runRetired) {
		return errors.New("服务路径与 X-Net 不符，已取消操作")
	}
	if !sameInstaller(dir) {
		return errors.New("请使用安装该服务的 Windows 管理员账户卸载")
	}
	if err = stopService(s); err != nil {
		return err
	}
	if mesh {
		if err = p.reclaimMesh(dir); err != nil {
			return err
		}
		if err = retryFile(func() error { return os.RemoveAll((&meshManager{dir: dir}).groupDir()) }); err != nil {
			return err
		}
	}
	// Destroy a retired service's credentials before its registration.
	// A partial cleanup cannot reactivate them on a later boot.
	if err = os.Remove(filepath.Join(dir, "tunnel.dpapi")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// SCM can briefly report STOPPED before process teardown completes.
	if err = retryFile(func() error { return removeFiles(exe) }); err != nil {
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
	user, err := os.ReadFile(filepath.Join(dir, "owner.sid"))
	if err != nil {
		return true, 2
	}
	log := openEvents((&meshManager{dir: dir}).groupDir())
	defer log.Close()
	events.Info("开机服务启动", "version", appVersion)
	defer events.Info("开机服务停止")
	return serveMesh(serviceProfile(), dir, func(handle func([]string) (any, error)) (io.Closer, error) {
		return control.ServeService(dir, string(user), handle)
	}, requests, changes)
}

func serveMesh(p *profile, dir string, listen func(func([]string) (any, error)) (io.Closer, error), requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	p.mesh.mu.Lock()
	ln, err := listen(p.serveCommand)
	if err != nil {
		p.mesh.mu.Unlock()
		return true, 3
	}
	defer ln.Close()
	// The first start may wait for a driver. Report progress to SCM meanwhile.
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	changes <- running
	p.setupMesh(dir)
	p.mesh.mu.Unlock()
	defer p.closeMesh()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.keepMesh(ctx)
	for req := range requests {
		switch req.Cmd {
		case svc.Interrogate:
			changes <- running
		case svc.Stop, svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending, WaitHint: 15000}
			return false, 0
		}
	}
	return false, 0
}
