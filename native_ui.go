package main

import (
	"context"
	"errors"
	"fmt"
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
	CheckPeer(string, ...string) (PeerCheck, error)
	Probe(string, string, ...string) (ProbeResult, error)
	Peers() ([]agent.Peer, error)
	Preferences() Preferences
	SetPreferences(bool, bool, bool, bool) error
	ServiceStatus() (ServiceStatus, error)
	ServiceAction(string) (ServiceStatus, error)
	HubLogin(context.Context, string, bool) (relay.Management, error)
	HubDevice(context.Context, string) (relay.Management, error)
	HubAction(context.Context, string) (relay.Management, error)
	HubLogout() error
	JoinManagedHub() error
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
	deviceHub, hubSaved, hubLoggedOut  bool
	legacyHub                          bool
	starting                           bool
	busy, compact, polling, hubPolling bool
	generation                         uint64
	modal                              *nativeForm
	serial                             int
	notice                             string
	until                              time.Time
	peers                              []agent.Peer
	loaded, showCommands, showGrants   bool
	grants                             []agent.Grant
	chosen                             string
	groupInput, groupError             string
	failed, showDetails, showLinks     bool
	showAdvanced, fleetPolling         bool
	// fleet is the Hub's view of this network, read with this device's own
	// administrator role. Hub management by code keeps its state in hub.
	fleet *relay.Management
}

func newDesktopUI(ctx context.Context, b desktopBackend) *desktopUI {
	return &desktopUI{ctx: ctx, backend: b, page: "overview", state: State{Phase: "idle"}}
}

type uiSnapshot struct {
	state   State
	prefs   Preferences
	service ServiceStatus
}

// Wait for the first local snapshot before offering enrollment.
func (s *desktopUI) start() {
	s.starting, s.busy = true, true
	go func() {
		v := s.read()
		s.post(func() {
			s.install(v)
			s.starting, s.busy = false, false
			m := s.state.Mesh
			if s.hubSaved && s.choosing() && (m == nil || m.Address == "" && m.Problem == "") {
				s.goPage("hub")
			}
			s.pollFleet()
		})
	}()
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
		s.legacyHub = false
		if s.page == "hub" && s.modal != nil && s.modal.secret == "" {
			s.dismiss()
		}
	}
	if after == nil || !after.Admin || before == nil || before.Fingerprint != after.Fingerprint {
		s.fleet = nil
	}
	s.state, s.prefs, s.service = v.state, v.prefs, v.service
}

