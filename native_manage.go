package main

import (
	"errors"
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
	s.btn(c, "refresh-hub", "刷新", "", func() { s.runHub("status", s.deviceHub) })
	s.btn(c, "logout-hub", "退出管理", "", s.logoutHub)
}

func (s *desktopUI) logoutHub() {
	s.run(s.backend.HubLogout, func() {
		s.hub, s.hubProblem, s.deviceHub, s.hubSaved, s.hubLoggedOut = nil, "", false, false, true
		s.toast("已退出管理并清除本机保存的管理码，组网连接不受影响")
	})
}

func (s *desktopUI) joinManagedHub() {
	s.ask("本机加入此网络？", "本机将以管理员身份加入 "+s.hub.Host+"，并随客户端自动连接。成员可访问本机虚拟 IP 上开放的服务。", "确认加入", false, nil, func([]string) {
		s.run(s.backend.JoinManagedHub, func() { s.goPage("overview"); s.toast("已加入 Hub 网络") })
	})
}

func (s *desktopUI) managePage(c *ui.Context) {
	if s.page == "settings" {
		s.preferenceCards(c)
		return
	}
	m := s.hub
	if m == nil {
		if s.hubSaved {
			card(c, func() {
				row(c, func() {
					group(c, func() {
						title(c, "已保存 Hub 管理码")
						if s.busy {
							muted(c, "正在连接 Hub…")
						} else {
							muted(c, "可重新连接，或输入新的管理码。")
						}
					})
					s.btn(c, "retry-hub", "重新连接", "", func() { s.runHub("status", false) })
					s.btn(c, "forget-hub", "忘记管理码", "danger", s.logoutHub)
				})
			})
		}
		card(c, func() {
			row(c, func() {
				hero(c, iconHub, c.Theme().Accent)
				beside(c, func() {
					ui.Text(c, "管理自建 Hub").FontSize(18).FontWeight(650)
					muted(c, "用于重置管理码，或远程管理其他 Hub。输入管理码不会让本机加入网络。")
				})
				if v := s.state.Mesh; v != nil && v.Managed {
					if v.Admin {
						s.btn(c, "device-hub", "管理当前网络", "primary", func() { s.runHub("status", true) })
					} else {
						s.btn(c, "promote", "导入管理码", "", s.upgradeAdmin)
					}
				}
				s.btn(c, "login-hub", "输入管理码", "primary", s.loginHub)
			})
		})
		muted(c, "要让本机加入网络，请在「设备」粘贴邀请码或管理码。")
		return
	}

	if s.hubProblem != "" {
		note(c, "刷新失败，以下为上次状态。"+s.hubProblem)
	}
	if !m.GroupEnabled {
		note(c, "此 Hub 版本过旧，不支持多设备网络，请先升级 Hub。")
		return
	}
	card(c, func() {
		row(c, func() {
			group(c, func() {
				title(c, "多设备网络")
				ui.Text(c, "Hub 地址  "+m.Host).FontSize(13).TextColor(c.Theme().TextMuted).SingleLine().Selectable().Tooltip(m.Host)
			})
			muted(c, fmt.Sprintf("已加入 %d / 17 台设备", len(m.Members)))
			if m.TimedEnrollment {
				if len(m.Members) > 0 || s.deviceHub {
					s.btn(c, "group-invite", "添加设备", "primary", func() { s.runHub(quickInvite, s.deviceHub) })
				}
				s.more(c, "admin-options", "管理选项", func(menu *ui.Menu) {
					if menu.Item("重置管理码").Danger().Chosen() {
						s.rotateAdmin(false)
					}
					if menu.Item("重置并撤销全部管理员").Danger().Chosen() {
						s.rotateAdmin(true)
					}
				})
			}
		})
		if m.TimedEnrollment && !s.deviceHub && s.choosing() && (s.state.Mesh == nil || !s.state.Mesh.Managed) {
			line(c)
			row(c, func() {
				group(c, func() {
					title(c, "本机尚未加入此网络")
					muted(c, "加入后可通过虚拟 IP 与其他设备互访。")
				})
				s.btn(c, "join-managed-hub", "本机加入网络", "primary", s.joinManagedHub)
			})
		}
		if !m.TimedEnrollment {
			muted(c, "请升级 Hub 后使用限时邀请。")
		}
		s.invitations(c, m, s.deviceHub)
		for _, v := range m.Members {
			line(c)
			row(c, func() {
				own := s.state.Mesh != nil && s.state.Mesh.Managed && s.state.Mesh.Fingerprint == meshFingerprint(v.Key)
				tile(c, iconPC, 36, c.Theme().Accent)
				beside(c, func() {
					row(c, func() {
						ui.Text(c, v.Name).FontWeight(600).SingleLine().Shrink(1).MinWidth(0).Tooltip(v.Name)
						if own {
							tag(c, "本机", true)
						}
						if v.Admin {
							tag(c, "管理员", true)
						} else {
							tag(c, "成员", false)
						}
					})
					detail := v.Address.String()
					if m.GroupAdmin {
						detail += "  ·  最后在线 " + lastSeen(m, v)
					}
					muted(c, detail)
				})
				if own {
					return // use 退出网络 on the device page
				}
				if v.Admin {
					s.btn(c, v.DemoteAction(), "取消管理员", "quiet", func() { s.changeRole(v, s.deviceHub) })
				} else if m.Promotion {
					s.btn(c, v.PromoteAction(), "设为管理员", "quiet", func() { s.changeRole(v, s.deviceHub) })
				}
				if m.GroupAdmin {
					s.btn(c, v.RemoveAction(), "移除", "danger", func() { s.removeMember(v, s.deviceHub) })
				}
			})
		}
	})
	muted(c, "每 5 秒刷新。退出管理会清除本机保存的管理码，不会退出网络。")
}

