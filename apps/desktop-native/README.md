# Oryumo Connect 原生桌面客户端

本期交付 Windows x64、macOS 双架构及 Linux 双架构客户端。窗口使用 Rust + Slint，独立 Go Agent 负责设备身份、安全存储和实际转发。窗口无需 WebView2。

普通用户可按[客户端图文教程](../../docs/client-guide.md)安装和接入 Windows 客户端。

## 接入和现有功能

在服务端网页创建设备，点击“导出客户端配置”，将 `.oryumo.json` 文件带到目标电脑。在客户端“连接概览”页点击“导入配置并连接”，选择文件后自动填写管理地址、Agent 通道、公开 CA 与一次性设备密钥并接入，无需手动配置或输入账户密码。设备及隧道配置继续由服务端管理。

配置文件沿用登记码的 10 分钟有效期且只能成功接入一次；过期后在服务端设备列表重新生成并导出，旧文件随之失效。已接入设备不会被导入覆盖，网络失败会保留待接入项，可排除故障后重新导入。文件含一次性登记码，请仅交给目标设备使用；客户端不会把原始登记码保存在连接设置或日志中。原有手工填写方式仍可使用。

公开通道默认取管理入口的主机与实际 Agent 监听端口；端口映射或独立域名通过服务端 `-agent-public-address 主机:端口` 指定。自签名通道/直接 HTTPS 证书自动随附；私有 CA 签发的证书可用 `-client-ca 公开根证书.pem` 随附根证书，不能选择私钥文件。三个桌面平台均可通过本机文件选择器导入配置。

- 同一窗口保存多个服务器，各自使用独立的配置、系统安全存储中的设备身份、后台进程和日志；切换显示项不影响其他连接。
- 每个服务器可独立暂停、恢复、移除。关闭窗口保留后台；退出并停止全部后台需明确确认。
- 未填设备密钥时也能保存服务器设置。失败保留输入；已绑定参数保持只读。
- 支持 HTTP 与 HTTPS 管理地址，按显式协议连接，不自动跳转或降级。HTTP 不加密管理和登记请求。
- Agent 通道独立使用经过证书校验的 TLS；私有 CA 同时用于 HTTPS 和 Agent。HTTP 管理地址也可能需要 Agent 的私有 CA。
- 本机回环开发模式仅允许明确回环 IP 的明文 Agent，远程 HTTP 无需勾选。
- 支持跟随系统、浅色、深色与自定义主题色；全局外观独立于服务器保存。
- 支持当前系统用户登录后自启，可选择仅后台或同时打开窗口。
- 在“偏好设置 → 软件更新”查看当前版本、检查更新并确认安装。更新沿用完整包校验、失败回退与暂停状态交接。检测到旧版根目录绑定时提供单独的确认重置入口。

默认继续使用当前用户 `%LOCALAPPDATA%\OryumoConnect`，已有多服务器配置与 Windows DPAPI 身份可直接复用。设备密钥、长期令牌和会话证明不会返回窗口模型或进入发布包。

## 0.1.4 界面与主题

- 顶部标题栏融入软件，支持拖动、双击最大化、最小化、还原、关闭和边缘缩放。
- 左侧导航固定，已接入设备默认打开隧道工作台；工作台显示真实运行统计与连接入口。
- 偏好设置分为外观、连接配置、软件更新和启动选项。外观提供二维色盘、色相滑杆、预设颜色及 HEX 输入，实时预览后点击“保存外观”持久化。
- 浅色、深色和跟随系统共用主题令牌，自定义浅色按钮自动选择可读文字颜色。

## 一期扩展

从左侧选择服务器，顶部页签可切换连接概览、隧道工作台、连接诊断与连接日志，偏好设置位于左下角。隧道卡片按窗口宽度切换单列或双列。卡面提供当前工具的打开按钮，未就绪时提供诊断；展开“详情”可复制完整地址、核对生效版本、切换 TCP 连接工具或填写 SSH 用户名。

“隧道工作台”读取选中服务器中当前设备的真实隧道，显示公开地址、本机目标、期望版本、已生效版本和失败原因，支持名称、地址、目标搜索及协议和异常筛选。读取失败会明确提示，旧列表不能继续作为正常运行的证明。

“一键诊断”检查地址解析、管理入口、HTTPS 证书、Agent 通道、设备身份、配置状态与本机目标端口。支持全部或单隧道检查及复制报告。端口可达只代表连接探测通过，业务访问仍需验证。

“快捷连接”支持默认浏览器、平台远程桌面应用及 SSH；按服务端提供的公开入口连接，登录信息在对应应用内填写。没有 OpenSSH 时会提示使用其他 SSH 工具。打开前原生层重新核对设备、隧道、控制连接和生效版本，暂停或失效的隧道不能打开。

这三个功能需要同步使用配套服务端，旧服务端会明确提示升级。

## GitHub Actions 自动打包

[三平台客户端与配套服务端工作流](../../.github/workflows/windows-workbench.yml)在推送 `master`、`codex/**` 或相关拉取请求时自动验证并打包；也支持手动触发。

构建产物包括：

- `OryumoConnect-windows-x86_64.zip`：Rust 窗口、Agent、版本清单与许可证。
- `OryumoConnect-windows-x86_64-setup.exe` 为当前用户安装，启动后可选择简体中文或 English，安装及卸载向导均使用圆角窗口。
- `OryumoConnect-macos-{aarch64,x86_64}.{zip,dmg}` 提供 macOS 更新包及磁盘映像。
- `OryumoConnect-linux-{x86_64,aarch64}.zip` 用于 Linux 首次安装和在线更新。
- `OryumoServer-windows-x86_64.zip`：Windows 服务端、管理网页及公开说明。
- `OryumoServer-linux-x86_64.tar.gz`：现有 Linux 部署使用的配套服务端包。

普通构建从 Actions 的 Artifacts 下载。推送与 Cargo 版本一致的 `desktop-vX.Y.Z` 标签时，工作流额外发布 Release 与 SHA-256 校验和，供客户端一键更新使用。

## 本地构建和验证

Windows 构建需要 Rust 1.96+、Go 1.26+、Python 3、MSVC C++ 构建工具及 Windows SDK。安装包使用 Inno Setup 6.7.1 构建，仓库已包含简体中文语言资源。

```powershell
cargo test --locked --manifest-path apps/desktop-native/Cargo.toml
go -C v2 test ./cmd/... ./internal/... -count=1 -timeout=120s
go -C v2 vet ./cmd/... ./internal/...
python apps/desktop-native/scripts/build.py
python apps/desktop-native/scripts/package_installer.py --zip v2/bin/desktop-native/OryumoConnect-windows-x86_64.zip
```

真实桥接和转发验证使用独立数据库、随机验证账户与临时回环端口：

```powershell
python scripts/verify-native-workbench.py --agent '完整路径\oryumo-agent.exe'
```

此验证覆盖两个真实服务端同时接入、TCP/HTTP 实际访问、失败目标诊断、单台暂停恢复及暂停时拒绝快捷连接；不会操作现有设备或部署服务。报告保存在 `.verification/`。
