# X-Net 0.7.0-rc.4

## 邀请设备加入 Hub 网络

1. 升级 Hub 和客户端，沿用原来的 `hub.json` 和端口。在服务器私有终端用原来的 `-host` 和 `-data` 参数追加 `-admin-code`，读取 `xna1.` 管理码。首台电脑在「概览」粘贴管理码，自动加入并成为管理员。其他管理电脑可按相同步骤加入。
2. 管理员点「邀请设备」生成 `xni1.` 邀请码，私下交给新设备。**默认 5 分钟内可使用一次，设备加入后长期有效**，直到退出或被移除。普通成员无需审批，不能邀请其他设备。
3. Windows 以管理员身份启动 X-Net，未入网时「概览」默认显示多设备组网，粘贴邀请码或管理码即可加入。Linux 启动 `x-net daemon` 后使用 `x-net mesh join -` 从标准输入导入。管理员可运行 `x-net mesh invite` 生成邀请。
4. 原 `xnh1.` 永久组网码已停用。升级保留原成员、虚拟地址和网段授权。已有成员在「Hub 管理 → 导入管理码」可原地成为管理员。

**关闭后再打开**：同一 Windows 账户下，客户端会读取已加入的网络、虚拟地址、设备名和网段授权。多设备网络默认随客户端启动。若之前手动停止，点击「启动网络」即可恢复，按需重新开启「随客户端启动」。

「Hub 管理 → 输入管理码」默认选择「记住管理码」，通过验证后使用当前 Windows 账户的 DPAPI 加密保存。共用电脑可选「仅本次」。只登录管理的电脑可点「本机加入网络」完成组网。已入网的管理员电脑可以直接用本机身份管理网络。退出管理会删除本机保存的管理码，保留组网身份。

每个 Hub 最多 17 台设备。成员可以访问彼此虚拟 IP 上开放的服务，共享方按设备授权局域网网段，接收方默认自动接入，可单独关闭。请妥善保管管理码。详见[多设备组网指南](MESH.md)。手动组网和双端模式继续可用，各模式共用虚拟网卡，同时只能启动一种。

## 双端模式

以下说明适用于原 A/B 模式，每个 Hub 的双端网络支持两台电脑。加入后两端自动创建临时虚拟网卡，可以用固定虚拟 IP 互相访问。要访问另一台电脑所在局域网的其他设备，再按需共享和接入网段。业务包由 WireGuard 加密。先通过自建 Hub 建立连接，再尝试 ICE / UDP 直连。Windows 桌面支持加密保存授权和可选开机服务。

### 已部署 Hub 的双端入网

1. 在 Windows x64 管理电脑上以管理员身份打开 x-net.exe，进入「Hub 管理 → 输入管理码」，使用单独保管的 xna1. 管理码。管理码内含地址和证书指纹。管理电脑也可以是两台入网电脑之一。
2. 支持多设备的 Hub 先进入「管理选项 → 旧版双端管理」，再分别点击设备 A 和设备 B 的「查看邀请码」。只将每台电脑专属的 xn1. 码给对应使用者。双端入网请使用下方的命令行步骤。不要把管理码给普通用户。
3. 在「旧版双端管理」核对两端设备名、虚拟地址、共享网段、本次上线时间和中继流量。管理页每 5 秒刷新，在线仅表示连接至 Hub，加密握手和网卡就绪请看「概览」。操作完请点「退出管理」，关闭到托盘仍会保留管理会话。
4. 若某端丢失入网码，可在 MyGo 单独重置该端，当前设备断开，旧码失效，虚拟 IP 保留。另一端原码继续有效。系统不提供单独的 Web 管理页面。

## 1. 创建或升级 Hub

选择两端都可访问的可信服务器。将 hub.example.com 替换成实际 IP 或域名。示例使用 TCP 16004，须能直接到达 X-Net 的 TLS 服务。与 QingCode Hub 分开部署，端口已被占用时可改用其他可用端口。Windows 服务器也可使用同一份 x-net.exe 的 hub 子命令。

在 Linux x64 的私有工作目录运行以下命令。

```sh
chmod +x ./x-net
./x-net hub -host hub.example.com:16004 -data ./hub.json -overlay 10.88.0.0/30 -admin-code
./x-net hub -host hub.example.com:16004 -data ./hub.json -listen :16004
```

