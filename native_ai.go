package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"x-net/internal/agent"
)

type aiDevice struct {
	name, address, fingerprint string
}

func aiNetwork(st State) (aiDevice, []aiDevice) {
	if m := st.Mesh; m != nil && m.Running {
		if !m.VirtualReady {
			return aiDevice{}, nil
		}
		var online []aiDevice
		for _, p := range m.Peers {
			if p.Online && p.Address != m.Address {
				online = append(online, aiDevice{p.Name, p.Address, p.Fingerprint})
			}
		}
		return aiDevice{m.Name, m.Address, m.Fingerprint}, online
	}
	if dualReady(st) {
		return aiDevice{st.Name, st.Address, st.Hub}, []aiDevice{{st.PeerName, st.PeerAddress, st.Hub}}
	}
	return aiDevice{}, nil
}

func (s *desktopUI) aiPage(c *ui.Context) {
	local, online := aiNetwork(s.state)
	card(c, func() {
		row(c, func() {
			tile(c, iconMesh, 40, c.Theme().Accent)
			group(c, func() {
				title(c, "连接其他电脑")
				switch {
				case local.address == "":
					muted(c, "请先让两台电脑加入同一个 X-Net 网络。")
				case len(online) == 0:
					muted(c, "等待另一台电脑上线，请确认对方已加入本网络。")
				default:
					muted(c, "在对方电脑打开「AI 调度」，生成配对码后在这里粘贴。")
				}
			})
			if len(online) > 0 {
				s.btn(c, "ai-paste", "粘贴配对码", "primary", func() { s.aiPaste(c.ReadClipboard()) })
			} else {
				s.btn(c, "ai-overview", "查看组网", "", func() { s.goPage("overview") })
			}
		})
		if len(online) > 0 {
			line(c)
		}
		for _, p := range online {
			row(c, func() {
				ui.Icon(c, iconPC).Size(18, 18).TextColor(c.Theme().TextMuted)
				ui.Text(c, p.name).SingleLine().FontWeight(600).MinWidth(0).Shrink(1).Tooltip(p.name)
				muted(c, p.address)
				spacer(c)
				badge(c, "组网在线", true)
			})
		}
	})
	card(c, func() {
		row(c, func() {
			tile(c, iconPC, 40, c.Theme().Accent)
			group(c, func() {
				title(c, "允许其他电脑连接本机")
				muted(c, "仅将配对码交给信任的人。授权持续有效，可随时撤销。")
			})
			if local.address != "" {
				s.btn(c, "ai-issue", "生成配对码", "", func() { s.aiIssue(local) })
			}
		})
		row(c, func() {
			if local.address != "" {
				ui.Text(c, "本机 · "+local.name+"   "+local.address).SingleLine().FontSize(13).TextColor(c.Theme().TextMuted).MinWidth(0).Shrink(1)
			} else {
				muted(c, "组网就绪后可授权连接")
			}
			spacer(c)
			if s.showGrants {
				s.btn(c, "ai-hide", "收起授权", "quiet", func() { s.showGrants = false })
			} else {
				s.btn(c, "ai-grants", "管理授权", "quiet", s.aiLoadGrants)
			}
		})
		if s.showGrants {
			line(c)
			if len(s.grants) == 0 {
				muted(c, "本机还没有通过 X-Net 生成的授权。")
			}
			if len(s.grants) > 0 && local.address != "" {
				row(c, func() {
					group(c, func() { muted(c, "重启电脑后如无法连接，可重新启动服务，无需生成新码。") })
					s.btn(c, "ai-start", "启动本机服务", "", func() {
						s.ask("启动本机服务？", "将按现有配置启动 Agent CLI X 后台服务，已有授权可继续使用。", "确认启动", false, nil, func([]string) {
							s.run(agent.Start, func() { s.toast("已启动本机服务") })
						})
					})
				})
			}
			for _, g := range s.grants {
				row(c, func() {
					group(c, func() {
						body(c, g.Name)
						muted(c, "生成于 "+g.Created.Local().Format("2006-01-02 15:04"))
					})
					s.btn(c, "revoke-"+g.Name, "撤销", "danger", func() { s.aiRevoke(g) })
				})
			}
		}
	})
	s.aiPeers(c)
}

func (s *desktopUI) aiPaste(code string) {
	p, err := agent.ParseCode(code)
	if err != nil {
		s.showError(err)
		return
	}
	local, online := aiNetwork(s.state)
	for _, target := range online {
		if target.address != p.Address() {
			continue
		}
		alias := target.name
		if !agent.ValidAlias(alias) {
			alias = "xnet-" + strings.ReplaceAll(target.address, ".", "-")
		}
		msg := fmt.Sprintf("%s  ·  %s\n核对码    %s    ·    请确认两台电脑显示一致\n确认后，本机可以按对方授权执行任务和传输文件。", target.name, p.Address(), p.CheckDigits())
		s.ask("确认连接这台电脑？", msg, "确认连接", false, []inputField{{Label: "设备别名（可保留默认值）", Value: alias}}, func(v []string) {
			var peers []agent.Peer
			s.run(func() error {
				var err error
				peers, err = p.Pair(v[0], func() bool {
					now, devices := aiNetwork(s.backend.Status())
					return now == local && slices.Contains(devices, target)
				})
				return err
			}, func() {
				s.peers, s.loaded, s.chosen = peers, true, v[0]
				s.toast("已连接 " + target.name + "，AI 可使用别名 " + v[0])
			})
		})
		return
	}
	s.showError(errors.New("配对码与在线设备不匹配，请确认两台电脑在同一网络，且复制的是对方的配对码"))
}

