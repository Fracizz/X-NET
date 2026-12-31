# X-Net Windows 开机服务

开机服务让电脑在登录 Windows 前就连接 X-Net，适合无人值守的电脑，默认关闭。支持 Hub 多设备网络，不支持手动组网。「登录 Windows 后启动」只启动当前用户的桌面程序，两者可以独立设置。安装服务不会启动 Agent CLI X 远程执行服务。

## 安装与使用

Get the Windows package using the [installation guide](README.md#installation).

1. 以管理员身份运行 X-Net 并加入 Hub 网络，确认设备在线。
2. 在「设置 → Windows 开机服务」点击「安装服务」并确认。服务接管本机身份、虚拟 IP 和网段授权，桌面端不再保留副本。
3. 之后照常在「设备」中添加设备、共享网段、改名或退出网络，操作会转交给服务。日常使用不再需要以管理员身份启动 X-Net。
4. 卸载服务时，当前的身份和授权会交还桌面端，无需重新加入。

命令行安装前，先从托盘完全退出 X-Net，再以管理员身份运行 `.\x-net.exe service install`。安装后 `x-net mesh ...`、`status`、`check`、`ping`、`probe` 和 `diagnose` 直接由服务处理。服务异常退出时由 Windows 自动重启，网卡尚未就绪时会自动重试。

服务的控制管道只允许 SYSTEM、管理员和安装服务的账户使用，拒绝远程机器连接。服务只接受多设备网络命令，不能执行任意命令。身份和授权存放在下述专用目录，由 DPAPI 按机器范围加密。

查看或卸载服务：

```powershell
.\x-net.exe service status
.\x-net.exe service uninstall
```

请使用安装服务的管理员账户卸载。若该账户不可用，先由其他管理员设备移除这台设备。停止服务或关闭电脑不会撤销下次开机的连接。

## 升级

Get the new Windows package using the [installation guide](README.md#installation).

更新 `x-net.exe` 后，以管理员身份运行它，在「设置 → Windows 开机服务」点「升级服务」，或运行 `.\x-net.exe service upgrade`。版本不一致时「设备」页会提示。

- 身份、虚拟 IP、授权和服务注册保持不变，网络中断几秒。升级由临时系统服务完成，通过 X-Net 远程连接到这台电脑时也可以升级，当前会话断开不影响升级，稍后重新连接即可。
- 新版本须能响应、启动网络并重新连接 Hub（以升级前的状态为准）。45 秒内未达到时自动恢复原版本和原配置，并显示原因。
- 升级过程不能中途停止。如果提示仍在后台进行，请稍后用 `service status` 查看。

## 旧版双端服务

双端网络已移除。以前安装的双端服务运行的是当时的程序副本，升级桌面端不会停止它。「设备」和「设置」会提示该服务尚未卸载，卸载前不能加入多设备网络。卸载会清除它保存的邀请码和授权，之后请用 `xni1.` 邀请码加入，再重新安装服务。

## 权限和数据

- 服务注册名为 XNetTunnel，显示名为 X-Net Tunnel，使用 LocalSystem 身份。安装、升级和卸载需要管理员权限。升级期间会短暂出现 XNetTunnelUpgrade 服务，完成后自动删除。
- 服务文件位于系统 Program Files 下的 X-Net Tunnel 目录。该目录仅允许 SYSTEM 和管理员访问。服务不接收 Hub 管理码。运行日志也保存在这里，不含密钥，卸载时一并删除。
- 接入网段只有在对方在线且仍共享同一网段时才激活。系统服务访问内网时使用机器级网络环境，用户登录后才建立的 VPN 等路径可能尚不可用。首次部署请实测登录前后的连接与路由。
