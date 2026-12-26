package main

import (
	"context"
	"github.com/egoist/mygo/ui"
	"image/png"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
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
	click("加入网络")
	nativeShot(t, v, "join")
	click("取消")
	click("多设备组网")
	click("创建身份")
	nativeShot(t, v, "init")
	click("取消")
	mk := func(name, ip, route, path string) MeshPeerView {
		a := []Prefix{netip.MustParsePrefix(route)}
		return MeshPeerView{Name: name, Address: ip, Path: path, Online: true, Active: a, Offered: a, Accepted: a, Fingerprint: "26ff80b9e9bc51f26a66e912"}
	}
	s.state.Mesh = &MeshView{Running: true, VirtualReady: true, Name: "家里电脑", Address: "10.89.0.1", Listen: ":16007", Fingerprint: "839375b79b93e4cd3b714ad6", Endpoints: []string{"192.168.23.25:16007"}, Relays: []MeshRelayView{{Host: "relay.example.com:16006", Online: true}}, Peers: []MeshPeerView{mk("公司电脑", "10.89.0.2", "192.168.252.17/32", "direct"), mk("NAS 网关", "10.89.0.3", "192.168.23.42/32", "relay")}}
	v.Frame()
	nativeShot(t, v, "mesh")
	click("添加设备")
	click("取消")
	click("AI 调度")
	nativeShot(t, v, "ai")
	click("Hub 管理")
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
