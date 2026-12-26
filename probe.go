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
	var r ProbeResult
	if len(args) != 3 {
		return r, errors.New("用法：x-net probe IPv4 TCP端口")
	}
	ip, e := netip.ParseAddr(args[1])
	port, err := strconv.ParseUint(args[2], 10, 16)
	if e != nil || !ip.Is4() || !ip.IsPrivate() || err != nil || port == 0 {
		return r, errors.New("请指定单个私网 IPv4 地址与 1–65535 的 TCP 端口")
	}
	s := d.Status()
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
