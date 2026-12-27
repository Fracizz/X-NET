package main

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// choosing reports whether this device can join or start a network now.
func (s *desktopUI) choosing() bool {
	m := s.state.Mesh
	return !s.retiredService() && (m == nil || !m.Running)
}

// retiredService is a boot service left by the removed two-device mode.
func (s *desktopUI) retiredService() bool { return s.service.Installed && !s.service.Mesh }

func (s *desktopUI) retiredNotice(c *ui.Context) {
	switch {
	case s.retiredService():
		note(c, "旧版双端网络已移除，但它的开机服务尚未卸载。请先卸载该服务，再用邀请码加入多设备网络。")
		row(c, func() {
			s.btn(c, "retired-service", "前往设置卸载", "primary", func() { s.goPage("settings") })
		})
	case s.prefs.Retired:
		note(c, "旧版双端网络已移除。请用管理员生成的 xni1. 邀请码重新加入，本机虚拟 IP 会变为 10.89.0.x。")
	}
}

func (s *desktopUI) meshJoinPage(c *ui.Context) {
	note(c, s.state.Problem)
	s.retiredNotice(c)
	if s.retiredService() {
		return
	}
	m := s.state.Mesh
	if m != nil {
		note(c, m.Problem)
	}
	if s.service.Mesh && m == nil {
		return // the service owns the network but did not answer
	}
	s.groupJoinCard(c)
	if m != nil && m.Revoked {
		s.btn(c, "group-forget", "忘记此网络", "quiet", func() {
			s.ask("忘记此网络？", "删除本机在该网络的身份和授权。重新加入时无需先执行此操作。", "忘记网络", true, nil, func([]string) { s.meshApply("已忘记网络", "forget") })
		})
	}
	if m == nil || m.Managed || m.Address == "" {
		return
	}
	card(c, func() {
		row(c, func() {
			tile(c, iconMesh, 40, c.Theme().Accent)
			beside(c, func() {
				title(c, "手动组网")
				muted(c, fmt.Sprintf("本机身份 %s，已添加 %d 台设备", m.Address, len(m.Peers)))
			})
			s.btn(c, "mesh-open", "管理设备", "quiet", func() { s.goPage("mesh") })
			s.btn(c, "mesh-start", "启动网络", "", func() { s.meshApply("已启动多设备网络", "up") })
		})
	})
}

func (s *desktopUI) meshInit() {
	s.ask("创建本机身份", "每台设备使用不同的虚拟 IP，范围为 10.89.0.1 至 10.89.0.254。私钥仅在本机保存。", "创建身份", false, []inputField{
		{Label: "设备名称", Value: s.state.Name, Placeholder: "本机名称"},
		{Label: "固定虚拟 IP", Placeholder: "例如 10.89.0.1"},
		{Label: "本机直连端口 · UDP", Value: "16007"},
	}, func(v []string) {
		s.run(func() error { _, err := s.backend.Mesh([]string{"init", v[0], v[1], v[2]}); return err }, func() {
			s.goPage("mesh")
			s.toast("已创建身份，请与对方互换设备卡")
		})
	})
}

func (s *desktopUI) meshCard() {
	m := s.state.Mesh
	var card string
	s.run(func() error {
		result, err := s.backend.Mesh([]string{"card"})
		card = result.Card
		return err
	}, func() {
		s.reveal("我的设备卡", m.Name+" · "+m.Address+"\n公钥指纹 "+m.Fingerprint+"\n设备卡包含公钥和直连地址。请与对方互换设备卡并核对指纹。", card)
	})
}

