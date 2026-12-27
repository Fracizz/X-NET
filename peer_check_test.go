package main

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestManualTestRequiresFreshReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ip = "10.89.0.2"
		c := &tunnelCheck{ctx: t.Context()}
		var old int64
		c.send = func(id int64) {
			old = id
			if id >= 0 {
				t.Fatal("manual request overlaps heartbeat timestamps")
			}
			if _, err := c.run(ip, false); err == nil {
				t.Fatal("accepted a competing test")
			}
			time.Sleep(46 * time.Millisecond)
			c.receive(id)
			c.receive(id)
		}
		r, err := c.run(ip, false)
		if err != nil || r.TunnelMS != 46 || r.PingOK || r.PingError == "" {
			t.Fatal(r, err)
		}
		c.send = func(id int64) {
			c.receive(old)
			c.receive(-id)
		}
		if r, err = c.run(ip, false); err != nil || r.TunnelMS != 0 {
			t.Fatal("stale or background reply was accepted", r, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		c.ctx = ctx
		c.send = func(id int64) { cancel() }
		if _, err = c.run(ip, false); err == nil || c.pending.Load() != nil {
			t.Fatal("cancelled link produced a result or left a pending request")
		}
	})
}

func TestNativeMeshConnectionResults(t *testing.T) {
	st := meshFixture()
	m := st.Mesh
	m.Managed, m.Admin, m.AutoStart = true, true, true
	m.Name = "COM-XF"
	m.Relays = []MeshRelayView{{Host: "hub.example.com:16004", Online: true}}
	m.Peers = m.Peers[:1]
	p := &m.Peers[0]
	p.Name, p.Path, p.LatencyMS, p.Offered = "MINI-PC", "relay", 99, nil
	r := newNativeRig(t, "overview", st, 1120, 720)
	for _, tc := range []struct {
		result PeerCheck
		text   string
		failed bool
		shot   string
	}{
		{PeerCheck{TunnelMS: 46}, "X-Net 隧道正常（46 ms），系统 Ping 无回应", false, "check-icmp"},
		{PeerCheck{PingOK: true}, "X-Net 隧道无回应，系统 Ping 正常", false, ""},
		{PeerCheck{}, "X-Net 隧道无回应，系统 Ping 无回应", true, ""},
		{PeerCheck{TunnelMS: 15, PingError: "本机虚拟网卡未就绪"}, "系统 Ping 未完成（本机虚拟网卡未就绪）", false, ""},
		{PeerCheck{TunnelMS: 23, PingOK: true}, "X-Net 隧道正常（23 ms），系统 Ping 正常", false, "check-ok"},
	} {
		r.b.check = tc.result
		r.click("测试连接")
		r.sent("check " + p.Address + " " + p.Fingerprint)
		if r.s.failed != tc.failed || !strings.Contains(r.s.notice, tc.text) || !strings.Contains(r.s.notice, p.Address) {
			t.Fatal(r.s.notice, r.s.failed)
		}
		if tc.shot != "" {
			nativeShot(t, r.v, tc.shot)
		}
	}
}
