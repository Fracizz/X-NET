# X-Net 0.7.0-beta.3 多设备组网

## 通过管理员邀请加入 Hub 网络

**邀请码默认 5 分钟内可用一次。设备加入后，成员资格长期有效，直到主动退出或被管理员移除。** 离线、重启、邀请码过期、撤销邀请或重置管理码均不影响已有成员资格。

### 启动和升级

升级 Hub 与客户端，沿用原身份文件和端口。先备份身份文件，在服务器私有终端用真实地址和路径运行以下命令。第一条读取管理码，第二条启动服务。已有新版服务时仅需第一条。

```sh
./x-net hub -host hub.example.com:16004 -data ./hub.json -admin-code
./x-net hub -host hub.example.com:16004 -data ./hub.json -listen :16004
```

旧版 `xnh1.` 永久组网码和 `-group-code` 已停用。原有设备保留身份、地址和各自的网段授权，初始均为普通成员。Hub 不会因网络为空而授予首个请求者管理权限。管理员丢失设备时，可从服务器重新读取管理码并核对、移除丢失的设备。管理码可管理整个 Hub，包括双端网络，切勿发给普通成员。

### Windows 桌面

1. 以系统管理员身份启动 X-Net。首台管理电脑在「概览」粘贴 `xna1.` 管理码，直接入网并成为管理员。其他管理电脑也可这样加入。已有成员用「Hub 管理 → 导入管理码」升级权限，保留原设备身份。单独使用「输入管理码」仅打开管理会话。
2. 管理员在「概览」点「邀请设备」，选择 5 分钟、30 分钟、1 小时或 24 小时，允许 1 至 16 台设备使用。生成的 `xni1.` 码只显示一次。新设备在「概览」粘贴后直接成为普通成员。请仅通过可信渠道分享。
3. 「Hub 管理 → 管理当前网络」可查看剩余次数和到期时间，撤销或重新生成邀请。重新生成会立即停用原邀请。有效邀请最多同时保留 32 份。用户退出、被移除或失去管理权限后，其设备签发的未使用邀请失效。
4. 在成员行点击「取消管理员」可撤销其管理权限，点击「移除」可注销设备。仍持有效管理码者可以重新取得管理权。管理选项中的「重置管理码」使旧管理码及未使用的邀请失效，保留管理员设备权限。「重置并撤销全部管理员」还会将所有管理员设备降为普通成员，包括本机。请保存新管理码并按需重新导入。
5. 成员可访问彼此虚拟 IP 上开放的服务。网段共享须由设备单独授权，管理员也不能替其他设备开启共享。重命名只影响显示，可通过虚拟地址和公钥指纹区分同名设备。

### Linux 和命令行

先启动 `x-net daemon`，在另一终端运行。凭据从标准输入读取，请保护好文件和终端输出。

```sh
x-net mesh join - < admin-code.txt     # 管理设备加入，已有成员可原地升级
x-net mesh invite                      # 默认 5 分钟、1 次
x-net mesh invite 30 3                 # 30 分钟内可加入 3 台设备
x-net mesh invitations                 # 只显示 ID、到期时间和剩余次数
x-net mesh revoke INVITATION_ID
x-net mesh join - < invitation.txt     # 在受邀设备上执行
x-net mesh status                      # Managed 显示是否由 Hub 管理，Admin 显示本机角色
x-net mesh rename 办公室
```

管理设备用 `x-net mesh manage status` 查看成员。将成员 Key 的 32 字节按顺序编码为 64 位小写十六进制，使用 `mesh manage demote-公钥` 降为普通成员或 `mesh manage remove-公钥` 移除。重置管理码可用 `mesh manage rotate-admin`，同时撤销所有管理员用 `mesh manage rotate-revoke`。这两条命令返回的 Invite 字段包含新管理码。

### 状态与连接诊断

- 「最后在线」取自设备最近一次成功同步，Hub 合并写入记录，重启后显示时间可能落后约一分钟。移除设备后 Hub 断开其中继，其他设备在同步时撤下直连与授权。无法访问 Hub 时，直连撤销可能会延迟。
- 概览显示延迟、流量与速率。在 `mesh status` 中可通过 `RouteProblems` 查看已接受的网段未生效的原因，用 `Active` 确认已接入范围。
- 在已授权网段旁点击「验证服务」，或运行 `x-net probe 192.168.252.17 443`。只检查指定目标的 TCP 连接。结果中 `local` 表示共享端本机路径，`tunnel` 表示接入端隧道路径。成功建连不能证明业务登录可用。

### 连接与退出

