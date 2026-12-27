package main

import (
	"context"
	"encoding/json"
	"github.com/egoist/mygo/ui"
	"io"
	"os"
	"strings"
	"testing"
	"time"
	"x-net/internal/agent"
	"x-net/internal/control"
	"x-net/internal/relay"
)

// Isolated Linux integration tests use the same control socket as the CLI,
// and a private Hub session. No desktop settings or Windows services are modified.
type livePanel struct {
	desktopBackend
	manager hubManager
}

func (b *livePanel) call(v any, args ...string) error {
	data, err := control.Call(os.Getenv("XNET_HOME"), args)
	if err != nil || v == nil {
		return err
	}
	return json.Unmarshal(data, v)
}
func (b *livePanel) Status() (v State) {
	if err := b.call(&v, "status"); err != nil {
		v.Problem = err.Error()
	}
	return
}
func (b *livePanel) Apply(args []string) error { return b.call(nil, args...) }
func (b *livePanel) Mesh(args []string) (v MeshView, err error) {
	err = b.call(&v, append([]string{"mesh"}, args...)...)
	return
}
func (b *livePanel) CheckPeer(address string, fingerprint ...string) (v PeerCheck, err error) {
	err = b.call(&v, append([]string{"check", address}, fingerprint...)...)
	return
}
func (b *livePanel) Probe(host, port string, scope ...string) (v ProbeResult, err error) {
	err = b.call(&v, append([]string{"probe", host, port}, scope...)...)
	return
}
func (b *livePanel) Peers() ([]agent.Peer, error)          { return agent.Peers() }
func (b *livePanel) Preferences() Preferences              { return Preferences{} }
func (b *livePanel) ServiceStatus() (ServiceStatus, error) { return ServiceStatus{}, nil }
func (b *livePanel) HubLogin(ctx context.Context, code string, remember bool) (relay.Management, error) {
	return b.manager.login(ctx, code, remember)
}
func (b *livePanel) HubAction(ctx context.Context, act string) (relay.Management, error) {
	return b.manager.manage(ctx, act)
}
func (b *livePanel) HubLogout() error { return b.manager.logout() }

