# X-Net 0.6.0 多设备组网

每台电脑自己保存身份、可信设备和网段授权。可直连的设备互相交换设备卡后就能运行。双方无法直接通信时，在两台设备上添加同一个 TCP 中继。中继仅转发 WireGuard 密文，能看到连接地址、路由用公钥、时间和流量。中继码持有人可使用该转发服务，请单独保管。

## Windows 上连接三台设备

| 设备 | 建议虚拟 IP | 在这台设备上操作 |
| --- | --- | --- |
| 家里电脑 | 10.89.0.1 | 添加公司、NAS 两张卡，分别接入需要的目标 |
| 公司电脑 | 10.89.0.2 | 添加家里电脑，向它共享 192.168.252.17/32 |
| NAS 网关 | 10.89.0.3 | 添加家里电脑，向它共享 192.168.23.42/32 |

1. 以管理员身份打开 x-net.exe，原生桌面窗口无需 WebView2。如已加入 A/B 网络，先保存好原邀请码和授权清单，断开双端网络会清除该模式的已保存入网信息。原开机服务正在接管网卡时，切换前请按 SERVICE.md 处理。多设备模式单独保存配置，原邀请码不能直接导入。
2. 进入「多设备组网 → 创建本机身份」。选择不重复的 10.89.0.1 至 10.89.0.254，确认 10.89.0.0/24 未被现有网络使用。默认本机 UDP 16007 用于直连。每台设备应独立初始化。
3. 点「我的设备卡」，在可信渠道交换 xnp1. 设备卡。双方分别点「添加设备」，核对名称、虚拟地址和公钥指纹后确认。设备卡包含直连地址，不含私钥、中继码或授权。表中的公司与 NAS 如果也需要直接互访，两者还要互换设备卡。
4. 家里与公司分处不同网络时，建议两边都展开「高级连接设置」，点「添加中继」，粘贴单独保管的同一份 xnr1. 中继码。其他需要中继的设备也要添加。无需输入 Hub 管理码。
5. 各端点「启动网络」，等到设备显示「在线，直连」或「在线，经中继」。点击「测试连接」或通过虚拟 IP 访问对方允许的服务。ICMP 受系统策略影响。只需访问对端电脑时，无需再配置网段。
6. 公司电脑在家里电脑这一行点「共享网段」，输入 192.168.252.17。家里电脑在公司电脑这一行核对 192.168.252.17/32 并打开开关。显示「已接入」后，直接访问原 IP 和原服务端口。公司电脑可以位于 192.168.10.0/24，只需它自身有可用路由和服务权限。反向按相同步骤单独授权。目标看到共享端发起的连接。
7. 「随客户端启动」会在下次启动桌面或 daemon 时恢复身份、连接与授权。Windows 登录自启动在「设置」中单独控制。「停止网络」在页面右上角的「⋯」菜单中，会取消自动恢复，保留设备和授权。「移除设备」在设备所在行的「⋯」菜单中，会删除本机对它的授权。若设备遗失，请在所有曾信任它的节点逐一移除它。

## Linux 和自动化

Linux x64 需要 /dev/net/tun、CAP_NET_ADMIN、iproute2 和 ping。保留前台进程 `./x-net daemon`，另开同账号、同权限的终端操作。以下命令假定 x-net 在 PATH。Windows PowerShell 可使用 .\x-net.exe，桌面已启动时无需再开 daemon。

```sh
# 家里电脑
x-net mesh init home 10.89.0.1
x-net mesh card
# 仅交换返回的 Card 字段内容，每个文件一行
x-net mesh add - < office.card
x-net mesh relay add - < X-Net-mesh-relay.txt
x-net mesh up
x-net mesh status
x-net mesh autostart on
```

```sh
# 公司电脑
x-net mesh init office 10.89.0.2
x-net mesh card
x-net mesh add - < home.card
x-net mesh relay add - < X-Net-mesh-relay.txt
x-net mesh up
x-net mesh share 10.89.0.1 192.168.252.17/32
```

```sh
# 家里电脑，等待公司设备 Online 且 Offered 包含目标
x-net ping 10.89.0.2
x-net mesh accept 10.89.0.2 192.168.252.17/32
x-net mesh status
```

PowerShell 导出设备卡可用 `(.\x-net.exe mesh card | ConvertFrom-Json).Card`。导入中继用 `Get-Content -Raw .\X-Net-mesh-relay.txt | .\x-net.exe mesh relay add -`。凭据不要放在命令参数或脚本中。

