# X-Net 虚拟网卡

标准客户端成功加入 Hub 后创建临时网卡 `X-Net`，MTU 为 1280。双端虚拟 IP 分别使用同一 IPv4 私有 /30 子网内的第一个和第二个主机地址。例如选择 `172.19.18.8/30` 时，本机取 `172.19.18.10/32`，对端取 `172.19.18.9/32`，另一端反过来配置。

`routes` 第一项必须是对端虚拟 /32。此后的可选项是用户接入的 RFC 1918 网段。网段未对齐、相互重叠、与虚拟网段冲突，或与现有路由冲突时拒绝接入。更宽的现有路由（前缀不长于 /16 且短于目标）不算冲突，现有路由的网关按 /32 参与检查。不会替换默认路由或修改系统防火墙。收发仅允许本机虚拟地址与已接入路由之间的 IPv4 报文。

## Linux

需要 `/dev/net/tun`、`CAP_NET_ADMIN` 和支持 JSON 输出的 iproute2。仅从固定系统目录寻找 `ip`，检查全部 IPv4 路由表后独占创建非持久 TUN。仅用 `address add`、`link set` 和 `route add` 配置新接口。关闭、配置失败或进程退出时，内核会随最后一个文件描述符的关闭移除网卡及其路由。

真实网卡测试需在独立网络命名空间内运行。先确保依赖已下载，在项目根目录执行以下命令。该测试需要创建网络命名空间和 TUN 的权限，默认跳过。

```sh
XNET_TEST_TUN=1 unshare -n go test -race -count=1 -v ./internal/adapter
```

测试会先检查命名空间与 PID 1 的不同且仅有环回接口，然后验证冲突拒绝、对端和共享网段的 UDP 数据往返、关闭前后路由表一致。

## Windows x64

以管理员身份运行。关闭时清理所添加的临时路由、地址及虚拟网卡，保留驱动和组件缓存。

Windows 异步移除网卡。启动时优先使用 `X-Net`，若一秒后同名网卡仍在且已断开，依次选择空闲的 `X-Net 2`、`X-Net 3` 或 `X-Net 4`。不会接管、删除或重命名已有网卡。已有客户端或服务持有网卡锁时拒绝重复启动。网卡仍在线或状态不明时最多等待八秒，路由冲突检查始终覆盖所有已有接口。

在没有上述网卡且未运行 X-Net 的 Windows x64 测试机上，用管理员 PowerShell 设置 `$env:XNET_TEST_WINTUN = "1"`，执行 `go test -count=1 -v -run 'TestWintun(Disconnected|Replace)$' ./internal/adapter`，验证断开网卡占名、重复启动、快速重建和退出清理。

程序在首次接入时将内嵌的官方 DLL 和许可证写入 `%ProgramFiles%\X-Net-Wintun-0.14.1-x64`，之后校验文件与内嵌版本逐字节一致。卸载时退出 X-Net 后可删除这个目录。Wintun 驱动可能被其他程序共用。

- [Wintun 官方下载页面](https://www.wintun.net/) 和 [0.14.1 压缩包](https://www.wintun.net/builds/wintun-0.14.1.zip)
- 官方 ZIP SHA-256 为 `07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51`。
- 原包 `wintun/bin/amd64/wintun.dll` 的 SHA-256 为 `e5da8447dc2c320edc0fc52fa01885c103de8c118481f683643cacc3220dafce`。
- [预编译二进制许可](LICENSE-Wintun.txt) 来自原包 `wintun/LICENSE.txt`。
