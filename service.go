package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"x-net/internal/control"
)

// State describes SCM only. Running is deliberately separate from having an
// authenticated peer, which may be offline when the machine boots.
type ServiceStatus struct {
	Installed, Running bool
	// Mesh is false for a service left by the removed two-device mode, which
	// still runs its own older copy of X-Net until it is uninstalled.
	Mesh           bool
	State, Problem string
}

// serviceAccepts limits what the installing account may ask of the service.
// It manages one Hub network and never takes up a manual identity.
func serviceAccepts(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "status", "peers", "check", "ping", "probe", "diagnose":
		return true
	case "mesh":
		return len(args) > 1 && slices.Contains([]string{"status", "join", "leave", "forget", "rename", "hub", "up", "down", "autostart",
			"share", "unshare", "accept", "drop", "map", "invite", "invitations", "revoke", "manage"}, args[1])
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
