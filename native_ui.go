package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"x-net/internal/agent"
	"x-net/internal/relay"
)

type desktopBackend interface {
	Status() State
	Apply([]string) error
	Mesh([]string) (MeshView, error)
	Probe(string, string) (ProbeResult, error)
	Peers() ([]agent.Peer, error)
	Preferences() Preferences
	SetPreferences(bool, bool, bool, bool) error
	ServiceStatus() (ServiceStatus, error)
	ServiceAction(string) (ServiceStatus, error)
	HubLogin(context.Context, string) (relay.Management, error)
	HubAction(context.Context, string) (relay.Management, error)
	HubLogout()
}

type desktopUI struct {
	backend                            desktopBackend
	ctx                                context.Context
	post                               func(func())
	page                               string
	state                              State
	prefs                              Preferences
	service                            ServiceStatus
	hub                                *relay.Management
	hubProblem                         string
	busy, compact, polling, hubPolling bool
	generation                         uint64
	modal                              *nativeForm
	serial                             int
	notice                             string
	until                              time.Time
	peers                              []agent.Peer
	loaded                             bool
	chosen                             string
}

func newDesktopUI(ctx context.Context, b desktopBackend) *desktopUI {
	return &desktopUI{ctx: ctx, backend: b, page: "overview", state: State{Phase: "idle"}}
}

type uiSnapshot struct {
	state   State
	prefs   Preferences
	service ServiceStatus
}

func (s *desktopUI) read() uiSnapshot {
	v := uiSnapshot{state: s.backend.Status(), prefs: s.backend.Preferences()}
	svc, err := s.backend.ServiceStatus()
	if err != nil {
		svc.Problem = err.Error()
	}
	v.service = svc
	return v
}
func (s *desktopUI) install(v uiSnapshot) { s.state, s.prefs, s.service = v.state, v.prefs, v.service }

// All asynchronous results enter the view on MyGo's UI thread. A slow poll
// cannot overwrite a newer manual action or restore a logged-out Hub.
func (s *desktopUI) poll(hub bool) {
	if s.busy {
		return
	}
	if !s.polling {
		s.polling = true
		n := s.generation
		go func() {
			v := s.read()
			s.post(func() {
				s.polling = false
				if n == s.generation {
					s.install(v)
				}
			})
		}()
	}
	if hub && !s.hubPolling && s.page == "hub" && s.hub != nil {
		s.hubPolling = true
		old := s.hub
		go func() {
			v, err := s.backend.HubAction(s.ctx, "status")
			s.post(func() {
				s.hubPolling = false
				if s.hub != old {
					return
				}
				if err != nil {
					s.hubProblem = err.Error()
					return
				}
				v.Invite = ""
				s.hub = &v
				s.hubProblem = ""
			})
		}()
	}
}
func (s *desktopUI) run(work func() error, done func()) {
	if s.busy {
		return
	}
	s.busy = true
	s.generation++
	go func() {
		err := work()
		v := s.read()
		s.post(func() {
			s.busy = false
			s.install(v)
			if err != nil {
				s.showError(err)
				return
			}
			s.dismiss()
			if done != nil {
				done()
			}
		})
	}()
}
func (s *desktopUI) apply(message string, args ...string) {
	s.run(func() error { return s.backend.Apply(args) }, func() { s.toast(message) })
}
func (s *desktopUI) meshApply(message string, args ...string) {
	s.run(func() error { _, err := s.backend.Mesh(args); return err }, func() { s.toast(message) })
}
func (s *desktopUI) goPage(name string) { s.page = name; s.notice = "" }
func (s *desktopUI) showError(err error) {
	if s.modal != nil {
		s.modal.problem = err.Error()
	} else {
		s.toast(err.Error())
	}
}
func (s *desktopUI) toast(msg string) { s.notice = msg; s.until = time.Now().Add(4 * time.Second) }

type inputField struct {
	Label, Value, Placeholder string
	Secret                    bool
	Candidates                []Candidate
}
type nativeForm struct {
	heading, description, submit, problem, secret string
	fields                                        []inputField
	danger                                        bool
	onSubmit                                      func([]string)
}

