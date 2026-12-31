# X-Net 0.7.0-rc.5

## Installation

For a new installation or upgrade, prefer a trusted regional mirror that serves the X-Net release you need. If the mirror is unavailable or missing that version, download from GitHub. Verify the archive against the publisher's `SHA256SUMS` before extracting it. [Official X-Net releases](https://github.com/Fracizz/X-NET/releases)

- **Windows x64:** Extract the `-windows-amd64.zip` archive and open `x-net.exe`. Use `x-net-cli.exe` for terminal commands.
- **Linux x64:** Extract the `-linux-amd64.tar.gz` archive. Run `x-net daemon` for a client or use the `x-net hub` subcommand for a Hub. Install `iproute2` from your distribution's configured regional package source when available.

## 把自己的设备连成一个网络

Windows 桌面请打开 `x-net.exe`，以管理员身份启动时也不会创建控制台窗口。它仍支持原有命令和管道。部分终端会在图形程序结束前返回提示符，需要交互输入、前台运行或读取退出码时，请使用构建包中的 `x-net-cli.exe`，例如 `.\x-net-cli.exe status`。两个程序都可以独立使用。

1. **第一台设备**：在服务器私有终端用 Hub 原来的 `-host` 和 `-data` 参数追加 `-admin-code`，读取 `xna1.` 管理码。Windows 以管理员身份启动 X-Net，在「设备」粘贴管理码，加入并成为管理员。之后管理码只用于恢复，请妥善保管，无需再复制到其他设备。
2. **添加设备**：在管理员设备点「添加设备」，`xni1.` 邀请码会自动复制。在新设备打开 X-Net，点「粘贴并加入」。**默认 5 分钟内可使用一次，设备加入后长期有效**，直到退出或被移除。窗口会显示是哪台设备用了邀请码，不认识的可以立即移除。
3. **多台管理设备**：在设备的「⋯」菜单中选「设为管理员」，不需要管理码。管理员可以添加、移除设备，普通成员不能。
4. **共享局域网**：点「共享网段」，默认只共享给所选设备。选「全部设备（含以后加入的）」后，新加入的设备也能访问，接收方自动接入，可单独关闭。
5. **无人值守的电脑**：在「设置」安装 Windows 开机服务，重启后无需登录即可连接，桌面端也不再需要管理员权限。详见 [Windows 服务说明](SERVICE.md)。

Linux 启动 `x-net daemon` 后使用 `x-net mesh join -` 从标准输入导入，管理员可运行 `x-net mesh invite` 生成邀请。

**断线、移除和换地址**：加入时网络中断，用同一份码重试即可，不会重复占用名额。被移除的设备直接粘贴新邀请就能重新加入。Hub 更换 IP、域名或端口后，在每台设备的「⋯ → 更改 Hub 地址」填写新地址，或粘贴新地址生成的任意邀请码，本机身份和授权不变。

**关闭后再打开**：同一 Windows 账户下，客户端会恢复已加入的网络、虚拟地址、设备名和网段授权，多设备网络默认随客户端启动。

每个 Hub 最多 17 台设备，成员可以访问彼此虚拟 IP 上开放的服务。「设置 → 高级选项 → Hub 管理」用于重置管理码或用管理码远程管理 Hub，仅输入管理码不会让本机加入网络。从旧版升级时沿用原来的 `hub.json` 和端口，成员、虚拟地址和网段授权都会保留，原 `xnh1.` 永久组网码已停用。设为管理员和显示邀请使用者需要先升级 Hub。详见[多设备组网指南](MESH.md)。没有 Hub 时也可以手动组网，两种方式共用虚拟网卡，同时只能启动一种。

## 从旧版双端网络升级

原 A/B 双端网络（`xn1.`、`qn1.` 邀请码，10.88.0.x）已移除，两台电脑也使用多设备网络。

