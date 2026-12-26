package main

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

func dualPhase(phase string) string {
	switch phase {
	case "idle":
		return "未加入网络"
	case "connecting":
		return "连接中"
	case "waiting":
		return "等待对端"
	case "verifying":
		return "验证隧道中"
	case "online":
		return "已连接"
	case "retry":
		return "正在重连"
	case "denied":
		return "凭据已失效"
	default:
		return "待核实"
	}
}

func dualReady(st State) bool {
	return st.Phase == "online" && st.VirtualReady && st.PeerReady && !st.Userspace
}

func dualSummary(st State) string {
	switch {
	case st.Phase != "online":
		return dualPhase(st.Phase)
	case st.Userspace:
		return "仅共享模式"
	case !st.VirtualReady:
		return "本机网卡未就绪"
	case !st.PeerReady:
		return "对端网卡未就绪"
	default:
		return "虚拟网络已连接"
	}
}

func dualTransport(path string) string {
	switch path {
	case "direct":
		return "P2P 直连"
	case "relay":
		return "Hub 中继"
	default:
		return "—"
	}
}

// choosing reports whether the overview should offer the ways to connect.
func (s *desktopUI) choosing() bool {
	m := s.state.Mesh
	return dualIdle(s.state) && !s.service.Installed && (m == nil || !m.Running)
}

func dualIdle(st State) bool { return st.Phase == "idle" || st.Phase == "" }

func (s *desktopUI) dualActions(c *ui.Context) {
	if dualIdle(s.state) && s.service.Installed {
		s.btn(c, "open-service", "服务设置", "", func() { s.goPage("settings") })
	}
}

func (s *desktopUI) dualLeave() {
	s.ask("断开网络？", "将中断连接、移除临时路由并清除已保存的入网码和本次网段授权。", "断开网络", true, nil, func([]string) {
		s.apply("已断开网络", "disconnect")
	})
}

func (s *desktopUI) dualJoin() {
	s.ask("加入网络", "请以管理员身份运行，两端各用一枚配套的 A 码或 B 码。加入后，对端可通过虚拟 IP 访问本机允许的服务。", "加入网络", false, []inputField{
		{Label: "本机名称", Value: s.state.Name, Placeholder: "输入 1 至 32 字的名称"},
		{Label: "Hub 邀请码", Placeholder: "粘贴以 xn1. 开头的邀请码", Secret: true},
	}, func(v []string) { s.apply("正在连接 Hub", "join", v[0], v[1]) })
}

func (s *desktopUI) dualShare(value string) {
	s.ask("共享本机网段", "对端可经本机向此范围发起 Ping 并访问 TCP、UDP 服务。单个 IP 按 /32 共享。修改授权会短暂重连。", "确认共享", false, []inputField{
		{Label: "IPv4 私网地址或网段", Value: value, Placeholder: "192.168.252.17 或 192.168.252.0/24", Candidates: s.state.Candidates},
	}, func(v []string) {
		ip := v[0]
		if !strings.Contains(ip, "/") {
			ip += "/32"
		}
		s.apply("已更新共享范围", "share", ip)
	})
}

func (s *desktopUI) dualAccept(prefix string) {
	alias := s.state.Suggested[prefix]
	hint := "接入 " + prefix + " 会短暂重连。映射时前缀长度须相同，主机编号保持不变。"
	if alias != "" {
		hint += " 检测到本地网段重叠，已填入建议映射。接入后请使用映射地址。"
	}
	s.ask("接入远端网段", hint, "确认接入", false, []inputField{
		{Label: "本机映射网段（可选）", Value: alias, Placeholder: "留空使用对端真实地址"},
	}, func(v []string) {
		args := []string{"accept", prefix}
		if v[0] != "" {
			args = append(args, v[0])
		}
		s.apply("已保存接入授权", args...)
	})
}

