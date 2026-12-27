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
func (b *recordingBackend) Apply(args []string) error {
	b.calls <- strings.Join(args, " ")
	return nil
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

func dualFixture() State {
	home, vm, office, lab := netip.MustParsePrefix("192.168.23.0/24"), netip.MustParsePrefix("192.168.56.0/24"), netip.MustParsePrefix("192.168.252.0/24"), netip.MustParsePrefix("172.16.8.0/24")
	return State{Phase: "online", VirtualReady: true, PeerReady: true, Name: "家里电脑", Address: "10.88.0.1", PeerName: "公司电脑", PeerAddress: "10.88.0.2",
		Hub: "hub.example.com:16004", Overlay: "10.88.0.0/30", RTT: 12, Path: "direct", Shared: []Prefix{home}, Offered: []Prefix{office, lab}, Accepted: []Prefix{office}, Active: []Prefix{office},
		Candidates: []Candidate{{CIDR: home, Interface: "以太网"}, {CIDR: vm, Interface: "VMnet8"}}}
}

// Grants change only after the dialog, and the switch keeps the real state.
func TestNativeDualGrants(t *testing.T) {
	r := newNativeRig(t, "overview", dualFixture(), 1120, 740)
	nativeShot(t, r.v, "dual")
	if !r.v.HasText("已连接到公司电脑") || !r.v.HasText("P2P 直连，延迟 12 ms") {
		t.Fatal(r.v.Texts())
	}
	for label, want := range map[string]bool{"接入 192.168.252.0/24": true, "接入 172.16.8.0/24": false, "共享 192.168.23.0/24": true, "共享 192.168.56.0/24": false} {
		if r.switchOn(label) != want {
			t.Errorf("%s = %t, want %t", label, !want, want)
		}
	}
	r.click("接入 192.168.252.0/24")
	r.idle()
	r.click("取消")
	if !r.switchOn("接入 192.168.252.0/24") {
		t.Fatal("cancelled change flipped the switch")
	}
	r.click("接入 192.168.252.0/24")
	r.click("取消接入")
	r.sent("drop 192.168.252.0/24")
	r.click("接入 172.16.8.0/24")
	r.idle()
	r.click("确认接入")
	r.sent("accept 172.16.8.0/24")
	r.click("共享 192.168.56.0/24")
	r.idle()
	r.click("确认共享")
	r.sent("share 192.168.56.0/24")
	r.b.check = PeerCheck{TunnelMS: 12, PingOK: true}
	r.click("测试连接")
	r.sent("check 10.88.0.2")
	if !strings.Contains(r.s.notice, "隧道正常（12 ms），系统 Ping 正常") || r.s.failed {
		t.Fatal(r.s.notice)
	}
	r.click("复制 10.88.0.2")
	if r.v.Clipboard() != "10.88.0.2" {
		t.Fatal(r.v.Clipboard())
	}
	r.click("连接详情")
	if !r.v.HasText("hub.example.com:16004") {
		t.Fatal(r.v.Texts())
	}
	r.click("断开")
	r.idle()
	r.click("断开网络")
	r.sent("disconnect")
}

func TestNativeDualStates(t *testing.T) {
	for phase, want := range map[string]string{"connecting": "正在连接 Hub", "waiting": "等待另一台电脑加入", "verifying": "正在建立加密隧道", "retry": "连接中断，正在重连", "denied": "邀请码已失效"} {
		st := dualFixture()
		st.Phase, st.PeerReady, st.PeerName = phase, false, ""
		r := newNativeRig(t, "overview", st, 860, 590)
		nativeShot(t, r.v, "dual-"+phase)
		if !r.v.HasText(want) || r.v.HasText("测试连接") {
			t.Errorf("%s: %v", phase, r.v.Texts())
		}
		if phase == "denied" {
			r.click("更换邀请码")
			nativeShot(t, r.v, "join")
			r.click("取消")
			r.idle()
		}
		// Withdrawing a saved grant stays possible, adding one does not.
		for label, disabled := range map[string]bool{"接入 192.168.252.0/24": false, "接入 172.16.8.0/24": true} {
			if info, ok := r.v.AccessByRole(ui.RoleSwitch, label); !ok || info.Disabled != disabled {
				t.Errorf("%s: %s present=%t disabled=%t", phase, label, ok, info.Disabled)
			}
		}
	}
}

func meshFixture() State {
	office, nas := netip.MustParsePrefix("192.168.252.0/24"), netip.MustParsePrefix("192.168.23.42/32")
	return State{Phase: "idle", Name: "家里电脑", Mesh: &MeshView{Running: true, VirtualReady: true, Name: "家里电脑", Address: "10.89.0.1", Listen: ":16007", Fingerprint: "839375b79b93e4cd3b714ad6",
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
	r = newNativeRig(t, "network", State{Phase: "idle", Candidates: dualFixture().Candidates}, 860, 590)
	nativeShot(t, r.v, "network-idle")
	r.click("去连接")
	if r.s.page != "overview" {
		t.Fatal(r.s.page)
	}
	r = newNativeRig(t, "network", dualFixture(), 1120, 740)
	nativeShot(t, r.v, "network")
}
