package adapter

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const removalTimeout = 8 * time.Second

func present() (bool, error) {
	adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, winipcfg.GAAFlagIncludeAllInterfaces)
	if err != nil {
		return false, fmt.Errorf("读取 Windows 网卡列表失败：%w", err)
	}
	return slices.ContainsFunc(adapters, func(a *winipcfg.IPAdapterAddresses) bool {
		return strings.EqualFold(a.FriendlyName(), name)
	}), nil
}

// Windows removes a closed Wintun adapter asynchronously. When reopening
// the adapter, give the previous one time to disappear
// before concluding that another X-Net instance owns the name.
func waitRemoved(timeout time.Duration) error {
	for deadline := time.Now().Add(timeout); ; time.Sleep(50 * time.Millisecond) {
		found, err := present()
		if err != nil || !found {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("网卡 X-Net 已存在，请先检查是否另有 X-Net 实例运行")
		}
	}
}

func open(local netip.Addr, routes []netip.Prefix, mesh bool) (*Adapter, error) {
	readTable := func(exclude winipcfg.LUID) ([]netip.Prefix, error) {
		table, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
		if err != nil {
			return nil, fmt.Errorf("读取 Windows 路由表失败：%w", err)
		}
		existing := make([]netip.Prefix, 0, len(table))
		for _, r := range table {
			if exclude != 0 && r.InterfaceLUID == exclude {
				continue
			}
			existing = append(existing, r.DestinationPrefix.Prefix())
			if via := r.NextHop.Addr(); via.Is4() && !via.IsUnspecified() {
				existing = append(existing, netip.PrefixFrom(via, 32))
			}
		}
		return existing, nil
	}
	existing, err := readTable(0)
	if err != nil {
		return nil, err
	}
	if err := validateMode(local, routes, existing, mesh); err != nil {
		return nil, err
	}

	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("请退出并以管理员身份运行 X-Net，再加入网络以创建虚拟网卡")
	}
	if err := waitRemoved(removalTimeout); err != nil {
		return nil, err
	}
	if err := loadWintun(); err != nil {
		return nil, fmt.Errorf("加载 Wintun 失败：%w", err)
	}
	dev, err := tun.CreateTUN(name, mtu)
	if err != nil {
		return nil, fmt.Errorf("创建 X-Net 虚拟网卡失败：%w", err)
	}

	id := winipcfg.LUID(dev.(*tun.NativeTun).LUID())
	ip := netip.PrefixFrom(local, 32)
	hasIP := false
	var added []netip.Prefix
	release := func() {
		for _, route := range added {
			_ = id.DeleteRoute(route, netip.IPv4Unspecified())
		}
		if hasIP {
			_ = id.DeleteIPAddress(ip)
		}
	}
	// Only undo operations that succeeded, including on partial setup.
	ready := false
	defer func() {
		if !ready {
			release()
			_ = dev.Close()
		}
	}()

	// The interface can briefly exist before Windows binds IPv4 to it.
	iface, err := id.IPInterface(windows.AF_INET)
	for i := 0; i < 20 && errors.Is(err, windows.ERROR_NOT_FOUND); i++ {
		time.Sleep(100 * time.Millisecond)
		iface, err = id.IPInterface(windows.AF_INET)
	}
	if err != nil {
		return nil, fmt.Errorf("读取虚拟 IPv4 接口失败：%w", err)
	}
	iface.NLMTU = mtu
	iface.DadTransmits = 0
	iface.RouterDiscoveryBehavior = winipcfg.RouterDiscoveryDisabled
	if err = iface.Set(); err != nil {
		return nil, fmt.Errorf("设置虚拟网卡 MTU 失败：%w", err)
	}
	if err = id.AddIPAddress(ip); err != nil {
		return nil, fmt.Errorf("设置虚拟地址 %v 失败：%w", ip, err)
	}
	hasIP = true
	for _, r := range routes {
		if err = id.AddRoute(r, netip.IPv4Unspecified(), 0); err != nil {
			return nil, fmt.Errorf("添加临时路由 %v 失败：%w", r, err)
		}
		added = append(added, r)
	}
	ready = true
	a := &Adapter{dev: dev, local: local, routes: slices.Clone(routes), release: release}
	if mesh {
		a.table = func() ([]netip.Prefix, error) { return readTable(id) }
		a.change = func(p netip.Prefix, add bool) error {
			if add {
				if e := id.AddRoute(p, netip.IPv4Unspecified(), 0); e != nil {
					return e
				}
				added = append(added, p)
			} else {
				if e := id.DeleteRoute(p, netip.IPv4Unspecified()); e != nil && !errors.Is(e, windows.ERROR_NOT_FOUND) {
					return e
				}
				added = slices.DeleteFunc(added, func(route netip.Prefix) bool { return route == p })
			}
			return nil
		}
	}
	return a, nil
}
