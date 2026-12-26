package main

import (
	"encoding/json"
	"errors"
	"os"

	"x-net/internal/relay"
)

// State describes SCM only. Running is deliberately separate from having an
// authenticated peer, which may be offline when the machine boots.
type ServiceStatus struct {
	Installed, Running                         bool
	State                                      string
	Phase, Address, PeerAddress, Path, Problem string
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
