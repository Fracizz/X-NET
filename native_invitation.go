package main

import (
	"context"
	"strconv"

	"x-net/internal/relay"
)

func (s *desktopUI) hubBackend(device bool) func(context.Context, string) (relay.Management, error) {
	if device {
		return s.backend.HubDevice
	}
	return s.backend.HubAction
}

func (s *desktopUI) upgradeAdmin() {
	s.ask("导入管理码", "仅接受本网络的管理码。保留本机地址、身份和网段授权。", "成为管理员", false, []inputField{{Label: "Hub 管理码", Placeholder: "粘贴 xna1. 管理码", Secret: true}}, func(v []string) {
		if !relay.IsAdminCode(v[0]) {
			s.modal.problem = "请输入 Hub 管理码"
			return
		}
		s.meshApply("已成为管理员", "join", v[0])
	})
}

func (s *desktopUI) inviteDevice(device bool, replace string) {
	desc := "有效期只限制入网。设备加入后长期保留，直到退出或被移除。"
	if replace != "" {
		desc = "生成后原邀请立即失效。已经加入的成员保持不变。"
	}
	s.ask("邀请设备", desc, "生成邀请码", false, []inputField{
		{Label: "有效时间", Value: "5 分钟", Choices: []string{"5 分钟", "30 分钟", "1 小时", "24 小时"}},
		{Label: "允许加入的设备数", Value: "1", Placeholder: "1 至 16"},
	}, func(v []string) {
		mins := map[string]int{"5 分钟": 5, "30 分钟": 30, "1 小时": 60, "24 小时": 1440}[v[0]]
		uses, _ := strconv.Atoi(v[1])
		action, err := relay.InviteAction(mins, uses)
		if err != nil {
			s.modal.problem = err.Error()
			return
		}
		if replace != "" {
			action += "-" + replace
		}
		s.runHub(action, "", device)
	})
}

func (s *desktopUI) rotateAdmin(revoke bool) {
	action, desc := "rotate-admin", "现有管理员保留权限。"
	if revoke {
		action, desc = "rotate-revoke", "包括本机在内的所有管理员设备都将变为普通成员，请重新导入新管理码。"
	}
	s.ask("重置管理码？", "旧管理码和未使用的组网邀请立即失效。"+desc, "确认重置", true, nil, func([]string) { s.hubCommand(action, "") })
}
