package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Prefix = netip.Prefix

// State is what the desktop and "x-net status" see of this device.
type State struct {
	Mesh       *MeshView `json:",omitempty"`
	Name       string
	Candidates []Candidate
	Problem    string `json:",omitempty"`
	Version    string `json:",omitempty"` // set by the boot service
}

func computerName() string {
	name, _ := os.Hostname()
	if !validName(name) {
		name = "我的电脑"
	}
	return name
}
func validName(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 32 && len(s) <= 128 && strings.IndexFunc(s, unicode.IsControl) < 0
}
func valid(p, overlay Prefix) bool {
	if !p.Addr().Is4() || p.Masked() != p || p.Overlaps(overlay) {
		return false
	}
	for _, s := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		v := netip.MustParsePrefix(s)
		if v.Contains(p.Addr()) && v.Bits() <= p.Bits() {
			return true
		}
	}
	return false
}
func check(ps []Prefix, overlay Prefix) error {
	if len(ps) > 32 {
		return errors.New("最多允许 32 个网段")
	}
	for i, p := range ps {
		if !valid(p, overlay) {
			return fmt.Errorf("仅支持规范的 IPv4 私网 CIDR，须避开 %v：%v", overlay, p)
		}
		for _, q := range ps[:i] {
			if p.Overlaps(q) {
				return fmt.Errorf("网段重叠：%v 和 %v", p, q)
			}
		}
	}
	return nil
}

// Protocol 253 is reserved here for in-tunnel liveness. No probe reaches the LAN.
func probe(src, dst netip.Addr, kind byte, ts int64) []byte {
	b := make([]byte, 29)
	b[0] = 0x45
	b[3] = 29
	b[8] = 64
	b[9] = 253
	b[20] = kind
	copy(b[12:], src.AsSlice())
	copy(b[16:], dst.AsSlice())
	binary.BigEndian.PutUint64(b[21:], uint64(ts))
	return b
}
