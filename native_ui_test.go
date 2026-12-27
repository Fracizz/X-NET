package main

import (
	"context"
	"image/png"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"x-net/internal/relay"
)

func nativeShot(t *testing.T, v *ui.Tester, name string) {
	if dir := os.Getenv("XNET_NATIVE_SHOTS"); dir != "" {
		f, e := os.Create(filepath.Join(dir, "xnet-"+name+".png"))
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if err := png.Encode(f, v.Image()); err != nil {
			t.Fatal(err)
		}
	}
}
func TestNativePages(t *testing.T) {
	s := newDesktopUI(context.Background(), nil)
	s.state.Name = "家里电脑"
	v := ui.NewTester(s.view, 1120, 740)
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatalf("%s: %v %v", label, err, v.Texts())
		}
	}
	nativeShot(t, v, "overview")
	if !v.HasText("加入网络") || !v.HasText("粘贴并加入") || v.HasText("手动组网") || v.HasText("Hub 管理") || v.HasText("共享网段") ||
		v.HasText("双端网络") || v.HasText("输入邀请码") {
		t.Fatal(v.Texts())
	}
	click("设置")
	click("高级选项")
	v.Scroll(600, 350, 0, 1000)
	click("打开手动组网")
	click("创建本机身份")
	nativeShot(t, v, "init")
	click("取消")
	mk := func(name, ip, route, path string) MeshPeerView {
		a := []Prefix{netip.MustParsePrefix(route)}
		return MeshPeerView{Name: name, Address: ip, Path: path, Online: true, Active: a, Offered: a, Accepted: a, Fingerprint: "26ff80b9e9bc51f26a66e912"}
	}
	s.state.Mesh = &MeshView{Running: true, VirtualReady: true, Name: "家里电脑", Address: "10.89.0.1", Listen: ":16007", Fingerprint: "839375b79b93e4cd3b714ad6", Endpoints: []string{"192.168.23.25:16007"}, Relays: []MeshRelayView{{Host: "relay.example.com:16006", Online: true}}, Peers: []MeshPeerView{mk("公司电脑", "10.89.0.2", "192.168.252.17/32", "direct"), mk("NAS 网关", "10.89.0.3", "192.168.23.42/32", "relay")}}
	v.Frame()
	nativeShot(t, v, "mesh")
	if !v.HasText("2 台在线，共 2 台") {
		t.Fatal(v.Texts())
	}
	click("添加设备")
	click("取消")
	if v.HasText("192.168.23.25:16007") {
		t.Fatal("transport details should start collapsed")
	}
	click("高级连接设置")
	if !v.HasText("192.168.23.25:16007") || !v.HasText("relay.example.com:16006") {
		t.Fatal(v.Texts())
	}
	nativeShot(t, v, "mesh-links")
	click("AI 调度")
	nativeShot(t, v, "ai")
	click("设置")
	click("打开 Hub 管理")
	click("输入管理码")
	click("取消")
	click("设置")
	nativeShot(t, v, "settings")
	s.page = "mesh"
	v = ui.NewTester(s.view, 860, 590)
	nativeShot(t, v, "compact")
}

func TestNativeToggle(t *testing.T) {
	var on bool
	s := &desktopUI{}
	v := ui.NewTester(func(c *ui.Context) {
		s.toggle(c, "autostart", "随客户端启动", on, false, func(next bool) { on = next })
	}, 300, 80)
	for _, want := range []bool{true, false} {
		r, ok := v.Find("随客户端启动")
		if !ok {
			t.Fatal("switch missing")
		}
		v.ClickAt(280, r.Y+r.H/2)
		if on != want {
			t.Fatal("switch did not change state")
		}
	}
}

// recordingBackend keeps a fixed state and records the commands sent to it.
type recordingBackend struct {
	desktopBackend
	state State
	calls chan string
	check PeerCheck
	fleet *relay.Management
}