| 操作 | 命令 |
| --- | --- |
| 公司撤销共享 | `x-net mesh unshare 10.89.0.1 192.168.252.17/32` |
| 家里取消接入 | `x-net mesh drop 10.89.0.2 192.168.252.17/32` |
| 移除公司电脑 | `x-net mesh remove 10.89.0.2` |
| 增删本机直连地址 | `x-net mesh endpoint add IP:PORT` 或 `remove IP:PORT`，更新后重新分发设备卡 |
| 移除中继 | `x-net mesh relay remove HOST:PORT` |
| 停止多设备网络 | `x-net mesh down` |

Windows x64 已内置 Agent CLI X，Linux 需另行安装 agent-cli-x 到 PATH。Agent CLI X 需要独立授权。确认对端 `x-net ai fingerprint` 后，向 `x-net ai pair-mesh 10.89.0.2 office sha256:完整指纹` 的标准输入提供 Agent CLI X 令牌。通过 `x-net ai --json info office` 核对权限。详见 SKILL.md。

## 连接与限制

- 每台最多 16 个对端，每个对端支持各 32 条共享和接入。手动互信，无自动发现、级联授权或第三台电脑代转其他节点的路由。每台只应导入可信设备卡。已信任设备可连接本机虚拟 IP 上对它开放的服务。
- 无中继时双方需要可互达的 UDP 地址。初始化会收集本机私网地址，网络变化后手动更新。使用中继时可协商 ICE 直连，公网 UDP 不通可走 TCP。可添加多个共同中继，未直连时会向各个中继发送密文。仅有一台中继且无直连路径时仍依赖该中继。启动客户端前设置 XNET_RELAY_ONLY=1 可以仅使用 TCP 中继。
- 仅支持明确授权的 IPv4 私网目标。网段转发支持 TCP、UDP 和代理 Ping，无二层广播。相同或重叠的接入网段会拒绝。与现有本地路由冲突的共享网段会跳过，冲突解除后重启网络。虚拟网段自身冲突时无法启动。冲突指本机已有相同或更小的网段、包含目标的局域网（前缀长于 /16），或网关位于目标范围内。10.0.0.0/8、192.168.0.0/16 及 VPN 添加的 0.0.0.0/1 等更宽的路由不算冲突，目标网段按最长前缀走隧道，其余流量不变。原 A/B 支持同网段映射和登录前服务，多设备模式暂未提供这两项。
- 电脑开启 sing-box、Clash 等 TUN 代理时，请为中继 IP 添加直连规则。否则中继流量会绕经代理节点，延迟可能从几十毫秒升到一秒以上。
- 配置变更会短暂重连。对方撤销或离线后接入路由会撤下，接收方保留的接入意愿在相同授权再次上线时恢复。需要永久取消时执行 drop。路由变化时虚拟网卡可能短暂重建。
- 默认用户配置目录下的 X-Net 存放身份，可通过 XNET_HOME 指定。Linux 使用私有文件 mesh.json，Windows 使用当前账户的 DPAPI 文件 mesh.dpapi。不要复制到其他设备或提交到代码仓库。

## 自建中继与复测

在服务器私有目录中执行 `./x-net-relay -host relay.example.com:16006 -listen :16006 -data ./relay.json`，替换为实际公网地址。在私有终端以相同参数加 -code 读取中继码。源码含 deploy/x-net-relay.service 模板。原 A/B Hub 和多设备中继各自运行。不要共享 relay.json。如需轮换，使用新身份文件并重新分发中继码。

本地复测可运行 `python3 tests/mesh.py ./dist/x-net` 和 `XNET_TEST_RELAY=1 python3 tests/mesh.py ./dist/x-net`。`python3 tests/office.py ./dist/x-net` 并行模拟家里访问公司 252 网段的多种路由环境（含 10.0.0.0/8 和 VPN 拆分默认路由），设置 XNET_RELAY_TEST_FILE 可改用已部署的中继。Windows 网卡重建测试需在管理员终端、X-Net 未运行时设置 XNET_TEST_WINTUN=1 后执行 `go test -run TestWintunReplace ./internal/adapter`。公网三端测试需 slirp4netns 和专用中继码文件，运行 `XNET_RELAY_TEST_FILE=/私有目录/relay.txt python3 tests/live_mesh.py ./dist/x-net`。以上 Python 测试均需能创建隔离 Linux 网络命名空间与 TUN 的权限。
