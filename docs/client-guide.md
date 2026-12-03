# Oryumo 客户端安装与使用教程

[返回项目首页](../README.md) · [下载桌面客户端](https://github.com/Ele-W/oryumo/releases/tag/desktop-v0.1.1) · [服务端开发说明](../v2/README.md)

本教程对应 **Oryumo Connect 0.1.1 原生桌面预览与 V2 Agent**。Windows / macOS 桌面端通过账户登录并接入当前电脑；Linux 等命令行端通过 Web 签发的一次性登记码接入。旧版 `oryumo-client` 的 `vkey` 不用于 V2。

<a id="connection"></a>

## 一、开始前准备什么

由服务器管理员提供以下信息：

| 信息 | 示例 | 注意事项 |
| --- | --- | --- |
| 管理面 URL | `https://connect.example.com:28090` | 填完整来源，不附加 `/api`、路径或查询参数 |
| Agent 地址 | `connect.example.com:28025` | 格式为 `主机:端口`，不加 `https://` |
| 用户名、密码 | 管理员创建 | Web 与桌面端共用账户；没有默认账户或开放注册 |
| 私有 CA（如有） | PEM 证书文本或证书文件 | 桌面端粘贴 PEM 文本，CLI 传入 `-ca` 文件路径 |
| 公开入口范围 | 如 TCP `31000–31049` | 以服务器实际允许的端口池为准 |

这里的域名、端口都是示例，不是可直接使用的公共节点。管理面和 Agent 是两个入口，端口可以不同。管理面使用 HTTPS；远程 Agent 通道验证 TLS 证书，证书主机名须与连接域名匹配。

本地验证例外：服务端与客户端都在同一电脑时，可以填写 `http://127.0.0.1:8090` 和 `127.0.0.1:8025`。桌面端在高级设置勾选“允许本机回环明文连接”；CLI 加 `-insecure-loopback`。远程连接不使用这个选项。

<a id="windows"></a>

## 二、Windows 桌面客户端

### 使用安装向导

1. 下载 [Windows x64 安装向导](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.1/OryumoConnect-windows-x86_64-setup.exe)。这是 Intel / AMD 64 位版本；当前没有 Windows ARM 桌面发行包。
2. 运行 `OryumoConnect-windows-x86_64-setup.exe`，按向导选择目录并安装。默认位置为当前用户的 `%LOCALAPPDATA%\Programs\Oryumo Connect`，可选择创建桌面快捷方式。
3. 从开始菜单打开“Oryumo Connect”。预编译包已带所需后台，不需要安装 Go、Rust、Node.js 或 WebView2。

![Windows 安装向导的目录选择页，图中使用公开示例目录](screenshots/windows-installer.jpg)

Windows 安装包尚未做 Authenticode 签名。若系统提示来源，请先核对确实来自本仓库 Release；卸载安装版会保留独立的设备配置。当前客户端没有托盘。

### 选择便携版

无需安装时下载 [Windows x64 便携 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.1/OryumoConnect-windows-x86_64.zip)，在资源管理器中完整解压到固定、当前用户可写的目录。保留 `oryumo-connect.exe`、`oryumo-agent.exe`、`desktop-release.json` 和 `COPYING`，双击 `oryumo-connect.exe`。不要直接在压缩软件里运行，也不要只复制窗口程序。

### 登录并接入电脑

![Windows 原生桌面客户端登录界面](screenshots/desktop-windows-login.jpg)

1. 填写管理员提供的“管理面地址”和“Agent 地址”。
2. 填写账户用户名、密码；远程连接关闭回环开发选项。使用私有 CA 时，展开“高级设置”，粘贴完整的 `-----BEGIN CERTIFICATE-----` 到 `-----END CERTIFICATE-----` PEM 文本。
3. 点击“登录”。首次接入时，在“当前设备”中填写一个能辨认的名称，例如“办公室电脑”。
4. 点击“接入此电脑”，等待状态显示“已连接”。然后在“本机隧道”中新建连接，或使用 Web 控制台管理。

桌面端自己完成设备登记，无需先去 Web 创建设备或复制登记码。同一设备已绑定其他账户时，应由原账户解除；确实需要清除本机身份时才使用“本地重置”。

### 关闭、暂停与更新

| 操作 | 实际行为 |
| --- | --- |
| 关闭窗口 | 独立 Agent 继续保持连接；重开需要再次登录 |
| 退出登录 | 清除当前窗口会话，已登记的后台设备继续运行 |
| 暂停本机连接 | 停止这台电脑的连接；使用“重新连接”恢复 |
| 暂停一条隧道 | 只停这一条入口，保留配置和预留 |
| 退出并停止后台 | 确认后停止本机后台并退出窗口 |
| 解除设备 | 撤销服务器设备并清除本机绑定，关联连接会受影响 |
| 本地重置 | 停止连接并清除本机绑定；服务器记录仍保留 |

桌面端 **0.1.1 起**支持顶部“检查更新 → 更新至…”。更新仅选择当前系统和架构，校验发行包 SHA-256 后安装，过程中会短暂中断连接。已绑定后台须由原账户登录后安装；新版窗口启动失败会恢复旧文件。程序目录必须可写。

0.1.0 用户先手动更换完整的 0.1.1 安装包。关窗保留后台不等于系统开机自启：当前 Rust 桌面预览尚未提供自启设置界面，不能套用旧 Wails 版本的设置步骤。

<a id="macos"></a>

## 三、macOS 桌面客户端

### 选择正确架构

在“关于本机”查看芯片：

| 处理器 | 使用方式 |
| --- | --- |
| Apple M 系列 | 首选 [macOS aarch64 DMG](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.1/OryumoConnect-macos-aarch64.dmg)，也提供[便携 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.1/OryumoConnect-macos-aarch64.zip) |
| Intel | 当前未发布 Intel 桌面包；可在 Intel Mac [本机构建](#source)，或编译 CLI Agent |

### 安装并连接

1. 打开 DMG，将 `Oryumo Connect.app` 拖到旁边的“Applications / 应用程序”入口，再从应用程序目录打开。不要直接在只读 DMG 中长期运行；复制完成后可以推出镜像。
2. 也可完整解压 ZIP，把应用放到固定目录。需要当前用户专属位置时使用 `~/Applications`。当前包使用临时签名，尚未完成开发者签名、公证；若系统拦截，先核对发行来源，再按系统“隐私与安全性”的提示处理。不要从应用包内单独搬出 Agent。
3. 填写管理面、Agent 地址、账户和可选 CA，登录后输入设备名称，点击“接入此电脑”。操作名称与上面的 Windows 原生窗口相同。
4. 显示“已连接”后创建隧道，保存并等到“运行中”。

macOS 的设备绑定使用当前用户 Keychain，连接配置位于 `~/Library/Application Support/OryumoConnect`。关窗后后台继续连接，重开窗口需重新登录；注销系统用户或电脑休眠期间不保证连接持续可用。

macOS 应用内更新同样从顶部“检查更新”开始。0.1.0 的临时签名身份可能需要重新登记设备，0.1.1 起更新支持 Keychain 设备身份交接。本文使用 Windows 原生实拍说明共有字段，尚无 Mac 实机截图。

<a id="linux"></a>

## 四、Linux 命令行客户端

当前没有 Linux 原生桌面包或已发布的 Linux Agent 附件，使用 Go 1.26+ 从源码编译。编译时需要网络下载模块，运行 Agent 不需要 Node.js 或桌面环境。

### 编译并首次接入

```sh
git clone https://github.com/Ele-W/oryumo.git
cd oryumo/v2
# 程序与凭据使用独立目录，后续服务也复用同一个凭据文件。
install -d -m 700 "$HOME/.local/bin" "$HOME/.local/share/oryumo"
CGO_ENABLED=0 go build -trimpath -o "$HOME/.local/bin/oryumo-agent" ./cmd/oryumo-agent
```

打开自己的 Web 控制台并登录：

![Web 控制台登录界面](screenshots/web-login.png)

在“设备”中点击“接入设备”，填写名称，系统选择“Linux”，再点击“创建并生成登记码”：

![Web 控制台接入设备表单，截图使用演示电脑](screenshots/web-device.png)

复制弹窗里的一次性登记码，然后运行：

```sh
# 替换为你的真实 HTTPS 地址和 Agent 通道，按提示输入登记码。
"$HOME/.local/bin/oryumo-agent" \
  -server https://connect.example.com:28090 \
  -bridge connect.example.com:28025 \
  -credentials "$HOME/.local/share/oryumo/agent-credentials.json"
```

登记码有效期 10 分钟，仅使用一次，关闭弹窗后不再显示。过期或丢失时，给待登记设备重新生成。已成功登记的 Agent 重启时使用同一凭据文件，不要再创建重复设备。

私有 CA 在同一命令后增加 `-ca /绝对路径/ca.pem`。日常运行也要保留相同的 CA、服务器与 Agent 地址。CLI 凭据固定绑定这两个入口，迁移服务器时不要随意复用原身份文件。

### 配置当前用户的后台自启

先完成前台登记，确认 Web 显示设备在线，再按 `Ctrl+C` 停止前台进程。以下例子使用**用户级 systemd**，只在当前用户会话内运行。

```sh
# 为当前用户建立服务目录，再用文本编辑器创建下面的服务文件。
mkdir -p "$HOME/.config/systemd/user"
```

创建 `~/.config/systemd/user/oryumo-agent.service`，将服务器地址替换成实际值：

```ini
# 当前用户的 Oryumo Agent；设备凭据来自首次前台登记。
[Unit]
Description=Oryumo Agent

[Service]
# %h 由 systemd 展开为当前用户主目录，路径中不保存一次性登记码。
ExecStart=%h/.local/bin/oryumo-agent -server https://connect.example.com:28090 -bridge connect.example.com:28025 -credentials %h/.local/share/oryumo/agent-credentials.json
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
```

如使用私有 CA，在 `ExecStart` 最后追加 `-ca /绝对路径/ca.pem`，文件须对当前用户可读。

```sh
# 只管理当前用户的这一个服务。
systemctl --user daemon-reload
systemctl --user enable --now oryumo-agent.service
systemctl --user status oryumo-agent.service
journalctl --user -u oryumo-agent.service -n 50 --no-pager
```

停止使用 `systemctl --user stop oryumo-agent.service`，取消下次登录自启使用 `systemctl --user disable oryumo-agent.service`。需要系统无人登录时运行的场景，应由管理员配置系统级服务及专用用户；这个用户级示例不自动开启 linger。

<a id="cli"></a>

## 五、Windows / macOS 命令行端

在对应系统安装 Go 1.26+，获取仓库源码后进入 `v2`。不使用图形窗口时，仅需编译 Agent：

Windows PowerShell：

```powershell
go build -trimpath -o oryumo-agent.exe ./cmd/oryumo-agent
# 在 Web 创建设备并取得登记码；不要把码写进命令行。
.\oryumo-agent.exe -server https://connect.example.com:28090 -bridge connect.example.com:28025 -credentials .\data\agent-credentials.json
```

macOS 终端（在目标 Mac 上本机编译）：

```sh
go build -trimpath -o oryumo-agent ./cmd/oryumo-agent
# 使用单独的持久化目录保存这台设备的身份。
mkdir -p "$HOME/Library/Application Support/OryumoCLI"
./oryumo-agent -server https://connect.example.com:28090 \
  -bridge connect.example.com:28025 \
  -credentials "$HOME/Library/Application Support/OryumoCLI/agent-credentials.json"
```

首次登记方式与 Linux 相同。CLI 的前台进程与桌面独立后台是两种运行方式：关闭 CLI 终端可能结束 Agent，需要持续在线时应由系统服务管理进程。不要与桌面后台共用同一个身份文件。

<a id="tunnels"></a>

## 六、创建隧道与实际访问

### TCP：本地网站、SSH、远程桌面

1. 在 Agent 所在电脑确认目标服务可用，例如本地网站已经监听 `127.0.0.1:3000`。
2. 桌面端“本机隧道 → 新建隧道”，或 Web“隧道 → 新建隧道”。Web 先选择用途模板，再进入“连接配置”。
3. 填写名称、所属设备、协议 TCP、本地目标和可申请的公开端口。

![Web 隧道连接配置，截图中的端口由演示环境动态分配](screenshots/web-tunnel-setup.png)

4. 检查并保存，等待实际回执显示“运行中”。“保存成功”只代表配置被接收，“待设备上线”“待应用”“应用失败”都不能当成转发已可用。
5. 从外部网络按界面给出的公开地址连接。

| 场景 | 本地目标示例 | 假设公开入口为 `edge.example.com:31000` |
| --- | --- | --- |
| 开发网站 | `127.0.0.1:3000` | 浏览器访问 `http://edge.example.com:31000` |
| SSH | `127.0.0.1:22` | `ssh -p 31000 用户名@edge.example.com` |
| Windows 远程桌面 | `127.0.0.1:3389` | 远程桌面客户端填写 `edge.example.com:31000` |
| 同局域网服务 | `192.168.1.20:8080` | 确认 Agent 能访问目标后，按实际业务协议访问公开入口 |

一条隧道对应一种本地目标，上表是分别建隧道的示例。SSH 和远程桌面仍使用目标系统自己的账户及认证；Oryumo 不会替你开启这些系统服务。

`127.0.0.1` 总是指 Agent 所在的电脑。Agent 运行在容器内时，它指向容器自己，不能直接用它访问宿主机回环服务。

### HTTP：使用平台域名访问网站

服务端须配置域名后缀、HTTP 入口及 DNS。新建隧道时选择 HTTP，填写本地目标、平台子域名，例如 `demo`。保存后复制**完整访问 URL**，不要自己拼接域名：平台会加入当前账户的独立命名空间以及实际对外端口。

![真实 Agent 在线时的 TCP 与 HTTP 隧道列表](screenshots/web-tunnels.png)

HTTP 网站入口当前是明文 HTTP，不能仅因管理面使用 HTTPS 就按 HTTPS 访问。没有 HTTP 选项时，请管理员检查 `-domain-suffix`；能打开管理页面也不代表网站入口端口已放行。

### 暂停、恢复和修改

Web 列表中点击暂停 / 启用即可改变隧道期望状态；详情中可查看配置历史和真实回执。暂停会关闭入口及已有连接，但仍保留配置和公开入口预留。恢复后再次等待“运行中”，再访问确认。桌面端只显示当前绑定设备的隧道，Web 展示当前账户的资源。

## 七、常见问题

| 现象 | 处理方式 |
| --- | --- |
| 无法登录 | 确认是 V2 地址、完整 HTTPS 来源和管理员创建的账户；不要使用旧版默认账户 |
| 浏览器可打开，桌面端不接受远程 HTTP | 当前原生版远程登录要求 HTTPS；HTTP 仅限回环开发模式 |
| `x509` / 证书错误 | 核对域名、有效期与证书链；桌面端填 PEM 文本，CLI 的 `-ca` 指向可读证书文件 |
| 登记码无效 | 只用于 CLI 首次登记，10 分钟内使用一次；给待登记设备重新生成 |
| CLI 重启又要求登记 | 核对工作目录和 `-credentials` 路径，使用首次登记的同一文件 |
| 本机已绑定其他账户 | 用原账户登录解除；本地重置会停止连接并清除本机身份 |
| 设备一直离线 | 检查 Agent 进程、Agent 地址与 TLS；管理面端口连通不能代替 Agent 通道连通 |
| 隧道应用失败 | 看实际错误，检查目标服务是否监听、Agent 是否能访问目标、公开端口是否占用 |
| 运行中但外部访问失败 | 核对公开主机、DNS、安全组、防火墙与实际对外端口，使用完整访问地址 |
| 关闭窗口仍能访问 | 这是桌面后台持续运行的行为；完全停止请用“退出并停止后台” |
| 更新失败 | 检查 GitHub 下载连通性、目录写权限、系统和架构；保留完整发行包 |

<a id="source"></a>

## 八、从源码构建桌面端

需要 Rust **1.96+**、Go **1.26+** 和 Python 3；Windows 还需 MSVC C++ Build Tools，macOS 需 Xcode 命令行工具。在希望交付的目标系统上执行：

```sh
git clone https://github.com/Ele-W/oryumo.git
cd oryumo
# 构建当前系统和处理器架构的完整桌面包，输出到 v2/bin/desktop-native/。
python3 apps/desktop-native/scripts/build.py
```

Windows 可以使用 `py -3 apps/desktop-native/scripts/build.py`。脚本只接受 Windows / macOS，不生成 Linux 桌面端。需要原生安装器时，再运行 `apps/desktop-native/scripts/package_installer.py --zip 平台ZIP路径`；Windows 打包还需要 Inno Setup 6。Intel Mac 或其他架构的源码构建入口不等于该平台已有官方发行包或已经完成实机验收。更多细节见 [Rust 桌面端说明](../apps/desktop-native/README.md)。