func (b *recordingBackend) Status() State                         { return b.state }
func (b *recordingBackend) Preferences() Preferences              { return Preferences{} }
func (b *recordingBackend) ServiceStatus() (ServiceStatus, error) { return ServiceStatus{}, nil }
func (b *recordingBackend) ServiceAction(action string) (ServiceStatus, error) {
	b.calls <- "service " + action
	return ServiceStatus{}, nil
}
func (b *recordingBackend) ExportDiagnostics() (string, error) {
	b.calls <- "diagnose"
	return "report.txt", nil
}
func (b *recordingBackend) CheckPeer(address string, fingerprint ...string) (PeerCheck, error) {
	b.calls <- strings.Join(append([]string{"check", address}, fingerprint...), " ")
	return b.check, nil
}
func (b *recordingBackend) Mesh(args []string) (MeshView, error) {
	b.calls <- "mesh " + strings.Join(args, " ")
	return MeshView{}, nil
}

type nativeRig struct {
	*testing.T
	s      *desktopUI
	v      *ui.Tester
	b      *recordingBackend
	events chan func()
}

func newNativeRig(t *testing.T, page string, st State, w, h int) *nativeRig {
	b := &recordingBackend{state: st, calls: make(chan string, 4)}
	r := &nativeRig{T: t, s: newDesktopUI(t.Context(), b), b: b, events: make(chan func(), 4)}
	r.s.post = func(fn func()) { r.events <- fn }
	r.s.install(r.s.read())
	r.s.page = page
	r.v = ui.NewTester(r.s.view, w, h)
	return r
}
func (r *nativeRig) click(label string) {
	r.Helper()
	if err := r.v.Click(label); err != nil {
		r.Fatalf("%s: %v %v", label, err, r.v.Texts())
	}
}
func (r *nativeRig) idle() {
	r.Helper()
	if r.s.busy || len(r.b.calls) != 0 {
		r.Fatal("command sent before confirmation")
	}
}
func (r *nativeRig) sent(want string) {
	r.Helper()
	if got := <-r.b.calls; got != want {
		r.Fatalf("sent %q, want %q", got, want)
	}
	(<-r.events)()
	r.v.Frame()
}
func (r *nativeRig) switchOn(label string) bool {
	r.Helper()
	info, ok := r.v.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		r.Fatalf("no switch %q", label)
	}
	return info.Checked
}

func meshFixture() State {
	office, nas := netip.MustParsePrefix("192.168.252.0/24"), netip.MustParsePrefix("192.168.23.42/32")
	return State{Name: "家里电脑", Mesh: &MeshView{Running: true, VirtualReady: true, Name: "家里电脑", Address: "10.89.0.1", Listen: ":16007", Fingerprint: "839375b79b93e4cd3b714ad6",
		Peers: []MeshPeerView{
			{Name: "公司电脑", Address: "10.89.0.2", Path: "direct", Online: true, Offered: []Prefix{office}, Accepted: []Prefix{office}, Active: []Prefix{office}, Fingerprint: "26ff80b9e9bc51f26a66e912"},
			{Name: strings.Repeat("长名称设备", 6), Address: "10.89.0.3", Path: "relay", Online: true, Shared: []Prefix{nas}, Fingerprint: "36ff80b9e9bc51f26a66e912"},
			{Name: "出差笔记本", Address: "10.89.0.4", Fingerprint: "46ff80b9e9bc51f26a66e912"},
		}}}
}

