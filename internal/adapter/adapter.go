// Package adapter connects authorized peer addresses to the host IP stack.
package adapter

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sync"
)

const (
	name = "X-Net"
	mtu  = 1280
)

var private = [...]netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

func privateRoute(p netip.Prefix) bool {
	for _, block := range private {
		if p.Bits() >= block.Bits() && block.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

// Validate before touching the OS. IsPrivate alone also matches a non-private
// supernet starting at a private address, so check the prefix length too.
func validate(local netip.Addr, routes, existing []netip.Prefix) error {
	return validateMode(local, routes, existing, false)
}

// MeshConflicts lists only optional LAN routes. An overlay conflict remains fatal.
type MeshConflicts []netip.Prefix

func (c MeshConflicts) Error() string {
	return fmt.Sprintf("已跳过与本机路由冲突的网段 %v。将自动重试。", []netip.Prefix(c))
}

// blocks reports whether an existing route prevents installing p. The OS always
// prefers the longest prefix, so wide aggregates (a corporate 10.0.0.0/8, or the
// 0.0.0.0/1 halves added by VPN clients) keep serving everything outside p.
// An equal or narrower route would compete with p. Anything longer than /16 is
// treated as a real LAN segment whose own hosts must not be shadowed.
func blocks(current, p netip.Prefix) bool {
	return current.Bits() > 0 && current.Overlaps(p) && (current.Bits() >= p.Bits() || current.Bits() > 16)
}

// existing also contains the next hop of every route as a /32, so a tunnel
// route never captures the gateway that carries the physical connection.
func validateMode(local netip.Addr, routes, existing []netip.Prefix, mesh bool) error {
	if !local.Is4() || !local.IsPrivate() {
		return errors.New("本机虚拟地址必须是 IPv4 私有地址")
	}
	overlay := netip.PrefixFrom(local, 30).Masked()
	if mesh {
		overlay = netip.MustParsePrefix("10.89.0.0/24")
		if !overlay.Contains(local) || local.As4()[3] == 0 || local.As4()[3] == 255 || len(routes) == 0 || routes[0] != overlay {
			return errors.New("多设备网卡地址或路由无效")
		}
	} else {
		first := overlay.Addr().Next()
		second := first.Next()
		if local != first && local != second {
			return errors.New("本机虚拟地址必须是 /30 中的主机地址")
		}
		peer := first
		if local == first {
			peer = second
		}
		if len(routes) == 0 || routes[0] != netip.PrefixFrom(peer, 32) {
			return fmt.Errorf("首条路由必须为对端虚拟地址 %s/32", peer)
		}
	}
	var conflicts MeshConflicts
	for i, p := range routes {
		if p.Masked() != p || !privateRoute(p) {
			return fmt.Errorf("仅支持规范的 IPv4 私有网段：%v", p)
		}
		if i > 0 && p.Overlaps(overlay) {
			return fmt.Errorf("路由 %v 与虚拟地址冲突", p)
		}
		for _, prev := range routes[:i] {
			if prev.Overlaps(p) {
				return fmt.Errorf("接入路由 %v 与 %v 重叠", prev, p)
			}
		}
		for _, current := range existing {
			if blocks(current, overlay) {
				return fmt.Errorf("虚拟网段 %v 与本机路由 %v 冲突", overlay, current)
			}
			if blocks(current, p) {
				if mesh && i > 0 {
					conflicts = append(conflicts, p)
					break
				}
				return fmt.Errorf("虚拟地址或接入路由 %v 与本机路由 %v 冲突", p, current)
			}
		}
	}
	if len(conflicts) > 0 {
		return conflicts
	}
	return nil
}

type device interface {
	Read([][]byte, []int, int) (int, error)
	Write([][]byte, int) (int, error)
	Close() error
}

type Adapter struct {
	dev      device
	local    netip.Addr
	routes   []netip.Prefix
	routesMu sync.RWMutex
	table    func() ([]netip.Prefix, error)
	change   func(netip.Prefix, bool) error
	release  func()
	mu       sync.Mutex
	closed   bool
}

// Open creates a temporary interface. routes starts with the peer /32, then
// any accepted remote LANs. send must consume or copy each packet
// before returning. Overlapping route requests fail without changing the OS.
func Open(local netip.Addr, routes []netip.Prefix, send func([]byte)) (*Adapter, error) {
	return attach(local, routes, send, false)
}
func OpenMesh(local netip.Addr, routes []netip.Prefix, send func([]byte)) (*Adapter, error) {
	return attach(local, routes, send, true)
}
func attach(local netip.Addr, routes []netip.Prefix, send func([]byte), mesh bool) (*Adapter, error) {
	if send == nil {
		return nil, errors.New("缺少隧道发送接口")
	}
	a, err := open(local, routes, mesh)
	if err != nil {
		return nil, err
	}
	go a.read(send)
	return a, nil
}

func (a *Adapter) read(send func([]byte)) {
	defer a.Close()
	sizes := make([]int, 1)
	buf := [][]byte{make([]byte, 65535)}
	for {
		n, err := a.dev.Read(buf, sizes, 0)
		if err != nil {
			return
		}
		if n == 1 {
			b := buf[0][:sizes[0]]
			if a.accept(b, 12, 16) {
				send(b)
			}
		}
	}
}

func (a *Adapter) accept(b []byte, localOff, remoteOff int) bool {
	if len(b) < 20 || len(b) > mtu || b[0]>>4 != 4 || int(binary.BigEndian.Uint16(b[2:])) != len(b) {
		return false
	}
	header := int(b[0]&0xf) * 4
	if header < 20 || header > len(b) || netip.AddrFrom4([4]byte(b[localOff:])) != a.local {
		return false
	}
	remote := netip.AddrFrom4([4]byte(b[remoteOff:]))
	a.routesMu.RLock()
	defer a.routesMu.RUnlock()
	for _, r := range a.routes {
		if r.Contains(remote) {
			return true
		}
	}
	return false
}

// Write is safe for concurrent callers. Windows NativeTun needs one writer.
func (a *Adapter) Write(packet []byte) {
	if !a.accept(packet, 16, 12) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.closed {
		_, _ = a.dev.Write([][]byte{packet}, 0)
	}
}

// Closed also reports an adapter removed outside the application.
func (a *Adapter) Closed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.closed
}

func (a *Adapter) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	a.closed = true
	if a.release != nil {
		a.release()
	}
	_ = a.dev.Close()
}

