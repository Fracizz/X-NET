package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (s *desktopUI) meshActions(c *ui.Context) {
	m := s.state.Mesh
	if m == nil || m.Address == "" {
		s.btn(c, "mesh-init", "创建身份", "primary", func() {
			s.ask("创建本机身份", "每台设备使用不同的虚拟 IP，范围为 10.89.0.1 至 10.89.0.254。私钥仅在本机保存。", "创建身份", false, []inputField{
				{Label: "设备名称", Value: s.state.Name, Placeholder: "本机名称"},
				{Label: "固定虚拟 IP", Placeholder: "例如 10.89.0.1"},
				{Label: "本机直连端口 · UDP", Value: "16007"},
			}, func(v []string) {
				s.meshApply("已创建身份，请与对方互换设备卡", "init", v[0], v[1], v[2])
			})
		})
		return
	}

	s.btn(c, "mesh-card", "我的设备卡", "", func() {
		var card string
		s.run(func() error {
			result, err := s.backend.Mesh([]string{"card"})
			card = result.Card
			return err
		}, func() {
			s.reveal("我的设备卡", m.Name+" · "+m.Address+"\n公钥指纹 "+m.Fingerprint+"\n设备卡包含公钥和直连地址。请与对方互换设备卡并核对指纹。", card)
		})
	})
	if m.Running {
		s.btn(c, "mesh-stop", "停止网络", "danger", func() {
			s.ask("停止多设备网络？", "全部多设备连接将断开，并取消随客户端启动。本机保留设备和网段授权。", "停止网络", true, nil, func([]string) {
				s.meshApply("已停止多设备网络", "down")
			})
		})
	} else {
		s.btn(c, "mesh-start", "启动网络", "primary", func() { s.meshApply("已启动多设备网络", "up") })
	}
}

// Preview and confirmation operate on exactly the same card. The preview
// contains only public information, never the original pasted value.
func (s *desktopUI) addMeshPeer() {
	s.ask("添加设备", "仅添加可信设备。对方可以访问本机虚拟 IP 上开放的服务。共享内网地址需单独授权。", "核对设备", false,
		[]inputField{{Label: "对方的设备卡", Placeholder: "粘贴 xnp1. 开头的设备卡"}}, func(v []string) {
			card := v[0]
			var peer MeshPeerView
			s.run(func() error {
				result, err := s.backend.Mesh([]string{"preview", card})
				if err != nil {
					return err
				}
				if len(result.Peers) != 1 {
					return errors.New("无法读取设备身份")
				}
				peer = result.Peers[0]
				return nil
			}, func() {
				s.ask("核对设备身份", peer.Name+" · "+peer.Address+"\n公钥指纹 "+peer.Fingerprint+"\n请与对方的「我的设备卡」核对。再次添加相同身份会更新直连地址并保留已有授权。", "确认添加", false, nil, func([]string) {
					s.meshApply("已添加 "+peer.Name, "add", card)
				})
			})
		})
}

func (s *desktopUI) shareMeshRoute(peer MeshPeerView) {
	s.ask("共享网段", "仅向 "+peer.Name+"（"+peer.Address+"）授权。单个 IP 将按 /32 共享，授权会保存在本机。", "确认共享", false,
		[]inputField{{Label: "选择或输入内网目标", Placeholder: "192.168.252.17 或 192.168.252.0/24", Candidates: s.state.Candidates}}, func(v []string) {
			target := v[0]
			if !strings.Contains(target, "/") {
				target += "/32"
			}
			s.meshApply("已向 "+peer.Name+" 共享 "+target, "share", peer.Address, target)
		})
}

func (s *desktopUI) confirmMesh(label, text string, danger bool, args ...string) {
	if s.state.Mesh != nil && s.state.Mesh.Running {
		text += "\n更改会短暂重连。"
	}
	s.ask(label+"？", text, label, danger, nil, func([]string) {
		s.meshApply("已更新多设备网络", args...)
	})
}