第一条 hub 命令生成或显示独立管理码，只在私有终端使用。需要直接读取 A、B 码时将 -admin-code 换为 -codes。第二条 hub 命令需保持运行。Hub 端不需要虚拟网卡。客户端不需要手动配置端口映射。

源码 deploy 目录包含 systemd 单元与环境变量模板。安装时将 Linux 程序放在 /usr/local/bin/x-net，模板配置好公网地址后存到 /etc/x-net-hub.env，单元放到 /etc/systemd/system，运行 systemctl daemon-reload 和 systemctl enable --now x-net-hub。此方式使用独立的 /var/lib/x-net-hub/hub.json。服务启动后可用以下命令在服务器私有终端读取管理码。

```sh
. /etc/x-net-hub.env
/usr/local/bin/x-net hub -host "$XNET_PUBLIC" -data /var/lib/x-net-hub/hub.json -admin-code
```

| 位置 | 默认虚拟 IP | 选择 10.93.1.8/30 时 |
| --- | --- | --- |
| A | 10.88.0.1 | 10.93.1.9 |
| B | 10.88.0.2 | 10.93.1.10 |

创建时可用 `-overlay` 选择与两端路由都不重叠的 RFC 1918 私有 IPv4 /30。选择后保存在 Hub 身份文件中。虚拟 IP 固定跟随邀请码位置，换物理网络或重新加入时请使用原码。若要变更虚拟网段，请用新文件名创建新网络并向两端分发新码。

升级原 0.1.0 时，两端和 Hub 均建议换用新程序。沿用原 hub.json 和原端口时默认网段不变，可继续读取 qn1. 格式邀请码。旧客户端缺少虚拟 IP 能力。X-Net 使用新的本地配置目录和 XNET_HOME 变量。

## 2. 两台电脑直接互访

- Windows x64 桌面端由 MyGo 的 `ui.View` 原生绘制，无需 WebView2。以管理员身份启动 x-net.exe 或运行 `.\x-net.exe daemon`。在同一用户的另一个终端运行 `.\x-net.exe join home -`，将 `home` 换成本机名称，再粘贴本机的双端邀请码并回车。
- Linux x64 需要 /dev/net/tun、CAP_NET_ADMIN 和 iproute2。前台运行 `./x-net daemon`，另开同用户终端执行 `./x-net join home -`，从标准输入传入一行邀请码。系统 ICMP 检测依赖 /usr/bin/ping，X-Net 隧道探测可独立运行。
- 通过 Hub 身份验证后，标准客户端自动设置本机虚拟地址和对端 /32 路由。等待另一台电脑加入后，「概览」显示「已连接到」对端名称。点击虚拟 IP 可复制，点击「测试连接」或运行 `x-net check 对端虚拟IP`，分别查看本次 X-Net 隧道往返延迟和系统 Ping 结果。即使两边都没共享网段，仍可使用对端允许的服务。

例如在 A 端的 PowerShell 中验证 B 端。最后一条仅在 B 已提供并允许远程桌面时使用。

```powershell
.\x-net.exe status
.\x-net.exe peers
.\x-net.exe ping
ping 10.88.0.2
mstsc /v:10.88.0.2
```

B 端反向访问时使用 10.88.0.1。虚拟地址受本机服务监听配置和系统防火墙约束。只监听 127.0.0.1 的应用不会自动对外提供服务。ICMP 被拒绝时请同时核对实际需要的服务。X-Net 不修改防火墙、物理网卡和默认上网路由。

## 3. 可选的局域网共享

### 公司电脑在 10 网段，目标在 252 网段

1. 确认公司电脑（如 192.168.10.25）能访问服务器 192.168.252.17 的必要服务。X-Net 会列出可用网卡直连的私网、活动路由表中的 IPv4 私网路由与下一跳。Linux 读取主路由表。列表最多 256 项，候选不自动授权，不代表所有目标可用。
2. 在公司端「共享网段 → 添加网段」输入 192.168.252.17 即可单独共享一台设备（/32）。如有授权共享整个网段，可选择 192.168.252.0/24。即使只有默认网关了解去往 252 网段的路径，也能手动添加目标。默认路由不会被共享。
3. 家里电脑在「我能访问的网段」打开该网段的开关。若家里和公司网段不冲突，使用原 IP。若重叠，确认界面建议的映射或填写其他等长的空闲私有前缀。例如把 192.168.252.0/24 映射为 10.201.252.0/24 后，家里访问 10.201.252.17 到达公司服务器，192.168.252.17 仍留给家里同名设备。撤销时使用原始网段。
4. 双方可点「验证服务」检查授权范围内的单个 IP 和真实 TCP 端口，只建立连接，不发送应用数据。公司端检查本机路径，家里端检查隧道。成功表示端口能建立连接，不代表业务登录成功。反向共享步骤相同。

