Windows 客户端界面重设计，与配套服务端一同发布。

### 本次更新

- 融合标题栏，提供最小化、最大化、还原和关闭控制，使用 Windows 原生命中区域处理拖动及边缘缩放。
- 固定左侧导航，统一明暗主题、按钮、状态标签及排版。接入后的电脑默认进入隧道工作台。
- 主题设置增加二维色盘、色相条和预设色，保留 HEX 输入；实时预览，保存后重开自动恢复。
- 包含设备密钥接入、多服务器独立连接、自启、日志、在线更新，以及隧道工作台、一键诊断和网页 / RDP / SSH 快捷入口。
- 管理入口支持 HTTP 与 HTTPS；远程 Agent 通道仍独立校验 TLS。

![Windows 隧道工作台](https://raw.githubusercontent.com/Ele-W/oryumo/desktop-v0.1.3/docs/screenshots/desktop-windows-workbench-0.1.3.png)

![主题色盘](https://raw.githubusercontent.com/Ele-W/oryumo/desktop-v0.1.3/docs/screenshots/desktop-windows-appearance-0.1.3.png)

### 下载选择

| 文件 | 用途 |
| --- | --- |
| `OryumoConnect-windows-x86_64-setup.exe` | Windows x64 当前用户级安装包 |
| `OryumoConnect-windows-x86_64.zip` | Windows x64 便携包，完整解压后运行 |
| `OryumoServer-windows-x86_64.zip` | Windows 服务端及管理网页 |
| `OryumoServer-linux-x86_64.tar.gz` | Linux x64 配套服务端及管理网页 |
| `SHA256SUMS.txt` | 发行文件校验和 |

### 使用与升级

Windows 0.1.2 用户可检查更新，或更换完整安装包；已有多服务器配置与设备身份继续保留。修改主题后请点击“保存外观”。关闭窗口仍保留后台；完全停止请使用“停止全部并退出”。

客户端工作台与诊断需要配套服务端。替换服务端前保留程序和数据备份，沿用实际端口、公开来源、证书及数据库配置；本次发布不会自动部署线上服务。

本期维护 Windows 客户端，macOS 可继续使用原有 0.1.1 包。本次不包含尚在开发的“导入客户端配置”功能。
