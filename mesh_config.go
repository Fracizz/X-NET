package main

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"x-net/internal/meshrelay"
	"x-net/internal/wire"
)

var meshOverlay = netip.MustParsePrefix("10.89.0.0/24")

// Keep secrets out of any accidental marshaling of an in-memory configuration.
// Only the private storage wrapper explicitly serializes them.
type MeshConfig struct {
	Admin     bool `json:",omitempty"`
	Name      string
	Address   netip.Addr
	Private   [32]byte `json:"-"`
	Listen    string
	Endpoints []string
	Relays    []string `json:"-"`
	Peers     []MeshPeer
	AutoStart bool
}

type MeshPeer struct {
	Name             string
	Address          netip.Addr
	Key              [32]byte
	Endpoints        []string
	Shared, Accepted []Prefix
}

func meshAddressOK(ip netip.Addr) bool {
	return meshOverlay.Contains(ip) && ip.As4()[3] != 0 && ip.As4()[3] != 255
}

func meshPort(s string) (uint16, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != s {
		return 0, errors.New("请输入 1 到 65535 的 UDP 端口号")
	}
	return uint16(n), nil
}

func meshEndpoint(s string) (netip.AddrPort, error) {
	ep, err := netip.ParseAddrPort(s)
	ip := ep.Addr()
	if err != nil || ep.String() != s || ep.Port() == 0 || !ip.Is4() || !ip.IsGlobalUnicast() || ip.As4()[0] == 0 || ip.As4()[0] >= 240 || meshOverlay.Contains(ip) {
		return netip.AddrPort{}, errors.New("请输入有效的 IPv4 直连地址和 UDP 端口，避开虚拟网段")
	}
	return ep, nil
}

func meshInitialEndpoints(port uint16) []string {
	var out []string
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || strings.EqualFold(iface.Name, "X-Net") {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || meshOverlay.Contains(p.Addr()) {
				continue
			}
			out = append(out, netip.AddrPortFrom(p.Addr(), port).String())
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// The device card intentionally has no grants, private key, relay membership,
// or startup flag. Imported routes must be explicitly approved on this device.
type meshDeviceCard struct {
	Name      string
	Address   netip.Addr
	Key       string
	Endpoints []string
}

const meshCodePrefix = "xnp1."

func meshCard(c MeshConfig) (string, error) {
	pub, err := wire.Public(c.Private)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(meshDeviceCard{c.Name, c.Address, base64.RawURLEncoding.EncodeToString(pub[:]), c.Endpoints})
	if err != nil {
		return "", err
	}
	return meshCodePrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

func parseMeshCard(s string) (MeshPeer, error) {
	bad := errors.New("无效的 X-Net 设备码")
	data, ok := strings.CutPrefix(strings.TrimSpace(s), meshCodePrefix)
	if !ok || len(data) > 64<<10 {
		return MeshPeer{}, bad
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(data)
	var card meshDeviceCard
	if err != nil || meshDecode(raw, &card) != nil {
		return MeshPeer{}, bad
	}
	pub, err := base64.RawURLEncoding.Strict().DecodeString(card.Key)
	if err != nil || len(pub) != 32 {
		return MeshPeer{}, bad
	}
	return MeshPeer{Name: card.Name, Address: card.Address, Key: [32]byte(pub), Endpoints: card.Endpoints}, nil
}

func validateMesh(c MeshConfig) error {
	if !validName(c.Name) || !meshAddressOK(c.Address) {
		return errors.New("请使用 1 至 32 字符的设备名和 10.89.0.1 至 10.89.0.254 的虚拟 IP")
	}
	if !strings.HasPrefix(c.Listen, ":") {
		return errors.New("无效的 UDP 监听配置")
	}
	if _, err := meshPort(c.Listen[1:]); err != nil {
		return err
	}
	if len(c.Peers) > 16 {
		return errors.New("最多支持 16 个对端")
	}
	local, err := wire.Public(c.Private)
	if err != nil {
		return errors.New("无法读取本机设备密钥")
	}
	private, err := ecdh.X25519().NewPrivateKey(c.Private[:])
	if err != nil {
		return errors.New("无效的本机设备密钥")
	}
	ips := map[netip.Addr]bool{c.Address: true}
	keys := map[[32]byte]bool{local: true}
	var shared, accepted []Prefix
	var transports []netip.Addr
	collect := func(endpoints []string, own bool) error {
		seen := map[string]bool{}
		for _, addr := range endpoints {
			ep, err := meshEndpoint(addr)
			if err != nil {
				return err
			}
			if seen[addr] {
				return errors.New("直连地址重复")
			}
			seen[addr] = true
			if own {
				transports = append(transports, ep.Addr())
			}
		}
		return nil
	}
	if err := collect(c.Endpoints, true); err != nil {
		return err
	}
	relays := map[string]bool{}
	for _, code := range c.Relays {
		host, err := meshrelay.Validate(code)
		if err != nil {
			return errors.New("中继码无效")
		}
		host = strings.ToLower(host)
		if relays[host] {
			return errors.New("中继地址重复")
		}
		relays[host] = true
		if ap, err := netip.ParseAddrPort(host); err == nil {
			if meshOverlay.Contains(ap.Addr().Unmap()) {
				return errors.New("中继地址不能位于虚拟网段中")
			}
			transports = append(transports, ap.Addr().Unmap())
		}
	}
	for _, p := range c.Peers {
		if !validName(p.Name) || !meshAddressOK(p.Address) {
			return errors.New("对端设备名或虚拟 IP 无效")
		}
		if ips[p.Address] || keys[p.Key] {
			return errors.New("设备虚拟 IP 或公钥已被占用")
		}
		ips[p.Address], keys[p.Key] = true, true
		pub, err := ecdh.X25519().NewPublicKey(p.Key[:])
		if err != nil || p.Key[31]&128 != 0 {
			return errors.New("无效的 WireGuard 公钥")
		}
		// X25519 validates low-order public inputs during ECDH.
		secret, err := private.ECDH(pub)
		clear(secret)
		if err != nil {
			return errors.New("无效的 WireGuard 公钥")
		}
		if err := collect(p.Endpoints, false); err != nil {
			return err
		}
		if err := check(p.Shared, meshOverlay); err != nil {
			return err
		}
		if err := check(p.Accepted, meshOverlay); err != nil {
			return err
		}
		shared = append(shared, p.Shared...)
		accepted = append(accepted, p.Accepted...)
	}
	// One local share may be granted to several peers. Inbound destinations
	// must have one owner and cannot be forwarded back out as local shares.
	for i, p := range accepted {
		for _, q := range accepted[:i] {
			if p.Overlaps(q) {
				return fmt.Errorf("接入网段重叠：%v 和 %v", p, q)
			}
		}
		for _, q := range shared {
			if p.Overlaps(q) {
				return fmt.Errorf("不能转发已接入的网段：%v 和 %v", p, q)
			}
		}
		for _, ip := range transports {
			if p.Contains(ip) {
				return fmt.Errorf("接入 %v 将覆盖本机直连或中继地址 %v", p, ip)
			}
		}
	}
	return nil
}