1. 升级 Hub，沿用原来的 `hub.json`、地址和端口。启动参数中的 `-overlay` 会被忽略，不影响启动。升级后双端连接会断开，已有的多设备成员不受影响。
2. 在每台电脑上升级 X-Net。装过双端开机服务的电脑，先在「设置」点「卸载服务」。
3. 第一台粘贴 `xna1.` 管理码，另一台粘贴「添加设备」生成的 `xni1.` 邀请码。虚拟 IP 变为 10.89.0.x，请更新远程桌面等处保存的地址。
4. 重新共享需要的网段。对方会自动接入，两边网段相同时见下文「两边网段相同」。

本机保存的旧邀请码会保留到加入多设备网络为止，在此之前仍可退回旧版本。`hub.json` 中的旧凭据原样保留，但新版 Hub 不再接受。

## 1. 创建或升级 Hub

选择各设备都可访问的可信服务器。将 hub.example.com 替换成实际 IP 或域名。示例使用 TCP 16004，须能直接到达 X-Net 的 TLS 服务。同时放行 UDP 16005，设备用它获取公网地址并尝试直连，未放行时只经 Hub 中继。端口已被其他服务占用时，可改用可用端口。Windows 服务器也可使用同一份 x-net.exe 的 hub 子命令。

在 Linux x64 的私有工作目录运行以下命令。

```sh
chmod +x ./x-net
./x-net hub -host hub.example.com:16004 -data ./hub.json -admin-code
./x-net hub -host hub.example.com:16004 -data ./hub.json -listen :16004
```

第一条 hub 命令生成或显示管理码，只在私有终端使用。第二条 hub 命令需保持运行。Hub 端不需要虚拟网卡。客户端不需要手动配置端口映射。

源码 deploy 目录包含 systemd 单元与环境变量模板。安装时将 Linux 程序放在 /usr/local/bin/x-net，模板配置好公网地址后存到 /etc/x-net-hub.env，单元放到 /etc/systemd/system，运行 systemctl daemon-reload 和 systemctl enable --now x-net-hub。此方式使用独立的 /var/lib/x-net-hub/hub.json。服务启动后可用以下命令在服务器私有终端读取管理码。

```sh
. /etc/x-net-hub.env
/usr/local/bin/x-net hub -host "$XNET_PUBLIC" -data /var/lib/x-net-hub/hub.json -admin-code
```

`hub.json` 是全部成员资格的唯一来源，请在加入或移除设备后备份。备份可在 Hub 运行时执行，不会覆盖已有文件。

```sh
./x-net hub -data ./hub.json -backup ./hub-backup.json
# 恢复：先停止 Hub，恢复后用原来的 -host 启动
./x-net hub -data ./hub.json -restore ./hub-backup.json
```

备份含管理码和 Hub 私钥，请离线保管。恢复时当前文件会改名保留。备份之后加入的设备需重新加入，备份之后移除的设备会恢复，请核对成员列表。

设备从 10.89.0.1 起依次获得虚拟 IP，请预留 10.89.0.0/24。换物理网络、重启或改名不会改变虚拟 IP。

## 2. 设备之间直接互访

- Windows x64 桌面端由 MyGo 的 `ui.View` 原生绘制，无需 WebView2。以管理员身份启动 x-net.exe，或安装开机服务后以普通权限使用。
- Linux x64 需要 /dev/net/tun、CAP_NET_ADMIN 和 iproute2。前台运行 `./x-net daemon`，另开同用户终端执行 `./x-net mesh join -`，从标准输入传入邀请码。系统 ICMP 检测依赖 /usr/bin/ping，X-Net 隧道探测可独立运行。
- 在「设备」点击虚拟 IP 可复制，点击「测试连接」或运行 `x-net check 虚拟IP`，分别查看本次 X-Net 隧道往返延迟和系统 Ping 结果。没有共享网段时，也能使用对方允许的服务。

例如在 PowerShell 中验证另一台设备。最后一条仅在对方已提供并允许远程桌面时使用。

```powershell
.\x-net.exe status
.\x-net.exe peers
.\x-net.exe check 10.89.0.2
mstsc /v:10.89.0.2
```