```powershell
# 公司端
.\x-net.exe share 192.168.252.0/24
# 家里端，无冲突时
.\x-net.exe accept 192.168.252.0/24
.\x-net.exe probe 192.168.252.17 443
# 有重叠时，先 drop 原接入，再按映射地址访问
.\x-net.exe drop 192.168.252.0/24
.\x-net.exe accept 192.168.252.0/24 10.201.252.0/24
ping 10.201.252.17
```

共享端的用户态协议栈代为建立 TCP/UDP 连接，目标看到共享端的内网地址。子网 Ping 由共享端运行系统 Ping，核实目标应答后回送 ICMP Echo。每秒最多 8 次、4 个并发，返回 TTL 为代理值，不支持 traceroute、广播发现、分片 ICMP 或任意 IP 协议。未经安装的主机无需修改配置，也不自动获得访问另一侧的路由。仅共享模式可用 x-net daemon --userspace，不支持接入。

### 保存授权与服务

默认只在会话中授权，变更会短暂重连。对端离线或撤销时移除对应临时路由。Windows 关闭窗口默认最小化到托盘，彻底退出请使用托盘菜单。需要重启恢复时，双方各自在「设置」开启「记住网络并自动加入」和「记住网段授权」。授权和映射按邀请码保存到当前用户的 DPAPI 加密配置，接入只在对端再次通过验证且仍共享相同范围时恢复。主动断开会清除保存的入网信息和授权，改变网络要重新授权。

「登录 Windows 后启动」以当前用户权限打开桌面。若需要登录前联网，请核对授权后以管理员身份选择「安装服务」。服务接管当前保存的网络并独立运行。更换网络或修改授权前须卸载服务，重新加入后再安装。详见 [Windows 服务说明](SERVICE.md)。

### 直连与中继

两个 0.4.0 及以上版本的客户端通过已配对的 WireGuard 隧道交换临时 ICE 凭据及候选地址。连通性检查成功后，业务包直接走 UDP，Hub 的身份和撤销通道保持在线。直连断开时自动回退中继，可能有数秒中断。Hub 失联仍会触发断线重连。Hub 管理的流量计数只覆盖中继流量。概览及 status 的 Path 显示 direct 或 relay。较旧的客户端继续使用中继。NAT 类型、系统网络策略或 UDP 不可达都可能限制直连。

自建服务器可另行运行 x-net-stun -listen :16005 或 x-net stun -listen :16005。源码 deploy/x-net-stun.service 使用 /usr/local/bin/x-net-stun。客户端默认使用当前 Hub IPv4 的 UDP 16005 做 STUN 地址发现，启动前可用 XNET_STUN=IPv4:端口 覆盖，设置 XNET_STUN=off 可关闭 STUN。设置 XNET_RELAY_ONLY=1 可仅使用中继。Windows 系统服务采用其自身环境。地址发现进程不读取 Hub 身份文件。无需修改 0.3.0 Hub 即可转发本版本握手。

## 4. AI 调度与虚拟 IP 配对

Windows 包含 Agent CLI X 0.0.31，首次使用会在本机释放并校验组件。Linux 使用 PATH 中的 agent-cli-x。现有配对保留原地址与权限。加入 X-Net 不自动授予远程操作权限，也不自动启动 Agent CLI X 服务。

### 在桌面上配对

两台电脑加入同一网络后，分别打开「AI 调度」。多设备组网和双端网络都可以使用。

1. 在**被连接的电脑**上点「生成配对码」，阅读权限说明，确认授权后点「复制配对码」。通过可信的私密渠道交给对方，保留窗口方便核对。
2. 在**发起连接的电脑**上点「粘贴配对码」。确认设备名称和两边的核对码一致，再点「确认连接」。设备别名已自动填写，可以直接使用。
3. 在「已配对设备」中点「验证连接」检查当前授权，点「查看命令」获取使用该别名的示例。已有配对可直接点「读取已配对设备」。

**配对码可重复使用，持码人能按服务账户的权限执行命令、读写文件。** 每次生成都会新增独立授权，直到在被连接电脑的「管理授权」中按编号撤销。请勿公开或发给 AI，传递后清理剪贴板。撤销会影响使用该码的所有电脑，不会停止服务或删除对方的配对记录。

