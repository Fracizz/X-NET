package main

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
)

// Only the accepting endpoint knows the aliases. WireGuard and the peer
// continue to authenticate the original addresses, including return traffic.
type Mapping struct{ Remote, Local Prefix }

func localRoute(remote Prefix, mappings []Mapping) Prefix {
	for _, m := range mappings {
		if m.Remote == remote {
			return m.Local
		}
	}
	return remote
}

func localRoutes(remote []Prefix, mappings []Mapping) []Prefix {
	out := slices.Clone(remote)
	for i, p := range remote {
		out[i] = localRoute(p, mappings)
	}
	return out
}

func checkMappings(mappings []Mapping) error {
	seen := make(map[Prefix]bool)
	for _, m := range mappings {
		if seen[m.Remote] || !valid(m.Remote, meshOverlay) || !valid(m.Local, meshOverlay) || m.Remote.Bits() != m.Local.Bits() || m.Remote == m.Local {
			return fmt.Errorf("映射网段须为前缀长度相同的其他私网网段，并避开 %v", meshOverlay)
		}
		seen[m.Remote] = true
	}
	return nil
}

// Adjust an IPv4 or transport checksum for both changed words (RFC 1624).
func adjust(field []byte, old, new uint32) {
	sum := uint32(^binary.BigEndian.Uint16(field)) + (^old >> 16) + (^old & 65535) + (new >> 16) + (new & 65535)
	for sum > 65535 {
		sum = sum>>16 + sum&65535
	}
	binary.BigEndian.PutUint16(field, ^uint16(sum))
}

func translate(packet []byte, mappings []Mapping, inbound bool) []byte {
	if len(mappings) == 0 || len(packet) < 20 || packet[0]>>4 != 4 {
		return packet
	}
	off := 16
	if inbound {
		off = 12
	}
	addr := netip.AddrFrom4([4]byte(packet[off:]))
	for _, m := range mappings {
		from, to := m.Local, m.Remote
		if inbound {
			from, to = to, from
		}
		if !from.Contains(addr) {
			continue
		}
		h := 4 * int(packet[0]&15)
		if h < 20 || len(packet) < h {
			return nil
		}
		old := binary.BigEndian.Uint32(packet[off:])
		base := to.Addr().As4()
		next := binary.BigEndian.Uint32(base[:]) | old&(^uint32(0)>>from.Bits())
		b := slices.Clone(packet)
		binary.BigEndian.PutUint32(b[off:], next)
		adjust(b[10:], old, next)
		if binary.BigEndian.Uint16(b[6:])&0x1fff == 0 {
			switch b[9] {
			case 6:
				if len(b) < h+18 {
					return nil
				}
				adjust(b[h+16:], old, next)
			case 17:
				if len(b) < h+8 {
					return nil
				}
				if binary.BigEndian.Uint16(b[h+6:]) != 0 {
					adjust(b[h+6:], old, next)
					if binary.BigEndian.Uint16(b[h+6:]) == 0 {
						binary.BigEndian.PutUint16(b[h+6:], 65535)
					}
				}
			}
		}
		return b
	}
	return packet
}

// freeRange proposes an unused private range as large as remote. It keeps the
// last octets, so 192.168.252.17 becomes 10.201.252.17.
func freeRange(remote Prefix, busy []Prefix) (Prefix, bool) {
	a := remote.Addr().As4()
	for i := 0; i < 273; i++ {
		b := [4]byte{10, byte(201 + i), a[2], a[3]}
		if i >= 256 {
			b = [4]byte{172, byte(16 + i - 256), a[2], a[3]}
		}
		if i == 272 {
			b = [4]byte{192, 168, a[2], a[3]}
		}
		alias := netip.PrefixFrom(netip.AddrFrom4(b), remote.Bits()).Masked()
		if valid(alias, meshOverlay) && !slices.ContainsFunc(busy, alias.Overlaps) {
			return alias, true
		}
	}
	return Prefix{}, false
}
