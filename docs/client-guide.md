# Oryumo 客户端安装与使用教程

[返回项目首页](../README.md) · [下载桌面客户端](https://github.com/Ele-W/oryumo/releases/tag/desktop-v0.1.6) · [服务端开发说明](../v2/README.md)

Oryumo Connect 0.1.4 的 Windows、macOS 和 Linux 图形客户端使用相同的界面和设备密钥接入流程，可直接导入服务端导出的 `.oryumo.json`。命令行 Agent 使用 Web 签发的一次性登记码。

<a id="connection"></a>

## 一、开始前准备什么

由服务器管理员提供以下信息：

| 信息 | 示例 | 注意事项 |
| --- | --- | --- |
| 管理面 URL | `https://connect.example.com:28090` | 填完整来源，不附加 `/api`、路径或查询参数 |
| Agent 地址 | `connect.example.com:28025` | 格式为 `主机:端口`，不加 `https://` |
| 用户名、密码 | 管理员创建 | Web 管理使用账户，三平台桌面端使用设备密钥，没有默认账户或开放注册 |
| 私有 CA（如有） | PEM 证书文本或证书文件 | 桌面端粘贴 PEM 文本，CLI 传入 `-ca` 文件路径 |
| 公开入口范围 | 如 TCP `31000–31049` | 以服务器实际允许的端口池为准 |

这里的域名、端口都是示例，不是可直接使用的公共节点。管理面和 Agent 是两个入口，端口可以不同。管理面支持 HTTP / HTTPS，HTTP 不加密管理与登记请求；远程 Agent 通道独立验证 TLS 证书，证书主机名须与连接域名匹配。

本地验证例外：服务端与客户端都在同一电脑时，可以填写 `http://127.0.0.1:8090` 和 `127.0.0.1:8025`。Windows 客户端在“偏好设置 → 连接配置”勾选“本机回环开发模式”；CLI 加 `-insecure-loopback`。远程连接不使用这个选项。

<a id="windows"></a>

## 二、Windows 桌面客户端

### 安装与接入

1. 下载 [Windows x64 中英文安装包](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-windows-x86_64-setup.exe)，在第一个窗口选择「简体中文」或「English」，完成安装后从开始菜单打开。也可完整解压 [便携 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-windows-x86_64.zip) 后运行 `oryumo-connect.exe`。窗口、Agent、版本清单与许可证须保留在同一目录，无需另装 Go、Rust 或 WebView2。
2. 在“偏好设置 → 连接配置”填写管理地址、Agent 通道及可选私有 CA。远程使用时关闭本机回环开发模式，点击“保存服务器设置”。
3. 在 Web 控制台创建设备并复制一次性设备密钥，回到“连接概览”粘贴并点击“连接此电脑”。密钥有效期为 10 分钟且只能成功使用一次。
4. 设备在线后，在 Web 配置 TCP / HTTP 隧道。客户端“隧道工作台”显示真实公开地址、目标、生效版本和错误信息，可搜索、筛选和打开连接。

![Windows 0.1.4 服务器卡片与融合页签](screenshots/desktop-windows-workbench-0.1.4.png)

### 标题栏、主题与多服务器

顶部已与软件融合，空白区域可拖动和双击最大化，右侧保留最小化、最大化 / 还原及关闭按钮，窗口边缘可缩放。关闭窗口时后台继续连接。右上角的更新图标在发现新版本时变红，点击进入软件更新页。相邻的 GitHub 图标打开项目主页。

“偏好设置 → 外观与主题”提供跟随系统、浅色、深色，支持点击 / 拖动二维色盘与色相条，或使用预设色和 HEX 输入。选择后立即预览，点击“保存外观”后持久化；草稿不会被后台轮询覆盖。

![Windows 0.1.3 主题色盘](screenshots/desktop-windows-appearance-0.1.3.png)

点击左侧「添加服务器」，填写管理地址和 Agent 通道，然后点击「添加并保存」。服务器会立即出现在左侧列表。重复操作可保存多台，也可以导入服务端导出的配置文件。点击列表中的服务器即可切换连接概览、隧道、诊断与日志。未接入的服务器可以先保存，重开客户端后再使用设备密钥接入。

### 关闭、暂停、诊断与更新

| 操作 | 实际行为 |
| --- | --- |
| 关闭窗口 | 各服务器 Agent 继续连接，重开自动恢复已有身份 |
| 暂停连接 / 恢复连接 | 只控制当前服务器的本机连接 |
| 一键诊断 | 检查当前服务器和设备目标，不修改隧道配置；可复制报告 |
| 网页 / 远程桌面 / SSH | 打开前重新核对设备、连接和生效版本；SSH 可填写用户名 |
| 停止全部并退出 | 确认后停止本机所有服务器后台并退出，身份保留 |
| 移除此服务器的本机身份 | 停止此项并移除本机身份，其他项继续运行，服务端设备记录保留 |

“偏好设置 → 软件更新 → 检查更新”选择匹配本机系统和架构的完整包并校验 SHA-256，更新会短暂中断连接，失败时可回退文件，原有暂停项会保留。程序目录必须可写。旧版根目录账户身份需要先在设置中明确处理，不能直接充当新版多服务器设备密钥。

![偏好设置中的软件更新](screenshots/desktop-windows-update-0.1.4.png)

系统登录自启位于“偏好设置 → 启动选项”，可选择仅后台或同时打开窗口。三平台均支持这两种启动模式。

<a id="macos"></a>

## 三、macOS 桌面客户端

### 选择正确架构

在“关于本机”查看芯片：

| 处理器 | 使用方式 |
| --- | --- |
| Apple M 系列 | 首选 [macOS aarch64 DMG](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-macos-aarch64.dmg)，也提供[便携 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-macos-aarch64.zip) |
| Intel | [macOS x86_64 DMG](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-macos-x86_64.dmg) 或 [ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-macos-x86_64.zip) |

### 安装并连接

1. 打开 DMG，将 `Oryumo Connect.app` 拖到旁边的“Applications / 应用程序”入口，再从应用程序目录打开。不要直接在只读 DMG 中长期运行；复制完成后可以推出镜像。
2. 也可完整解压 ZIP，把应用放到固定目录。需要当前用户专属位置时使用 `~/Applications`。当前包使用临时签名，尚未完成开发者签名、公证；若系统拦截，先核对发行来源，再按系统“隐私与安全性”的提示处理。不要从应用包内单独搬出 Agent。
3. 从服务端设备页导出配置，在「连接概览」点击「导入配置并连接」。也可手动录入管理地址、Agent 通道、CA 和一次性设备密钥。
4. 显示“已连接”后创建隧道，保存并等到“运行中”。

macOS 的设备绑定使用当前用户 Keychain，连接配置位于 `~/Library/Application Support/OryumoConnect`。关窗后后台继续连接，重开窗口会读取已保存的设备身份；注销系统用户或电脑休眠期间不保证连接持续可用。

macOS 在「偏好设置 → 软件更新」检查并安装更新。旧账户绑定需要在客户端确认处理后，才能以独立服务器身份重新接入。

<a id="linux"></a>

## 四、Linux 客户端

Linux 图形桌面请下载 [x86_64 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-linux-x86_64.zip) 或 [ARM64 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.6/OryumoConnect-linux-aarch64.zip)，完整解压到当前用户可写的固定目录，运行 `./oryumo-connect`。本版以 Ubuntu 24.04 为构建基线。桌面需提供 OpenGL、中文字体和已解锁的 Secret Service 密钥环。Ubuntu 可安装 `libsecret-tools gnome-keyring fonts-noto-cjk zenity xdg-utils`。配置导入也支持 KDE 的 kdialog，SSH 使用系统终端和 OpenSSH，远程桌面使用 FreeRDP 或 Remmina。

无图形环境可使用命令行 Agent，构建需要 Go 1.26+。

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
2. 在 Web“隧道 → 新建隧道”选择用途模板，再进入“连接配置”。三平台 0.1.4 客户端用于读取当前设备隧道、诊断与快捷连接。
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
| HTTP 管理地址仍提示证书问题 | 新版 Windows 支持远程 HTTP，但 Agent 通道仍独立验证 TLS，私有证书需填写对应 CA；回环明文选项仅用于同机开发 |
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

Windows 可以使用 `py -3 apps/desktop-native/scripts/build.py`。脚本在对应的 Windows、macOS 或 Linux 系统生成便携更新包。Windows 和 macOS 可继续运行 `apps/desktop-native/scripts/package_installer.py --zip 平台ZIP路径` 制作安装包，Windows 另需 Inno Setup 6。更多细节见 [Rust 桌面端说明](../apps/desktop-native/README.md)。