func (s *desktopUI) dualProbe(prefix Prefix, local bool) {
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
			result, err = s.backend.Probe(host, port)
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

func (s *desktopUI) dualPage(c *ui.Context) {
	st := s.state
	if st.Phase == "idle" && s.service.Installed {
		svc := s.service
		card(c, func() {
			row(c, func() {
				title(c, "Windows 服务已接管组网")
				spacer(c)
				badge(c, svc.State, svc.Running)
			})
			line(c)
			dualStats(c, [4]string{"本机虚拟地址", "对端虚拟地址", "组网状态", "连接方式"}, [4]string{svc.Address, svc.PeerAddress, dualPhase(svc.Phase), dualTransport(svc.Path)})
		})
		note(c, svc.Problem)
		muted(c, "开机服务独立运行。请用安装服务的管理员账户查看详情。更换网络或修改共享范围前，请先卸载服务。")
		return
	}
	full := s.page == "network"
	if s.choosing() && !full {
		note(c, st.Problem)
		s.choices(c)
		return
	}
	if full {
		note(c, st.Problem)
		if dualIdle(st) {
			card(c, func() {
				row(c, func() {
					group(c, func() {
						title(c, "加入网络后才能共享和接入网段")
						muted(c, "只访问对方电脑本身时，无需共享网段。")
					})
					s.btn(c, "to-overview", "去连接", "primary", func() { s.goPage("overview") })
				})
			})
		}
	} else {
		s.dualConnection(c)
		note(c, st.Problem)
	}
	if s.compact && full {
		s.dualSubnetCard(c, false, full)
		s.dualSubnetCard(c, true, full)
	} else {
		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
			for _, local := range []bool{false, true} {
				ui.Column(c).Basis(0).Grow(1).MinWidth(0).Children(func() { s.dualSubnetCard(c, local, full) })
			}
		})
	}
	if full {
		muted(c, "候选来自网卡和路由表。只有默认网关时可手动添加目标。要在重启后恢复授权，请在设置中开启「记住网段授权」。")
		return
	}
	row(c, func() {
		disclosure(c, "dual-details", "连接详情", "Hub 地址、虚拟网段", &s.showDetails)
		s.btn(c, "manage-network", "管理网段", "quiet", func() { s.goPage("network") })
	})
	if s.showDetails {
		card(c, func() {
			dualStats(c, [4]string{"Hub 地址", "虚拟网段", "连接方式", "加密"}, [4]string{cmp.Or(st.Hub, "未配置"), cmp.Or(st.Overlay, "待分配"), dualTransport(st.Path), "WireGuard"})
		})
	}
}

// choices explains the two exclusive modes before anything is configured.
func (s *desktopUI) choices(c *ui.Context) {
	choice := func(icon *ui.SVG, name, when string, steps []string, act func()) {
		ui.Column(c).Basis(0).Grow(1).MinWidth(0).Children(func() {
			card(c, func() {
				tile(c, icon, 44, c.Theme().Accent)
				ui.Text(c, name).FontSize(18).FontWeight(650)
				muted(c, when)
				line(c)
				for i, step := range steps {
					row(c, func() {
						ui.Box(c).Size(22, 22).Radius(11).Shrink(0).Background(c.Theme().Background).Center().Children(func() {
							ui.Textf(c, "%d", i+1).FontSize(12).FontWeight(600).TextColor(c.Theme().TextMuted)
						})
						ui.Text(c, step).Grow(1).MinWidth(0)
					})
				}
				ui.Row(c).Padding(4, 0, 0, 0).Gap(8).Children(act)
			})
		})
	}
	ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
		choice(iconPC, "连接两台电脑", "已有自建 Hub，两端各用一枚邀请码。",
			[]string{"向 Hub 管理员要一枚邀请码", "在这里输入邀请码", "另一台也加入后自动连通"}, func() {
				s.btn(c, "join", "输入邀请码", "primary", s.dualJoin)
			})
		m := s.state.Mesh
		if m == nil || m.Address == "" {
			choice(iconMesh, "连接多台设备", "三台及以上，或者没有 Hub。",
				[]string{"为这台电脑创建身份", "与对方互换设备卡", "核对指纹后启动网络"}, func() {
					s.btn(c, "mesh-init", "创建本机身份", "primary", s.meshInit)
				})
			return
		}
		choice(iconMesh, "连接多台设备", fmt.Sprintf("本机身份 %s，已添加 %d 台设备。", m.Address, len(m.Peers)),
			[]string{"与对方互换设备卡", "核对指纹后添加设备", "启动网络，通过虚拟 IP 互访"}, func() {
				s.btn(c, "mesh-start", "启动网络", "primary", func() { s.meshApply("已启动多设备网络", "up") })
				s.btn(c, "mesh-open", "管理设备", "", func() { s.goPage("mesh") })
			})
	})
	row(c, func() {
		muted(c, "两种方式同时只能启用一种，以后可以切换。")
		spacer(c)
		muted(c, "你是 Hub 管理员？")
		s.btn(c, "to-hub", "去分发邀请码", "quiet", func() { s.goPage("hub") })
	})
}

func dualStats(c *ui.Context, labels, values [4]string) {
	row(c, func() {
		for i, key := range labels {
			weight := float32(1)
			if i == 0 {
				weight = 1.5
			}
			ui.Column(c).Basis(0).Grow(weight).MinWidth(0).Gap(4).Children(func() {
				muted(c, key)
				ui.Text(c, cmp.Or(values[i], "—")).FontSize(14).FontWeight(600).MaxLines(1).Tooltip(values[i])
			})
		}
	})
}