// pollFleet refreshes roles, invitations and last contact for an administrator.
// The devices themselves come from this machine and stay visible without it.
func (s *desktopUI) pollFleet() {
	m := s.state.Mesh
	if s.busy || s.fleetPolling || s.page != "overview" || m == nil || !m.Managed || !m.Admin {
		return
	}
	s.fleetPolling = true
	n := s.generation
	go func() {
		v, err := s.backend.HubDevice(s.ctx, "status")
		s.post(func() {
			s.fleetPolling = false
			if m := s.state.Mesh; err == nil && n == s.generation && m != nil && m.Admin {
				v.Invite = ""
				s.fleet = &v
			}
		})
	}()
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
	if hub {
		s.pollFleet()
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
func (s *desktopUI) testConnection(address string, fingerprint ...string) {
	var result PeerCheck
	s.run(func() error {
		var err error
		result, err = s.backend.CheckPeer(address, fingerprint...)
		return err
	}, func() {
		tunnel := "X-Net 隧道无回应"
		if result.TunnelMS > 0 {
			tunnel = fmt.Sprintf("X-Net 隧道正常（%d ms）", result.TunnelMS)
		}
		ping := "系统 Ping 无回应"
		switch {
		case result.PingError != "":
			ping = "系统 Ping 未完成（" + result.PingError + "）"
		case result.PingOK:
			ping = "系统 Ping 正常"
		}
		message := address + " · " + tunnel + "，" + ping
		if result.TunnelMS == 0 && !result.PingOK {
			s.showError(errors.New(message))
			return
		}
		if result.TunnelMS > 0 && !result.PingOK && result.PingError == "" {
			message += "\n对端可能未允许 ICMP，请用实际需要的服务验证。"
		}
		s.toast(message)
		if result.TunnelMS == 0 || !result.PingOK {
			s.until = time.Now().Add(8 * time.Second)
		}
	})
}

func (s *desktopUI) meshApply(message string, args ...string) {
	s.run(func() error { _, err := s.backend.Mesh(args); return err }, func() { s.toast(message) })
}
func (s *desktopUI) goPage(name string) {
	s.page = name
	s.legacyHub = false
	s.notice = ""
	s.groupInput, s.groupError = "", ""
	s.pollFleet()
	if name == "hub" && s.hub == nil && !s.busy && !s.hubLoggedOut {
		if s.hubSaved {
			s.runHub("status", "", false)
		} else if m := s.state.Mesh; m != nil && m.Managed && m.Admin {
			s.runHub("status", "", true)
		}
	}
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
	danger, copyOnly, copied                      bool
	invite                                        *shownInvite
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
		if m.invite != nil {
			s.inviteProgress(c, m)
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
		if m.secret != "" && !m.copyOnly {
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
			if m.secret != "" || m.invite != nil {
				label = "关闭"
			}
			s.btn(c, "cancel", label, "", s.dismiss)
			if m.invite != nil && m.secret == "" {
				return
			}
			if m.secret != "" {
				copyLabel := "复制"
				if m.copyOnly {
					copyLabel = "复制配对码"
				}
				if m.copied {
					copyLabel = "已复制，再次复制"
				}
				s.btn(c, "copy-secret", copyLabel, "primary", func() {
					c.WriteClipboardThen(m.secret, func(err error) {
						if s.modal != m {
							return
						}
						if err != nil {
							s.showError(err)
							return
						}
						if m.copyOnly || m.invite != nil {
							m.copied = true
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

type nativePage struct {
	id, label string
	icon      *ui.SVG
}

var nativePages = []nativePage{
	{"overview", "设备", iconMesh},
	{"network", "共享网段", iconNetwork}, // A/B mode only
	{"ai", "AI 调度", iconTerminal},
	{"settings", "设置", iconSettings},
}

// Rarely needed pages are opened from the settings.
var advancedPages = map[string]string{"hub": "Hub 管理", "mesh": "手动组网"}

// dualUsed keeps the A/B controls for people who still rely on that mode.
func (s *desktopUI) dualUsed() bool {
	return !dualIdle(s.state) || s.prefs.Remember || s.service.Installed && !s.service.Mesh
}

const pageWidth = 1080

var nativeTheme = desktopTheme()

func (s *desktopUI) view(c *ui.Context) {
	c.SetTheme(nativeTheme)
	if s.starting {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() { muted(c, "正在恢复本机网络…") })
		return
	}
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
				if p.id == "network" && s.page != "network" && !s.dualUsed() {
					continue
				}
				if p.id == "settings" {
					spacer(c)
				}
				b := ui.ButtonBase(c.Key("nav-"+p.id)).FillWidth().Height(38).Shrink(0).Radius(8).Padding(0, 10).Gap(10).AlignItems(ui.Center).Justify(ui.Start).Label(p.label)
				if b.Clicked() {
					s.goPage(p.id)
				}
				color := t.Text
				if p.id == s.page || p.id == "settings" && advancedPages[s.page] != "" {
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
			if s.service.Installed && !s.service.Mesh {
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
		if title := advancedPages[s.page]; title != "" {
			heading = title
		}
		summary := ""
		act, page := s.dualActions, s.dualPage
		switch {
		case s.page == "hub" || s.page == "settings":
			act, page = s.manageActions, s.managePage
		case s.page == "ai":
			act, page = nil, s.aiPage
			summary = "配对后，AI 可以在另一台电脑上执行任务、传输文件。"
		case s.page == "overview" && s.choosing() && (m == nil || !m.Managed || m.Revoked):
			heading = "加入网络"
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