func (s *desktopUI) ask(h, d, a string, danger bool, fields []inputField, fn func([]string)) {
	s.serial++
	s.modal = &nativeForm{heading: h, description: d, submit: a, danger: danger, fields: fields, onSubmit: fn}
}
func (s *desktopUI) reveal(h, d, value string) {
	s.serial++
	s.modal = &nativeForm{heading: h, description: d, secret: value}
}
func (s *desktopUI) dismiss() { s.modal = nil }
func (s *desktopUI) drawModal(c *ui.Context) {
	m := s.modal
	if m == nil {
		return
	}
	open := true
	ui.Modal(c.Key(s.serial), &open, func() {
		ui.Text(c, m.heading).FontSize(19).Bold()
		ui.Text(c, m.description).Width(450).TextColor(c.Theme().TextMuted).Selectable()
		enter := false
		for i := range m.fields {
			f := &m.fields[i]
			ui.Column(c).Gap(5).Children(func() {
				body(c, f.Label)
				input := ui.TextInput(c.Key(fmt.Sprintf("%d/%d", s.serial, i)), &f.Value).Label(f.Label).Placeholder(f.Placeholder).FillWidth().Disabled(s.busy).Height(36)
				if f.Secret {
					input.Password()
				}
				if i == 0 {
					input.AutoFocus()
				}
				if input.Submitted() {
					enter = true
				}
				if len(f.Candidates) > 0 {
					ui.Scroll(c).FillWidth().Height(92).Gap(3).Children(func() {
						for _, a := range f.Candidates {
							desc := a.Interface
							if a.Gateway != "" {
								desc = "经网关 " + a.Gateway
							}
							v := a.CIDR.String()
							s.btn(c, "candidate/"+v, v+"   "+desc, "quiet", func() { f.Value = v })
						}
					})
				}
			})
		}
		if m.secret != "" {
			ui.Text(c, m.secret).Width(450).MaxLines(5).Selectable().Padding(10).Background(c.Theme().Surface).Radius(6).FontSize(12)
		}
		if m.problem != "" {
			ui.Text(c, m.problem).Width(450).TextColor(c.Theme().Danger).Selectable()
		}
		row(c, func() {
			spacer(c)
			s.btn(c, "cancel", "取消", "", s.dismiss)
			if m.secret != "" {
				s.btn(c, "copy-secret", "复制", "primary", func() {
					c.WriteClipboardThen(m.secret, func(err error) {
						if s.modal != m {
							return
						}
						if err != nil {
							s.showError(err)
							return
						}
						s.dismiss()
						s.toast("已复制")
					})
				})
			} else {
				do := func() {
					values := make([]string, len(m.fields))
					for i, f := range m.fields {
						values[i] = strings.TrimSpace(f.Value)
					}
					m.problem = ""
					m.onSubmit(values)
				}
				kind := "primary"
				if m.danger {
					kind = "danger"
				}
				s.btn(c, "confirm", m.submit, kind, do)
				if enter && !s.busy && !m.danger && s.modal == m {
					do()
				}
			}
		})
	})
	if !open && !s.busy && s.modal == m {
		s.dismiss()
	}
}

