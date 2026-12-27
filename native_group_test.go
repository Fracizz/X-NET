package main

import (
	"context"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		code := h.AdminCode()
		if page == "mesh" {
			code = relay.GroupPrefix + code[5:]
		}
		r.v.SetClipboard(code)
		r.v.Frame()
		r.idle()
		if page == "overview" {
			nativeShot(t, r.v, "group-join")
			for _, prefix := range []string{"xn1.", "qn1."} {
				r.v.SetClipboard(prefix + code[5:])
				r.click("粘贴并加入")
				r.idle()
				if !r.v.HasText("索取多设备邀请码") || r.v.HasText("输入邀请码") {
					t.Fatal(r.v.Texts())
				}
			}
			r.v.SetClipboard("xnh1." + code[5:])
			r.click("粘贴并加入")
			r.idle()
			if !r.v.HasText("永久组网码已停用") {
				t.Fatal(r.v.Texts())
			}
			r.v.SetClipboard(code)
			r.click("粘贴并加入")
		} else {
			r.click("组网邀请码或管理码")
			r.v.Type("xnh1.")
			r.idle()
			r.v.Key(ui.Cmd, ui.KeyA)
			r.v.Key(ui.Cmd, ui.KeyV)
		}
		if !r.s.busy {
			t.Fatal("valid paste did not auto-join")
		}
		r.sent("mesh join " + code)
		if r.s.groupInput != "" || r.s.modal != nil || r.s.page != "overview" || r.v.HasText(code) {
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
	r.s.hub = &relay.Management{GroupEnabled: true, TimedEnrollment: true, GroupAdmin: true, LastSeen: map[string]int64{"10.89.0.1": 1800000000}, Host: "hub.example.com:16004", Overlay: "10.88.0.0/30", Members: []relay.Member{{Name: "家里主机", Address: netip.MustParseAddr("10.89.0.1")}}, Slots: [2]relay.SlotStatus{{Slot: "A", Address: "10.88.0.1"}, {Slot: "B", Address: "10.88.0.2"}}}
	r.click("Hub 管理")
	nativeShot(t, r.v, "group-admin")
	if !r.v.HasText("已加入 1 / 17 台设备") || !r.v.HasText("hub.example.com:16004") || r.v.HasText("设备 A") || r.v.HasText("设备 B") || r.v.HasText("10.88.0.0/30") {
		t.Fatal(r.v.Texts())
	}
	r.s.hub.Members[0].Admin = true
	r.v.Frame()
	r.click("取消管理员")
	r.idle()
	r.click("撤销管理权限")
	r.sent("hub " + r.s.hub.Members[0].DemoteAction())
	if !r.v.HasText("最后在线") || !r.v.HasText("邀请设备") || !r.v.HasText("家里主机") {
		t.Fatal(r.v.Texts())
	}
}

func (b *recordingBackend) HubAction(_ context.Context, action string) (relay.Management, error) {
	b.calls <- "hub " + action
	m := relay.Management{Slots: [2]relay.SlotStatus{{Slot: "A"}, {Slot: "B"}}, GroupEnabled: true, TimedEnrollment: true, GroupAdmin: true, Members: []relay.Member{{Name: "家里主机", Address: netip.MustParseAddr("10.89.0.1")}}}
	return m, nil
}

func (b *recordingBackend) HubDevice(ctx context.Context, action string) (relay.Management, error) {
	b.calls <- "device " + action
	return relay.Management{Host: "hub.example.com:16004", Slots: [2]relay.SlotStatus{{Slot: "A"}, {Slot: "B"}}, TimedEnrollment: true, GroupEnabled: true, Invitations: []relay.Invitation{{ID: "1234567890abcdef", Remaining: 1, Expires: time.Now().Unix() + 300}}, Invite: "xni1.test"}, nil
}

func TestNativeDeviceInvite(t *testing.T) {
	st := meshFixture()
	m := st.Mesh
	m.Managed = true
	m.Relays = []MeshRelayView{{Host: "hub.example.com:16004", Online: true}}
	r := newNativeRig(t, "overview", st, 860, 590)
	if r.v.HasText("邀请设备") {
		t.Fatal("member allowed to invite")
	}
	m.Admin = true
	r.v.Frame()
	r.click("邀请设备")
	nativeShot(t, r.v, "invite-settings")
	if !r.v.HasText("5 分钟") || !r.v.HasText("长期保留") {
		t.Fatal(r.v.Texts())
	}
	r.click("生成邀请码")
	r.sent("device issue-5-1")
	if r.s.hub.Invite != "" || r.s.modal == nil || r.s.modal.secret != "xni1.test" {
		t.Fatal("missing or cached invitation")
	}
	nativeShot(t, r.v, "invite-code")
	r.click("复制")
	if r.v.Clipboard() != "xni1.test" {
		t.Fatal("copy failed")
	}
	r.click("Hub 管理")
	nativeShot(t, r.v, "invite-revoke")
	r.click("重新生成")
	r.click("30 分钟")
	field, ok := r.v.AccessByRole(ui.RoleTextField, "允许加入的设备数")
	if !ok {
		t.Fatal("missing uses field")
	}
	rect := field.Bounds
	r.v.ClickAt(rect.X+rect.W/2, rect.Y+rect.H/2)
	r.v.Key(ui.Cmd, ui.KeyA)
	r.v.Type("2")
	r.click("生成邀请码")
	r.sent("device issue-30-2-1234567890abcdef")
	r.click("关闭")
	r.click("撤销")
	r.click("撤销邀请")
	r.sent("device revoke-1234567890abcdef")
}
