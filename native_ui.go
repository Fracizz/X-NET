package main

import (
	"context"
	"fmt"
	"regexp"
	"slices"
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
	Probe(string, string, ...string) (ProbeResult, error)
	Peers() ([]agent.Peer, error)
	Preferences() Preferences
	SetPreferences(bool, bool, bool, bool) error
	ServiceStatus() (ServiceStatus, error)
	ServiceAction(string) (ServiceStatus, error)
	HubLogin(context.Context, string) (relay.Management, error)
	HubDevice(context.Context, string) (relay.Management, error)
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
	deviceHub                          bool
	busy, compact, polling, hubPolling bool
	generation                         uint64
	modal                              *nativeForm
	serial                             int
	notice                             string
	until                              time.Time
	peers                              []agent.Peer
	loaded                             bool
	chosen                             string
	groupInput, groupError             string
	failed, showDetails, showLinks     bool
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
func (s *desktopUI) install(v uiSnapshot) {
	before, after := s.state.Mesh, v.state.Mesh
	if s.deviceHub && (after == nil || !after.Managed || !after.Admin || before == nil || before.Fingerprint != after.Fingerprint) {
		s.hub, s.hubProblem, s.deviceHub = nil, "", false
		if s.page == "hub" && s.modal != nil && s.modal.secret == "" {
			s.dismiss()
		}
	}
	s.state, s.prefs, s.service = v.state, v.prefs, v.service
}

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
		fetch := s.hubBackend(s.deviceHub)
		go func() {
			v, err := fetch(s.ctx, "status")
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
func (s *desktopUI) goPage(name string) {
	s.page = name
	s.notice = ""
	s.groupInput, s.groupError = "", ""
}
func (s *desktopUI) showError(err error) {
	if s.modal != nil {
		s.modal.problem = err.Error()
	} else {
		s.toast(err.Error())
		s.failed, s.until = true, time.Now().Add(8*time.Second)
	}
}
func (s *desktopUI) toast(msg string) {
	s.notice, s.failed, s.until = msg, false, time.Now().Add(4*time.Second)
}

type inputField struct {
	Label, Value, Placeholder string
	Secret                    bool
	Candidates                []Candidate
	Choices                   []string
}
type nativeForm struct {
	heading, description, submit, problem, secret string
	fields                                        []inputField
	expires                                       int64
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
		ui.Text(c, m.description).Width(450).LineHeight(1.5).TextColor(c.Theme().TextMuted).Selectable()
		enter := false
		for i := range m.fields {
			f := &m.fields[i]
			ui.Column(c).Gap(5).Children(func() {
				body(c, f.Label)
				if len(f.Choices) > 0 {
					chosen := slices.Index(f.Choices, f.Value)
					if ui.Segmented(c.Key(fmt.Sprintf("%d/%d", s.serial, i)), &chosen, f.Choices...).FillEqually().Background(well).Label(f.Label).Disabled(s.busy).Changed() {
						f.Value = f.Choices[chosen]
					}
					return
				}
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
		if m.expires > 0 {
			left := max(int64(0), m.expires-time.Now().Unix())
			if left == 0 {
				m.secret = ""
				m.problem = "邀请已过期，请重新生成。"
			} else {
				muted(c, fmt.Sprintf("剩余时间 %02d:%02d", left/60, left%60))
			}
		}
		if m.secret != "" {
			mono(c, m.secret).Width(450).MaxLines(5).Border(1, hair)
		}
		if m.problem != "" {
			ui.Text(c, m.problem).Width(450).TextColor(c.Theme().Danger).Selectable()
		}
		row(c, func() {
			spacer(c)
			label := "取消"
			if m.expires > 0 && m.secret == "" {
				s.btn(c, "close-expired", "关闭", "", s.dismiss)
				return
			}
			if m.secret != "" {
				label = "关闭"
			}
			s.btn(c, "cancel", label, "", s.dismiss)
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
					kind = "destroy"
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

var nativePages = []struct {
	section, id, label string
	icon               *ui.SVG
}{
	{"组网", "overview", "概览", iconPC},
	{"", "mesh", "多设备组网", iconMesh},
	{"", "network", "共享网段", iconNetwork},
	{"工具", "ai", "AI 调度", iconTerminal},
	{"", "hub", "Hub 管理", iconHub},
	{"", "settings", "设置", iconSettings},
}

const pageWidth = 1080

var nativeTheme = desktopTheme()

func (s *desktopUI) view(c *ui.Context) {
	c.SetTheme(nativeTheme)
	t := c.Theme()
	w, _ := c.Size()
	s.compact = w < 1020
	pad, width := float32(28), float32(204)
	if s.compact {
		pad, width = 20, 180
	}
	// On wide windows the page stays readable in the middle.
	pad = max(pad, (w-width-pageWidth)/2)
	heading := ""
	m := s.state.Mesh
	running := m != nil && m.Running
	ui.Row(c).Fill().Background(canvas).Children(func() {
		ui.Column(c).Width(width).FillHeight().Shrink(0).Padding(20, 12, 14, 12).Gap(2).Background(sidebar).Border(1, t.Border).BorderWidth(0, 1, 0, 0).Children(func() {
			ui.Row(c).Padding(0, 8, 10, 8).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Image(c, appLogo).Size(34, 34)
				ui.Text(c, "X-Net").Bold().FontSize(18)
			})
			for _, p := range nativePages {
				if p.section != "" {
					ui.Text(c, p.section).FontSize(12).TextColor(t.TextMuted).Padding(10, 10, 4, 10)
				}
				if p.id == "settings" {
					spacer(c)
				}
				b := ui.ButtonBase(c.Key("nav-"+p.id)).FillWidth().Height(38).Shrink(0).Radius(8).Padding(0, 10).Gap(10).AlignItems(ui.Center).Justify(ui.Start).Label(p.label)
				if b.Clicked() {
					s.goPage(p.id)
				}
				color := t.Text
				if p.id == s.page {
					color = t.Accent
					b.Background(t.Surface).Shadow(0, 1, 2, 0, ui.RGBA(24, 40, 80, 0.10))
				} else if b.Hovered() {
					b.Background(t.Text.Alpha(0.05))
				}
				b.Children(func() {
					ui.Icon(c, p.icon).Size(18, 18).TextColor(color)
					ui.Text(c, p.label).TextColor(color).FontWeight(550)
				})
			}
			name, status, online := s.state.Name, dualSummary(s.state), s.state.VirtualReady
			if online {
				status = s.state.Address
			}
			if s.service.Installed {
				name, status, online = "开机服务", s.service.State, s.service.Running
			}
			if m != nil && m.Managed && !running && s.choosing() {
				name, status = m.Name, "网络已停止"
			}
			if running {
				name, status, online = m.Name, m.Address, m.VirtualReady
			}
			ui.Column(c).FillWidth().Shrink(0).Gap(3).Margin(8, 0, 0, 0).Padding(12, 10, 0, 10).Border(1, t.Text.Alpha(0.09)).BorderWidth(1, 0, 0, 0).Children(func() {
				ui.Text(c, name).SingleLine().FontSize(13).FontWeight(600)
				badge(c, status, online)
			})
		})
		for _, p := range nativePages {
			if p.id == s.page {
				heading = p.label
			}
		}
		summary := ""
		act, page := s.dualActions, s.dualPage
		switch {
		case s.page == "hub" || s.page == "settings":
			act, page = s.manageActions, s.managePage
		case s.page == "ai":
			act, page = s.aiActions, s.aiPage
		case s.page == "overview" && s.choosing() && (m == nil || !m.Managed):
			heading = "开始多设备组网"
			act, page = nil, s.meshJoinPage
		case s.page == "mesh" || running || (s.page == "overview" && s.choosing()):
			act, page = s.meshActions, s.meshPage
			if m != nil && m.Address != "" {
				summary = meshSummary(m)
			}
		}
		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
			ui.Row(c).FillWidth().Shrink(0).MinHeight(82).AlignItems(ui.Center).Gap(8).Padding(0, pad).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, heading).FontSize(22).Bold()
					if summary != "" {
						muted(c, summary)
					}
				})
				if s.busy {
					ui.Spinner(c).Size(16, 16)
					muted(c, "处理中…")
				}
				if act != nil {
					act(c)
				}
			})
			ui.Scroll(c.Key("page-"+s.page)).Fill().Padding(0, pad, 22, pad).Gap(14).Children(func() { page(c) })
		})
	})
	if left := time.Until(s.until); left > 0 && s.notice != "" && s.modal == nil {
		color, icon := t.Text, iconCheck
		if s.failed {
			color, icon = t.Danger, iconWarn
		}
		ui.Row(c).Absolute().Bottom(22).Right(26).MaxWidth(w-260).Background(color).Padding(11, 16, 11, 13).Gap(9).Radius(11).Shadow(0, 6, 20, 0, ui.RGBA(24, 40, 80, 0.22)).Children(func() {
			ui.Icon(c, icon).Size(18, 18).Shrink(0).TextColor(t.Surface)
			ui.Text(c, s.notice).TextColor(t.Surface).Selectable().Shrink(1).MinWidth(0)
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
	t := c.Theme()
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
			line(c)
			row(c, func() {
				ui.Text(c, p.Name).FontWeight(550).SingleLine().Grow(1).MinWidth(0)
				muted(c, p.OS)
				if aliasPattern.MatchString(p.Name) {
					label := "用于示例"
					if p.Name == example {
						label = "已选为示例"
					}
					s.btn(c, "pick-"+p.Name, label, "link", func() { s.chosen = p.Name })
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
				ui.Text(c, label).FontSize(13).TextColor(t.TextMuted).Width(112).Shrink(0).MaxLines(2).Tooltip(label)
				mono(c, full).Grow(1).MinWidth(0)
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
