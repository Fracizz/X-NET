package adapter

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Keep fallback names bounded and identical to the names excluded from
// LAN discovery and direct connections.
var tunnelNames = [...]string{name, name + " 2", name + " 3", name + " 4"}

func tunnelNameIndex(s string) int {
	return slices.IndexFunc(tunnelNames[:], func(n string) bool { return strings.EqualFold(s, n) })
}

// IsTunnelName reports whether an interface name is reserved for X-Net.
func IsTunnelName(s string) bool { return tunnelNameIndex(s) >= 0 }

type tunnelInterfaces struct {
	taken [len(tunnelNames)]bool
	busy  string
}

func (t *tunnelInterfaces) record(n string, down bool) {
	if i := tunnelNameIndex(n); i >= 0 {
		t.taken[i] = true
		if !down {
			t.busy = n
		}
	}
}

// Windows can still list an adapter after Close. Prefer the original name
// during normal teardown. Never reuse, rename or delete a listed interface.
func selectTunnelName(list func() (tunnelInterfaces, error)) (string, error) {
	start := time.Now()
	for ; ; time.Sleep(50 * time.Millisecond) {
		found, err := list()
		if err != nil {
			return "", err
		}
		elapsed := time.Since(start)
		free := slices.Index(found.taken[:], false)
		if found.busy == "" && (free == 0 || free > 0 && elapsed >= time.Second) {
			return tunnelNames[free], nil
		}
		if elapsed >= 8*time.Second {
			if found.busy != "" {
				return "", fmt.Errorf("网卡 %s 尚未断开，请检查其他 X-Net 客户端或开机服务", found.busy)
			}
			return "", errors.New("X-Net 虚拟网卡名称均被占用，请检查 Windows 网络适配器")
		}
	}
}
