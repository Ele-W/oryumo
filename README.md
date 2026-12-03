<p align="center">
  <img src="packages/branding/assets/oryumo-mark.png" alt="Oryumo 标志" width="88" />
</p>

<h1 align="center">Oryumo</h1>

<p align="center">把内网服务连接到外部，在一个控制台管理设备与隧道。</p>

<p align="center">
  <a href="#download">下载客户端</a> ·
  <a href="#start">快速上手</a> ·
  <a href="docs/client-guide.md">完整图文教程</a> ·
  <a href="v2/README.md">部署与开发</a> ·
  <a href="https://github.com/Ele-W/oryumo/issues">问题反馈</a>
</p>

Oryumo 是开源、自部署的内网穿透与连接管理项目。V2 提供 **Web 控制台、Windows、macOS、Linux 原生桌面客户端和跨平台命令行 Agent**，支持设备登记、TCP / HTTP 隧道、配置历史与真实运行回执。你可以用它访问内网网站、连接 SSH、使用 Windows 远程桌面，或把本地开发服务提供给外部访问。

> Oryumo Connect 0.1.4 为 Windows、macOS 和 Linux 提供统一的服务器卡片、连接概览、诊断、日志和偏好设置。三端都支持导入配置、多服务器独立连接和应用内更新。V2 支持 TCP / HTTP，传统版本功能见[传统版本文档](docs/README.md)。

## 界面预览

Web 控制台：集中查看设备、公开入口和隧道实际状态。

![Oryumo Web 控制台，两条真实运行的 TCP 和 HTTP 隧道](docs/screenshots/web-tunnels.png)

Windows 原生客户端：通过设备密钥接入多个服务器，在工作台查看真实隧道并快速连接。

<p align="center"><img src="docs/screenshots/desktop-windows-workbench-0.1.4.png" alt="Oryumo Connect 0.1.4 Windows 隧道工作台" width="780" /></p>

截图来自实际运行的程序。Web 使用独立本机演示环境，图中的回环地址、随机端口和演示域名用于说明流程。截图来源与复现方式见[截图说明](docs/screenshots/README.md)。

<a id="download"></a>

## 下载与安装