func (s *desktopUI) meshActions(c *ui.Context) {
	m := s.state.Mesh
	if m != nil && m.Managed {
		s.groupActions(c, m)
		return
	}
	if m == nil || m.Address == "" {
		s.btn(c, "mesh-init", "创建本机身份", "primary", s.meshInit)
		return
	}
	s.btn(c, "mesh-card", "我的设备卡", "", s.meshCard)
	if !m.Running {
		s.btn(c, "mesh-add", "添加设备", "", s.addMeshPeer)
		s.btn(c, "mesh-start", "启动网络", "primary", func() { s.meshApply("已启动多设备网络", "up") })
		return
	}
	s.btn(c, "mesh-add", "添加设备", "primary", s.addMeshPeer)
	s.more(c, "mesh-more", "更多网络操作", func(menu *ui.Menu) {
		if menu.Item("停止网络").Danger().Chosen() {
			s.ask("停止多设备网络？", "全部多设备连接将断开，并取消随客户端启动。本机保留设备和网段授权。", "停止网络", true, nil, func([]string) {
				s.meshApply("已停止多设备网络", "down")
			})
		}
	})
}

func meshSummary(m *MeshView) string {
	if m.Managed && !m.Running {
		return "Hub 网络已停止"
	}
	if !m.Running {
		return fmt.Sprintf("网络已停止，共 %d 台设备", len(m.Peers))
	}
	online := 0
	for _, p := range m.Peers {
		if p.Online {
			online++
		}
	}
	if m.Managed {
		return fmt.Sprintf("共有 %d 台设备，已连接 %d 台其他设备", len(m.Peers)+1, online)
	}
	return fmt.Sprintf("%d 台在线，共 %d 台", online, len(m.Peers))
}

// Preview and confirmation operate on exactly the same card. The preview
// contains only public information, never the original pasted value.
func (s *desktopUI) addMeshPeer() {
	s.ask("添加设备", "仅添加可信设备。对方可以访问本机虚拟 IP 上开放的服务。对方共享给你的网段会自动接入。", "核对设备", false,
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

// The roster can change while a confirmation dialog is open. Bind the
// operation to the peer shown in that dialog, including after IP reuse.
func (s *desktopUI) grantArgs(peer MeshPeerView, action, prefix string) []string {
	args := []string{action, peer.Address, prefix}
	if s.state.Mesh != nil && s.state.Mesh.Managed {
		args = append(args, peer.Fingerprint)
	}
	return args
}

func (s *desktopUI) shareMeshRoute(peer MeshPeerView) {
	args := s.grantArgs(peer, "share", "")
	const everyone = "全部设备（含以后加入的）"
	s.ask("共享网段", "让其他设备访问本机能到达的内网目标，默认只共享给 "+peer.Name+"（"+peer.Address+"）。对方会自动接入，单个 IP 按 /32 共享。", "确认共享", false,
		[]inputField{{Label: "选择或输入内网目标", Placeholder: "192.168.252.17 或 192.168.252.0/24", Candidates: s.state.Candidates},
			{Label: "共享给", Value: "仅此设备", Choices: []string{"仅此设备", everyone}}}, func(v []string) {
			target := v[0]
			if !strings.Contains(target, "/") {
				target += "/32"
			}
			if v[1] == everyone {
				s.meshApply("已向全部设备共享 "+target, "share", "all", target)
				return
			}
			args[2] = target
			s.meshApply("已向 "+peer.Name+" 共享 "+target, args...)
		})
}

func (s *desktopUI) confirmMesh(label, text string, danger bool, args ...string) {
	if s.state.Mesh != nil && s.state.Mesh.Running && len(args) > 0 && args[0] == "relay" {
		text += "\n修改中继会短暂重连。"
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
		if s.service.Installed {
			note(c, "请先在「设置」卸载开机服务，再手动组网。")
		}
		card(c, func() {
			title(c, "没有 Hub 时使用")
			muted(c, "点击「创建本机身份」，再与对方互换设备卡。有 Hub 时请在「设备」粘贴邀请码，无需手动组网。")
		})
		return
	}
	if s.retiredService() {
		s.retiredNotice(c)
	}
	if m.Running && !m.VirtualReady {
		note(c, "虚拟网卡未就绪，暂时不能通过虚拟 IP 互访。请确认以管理员身份运行，再停止并重新启动网络。")
	}
	if m.Managed {
		s.groupLocal(c, m)
	}
	s.sharedAll(c, m)
	t := c.Theme()
	panel(c).Children(func() {
		if len(m.Peers) == 0 {
			ui.Column(c).FillWidth().Padding(34, 18).Gap(10).AlignItems(ui.Center).Children(func() {
				tile(c, iconMesh, 48, t.Accent)
				if m.Managed {
					title(c, "等待其他设备加入")
					if m.Admin {
						muted(c, "点击「添加设备」，在另一台设备粘贴邀请码即可加入。")
					} else {
						muted(c, "在管理员设备上点击「添加设备」，即可邀请更多设备。")
					}
					return
				}
				title(c, "还没有添加设备")
				muted(c, "把「我的设备卡」发给对方，再添加对方的设备卡。双方都添加后才能连接。")
			})
		}
		for i, p := range m.Peers {
			if i > 0 {
				line(c)
			}
			s.meshPeer(c, p)
		}
	})
	if m.Managed {
		if m.Admin && s.fleet != nil && len(s.fleet.Invitations) > 0 {
			card(c, func() {
				title(c, "未使用的邀请")
				s.invitations(c, s.fleet, true)
			})
		}
		return
	}
	if s.page != "mesh" {
		s.btn(c, "mesh-transport", "管理直连地址和中继", "quiet", func() { s.goPage("mesh"); s.showLinks = true })
		return
	}
	card(c, func() {
		row(c, func() {
			disclosure(c, "mesh-links", "高级连接设置", meshLinks(m), &s.showLinks)
			s.toggle(c, "mesh-auto", "随客户端启动", m.AutoStart, !m.Running, func(on bool) {
				if on {
					s.meshApply("已启用随客户端启动", "autostart", "on")
				} else {
					s.meshApply("已取消随客户端启动", "autostart", "off")
				}
			})
		})
	})
	if s.showLinks {
		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Basis(0).Grow(1).MinWidth(0).Children(func() { s.meshEndpoints(c, m) })
			ui.Column(c).Basis(0).Grow(1).MinWidth(0).Children(func() { s.meshRelays(c, m) })
		})
		row(c, func() {
			muted(c, "本机 "+m.Address+" · UDP "+strings.TrimPrefix(m.Listen, ":")+" · 指纹 "+m.Fingerprint)
			s.copy(c, "mesh-fingerprint", "复制指纹", m.Fingerprint)
		})
	}
	muted(c, "设备和授权保存在本机。修改中继会短暂重连。")
}