func (s *desktopUI) meshPage(c *ui.Context) {
	m := s.state.Mesh
	if m == nil {
		m = &MeshView{}
	}
	note(c, m.Problem)
	if m.Address == "" {
		card(c, func() {
			title(c, "连接你的设备")
			for i, step := range []string{
				"在每台电脑上创建身份，分配不同的虚拟 IP。",
				"双方互换设备卡并核对公钥指纹。",
				"跨网络无法直连时，双方添加同一个 TCP 中继。",
				"启动网络后即可通过虚拟 IP 互访，按需向指定设备共享网段。",
			} {
				line(c)
				row(c, func() {
					ui.Textf(c, "%02d", i+1).FontSize(14).Bold().TextColor(c.Theme().Accent)
					body(c, step)
				})
			}
		})
		return
	}
	if s.service.Installed {
		note(c, "双端开机服务已安装。请先在设置中卸载服务，再启动多设备网络。")
	} else if s.state.Phase != "idle" && s.state.Phase != "" {
		note(c, "请先在网络概览断开双端网络，再启动多设备网络。")
	}
	s.meshIdentity(c, m)
	count := 0
	for _, p := range m.Peers {
		if p.Online {
			count++
		}
	}
	card(c, func() {
		row(c, func() {
			title(c, "可信设备")
			muted(c, fmt.Sprintf("%d / %d 在线", count, len(m.Peers)))
			spacer(c)
			s.btn(c, "mesh-add", "添加设备", "", s.addMeshPeer)
		})
		if len(m.Peers) == 0 {
			muted(c, "双方都添加对方的设备卡后才能连接。")
		}
		for _, p := range m.Peers {
			line(c)
			s.meshPeer(c, p)
		}
	})
	if s.page == "overview" {
		s.btn(c, "mesh-transport", "管理直连地址和中继", "quiet", func() { s.goPage("mesh") })
	} else if s.compact {
		s.meshEndpoints(c, m)
		s.meshRelays(c, m)
	} else {
		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Width(0).Grow(1).Children(func() { s.meshEndpoints(c, m) })
			ui.Column(c).Width(0).Grow(1).Children(func() { s.meshRelays(c, m) })
		})
	}
	muted(c, "设备和授权保存在本机。运行中修改会短暂重连。")
}

