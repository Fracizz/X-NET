package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"x-net/internal/relay"
)

func (s *desktopUI) manageActions(c *ui.Context) {
	if s.page != "hub" || s.hub == nil {
		return
	}
	s.btn(c, "refresh-hub", "刷新", "", func() { s.hubCommand("status", "") })
	s.btn(c, "logout-hub", "退出管理", "", func() {
		s.run(func() error {
			s.backend.HubLogout()
			return nil
		}, func() {
			s.hub, s.hubProblem = nil, ""
		})
	})
}

func (s *desktopUI) managePage(c *ui.Context) {
	if s.page == "settings" {
		s.preferenceCards(c)
		return
	}
	m := s.hub
	if m == nil {
		card(c, func() {
			title(c, "管理自建 Hub")
			body(c, "获取多台设备共用的组网码，查看成员或管理双端邀请码。")
			row(c, func() {
				s.btn(c, "login-hub", "输入管理码", "primary", s.loginHub)
			})
		})
		muted(c, "只需加入网络时，在「概览」粘贴组网码即可。")
		return
	}

	if s.hubProblem != "" {
		note(c, "刷新失败，以下为上次状态。"+s.hubProblem)
	}
	if m.GroupEnabled {
		card(c, func() {
			row(c, func() {
				group(c, func() {
					title(c, "多设备网络")
					muted(c, fmt.Sprintf("已加入 %d / 17 台设备 · 所有设备使用同一份组网码", len(m.Members)))
				})
				s.btn(c, "group-invite", "查看组网码", "primary", func() { s.hubCommand("group", "group") })
			})
			for _, v := range m.Members {
				line(c)
				row(c, func() {
					ui.Text(c, v.Name).SingleLine().Grow(1).MinWidth(0).Tooltip(v.Name)
					body(c, v.Address.String())
				})
			}
		})
		title(c, "双端网络")
	}
	online := 0
	for _, slot := range m.Slots {
		if slot.Online {
			online++
		}
	}
	card(c, func() {
		row(c, func() {
			hubMetric(c, "Hub 地址", m.Host)
			hubMetric(c, "虚拟网段", m.Overlay)
			hubMetric(c, "设备在线", fmt.Sprintf("%d / %d", online, len(m.Slots)))
		})
	})
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(12).Children(func() {
		for _, slot := range m.Slots {
			ui.Column(c.Key(slot.Slot)).Grow(1).MinWidth(0).Children(func() {
				s.hubSlot(c, slot)
			})
		}
	})
	muted(c, "每 5 秒刷新。流量仅统计本次连接经 Hub 成功中继的数据。关闭到托盘会保留管理会话，请在离开前退出管理。")
}

func hubMetric(c *ui.Context, label, value string) {
	group(c, func() {
		muted(c, label)
		ui.Text(c, value).FontSize(14).SingleLine().Tooltip(value)
	})
}

func hubBytes(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, unit)
		}
	}
	return "—"
}

func (s *desktopUI) hubSlot(c *ui.Context, slot relay.SlotStatus) {
	card(c, func() {
		row(c, func() {
			title(c, "设备 "+slot.Slot)
			spacer(c)
			if slot.Online {
				badge(c, "在线", true)
			} else {
				badge(c, "离线", false)
			}
		})
		name := slot.Name
		if name == "" {
			name = "等待设备加入"
		}
		row(c, func() {
			ui.Text(c, name).FontSize(14).Grow(1).MinWidth(0).SingleLine().Tooltip(name)
			body(c, slot.Address)
		})
		line(c)
		row(c, func() {
			hubMetric(c, "发往对端", hubBytes(slot.TxBytes))
			hubMetric(c, "来自对端", hubBytes(slot.RxBytes))
		})
		since := "—"
		if slot.Online && slot.Since > 0 {
			since = time.Unix(slot.Since, 0).Local().Format("2006-01-02 15:04:05")
		}
		muted(c, "本次上线  "+since)
		muted(c, "共享网段")
		if len(slot.Shared) > 0 {
			body(c, strings.Join(slot.Shared, "   "))
		} else {
			body(c, "暂无共享")
		}
		line(c)
		row(c, func() {
			suffix := strings.ToLower(slot.Slot)
			s.btn(c, "invite-"+suffix, "查看邀请码", "", func() {
				s.hubCommand("invite-"+suffix, slot.Slot)
			})
			s.btn(c, "rotate-"+suffix, "重置邀请码", "danger", func() {
				s.ask("重置设备 "+slot.Slot+" 的邀请码？",
					"旧码立即失效，当前设备会断开，需要使用新码重新加入。虚拟地址保留，另一台设备的邀请码不变。",
					"重置并断开", true, nil, func([]string) {
						s.hubCommand("rotate-"+suffix, slot.Slot)
					})
			})
		})
	})
}

func (s *desktopUI) loginHub() {
	s.ask("连接 Hub 管理", "管理码只在当前窗口使用。请勿将它分发给普通设备。",
		"连接", false, []inputField{{Label: "Hub 管理码", Placeholder: "粘贴以 xna1. 开头的管理码", Secret: true}},
		func(v []string) {
			var result relay.Management
			s.run(func() error {
				var err error
				result, err = s.backend.HubLogin(s.ctx, v[0])
				return err
			}, func() {
				result.Invite = ""
				s.hub, s.hubProblem = &result, ""
			})
		})
}

