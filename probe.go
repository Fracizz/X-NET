package main

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"time"
)

type ProbeResult struct {
	Target, Path, Problem string
	Reachable             bool
	ElapsedMS             int64
}

func (d *Desk) testService(args []string) (ProbeResult, error) {
	return testService(args, d.Status(), nil)
}
func testMeshService(m MeshView, args []string) (ProbeResult, error) {
	return testService(args, State{}, &m)
}
func testService(args []string, s State, m *MeshView) (ProbeResult, error) {
	var r ProbeResult
	if len(args) != 3 && !(m != nil && len(args) == 6) {
		return r, errors.New("用法：x-net probe IPv4 TCP端口")
	}
	ip, e := netip.ParseAddr(args[1])
	port, err := strconv.ParseUint(args[2], 10, 16)
	if e != nil || !ip.Is4() || !ip.IsPrivate() || err != nil || port == 0 {
		return r, errors.New("请指定单个私网 IPv4 地址与 1–65535 的 TCP 端口")
	}
	if m != nil {
		s.Address = m.Address
		if m.VirtualReady {
			s.VirtualReady = true
			s.Phase = "online"
		}
		for _, peer := range m.Peers {
			if len(args) == 6 && peer.Fingerprint != args[3] {
				continue
			}
			if len(args) == 3 || args[4] == "local" {
				s.Shared = append(s.Shared, peer.Shared...)
			}
			if peer.Online && (len(args) == 3 || args[4] == "tunnel") {
				s.Active = append(s.Active, peer.Active...)
			}
		}
		if len(args) == 6 {
			prefix, e := netip.ParsePrefix(args[5])
			if e != nil || !prefix.Contains(ip) || (!slices.Contains(s.Active, prefix) && !slices.Contains(s.Shared, prefix)) {
				return r, errors.New("目标不在所选网段内，或设备授权已变化")
			}
		}
	}
	contains := func(p Prefix) bool { return p.Contains(ip) }
	dialer := net.Dialer{Timeout: 4 * time.Second}
	switch {
	case s.Phase == "online" && s.VirtualReady && slices.ContainsFunc(localRoutes(s.Active, s.Mappings), contains):
		r.Path = "tunnel"
		dialer.LocalAddr = &net.TCPAddr{IP: net.ParseIP(s.Address)}
	case slices.ContainsFunc(s.Shared, contains):
		r.Path = "local"
	default:
		return r, errors.New("仅可验证本机已共享或远端已接入范围内的单个服务")
	}
	r.Target = netip.AddrPortFrom(ip, uint16(port)).String()
	start := time.Now()
	conn, err := dialer.Dial("tcp4", r.Target)
	r.ElapsedMS = max(1, time.Since(start).Milliseconds())
	if err != nil {
		r.Problem = "TCP 连接失败，请核对目标服务、端口及路由"
		if n, ok := err.(net.Error); ok && n.Timeout() {
			r.Problem = "TCP 连接超时"
		}
		return r, nil
	}
	conn.Close()
	r.Reachable = true
	return r, nil
}
