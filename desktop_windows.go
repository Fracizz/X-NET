package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/ui"
	"golang.org/x/sys/windows"

	"x-net/internal/agent"
)

// Panel keeps native actions separate from saved credentials.
type Panel struct {
	profile    *profile
	manager    hubManager
	trayFailed atomic.Bool
}

// panelCall asks the boot service if it owns the network, otherwise this process.
func panelCall[T any](p *Panel, args ...string) (T, error) {
	var v T
	if raw, ok, err := serviceCall(args); ok {
		if err == nil {
			err = json.Unmarshal(raw, &v)
		}
		return v, err
	}
	value, err := p.profile.dispatch(args)
	if err != nil {
		return v, err
	}
	return value.(T), nil
}

func (p *Panel) Status() State {
	s, err := panelCall[State](p, "status")
	if err != nil {
		return State{Name: computerName(), Problem: err.Error()}
	}
	if s.Version != "" && s.Version != appVersion {
		s.Problem = "开机服务仍在运行 " + s.Version + "，请在「设置」升级服务，网络和授权会保留。"
	}
	return s
}

// ExportDiagnostics saves the report where the user finds downloads.
func (p *Panel) ExportDiagnostics() (string, error) {
	text, err := panelCall[string](p, "diagnose")
	if err != nil {
		text = diagnosis(State{Name: computerName(), Problem: err.Error()}, p.profile.mesh.dir)
	}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, diagnosisName())
	if err = writeDiagnosis(path, text); err != nil {
		return "", err
	}
	mygo.Shell.ShowItemInFolder(path)
	return path, nil
}
func (p *Panel) Peers() ([]agent.Peer, error) { return agent.Peers() }

func (p *Panel) Preferences() Preferences {
	prefs := p.profile.preferences()
	prefs.AutoStart = mygo.App.OpenAtLogin()
	if p.trayFailed.Load() {
		prefs.Problem += " 托盘图标不可用，关闭窗口会退出 X-Net。"
	}
	return prefs
}

func (p *Panel) SetPreferences(autoStart, tray bool) error {
	previous := mygo.App.OpenAtLogin()
	if previous != autoStart {
		if err := mygo.App.SetOpenAtLogin(autoStart); err != nil {
			return errors.New("无法更新 Windows 登录启动项")
		}
	}
	if err := p.profile.setTray(tray); err != nil {
		if previous != autoStart {
			if e := mygo.App.SetOpenAtLogin(previous); e != nil {
				return errors.Join(err, errors.New("请检查 Windows 登录启动项"))
			}
		}
		return err
	}
	return nil
}

// Called before opening the local command pipe. A second desktop instance
// activates the first one instead of colliding with the existing listener.
func primaryDesktop() bool {
	mygo.App.SetName("X-Net")
	return mygo.App.RequestSingleInstanceLock()
}

func desktop(p *profile) error {
	panel := &Panel{profile: p}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	view := newDesktopUI(ctx, panel)
	view.hubSaved = panel.manager.initStore(p.mesh.dir, protectProfile, unprotectProfile)
	mygo.App.SetMenu(nil)

	var w *mygo.Window
	quitting := false
	show := func() {
		if w != nil && !quitting {
			w.Restore()
			w.Show()
			w.Focus()
		}
	}
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
	mygo.App.OnQuitCanceled(func() { quitting = false })
	mygo.App.WhenReady(func() {
		menu := mygo.NewMenu([]*mygo.MenuItem{
			{Label: "打开 X-Net", Click: func(*mygo.MenuItem, *mygo.Window) { show() }},
			mygo.Separator(),
			{Label: "退出 X-Net", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		})
		tray, err := mygo.NewTray(mygo.TrayOptions{ID: "main", Icon: iconFrame(appIcons, 32), ToolTip: "X-Net", Menu: menu})
		if err != nil {
			panel.trayFailed.Store(true)
		} else {
			tray.OnClick(show)
		}
		prefs := p.preferences()
		hidden := tray != nil && prefs.Tray && prefs.Problem == "" && mygo.App.WasOpenedAtLogin()
		w = mygo.NewWindow(mygo.WindowOptions{
			Title: "X-Net", Content: ui.View(view.view), Width: 1120, Height: 740, MinWidth: 860, MinHeight: 590,
			BackgroundColor: "#f6f8fb", Hidden: hidden,
		})
		view.post = func(fn func()) {
			w.Update(func() {
				if ctx.Err() == nil {
					fn()
				}
			})
		}
		view.start()
		w.OnClosed(cancel)
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for tick := 1; ; tick++ {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					view.post(func() {
						if w.IsVisible() {
							// Follow an invitation more closely while it is on screen.
							view.poll(tick%5 == 0 || tick%2 == 0 && view.awaitingInvite())
						}
					})
				}
			}
		}()
		w.OnClose(func(e *mygo.CloseEvent) {
			if !quitting && tray != nil && p.preferences().Tray {
				e.PreventDefault()
				w.Hide()
			}
		})
	})
	mygo.App.OnSecondInstance(func(_ []string, _ string) { mygo.App.WhenReady(show) })
	return mygo.App.Run()
}