虚拟地址受对方服务监听配置和系统防火墙约束。只监听 127.0.0.1 的应用不会自动对外提供服务。ICMP 被拒绝时请同时核对实际需要的服务。X-Net 不修改防火墙、物理网卡和默认上网路由。

## 3. 可选的局域网共享

### 访问另一私有网段的目标

1. 确认公司电脑（如 192.168.30.25）能访问服务器 192.168.40.17 的必要服务。X-Net 会列出可用网卡直连的私网、活动路由表中的 IPv4 私网路由与下一跳。Linux 读取主路由表。列表最多 256 项，候选不自动授权，不代表所有目标可用。
2. 在公司电脑的「设备」中，点家里电脑一行的「共享网段」，输入 192.168.40.17 即可单独共享一台设备（/32）。如有授权共享整个网段，可选择 192.168.40.0/24。即使只有默认网关了解去往目标网段的路径，也能手动添加目标。默认路由不会被共享。
3. 家里电脑自动接入，显示「已接入」后直接访问原 IP。
4. 双方可点「验证服务」检查授权范围内的单个 IP 和真实 TCP 端口，只建立连接，不发送应用数据。公司端检查本机路径，家里端检查隧道。成功表示端口能建立连接，不代表业务登录成功。反向共享步骤相同。

### 两边网段相同

家里和公司都用 192.168.40.0/24 时，家里电脑会显示「本机路由冲突」。点「换个网段访问」并确认建议的网段，例如 10.201.40.0/24。之后家里访问 10.201.40.17 到达公司服务器，192.168.40.17 仍是家里的设备。映射只影响本机，公司电脑无需修改。两台设备共享了相同网段时也这样处理。

```powershell
# 公司电脑，10.89.0.1 是家里电脑
.\x-net.exe mesh share 10.89.0.1 192.168.40.0/24
# 家里电脑，10.89.0.2 是公司电脑，无冲突时
.\x-net.exe probe 192.168.40.17 443
# 网段相同时
.\x-net.exe mesh map 10.89.0.2 192.168.40.0/24 10.201.40.0/24
.\x-net.exe probe 10.201.40.17 443
# 取消映射
.\x-net.exe mesh map 10.89.0.2 192.168.40.0/24 off
```

共享端的用户态协议栈代为建立 TCP/UDP 连接，目标看到共享端的内网地址。子网 Ping 由共享端运行系统 Ping，核实目标应答后回送 ICMP Echo。每秒最多 8 次、4 个并发，返回 TTL 为代理值，不支持 traceroute、广播发现、分片 ICMP 或任意 IP 协议。未安装 X-Net 的主机无需修改配置，也不自动获得访问另一侧的路由。

### 保存授权与服务

共享、关闭接入和映射都会保存，重启后恢复，修改时不断开其他连接。对方离线或撤销共享时移除对应临时路由。Windows 关闭窗口默认最小化到托盘，彻底退出请使用托盘菜单。

「登录 Windows 后启动」以当前用户权限打开桌面。若需要登录前联网，请以管理员身份选择「安装服务」，详见 [Windows 服务说明](SERVICE.md)。

### 直连与中继

设备通过已加密的 WireGuard 隧道交换临时 ICE 凭据及候选地址。连通性检查成功后，业务包直接走 UDP。直连断开时自动回退到 Hub 中继，可能有数秒中断。「设备」页及 status 的 Path 显示 direct 或 relay。NAT 类型、系统网络策略或 UDP 不可达都可能限制直连，未直连时「设备」页会在该设备下方说明原因，status 中对应 PathReason。

Hub 已内置 STUN 地址发现，默认监听与 -listen 相同地址的 UDP 16005，可用 -stun 地址:16005 指定或 -stun off 关闭。以前另行运行 x-net-stun 的服务器可继续使用，端口被占用时 Hub 只记录提示，也可停用 x-net-stun 后重启 Hub 改用内置服务。客户端使用实际连接到的 Hub IPv4 地址，Hub 填 IP 或域名均可。启动前可用 XNET_STUN=主机:端口 覆盖，设置 XNET_STUN=off 可关闭 STUN。自建中继（x-net-relay）仍需另行运行 x-net-stun。设置 XNET_RELAY_ONLY=1 可仅使用中继。Windows 系统服务采用其自身环境。地址发现进程不读取 Hub 身份文件。

