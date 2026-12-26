package main

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"github.com/egoist/mygo/ui"
	"time"

	"sync/atomic"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"golang.org/x/sys/windows"

	"x-net/internal/agent"
)

//go:embed resources/app.ico
var appIcons []byte

// MyGo expects PNG. Use the embedded 32x32 frame from the existing ICO.
func trayImage(ico []byte) []byte {
	if len(ico) < 6 {
		return nil
	}
	for i, n := 0, int(binary.LittleEndian.Uint16(ico[4:])); i < n; i++ {
		off := 6 + 16*i
		if off+16 > len(ico) {
			return nil
		}
		frame := ico[off : off+16]
		if frame[0] != 32 || frame[1] != 32 {
			continue
		}
		start := uint64(binary.LittleEndian.Uint32(frame[12:]))
		end := start + uint64(binary.LittleEndian.Uint32(frame[8:]))
		if end <= uint64(len(ico)) {
			return ico[start:end]
		}
	}
	return nil
}

// Panel keeps native actions separate from saved credentials.
type Panel struct {
	d          *Desk
	profile    *profile
	manager    hubManager
	trayFailed atomic.Bool
}

func (p *Panel) Status() State                { v, _ := p.profile.dispatch([]string{"status"}); return v.(State) }
func (p *Panel) Apply(args []string) error    { _, err := p.profile.dispatch(args); return err }
func (p *Panel) Peers() ([]agent.Peer, error) { return agent.Peers() }

func (p *Panel) Preferences() Preferences {
	prefs := p.profile.preferences()
	prefs.AutoStart = mygo.App.OpenAtLogin()
	if p.trayFailed.Load() {
		prefs.Problem += " 托盘图标不可用，关闭窗口会退出 X-Net。"
	}
	return prefs
}

func (p *Panel) SetPreferences(remember, autoStart, tray, rememberRoutes bool) error {
	previous := mygo.App.OpenAtLogin()
	if previous != autoStart {
		if err := mygo.App.SetOpenAtLogin(autoStart); err != nil {
			return errors.New("无法更新 Windows 登录启动项")
		}
	}
	if err := p.profile.set(remember, tray, rememberRoutes); err != nil {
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
	windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
	panel := &Panel{d: p.d, profile: p}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	view := newDesktopUI(ctx, panel)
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
		p.restore()
		menu := mygo.NewMenu([]*mygo.MenuItem{
			{Label: "打开 X-Net", Click: func(*mygo.MenuItem, *mygo.Window) { show() }},
			mygo.Separator(),
			{Label: "退出 X-Net", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		})
		tray, err := mygo.NewTray(mygo.TrayOptions{ID: "main", Icon: trayImage(appIcons), ToolTip: "X-Net", Menu: menu})
		if err != nil {
			panel.trayFailed.Store(true)
		} else {
			tray.OnClick(show)
		}
		prefs := p.preferences()
		hidden := tray != nil && prefs.Tray && prefs.Problem == "" && mygo.App.WasOpenedAtLogin()
		w = mygo.NewWindow(mygo.WindowOptions{
			Title: "X-Net", Content: ui.View(view.view), Width: 1120, Height: 740, MinWidth: 860, MinHeight: 590,
			BackgroundColor: "#f4f5f4", Hidden: hidden,
		})
		view.post = func(fn func()) {
			w.Update(func() {
				if ctx.Err() == nil {
					fn()
				}
			})
		}
		view.poll(true)
		w.OnClosed(cancel)
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for tick := 1; ; tick++ {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					refreshHub := tick%5 == 0
					view.post(func() {
						if w.IsVisible() {
							view.poll(refreshHub)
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
