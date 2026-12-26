package main

import (
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"x-net/internal/relay"
)

func TestNativeGroupJoin(t *testing.T) {
	h, err := relay.Load(filepath.Join(t.TempDir(), "hub.json"), "127.0.0.1:16004")
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{"overview", "mesh"} {
		r := newNativeRig(t, page, State{Phase: "idle", Name: computerName()}, 860, 590)
		r.v.SetClipboard(h.GroupCode())
		r.v.Frame()
		r.idle()
		if page == "overview" {
			nativeShot(t, r.v, "group-join")
			r.v.SetClipboard(h.AdminCode())
			r.click("粘贴并加入")
			r.idle()
			if !r.v.HasText("这是管理码") {
				t.Fatal(r.v.Texts())
			}
			r.v.SetClipboard(h.GroupCode())
			r.click("粘贴并加入")
		} else {
			r.click("Hub 组网码")
			r.v.Type("xnh1.")
			r.idle()
			r.v.Key(ui.Cmd, ui.KeyA)
			r.v.Key(ui.Cmd, ui.KeyV)
		}
		if !r.s.busy {
			t.Fatal("valid paste did not auto-join")
		}
		r.sent("mesh join " + h.GroupCode())
		if r.s.groupInput != "" || r.s.modal != nil || r.s.page != "overview" || r.v.HasText(h.GroupCode()) {
			t.Fatal("credential retained")
		}
		r.idle()
	}
}

func TestNativeGroupMembers(t *testing.T) {
	st := meshFixture()
	m := st.Mesh
	m.Managed, m.AutoStart = true, true
	m.Relays = []MeshRelayView{{Host: "hub.example.com:16004", Online: true}}
	r := newNativeRig(t, "overview", st, 860, 590)
	nativeShot(t, r.v, "group-members")
	if r.v.HasText("我的设备卡") || r.v.HasText("添加设备") || !r.v.HasText("Hub 已连接") {
		t.Fatal(r.v.Texts())
	}
	r.click("重命名")
	r.v.Key(ui.Cmd, ui.KeyA)
	r.v.Type("家里主机")
	nativeShot(t, r.v, "group-rename")
	r.click("保存名称")
	if !r.s.busy {
		t.Fatal("rename not sent")
	}
	r.sent("mesh rename 家里主机")
	r.click("公司电脑 的更多操作")
	if strings.Contains(strings.Join(r.v.Menu(), " "), "移除设备") {
		t.Fatal("managed peers cannot be manually removed")
	}
	m.Running, m.VirtualReady = false, false
	m.Relays[0].Online = false
	r = newNativeRig(t, "overview", st, 860, 590)
	r.click("启动网络")
	r.sent("mesh up")
	r.s.hub = &relay.Management{GroupEnabled: true, Host: "hub.example.com:16004", Overlay: "10.88.0.0/30", Members: []relay.Member{{Name: "家里主机", Address: netip.MustParseAddr("10.89.0.1")}}, Slots: [2]relay.SlotStatus{{Slot: "A", Address: "10.88.0.1"}, {Slot: "B", Address: "10.88.0.2"}}}
	r.click("Hub 管理")
	nativeShot(t, r.v, "group-admin")
	if !r.v.HasText("查看组网码") || !r.v.HasText("家里主机") {
		t.Fatal(r.v.Texts())
	}
}
