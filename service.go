package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"

	"x-net/internal/control"
	"x-net/internal/relay"
)

// State describes SCM only. Running is deliberately separate from having an
// authenticated peer, which may be offline when the machine boots.
type ServiceStatus struct {
	Installed, Running                         bool
	Mesh                                       bool // runs the Hub network rather than A/B mode
	State                                      string
	Phase, Address, PeerAddress, Path, Problem string
}

// serviceAccepts limits what the installing account may ask of the service.
// It manages one Hub network and never takes up a manual or A/B identity.
func serviceAccepts(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "status", "peers", "check", "ping", "probe":
		return true
	case "mesh":
		return len(args) > 1 && slices.Contains([]string{"status", "join", "leave", "forget", "rename", "hub", "up", "down", "autostart",
			"share", "unshare", "accept", "drop", "invite", "invitations", "revoke", "manage"}, args[1])
	}
	return false
}

// localCall reaches whichever process owns the network: the boot service, or
// the desktop or daemon of the current user.
func localCall(dir string, args []string) (json.RawMessage, error) {
	if raw, ok, err := serviceCall(args); ok {
		return raw, err
	}
	return control.Call(dir, args)
}

// serveCommand is the handler of the boot service.
func (p *profile) serveCommand(args []string) (any, error) {
	if !serviceAccepts(args) {
		return nil, errors.New("开机服务正在管理 Hub 网络，请先卸载服务再使用此功能")
	}
	value, err := p.dispatch(args)
	if s, ok := value.(State); ok {
		s.Version = appVersion
		return s, err
	}
	return value, err
}

// keepMesh retries a start that failed, for example because the machine was
// still booting. A stopped or removed device stays down.
func (p *profile) keepMesh(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		p.mesh.mu.Lock()
		p.mu.Lock()
		if m := &p.mesh; m.managed && !m.revoked && m.net == nil && m.c.AutoStart {
			if err := p.upMesh(); err != nil {
				m.problem = err.Error()
			}
		}
		p.mu.Unlock()
		p.mesh.mu.Unlock()
	}
}

func serviceSnapshot(s savedProfile) (savedProfile, error) {
	if !s.Remember || s.Code == "" {
		return savedProfile{}, errors.New("请先加入网络并开启「记住网络并自动加入」")
	}
	i, err := relay.Parse(s.Code)
	if err != nil || !validName(s.Name) {
		return savedProfile{}, errors.New("保存的网络身份无效")
	}
	if !s.RememberRoutes {
		s.Shared, s.Accepted, s.Mappings = nil, nil, nil
	}
	cfg := runConfig{invite: i, name: s.Name, shared: s.Shared, accepted: s.Accepted, mappings: s.Mappings}
	if err := cfg.checkGrants(); err != nil {
		return savedProfile{}, err
	}
	return s, nil
}

// The service exports only this projection of runtime state, never the desk,
// credentials, raw network errors, profile, peer names or route inventory.
type serviceReport struct {
	PID                                        uint32
	Phase, Address, PeerAddress, Path, Problem string
}

func networkReport(d *Desk, pid uint32) serviceReport {
	d.mu.Lock()
	s := d.state
	d.mu.Unlock()
	r := serviceReport{PID: pid, Phase: s.Phase, Address: s.Address, PeerAddress: s.PeerAddress, Path: s.Path}
	switch {
	case s.Phase == "denied":
		r.Problem = "邀请码失效，请卸载服务后重新加入"
	case s.Phase == "retry":
		r.Problem = "连接中断，正在重试"
	case s.Phase == "online" && !s.VirtualReady:
		r.Problem = "虚拟网卡未就绪"
	case s.Problem != "":
		r.Problem = "组网或路由配置异常，请检查网络"
	}
	return r
}

func (status *ServiceStatus) readReport(file string, pid uint32) {
	if !status.Running || pid == 0 {
		return
	}
	b, err := os.ReadFile(file)
	var r serviceReport
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &r) != nil || r.PID != pid {
		return
	}
	status.Phase, status.Address, status.PeerAddress, status.Path, status.Problem = r.Phase, r.Address, r.PeerAddress, r.Path, r.Problem
}