func TestLiveNative(t *testing.T) {
	mode := os.Getenv("XNET_NATIVE_MODE")
	if mode == "" || os.Getenv("XNET_HOME") == "" {
		t.Skip("run from isolated network tests")
	}
	b := new(livePanel)
	s := newDesktopUI(t.Context(), b)
	events := make(chan func(), 8)
	s.post = func(fn func()) { events <- fn }
	s.install(s.read())
	v := ui.NewTester(s.view, 1120, 740)
	wait := func() {
		t.Helper()
		for s.busy {
			select {
			case fn := <-events:
				fn()
				v.Frame()
			case <-time.After(14 * time.Second):
				t.Fatal("action timed out")
			}
		}
		if s.modal != nil && s.modal.problem != "" {
			t.Fatal(s.modal.problem)
		}
	}
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
		wait()
	}
	switch mode {
	case "ai-issue":
		click("AI 调度")
		click("生成配对码")
		click("授权并生成")
		click("复制配对码")
		if !strings.HasPrefix(v.Clipboard(), "xai1:") || s.modal == nil || !s.modal.copied || v.HasText(v.Clipboard()) {
			t.Fatal("expected private code and visible identity check")
		}
		if err := os.WriteFile(os.Getenv("XNET_PAIR_FILE"), []byte(v.Clipboard()), 0600); err != nil {
			t.Fatal(err)
		}
		click("关闭")
	case "ai-start":
		click("AI 调度")
		click("管理授权")
		click("启动本机服务")
		click("确认启动")
		if s.failed {
			t.Fatal(s.notice)
		}
	case "ai-connect":
		click("AI 调度")
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			t.Fatal(err)
		}
		v.SetClipboard(string(data))
		click("粘贴配对码")
		if s.modal == nil || s.loaded {
			t.Fatal("expected confirmation before pairing")
		}
		click("确认连接")
		if !s.loaded || len(s.peers) != 1 || s.peers[0].OS != "linux" {
			t.Fatal("pairing not visible")
		}
		click("验证连接")
		if s.failed || !strings.Contains(s.notice, "授权有效") {
			t.Fatal("connection verification failed")
		}
		click("查看命令")
		if !v.HasText(".\\x-net.exe ai --json exec " + s.peers[0].Name + " \"hostname\"") {
			t.Fatal("wrong alias")
		}
	case "ai-revoke":
		click("AI 调度")
		click("管理授权")
		click("撤销")
		click("确认撤销")
		if len(s.grants) != 0 {
			t.Fatal("grant still present")
		}
	case "device-invite":
		click("添加设备")
		if s.modal == nil || !strings.HasPrefix(s.modal.secret, relay.GroupPrefix) || s.fleet == nil || len(s.fleet.Invitations) != 1 || s.fleet.Invite != "" {
			t.Fatal("device invitation missing")
		}
		v.Frame()
		if !strings.HasPrefix(v.Clipboard(), relay.GroupPrefix) {
			t.Fatal("clipboard missing invite")
		}
		click("关闭")
		v.Scroll(600, 350, 0, 2000)
		nativeShot(t, v, "live-invitations")
		click("撤销")
		click("撤销邀请")
		if len(s.fleet.Invitations) != 0 {
			t.Fatal("live revocation failed")
		}
	case "group":
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			t.Fatal(err)
		}
		v.SetClipboard(strings.TrimSpace(string(data)))
		click("粘贴并加入")
		if s.state.Mesh == nil || !s.state.Mesh.Managed || !s.state.Mesh.Running || s.state.Mesh.Name != computerName() || s.groupInput != "" {
			t.Fatal("Hub auto-join failed", s.notice)
		}
	case "rename":
		click("重命名")
		v.Key(ui.Cmd, ui.KeyA)
		v.Type("办公室")
		click("保存名称")
		if s.state.Mesh.Name != "办公室" {
			t.Fatal("name not updated", s.notice)
		}
		nativeShot(t, v, "live-group")
	case "mesh":
		click("设置")
		click("高级选项")
		v.Scroll(600, 350, 0, 1000)
		click("打开手动组网")
		if !v.HasText("2 台在线，共 2 台") {
			t.Fatal("missing live peers")
		}
		nativeShot(t, v, "live-mesh")
		click("我的设备卡")
		if s.modal == nil || !strings.HasPrefix(s.modal.secret, "xnp1.") {
			t.Fatal("missing device card")
		}
		click("关闭")
		click("添加设备")
		data, _ := io.ReadAll(os.Stdin)
		v.Type(strings.TrimSpace(string(data)))
		click("核对设备")
		if s.modal == nil || !strings.Contains(s.modal.description, "10.89.0.2") {
			t.Fatal("wrong peer")
		}
		click("取消")
	case "live":
		click("测试连接")
		if !strings.Contains(s.notice, "X-Net 隧道正常") || !strings.Contains(s.notice, "系统 Ping 正常") {
			t.Fatal(s.notice)
		}
		nativeShot(t, v, "live-overview")
		click("AI 调度")
		click("读取已配对设备")
		if !v.HasText("office") {
			t.Fatal("missing paired peer")
		}
		click("设置")
		click("高级选项")
		v.Scroll(600, 350, 0, 1000)
		click("打开 Hub 管理")
		click("输入管理码")
		click("仅本次")
		click("Hub 管理码")
		data, _ := io.ReadAll(os.Stdin)
		v.Type(strings.TrimSpace(string(data)))
		click("连接")
		if s.hub == nil || s.hub.Host != "198.18.0.1:16004" {
			t.Fatal("expected isolated hub")
		}
		nativeShot(t, v, "live-hub")
		if v.HasText("设备 A") || v.HasText("设备 B") {
			t.Fatal("dual slots leaked into multi-device management")
		}
		click("管理选项")
		if err := v.ChooseMenuItem("旧版双端管理"); err != nil {
			t.Fatal(err)
		}
		v.Frame()
		click("查看邀请码")
		if s.modal == nil || !strings.HasPrefix(s.modal.secret, "xn1.") {
			t.Fatal("invite missing")
		}
		click("关闭")
		// Click the reset control for the second card at the mirrored position.
		rect, ok := v.Find("重置邀请码")
		if !ok {
			t.Fatal("reset missing")
		}
		if rect.X < 630 {
			rect.X += 440
		}
		v.ClickAt(rect.X+rect.W/2, rect.Y+rect.H/2)
		if s.modal == nil || !strings.Contains(s.modal.heading, "设备 B") {
			t.Fatal("expected B confirmation")
		}
		click("重置并断开")
		click("关闭")
		click("退出管理")
		if s.hub != nil {
			t.Fatal("session not cleared")
		}
	case "office", "mapped":
		click("共享网段")
		nativeShot(t, v, "live-"+mode)
		if mode == "mapped" {
			click("接入 " + s.state.Offered[0].String())
			if s.modal == nil || s.modal.fields[0].Value != "10.201.252.0/24" {
				t.Fatal("wrong mapping suggestion")
			}
			click("确认接入")
			deadline := time.Now().Add(20 * time.Second)
			for len(s.state.Active) == 0 && time.Now().Before(deadline) {
				time.Sleep(150 * time.Millisecond)
				s.install(s.read())
			}
			if len(s.state.Active) == 0 {
				t.Fatal("mapping not active")
			}
			s.serviceProbe(s.state.Active[0], false)
			s.modal.fields[0].Value = "10.201.252.17"
			s.modal.fields[1].Value = "37221"
			v.Frame()
			click("验证连接")
			if !strings.Contains(s.notice, "连接成功") {
				t.Fatal(s.notice)
			}
			nativeShot(t, v, "mapped-verified")
		}
	default:
		t.Fatal("unknown scenario")
	}
}

func (b *livePanel) HubDevice(ctx context.Context, action string) (v relay.Management, err error) {
	err = b.call(&v, "mesh", "manage", action)
	return
}
