# Oryumo Connect 桌面预览

Rust + Slint 桌面窗口支持 macOS 和 Windows。界面直接绘制，可通过本机窗口登录 V2、登记当前电脑、创建和启停 TCP 或 HTTP 隧道。HTTP 隧道在服务端配置平台域名后可用。

普通用户可按[客户端图文教程](../../docs/client-guide.md)安装 Windows / macOS 客户端并接入设备。

## 下载和安装

从 [GitHub Releases](https://github.com/Ele-W/oryumo/releases) 选择本机安装包。

- macOS Apple Silicon 下载 `OryumoConnect-macos-aarch64.dmg`，打开后把 `Oryumo Connect.app` 拖入「应用程序」。选择其他当前用户可写的应用目录也可使用一键更新。
- Windows x64 下载 `OryumoConnect-windows-x86_64-setup.exe`，运行向导后可从开始菜单打开。默认安装到当前用户的 `%LOCALAPPDATA%\Programs\Oryumo Connect`，卸载保留独立的设备配置。

Release 也提供便携 ZIP，供一键更新和手动解压运行。当前 macOS 应用使用临时签名，尚未做 Apple 公证。Windows 安装包尚未做 Authenticode 签名。

## 本地构建

需要 Rust 1.96 或更新版本、Go 1.26 或更新版本及 Python 3。macOS 需要 Xcode 命令行工具，Windows 需要 MSVC C++ Build Tools 和 Inno Setup 6。从仓库根目录运行：

```sh
python3 apps/desktop-native/scripts/build.py
```

ZIP 位于 `v2/bin/desktop-native/`。用 `python3 apps/desktop-native/scripts/package_installer.py --zip <平台 ZIP 路径>` 生成相同版本的原生安装包。Windows 可以用 `py -3` 调用脚本。

填写 V2 管理面 URL、Agent 地址和账户密码。远程管理面使用 HTTPS，Agent 连接验证 TLS 证书。高级设置支持私有 CA 的 PEM 文本和本机回环明文开发模式。使用本地测试服务时，默认管理端和 Agent 分别为 `127.0.0.1:8090`、`127.0.0.1:8025`。

## 一键更新

从 0.1.1 起，窗口顶部点「检查更新」。出现新版本后，点「更新至…」即可下载安装，新版窗口会重新打开。安装前会按 GitHub Release 的 SHA-256 核对压缩包。更新仅选择当前系统和架构的桌面包。

安装时会短暂中断连接。后台正在运行时，由当前绑定账户登录后安装。更新会交接已登记设备的凭据，并恢复更新前的运行或暂停状态。新窗口启动失败会恢复旧版文件。macOS 应用和 Windows 解压目录都应放在当前用户可写的位置。

0.1.0 需先手动换成完整的 0.1.1 安装包。macOS 0.1.0 使用临时签名，较新的应用可能需要重新登记设备；从 0.1.1 开始，可在更新过程中交接 Keychain 凭据。

桌面发布使用与 `Cargo.toml` 版本对应的 `desktop-vX.Y.Z` 标签。GitHub Actions 构建并测试 macOS Apple Silicon 和 Windows x64，再把 DMG、安装 EXE 和两个更新 ZIP 放到同一 Release。补发已有版本的安装包时，可手动运行桌面发布工作流并传入已发布的标签。工作流校验 Release 上的 ZIP 后再打包，保留原 ZIP 及其 SHA-256。

## 窗口和后台

Rust 窗口通过继承的进程管道调用既有 Go 桌面用例。登录会话保留在窗口对应的桥接进程内存中。独立 Go Agent 持有设备凭据和隧道，关窗后继续连接，重开窗口时重新登录。

- Windows 复用受限命名管道、DPAPI 和原 Wails 的用户数据目录。同一台机器上切换桌面程序时，共用原有设备绑定。
- macOS 使用当前用户的 Unix socket 和 Keychain，连接设置写入 `~/Library/Application Support/OryumoConnect`。同一账户登录后可以启停本机 Agent、解除设备或停止后台。
- 设备绑定属于登记时的账户。在另一账户登录后，原账户的设备身份、隧道和状态保持私有。本地重置会停止连接并清除本机绑定。

## 验证

使用已有账号和一个本地服务创建 TCP 隧道。等窗口显示「运行中」后，访问公开入口。分别验证暂停、恢复和关窗后继续访问，再重新登录确认状态。使用 HTTP 隧道时同时检查完整 Host 和后端响应。

后端生命周期测试需要目标系统上已构建的 Agent，可通过 `ORYUMO_DESKTOP_AGENT_TEST_BINARY` 指定完整路径，再在 `v2` 下运行 `go test ./internal/desktop -run TestDesktopNativeLifecycle -v`。macOS 上这项测试使用当前登录用户的 Keychain，并在独立目录建立临时设备绑定。

[Windows Wails 对照版](../desktop/README.md)提供原有开发预览。冷启动、开窗内存和关窗后后台内存仍需同机对照。