func meshLinks(m *MeshView) string {
	text := fmt.Sprintf("%d 个直连地址，", len(m.Endpoints))
	if len(m.Relays) == 0 {
		return text + "无中继"
	}
	online := 0
	for _, relay := range m.Relays {
		if relay.Online {
			online++
		}
	}
	return text + fmt.Sprintf("%d / %d 个中继在线", online, len(m.Relays))
}

// peerIndent aligns what follows a peer's first row with its name.
const peerIndent = 40 + 8 + 6

func (s *desktopUI) meshPeer(c *ui.Context, p MeshPeerView) {
	key := "peer-" + p.Address
	t := c.Theme()
	color, status := t.TextMuted, "离线"
	if p.Online {
		color, status = t.Accent, "在线"
		switch p.Path {
		case "direct":
			status = "在线，直连"
		case "relay":
			status = "在线，经中继"
		}
	}
	member := s.member(p)
	ui.Column(c.Key(key)).FillWidth().Padding(15, 18).Gap(8).Children(func() {
		row(c, func() {
			tile(c, iconPC, 40, color)
			beside(c, func() {
				row(c, func() {
					ui.Text(c, p.Name).FontSize(15).FontWeight(650).SingleLine().MinWidth(0).Shrink(1).Tooltip(p.Name)
					if member != nil && member.Admin {
						tag(c, "管理员", true)
					}
					badge(c, status, p.Online)
				})
				s.address(c, key+"-ip", p.Address)
			})
			if p.Online {
				s.btn(c, key+"-ping", "测试连接", "", func() {
					s.testConnection(p.Address, p.Fingerprint)
				})
			}
			s.btn(c, key+"-share", "共享网段", "", func() { s.shareMeshRoute(p) })
			s.more(c, key+"-more", p.Name+" 的更多操作", func(menu *ui.Menu) {
				if menu.Item("查看公钥指纹").Chosen() {
					s.reveal(p.Name+" 的公钥指纹", "请与对方的本机公钥指纹核对，两者应完全一致。", p.Fingerprint)
				}
				if s.state.Mesh.Managed {
					if member == nil {
						return
					}
					if member.Admin {
						if menu.Item("取消管理员").Chosen() {
							s.changeRole(*member, true)
						}
					} else if s.fleet.Promotion && menu.Item("设为管理员").Chosen() {
						s.changeRole(*member, true)
					}
					menu.Separator()
					if menu.Item("移除设备").Danger().Chosen() {
						s.removeMember(*member, true)
					}
					return
				}
				menu.Separator()
				if menu.Item("移除设备").Danger().Chosen() {
					s.confirmMesh("移除设备", "将同时移除对 "+p.Name+"（"+p.Address+"）的信任与网段授权。", true, "remove", p.Address)
				}
			})
		})
		if !p.Online && member != nil {
			ui.Row(c).Margin(0, 0, 0, peerIndent).Children(func() { muted(c, "最后在线 "+lastSeen(s.fleet, *member)) })
		}
		if p.Online {
			latency := "延迟待测"
			if p.LatencyMS > 0 {
				latency = fmt.Sprintf("延迟 %d ms", p.LatencyMS)
			}
			stats := []string{latency}
			if p.TxBytes+p.RxBytes == 0 {
				stats = append(stats, "暂无流量")
			} else {
				stats = append(stats, "↑ "+hubBytes(p.TxBps)+"/s", "↓ "+hubBytes(p.RxBps)+"/s", "累计发送 "+hubBytes(p.TxBytes)+" · 接收 "+hubBytes(p.RxBytes))
			}
			ui.Row(c).Margin(0, 0, 0, peerIndent).Gap(16).Children(func() {
				for _, text := range stats {
					muted(c, text)
				}
			})
			if p.PathReason != "" {
				ui.Row(c).Margin(0, 0, 0, peerIndent).Children(func() { muted(c, "未直连："+p.PathReason) })
			}
		}
		// access is the range to use on this device, which a mapping changes.
		subnet := func(id, label string, prefix, access Prefix, status string, on, active bool, change func()) {
			cidr := prefix.String()
			ui.Row(c.Key(id)).Margin(0, 0, 0, peerIndent).Padding(8, 12).Gap(10).Radius(9).Background(well).AlignItems(ui.Center).Children(func() {
				ui.Text(c, cidr).FontWeight(550).Shrink(0)
				if access != prefix {
					tag(c, "访问 "+access.String(), true)
				}
				color := t.TextMuted
				if active {
					color = t.Success
				}
				ui.Text(c, status).FontSize(13).TextColor(color).Tooltip(status).SingleLine().Grow(1).MinWidth(0)
				alias, conflict := p.Suggested[cidr]
				switch {
				case label != "接入":
				case access != prefix:
					s.btn(c, id+"-map", "更改映射", "quiet", func() { s.mapMeshRoute(p, cidr, access.String(), true) })
				case on && conflict:
					s.btn(c, id+"-map", "换个网段访问", "", func() { s.mapMeshRoute(p, cidr, alias, false) })
				}
				if active && s.state.Mesh.Running {
					s.btn(c, id+"-probe", "验证服务", "quiet", func() {
						direction := "tunnel"
						if label == "共享" {
							direction = "local"
						}
						s.serviceProbe(access, label == "共享", p.Fingerprint, direction, access.String())
					})
				}
				s.grant(c, id+"-grant", label+" "+cidr, on, false, change)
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
			status := "对方共享，本机已关闭"
			if accepted {
				status = p.RouteProblems[cidr]
				if active {
					status = "对方共享，已接入"
					if localRoute(prefix, p.Mapped) != prefix {
						status = "已接入" // the row also shows the mapped range
					}
				}
			}
			subnet(key+"-route-"+cidr, "接入", prefix, localRoute(prefix, p.Mapped), status, accepted, active, func() {
				if accepted {
					s.confirmMesh("取消接入", p.Name+"（"+p.Address+"） · "+cidr+"\n本机会记住此选择，重新连接后也不会自动接入该网段。", true, s.grantArgs(p, "drop", cidr)...)
				} else {
					s.meshApply("已恢复接入 "+cidr, s.grantArgs(p, "accept", cidr)...)
				}
			})
		}
		for _, prefix := range p.Shared {
			if slices.Contains(s.state.Mesh.SharedAll, prefix) {
				continue // listed once for all devices
			}
			cidr := prefix.String()
			subnet(key+"-unshare-"+cidr, "共享", prefix, prefix, "我共享给对方", true, true, func() {
				s.confirmMesh("撤销共享", p.Name+"（"+p.Address+"）将无法再通过本机访问 "+cidr+"。", true, s.grantArgs(p, "unshare", cidr)...)
			})
		}
	})
}

// mapMeshRoute lets this device reach a LAN whose addresses it already uses.
func (s *desktopUI) mapMeshRoute(p MeshPeerView, cidr, alias string, mapped bool) {
	text := p.Name + " 的 " + cidr + " 与正在使用的网段重叠，无法直接访问。映射后，请用下面的网段访问，最后几位保持不变。"
	if r, err := netip.ParsePrefix(cidr); err == nil && r.Bits() == 24 {
		if a, err := netip.ParsePrefix(alias); err == nil {
			from, to := r.Addr().As4(), a.Addr().As4()
			from[3], to[3] = 17, 17
			text += "例如 " + netip.AddrFrom4(from).String() + " 改用 " + netip.AddrFrom4(to).String() + "。"
		}
	}
	text += "只影响本机，对方无需修改。"
	placeholder := "前缀长度须相同，例如 10.201.252.0/24"
	if mapped {
		text += "留空则取消映射。"
		placeholder = "留空则取消映射"
	}
	s.ask("换个网段访问", text, "保存映射", false, []inputField{{Label: "本机使用的网段", Value: alias, Placeholder: placeholder}}, func(v []string) {
		local, done := v[0], "已映射，请用 "+v[0]+" 访问"
		if local == "" {
			if !mapped {
				s.modal.problem = "请填写本机使用的网段"
				return
			}
			local, done = "off", "已取消映射"
		}
		args := []string{"map", p.Address, cidr, local}
		if s.state.Mesh != nil && s.state.Mesh.Managed {
			args = append(args, p.Fingerprint)
		}
		s.meshApply(done, args...)
	})
}

func (s *desktopUI) serviceProbe(prefix Prefix, local bool, scope ...string) {
	path := "经隧道访问接入网段 "
	if local {
		path = "从本机访问共享网段 "
	}
	ip := prefix.Addr().String()
	value := ""
	if prefix.Bits() == 32 {
		value = ip
	}
	s.ask("验证 TCP 服务", path+prefix.String()+"，只连接填写的地址和端口。", "验证连接", false, []inputField{
		{Label: "目标 IPv4 地址", Value: value, Placeholder: ip},
		{Label: "TCP 端口", Placeholder: "填写实际服务端口"},
	}, func(v []string) {
		host, port := v[0], v[1]
		var result ProbeResult
		s.run(func() error {
			var err error
			result, err = s.backend.Probe(host, port, scope...)
			if err != nil {
				return err
			}
			if !result.Reachable {
				return errors.New(cmp.Or(result.Problem, "TCP 连接失败"))
			}
			return nil
		}, func() { s.toast(fmt.Sprintf("%s 连接成功 · %d ms", result.Target, result.ElapsedMS)) })
	})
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
				s.btn(c, "mesh-ep-"+ep, "移除", "link", func() {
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
				s.btn(c, "mesh-relay-"+relay.Host, "移除", "link", func() {
					s.confirmMesh("移除中继", "移除 "+relay.Host+" 后，仅通过这个中继连接的设备可能离线。", true, "relay", "remove", relay.Host)
				})
			})
		}
		if len(m.Relays) == 0 {
			muted(c, "仅使用直连")
		}
	})
}