func navIcon(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg width="24" height="24" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="` + path + `"/></svg>`))
}

var nativePages = []struct {
	id, label string
	icon      *ui.SVG
}{
	{"overview", "网络概览", navIcon("M6 3h12a2 2 0 0 1 2 2v9H4V5a2 2 0 0 1 2-2ZM12 14v4m-5 2h10")},
	{"mesh", "多设备组网", navIcon("M12 2a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM5 16a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM19 16a3 3 0 1 1 0 6 3 3 0 1 1 0-6ZM10 8l-4 8m8-8 4 8M8 19h8")},
	{"network", "共享网段", navIcon("M9 3h6v5H9zM3 16h6v5H3zM15 16h6v5h-6zM12 8v4M6 16v-4h12v4")},
	{"ai", "AI 调度", navIcon("M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM7 9l3 3-3 3m6 0h4")},
	{"hub", "Hub 管理", navIcon("M5 3h14a2 2 0 0 1 2 2v5H3V5a2 2 0 0 1 2-2ZM3 14h18v5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2ZM7 6.5h.1M7 17.5h.1M11 6.5h6M11 17.5h6")},
	{"settings", "设置", navIcon("M3 7h8M16 7h5M3 17h4M12 17h9M16 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0M12 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 0 1 5 0")},
}
var nativeTheme = desktopTheme(false)

func (s *desktopUI) view(c *ui.Context) {
	c.SetTheme(nativeTheme)
	t := c.Theme()
	w, _ := c.Size()
	s.compact = w < 1020
	pad, width := float32(26), float32(196)
	if s.compact {
		pad, width = 16, 164
	}
	heading := ""
	m := s.state.Mesh
	running := m != nil && m.Running
	ui.Row(c).Fill().Background(t.Background).Children(func() {
		ui.Column(c).Width(width).FillHeight().Padding(22, 12).Gap(6).Background(ui.Hex("#eaf0ed")).Border(1, t.Border).BorderWidth(0, 1, 0, 0).Children(func() {
			ui.Row(c).Padding(4, 9, 19, 9).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(32, 32).Radius(9).Background(t.Accent).Center().Children(func() { ui.Text(c, "X").FontSize(20).Bold().TextColor(t.AccentText) })
				ui.Text(c, "X-Net").Bold().FontSize(21)
			})
			for _, p := range nativePages {
				b := ui.ButtonBase(c.Key("nav-"+p.id)).FillWidth().Height(41).Radius(9).Padding(0, 12).Gap(11).AlignItems(ui.Center).Justify(ui.Start).Label(p.label)
				if b.Clicked() {
					s.goPage(p.id)
				}
				color := t.TextMuted
				if p.id == s.page {
					color = t.Accent
					b.Background(t.Surface).Border(1, t.Border)
				} else if b.Hovered() {
					b.Background(t.SurfaceHover)
				}
				b.Children(func() {
					ui.Icon(c, p.icon).Size(18, 18).TextColor(color)
					ui.Text(c, p.label).TextColor(color).FontWeight(600)
				})
			}
			spacer(c)
			name, status, online := s.state.Name, dualSummary(s.state), s.state.VirtualReady
			if online {
				status = s.state.Address
			}
			if s.service.Installed {
				name, status, online = "开机服务", s.service.State, s.service.Running
			}
			if running {
				name, status, online = m.Name, m.Address, m.VirtualReady
			}
			ui.Column(c).Gap(5).Padding(11).Radius(10).Background(t.Surface).Children(func() {
				ui.Text(c, name).SingleLine().Bold()
				badge(c, status, online)
			})
			muted(c, "X-Net   "+appVersion)
		})
		for _, p := range nativePages {
			if p.id == s.page {
				heading = p.label
			}
		}
		act, page := s.dualActions, s.dualPage
		switch s.page {
		case "hub", "settings":
			act, page = s.manageActions, s.managePage
		case "ai":
			act, page = s.aiActions, s.aiPage
		default:
			if s.page == "mesh" || running {
				act, page = s.meshActions, s.meshPage
			}
		}
		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
			ui.Row(c).FillWidth().Height(78).AlignItems(ui.Center).Gap(8).Padding(0, pad).Children(func() {
				ui.Text(c, heading).FontSize(22).Bold()
				spacer(c)
				if s.busy {
					muted(c, "处理中…")
				}
				act(c)
			})
			ui.Scroll(c.Key("page-"+s.page)).Fill().Padding(0, pad, 22, pad).Gap(14).Children(func() { page(c) })
		})
	})
	if left := time.Until(s.until); left > 0 && s.notice != "" && s.modal == nil {
		ui.Column(c).Absolute().Bottom(22).Right(26).MaxWidth(w-260).Background(t.Text).Padding(12, 16).Radius(9).Children(func() {
			ui.Text(c, s.notice).TextColor(t.Surface).Selectable()
		})
		c.After(left)
	}
	s.drawModal(c)
}

var aliasPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

func (s *desktopUI) aiActions(c *ui.Context) {
	label := "读取已配对设备"
	if s.loaded {
		label = "刷新设备"
	}
	s.btn(c, "load-peers", label, "", func() {
		var peers []agent.Peer
		s.run(func() error { var err error; peers, err = s.backend.Peers(); return err }, func() { s.loaded = true; s.peers = peers; s.chosen = "" })
	})
}
func (s *desktopUI) aiPage(c *ui.Context) {
	example := s.chosen
	if example == "" {
		for _, p := range s.peers {
			if aliasPattern.MatchString(p.Name) {
				example = p.Name
				break
			}
		}
	}
	if example == "" {
		example = "office-pc"
	}
	card(c, func() {
		title(c, "Agent CLI X")
		if !s.loaded {
			muted(c, "按需读取本机已配对的设备，最多显示 50 台。")
		} else if len(s.peers) == 0 {
			muted(c, "尚无已配对设备")
		}
		for _, p := range s.peers {
			row(c, func() {
				ui.Text(c, p.Name).SingleLine().Grow(1).MinWidth(0)
				muted(c, p.OS)
				if aliasPattern.MatchString(p.Name) {
					label := "用于示例"
					if p.Name == example {
						label = "已选为示例"
					}
					s.btn(c, "pick-"+p.Name, label, "quiet", func() { s.chosen = p.Name })
				}
			})
		}
	})
	card(c, func() {
		title(c, "在终端或 AI 工具中调用")
		muted(c, "加入网络不会授予任务或文件权限。配对时请核对对端 ai fingerprint，并从标准输入传入独立令牌。")
		snippet := func(label, cmd string) {
			full := ".\\x-net.exe " + cmd
			row(c, func() {
				group(c, func() { muted(c, label); ui.Text(c, full).Selectable() })
				s.copy(c, "copy-"+cmd, "复制", full)
			})
		}
		if m := s.state.Mesh; m != nil && m.Running && m.VirtualReady {
			for _, p := range m.Peers {
				if p.Online {
					snippet("配对 "+p.Name, "ai pair-mesh "+p.Address+" xnet-"+strings.TrimPrefix(p.Address, "10.89.0.")+" sha256:替换为对端指纹")
				}
			}
		} else if dualReady(s.state) {
			snippet("配对 "+s.state.PeerAddress, "ai pair xnet-peer sha256:替换为对端指纹")
		}
		snippet("查看组网状态", "status")
		snippet("执行任务", "ai --json exec "+example+" \"hostname\"")
		snippet("发送文件", "ai put "+example+" ./report.txt work:report.txt")
		snippet("取回文件", "ai get "+example+" work:report.txt ./received.txt")
		snippet("获取 AI 操作说明", "skill")
	})
}
