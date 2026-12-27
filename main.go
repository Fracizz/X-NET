package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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

const appVersion = "0.7.0-rc.4"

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
  x-net mesh autostart on|off             下次启动客户端时加入多设备网络
  x-net relay -host HOST:16006 [-listen :16006] [-data relay.json] [-code]
  x-net hub -host HOST:PORT [-listen :16004] [-data hub.json] [-overlay 10.88.0.0/30] [-codes | -admin-code]
  x-net stun -listen :16005      可选的 UDP 地址发现服务
  x-net service install|status|uninstall   Windows 开机服务
  x-net probe IPv4 PORT         验证已共享或已接入的单个 TCP 服务
  x-net daemon [--userspace]     前台运行客户端，可选仅提供子网共享
  x-net status                   读取本机和对端状态 (JSON)
  x-net peers                    查询对端的虚拟地址和网卡状态
  x-net check 虚拟IP            分别测试 X-Net 隧道和系统 Ping
  x-net ping [名称或虚拟IP]       通过系统 ICMP 验证当前对端
  x-net ai pair-mesh IP NAME SHA256 [PORT]  配对指定在线设备
  x-net ai pair NAME SHA256 [PORT] 通过虚拟 IP 配对，令牌从标准输入读取
  x-net join NAME -              从标准输入读一行邀请码
  x-net share|unshare CIDR       授予或收回一个本机网段
  x-net accept CIDR [映射CIDR]   接入已共享的远端网段
  x-net drop CIDR                取消远端接入
  x-net disconnect               断开并清空本次授权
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
		d := newDesk()
		if len(args) > 1 {
			if len(args) != 2 || args[1] != "--userspace" {
				return errors.New("用法：x-net daemon [--userspace]")
			}
			d.open = nil
		}
		p := newProfile(d, dir)
		p.mesh.mu.Lock()
		svc, e := control.Serve(dir, p.dispatch)
		if e != nil {
			p.mesh.mu.Unlock()
			return fmt.Errorf("无法启动本地控制服务，请检查是否有其他实例运行：%w", e)
		}
		p.setupMesh(dir)
		p.mesh.mu.Unlock()
		defer func() { svc.Close(); p.closeMesh(); d.run([]string{"disconnect"}) }()
		if len(args) == 0 {
			return desktop(p)
		}
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		return nil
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
	if args[0] == "join" {
		if len(args) != 3 || args[2] != "-" {
			return errors.New("使用 join 设备名 -，通过标准输入传入邀请码")
		}
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() {
			return errors.New("未收到邀请码")
		}
		args[2] = strings.TrimSpace(scanner.Text())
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
func hub(args []string) error {
	f := flag.NewFlagSet("hub", flag.ContinueOnError)
	host := f.String("host", "", "客户端可访问的地址，例如 hub.example.com:16004")
	listen := f.String("listen", ":16004", "服务监听地址")
	path := f.String("data", "hub.json", "身份文件路径")
	overlay := f.String("overlay", "", "初次创建时使用的私网 /30，默认 10.88.0.0/30")

	admin := f.Bool("admin-code", false, "仅在私有终端查看 Hub 管理码")
	codes := f.Bool("codes", false, "只生成或显示两枚邀请码，请在私有终端使用")
	if e := f.Parse(args); e != nil {
		return e
	}
	if *admin && *codes {
		return errors.New("管理码与双端邀请码请分别读取")
	}
	if _, p, e := net.SplitHostPort(*host); e != nil || p == "" {
		return errors.New("请指定 -host 主机:端口")
	}
	h, e := relay.LoadNetwork(*path, *host, *overlay)
	if e != nil {
		return e
	}

	if *admin {
		fmt.Println(h.AdminCode())
		return nil
	}
	if *codes {
		for j, i := range h.Codes {
			fmt.Printf("%c %s\n", 'A'+j, i.String())
		}
		return nil
	}
	s := http.Server{Addr: *listen, Handler: h, TLSConfig: h.TLS, ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 40 * time.Second, MaxHeaderBytes: 8192}
	h.AttachRelay(&s)
	fmt.Fprintln(os.Stderr, "X-Net Hub", *listen, "· 请在私有终端使用相同参数追加 -admin-code 取得管理码")
	return s.ListenAndServeTLS("", "")
}