func (s *desktopUI) aiIssue(local aiDevice) {
	s.ask("允许他人操作本机？", "持码人可以用本机账户的权限执行命令、读写文件。配对码可重复使用，直到你在「管理授权」中撤销。\n\n将按需初始化并启动 Agent CLI X 后台服务，沿用已有配置。退出 X-Net 后服务仍可能运行。", "授权并生成", false, nil, func([]string) {
		var p agent.Pairing
		var name string
		s.run(func() error {
			if now, _ := aiNetwork(s.backend.Status()); now != local {
				return errors.New("本机网络已变化，请重新生成")
			}
			var err error
			p, name, err = agent.Issue(local.address)
			return err
		}, func() {
			s.showGrants = false
			s.reveal("配对码已生成", fmt.Sprintf("在另一台电脑打开「AI 调度」，点击「粘贴配对码」。\n核对码    %s\n授权编号    %s\n\n请私下传递，使用后清除剪贴板。关闭后无法再次复制。", p.CheckDigits(), name), p.Code())
			s.modal.copyOnly = true
		})
	})
}

func (s *desktopUI) aiLoadGrants() {
	var grants []agent.Grant
	s.run(func() error {
		var err error
		grants, err = agent.Grants()
		return err
	}, func() { s.grants, s.showGrants = grants, true })
}

func (s *desktopUI) aiRevoke(g agent.Grant) {
	s.ask("撤销本机授权？", g.Name+"\n所有使用此配对码的电脑都将失去这份授权。其他授权不受影响。", "确认撤销", true, nil, func([]string) {
		s.run(func() error { return agent.Revoke(g.Name) }, func() {
			s.grants = slices.DeleteFunc(s.grants, func(other agent.Grant) bool { return other.Name == g.Name })
			s.toast("已撤销，数秒后生效")
		})
	})
}

func (s *desktopUI) aiPeers(c *ui.Context) {
	example := s.chosen
	if example == "" {
		for _, p := range s.peers {
			if agent.ValidAlias(p.Name) {
				example = p.Name
				break
			}
		}
	}
	card(c, func() {
		row(c, func() {
			group(c, func() {
				title(c, "已配对设备")
				if !s.loaded {
					muted(c, "可读取本机 Agent CLI X 的已有配对。")
				} else if len(s.peers) == 0 {
					muted(c, "尚无已配对设备")
				} else {
					muted(c, "最多显示 50 台，配对记录不代表设备当前在线。")
				}
			})
			label := "读取已配对设备"
			if s.loaded {
				label = "刷新设备"
			}
			s.btn(c, "load-peers", label, "", func() {
				var peers []agent.Peer
				s.run(func() error { var err error; peers, err = s.backend.Peers(); return err }, func() { s.loaded = true; s.peers = peers; s.chosen = "" })
			})
		})
		for _, p := range s.peers {
			line(c)
			row(c, func() {
				ui.Text(c, p.Name).FontWeight(550).SingleLine().Grow(1).MinWidth(0)
				muted(c, p.OS)
				if agent.ValidAlias(p.Name) {
					s.btn(c, "verify-"+p.Name, "验证连接", "", func() {
						s.run(func() error { return agent.Verify(p.Name) }, func() { s.toast(p.Name + " 已连通，授权有效") })
					})
					s.btn(c, "pick-"+p.Name, "查看命令", "link", func() { s.chosen = p.Name; s.showCommands = true; example = p.Name })
				}
			})
		}
		line(c)
		row(c, func() { disclosure(c, "ai-commands", "终端命令", example, &s.showCommands) })
		if !s.showCommands {
			return
		}
		snippet := func(label, cmd string) {
			full := ".\\x-net.exe " + cmd
			row(c, func() {
				ui.Text(c, label).FontSize(13).TextColor(c.Theme().TextMuted).Width(112).Shrink(0).MaxLines(2).Tooltip(label)
				mono(c, full).Grow(1).MinWidth(0)
				s.copy(c, "copy-"+cmd, "复制", full)
			})
		}
		snippet("查看组网状态", "status")
		if example != "" {
			snippet("执行任务", "ai --json exec "+example+" \"hostname\"")
			snippet("发送文件", "ai put "+example+" ./report.txt work:report.txt")
			snippet("取回文件", "ai get "+example+" work:report.txt ./received.txt")
		} else {
			muted(c, "连接或读取已配对设备后，可查看执行任务和文件传输命令。")
		}
		snippet("获取 AI 操作说明", "skill")
	})
}