- Hub 从 10.89.0.1 至 10.89.0.17 分配地址，请预留 10.89.0.0/24。设备会自动启动、同步成员，使用同一端口的 TCP 中继并尝试 ICE 直连。成员列表约每 4 秒刷新一次。设备新增、退出和改名按成员同步。
- 通过「⋯ → 停止网络」或 `x-net mesh down` 暂停并取消自动启动，用「启动网络」或 `x-net mesh up` 恢复。在线时通过「⋯ → 退出网络」或 `x-net mesh leave` 注销、释放地址并清除该网络的本机身份和授权。重新加入会创建新身份。Hub 不可达或设备已被移除时可用 `x-net mesh forget` 仅清理本机，服务器记录需由管理员另行移除。
- 多设备 Hub 的身份单独保存在 X-Net 配置目录的 `hub-network` 子目录。已配置手动网络的设备需先停止手动网络，退出 Hub 后原手动配置仍在。双端网络和开机服务要先断开或卸载。

## 手动组网

每台电脑自己保存身份、可信设备和网段授权。可直连的设备互相交换设备卡后就能运行。双方无法直接通信时，在两台设备上添加同一个 TCP 中继。中继仅转发 WireGuard 密文，能看到连接地址、路由用公钥、时间和流量。中继码持有人可使用该转发服务，请单独保管。

### Windows 上手动连接三台设备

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

### Linux 手动组网和自动化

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

- 每台最多 16 个对端，每个对端支持各 32 条共享和接入。Hub 模式自动同步成员，手动模式通过设备卡互信。两者均不支持级联授权或第三台电脑代转其他节点的路由。每台只应导入可信设备卡。已信任设备可连接本机虚拟 IP 上对它开放的服务。
- 无中继时双方需要可互达的 UDP 地址。初始化会收集本机私网地址，网络变化后手动更新。使用中继时可协商 ICE 直连，公网 UDP 不通可走 TCP。可添加多个共同中继，未直连时会向各个中继发送密文。仅有一台中继且无直连路径时仍依赖该中继。启动客户端前设置 XNET_RELAY_ONLY=1 可以仅使用 TCP 中继。
- 仅支持明确授权的 IPv4 私网目标。网段转发支持 TCP、UDP 和代理 Ping，无二层广播。相同或重叠的接入网段会拒绝。与现有本地路由冲突的共享网段会跳过，冲突解除后自动重试。虚拟网段自身冲突时无法启动。冲突指本机已有相同或更小的网段、包含目标的局域网（前缀长于 /16），或网关位于目标范围内。10.0.0.0/8、192.168.0.0/16 及 VPN 添加的 0.0.0.0/1 等更宽的路由不算冲突，目标网段按最长前缀走隧道，其余流量不变。原 A/B 支持同网段映射和登录前服务，多设备模式暂未提供这两项。
- 电脑开启 sing-box、Clash 等 TUN 代理时，请为中继 IP 添加直连规则。否则中继流量会绕经代理节点，延迟可能从几十毫秒升到一秒以上。
- 成员和网段授权可在线更新，修改中继配置会短暂重连。对方撤销或离线后接入路由会撤下，接收方保留的接入意愿在相同授权再次上线时恢复。需要永久取消时执行 drop。路由在原虚拟网卡上增删。
- 默认用户配置目录下的 X-Net 存放身份，可通过 XNET_HOME 指定。Linux 使用私有文件 mesh.json，Windows 使用当前账户的 DPAPI 文件 mesh.dpapi。不要复制到其他设备或提交到代码仓库。

## 自建中继与复测

在服务器私有目录中执行 `./x-net-relay -host relay.example.com:16006 -listen :16006 -data ./relay.json`，替换为实际公网地址。在私有终端以相同参数加 -code 读取中继码。源码含 deploy/x-net-relay.service 模板。原 A/B Hub 和多设备中继各自运行。不要共享 relay.json。如需轮换，使用新身份文件并重新分发中继码。

用 `XNET_GROUP_TEST=1 python3 tests/netns.py ./dist/x-net` 验证管理员入网、单次邀请、三台设备互联、权限变更和重启恢复。手动模式复测可运行 `python3 tests/mesh.py ./dist/x-net` 和 `XNET_TEST_RELAY=1 python3 tests/mesh.py ./dist/x-net`。`python3 tests/office.py ./dist/x-net` 并行模拟家里访问公司 252 网段的多种路由环境（含 10.0.0.0/8 和 VPN 拆分默认路由），设置 XNET_RELAY_TEST_FILE 可改用已部署的中继。Windows 网卡重建测试需在管理员终端、X-Net 未运行时设置 XNET_TEST_WINTUN=1 后执行 `go test -run TestWintunReplace ./internal/adapter`。公网三端测试需 slirp4netns 和专用中继码文件，运行 `XNET_RELAY_TEST_FILE=/私有目录/relay.txt python3 tests/live_mesh.py ./dist/x-net`。以上 Python 测试均需能创建隔离 Linux 网络命名空间与 TUN 的权限。
