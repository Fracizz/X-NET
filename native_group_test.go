package main

import (
	"context"
	"net/netip"
	"path/filepath"
	"slices"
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
	for _, page := range []string{"button", "field"} {
		r := newNativeRig(t, "overview", State{Phase: "idle", Name: computerName()}, 860, 590)
		code := h.AdminCode()
		if page == "field" {
			code = relay.GroupPrefix + code[5:]
		}
		r.v.SetClipboard(code)
		r.v.Frame()
		r.idle()
		if page == "button" {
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
	if r.v.HasText("我的设备卡") || r.v.HasText("添加设备") || r.v.HasText("移除") || !r.v.HasText("Hub 已连接") {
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
	r.openHub()
	nativeShot(t, r.v, "group-admin")
	if !r.v.HasText("已加入 1 / 17 台设备") || !r.v.HasText("hub.example.com:16004") || r.v.HasText("设备 A") || r.v.HasText("设备 B") || r.v.HasText("10.88.0.0/30") {
		t.Fatal(r.v.Texts())
	}
	r.s.hub.Members[0].Admin = true
	r.v.Frame()
	r.click("取消管理员")
	r.idle()
	r.confirm("取消管理员")
	r.sent("hub " + r.s.hub.Members[0].DemoteAction())
	if !r.v.HasText("最后在线") || !r.v.HasText("添加设备") || !r.v.HasText("家里主机") {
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
	if b.fleet != nil {
		return *b.fleet, nil
	}
	return relay.Management{Host: "hub.example.com:16004", Slots: [2]relay.SlotStatus{{Slot: "A"}, {Slot: "B"}}, TimedEnrollment: true, GroupEnabled: true, Promotion: true, Invitations: []relay.Invitation{{ID: "1234567890abcdef", Remaining: 1, Expires: time.Now().Unix() + 300}}, Invite: "xni1.test"}, nil
}

// openHub reaches the page that is kept away from everyday navigation.
func (r *nativeRig) openHub() {
	r.Helper()
	r.click("设置")
	if !r.s.showAdvanced {
		r.v.Scroll(600, 350, 0, 1000)
		r.click("高级选项")
	}
	r.v.Scroll(600, 350, 0, 1000)
	r.click("打开 Hub 管理")
}

// confirm presses the submit button of the open dialog, which may share its
// label with the control that opened it.
func (r *nativeRig) confirm(want string) {
	r.Helper()
	m := r.s.modal
	if m == nil || m.submit != want {
		r.Fatalf("expected dialog to confirm %q, got %+v", want, m)
	}
	m.onSubmit(nil)
}

func adminFixture() (State, *relay.Management) {
	st := meshFixture()
	m := st.Mesh
	m.Managed, m.Admin = true, true
	m.Relays = []MeshRelayView{{Host: "hub.example.com:16004", Online: true}}
	fleet := &relay.Management{Host: "hub.example.com:16004", Slots: [2]relay.SlotStatus{{Slot: "A"}, {Slot: "B"}}, GroupEnabled: true, TimedEnrollment: true, GroupAdmin: true, Promotion: true, LastSeen: map[string]int64{}}
	add := func(name, address string, key byte, admin bool) string {
		v := relay.Member{Name: name, Address: netip.MustParseAddr(address), Key: [32]byte{key}, Admin: admin}
		fleet.Members = append(fleet.Members, v)
		return meshFingerprint(v.Key)
	}
	m.Fingerprint = add(m.Name, m.Address, 1, true)
	for i := range m.Peers {
		m.Peers[i].Fingerprint = add(m.Peers[i].Name, m.Peers[i].Address, byte(i+2), i == 1)
	}
	fleet.LastSeen["10.89.0.4"] = 1800000000
	return st, fleet
}

// One tap creates and copies an invitation. The dialog then names whoever
// used it, so a leaked code cannot be spent unnoticed.
func TestNativeDeviceInvite(t *testing.T) {
	st, fleet := adminFixture()
	st.Mesh.Admin = false
	r := newNativeRig(t, "overview", st, 860, 590)
	if r.v.HasText("添加设备") {
		t.Fatal("member allowed to invite")
	}
	st.Mesh.Admin = true
	r.v.Frame()
	r.click("添加设备")
	r.sent("device issue-5-1")
	if r.s.fleet.Invite != "" || r.s.modal == nil || r.s.modal.secret != "xni1.test" || r.v.Clipboard() != "xni1.test" {
		t.Fatal("invitation not shown and copied")
	}
	r.v.Frame()
	nativeShot(t, r.v, "invite-code")
	if !r.v.HasText("等待新设备加入…") || !r.v.HasText("已复制，再次复制") || !r.s.awaitingInvite() {
		t.Fatal(r.v.Texts())
	}
	r.click("已复制，再次复制")
	if r.s.modal == nil {
		t.Fatal("copying again closed the dialog")
	}
	fleet.Members = append(fleet.Members, relay.Member{Name: "陌生电脑", Address: netip.MustParseAddr("10.89.0.5"), Key: [32]byte{9}, Invite: "1234567890abcdef"})
	r.b.fleet = fleet
	r.s.pollFleet()
	r.sent("device status")
	r.v.Frame()
	nativeShot(t, r.v, "invite-joined")
	if !r.v.HasText("陌生电脑 · 10.89.0.5 已加入") || r.v.HasText("xni1.test") || r.s.awaitingInvite() {
		t.Fatal(r.v.Texts())
	}
	r.click("不是我的设备")
	r.idle()
	r.confirm("移除设备")
	r.sent("device " + fleet.Members[4].RemoveAction())

	r.b.fleet = nil
	r.click("添加设备")
	r.sent("device issue-5-1")
	r.v.Frame()
	r.click("更多选项")
	nativeShot(t, r.v, "invite-settings")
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
	r.s.until = time.Time{} // an earlier notice covers the last row
	r.v.Scroll(600, 350, 0, 2000)
	nativeShot(t, r.v, "invite-revoke")
	r.click("撤销")
	r.click("撤销邀请")
	r.sent("device revoke-1234567890abcdef")
}

func TestNativeFleetRoles(t *testing.T) {
	st, fleet := adminFixture()
	r := newNativeRig(t, "overview", st, 1120, 740)
	r.b.fleet = fleet
	r.s.pollFleet()
	r.sent("device status")
	nativeShot(t, r.v, "fleet")
	if !r.v.HasText("最后在线 " + lastSeen(fleet, fleet.Members[3])) {
		t.Fatal(r.v.Texts())
	}
	r.click("公司电脑 的更多操作")
	if menu := r.v.Menu(); !slices.Equal(menu, []string{"查看公钥指纹", "设为管理员", "-", "移除设备"}) {
		t.Fatal(menu)
	}
	if err := r.v.ChooseMenuItem("设为管理员"); err != nil {
		t.Fatal(err)
	}
	r.v.Frame()
	r.idle()
	r.confirm("设为管理员")
	r.sent("device " + fleet.Members[1].PromoteAction())
	r.click("公司电脑 的更多操作")
	if err := r.v.ChooseMenuItem("移除设备"); err != nil {
		t.Fatal(err)
	}
	r.v.Frame()
	r.idle()
	r.confirm("移除设备")
	r.sent("device " + fleet.Members[1].RemoveAction())

	// The Hub page never offers to remove this device or its own role.
	r.s.hub, r.s.deviceHub = fleet, true
	fleet.Members = fleet.Members[:1]
	r.openHub()
	if !r.v.HasText("本机") || r.v.HasText("移除") || r.v.HasText("取消管理员") {
		t.Fatal(r.v.Texts())
	}
}

func TestNativeShareAll(t *testing.T) {
	st, _ := adminFixture()
	st.Mesh.Admin = false
	all := netip.MustParsePrefix("192.168.10.0/24")
	r := newNativeRig(t, "overview", st, 860, 590)
	share := func(everyone bool, want string) {
		t.Helper()
		r.click("共享网段")
		if r.s.modal.fields[1].Value != "仅此设备" {
			t.Fatal("sharing with every device must be an explicit choice")
		}
		r.v.Type(all.String())
		if everyone {
			r.click("全部设备（含以后加入的）")
			nativeShot(t, r.v, "share-all")
		}
		r.click("确认共享")
		r.sent(want)
	}
	share(false, "mesh share 10.89.0.2 192.168.10.0/24 "+st.Mesh.Peers[0].Fingerprint)
	share(true, "mesh share all 192.168.10.0/24")
	st.Mesh.SharedAll = []Prefix{all}
	for i := range st.Mesh.Peers {
		st.Mesh.Peers[i].Shared = []Prefix{all}
	}
	r.v.Frame()
	nativeShot(t, r.v, "shared-all")
	count := 0
	for _, text := range r.v.Texts() {
		if text == all.String() {
			count++
		}
	}
	if count != 1 {
		t.Fatal("range repeated on each device", r.v.Texts())
	}
	r.click("共享 " + all.String())
	r.idle()
	r.click("撤销共享")
	r.sent("mesh unshare all 192.168.10.0/24")
}

func TestNativeRevokedCanRejoin(t *testing.T) {
	st, _ := adminFixture()
	m := st.Mesh
	m.Running, m.VirtualReady, m.Admin, m.Revoked, m.Problem = false, false, false, true, relay.ErrDeviceRemoved.Error()
	r := newNativeRig(t, "overview", st, 860, 590)
	nativeShot(t, r.v, "revoked")
	if !r.v.HasText("粘贴并加入") || !r.v.HasText("忘记此网络") || r.v.HasText("启动网络") {
		t.Fatal(r.v.Texts())
	}
}

func TestNativeMeshService(t *testing.T) {
	st, _ := adminFixture()
	r := newNativeRig(t, "settings", st, 860, 590)
	r.v.Frame()
	if info, ok := r.v.AccessByRole(ui.RoleSwitch, "记住网段授权"); ok {
		t.Fatal("A/B settings shown without A/B network", info)
	}
	r.s.service = ServiceStatus{State: "未安装"}
	r.v.Frame()
	nativeShot(t, r.v, "service-offer")
	if info, ok := r.v.AccessByRole(ui.RoleButton, "安装服务"); !ok || info.Disabled {
		t.Fatal("service not offered to a Hub member")
	}
	r.s.service = ServiceStatus{State: "运行中", Installed: true, Running: true, Mesh: true}
	r.v.Frame()
	if !r.v.HasText("卸载服务") {
		t.Fatal(r.v.Texts())
	}
	r.click("设备")
	nativeShot(t, r.v, "service-devices")
	if !r.v.HasText("由开机服务连接") || !r.v.HasText("添加设备") || r.v.HasText("随客户端启动") {
		t.Fatal(r.v.Texts())
	}
	// An unreachable service must not look like a device without a network.
	r.s.state = State{Phase: "idle", Problem: "无法连接开机服务"}
	r.v.Frame()
	if r.v.HasText("粘贴并加入") || !r.v.HasText("无法连接开机服务") {
		t.Fatal(r.v.Texts())
	}
}