下面的下载链接指向已发布的 [`desktop-v0.1.4`](https://github.com/Ele-W/oryumo/releases/tag/desktop-v0.1.4)，完整版本列表见 [Releases](https://github.com/Ele-W/oryumo/releases)。新版本发布后，也可以在桌面端点击“检查更新”。

| 系统 / 架构 | 客户端 | 下载或构建入口 | 安装方式 |
| --- | --- | --- | --- |
| Windows x64（Intel / AMD） | 原生桌面 | [中英文安装向导 EXE](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-windows-x86_64-setup-zh-en.exe) · [便携 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-windows-x86_64.zip) | 安装时可选简体中文或 English，也可完整解压 ZIP 后运行 |
| macOS Apple Silicon（M 系列） | 原生桌面 | [安装镜像 DMG](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-macos-aarch64.dmg) · [便携 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-macos-aarch64.zip) | 打开 DMG，将应用拖入“应用程序” |
| macOS Intel | 原生桌面 | [安装镜像 DMG](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-macos-x86_64.dmg) · [更新 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-macos-x86_64.zip) | 将应用拖入应用程序目录 |
| Linux x86_64 / ARM64 | 原生桌面 | [x86_64 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-linux-x86_64.zip) · [ARM64 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-linux-aarch64.zip) | 解压到用户可写目录，运行 `./oryumo-connect` |
| Windows / macOS 其他 CLI 用法 | 命令行 Agent | [命令行教程](docs/client-guide.md#cli) | 在对应系统编译并运行 `oryumo-agent` |

### Windows 桌面端

1. 下载 Windows x64 **安装向导 EXE**，按向导安装。默认位置为 `%LOCALAPPDATA%\Programs\Oryumo Connect`，安装后从开始菜单打开。
2. 也可选择便携 ZIP，完整解压到当前用户可写的固定目录，双击 **`oryumo-connect.exe`**。两种包均包含后台，无需另装 Go、Rust、Node.js 或 WebView2。
3. 填写管理员提供的**管理面地址、Agent 通道**，在 Web 控制台创建设备并复制一次性设备密钥。
4. 将设备密钥粘贴到“连接概览”，点击“连接此电脑”。在 Web 配置隧道后，客户端工作台即可查看状态并打开网页、远程桌面或 SSH。

```text
OryumoConnect/
├── oryumo-connect.exe       桌面窗口
├── oryumo-agent.exe         独立后台，必须保留在同目录
├── desktop-release.json    发行信息
└── COPYING                 许可证
```

安装版会建立开始菜单入口；便携版应保留上面的完整文件。Windows 安装包尚未进行 Authenticode 签名，当前桌面预览没有托盘。**关闭窗口后后台继续连接**；需要完全停止时使用窗口中的“停止全部并退出”。完整操作见 [Windows 图文教程](docs/client-guide.md#windows)。

### macOS 桌面端

1. 在“关于本机”确认芯片，Apple M 系列下载 aarch64 镜像，Intel 下载 x86_64 镜像。
2. 打开 DMG，将 **`Oryumo Connect.app`** 拖入“应用程序”，再从应用程序目录打开。需要当前用户专属目录时也可放入 `~/Applications`；ZIP 版则完整解压后放到固定位置。
3. 从服务端导出 `.oryumo.json`，在「连接概览」选择「导入配置并连接」。

当前应用使用临时签名，尚未完成开发者签名与公证；系统可能拦截首次打开。核对下载来源后按 macOS 的提示处理，详见 [macOS 安装说明](docs/client-guide.md#macos)。程序应放在当前用户可写的位置，以便应用内更新。

### Linux 桌面端

Linux 图形桌面请下载 [x86_64 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-linux-x86_64.zip) 或 [ARM64 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoConnect-linux-aarch64.zip)，完整解压到当前用户可写的固定目录，运行 `./oryumo-connect`。本版以 Ubuntu 24.04 为构建基线。桌面需提供 OpenGL、中文字体和已解锁的 Secret Service 密钥环。Ubuntu 可安装 `libsecret-tools gnome-keyring fonts-noto-cjk zenity xdg-utils`。配置导入也支持 KDE 的 kdialog，SSH 使用系统终端和 OpenSSH，远程桌面使用 FreeRDP 或 Remmina。

### Linux 命令行端

需要 **Go 1.26+ 和 Git**。在 Linux 上获取源码并编译：

```sh
git clone https://github.com/Ele-W/oryumo.git
cd oryumo/v2
# 程序和设备凭据分别放在当前用户的固定目录。
install -d -m 700 "$HOME/.local/bin" "$HOME/.local/share/oryumo"
CGO_ENABLED=0 go build -trimpath -o "$HOME/.local/bin/oryumo-agent" ./cmd/oryumo-agent
# 将下面两个示例地址替换为管理员提供的实际地址。
"$HOME/.local/bin/oryumo-agent" \
  -server https://connect.example.com:28090 \
  -bridge connect.example.com:28025 \
  -credentials "$HOME/.local/share/oryumo/agent-credentials.json"
```

首次运行前，在 Web 控制台“设备 → 接入设备”生成**一次性登记码**，按终端提示输入。登记后复用同一个凭据文件，不需要每次重新登记。前台进程需保持运行；后台自启、私有 CA 和完整命令见 [Linux 教程](docs/client-guide.md#linux)。

<a id="start"></a>

## 快速上手：访问你的第一个内网服务

### 1. 准备连接信息

先由管理员部署 V2 服务端并创建账户。客户端不会自动提供公网服务器，也没有默认账户或开放注册入口。

| 信息 | 示例 | 填写规则 |
| --- | --- | --- |
| 管理面地址 | `https://connect.example.com:28090` | 使用 `http://` 或 `https://`，不加 `/api` 或其他路径 |
| Agent 地址 | `connect.example.com:28025` | 只填 `主机:端口`，不加协议前缀 |
| 设备密钥 | Web 控制台创建设备后取得 | 桌面客户端使用一次性密钥，账户用于 Web 管理 |
| 本地目标 | `127.0.0.1:3000` | Agent 所在电脑实际能够访问的服务 |

示例域名和端口不是公共测试服务，请全部替换成实际配置。管理面支持 HTTP / HTTPS，HTTP 不加密管理与登记请求；远程 Agent 通道独立使用 TLS；私有 CA 的填写方式见[连接参数说明](docs/client-guide.md#connection)。

### 2. 接入设备

- **三平台桌面端 0.1.4** 支持导入服务端导出的配置文件，也可手动填写连接参数和一次性设备密钥。
- **Linux / 其他 CLI**：在 Web 控制台创建设备，复制一次性登记码，在 Agent 终端输入。

设备必须实际在线才能应用隧道。桌面设备密钥和 CLI 登记码有效期为 10 分钟且只能使用一次。

### 3. 新建 TCP 隧道

以本地网站 `127.0.0.1:3000` 为例，先确认它在 Agent 所在电脑能够访问。在 Web 控制台进入“隧道 → 新建隧道”；桌面客户端读取和连接已有隧道：

| 配置项 | 示例 |
| --- | --- |
| 隧道名称 | 本地开发网站 |
| 所属设备 | 刚接入的电脑（Web 中选择） |
| 实际协议 | TCP |
| 本地目标 | `127.0.0.1:3000` |
| 公开端口 | 从服务端允许的端口池中选择，例如 `31000` |

![Web 控制台新建隧道的连接配置](docs/screenshots/web-tunnel-setup.png)

保存后等待状态变为 **“运行中”**。假设公开入口显示 `edge.example.com:31000`，即可从外部浏览器访问 `http://edge.example.com:31000`。公开地址以界面实际显示为准，服务器需允许访问该端口。

同样的 TCP 隧道也可以承载 SSH 或远程桌面：

| 用途 | Agent 可访问的目标示例 | 外部连接方式 |
| --- | --- | --- |
| 本地网站 | `127.0.0.1:3000` | 浏览器打开 `http://公开主机:公开端口` |
| SSH | `127.0.0.1:22` | `ssh -p 公开端口 用户名@公开主机` |
| Windows 远程桌面 | `127.0.0.1:3389` | 远程桌面客户端连接 `公开主机:公开端口` |

### 4. 按域名访问 HTTP 网站

HTTP 需要管理员先配置平台域名后缀、DNS 解析和 HTTP 入口；没有配置后缀时，界面不会提供 HTTP 选项。新建隧道时选“HTTP”，填写目标与平台子域名，保存后复制界面给出的**完整访问地址**。

平台会加入当前账户的独立域名空间，最终入口并不只是 `子域名.平台域名`。当前 HTTP 网站入口使用明文 HTTP，管理面的 HTTPS 不会自动为网站隧道提供 HTTPS。详见 [HTTP、SSH 和远程桌面教程](docs/client-guide.md#tunnels)。

## 日常使用与排查

| 操作 / 现象 | 说明 |
| --- | --- |
| 关闭桌面窗口 | 各服务器独立后台继续运行，重开窗口自动恢复已有设备身份 |
| 暂停一条隧道 | 关闭该公开入口和已有连接，保留配置及端口预留 |
| 暂停本机连接 | 停止这台电脑的后台连接，其他设备不受影响 |
| 更新桌面端 | 打开“偏好设置 → 软件更新 → 检查更新”；更新会短暂重启，目录需可写 |
| 保存了但访问失败 | 查看实际状态，确认设备在线、本地目标可达及公开端口放行 |
| 证书错误 | 核对域名与证书；私有 CA 在连接配置中填写 PEM 文本，CLI 使用 `-ca` 文件 |
| 切换服务器 | 只切换当前显示内容，其他服务器继续独立运行 |

更多说明见[完整客户端图文教程与常见问题](docs/client-guide.md)。

## 配套服务端下载

[Windows 服务端 ZIP](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoServer-windows-x86_64.zip) · [Linux 服务端 tar.gz](https://github.com/Ele-W/oryumo/releases/download/desktop-v0.1.4/OryumoServer-linux-x86_64.tar.gz)

解压后按包内“使用说明.txt”创建账户并配置监听、公开来源和证书。隧道工作台及诊断需要同步升级配套服务端；运行数据与证书不包含在发行包中。

## 服务端与开发

V2 服务端需要 Go 1.26+，Web 前端需要 Node.js 22.12+。下面的流程只在本机回环地址启动，不会成为公网部署：

```sh
git clone https://github.com/Ele-W/oryumo.git
cd oryumo/apps/web
npm ci
npm run build
cd ../../v2
# 按提示设置新账户密码，没有默认账户。
go run ./cmd/oryumo-v2 -create-user alice
go run ./cmd/oryumo-v2
```

打开 [http://127.0.0.1:8090](http://127.0.0.1:8090)，在控制台登记 CLI 设备。另一个终端在 `v2` 目录运行：

```sh
# 此选项仅用于明确的本机回环 IP，不用于远程服务器。
go run ./cmd/oryumo-agent -insecure-loopback
```

桌面端连接此本机服务时填写 `http://127.0.0.1:8090`、`127.0.0.1:8025`，并在“偏好设置 → 连接配置”勾选“本机回环开发模式”。公网部署需另外配置监听、TLS、DNS 与端口，见 [V2 服务端配置](v2/README.md)和 [TCP / HTTP 引擎说明](docs/v2/engine-milestone.md)。

| 文档 | 内容 |
| --- | --- |
| [客户端图文教程](docs/client-guide.md) | Windows、macOS、Linux、CLI 安装，隧道使用与排错 |
| [Rust 桌面端](apps/desktop-native/README.md) | 源码构建、窗口与后台、更新机制 |
| [V2 开发说明](v2/README.md) | 账户创建、服务端参数、协议与验证 |
| [实现状态](docs/v2/implementation-status.md) | 已完成能力和待验收范围 |
| [架构与交互原型](docs/design/oryumo-v2/README.md) | 设计资料；原型不代表已经实现的功能 |
| [传统版本文档](docs/README.md) | 根目录兼容核心，账户、配置和设备凭据与 V2 独立 |
| [品牌与迁移](docs/branding.md) | 名称、标志、命令和配置迁移 |

<details>
<summary>开发验证命令</summary>

```sh
# 在仓库根目录验证传统兼容核心与品牌。
go test ./bridge ./client ./lib/... ./server/... ./web/... ./cmd/oryumo ./cmd/oryumo-client
python scripts/check-branding.py
cd v2
go test ./...
go vet ./...
```

Web 构建在 `apps/web` 执行 `npm run build`；Rust 桌面包在对应操作系统执行 `python3 apps/desktop-native/scripts/build.py`。截图复现见[截图说明](docs/screenshots/README.md)。

</details>

## 许可证

本项目采用 [GNU GPL v3](COPYING)。第三方依赖、图标及连接复用内部包保留各自的许可证，连接复用来源见 [lib/mux/README.md](lib/mux/README.md)。
