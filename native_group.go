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
		s.groupError = "请粘贴完整的组网邀请码或 Hub 管理码。"
		if strings.HasPrefix(code, "xnh1.") {
			s.groupError = "永久组网码已停用，请向管理员索取新邀请。"
		}
		if strings.HasPrefix(code, "xn1.") || strings.HasPrefix(code, "qn1.") {
			s.groupError = "这是双端邀请码，请向管理员索取多设备邀请码（xni1.）。"
		}
		return
	}
	s.groupInput = ""
	s.run(func() error { _, err := s.backend.Mesh([]string{"join", code}); return err }, func() { s.goPage("overview"); s.toast("已加入 Hub 网络") })
}

func (s *desktopUI) groupJoinCard(c *ui.Context) {
	card(c, func() {
		row(c, func() {
			hero(c, iconHub, c.Theme().Accent)
			beside(c, func() {
				ui.Text(c, "加入 Hub 网络").FontSize(18).FontWeight(650)
				muted(c, "第一台设备粘贴管理码，其他设备粘贴「添加设备」生成的邀请码。")
			})
		})
		row(c, func() {
			input := ui.TextInput(c.Key("group-input"), &s.groupInput).Label("组网邀请码或管理码").Placeholder("粘贴邀请码 xni1. 或管理码 xna1.").Password().Grow(1).MinWidth(0).Height(36).Disabled(s.busy)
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
		muted(c, "仅加入可信网络。成员可访问本机虚拟 IP 上开放的服务，对方共享给你的网段会自动接入。")
	})
}

func (s *desktopUI) groupActions(c *ui.Context, m *MeshView) {
	if m.Admin {
		s.btn(c, "device-invite", "添加设备", "primary", func() { s.runHub(quickInvite, "", true) })
	}
	if !m.Running && !m.Revoked {
		s.btn(c, "group-start", "启动网络", "primary", func() { s.meshApply("已启动 Hub 网络", "up") })
	}
	s.more(c, "group-more", "更多网络操作", func(menu *ui.Menu) {
		if !m.Admin && menu.Item("导入管理码").Chosen() {
			s.upgradeAdmin()
		}
		if menu.Item("查看本机指纹").Chosen() {
			s.reveal("本机公钥指纹", m.Name+" · "+m.Address, m.Fingerprint)
		}
		if len(m.Relays) > 0 && menu.Item("更改 Hub 地址").Chosen() {
			s.ask("更改 Hub 地址", "Hub 换了 IP、域名或端口时使用。只接受证书指纹相同的原 Hub，本机身份和授权保持不变。每台设备都需更改一次。", "验证并保存", false, []inputField{{Label: "Hub 新地址", Value: m.Relays[0].Host, Placeholder: "hub.example.com:16004"}}, func(v []string) {
				s.meshApply("已更改 Hub 地址", "hub", v[0])
			})
		}
		if m.Running && menu.Item("停止网络").Chosen() {
			s.ask("停止 Hub 网络？", "保留本机身份和授权，取消自动启动。", "停止网络", true, nil, func([]string) { s.meshApply("已停止 Hub 网络", "down") })
		}
		menu.Separator()
		if menu.Item("仅在本地忘记网络").Danger().Chosen() {
			s.ask("仅在本地忘记网络？", "删除本机身份和授权，不通知 Hub。原设备仍占用名额，请让管理员移除。Hub 可访问时建议使用「退出网络」。", "忘记网络", true, nil, func([]string) { s.meshApply("已在本地忘记网络", "forget") })
		}
		if menu.Item("退出网络").Danger().Chosen() {
			text := "将注销本机、释放虚拟 IP 并删除本机在此网络的授权。再次加入需要新邀请或管理码。"
			if s.onlyAdmin(m) {
				text = "本机是唯一的管理员，退出后其他设备仍可互访，但不能再添加或移除设备。建议先把另一台设为管理员。\n" + text
			}
			s.ask("退出 Hub 网络？", text, "退出网络", true, nil, func([]string) { s.meshApply("已退出 Hub 网络", "leave") })
		}
	})
}

func (s *desktopUI) groupLocal(c *ui.Context, m *MeshView) {
	card(c, func() {
		row(c, func() {
			tile(c, iconPC, 40, c.Theme().Accent)
			beside(c, func() {
				row(c, func() {
					ui.Text(c, m.Name).FontSize(16).FontWeight(650).SingleLine().Shrink(1).MinWidth(0).Tooltip(m.Name)
					if m.Admin {
						tag(c, "本机 · 管理员", true)
					} else {
						tag(c, "本机 · 成员", false)
					}
				})
				s.address(c, "group-ip", m.Address)
			})
			s.btn(c, "rename", "重命名", "link", func() {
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
			if s.service.Mesh {
				muted(c, "由开机服务连接")
				return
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

// sharedAll lists what every device may use, once instead of on each row.
func (s *desktopUI) sharedAll(c *ui.Context, m *MeshView) {
	if len(m.SharedAll) == 0 {
		return
	}
	card(c, func() {
		title(c, "共享给全部设备")
		muted(c, "以后加入的设备也能访问这些网段。")
		for _, prefix := range m.SharedAll {
			cidr := prefix.String()
			ui.Row(c.Key("share-all-" + cidr)).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, cidr).FontWeight(550).Grow(1)
				s.grant(c, "share-all-grant-"+cidr, "共享 "+cidr, true, false, func() {
					s.confirmMesh("撤销共享", "全部设备将无法再通过本机访问 "+cidr+"。", true, "unshare", "all", cidr)
				})
			})
		}
	})
}

// member finds the Hub's record of a peer by its key, never by its name.
func (s *desktopUI) member(p MeshPeerView) *relay.Member {
	if s.fleet == nil {
		return nil
	}
	for i, v := range s.fleet.Members {
		if meshFingerprint(v.Key) == p.Fingerprint {
			return &s.fleet.Members[i]
		}
	}
	return nil
}

func (s *desktopUI) onlyAdmin(m *MeshView) bool {
	if !m.Admin || s.fleet == nil || len(s.fleet.Members) < 2 {
		return false
	}
	admins := 0
	for _, v := range s.fleet.Members {
		if v.Admin {
			admins++
		}
	}
	return admins == 1
}
