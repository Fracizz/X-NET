package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"x-net/internal/relay"
)

// One device, five minutes. Other limits are one click away in the dialog.
const quickInvite = "issue-5-1"

// shownInvite lets the issuer see who used the code while it is on screen.
type shownInvite struct {
	id     string
	device bool // issued with this device's role rather than a management code
	uses   int
	asked  bool // the clipboard write was requested
}

func (s *desktopUI) showInvite(item relay.Invitation, code string, device bool) {
	s.reveal("添加设备", fmt.Sprintf("在新设备打开 X-Net，点「粘贴并加入」。可供 %d 台设备使用，加入后长期有效，请私下传递。", item.Remaining), code)
	s.modal.expires = item.Expires
	s.modal.invite = &shownInvite{id: item.ID, device: device, uses: item.Remaining}
}

// management returns the freshest status for the given credentials.
func (s *desktopUI) management(device bool) *relay.Management {
	if device && s.page != "hub" {
		return s.fleet
	}
	return s.hub
}

func (s *desktopUI) awaitingInvite() bool {
	return s.modal != nil && s.modal.invite != nil && s.modal.secret != ""
}

func (s *desktopUI) inviteProgress(c *ui.Context, m *nativeForm) {
	v := m.invite
	if !v.asked && m.secret != "" {
		v.asked = true
		c.WriteClipboardThen(m.secret, func(err error) { m.copied = err == nil })
	}
	status := s.management(v.device)
	if status == nil || !status.Promotion {
		return // an older Hub does not report who used an invitation
	}
	joined := 0
	for _, member := range status.Members {
		if member.Invite != v.id {
			continue
		}
		joined++
		row(c, func() {
			ui.Icon(c, iconCheck).Size(18, 18).Shrink(0).TextColor(c.Theme().Success)
			ui.Text(c, member.Name+" · "+member.Address.String()+" 已加入").FontWeight(600).SingleLine().Grow(1).MinWidth(0)
			s.btn(c, "reject-"+member.Address.String(), "不是我的设备", "danger", func() { s.removeMember(member, v.device) })
		})
	}
	if joined >= v.uses {
		// Everyone has arrived. Drop the spent code from the screen.
		m.heading, m.description, m.secret, m.expires = "设备已加入", "可在「设备」中设为管理员、共享网段或移除。", "", 0
		return
	}
	if m.secret != "" {
		row(c, func() {
			ui.Spinner(c).Size(14, 14)
			muted(c, "等待新设备加入…")
			spacer(c)
			if joined == 0 {
				s.btn(c, "invite-options", "更多选项", "link", func() { s.inviteDevice(v.device, v.id) })
			}
		})
	}
}

func (s *desktopUI) removeMember(v relay.Member, device bool) {
	s.ask("移除设备？", v.Name+" · "+v.Address.String()+"\n指纹 "+meshFingerprint(v.Key)+"\n将撤销设备身份并释放地址，其他设备同步后断开与它的连接。它需要新邀请才能再次加入。持有管理码仍可加入，必要时请重置管理码。", "移除设备", true, nil, func([]string) {
		s.runHub(v.RemoveAction(), "", device)
	})
}

func (s *desktopUI) changeRole(v relay.Member, device bool) {
	if v.Admin {
		s.ask("取消管理员？", v.Name+" · "+v.Address.String()+"\n保留成员身份。持有管理码仍可重新取得权限，必要时请重置管理码。", "取消管理员", true, nil, func([]string) {
			s.runHub(v.DemoteAction(), "", device)
		})
		return
	}
	s.ask("设为管理员？", v.Name+" · "+v.Address.String()+"\n它将能添加、移除设备和管理 Hub，无需接触管理码。", "设为管理员", false, nil, func([]string) {
		s.runHub(v.PromoteAction(), "", device)
	})
}

func (s *desktopUI) invitations(c *ui.Context, m *relay.Management, device bool) {
	for _, invite := range m.Invitations {
		line(c)
		row(c, func() {
			group(c, func() {
				body(c, fmt.Sprintf("邀请 %s · 剩余 %d 次", invite.ID, invite.Remaining))
				muted(c, "到期 "+time.Unix(invite.Expires, 0).Local().Format("01-02 15:04:05"))
			})
			s.btn(c, "renew-"+invite.ID, "重新生成", "", func() { s.inviteDevice(device, invite.ID) })
			s.btn(c, "revoke-"+invite.ID, "撤销", "danger", func() {
				s.ask("撤销邀请？", "未使用的次数将失效，已加入的成员保留。", "撤销邀请", true, nil, func([]string) { s.runHub("revoke-"+invite.ID, "", device) })
			})
		})
	}
}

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
	s.ask("添加设备", desc, "生成邀请码", false, []inputField{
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
