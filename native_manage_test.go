package main

import (
	"context"
	"strings"
	"testing"
	"time"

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
	check("登录 Windows 后启动", ui.RoleSwitch, false)
	check("安装服务", ui.RoleButton, true)
	s.state.Mesh = &MeshView{Managed: true}
	tt.Frame()
	check("安装服务", ui.RoleButton, false)
	s.service = ServiceStatus{State: "运行中", Installed: true, Running: true, Mesh: true}
	tt.Frame()
	check("关闭窗口时最小化到托盘", ui.RoleSwitch, false)
	check("卸载服务", ui.RoleButton, false)
	for _, retired := range []string{"记住网络并自动加入", "记住网段授权"} {
		if tt.HasText(retired) {
			t.Fatal("retired setting shown", retired)
		}
	}
}

// An outdated Hub is named as the problem instead of showing an empty page.
func TestNativeOutdatedHub(t *testing.T) {
	s := &desktopUI{page: "hub", hub: &relay.Management{Host: "hub.example.com:16004"}}
	if tt := manageTester(s); !tt.HasText("请先升级 Hub") || tt.HasText("添加设备") {
		t.Fatal(tt.Texts())
	}
}

type testHubPanel struct {
	*recordingBackend
	hubManager
}

func (b *testHubPanel) HubLogin(ctx context.Context, code string, remember bool) (relay.Management, error) {
	return b.login(ctx, code, remember)
}
func (b *testHubPanel) HubAction(ctx context.Context, action string) (relay.Management, error) {
	return b.manage(ctx, action)
}
func (b *testHubPanel) HubLogout() error { return b.logout() }
func (b *testHubPanel) JoinManagedHub() error {
	b.calls <- "join managed"
	return nil
}

func TestNativeRememberedHub(t *testing.T) {
	h := testDesktopHub(t)
	dir := t.TempDir()
	open := func(st State) *nativeRig {
		r := newNativeRig(t, "overview", st, 860, 590)
		b := &testHubPanel{recordingBackend: r.b}
		r.s.backend = b
		r.s.hubSaved = b.initStore(dir, fakeProtection, fakeProtection)
		r.s.start()
		r.v.Frame()
		if r.v.HasText("粘贴并加入") {
			t.Fatal("empty enrollment screen shown during startup")
		}
		r.waitHub()
		return r
	}
	idle := State{}
	r := open(idle)
	r.openHub()
	r.click("输入管理码")
	nativeShot(t, r.v, "remember-hub")
	r.v.Type(h.AdminCode())
	r.click("连接")
	r.waitHub()
	if r.s.hub == nil || !r.s.hubSaved || r.v.HasText(h.AdminCode()) {
		t.Fatal("login was not remembered")
	}
	r = open(idle)
	if r.s.page != "hub" || !r.v.HasText("本机加入网络") || !r.v.HasText(h.Host) || r.v.HasText(h.AdminCode()) {
		t.Fatal(r.v.Texts())
	}
	nativeShot(t, r.v, "remembered-hub")
	if !r.v.HasText("已加入 0 / 17 台设备") {
		t.Fatal(r.v.Texts())
	}
	for _, legacy := range []string{"设备 A", "设备 B", "0 / 2", "10.88.0.", "查看邀请码", "重置邀请码", "双端网络"} {
		if r.v.HasText(legacy) {
			t.Fatalf("unexpected %s on Hub page", legacy)
		}
	}
	r.click("管理选项")
	if menu := strings.Join(r.v.Menu(), " "); strings.Contains(menu, "双端") {
		t.Fatal(menu)
	}
	r.v.Key(0, ui.KeyEscape)
	r.v.Frame()
	r.click("本机加入网络")
	r.idle()
	r.click("确认加入")
	r.sent("join managed")
	st := meshFixture()
	st.Mesh.Managed, st.Mesh.Admin = true, true
	r = open(st)
	if r.s.page != "overview" || !r.v.HasText(st.Mesh.Address) || r.v.HasText("粘贴并加入") {
		t.Fatal("network must take priority over saved login")
	}
	r.openHub()
	r.waitHub()
	if r.v.HasText("本机加入网络") {
		t.Fatal("offered to rejoin")
	}
	r.click("退出管理")
	r.waitHub()
	if r.s.hubSaved || r.s.hub != nil || !r.s.state.Mesh.Managed {
		t.Fatal("logout changed membership or retained session")
	}
	r.click("设备")
	r.openHub()
	if r.s.busy || !r.v.HasText("管理当前网络") {
		t.Fatal("automatic login after explicit logout")
	}
	r = open(idle)
	if r.s.page != "overview" || r.s.hubSaved {
		t.Fatal("restored after logout")
	}
	r.openHub()
	r.click("输入管理码")
	r.click("仅本次")
	r.click("Hub 管理码")
	r.v.Type(h.AdminCode())
	r.click("连接")
	r.waitHub()
	if r.s.hub == nil || r.s.hubSaved || open(idle).s.hubSaved {
		t.Fatal("temporary session persisted")
	}
	r = open(st)
	r.sent("device status") // roles for the device page
	if r.s.fleet == nil {
		t.Fatal("device page does not know the roles")
	}
	r.openHub()
	r.sent("device status")
	if !r.s.deviceHub {
		t.Fatal("saved admin membership not used")
	}
}

func (r *nativeRig) waitHub() {
	r.Helper()
	for r.s.busy {
		select {
		case done := <-r.events:
			done()
			r.v.Frame()
		case <-time.After(12 * time.Second):
			r.Fatal("timeout waiting for Hub")
		}
	}
	if r.s.modal != nil && r.s.modal.problem != "" {
		r.Fatal(r.s.modal.problem)
	}
}
