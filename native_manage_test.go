package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"x-net/internal/relay"
)

// The minimum supported desktop leaves about 600 DIP for page content.
func manageTester(s *desktopUI) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Gap(14).Children(func() {
			s.managePage(c)
		})
	}, 600, 800)
}

func TestNativeHubSummary(t *testing.T) {
	m := relay.Management{
		Host: "hub.example.com:16004", Overlay: "10.88.0.0/30",
		Slots: [2]relay.SlotStatus{
			{Slot: "A", Name: strings.Repeat("测试", 16), Address: "10.88.0.1", Online: true, TxBytes: 1536, Shared: []string{"192.168.252.17/32"}},
			{Slot: "B", Address: "10.88.0.2"},
		},
	}
	s := &desktopUI{page: "hub", hub: &m, compact: true}
	tt := manageTester(s)
	for _, label := range []string{"1 / 2", "设备 A", "10.88.0.1", "1.5 KiB", "192.168.252.17/32", "设备 B", "10.88.0.2", "等待设备加入"} {
		if !tt.HasText(label) {
			t.Fatalf("missing %q in Hub summary %v", label, tt.Texts())
		}
	}
	for _, label := range []string{"查看邀请码", "重置邀请码"} {
		count := 0
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == label && !info.Offscreen {
				count++
			}
		}
		if count != 2 {
			t.Errorf("visible %s buttons = %d, want 2", label, count)
		}
	}
	s.hubProblem = "连接失败"
	tt.Frame()
	if !tt.HasText("连接失败") || !tt.HasText("10.88.0.1") {
		t.Error("failed refresh should keep the last status with a warning")
	}
	s.hub, s.hubProblem = nil, ""
	tt.Frame()
	if !tt.HasText("输入管理码") || tt.HasText("10.88.0.1") || tt.HasText("查看邀请码") {
		t.Error("logged-out Hub view still shows management data or controls")
	}
}

func TestNativeAbout(t *testing.T) {
	s := newDesktopUI(t.Context(), nil)
	s.service.State = "未安装"
	v := ui.NewTester(s.view, 860, 590)
	if err := v.Click("设置"); err != nil {
		t.Fatal(err)
	}
	v.Scroll(600, 350, 0, 1000)
	nativeShot(t, v, "about")
	if !v.HasText("关于 X-Net") || !v.HasText("桌面版 "+appVersion) {
		t.Fatal(v.Texts())
	}
	for i, link := range []struct{ label, path string }{
		{"项目主页", ""}, {"使用文档", "/blob/main/README.md"},
		{"版本发布", "/releases"}, {"反馈问题", "/issues"},
	} {
		if err := v.Click(link.label); err != nil {
			t.Fatal(err)
		}
		if urls := v.OpenedURLs(); len(urls) != i+1 || urls[i] != "https://github.com/Fracizz/X-NET"+link.path {
			t.Fatalf("%s opened %v", link.label, urls)
		}
	}
	if err := v.Click("复制版本信息"); err != nil || v.Clipboard() != "X-Net "+appVersion {
		t.Fatalf("copy: %v, got %q", err, v.Clipboard())
	}
}

func TestNativePreferenceGuards(t *testing.T) {
	s := &desktopUI{page: "settings", compact: true, service: ServiceStatus{State: "未安装"}}
	tt := manageTester(s)
	check := func(label string, role ui.Role, disabled bool) {
		t.Helper()
		info, ok := tt.AccessByRole(role, label)
		if !ok || info.Disabled != disabled {
			t.Fatalf("%q present=%t disabled=%t, want disabled=%t", label, ok, info.Disabled, disabled)
		}
	}
	check("记住网段授权", ui.RoleSwitch, true)
	check("安装服务", ui.RoleButton, true)
	s.prefs.Remember = true
	tt.Frame()
	check("记住网段授权", ui.RoleSwitch, false)
	check("安装服务", ui.RoleButton, false)
	s.service = ServiceStatus{State: "运行中", Installed: true, Running: true, Phase: "online", Path: "direct"}
	tt.Frame()
	check("记住网络并自动加入", ui.RoleSwitch, true)
	check("记住网段授权", ui.RoleSwitch, true)
	check("关闭窗口时最小化到托盘", ui.RoleSwitch, false)
	check("卸载服务", ui.RoleButton, false)
	if !tt.HasText("P2P 直连") {
		t.Error("missing service transport")
	}
}
