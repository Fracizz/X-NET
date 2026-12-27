package main

import (
	"github.com/egoist/mygo/ui"
)

// Blue is the brand and marks what can be operated. Green is reserved for
// what is connected or in effect, so a glance tells controls from status.
var (
	canvas  = ui.Hex("#f6f8fb") // behind the cards, as BackgroundColor in desktop_windows.go
	sidebar = ui.Hex("#ebeff6")
	well    = ui.Hex("#f4f6fa") // sunken parts of a card
	hair    = ui.Hex("#e8ecf3") // separators within a card
)

func desktopTheme() *ui.Theme {
	t := ui.LightTheme()
	// Dialogs and menus take Background, so it is white as the cards are.
	// The window itself is painted with canvas.
	t.Background = ui.Hex("#ffffff")
	t.Surface = ui.Hex("#ffffff")
	t.SurfaceHover = ui.Hex("#f2f5fa")
	t.SurfacePressed = ui.Hex("#e7ecf5")
	t.Text = ui.Hex("#182033")
	t.TextMuted = ui.Hex("#5e6a82")
	t.Border = ui.Hex("#dfe4ed")
	t.Accent = ui.Hex("#155fe6")
	t.AccentHover = ui.Hex("#0f52cc")
	t.AccentPressed = ui.Hex("#0b45af")
	t.AccentText = ui.Hex("#ffffff")
	t.Success = ui.Hex("#15834b")
	t.Danger = ui.Hex("#c2362c")
	t.Focus = t.Accent
	t.FontSize = 14
	t.Radius = 8
	return t
}

func card(c *ui.Context, draw func()) {
	panel(c).Padding(18).Gap(12).Children(draw)
}

// panel is the white sheet of a card, for content that brings its own padding.
func panel(c *ui.Context) ui.Element {
	return ui.Column(c).FillWidth().Shrink(0).Background(c.Theme().Surface).Radius(14).Border(1, hair).Shadow(0, 1, 3, 0, ui.RGBA(24, 40, 80, 0.06))
}

// tile draws an icon on a tinted square.
func tile(c *ui.Context, icon *ui.SVG, size float32, color ui.Color) {
	ui.Box(c).Size(size, size).Radius(size * 0.26).Shrink(0).Background(color.Alpha(0.10)).Center().Children(func() {
		ui.Icon(c, icon).Size(size*0.54, size*0.54).TextColor(color)
	})
}

// hero is the solid tile that leads a page's main card.
func hero(c *ui.Context, icon *ui.SVG, color ui.Color) {
	white := ui.Hex("#ffffff")
	ui.Box(c).Size(46, 46).Radius(12).Shrink(0).LinearGradient(ui.LinearGradient{From: color.Mix(white, 0.16), To: color, Angle: 180}).Shadow(0, 2, 6, 0, color.Alpha(0.25)).Center().Children(func() {
		ui.Icon(c, icon).Size(25, 25).TextColor(white)
	})
}
func row(c *ui.Context, draw func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(draw)
}
func group(c *ui.Context, draw func()) { ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(draw) }

// beside is a group that follows a tile or hero.
func beside(c *ui.Context, draw func()) {
	ui.Column(c).Grow(1).MinWidth(0).Gap(4).Padding(0, 6, 0, 6).Children(draw)
}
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

// tag names a role or kind next to a title.
func tag(c *ui.Context, text string, strong bool) {
	color := c.Theme().TextMuted
	if strong {
		color = c.Theme().Accent
	}
	ui.Text(c, text).SingleLine().Shrink(0).FontSize(12).FontWeight(550).TextColor(color).Background(color.Alpha(0.10)).Padding(2, 7).Radius(6)
}

// mono shows codes, keys and commands in a well.
func mono(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).Font("Cascadia Mono, Consolas, monospace").FontSize(12.5).Selectable().Padding(9, 12).Background(well).Radius(8)
}
func note(c *ui.Context, text string) {
	if text == "" {
		return
	}
	t := c.Theme()
	ui.Row(c).FillWidth().Shrink(0).Padding(11, 14).Gap(10).Radius(10).Background(t.Surface.Mix(t.Warning, 0.11)).Children(func() {
		ui.Icon(c, iconWarn).Size(17, 17).Shrink(0).TextColor(t.Warning)
		ui.Text(c, text).FontSize(13).Selectable().Grow(1).MinWidth(0)
	})
}
func line(c *ui.Context) { ui.Box(c).FillWidth().Height(1).Shrink(0).Background(hair) }

// btn draws a button. Kinds: "" bordered, "primary" and "destroy" filled,
// "quiet" and "danger" text only. "link" is a quiet one that ends a row, its
// text flush with the row's right edge.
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
	case "destroy":
		color := c.Theme().Danger
		if b.Hovered() {
			color = color.Mix(ui.Hex("#000000"), 0.12)
		}
		b.BorderWidth(0).Background(color).TextColor(c.Theme().AccentText)
	case "quiet", "link", "danger":
		color := c.Theme().Accent
		if kind == "danger" {
			color = c.Theme().Danger
		}
		b.BorderWidth(0).TextColor(color).Padding(6, 8)
		if kind != "quiet" {
			b.Margin(0, -8, 0, 0)
		}
		if b.Hovered() {
			b.Background(color.Alpha(0.08))
		} else {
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
		s.flip(c, key, label, on, disabled, change)
	})
}
func (s *desktopUI) flip(c *ui.Context, key, label string, on, disabled bool, change func(bool)) {
	previous := on
	if ui.Switch(c.Key(key), &on).Label(label).Shrink(0).Disabled(disabled || s.busy).Changed() && !disabled && !s.busy {
		change(!previous)
	}
}

// option is a setting with its explanation, the switch centered beside both.
func (s *desktopUI) option(c *ui.Context, key, label, help string, on, disabled bool, change func(bool)) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(16).Children(func() {
		group(c, func() {
			ui.Text(c, label).FontWeight(550)
			muted(c, help)
		})
		s.flip(c, key, label, on, disabled, change)
	})
}
func (s *desktopUI) copy(c *ui.Context, key, label, value string) {
	s.btn(c, key, label, "link", func() {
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