### 连接异常时

在「设置 → 关于」点「导出诊断信息」，或运行 `x-net diagnose [文件]`。报告包含当前状态和最近的运行日志，例如中继断开、直连切换和路由冲突，含设备名、虚拟 IP 和 Hub 地址，不含密钥和邀请码。日志 `x-net.log` 保存在配置目录，每份最大 1 MB，保留两份。开机服务的日志保存在服务目录，导出时自动读取。Hub 把设备加入、退出和移除写到标准错误，使用 systemd 时可用 `journalctl -u x-net-hub` 查看。

## 4. AI 调度与虚拟 IP 配对

Windows 包含 Agent CLI X 0.0.31，首次使用会在本机释放并校验组件。Linux 使用 PATH 中的 agent-cli-x。现有配对保留原地址与权限。加入 X-Net 不自动授予远程操作权限，也不自动启动 Agent CLI X 服务。

On Linux, prefer a trusted regional mirror when installing `agent-cli-x` on your `PATH`. Use the publisher's release if needed. [Official Agent CLI X releases](https://github.com/Fracizz/agent-cli-x/releases)

### 在桌面上配对

两台电脑加入同一网络后，分别打开「AI 调度」。

1. 在**被连接的电脑**上点「生成配对码」，阅读权限说明，确认授权后点「复制配对码」。通过可信的私密渠道交给对方，保留窗口方便核对。
2. 在**发起连接的电脑**上点「粘贴配对码」。确认设备名称和两边的核对码一致，再点「确认连接」。设备别名已自动填写，可以直接使用。
3. 在「已配对设备」中点「验证连接」检查当前授权，点「查看命令」获取使用该别名的示例。已有配对可直接点「读取已配对设备」。

**配对码可重复使用，持码人能按服务账户的权限执行命令、读写文件。** 每次生成都会新增独立授权，直到在被连接电脑的「管理授权」中按编号撤销。请勿公开或发给 AI，传递后清理剪贴板。撤销会影响使用该码的所有电脑，不会停止服务或删除对方的配对记录。

确认授权后会按需启动 Agent CLI X 后台服务。首次初始化时监听本机 X-Net 虚拟 IP 的 47821 端口，已有服务沿用原配置。退出 X-Net 不会停止该服务。重启电脑后如服务未运行，可在「管理授权」中点「启动本机服务」。

### 通过命令行配对

先确认对端的 Agent CLI X 服务已按授权运行，且其监听地址允许从虚拟 IP 访问。若已有正确配对，直接沿用。新增配对时，先在对端运行 `x-net.exe ai fingerprint`，通过可信渠道核对指纹。在本机将独立的 Agent CLI X 令牌通过标准输入传给下列命令，例如从私密凭据管理工具的输出管道传入。用完整指纹替换示例。要使用其他端口，将端口号作为最后一个参数。

```powershell
.\x-net.exe ai pair-mesh 10.89.0.2 office sha256:完整指纹
```

该命令要求 10.89.0.2 在线，使用默认端口 47821 注册为 office。普通 ai 子命令沿用原有执行权限和工作区约束。用实际工作区替换 work。

```powershell
.\x-net.exe ai --json peer list
.\x-net.exe ai --json info office
.\x-net.exe ai --json exec office --timeout 60 "hostname"
.\x-net.exe ai put office ./report.txt work:report.txt
.\x-net.exe ai get office work:report.txt ./received.txt
.\x-net.exe skill
```

网络 CLI 通过本机命名管道或 Unix 套接字控制已运行的桌面或 daemon。请使用同一用户和权限级别。命令说明见 `x-net --help`、SKILL.md。桌面「AI 调度」可按需读取最多 50 台设备并复制命令。

