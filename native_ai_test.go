package main

import (
	"strings"
	"testing"
)

func TestNativeAIPairing(t *testing.T) {
	st := State{Mesh: &MeshView{Running: true, VirtualReady: true, Name: "家里电脑", Address: "10.89.0.2", Peers: []MeshPeerView{
		{Name: "COM-XF", Address: "10.89.0.1", Fingerprint: "mesh-a", Online: true},
		{Name: "离线设备", Address: "10.89.0.3"},
	}}}
	r := newNativeRig(t, "ai", st, 860, 590)
	nativeShot(t, r.v, "ai-compact")
	if !r.v.HasText("COM-XF") || r.v.HasText("离线设备") || r.v.HasText("查看组网状态") {
		t.Fatal(r.v.Texts())
	}
	r.click("终端命令")
	if !r.v.HasText("查看组网状态") {
		t.Fatal(r.v.Texts())
	}
	r.click("终端命令")
	code := "xai1:10.89.0.1:47821:" + strings.Repeat("abcdef", 10) + "abcd:" + strings.Repeat("5a", 24)
	for _, bad := range []string{"xni1.test", strings.Replace(code, ".1:", ".3:", 1), strings.Replace(code, ".1:", ".2:", 1)} {
		r.v.SetClipboard(bad)
		r.click("粘贴配对码")
		if !r.s.failed || r.s.modal != nil || strings.Contains(r.s.notice, bad) {
			t.Fatal("invalid, offline or local code accepted")
		}
	}
	r.v.SetClipboard(code)
	r.click("粘贴配对码")
	r.idle()
	if m := r.s.modal; m == nil || m.fields[0].Value != "COM-XF" || !strings.Contains(m.description, "ABCD EFAB CDEF") || strings.Contains(strings.Join(r.v.Texts(), " "), strings.Repeat("5a", 24)) {
		t.Fatal("incorrect device preview")
	}
	nativeShot(t, r.v, "ai-confirm")
	r.click("取消")
	r.click("生成配对码")
	r.idle()
	nativeShot(t, r.v, "ai-authorize")
	r.click("取消")
	r.idle()
}

func TestNativeAIDualAndOffline(t *testing.T) {
	st := dualFixture()
	r := newNativeRig(t, "ai", st, 1120, 740)
	r.v.SetClipboard("xai1:10.88.0.2:47821:" + strings.Repeat("7b", 32) + ":" + strings.Repeat("5a", 24))
	r.click("粘贴配对码")
	r.idle()
	if r.s.modal == nil || r.s.modal.fields[0].Value != "xnet-10-88-0-2" {
		t.Fatal("missing alias for non-ASCII name")
	}
	r.click("取消")
	st.PeerReady = false
	r.s.state = st
	r.v.Frame()
	if r.v.HasText("粘贴配对码") || r.v.HasText("生成配对码") || !r.v.HasText("查看组网") {
		t.Fatal(r.v.Texts())
	}
	r.click("查看组网")
	if r.s.page != "overview" {
		t.Fatal("no route to network overview")
	}
}
