# Oryumo Connect 0.1.4

Windows、macOS 和 Linux 共用服务器卡片、连接概览、隧道工作台、诊断、日志及偏好设置。顶部页签融入窗口，左下角「偏好设置 → 软件更新」可查看版本、检查并安装更新。

- 服务端设备页可导出 `.oryumo.json`，客户端导入即可接入。多个服务器独立保存设备身份、暂停状态及连接记录。
- 三端支持系统外观、自定义主题色、用户登录自启、复制地址以及网页、SSH 和远程桌面快捷连接。
- Windows x64 提供安装向导及便携 ZIP。macOS 提供 Apple 芯片和 Intel 两种 DMG 及更新 ZIP，使用临时签名。Linux 提供 x86_64 和 ARM64 两种便携 ZIP，请完整解压到用户可写目录。
- Linux 图形桌面需要已解锁的 Secret Service 和 `secret-tool`。文件选择使用 Zenity 或 KDialog，远程桌面使用 FreeRDP 或 Remmina。macOS 的远程桌面操作使用关联了 .rdp 文件的应用。
- 应用内更新自动选择当前系统和架构的 ZIP 并核验 SHA-256。手工核对请使用随发行版提供的 `SHA256SUMS.txt`。配套 Windows、Linux 服务端包均含管理网页。
