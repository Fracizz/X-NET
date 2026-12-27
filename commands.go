package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"x-net/internal/agent"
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

type EchoResult struct {
	Address   string
	Reachable bool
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
	const usage = "用法：x-net ai pair-mesh 虚拟IP 别名 sha256:对端指纹 [端口]，从标准输入读取 Agent CLI X 令牌"
	if len(args) > 0 && args[0] == "pair" {
		return 1, errors.New("请指定对端的虚拟 IP。" + usage)
	}
	if len(args) == 0 || args[0] != "pair-mesh" {
		return agent.Run(args), nil
	}
	if len(args) != 4 && len(args) != 5 || strings.HasPrefix(args[2], "-") || strings.TrimSpace(args[2]) == "" || !strings.HasPrefix(args[3], "sha256:") {
		return 1, errors.New(usage)
	}
	if digest, err := hex.DecodeString(strings.TrimPrefix(args[3], "sha256:")); err != nil || len(digest) != 32 {
		return 1, errors.New("请在对端运行 x-net ai fingerprint 并提供完整的 sha256: 指纹")
	}
	port := "47821"
	if len(args) == 5 {
		n, err := strconv.ParseUint(args[4], 10, 16)
		if err != nil || n == 0 {
			return 1, errors.New("端口无效")
		}
		port = strconv.Itoa(int(n))
	}
	dir, err := configDir()
	if err != nil {
		return 1, err
	}
	raw, err := localCall(dir, []string{"status"})
	if err != nil {
		return 1, err
	}
	var s State
	if err = json.Unmarshal(raw, &s); err != nil {
		return 1, err
	}
	if s.Mesh == nil || !s.Mesh.VirtualReady || !slices.ContainsFunc(s.Mesh.Peers, func(v MeshPeerView) bool { return v.Online && v.Address == args[1] }) {
		return 1, errors.New("请指定多设备网络中的在线虚拟 IP")
	}
	return agent.Run([]string{"--json", "peer", "add", args[2], net.JoinHostPort(args[1], port), "--fingerprint", args[3], "--token", "-"}), nil
}
