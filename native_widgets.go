package main

import (
	"github.com/egoist/mygo/ui"
)

// Blue is the brand and marks what can be operated. Green is reserved for
// what is connected or in effect, so a glance tells controls from status.
func desktopTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Background = ui.Hex("#f5f7fb")
	t.Surface = ui.Hex("#ffffff")
	t.Text = ui.Hex("#14203a")
	t.TextMuted = ui.Hex("#5a6782")
	t.Border = ui.Hex("#dde3ee")
	t.Accent = ui.Hex("#2456d3")
	t.AccentHover = ui.Hex("#1d48b5")
	t.AccentPressed = ui.Hex("#183c98")
	t.AccentText = ui.Hex("#ffffff")
	t.Success = ui.Hex("#15834b")
	t.Danger = ui.Hex("#c2362c")
	t.Focus = t.Accent
	t.FontSize = 14
	t.Radius = 8
	return t
}

func card(c *ui.Context, draw func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Shrink(0).Padding(18).Gap(12).Background(t.Surface).Radius(12).Border(1, t.Border).Children(draw)
}

// tile draws an icon on a tinted square.
func tile(c *ui.Context, icon *ui.SVG, size float32, color ui.Color) {
	ui.Box(c).Size(size, size).Radius(size * 0.26).Shrink(0).Background(color.Alpha(0.10)).Center().Children(func() {
		ui.Icon(c, icon).Size(size*0.54, size*0.54).TextColor(color)
	})
}
func row(c *ui.Context, draw func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(draw)
}
func group(c *ui.Context, draw func()) { ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(draw) }
func spacer(c *ui.Context)             { ui.Spacer(c) }
func title(c *ui.Context, text string) { ui.Text(c, text).FontSize(16).FontWeight(650) }
func body(c *ui.Context, text string)  { ui.Text(c, text).FontSize(14) }
func muted(c *ui.Context, text string) { ui.Text(c, text).FontSize(13).TextColor(c.Theme().TextMuted) }
func badge(c *ui.Context, text string, good bool) {
	color := c.Theme().TextMuted
	if good {
		color = c.Theme().Success
	}
	ui.Row(c).AlignItems(ui.Center).Shrink(0).Gap(6).Children(func() {
		ui.Box(c).Size(7, 7).Radius(3.5).Background(color)
		ui.Text(c, text).SingleLine().FontSize(13).TextColor(color)
	})
}
func note(c *ui.Context, text string) {
	if text == "" {
		return
	}
	t := c.Theme()
	ui.Column(c).FillWidth().Padding(11, 14).Radius(9).Background(t.Surface.Mix(t.Warning, 0.13)).Children(func() {
		ui.Text(c, text).FontSize(13).Selectable()
	})
}
func line(c *ui.Context) { ui.Box(c).FillWidth().Height(1).Shrink(0).Background(c.Theme().Border) }
func (s *desktopUI) btn(c *ui.Context, key, label, kind string, fn func()) {
	var b ui.Element
	if kind == "primary" {
		b = ui.PrimaryButton(c.Key(key), label)
	} else {
		b = ui.Button(c.Key(key), label)
	}
	b.Padding(7, 13).Shrink(0).Label(label).Disabled(s.busy)
	if s.compact {
		b.Padding(7, 8).FontSize(13)
	}
	switch kind {
	case "quiet", "danger":
		color := c.Theme().Accent
		if kind == "danger" {
			color = c.Theme().Danger
		}
		b.BorderWidth(0).TextColor(color).Padding(6, 8)
		if !b.Hovered() {
			b.Background(ui.Color{})
		}
	}
	if b.Clicked() && !s.busy {
		fn()
	}
}
func (s *desktopUI) toggle(c *ui.Context, key, label string, on, disabled bool, change func(bool)) {
	item := ui.Row(c).AlignItems(ui.Center).Gap(10)
	if key != "mesh-auto" {
		item.FillWidth()
	}
	item.Children(func() {
		ui.Text(c, label).Grow(1)
		previous := on
		if ui.Switch(c.Key(key), &on).Label(label).Disabled(disabled || s.busy).Changed() && !disabled && !s.busy {
			change(!previous)
		}
	})
}
func (s *desktopUI) copy(c *ui.Context, key, label, value string) {
	s.btn(c, key, label, "quiet", func() {
		c.WriteClipboardThen(value, func(err error) {
			if err != nil {
				s.showError(err)
				return
			}
			s.toast("已复制")
		})
	})
}

// address shows an IP that a click copies.
func (s *desktopUI) address(c *ui.Context, key, ip string) {
	b := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).AlignItems(ui.Center).Shrink(0).Gap(5).Radius(4).Label("复制 " + ip).Tooltip("点击复制")
	color := c.Theme().TextMuted
	if b.Hovered() {
		color = c.Theme().Accent
	}
	b.Children(func() {
		ui.Text(c, ip).FontSize(14)
		ui.Icon(c, iconCopy).Size(13, 13).TextColor(color)
	})
	if b.Clicked() {
		c.WriteClipboardThen(ip, func(err error) {
			if err != nil {
				s.showError(err)
				return
			}
			s.toast("已复制 " + ip)
		})
	}
}

// grant is a switch whose change is confirmed first. It keeps showing the
// state in effect until the backend reports the new one.
func (s *desktopUI) grant(c *ui.Context, key, label string, on, disabled bool, change func()) {
	if ui.Switch(c.Key(key), &on).Label(label).Shrink(0).Disabled(disabled || s.busy).Changed() && !disabled && !s.busy {
		change()
	}
}

// more holds rare and destructive actions, away from everyday ones.
func (s *desktopUI) more(c *ui.Context, key, label string, build func(*ui.Menu)) {
	b := ui.ButtonBase(c.Key(key)).Size(32, 32).Shrink(0).Radius(8).Center().Label(label).Tooltip(label).Disabled(s.busy)
	if b.Hovered() {
		b.Background(c.Theme().SurfaceHover)
	}
	b.Children(func() { ui.Icon(c, iconMore).Size(18, 18).TextColor(c.Theme().TextMuted) })
	b.PopoverMenuButton(build, ui.PopoverMenuButtonOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
}

// disclosure toggles a section that most people never need to open.
func disclosure(c *ui.Context, key, label, summary string, open *bool) {
	b := ui.ButtonBase(c.Key(key)).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Justify(ui.Start).Label(label).Expanded(*open)
	if b.Clicked() {
		*open = !*open
	}
	b.Children(func() {
		icon := iconRight
		if *open {
			icon = iconDown
		}
		ui.Icon(c, icon).Size(16, 16).Shrink(0).TextColor(c.Theme().TextMuted)
		ui.Text(c, label).FontWeight(600)
		ui.Text(c, summary).FontSize(13).TextColor(c.Theme().TextMuted).SingleLine().Shrink(1).MinWidth(0)
	})
}
