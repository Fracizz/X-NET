package main

import (
	"context"
	"x-net/internal/relay"
)

func (p *Panel) HubLogin(ctx context.Context, code string) (relay.Management, error) {
	return p.manager.login(ctx, code)
}
func (p *Panel) HubAction(ctx context.Context, action string) (relay.Management, error) {
	return p.manager.manage(ctx, action)
}
func (p *Panel) HubLogout() { p.manager.logout() }

func (p *Panel) HubDevice(ctx context.Context, action string) (relay.Management, error) {
	return p.profile.mesh.manageDevice(ctx, action)
}
