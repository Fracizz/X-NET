package main

import (
	"context"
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
	return p.profile.mesh.manageDevice(ctx, action)
}

func (p *Panel) JoinManagedHub() error {
	return p.manager.join(p.profile)
}
