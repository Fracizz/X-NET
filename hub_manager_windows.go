package main

import (
	"context"
	"encoding/json"

	"x-net/internal/relay"
)

func (p *Panel) HubLogin(ctx context.Context, code string, remember bool) (relay.Management, error) {
	return p.manager.login(ctx, code, remember)
}
func (p *Panel) HubAction(ctx context.Context, action string) (relay.Management, error) {
	return p.manager.manage(ctx, action)
}
func (p *Panel) HubLogout() error { return p.manager.logout() }

func (p *Panel) HubDevice(ctx context.Context, action string) (relay.Management, error) {
	if v, ok, err := serviceManage(action); ok {
		return v, err
	}
	return p.profile.mesh.manageDevice(ctx, action)
}

func (p *Panel) JoinManagedHub() error {
	if st, err := queryService(); err == nil && st.Mesh {
		return p.manager.joinWith(func(code string) error {
			_, err := p.Mesh([]string{"join", code})
			return err
		})
	}
	return p.manager.join(p.profile)
}

func serviceManage(action string) (v relay.Management, ok bool, err error) {
	raw, ok, err := serviceCall([]string{"mesh", "manage", action})
	if ok && err == nil {
		err = json.Unmarshal(raw, &v)
	}
	return v, ok, err
}