## 5. 信任与验证边界

- 请保管好 Hub 身份文件及管理码。邀请码过期或用完即失效，泄露时可在「设备」撤销，并移除不认识的设备。管理码泄露时，在「Hub 管理」重置并撤销全部管理员，核对成员并移除未知设备。若整个身份文件泄露，请使用新身份文件重新建网。
- Hub 采用 TLS 1.3 和邀请码内固定的证书指纹。Hub 是可信的公钥分发者，可见设备名、公钥和在线状态，看不到网段共享。WireGuard 私钥只在设备上生成和保存。客户端以证书指纹识别 Hub，证书过期不影响已加入的设备。此前版本的客户端仍会检查五年有效期，请在到期前升级。
- 通过隔离 Linux 网络验证了真实 TUN、系统和 CLI 双向 Ping、TCP/UDP、Agent CLI X 虚拟 IP 配对与执行、文件往返、子网授权和撤销、路由冲突与退出后恢复。原生窗口通过 MyGo 测试器连接隔离网络中的测试进程。
- Windows x64 已交叉编译，主程序未做代码签名。首次入网会释放签名 Wintun 组件到 Program Files 下的 X-Net-Wintun-0.14.1-x64。退出后保留驱动和组件缓存。开机服务的升级、回滚和卸载已通过真实的 Windows 服务管理器测试，测试不创建虚拟网卡。开机服务配合 Wintun 的重启后联网及异地链路仍需真机验收，应检查接入前后的 Get-NetRoute、双向服务、网络切换和退出清理。

## 6. 源码构建与验证

使用 Go 1.27.3、Bash 和 MinGW-w64 的 `x86_64-w64-mingw32-windres`。构建脚本会从图标、清单和版本信息生成 Windows 资源。工具路径不同可用 `WINDRES` 环境变量指定。

Install build prerequisites from your package manager's configured regional repositories when available. For Go modules, use your network's trusted regional module proxy via `GOPROXY`. If a regional source is unavailable or lacks the required version, use the upstream package repository or Go's default proxy settings for that dependency.

```sh
go mod verify
go test -race ./...
go vet ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...
./build.sh
python3 tests/windows_startup.py ./dist
python3 tests/smoke.py ./dist/x-net
python3 tests/netns.py ./dist/x-net
go test -c -o /tmp/xnet-ui.test .
XNET_TEST_PIPE=/tmp/xnet-ui.test XNET_TEST_ICMP=1 XNET_TEST_NAT=1 python3 tests/routed.py ./dist/x-net
```

routed.py 使用隔离网络命名空间模拟多跳路由、冲突映射、撤销与清理。开启 XNET_TEST_NAT=1 需要 slirp4netns 1.3，改成 XNET_TEST_DIRECT=1 可测试同一局域网直连。Windows 上在管理员终端设置 XNET_TEST_SERVICE=1 后运行 `go test -run TestServiceUpgrade .`，会用临时名称注册服务，验证升级和回滚后删除。需用指定的 IP 和 UDP 端口验证公网地址发现时，运行 python3 tests/stun.py IP 端口。smoke.py 使用独立临时配置，需要 Agent CLI X。netns.py 验证管理员入网、单次邀请、三台设备互联、权限变更和重启恢复，默认只走中继，设置 XNET_GROUP_DIRECT=1 可测试直连。它需要创建 Linux 网络命名空间及 TUN 的权限、iproute2、ping、unshare、nsenter。使用 `go test -c -o /tmp/xnet-ui.test .` 构建测试程序。运行 netns.py、routed.py、mesh.py 时同时设置 `XNET_TEST_PIPE=/tmp/xnet-ui.test` 和 `XNET_SCREENSHOTS` 为已有输出目录，可以通过 MyGo 原生控件操作隔离网络、设置映射和管理 Hub，此时 netns.py 也需要 Agent CLI X。单独测试页面可用 `XNET_NATIVE_SHOTS=/tmp go test -count=1 -run TestNativePages .`。
