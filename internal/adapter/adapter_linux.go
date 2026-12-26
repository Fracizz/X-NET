package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun"
)

// Privileged route changes must never run an executable selected by PATH.
func ipTool() (string, error) {
	for _, file := range []string{"/usr/sbin/ip", "/usr/bin/ip", "/sbin/ip", "/bin/ip"} {
		if st, err := os.Stat(file); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
			return file, nil
		}
	}
	return "", errors.New("未找到系统 ip 命令，请安装 iproute2")
}

func runIP(tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil, errors.New("执行 ip 命令超时")
	}
	if err != nil {
		return nil, fmt.Errorf("ip %s 失败：%w %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func parseRoutes(data []byte) ([]netip.Prefix, error) {
	return parseExternal(data, "")
}
func parseExternal(data []byte, exclude string) ([]netip.Prefix, error) {
	var rows []struct {
		Dev     string `json:"dev"`
		Dst     string `json:"dst"`
		Gateway string `json:"gateway"`
	}
	if err := json.Unmarshal(data, &rows); err != nil || rows == nil {
		return nil, errors.New("无法读取 iproute2 的 IPv4 路由列表")
	}
	var existing []netip.Prefix
	for _, r := range rows {
		if exclude != "" && r.Dev == exclude {
			continue
		}
		if via, err := netip.ParseAddr(r.Gateway); err == nil && via.Is4() {
			existing = append(existing, netip.PrefixFrom(via, 32))
		}
		if r.Dst == "default" {
			continue
		}
		// iproute2 renders host routes as an address without /32.
		if ip, err := netip.ParseAddr(r.Dst); err == nil && ip.Is4() {
			existing = append(existing, netip.PrefixFrom(ip, 32))
			continue
		}
		prefix, err := netip.ParsePrefix(r.Dst)
		if err != nil || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("无法识别 IPv4 路由 %q", r.Dst)
		}
		existing = append(existing, prefix)
	}
	return existing, nil
}

// Use an exclusive, non-persistent TUN without virtio headers. The device
// accepts exactly one raw IP packet per read/write. Kernel removal on last
// close also removes its addresses and routes without deleting by name.
func createDevice() (tun.Device, error) {
	req, err := unix.NewIfreq(name)
	if err != nil {
		return nil, err
	}
	req.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI | unix.IFF_TUN_EXCL)
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err = unix.IoctlIfreq(fd, unix.TUNSETIFF, req); err != nil {
		unix.Close(fd)
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "/dev/net/tun")
	dev, err := tun.CreateTUNFromFile(f, mtu)
	if err != nil {
		f.Close()
		return nil, err
	}
	// Drain the WireGuard device's link and MTU notifications until close.
	go func() {
		for range dev.Events() {
		}
	}()
	return dev, nil
}

func open(local netip.Addr, routes []netip.Prefix, mesh bool) (*Adapter, error) {
	tool, err := ipTool()
	if err != nil {
		return nil, err
	}
	data, err := runIP(tool, "-j", "-4", "route", "show", "table", "all")
	if err != nil {
		return nil, err
	}
	existing, err := parseRoutes(data)
	if err != nil {
		return nil, err
	}
	if err = validateMode(local, routes, existing, mesh); err != nil {
		return nil, err
	}

	dev, err := createDevice()
	if err != nil {
		return nil, fmt.Errorf("创建 X-Net 虚拟网卡失败，请检查 /dev/net/tun、CAP_NET_ADMIN 和同名网卡：%w", err)
	}
	ready := false
	defer func() {
		if !ready {
			_ = dev.Close()
		}
	}()
	if _, err = runIP(tool, "-4", "address", "add", netip.PrefixFrom(local, 32).String(), "dev", name); err != nil {
		return nil, err
	}
	if _, err = runIP(tool, "link", "set", "dev", name, "up"); err != nil {
		return nil, err
	}
	for _, prefix := range routes {
		if _, err = runIP(tool, "-4", "route", "add", prefix.String(), "dev", name, "src", local.String()); err != nil {
			return nil, err
		}
	}
	ready = true
	a := &Adapter{dev: dev, local: local, routes: slices.Clone(routes)}
	if mesh {
		a.table = func() ([]netip.Prefix, error) {
			raw, e := runIP(tool, "-j", "-4", "route", "show", "table", "all")
			if e != nil {
				return nil, e
			}
			return parseExternal(raw, name)
		}
		a.change = func(p netip.Prefix, add bool) error {
			op := "del"
			if add {
				op = "add"
			}
			_, e := runIP(tool, "-4", "route", op, p.String(), "dev", name, "src", local.String())
			if !add && e != nil && strings.Contains(e.Error(), "No such process") {
				return nil
			}
			return e
		}
	}
	return a, nil
}
