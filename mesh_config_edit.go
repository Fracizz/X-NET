package main

import (
	"cmp"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"x-net/internal/meshrelay"
	"x-net/internal/wire"
)

// Edits work on a copy. Runtime loops may continue to read the old configuration
// until validation and the atomic replacement both succeed.
func meshEdit(dir string, c MeshConfig, args []string) (MeshConfig, string, error) {
	if len(args) == 0 {
		return c, "", errors.New("缺少组网配置命令")
	}
	if args[0] != "init" && c.Private == [32]byte{} {
		return c, "", errors.New("请先初始化本机设备")
	}
	if args[0] == "card" && len(args) == 1 {
		code, err := meshCard(c)
		return c, code, err
	}
	next := c
	next.Peers = slices.Clone(c.Peers)
	if err := next.edit(args); err != nil {
		return c, "", err
	}
	if err := validateMesh(next); err != nil {
		return c, "", err
	}
	if err := saveMesh(dir, c, next); err != nil {
		return c, "", err
	}
	return next, "", nil
}

func (c *MeshConfig) edit(args []string) error {
	switch args[0] {
	case "init":
		if c.Private != [32]byte{} {
			return errors.New("本机已初始化，保留现有设备身份")
		}
		if len(args) != 3 && len(args) != 4 {
			return errors.New("用法：mesh init NAME 10.89.0.N [PORT]")
		}
		port := "16007"
		if len(args) == 4 {
			port = args[3]
		}
		n, err := meshPort(port)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(args[2])
		if err != nil {
			return errors.New("请输入设备虚拟 IP")
		}
		key, _, err := wire.Generate()
		if err != nil {
			return err
		}
		*c = MeshConfig{Name: strings.TrimSpace(args[1]), Address: ip, Private: key, Listen: ":" + port, Endpoints: meshInitialEndpoints(n)}
		return nil
	case "autostart":
		if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
			return errors.New("用法：mesh autostart on|off")
		}
		c.AutoStart = args[1] == "on"
		return nil
	case "endpoint", "relay":
		if len(args) != 3 || (args[1] != "add" && args[1] != "remove") {
			return errors.New("请指定 add 或 remove 及对应地址或中继码")
		}
		add := args[1] == "add"
		value := strings.TrimSpace(args[2])
		list := &c.Endpoints
		idx := slices.Index(*list, value)
		if args[0] == "relay" {
			list = &c.Relays
			host := value
			if add {
				var err error
				host, err = meshrelay.Validate(value)
				if err != nil {
					return errors.New("中继码无效")
				}
			}
			idx = slices.IndexFunc(*list, func(s string) bool {
				h, err := meshrelay.Validate(s)
				return err == nil && strings.EqualFold(h, host)
			})
		}
		switch {
		case add && idx < 0:
			*list = append(slices.Clone(*list), value)
		case add: // Refresh a rotated relay code for the same endpoint.
			*list = slices.Clone(*list)
			(*list)[idx] = value
		case idx >= 0:
			*list = slices.Delete(slices.Clone(*list), idx, idx+1)
		default:
			return errors.New("未找到该地址")
		}
		return nil
	case "add":
		if len(args) != 2 {
			return errors.New("请提供对端设备码")
		}
		peer, err := parseMeshCard(args[1])
		if err != nil {
			return err
		}
		for i, p := range c.Peers {
			if p.Key != peer.Key {
				continue
			}
			if p.Address != peer.Address {
				return errors.New("该公钥已绑定不同虚拟 IP，请先移除原设备")
			}
			peer.Shared, peer.Accepted, peer.Dropped, peer.Mapped = p.Shared, p.Accepted, p.Dropped, p.Mapped
			c.Peers[i] = peer
			return nil
		}
		c.Peers = append(c.Peers, peer)
		return nil
	case "remove", "share", "unshare", "accept", "drop", "map":
		remove := args[0] == "remove"
		if want := map[string]int{"remove": 2, "map": 4}[args[0]]; len(args) != cmp.Or(want, 3) {
			return errors.New("请指定对端虚拟 IP，修改授权时需提供网段")
		}
		if args[1] == "all" && (args[0] == "share" || args[0] == "unshare") {
			return c.shareAll(args[2], args[0] == "share")
		}
		ip, err := netip.ParseAddr(args[1])
		if err != nil {
			return errors.New("请输入设备虚拟 IP")
		}
		idx := slices.IndexFunc(c.Peers, func(p MeshPeer) bool { return p.Address == ip })
		if idx < 0 {
			return errors.New("未添加该设备")
		}
		if remove {
			c.Peers = slices.Delete(c.Peers, idx, idx+1)
			return nil
		}
		prefix, err := netip.ParsePrefix(args[2])
		if err != nil {
			return errors.New("请输入规范的 IPv4 私网 CIDR")
		}
		peer := &c.Peers[idx]
		switch args[0] {
		case "share", "unshare":
			if slices.Contains(c.SharedAll, prefix) {
				return errors.New("该网段已共享给全部设备，请先撤销全部共享")
			}
			peer.Shared = setMeshPrefix(peer.Shared, prefix, args[0] == "share")
		case "accept", "drop":
			peer.Accepted = setMeshPrefix(peer.Accepted, prefix, args[0] == "accept")
			peer.Dropped = setMeshPrefix(peer.Dropped, prefix, args[0] == "drop")
		case "map":
			return peer.mapRoute(prefix, args[3])
		}
		return nil
	}
	return errors.New("组网配置指令或参数错误")
}

func (p *MeshPeer) mapRoute(remote Prefix, local string) error {
	mapped := slices.DeleteFunc(slices.Clone(p.Mapped), func(m Mapping) bool { return m.Remote == remote })
	if local != "off" {
		alias, err := netip.ParsePrefix(local)
		if err != nil {
			return errors.New("请提供映射网段，例如 10.201.252.0/24")
		}
		mapped = append(mapped, Mapping{remote, alias})
	}
	if p.Mapped = mapped; len(mapped) == 0 {
		p.Mapped = nil
	}
	return nil
}

// shareAll replaces narrower grants that the new range already covers.
func (c *MeshConfig) shareAll(cidr string, on bool) error {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return errors.New("请输入规范的 IPv4 私网 CIDR")
	}
	if !on && !slices.Contains(c.SharedAll, prefix) {
		return errors.New("该网段没有共享给全部设备")
	}
	c.SharedAll = setMeshPrefix(c.SharedAll, prefix, on)
	if on {
		for i := range c.Peers {
			c.Peers[i].Shared = slices.DeleteFunc(slices.Clone(c.Peers[i].Shared), func(r Prefix) bool {
				return prefix.Bits() <= r.Bits() && prefix.Contains(r.Addr())
			})
			if len(c.Peers[i].Shared) == 0 {
				c.Peers[i].Shared = nil
			}
		}
	}
	return nil
}

func setMeshPrefix(list []Prefix, prefix Prefix, on bool) []Prefix {
	i := slices.Index(list, prefix)
	if on && i < 0 {
		return append(slices.Clone(list), prefix)
	}
	if !on && i >= 0 {
		if len(list) == 1 {
			return nil
		}
		return slices.Delete(slices.Clone(list), i, i+1)
	}
	return list
}
