package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"x-net/internal/agent"
	"x-net/internal/control"
)

func configDir() (string, error) {
	if home := os.Getenv("XNET_HOME"); home != "" {
		return home, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return base + string(os.PathSeparator) + "X-Net", nil
}

type Peer struct {
	Name, Address, Phase string
	VirtualReady         bool
	RTT                  int64
	Shared               []Prefix
}

func (d *Desk) peers() []Peer {
	s := d.Status()
	if s.PeerAddress == "" {
		return []Peer{}
	}
	return []Peer{{s.PeerName, s.PeerAddress, s.Phase, s.PeerReady, s.RTT, s.Offered}}
}

func readyPeer(s State, target string) (string, error) {
	if s.Phase != "online" || !s.VirtualReady || !s.PeerReady {
		return "", errors.New("请先确认本机和对端的虚拟网卡均已就绪")
	}
	ip, err := netip.ParseAddr(s.PeerAddress)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", errors.New("对端虚拟地址无效")
	}
	if target != "" && target != s.PeerAddress && target != s.PeerName {
		return "", errors.New("仅支持当前对端名称或虚拟 IP")
	}
	return ip.String(), nil
}

type EchoResult struct {
	Address   string
	Reachable bool
}

func (d *Desk) ping(target string) (EchoResult, error) {
	ip, err := readyPeer(d.Status(), target)
	if err != nil {
		return EchoResult{}, err
	}
	return systemPeerPing(ip)
}
func systemPeerPing(ip string) (EchoResult, error) {
	ok, err := runSystemPing(context.Background(), ip)
	if err != nil {
		return EchoResult{}, err
	}
	if !ok {
		return EchoResult{}, fmt.Errorf("%s 未收到 ICMP 回应，请核对对端系统的 Ping 策略与连接状态", ip)
	}
	return EchoResult{ip, true}, nil
}

func runSystemPing(parent context.Context, ip string) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	cmd, err := pingCommand(ctx, ip)
	if err != nil {
		return false, err
	}
	out, err := cmd.Output()
	// Windows ping can return success for an ICMP unreachable error.
	if err != nil || !strings.Contains(strings.ToUpper(string(out)), "TTL=") {
		var start *exec.Error
		var path *os.PathError
		if errors.As(err, &start) || errors.As(err, &path) {
			return false, fmt.Errorf("无法启动系统 ping：%w", err)
		}
		return false, nil
	}
	return true, nil
}

func aiCommand(args []string) (int, error) {
	meshTarget := ""
	if len(args) > 0 && args[0] == "pair-mesh" {
		if len(args) < 4 {
			return 1, errors.New("用法：x-net ai pair-mesh 虚拟IP 别名 sha256:对端指纹 [端口]")
		}
		meshTarget = args[1]
		args = append([]string{"pair"}, args[2:]...)
	}
	if len(args) == 0 || args[0] != "pair" {
		return agent.Run(args), nil
	}
	if len(args) != 3 && len(args) != 4 || strings.HasPrefix(args[1], "-") || strings.TrimSpace(args[1]) == "" || !strings.HasPrefix(args[2], "sha256:") {
		return 1, errors.New("用法：x-net ai pair 别名 sha256:对端指纹 [端口]，从标准输入读取 Agent CLI X 令牌")
	}
	if digest, err := hex.DecodeString(strings.TrimPrefix(args[2], "sha256:")); err != nil || len(digest) != 32 {
		return 1, errors.New("请在对端运行 x-net ai fingerprint 并提供完整的 sha256: 指纹")
	}
	port := "47821"
	if len(args) == 4 {
		n, err := strconv.ParseUint(args[3], 10, 16)
		if err != nil || n == 0 {
			return 1, errors.New("端口无效")
		}
		port = strconv.Itoa(int(n))
	}
	dir, err := configDir()
	if err != nil {
		return 1, err
	}
	raw, err := control.Call(dir, []string{"status"})
	if err != nil {
		return 1, err
	}
	var s State
	if err = json.Unmarshal(raw, &s); err != nil {
		return 1, err
	}
	ip, err := readyPeer(s, "")
	if meshTarget != "" {
		err = errors.New("请指定多设备网络中的在线虚拟 IP")
		if s.Mesh != nil && s.Mesh.VirtualReady {
			for _, v := range s.Mesh.Peers {
				if v.Online && v.Address == meshTarget {
					ip = v.Address
					err = nil
					break
				}
			}
		}
	}
	if err != nil {
		return 1, err
	}
	return agent.Run([]string{"--json", "peer", "add", args[1], net.JoinHostPort(ip, port), "--fingerprint", args[2], "--token", "-"}), nil
}