确认授权后会按需启动 Agent CLI X 后台服务。首次初始化时监听本机 X-Net 虚拟 IP 的 47821 端口，已有服务沿用原配置。退出 X-Net 不会停止该服务。重启电脑后如服务未运行，可在「管理授权」中点「启动本机服务」。

### 通过命令行配对

先确认对端的 Agent CLI X 服务已按授权运行，且其监听地址允许从虚拟 IP 访问。若已有正确配对，直接沿用。新增配对时，先在对端运行 `x-net.exe ai fingerprint`，通过可信渠道核对指纹。在本机将独立的 Agent CLI X 令牌通过标准输入传给下列命令，例如从私密凭据管理工具的输出管道传入。用完整指纹替换示例。要使用其他端口，将端口号作为最后一个参数。

```powershell
.\x-net.exe ai pair office sha256:完整指纹
```

该命令取当前对端虚拟地址，使用默认端口 47821 注册为 office。普通 ai 子命令沿用原有执行权限和工作区约束。用实际工作区替换 work。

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

- 请保管好 Hub 身份文件及邀请码。每枚 A/B 双端邀请码可重复使用，同时只允许一台设备在线。持码者可使用对应位置的虚拟 IP 和获准子网。设备码泄露时在客户端重置相应位置。管理码泄露时，在「Hub 管理」重置并撤销全部管理员，核对成员并移除未知设备，同时重置 A/B 邀请码。若整个身份文件泄露，请使用新身份文件重新建网。
- Hub 采用 TLS 1.3 和邀请码内固定的证书指纹。Hub 是可信的公钥分发者，可见设备名、公钥、在线状态和共享范围。临时 WireGuard 私钥只在客户端生成。Hub 证书有效期五年。
- 通过隔离 Linux 网络验证了真实 TUN、系统和 CLI 双向 Ping、TCP/UDP、Agent CLI X 虚拟 IP 配对与执行、文件往返、子网授权和撤销、路由冲突与退出后恢复。原生窗口通过 MyGo 测试器连接隔离网络中的测试进程。
- Windows x64 已交叉编译，主程序未做代码签名。首次入网会释放签名 Wintun 组件到 Program Files 下的 X-Net-Wintun-0.14.1-x64。退出后保留驱动和组件缓存。尚未在 Windows 真机验证原生界面、命名管道、Wintun 及异地链路。此前 Wine 10 命名管道测试超时，go-winio 原始测试也复现。真机验收应检查接入前后的 Get-NetRoute、双向服务、网络切换和退出清理。

## 6. 源码构建与验证

使用 Go 1.27.3、Bash 和 MinGW-w64 的 `x86_64-w64-mingw32-windres`。构建脚本会从图标、清单和版本信息生成 Windows 资源。工具路径不同可用 `WINDRES` 环境变量指定。

```sh
go mod verify
go test -race ./...
go vet ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...
./build.sh
python3 tests/smoke.py ./dist/x-net
python3 tests/netns.py ./dist/x-net
go test -c -o /tmp/xnet-ui.test .
XNET_TEST_PIPE=/tmp/xnet-ui.test XNET_TEST_ICMP=1 XNET_TEST_NAT=1 python3 tests/routed.py ./dist/x-net
```

routed.py 使用隔离网络命名空间模拟多跳路由、冲突映射、撤销与清理。开启 XNET_TEST_NAT=1 需要 slirp4netns 1.3，改成 XNET_TEST_DIRECT=1 可测试同一局域网直连。需用指定的 IP 和 UDP 端口验证公网地址发现时，运行 python3 tests/stun.py IP 端口。smoke.py 与 netns.py 使用独立临时配置，需要 Agent CLI X。netns.py 还需要创建 Linux 网络命名空间及 TUN 的权限、iproute2、ping、unshare、nsenter。使用 `go test -c -o /tmp/xnet-ui.test .` 构建测试程序。运行 netns.py、routed.py、mesh.py 时同时设置 `XNET_TEST_PIPE=/tmp/xnet-ui.test` 和 `XNET_SCREENSHOTS` 为已有输出目录，可以通过 MyGo 原生控件操作隔离网络、核对映射或测试邀请码重置。单独测试页面可用 `XNET_NATIVE_SHOTS=/tmp go test -count=1 -run TestNativePages .`。