func TestNativeMeshActions(t *testing.T) {
	r := newNativeRig(t, "mesh", meshFixture(), 860, 590)
	nativeShot(t, r.v, "mesh-compact")
	if !r.v.HasText("暂无流量") {
		t.Fatal(r.v.Texts())
	}
	p := &r.s.state.Mesh.Peers[0]
	p.LatencyMS, p.TxBps, p.TxBytes = 8, 2048, 1<<20
	r.v.Frame()
	if !r.v.HasText("延迟 8 ms") || !r.v.HasText("↑ 2.0 KiB/s") || !r.v.HasText("累计发送 1.0 MiB · 接收 0 B") {
		t.Fatal(r.v.Texts())
	}
	nativeShot(t, r.v, "mesh-traffic")
	r.click("公司电脑 的更多操作")
	if menu := r.v.Menu(); !slices.Equal(menu, []string{"查看公钥指纹", "-", "移除设备"}) {
		t.Fatal(menu)
	}
	nativeShot(t, r.v, "mesh-menu")
	if err := r.v.ChooseMenuItem("查看公钥指纹"); err != nil {
		t.Fatal(err)
	}
	if r.s.modal == nil || r.s.modal.secret != "26ff80b9e9bc51f26a66e912" {
		t.Fatal("wrong fingerprint")
	}
	r.v.Frame()
	r.click("关闭")
	r.click("公司电脑 的更多操作")
	if err := r.v.ChooseMenuItem("移除设备"); err != nil {
		t.Fatal(err)
	}
	r.v.Frame()
	r.idle()
	r.click("移除设备")
	r.sent("mesh remove 10.89.0.2")
	if !r.switchOn("接入 192.168.252.0/24") || !r.v.HasText("对方共享，已接入") {
		t.Fatal(r.v.Texts())
	}
	r.click("接入 192.168.252.0/24")
	r.idle()
	r.click("取消接入")
	r.sent("mesh drop 10.89.0.2 192.168.252.0/24")
	peer := &r.s.state.Mesh.Peers[0]
	peer.Accepted, peer.Active = nil, nil
	r.v.Frame()
	r.click("接入 192.168.252.0/24")
	r.sent("mesh accept 10.89.0.2 192.168.252.0/24")
	r.click("共享 192.168.23.42/32")
	r.idle()
	r.click("撤销共享")
	r.sent("mesh unshare 10.89.0.3 192.168.23.42/32")
	r.click("更多网络操作")
	if err := r.v.ChooseMenuItem("停止网络"); err != nil {
		t.Fatal(err)
	}
	r.v.Frame()
	r.idle()
	r.click("停止网络")
	r.sent("mesh down")
}

// A stopped network with an identity is offered on the overview as well.
func TestNativeResumeMesh(t *testing.T) {
	st := meshFixture()
	st.Mesh.Running, st.Mesh.VirtualReady = false, false
	r := newNativeRig(t, "overview", st, 860, 590)
	nativeShot(t, r.v, "resume")
	if !r.v.HasText("本机身份 10.89.0.1，已添加 3 台设备") || r.v.HasText("创建本机身份") {
		t.Fatal(r.v.Texts())
	}
	r.click("启动网络")
	r.sent("mesh up")
	st.Mesh.Peers = nil
	r = newNativeRig(t, "mesh", st, 1120, 740)
	nativeShot(t, r.v, "mesh-empty")
	if !r.v.HasText("还没有添加设备") {
		t.Fatal(r.v.Texts())
	}
}

// Both networks use 192.168.252.0/24. The device offers to reach the remote
// one under a free range, and the change stays editable.
func TestNativeMappedRoute(t *testing.T) {
	const cidr, alias = "192.168.252.0/24", "10.201.252.0/24"
	st := meshFixture()
	st.Mesh.Managed = true
	p := &st.Mesh.Peers[0]
	p.Active, p.RouteProblems, p.Suggested = nil, map[string]string{cidr: conflictReason}, map[string]string{cidr: alias}
	r := newNativeRig(t, "overview", st, 860, 590)
	nativeShot(t, r.v, "map-conflict")
	r.click("换个网段访问")
	r.idle()
	if r.s.modal.fields[0].Value != alias || !r.v.HasText("192.168.252.17 改用 10.201.252.17") {
		t.Fatal(r.v.Texts())
	}
	nativeShot(t, r.v, "map-dialog")
	r.click("保存映射")
	r.sent("mesh map 10.89.0.2 " + cidr + " " + alias + " " + p.Fingerprint)
	p.Active, p.RouteProblems, p.Suggested = p.Offered, nil, nil
	p.Mapped = []Mapping{{netip.MustParsePrefix(cidr), netip.MustParsePrefix(alias)}}
	r.v.Frame()
	nativeShot(t, r.v, "mapped")
	if !r.v.HasText("访问 "+alias) || r.v.HasText("换个网段访问") {
		t.Fatal(r.v.Texts())
	}
	r.click("验证服务")
	if !strings.Contains(r.s.modal.description, alias) || r.s.modal.fields[0].Placeholder != "10.201.252.0" {
		t.Fatal("service test uses an unreachable range")
	}
	r.click("取消")
	r.click("更改映射")
	r.s.modal.fields[0].Value = ""
	r.v.Frame()
	r.click("保存映射")
	r.sent("mesh map 10.89.0.2 " + cidr + " off " + p.Fingerprint)
}

