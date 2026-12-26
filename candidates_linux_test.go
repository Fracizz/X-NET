package main

import (
	"encoding/binary"
	"net/netip"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCandidateNetlink(t *testing.T) {
	s := candidateSet{overlay: defaultOverlay, best: make(map[Prefix]candidateRoute)}
	interfaces := map[uint32]string{4: "eth0", 9: "X-Net"}
	add := func(typ uint8, table, index uint32) {
		row := unix.RtMsg{Family: unix.AF_INET, Type: typ, Table: unix.RT_TABLE_MAIN, Dst_len: 24}
		buf, err := binary.Append(nil, binary.NativeEndian, row)
		if err != nil {
			t.Fatal(err)
		}
		addAttr := func(kind uint16, data []byte) {
			buf = binary.NativeEndian.AppendUint16(buf, 8)
			buf = binary.NativeEndian.AppendUint16(buf, kind)
			buf = append(buf, data...)
		}
		addAttr(unix.RTA_DST, []byte{192, 168, 252, 0})
		addAttr(unix.RTA_OIF, binary.NativeEndian.AppendUint32(nil, index))
		addAttr(unix.RTA_TABLE, binary.NativeEndian.AppendUint32(nil, table))
		addAttr(unix.RTA_GATEWAY, []byte{192, 168, 10, 1})
		s.addLinuxRoute(syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: unix.RTM_NEWROUTE}, Data: buf}, interfaces)
	}
	add(unix.RTN_BLACKHOLE, unix.RT_TABLE_MAIN, 4)
	add(unix.RTN_UNICAST, 300, 4)
	add(unix.RTN_UNICAST, unix.RT_TABLE_MAIN, 9)
	add(unix.RTN_UNICAST, unix.RT_TABLE_MAIN, 3)
	if len(s.best) != 0 {
		t.Fatal("invalid route included")
	}
	add(unix.RTN_UNICAST, unix.RT_TABLE_MAIN, 4)
	if got := s.list(); len(got) != 1 || got[0] != (Candidate{netip.MustParsePrefix("192.168.252.0/24"), "eth0", "192.168.10.1"}) {
		t.Fatalf("route not decoded: %+v", got)
	}
}