func (s *desktopUI) meshIdentity(c *ui.Context, m *MeshView) {
	status := "已停止"
	if m.VirtualReady {
		status = "网卡就绪"
	} else if m.Running {
		status = "网卡异常"
	}
	relays := "无中继"
	if len(m.Relays) != 0 {
		n := 0
		for _, relay := range m.Relays {
			if relay.Online {
				n++
			}
		}
		relays = fmt.Sprintf("%d 个中继在线", n)
	}
	card(c, func() {
		row(c, func() {
			ui.Text(c, m.Name).FontSize(16).Bold().SingleLine().Shrink(1).MinWidth(0)
			s.copy(c, "mesh-self", m.Address, m.Address)
			spacer(c)
			badge(c, status, m.VirtualReady)
		})
		row(c, func() {
			group(c, func() {
				muted(c, "指纹 "+m.Fingerprint)
				muted(c, "UDP "+strings.TrimPrefix(m.Listen, ":")+" · "+relays)
			})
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

func (s *desktopUI) meshPeer(c *ui.Context, p MeshPeerView) {
	key := "peer-" + p.Address
	path := "离线"
	switch p.Path {
	case "direct":
		path = "直连"
	case "relay":
		path = "中继"
	}
	row(c, func() {
		group(c, func() {
			row(c, func() {
				ui.Text(c, p.Name).Bold().FontSize(15).SingleLine().MinWidth(0).Shrink(1)
				s.copy(c, key+"-ip", p.Address, p.Address)
				badge(c, path, p.Online)
			})
			muted(c, "指纹 "+p.Fingerprint)
		})
		if p.Online {
			s.btn(c, key+"-ping", "Ping", "", func() {
				s.apply(p.Address+" 已回应", "ping", p.Address)
			})
		} else {
			ui.Button(c.Key(key+"-ping"), "Ping").Disabled(true)
		}
		s.btn(c, key+"-share", "共享网段", "", func() { s.shareMeshRoute(p) })
		s.btn(c, key+"-remove", "移除", "danger", func() {
			s.confirmMesh("移除设备", "将同时移除对 "+p.Name+"（"+p.Address+"）的信任与网段授权。", true, "remove", p.Address)
		})
	})
	for _, prefix := range p.Shared {
		cidr := prefix.String()
		row(c, func() {
			muted(c, "发给对方")
			body(c, cidr)
			spacer(c)
			s.btn(c, key+"-unshare-"+cidr, "撤销", "danger", func() {
				s.confirmMesh("撤销共享", p.Name+"（"+p.Address+"）将无法再通过本机访问 "+cidr+"。", true, "unshare", p.Address, cidr)
			})
		})
	}
	// Saved acceptances remain visible and removable even while offline.
	inbound := slices.Clone(p.Offered)
	for _, prefix := range p.Accepted {
		if !slices.Contains(inbound, prefix) {
			inbound = append(inbound, prefix)
		}
	}
	for _, prefix := range inbound {
		cidr := prefix.String()
		accepted := slices.Contains(p.Accepted, prefix)
		active := slices.Contains(p.Active, prefix)
		status, label, cmd := "对方共享", "接入", "accept"
		if accepted {
			status, label, cmd = "待恢复", "取消接入", "drop"
			if active {
				status = "已接入"
			}
		}
		row(c, func() {
			badge(c, status, active)
			body(c, cidr)
			spacer(c)
			s.btn(c, key+"-route-"+cidr, label, "quiet", func() {
				s.confirmMesh(label, p.Name+"（"+p.Address+"） · "+cidr+"\n接入设置会保存在本机。", accepted, cmd, p.Address, cidr)
			})
		})
	}
}

func (s *desktopUI) meshEndpoints(c *ui.Context, m *MeshView) {
	card(c, func() {
		row(c, func() {
			title(c, "本机直连地址")
			spacer(c)
			s.btn(c, "mesh-ep-add", "添加地址", "", func() {
				s.ask("添加直连地址", "修改后请将新的设备卡交给对方重新导入。", "添加地址", false,
					[]inputField{{Label: "IPv4 地址与 UDP 端口", Placeholder: "例如 192.168.10.25:16007"}}, func(v []string) {
						s.meshApply("已添加直连地址", "endpoint", "add", v[0])
					})
			})
		})
		for _, ep := range m.Endpoints {
			row(c, func() {
				body(c, ep)
				spacer(c)
				s.btn(c, "mesh-ep-"+ep, "移除", "quiet", func() {
					s.confirmMesh("移除地址", ep+" 将从设备卡中移除，请重新分发设备卡。", true, "endpoint", "remove", ep)
				})
			})
		}
		if len(m.Endpoints) == 0 {
			muted(c, "尚未提供直连地址")
		}
	})
}

func (s *desktopUI) meshRelays(c *ui.Context, m *MeshView) {
	card(c, func() {
		row(c, func() {
			title(c, "TCP 中继")
			spacer(c)
			s.btn(c, "mesh-relay-add", "添加中继", "", func() {
				s.ask("添加中继", "无法直连的两台设备需要添加同一个中继。中继码仅用于转发，不授予设备访问权。", "添加中继", false,
					[]inputField{{Label: "中继码", Placeholder: "粘贴 xnr1. 开头的中继码", Secret: true}}, func(v []string) {
						s.meshApply("已添加中继", "relay", "add", v[0])
					})
			})
		})
		for _, relay := range m.Relays {
			row(c, func() {
				ui.Text(c, relay.Host).FontSize(14).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				if relay.Online {
					badge(c, "在线", true)
				} else {
					badge(c, "未连接", false)
				}
				s.btn(c, "mesh-relay-"+relay.Host, "移除", "quiet", func() {
					s.confirmMesh("移除中继", "移除 "+relay.Host+" 后，仅通过这个中继连接的设备可能离线。", true, "relay", "remove", relay.Host)
				})
			})
		}
		if len(m.Relays) == 0 {
			muted(c, "仅使用直连")
		}
	})
}