// dualHeadline says what is happening and what to do next.
func dualHeadline(st State) (heading, detail string) {
	switch {
	case dualReady(st):
		return "已连接到" + cmp.Or(st.PeerName, "对端"), fmt.Sprintf("%s，延迟 %d ms，WireGuard 加密", dualTransport(st.Path), st.RTT)
	case st.Phase == "connecting":
		return "正在连接 Hub", "通常几秒内完成。"
	case st.Phase == "waiting":
		return "等待另一台电脑加入", "请在另一台电脑使用配套邀请码加入。等待期间可选择本机共享范围。"
	case st.Phase == "verifying":
		return "正在建立加密隧道", "已找到对端，正在验证连接。"
	case st.Phase == "retry":
		return "连接中断，正在重连", "恢复后会自动连上，无需操作。"
	case st.Phase == "denied":
		return "邀请码已失效", "请向 Hub 管理员索取新的邀请码。"
	default:
		return dualSummary(st), "隧道已建立，暂时不能通过虚拟 IP 互访。"
	}
}

func (s *desktopUI) dualConnection(c *ui.Context) {
	st := s.state
	t := c.Theme()
	ready := dualReady(st)
	card(c, func() {
		row(c, func() {
			icon, color := iconWait, t.Accent
			switch {
			case ready:
				icon, color = iconCheck, t.Success
			case st.Phase == "denied" || st.Phase == "retry" || st.Phase == "online":
				icon, color = iconWarn, t.Danger
			}
			heading, detail := dualHeadline(st)
			tile(c, icon, 44, color)
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Padding(0, 0, 0, 6).Children(func() {
				ui.Text(c, heading).FontSize(19).FontWeight(650).MaxLines(1).Tooltip(heading)
				muted(c, detail)
			})
			if ready {
				s.btn(c, "test-peer", "测试连接", "", func() {
					s.apply(st.PeerAddress+" 可以连通", "ping", st.PeerAddress)
				})
			}
			if st.Phase == "denied" {
				s.btn(c, "replace-invite", "更换邀请码", "primary", s.dualJoin)
			}
			s.btn(c, "disconnect", "断开", "", s.dualLeave)
		})
		ui.Row(c).FillWidth().Padding(14, 16).Gap(16).Radius(10).Background(t.Background).AlignItems(ui.Center).Children(func() {
			s.dualNode(c, "local", st.Name, "本机", st.Address, st.VirtualReady)
			ui.Box(c).Grow(1).MinWidth(40).Height(14).Draw(func(p *ui.Painter, r ui.Rect) {
				color := t.Border.Mix(t.TextMuted, 0.35)
				y := r.Y + 7
				if ready {
					color = t.Accent
					p.Line(r.X+4, y, r.X+r.W-4, y, 2, color)
				} else {
					for x := r.X + 12; x < r.X+r.W-12; x += 9 {
						p.Line(x, y, x+4, y, 2, color)
					}
				}
				p.FillPath((&ui.Path{}).Circle(r.X+4, y, 4), color)
				p.FillPath((&ui.Path{}).Circle(r.X+r.W-4, y, 4), color)
			})
			s.dualNode(c, "peer", cmp.Or(st.PeerName, "另一台电脑"), "对端", st.PeerAddress, st.PeerReady)
		})
	})
}

func (s *desktopUI) dualNode(c *ui.Context, key, name, role, address string, live bool) {
	ui.Row(c).Gap(12).MinWidth(0).Shrink(1).AlignItems(ui.Center).Children(func() {
		color := c.Theme().TextMuted
		if live {
			color = c.Theme().Accent
		}
		tile(c, iconPC, 38, color)
		ui.Column(c).Gap(3).MinWidth(0).Shrink(1).Children(func() {
			ui.Row(c).Gap(8).MinWidth(0).AlignItems(ui.Center).Children(func() {
				ui.Text(c, name).FontWeight(600).MaxLines(1).MinWidth(0).Shrink(1).Tooltip(name)
				ui.Text(c, role).FontSize(13).TextColor(c.Theme().TextMuted).Shrink(0)
			})
			if address != "" {
				s.address(c, key+"-ip", address)
			} else {
				muted(c, "等待分配地址")
			}
		})
	})
}

// Keep grants visible when a local route disappears or the remote machine
// temporarily stops advertising an accepted network. Never infer consent from
// the candidate list or from overlap with another prefix.
type dualSubnet struct {
	remote, access  Prefix
	detail, via     string
	enabled, active bool
}

