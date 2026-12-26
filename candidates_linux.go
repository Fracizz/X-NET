package main

import (
	"encoding/binary"
	"math"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

func (s *candidateSet) discover() {
	ifaces, _ := net.Interfaces()
	active := make(map[uint32]string)
	for _, nic := range ifaces {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		active[uint32(nic.Index)] = nic.Name
		addrs, _ := nic.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				s.add(nic.Name, p.Masked(), netip.Addr{}, math.MaxUint64)
			}
		}
	}
	// A status refresh must not launch a subprocess or send probe traffic.
	data, err := syscall.NetlinkRIB(unix.RTM_GETROUTE, unix.AF_INET)
	if err != nil {
		return
	}
	msgs, err := syscall.ParseNetlinkMessage(data)
	if err != nil {
		return
	}
	for _, msg := range msgs {
		s.addLinuxRoute(msg, active)
	}
}

func (s *candidateSet) addLinuxRoute(msg syscall.NetlinkMessage, active map[uint32]string) {
	if msg.Header.Type != unix.RTM_NEWROUTE || len(msg.Data) < unix.SizeofRtMsg {
		return
	}
	var route unix.RtMsg
	if _, err := binary.Decode(msg.Data, binary.NativeEndian, &route); err != nil ||
		route.Family != unix.AF_INET || route.Type != unix.RTN_UNICAST || route.Dst_len == 0 {
		return
	}
	attrs, err := syscall.ParseNetlinkRouteAttr(&msg)
	if err != nil {
		return
	}
	table := uint32(route.Table)
	var ip, via netip.Addr
	var index, metric uint32
	for _, attr := range attrs {
		if len(attr.Value) != 4 {
			continue
		}
		switch attr.Attr.Type {
		case unix.RTA_TABLE:
			table = binary.NativeEndian.Uint32(attr.Value)
		case unix.RTA_OIF:
			index = binary.NativeEndian.Uint32(attr.Value)
		case unix.RTA_PRIORITY:
			metric = binary.NativeEndian.Uint32(attr.Value)
		case unix.RTA_DST:
			ip = netip.AddrFrom4([4]byte(attr.Value))
		case unix.RTA_GATEWAY:
			via = netip.AddrFrom4([4]byte(attr.Value))
		}
	}
	// Policy-only routes may depend on selectors the forwarding process
	// does not match. They can still be entered manually and verified.
	if table == unix.RT_TABLE_MAIN {
		s.add(active[index], netip.PrefixFrom(ip, int(route.Dst_len)), via, uint64(metric))
	}
}