// UpdateMesh changes optional LAN routes in place. Keep a record of failed
// deletions for retry, but never report a withdrawn prefix as active.
func (a *Adapter) UpdateMesh(want []netip.Prefix) ([]netip.Prefix, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.table == nil || a.change == nil {
		return nil, errors.New("虚拟网卡未就绪")
	}
	existing, err := a.table()
	var conflicts MeshConflicts
	if err == nil {
		err = validateMode(a.local, append([]netip.Prefix{a.routes[0]}, want...), existing, true)
	}
	if err != nil && !errors.As(err, &conflicts) {
		// No additions without a fresh table. Always process withdrawals.
		want = slices.DeleteFunc(slices.Clone(want), func(p netip.Prefix) bool { return !slices.Contains(a.routes, p) })
	}
	keep := []netip.Prefix{a.routes[0]}
	var active []netip.Prefix
	for _, p := range a.routes[1:] {
		if slices.Contains(want, p) && !slices.Contains(conflicts, p) {
			active = append(active, p)
		} else if e := a.change(p, false); e != nil {
			err = errors.Join(err, fmt.Errorf("撤下路由 %v 失败：%w", p, e))
		} else {
			continue
		}
		keep = append(keep, p)
	}
	for _, p := range want {
		if slices.Contains(keep, p) || slices.Contains(conflicts, p) {
			continue
		}
		if e := a.change(p, true); e != nil {
			err = errors.Join(err, fmt.Errorf("添加路由 %v 失败：%w", p, e))
			continue
		}
		keep = append(keep, p)
		active = append(active, p)
	}
	a.routesMu.Lock()
	a.routes = keep
	a.routesMu.Unlock()
	return active, err
}
