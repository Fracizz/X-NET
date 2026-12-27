# Agent CLI X 集成

`x-net.exe ai pair 别名 sha256:指纹 [端口]` 从当前连接获取对端虚拟 IP，并调用 `peer add`。令牌从标准输入读取，默认端口 47821。其他 `x-net.exe ai` 之后的参数会逐项交给 Agent CLI X，保留标准输入、标准输出、标准错误、JSON 输出和原命令的退出码。可从 `x-net.exe ai --help` 及 `x-net.exe ai help exec` 查看原始帮助。

组网授权和 Agent CLI X 对端授权分开管理。X-Net 不会在加入网络或启动时自动注册对端、安装服务、修改 PATH 或替换用户已有的工具。显式调用的子命令按 Agent CLI X 自身的权限和规则执行。

桌面「生成配对码」经用户确认后使用 `whoami` 读取本机监听地址和指纹。尚未配置时，使用 `init --listen 虚拟IP:47821` 初始化，不使用 `--force`。每次用 `token add xnet-ai-随机编号 --no-relay` 生成独立的长期授权，必要时用 `serve` 启动后台进程。桌面子进程设置 `AGENT_CLI_X_FIREWALL=off`，不修改防火墙。「管理授权」只列出和撤销符合此命名格式的令牌。

配对码包含虚拟 IP、端口、完整的 Agent CLI X 证书指纹和独立令牌。界面显示指纹前 12 位用于两端核对。用户确认后检查完整别名列表并重新核对设备在线状态，使用 `peer add` 验证完整指纹和令牌，令牌仅经标准输入传入。「验证连接」调用 `info`，不执行远程任务。配对码只在点「复制配对码」时写入剪贴板。

桌面通过 `Peers()` 查询已配对设备，仅显示前 50 个名称和操作系统。查询固定执行 `--json peer list`，限制输出为 1 MiB，超时 8 秒。旧版对端缺少缓存时，Agent CLI X 可能联系对端补充系统信息。图形界面没有通用命令执行接口。

Windows x64 内嵌 [Agent CLI X 0.0.31](https://github.com/Fracizz/agent-cli-x)，源文件为 [官方 Windows 发行包](https://github.com/Fracizz/agent-cli-x/releases/download/v0.0.31/agent-cli-x-v0.0.31-x86_64-windows-msvc.zip) 中的 `agent-cli-x.exe`，SHA-256 为 `a739c156fad97ec3a1ad95662d65422dceec934f2361fcd5abac97c20f136356`。首次使用时将其与 [MIT 许可](LICENSE-agent-cli-x.txt) 写入 `%LOCALAPPDATA%\X-Net-agent-cli-x-0.0.31-a739c156fad9`。管理员进程使用 `%ProgramFiles%` 下的同名目录。每次启动前会比对内嵌文件和缓存内容。其他平台从 PATH 查找已有的 `agent-cli-x`。
