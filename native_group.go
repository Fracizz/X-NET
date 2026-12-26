package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"x-net/internal/relay"
)

func (s *desktopUI) joinGroup(value string) {
	if s.busy || !s.choosing() || s.modal != nil {
		return
	}
	code := strings.TrimSpace(value)
	s.groupError = ""
	if !relay.ValidGroupCode(code) {
		s.groupError = "请粘贴以 xnh1. 开头的完整组网码。"
		if strings.HasPrefix(code, "xna1.") {
			s.groupError = "这是管理码，请到「Hub 管理」获取组网码。"
		}
		if strings.HasPrefix(code, "xn1.") || strings.HasPrefix(code, "qn1.") {
			s.groupError = "这是双端邀请码，请在「概览」选择「输入邀请码」。"
		}
		return
	}
	s.groupInput = ""
	s.run(func() error { _, err := s.backend.Mesh([]string{"join", code}); return err }, func() { s.goPage("overview"); s.toast("已加入 Hub 网络") })
}

func (s *desktopUI) groupJoinCard(c *ui.Context) {
	card(c, func() {
		row(c, func() {
			tile(c, iconHub, 44, c.Theme().Accent)
			group(c, func() {
				ui.Text(c, "加入 Hub 网络").FontSize(18).FontWeight(650)
				muted(c, "所有设备粘贴同一份组网码，自动加入并记住网络。")
			})
			s.btn(c, "to-hub", "获取组网码", "quiet", func() { s.goPage("hub") })
		})
		row(c, func() {
			input := ui.TextInput(c.Key("group-input"), &s.groupInput).Label("Hub 组网码").Placeholder("在此粘贴 xnh1. 开头的组网码").Password().Grow(1).MinWidth(0).Height(38).Disabled(s.busy)
			if input.Changed() || input.Submitted() {
				if s.groupInput == "" {
					s.groupError = ""
				} else {
					s.joinGroup(s.groupInput)
				}
			}
			s.btn(c, "group-paste", "粘贴并加入", "primary", func() { s.groupInput = ""; s.joinGroup(c.ReadClipboard()) })
		})
		if s.groupError != "" {
			ui.Text(c, s.groupError).FontSize(13).TextColor(c.Theme().Danger)
		}
		line(c)
		row(c, func() {
			muted(c, "本机名称")
			ui.Text(c, computerName()).FontWeight(600).SingleLine().Shrink(1).MinWidth(0)
			muted(c, "加入后可重命名")
		})
		muted(c, "仅加入可信网络。成员可访问本机虚拟 IP 上开放的服务，局域网共享需单独授权。")
	})
}

func (s *desktopUI) groupActions(c *ui.Context, m *MeshView) {
	if !m.Running {
		s.btn(c, "group-start", "启动网络", "primary", func() { s.meshApply("已启动 Hub 网络", "up") })
	}
	s.more(c, "group-more", "更多网络操作", func(menu *ui.Menu) {
		if menu.Item("查看本机指纹").Chosen() {
			s.reveal("本机公钥指纹", m.Name+" · "+m.Address, m.Fingerprint)
		}
		if m.Running && menu.Item("停止网络").Chosen() {
			s.ask("停止 Hub 网络？", "保留本机身份和授权，取消随客户端启动。", "停止网络", true, nil, func([]string) { s.meshApply("已停止 Hub 网络", "down") })
		}
		menu.Separator()
		if menu.Item("退出网络").Danger().Chosen() {
			s.ask("退出 Hub 网络？", "将注销本机、释放虚拟 IP 并删除本机在此网络的授权。再次加入需要组网码。", "退出网络", true, nil, func([]string) { s.meshApply("已退出 Hub 网络", "leave") })
		}
	})
}

func (s *desktopUI) groupLocal(c *ui.Context, m *MeshView) {
	card(c, func() {
		row(c, func() {
			tile(c, iconPC, 38, c.Theme().Accent)
			group(c, func() {
				row(c, func() {
					ui.Text(c, m.Name).FontSize(16).FontWeight(650).SingleLine().Shrink(1).MinWidth(0).Tooltip(m.Name)
					muted(c, "本机")
				})
				s.address(c, "group-ip", m.Address)
			})
			s.btn(c, "rename", "重命名", "quiet", func() {
				s.ask("重命名本机", "新名称会同步给网络成员，虚拟 IP 和网段授权保持不变。", "保存名称", false, []inputField{{Label: "设备名称", Value: m.Name, Placeholder: "输入 1 至 32 字的名称"}}, func(v []string) {
					s.meshApply("已更新本机名称", "rename", v[0])
				})
			})
		})
		line(c)
		row(c, func() {
			if len(m.Relays) > 0 {
				status := "Hub 已停止"
				if m.Running {
					status = "正在连接 Hub"
					if m.Relays[0].Online {
						status = "Hub 已连接"
					}
				}
				badge(c, status, m.Relays[0].Online)
				ui.Text(c, m.Relays[0].Host).TextColor(c.Theme().TextMuted).FontSize(13).SingleLine().Grow(1).MinWidth(0).Tooltip(m.Relays[0].Host)
			}
			s.toggle(c, "mesh-auto", "随客户端启动", m.AutoStart, !m.Running, func(on bool) {
				if on {
					s.meshApply("已启用随客户端启动", "autostart", "on")
				} else {
					s.meshApply("已取消随客户端启动", "autostart", "off")
				}
			})
		})
	})
}