func (s *desktopUI) hubCommand(action, slot string) {
	var result relay.Management
	s.run(func() error {
		var err error
		result, err = s.backend.HubAction(s.ctx, action)
		return err
	}, func() {
		// Invitations belong to the explicit reveal dialog only. Never cache
		// them in the management snapshot used for rendering or polling.
		invite := result.Invite
		result.Invite = ""
		s.hub, s.hubProblem = &result, ""
		if action == "group" {
			s.reveal("Hub 组网码", "仅分享给可信设备。持有码的人可以加入网络并访问成员虚拟 IP 上开放的服务。请留意剪贴板历史。", invite)
			return
		}
		if slot == "" {
			s.toast("Hub 状态已更新")
			return
		}
		s.reveal("设备 "+slot+" 的邀请码", "请私下交给这台设备的使用者。复制后请留意系统剪贴板历史。", invite)
	})
}

func (s *desktopUI) preferenceCards(c *ui.Context) {
	p := s.prefs
	note(c, p.Problem)
	card(c, func() {
		title(c, "连接与启动")
		setting := func(key, label, help string, value *bool, locked bool) {
			ui.Column(c.Key(key)).FillWidth().Gap(4).Children(func() {
				s.toggle(c, key, label, *value, locked, func(next bool) {
					*value = next
					p.RememberRoutes = p.Remember && p.RememberRoutes
					s.savePreferences(p)
				})
				muted(c, help)
			})
		}
		locked := s.service.Installed
		setting("remember", "记住网络并自动加入", "仅为当前 Windows 用户加密保存双端网络的设备名称和邀请码。", &p.Remember, locked)
		line(c)
		setting("remember-routes", "记住网段授权", "保存双端网络的共享、接入与映射，重启后自动恢复这些授权。", &p.RememberRoutes, locked || !p.Remember)
		line(c)
		setting("auto-start", "登录 Windows 后启动", "以当前用户权限启动桌面端。创建虚拟网卡仍需管理员权限。", &p.AutoStart, false)
		line(c)
		setting("tray", "关闭窗口时最小化到托盘", "保持组网连接。要结束程序，请从系统托盘选择退出。", &p.Tray, false)
	})
	s.serviceCard(c)
	muted(c, "主动断开双端网络会清除桌面端的入网信息与授权。多设备网络的自动启动请在「多设备组网」中设置。")
	s.aboutCard(c)
}

func (s *desktopUI) aboutCard(c *ui.Context) {
	const project = "https://github.com/Fracizz/X-NET"
	card(c, func() {
		row(c, func() {
			title(c, "关于 X-Net")
			spacer(c)
			s.copy(c, "copy-version", "复制版本信息", "X-Net "+appVersion)
		})
		muted(c, "把异地设备连成虚拟局域网，按设备授权访问共享网段。")
		body(c, "桌面版 "+appVersion)
		line(c)
		row(c, func() {
			link := func(key, label, path string) {
				s.btn(c, key, label, "quiet", func() {
					c.OpenURLThen(project+path, func(err error) {
						if err != nil {
							s.showError(err)
						}
					})
				})
			}
			link("project", "项目主页", "")
			link("docs", "使用文档", "/blob/main/README.md")
			link("releases", "版本发布", "/releases")
			link("issues", "反馈问题", "/issues")
		})
	})
}

func (s *desktopUI) savePreferences(p Preferences) {
	s.run(func() error {
		return s.backend.SetPreferences(p.Remember, p.AutoStart, p.Tray, p.RememberRoutes)
	}, func() { s.toast("设置已保存") })
}

func (s *desktopUI) serviceCard(c *ui.Context) {
	svc := s.service
	card(c, func() {
		row(c, func() {
			title(c, "Windows 开机服务")
			spacer(c)
			if svc.State != "" {
				badge(c, svc.State, svc.Running)
			}
		})
		note(c, svc.Problem)
		if svc.State == "" {
			if svc.Problem == "" {
				muted(c, "正在读取服务状态…")
			} else {
				row(c, func() {
					s.btn(c, "retry-service", "重试", "", func() {
						s.run(func() error { return nil }, nil)
					})
				})
			}
			return
		}

		if svc.Installed && svc.Phase != "" {
			phase := dualPhase(svc.Phase)
			if svc.Phase == "online" {
				phase = "Hub 中继"
				if svc.Path == "direct" {
					phase = "P2P 直连"
				}
			}
			if svc.Address != "" {
				phase = svc.Address + "  ·  " + phase
			}
			body(c, phase)
		}

		row(c, func() {
			group(c, func() {
				if svc.Installed {
					muted(c, "服务独立运行。更换网络或修改共享前，请先卸载服务。")
				} else {
					muted(c, "仅支持双端网络。以管理员身份加入并记住网络后，可启用登录前组网。")
				}
			})
			switch {
			case svc.Installed:
				s.btn(c, "uninstall-service", "卸载服务", "danger", func() {
					s.ask("卸载服务？", "将停止开机组网并清除服务授权。继续使用桌面组网时需重新输入邀请码。",
						"卸载服务", true, nil, func([]string) { s.changeService("uninstall", "卸载服务成功") })
				})
			case !s.prefs.Remember || s.state.Mesh != nil && s.state.Mesh.Running:
				ui.Button(c.Key("install-service"), "安装服务").Disabled(true)
			default:
				s.btn(c, "install-service", "安装服务", "", func() {
					text := "服务将以系统身份在登录前自动加入已保存的网络，接替桌面端。更换网络或撤销权限时需先卸载服务。"
					if s.prefs.RememberRoutes {
						text += "本机已保存的共享、接入和映射会转交给服务。"
					} else {
						text += "只转交入网信息，不保存共享或接入。"
					}
					s.ask("安装服务？", text, "安装服务", false, nil, func([]string) {
						s.changeService("install", "安装服务成功")
					})
				})
			}
		})
	})
}

func (s *desktopUI) changeService(action, success string) {
	s.run(func() error {
		_, err := s.backend.ServiceAction(action)
		return err
	}, func() { s.toast(success) })
}