func lastSeen(m *relay.Management, v relay.Member) string {
	if t := m.LastSeen[v.Address.String()]; t > 0 {
		return time.Unix(t, 0).Local().Format("2006-01-02 15:04")
	}
	return "暂无记录"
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

func (s *desktopUI) loginHub() {
	s.ask("连接 Hub 管理", "仅用于管理，不会让本机加入网络。管理码加密保存在当前 Windows 账户下。共用电脑请选择「仅本次」。退出管理会清除已保存的管理码。",
		"连接", false, []inputField{
			{Label: "Hub 管理码", Placeholder: "粘贴以 xna1. 开头的管理码", Secret: true},
			{Label: "登录方式", Value: "记住管理码", Choices: []string{"记住管理码", "仅本次"}},
		},
		func(v []string) {
			remember := v[1] == "记住管理码"
			var result relay.Management
			s.run(func() error {
				var err error
				result, err = s.backend.HubLogin(s.ctx, v[0], remember)
				return err
			}, func() {
				s.hubSaved, s.hubLoggedOut = remember, false
				result.Invite = ""
				s.hub, s.hubProblem, s.deviceHub = &result, "", false
			})
		})
}

func (s *desktopUI) runHub(action string, device bool) {
	// On the device page an administrator acts with this device's own role.
	fleet := device && s.page != "hub"
	fetch := s.hubBackend(device)
	var result relay.Management
	var saveFailed bool
	s.run(func() error {
		var err error
		result, err = fetch(s.ctx, action)
		if errors.Is(err, errHubSave) && result.Invite != "" {
			saveFailed = true
			return nil
		}
		return err
	}, func() {
		// Invitations belong to the explicit reveal dialog only. Never cache
		// them in the management snapshot used for rendering or polling.
		invite := result.Invite
		result.Invite = ""
		if fleet {
			s.fleet = &result
		} else {
			s.hub, s.hubProblem, s.deviceHub = &result, "", device
		}
		if strings.HasPrefix(action, "issue-") {
			if len(result.Invitations) == 0 || !strings.HasPrefix(invite, relay.GroupPrefix) {
				s.toast("未收到有效邀请，请升级 Hub")
				return
			}
			item := result.Invitations[len(result.Invitations)-1]
			s.showInvite(item, invite, device)
			return
		}
		if action == "rotate-admin" || action == "rotate-revoke" {
			if device && action == "rotate-revoke" {
				s.hub = nil
				s.deviceHub = false
			}
			s.reveal("新 Hub 管理码", "仅交给管理员。旧管理码和未使用的邀请已失效，请妥善保存。", invite)
			if saveFailed {
				s.modal.problem = "新管理码已生效，但未能保存到本机。请复制新码，下次重新登录。"
			}
			return
		}
		if action != "status" {
			s.toast("已更新")
		}
	})
}

func (s *desktopUI) preferenceCards(c *ui.Context) {
	p := s.prefs
	note(c, p.Problem)
	card(c, func() {
		title(c, "启动")
		setting := func(key, label, help string, value *bool) {
			line(c)
			s.option(c, key, label, help, *value, false, func(next bool) {
				*value = next
				s.savePreferences(p)
			})
		}
		setting("auto-start", "登录 Windows 后启动", "以当前用户权限启动桌面端。没有安装开机服务时，连接网络仍需管理员权限。", &p.AutoStart)
		setting("tray", "关闭窗口时最小化到托盘", "保持组网连接。要结束程序，请从系统托盘选择退出。", &p.Tray)
	})
	s.serviceCard(c)
	s.advancedCard(c)
	s.aboutCard(c)
}

func (s *desktopUI) advancedCard(c *ui.Context) {
	card(c, func() {
		row(c, func() { disclosure(c, "advanced", "高级选项", "Hub 管理、手动组网", &s.showAdvanced) })
		if !s.showAdvanced {
			return
		}
		line(c)
		row(c, func() {
			group(c, func() {
				ui.Text(c, "Hub 管理").FontWeight(550)
				muted(c, "重置管理码，或用管理码远程管理 Hub。")
			})
			s.btn(c, "open-hub", "打开 Hub 管理", "", func() { s.goPage("hub") })
		})
		if m := s.state.Mesh; m != nil && m.Managed || s.service.Installed {
			return
		}
		line(c)
		row(c, func() {
			group(c, func() {
				ui.Text(c, "手动组网").FontWeight(550)
				muted(c, "没有 Hub 时，设备之间互换设备卡直接连接。")
			})
			s.btn(c, "open-mesh", "打开手动组网", "", func() { s.goPage("mesh") })
		})
	})
}

func (s *desktopUI) aboutCard(c *ui.Context) {
	const project = "https://github.com/Fracizz/X-NET"
	card(c, func() {
		row(c, func() {
			ui.Image(c, appLogo).Size(46, 46)
			beside(c, func() {
				row(c, func() {
					title(c, "关于 X-Net")
					tag(c, "桌面版 "+appVersion, false)
				})
				muted(c, "把异地设备连成虚拟局域网，按设备授权访问共享网段。")
			})
			s.copy(c, "copy-version", "复制版本信息", "X-Net "+appVersion)
		})
		line(c)
		ui.Row(c).Margin(0, 0, 0, -8).Gap(8).Children(func() {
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
		line(c)
		row(c, func() {
			group(c, func() {
				ui.Text(c, "诊断信息").FontWeight(550)
				muted(c, "连接异常时导出当前状态和运行日志，保存到「下载」。含设备名、虚拟 IP 和 Hub 地址，不含密钥和邀请码。")
			})
			s.btn(c, "diagnose", "导出诊断信息", "", func() {
				var path string
				s.run(func() (err error) {
					path, err = s.backend.ExportDiagnostics()
					return err
				}, func() { s.toast("已保存到 " + path) })
			})
		})
	})
}

func (s *desktopUI) savePreferences(p Preferences) {
	s.run(func() error {
		return s.backend.SetPreferences(p.AutoStart, p.Tray)
	}, func() { s.toast("设置已保存") })
}

func (s *desktopUI) serviceCard(c *ui.Context) {
	svc := s.service
	hubMember := s.state.Mesh != nil && s.state.Mesh.Managed && !s.state.Mesh.Revoked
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

		row(c, func() {
			group(c, func() {
				switch {
				case svc.Mesh:
					muted(c, "登录 Windows 前自动连接，桌面端无需管理员权限。升级 X-Net 后在这里升级服务即可，网络和授权会保留。")
				case svc.Installed:
					muted(c, "这是旧版双端网络的服务，该模式已移除。卸载后请用邀请码加入多设备网络。")
				case hubMember:
					muted(c, "电脑重启后无需登录即可连接，适合无人值守的电脑。安装时需以管理员身份运行 X-Net。")
				default:
					muted(c, "先加入网络，再安装服务。安装后，电脑重启时无需登录即可连接。")
				}
			})
			switch {
			case svc.Mesh:
				if old := s.state.Version; old != "" && old != appVersion {
					s.btn(c, "upgrade-service", "升级服务", "primary", func() {
						s.ask("升级开机服务？", "服务将从 "+old+" 更换为 "+appVersion+"，网络会中断几秒。身份、虚拟 IP 和授权保持不变，新版本无法正常运行时会自动恢复原版本。需要以管理员身份运行 X-Net。", "升级服务", false, nil, func([]string) { s.changeService("upgrade", "服务已升级到 "+appVersion) })
					})
				}
				s.btn(c, "uninstall-service", "卸载服务", "danger", func() {
					s.ask("卸载服务？", "网络身份、虚拟 IP 和授权会交还桌面端继续使用。之后需要打开 X-Net 才能连接。", "卸载服务", true, nil, func([]string) { s.changeService("uninstall", "已卸载服务，由桌面端继续连接") })
				})
			case !svc.Installed && hubMember:
				s.btn(c, "install-service", "安装服务", "", func() {
					s.ask("安装开机服务？", "服务以系统身份在登录前连接当前网络，并接管本机身份和网段共享。你仍可在「设备」中照常管理。", "安装服务", false, nil, func([]string) { s.changeService("install", "已安装服务，重启后自动连接") })
				})
			case svc.Installed:
				s.btn(c, "uninstall-service", "卸载服务", "danger", func() {
					s.ask("卸载旧版服务？", "将停止旧版双端网络并清除该服务保存的凭据和授权。之后请用 xni1. 邀请码加入多设备网络。", "卸载服务", true, nil, func([]string) { s.changeService("uninstall", "已卸载旧版服务") })
				})
			default:
				ui.Button(c.Key("install-service"), "安装服务").Disabled(true)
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