func dualSubnets(st State, local bool) []dualSubnet {
	var order []Prefix
	via := make(map[Prefix]string)
	if local {
		order = slices.Clone(st.Shared)
		for _, candidate := range st.Candidates {
			p := candidate.CIDR
			order = append(order, p)
			via[p] = "直连 · " + candidate.Interface
			if candidate.Gateway != "" {
				via[p] = "经网关 " + candidate.Gateway + " · " + candidate.Interface
			}
		}
	} else {
		order = append(slices.Clone(st.Offered), st.Accepted...)
	}
	seen := make(map[Prefix]bool)
	var rows []dualSubnet
	for _, p := range order {
		if seen[p] {
			continue
		}
		seen[p] = true
		entry := dualSubnet{remote: p, access: p}
		if local {
			entry.enabled = slices.Contains(st.Shared, p)
			entry.active = entry.enabled
			entry.via = cmp.Or(via[p], "手动添加")
			if entry.enabled {
				entry.detail = "共享中"
			} else {
				entry.detail = entry.via
			}
		} else {
			entry.enabled = slices.Contains(st.Accepted, p)
			entry.active = slices.Contains(st.Active, p)
			for _, mapping := range st.Mappings {
				if mapping.Remote == p {
					entry.access = mapping.Local
					break
				}
			}
			switch {
			case entry.active:
				entry.detail = "已接入"
			case entry.enabled && st.Problem != "":
				entry.detail = "接入失败"
			case entry.enabled:
				entry.detail = "等待接入"
			case !st.VirtualReady || st.Phase != "online":
				entry.detail = "未接入"
			case st.Suggested[p.String()] != "":
				entry.detail = "本地网段重叠 · 可映射接入"
			default:
				entry.detail = "可接入"
			}
		}
		rows = append(rows, entry)
	}
	return rows
}

func (s *desktopUI) dualSubnetCard(c *ui.Context, local, full bool) {
	st := s.state
	rows := dualSubnets(st, local)
	name, hint, empty, key := "我能访问的网段", "对方共享的局域网，打开后即可访问。", "对方还没有共享网段", "remote-"
	if local {
		name, hint, empty, key = "我共享给对方的网段", "只有打开的网段对方才能访问。", "未检测到可共享的私网", "local-"
	}
	idle := dualIdle(st)
	card(c, func() {
		row(c, func() {
			group(c, func() {
				title(c, name)
				muted(c, hint)
			})
			if full && local && !idle {
				s.btn(c, "add-subnet", "添加网段", "", func() { s.dualShare("") })
			}
		})
		if len(rows) == 0 {
			line(c)
			muted(c, empty)
		}
		for i, sub := range rows {
			if !full && i == 3 {
				s.btn(c, key+"all", fmt.Sprintf("查看全部 %d 个网段", len(rows)), "quiet", func() { s.goPage("network") })
				break
			}
			prefix := sub.remote.String()
			id := key + prefix
			line(c)
			ui.Row(c.Key(id)).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				group(c, func() {
					ui.Text(c, prefix).FontWeight(550)
					if sub.access != sub.remote {
						muted(c, "映射到 "+sub.access.String())
					}
					detail := sub.detail
					if local {
						detail = "未共享 · " + sub.via
						if sub.active {
							detail = "共享中 · " + sub.via
						}
					}
					if sub.active {
						ui.Text(c, detail).FontSize(13).TextColor(c.Theme().Success)
					} else {
						muted(c, detail)
					}
				})
				if full && sub.active {
					s.btn(c, id+"-test", "验证服务", "quiet", func() { s.dualProbe(sub.access, local) })
				}
				label, undo, cmd, reason := "接入", "取消接入", "drop", "这将移除对应的临时路由和接入授权。"
				if local {
					label, undo, cmd, reason = "共享", "停止共享", "unshare", "对端将无法再经本机访问该网段。"
				}
				// A saved grant can always be withdrawn, even while offline.
				blocked := !sub.enabled && (idle || !local && (!st.VirtualReady || st.Phase != "online"))
				s.grant(c, id+"-grant", label+" "+prefix, sub.enabled, blocked, func() {
					switch {
					case sub.enabled:
						s.ask(undo+"？", prefix+"。"+reason+"连接会短暂中断。", undo, true, nil, func([]string) {
							s.apply("已更新网段授权", cmd, prefix)
						})
					case local:
						s.dualShare(prefix)
					default:
						s.dualAccept(prefix)
					}
				})
			})
		}
	})
}
