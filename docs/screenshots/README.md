# 教程截图来源与复现

这些图片供[项目首页](../../README.md)与[客户端教程](../client-guide.md)使用，采集日期为 **2026-12-03**。它们展示实际程序，不是设计原型。

| 文件 | 来源 | 场景 |
| --- | --- | --- |
| `desktop-windows-login.jpg` | GitHub `desktop-v0.1.1` Windows x64 完整发行包 | 原生登录窗口；公开示例地址、空账户字段、独立状态目录 |
| `windows-installer.jpg` | 同一 Release 的 Windows x64 安装 EXE | 安装目录选择页；只展示向导，尚未执行安装；使用公开示例目录 |
| `web-login.png` | V2 Web 的生产构建 | 无登录会话时的控制台入口 |
| `web-device.png` | 真实演示账户 | 新设备表单，尚未显示一次性登记码 |
| `web-tunnel-setup.png` | 真实演示账户 | TCP 隧道向导的连接配置 |
| `web-tunnels.png` | 真实 Agent 与真实回环目标服务 | TCP / HTTP 两条隧道均完成应用回执和响应校验 |

原生包及安装器来自 [Windows x64 0.1.1 Release](https://github.com/Ele-W/oryumo/releases/tag/desktop-v0.1.1)，下载后核对了 Release 提供的 SHA-256。原生界面和安装向导通过 Windows 窗口截图采集，未登录任何现有账户，也没有执行安装。没有 Mac 实机截图。

Web 基于提交 `819bf49` 的源码构建。截图使用本机随机端口、独立数据库、新建的 `demo` 账户和演示设备；没有访问公网设备。随机域名中的账户命名空间来自本次生成的演示账户。脚本不截取密码、登记码、设备令牌或凭据内容。

## 重新生成 Web 截图

先在仓库根目录构建 Web 与当前系统的服务端、Agent：

```sh
cd apps/web
npm ci
npm run build
cd ../../v2
# Windows 将两个输出文件名分别改为 oryumo-v2.exe、oryumo-agent.exe。
go build -trimpath -o bin/oryumo-v2 ./cmd/oryumo-v2
go build -trimpath -o bin/oryumo-agent ./cmd/oryumo-agent
cd ..
node scripts/capture-readme.mjs
```

脚本默认在 Windows 使用已安装的 Chrome，其他系统使用 Playwright Chromium。未安装对应浏览器时，可在 `apps/web` 中执行 `npx playwright install chromium`，并通过 `ORYUMO_WEB_BROWSER` 指向它或另一个本机 Chromium 可执行文件。也可以用 `ORYUMO_V2_BINARY` 和 `ORYUMO_AGENT_BINARY` 指定现有程序。

脚本启动独立本机服务端、真实 Agent、HTTP 目标服务和无头浏览器，先验证 TCP 与 HTTP Host 路由，再生成四张 Web 截图。退出时只停止自己启动的进程，数据库、凭据及校验报告保留在 Git 忽略的 `.verification/readme/时间戳/`，不提交这些运行数据。

原生窗口截图需另行采集：运行完整桌面发行包，以 `--state-dir` 指向名称以 `OryumoConnect` 开头的独立目录，在其中的 `connection.json` 设置公开示例地址；确认画面未包含现有账户、真实服务器或其他应用后，仅保存目标窗口画面。不要用 Web 页面或设计原型替代原生截图。

## Windows 0.1.3 界面改版截图

`desktop-windows-workbench-0.1.3.png` 与 `desktop-windows-appearance-0.1.3.png` 来自实际 Rust 原生窗口，使用 `scripts/verify-native-workbench.py` 创建的独立双服务器、真实 Agent 与回环目标服务。工作台包含成功和故障隧道；外观图展示二维色盘及已保存的自定义主题。截图不含设备密钥、用户账户或现有服务器配置。
