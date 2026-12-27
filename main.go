package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"x-net/internal/control"
	"x-net/internal/discovery"
	"x-net/internal/meshrelay"
	"x-net/internal/relay"
)

//go:embed SKILL.md
var skill string

const appVersion = "0.7.0-rc.5"

// The Windows console build defaults to help instead of opening the desktop.
var defaultCommand string

const usage = "X-Net " + appVersion + `  |  Windows / Linux x64 • 多设备组网
  x-net                          Windows 桌面
  x-net mesh join -                       从标准输入读取组网邀请码或管理码，自动加入
  x-net mesh invite [分钟 [次数]]          默认 5 分钟 1 次，加入后长期有效
  x-net mesh invitations | revoke ID      查看有效邀请或撤销
  x-net mesh manage status|rotate-admin|rotate-revoke|promote-公钥|demote-公钥|remove-公钥
  x-net mesh rename NAME | leave | forget  重命名、退出或仅在本地忘记 Hub 网络
  x-net mesh hub HOST:PORT                Hub 更换地址后使用，仅接受原 Hub
  x-net mesh share|unshare all CIDR       向全部设备共享网段，包括以后加入的
  x-net mesh init NAME 10.89.0.N [PORT]   创建独立设备身份
  x-net mesh card|status|up|down          设备卡、状态、启动或停止网络
  x-net mesh add - | remove IP            从标准输入导入设备卡或按虚拟 IP 移除
  x-net mesh relay add - | remove HOST:PORT   导入中继码或移除中继
  x-net mesh endpoint add|remove IP:PORT  更新设备卡的直连地址
  x-net mesh share|unshare PEER_IP CIDR   向指定设备共享或撤销网段
  x-net mesh drop|accept PEER_IP CIDR     关闭或恢复接入，默认自动接入
  x-net mesh map PEER_IP CIDR 本机CIDR|off 两地网段相同时，在本机改用另一网段访问
  x-net mesh autostart on|off             下次启动客户端时加入多设备网络
  x-net relay -host HOST:16006 [-listen :16006] [-data relay.json] [-code]
  x-net hub -host HOST:PORT [-listen :16004] [-data hub.json] [-stun 地址:16005|off] [-admin-code]
  x-net hub [-data hub.json] -backup 文件 | -restore 文件   备份或恢复 Hub 身份
  x-net stun -listen :16005      单独运行 UDP 地址发现服务，Hub 已内置
  x-net service install|upgrade|status|uninstall   Windows 开机服务
  x-net probe IPv4 PORT         验证已共享或已接入的单个 TCP 服务
  x-net daemon                   前台运行客户端
  x-net status                   读取本机和其他设备的状态 (JSON)
  x-net peers                    查询其他设备的虚拟地址和连接状态
  x-net check 虚拟IP            分别测试 X-Net 隧道和系统 Ping
  x-net ping 虚拟IP              通过系统 ICMP 验证在线设备
  x-net diagnose [文件]          导出状态和运行日志，不含密钥和邀请码
  x-net ai pair-mesh IP NAME SHA256 [PORT]  配对指定在线设备
  x-net ai --help                Agent CLI X
  x-net skill                    输出 AI 操作说明
可选 XNET_HOME 指定独立实例目录。网络管理命令需要已运行的桌面或 daemon。`

func main() {
	args := os.Args[1:]
	if len(args) == 0 && defaultCommand != "" {
		args = []string{defaultCommand}
	}
	if len(args) > 0 {
		prepareCLI(args)
	}
	if len(args) > 0 && args[0] == "ai" {
		code, err := aiCommand(args[1:])
		if err != nil {
			json.NewEncoder(os.Stderr).Encode(map[string]any{"error": err.Error()})
		}
		os.Exit(code)
	}
	if err := start(args); err != nil {
		json.NewEncoder(os.Stderr).Encode(map[string]any{"error": err.Error()})
		os.Exit(1)
	}
}

