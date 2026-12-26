package main

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
)

// Only the accepting endpoint knows the aliases. WireGuard and the peer
// continue to authenticate the original addresses, including return traffic.
type Mapping struct{ Remote, Local Prefix }

func localRoutes(remote []Prefix, mappings []Mapping) []Prefix {
	out := slices.Clone(remote)
	for i, p := range remote {
		for _, m := range mappings {
			if m.Remote == p {
				out[i] = m.Local
				break
			}
		}
	}
	return out
}

func (c runConfig) checkGrants() error {
	if err := check(c.accepted, c.invite.Overlay); err != nil {
		return err
	}
	seen := make(map[Prefix]bool)
	for _, m := range c.mappings {
		if !slices.Contains(c.accepted, m.Remote) || seen[m.Remote] || m.Remote.Bits() != m.Local.Bits() || m.Remote == m.Local {
			return errors.New("映射须对应唯一的已接入网段，前缀长度相同且地址不同")
		}
		seen[m.Remote] = true
	}
	return check(append(slices.Clone(c.shared), localRoutes(c.accepted, c.mappings)...), c.invite.Overlay)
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

// Suggestions do not install routes. The adapter checks the full OS route
// table again after the user confirms the alias.
func suggestions(s State, overlay Prefix) map[string]string {
	var out map[string]string
	busy := append(localRoutes(s.Accepted, s.Mappings), s.Shared...)
	busy = append(busy, overlay)
	for _, c := range s.Candidates {
		busy = append(busy, c.CIDR)
	}
	occupied := func(p Prefix) bool { return slices.ContainsFunc(busy, func(b Prefix) bool { return b.Overlaps(p) }) }
	for _, remote := range s.Offered {
		if !occupied(remote) || slices.Contains(s.Accepted, remote) {
			continue
		}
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
			if !valid(alias, overlay) || occupied(alias) || slices.ContainsFunc(s.Offered, func(p Prefix) bool { return p.Overlaps(alias) }) {
				continue
			}
			if out == nil {
				out = make(map[string]string)
			}
			out[remote.String()] = alias.String()
			busy = append(busy, alias)
			break
		}
	}
	return out
}