// People who used the two-device mode learn why it is gone and what to do.
func TestNativeRetiredTwoDeviceMode(t *testing.T) {
	r := newNativeRig(t, "overview", State{Name: "家里电脑"}, 860, 590)
	r.s.prefs.Retired = true
	r.v.Frame()
	nativeShot(t, r.v, "retired")
	if !r.v.HasText("旧版双端网络已移除") || !r.v.HasText("粘贴并加入") {
		t.Fatal(r.v.Texts())
	}
	r.s.prefs.Retired = false
	r.s.service = ServiceStatus{State: "运行中", Installed: true, Running: true}
	r.v.Frame()
	nativeShot(t, r.v, "retired-service")
	if r.v.HasText("粘贴并加入") || !r.v.HasText("开机服务尚未卸载") {
		t.Fatal(r.v.Texts())
	}
	r.click("前往设置卸载")
	r.click("卸载服务")
	r.idle()
	if !r.v.HasText("卸载旧版服务？") {
		t.Fatal(r.v.Texts())
	}
}

// The device list says why traffic is relayed, and only then.
func TestNativePathReason(t *testing.T) {
	st := meshFixture()
	st.Mesh.Peers[1].PathReason = "对方未获取到公网地址，请在对方设备上查看原因"
	r := newNativeRig(t, "overview", st, 860, 590)
	nativeShot(t, r.v, "path-reason")
	if !r.v.HasText("未直连：对方未获取到公网地址，请在对方设备上查看原因") {
		t.Fatal(r.v.Texts())
	}
	r.s.state.Mesh.Peers[1].PathReason = ""
	r.v.Frame()
	if strings.Contains(strings.Join(r.v.Texts(), " "), "未直连") {
		t.Fatal(r.v.Texts())
	}
}

func TestNativeServiceUpgrade(t *testing.T) {
	st := meshFixture()
	st.Mesh.Managed, st.Version = true, appVersion
	r := newNativeRig(t, "settings", st, 860, 900)
	r.s.service = ServiceStatus{State: "运行中", Installed: true, Running: true, Mesh: true}
	r.v.Frame()
	if _, ok := r.v.AccessByRole(ui.RoleButton, "升级服务"); ok {
		t.Fatal("upgrade offered for the same version")
	}
	r.s.state.Version = "0.6.9"
	r.v.Frame()
	nativeShot(t, r.v, "service-upgrade")
	r.click("升级服务")
	r.idle()
	if !strings.Contains(r.s.modal.description, "0.6.9 更换为 "+appVersion) {
		t.Fatal(r.s.modal.description)
	}
	r.click("升级服务")
	r.sent("service upgrade")
}

func TestNativeDiagnostics(t *testing.T) {
	r := newNativeRig(t, "settings", State{}, 860, 1100)
	nativeShot(t, r.v, "diagnose")
	r.click("导出诊断信息")
	r.sent("diagnose")
	if !r.v.HasText("已保存到 report.txt") {
		t.Fatal(r.v.Texts())
	}
}
