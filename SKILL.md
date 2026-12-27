---
name: x-net
description: 管理 X-Net 多设备和双端网络的虚拟 IP 和已授权的私网路由。通过 Agent CLI X 调度已配对设备。
---

# X-Net

Windows 桌面使用 `.\x-net.exe`。命令行优先使用 `.\x-net-cli.exe`，终端会等待命令完成并返回退出码。单独下载的 `.\x-net.exe` 仍支持子命令和管道。Linux 使用 `./x-net`。下文命令假定 x-net 在 PATH 中。

先运行 `x-net status` 和 `x-net peers`。Mesh.Running 为 true 时，使用多设备命令。否则先核实用户选择的模式，避免覆盖已有设备身份或中断活动连接。

## 多设备模式

- 用 `x-net mesh status` 查看 VirtualReady、Problem、Relays 和 Peers。按明确指定的虚拟 Address 和指纹定位设备，确认 Online 与 Path。只在授权范围内用 `x-net check IP 指纹` 验证在线设备。TunnelMS 大于 0 表示本次隧道往返成功，PingOK 表示收到系统 ICMP 回应。仅检查 ICMP 时用 `x-net ping IP`。
- 使用 Hub 时，按授权运行 `x-net mesh join -`，从标准输入读取一行 xni1. 邀请码，或在获准取得管理权限时读取 xna1. 管理码。管理员可用 `x-net mesh invite` 生成默认 5 分钟单次邀请，设备加入后长期有效。用 `x-net mesh invitations` 查看剩余次数，按授权用 `x-net mesh revoke ID` 撤销。不要把邀请码或管理码放在命令参数、日志或聊天中。Managed 为 true 时，成员由 Hub 自动同步，按授权用 `x-net mesh rename NAME` 修改本机名称。退出并清除身份和授权用 `x-net mesh leave`。加入时连接中断可用同一份码重试。Hub 更换地址后按授权运行 `x-net mesh hub HOST:PORT`，只接受证书指纹相同的原 Hub。Windows 开机服务运行多设备网络时，这些命令由服务处理。
- 手动模式按授权运行 `x-net mesh init NAME 10.89.0.N`、`x-net mesh card`、`x-net mesh add -`、`x-net mesh relay add -`、`x-net mesh up`。设备卡与私密中继码均从标准输入导入。对方身份应独立核对。不得在日志和聊天中输出中继码、令牌或私钥。
- `x-net mesh share PEER_IP CIDR` 只授权该设备，接收方默认自动接入，核对 Offered 和 Active 即可。`x-net mesh share all CIDR` 会授权全部设备和以后加入的设备，仅在用户明确要求时使用，用 `unshare all` 撤销。共享方用 unshare 撤销授权。接收方用 drop 关闭该网段，重启后仍保持关闭，按授权用 `x-net mesh accept PEER_IP CIDR` 重新启用。手动模式移除用 `x-net mesh remove PEER_IP`。成员与授权可在线更新，修改中继会重连。用 RouteProblems 定位未接入原因。down 会取消自动启动并保留已保存授权。
- 网络在线不代表已授权执行任务。获准进行 Agent CLI X 配对时用 `x-net ai pair-mesh IP NAME sha256:完整指纹 [端口]`。对方的 Agent CLI X 指纹与组网公钥指纹独立，令牌走标准输入。任务和文件命令见下文。

## 双端模式

- Phase=online 表示加密握手成功，VirtualReady 与 PeerReady 分别表示本机和对端虚拟网卡就绪。网络有问题时查看 Problem。用 `x-net check 对端虚拟IP` 分别检查本次隧道往返和系统 Ping。用 `x-net ping` 只检查系统 ICMP。未收到 ICMP 回应时，结合获准的实际服务判断连通性。
- 仅按授权执行 `x-net join NAME -`。邀请码从标准输入读取，不发到聊天、命令行参数或日志。A、B 两端各用自己的邀请码。标准模式自动配置临时网卡和对端 /32。仅需共享、不接入时可运行 `x-net daemon --userspace`。
- 两台客户端互访直接用 Address 和 PeerAddress，不需要共享其他地址。Shared 是本机授权，Offered 是对端提供，Accepted 是本机请求，Active 是已添加的子网。仅按明确授权执行 `x-net share CIDR`、`x-net accept CIDR`。单台设备可用 /32。变更会短暂重连，需轮询 status 核实。Candidates 中 Gateway 是静态或动态路由下一跳，候选不代表授权或连通。若地址冲突可按授权使用 x-net accept 原CIDR 映射CIDR，核对 Mappings 和 Active，实际访问使用映射地址。仅对已获授权的单个已共享或已接入目标运行 x-net probe IPv4 TCP端口，查看 Reachable。Path 为 direct 或 relay。
- 用 `x-net unshare CIDR`、`x-net drop CIDR` 撤销分享或接入。`x-net disconnect` 清空桌面授权，普通退出保留用户明确选择保存的授权。Windows 服务状态使用 x-net service status，安装和卸载须用户明确授权。不要自行修改现有防火墙或覆盖冲突路由。
- 用 `x-net ai --json peer list` 查已有配对，再用 `x-net ai --json info NAME` 核对工作区。组网邀请码和 Agent CLI X 令牌独立。获准新增配对时，核对对端 `x-net ai fingerprint` 输出，再将独立令牌通过标准输入传给 `x-net ai pair NAME sha256:完整指纹 [端口]`。默认端口为 47821。遇到指纹冲突或权限拒绝时停止，不自动重新登记。
- 按授权使用 `x-net ai --json exec NAME --timeout 60 "hostname"`、`x-net ai job list NAME`。文件传输使用 `x-net ai put NAME LOCAL WS:path` 和 `x-net ai get NAME WS:path LOCAL`。遵守工作区权限和输出限制，其他用法见 `x-net ai skill`。