func start(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			fmt.Println(usage)
			return nil
		case "skill":
			fmt.Print(skill)
			return nil
		case "service":
			return serviceCommand(args[1:])
		case "stun":
			return discovery.Run(args[1:])
		case "relay":
			return meshrelay.Run(args[1:])
		case "hub":
			return hub(args[1:])
		case "--json":
			args = args[1:]
			if len(args) == 0 {
				return errors.New(usage)
			}
		}
	}
	dir, e := configDir()
	if e != nil {
		return e
	}
	if len(args) == 0 || args[0] == "daemon" {
		if len(args) == 0 && !primaryDesktop() {
			return nil
		}
		if len(args) > 1 {
			return errors.New("用法：x-net daemon")
		}
		p := newProfile(dir)
		p.mesh.mu.Lock()
		svc, e := control.Serve(dir, p.dispatch)
		if e != nil {
			p.mesh.mu.Unlock()
			return fmt.Errorf("无法启动本地控制服务，请检查是否有其他实例运行：%w", e)
		}
		log := openEvents(dir)
		defer log.Close()
		events.Info("X-Net 启动", "version", appVersion, "desktop", len(args) == 0)
		defer events.Info("X-Net 退出")
		p.setupMesh(dir)
		p.mesh.mu.Unlock()
		defer func() { svc.Close(); p.closeMesh() }()
		if len(args) == 0 {
			return desktop(p)
		}
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		return nil
	}
	if args[0] == "diagnose" {
		return diagnoseCommand(dir, args[1:])
	}
	if args[0] == "mesh" && ((len(args) > 1 && (args[1] == "add" || args[1] == "join")) || (len(args) > 2 && args[1] == "relay" && args[2] == "add")) {
		want := 3
		if args[1] == "relay" {
			want = 4
		}
		if len(args) != want || args[want-1] != "-" {
			return errors.New("请通过标准输入传入组网邀请码、管理码、设备卡或中继码，最后一个参数使用 -")
		}
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() {
			return errors.New("未收到组网邀请码、管理码、设备卡或中继码")
		}
		args[want-1] = strings.TrimSpace(scanner.Text())
	}
	out, err := localCall(dir, args)
	if err != nil {
		return err
	}
	if len(args) >= 2 && args[0] == "mesh" && args[1] == "invite" {
		var code string
		if json.Unmarshal(out, &code) != nil || !strings.HasPrefix(code, relay.GroupPrefix) {
			return errors.New("Hub 未返回组网邀请码")
		}
		fmt.Println(code)
		return nil
	}
	fmt.Println(string(out))
	return nil
}

// hubFile copies the Hub's identity, which every device depends on.
func hubFile(path, backup, restore string) error {
	if backup != "" {
		s, err := relay.Backup(path, backup)
		if err != nil {
			return err
		}
		fmt.Printf("已备份到 %s：%s。\n备份含管理码和 Hub 私钥，请离线保管。\n", backup, s)
		return nil
	}
	s, kept, err := relay.Restore(path, restore)
	if err != nil {
		return err
	}
	fmt.Printf("已恢复 %s：%s。\n", path, s)
	if kept != "" {
		fmt.Println("原文件保留为", kept)
	}
	fmt.Println("请重启 Hub。备份之后加入的设备需重新加入，备份之后移除的设备会恢复，请核对成员列表。")
	return nil
}

func hub(args []string) error {
	f := flag.NewFlagSet("hub", flag.ContinueOnError)
	host := f.String("host", "", "客户端可访问的地址，例如 hub.example.com:16004")
	listen := f.String("listen", ":16004", "服务监听地址")
	path := f.String("data", "hub.json", "身份文件路径")
	// Existing service units still pass this. Failing on it would take the
	// Hub down on upgrade.
	f.String("overlay", "", "已停用，仅为兼容旧启动参数而保留")
	admin := f.Bool("admin-code", false, "仅在私有终端查看 Hub 管理码")
	discover := f.String("stun", "", "公网地址发现的 UDP 监听地址，默认与 -listen 同地址的 16005 端口，off 表示关闭")
	backup := f.String("backup", "", "把身份文件备份到新文件后退出，可在 Hub 运行时使用")
	restore := f.String("restore", "", "从备份恢复身份文件后退出，完成后需重启 Hub")
	if e := f.Parse(args); e != nil {
		return e
	}
	if *backup != "" || *restore != "" {
		if *backup != "" && *restore != "" || *admin {
			return errors.New("请分别执行备份、恢复和读取管理码")
		}
		return hubFile(*path, *backup, *restore)
	}
	if _, p, e := net.SplitHostPort(*host); e != nil || p == "" {
		return errors.New("请指定 -host 主机:端口")
	}
	h, e := relay.Load(*path, *host)
	if e != nil {
		return e
	}

	if *admin {
		fmt.Println(h.AdminCode())
		return nil
	}
	s := http.Server{Addr: *listen, Handler: h, TLSConfig: h.TLS, ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 40 * time.Second, MaxHeaderBytes: 8192}
	h.AttachRelay(&s)
	h.Log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	if *discover == "" {
		ip, _, _ := net.SplitHostPort(*listen)
		*discover = net.JoinHostPort(ip, "16005")
	}
	if *discover != "off" {
		// Devices find their public address here to connect directly. The
		// Hub works without it, for example next to a separate x-net-stun.
		if conn, e := discovery.Listen(*discover); e != nil {
			h.Log.Warn("公网地址发现未启动，设备可能只能经中继连接。已另行运行 x-net-stun 时可忽略", "error", e)
		} else {
			defer conn.Close()
			go discovery.Serve(conn)
			h.Log.Info("公网地址发现已启动，请放行此 UDP 端口", "listen", conn.LocalAddr())
		}
	}
	fmt.Fprintln(os.Stderr, "X-Net Hub", *listen, "· 请在私有终端使用相同参数追加 -admin-code 取得管理码")
	return s.ListenAndServeTLS("", "")
}
