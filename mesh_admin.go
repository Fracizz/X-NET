package main

import (
	"context"
	"errors"
	"strconv"

	"x-net/internal/relay"
	"x-net/internal/wire"
)

// The Hub rechecks the current role and device token on every request.
// A cached role is only a hint for desktop controls.
func (m *meshManager) manageDevice(ctx context.Context, action string) (relay.Management, error) {
	m.mu.Lock()
	c, managed := m.c, m.managed
	m.mu.Unlock()
	if !managed || len(c.Relays) != 1 {
		return relay.Management{}, errors.New("请先使用管理码加入 Hub 网络")
	}
	key, err := wire.Public(c.Private)
	if err != nil {
		return relay.Management{}, err
	}
	return relay.ManageDevice(ctx, c.Relays[0], key, action)
}

func (m *meshManager) adminCommand(args []string) (any, error) {
	var action string
	switch args[0] {
	case "invite":
		minutes, uses := 5, 1
		if len(args) > 3 {
			return nil, errors.New("用法：mesh invite [分钟 [次数]]")
		}
		if len(args) > 1 {
			var err error
			minutes, err = strconv.Atoi(args[1])
			if err != nil {
				return nil, errors.New("有效期需为分钟数")
			}
		}
		if len(args) > 2 {
			uses, _ = strconv.Atoi(args[2])
		}
		var err error
		action, err = relay.InviteAction(minutes, uses)
		if err != nil {
			return nil, err
		}
	case "invitations":
		if len(args) != 1 {
			return nil, errors.New("用法：mesh invitations")
		}
		action = "status"
	case "revoke":
		if len(args) != 2 {
			return nil, errors.New("用法：mesh revoke 邀请ID")
		}
		action = "revoke-" + args[1]
	case "manage":
		if len(args) != 2 {
			return nil, errors.New("用法：mesh manage status|rotate-admin|rotate-revoke|promote-公钥|demote-公钥|remove-公钥")
		}
		action = args[1]
	}
	result, err := m.manageDevice(context.Background(), action)
	if err != nil {
		return nil, err
	}
	switch args[0] {
	case "invite":
		return result.Invite, nil
	case "invitations", "revoke":
		return append([]relay.Invitation{}, result.Invitations...), nil
	}
	return result, nil
}
