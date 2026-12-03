# Oryumo

<img src="packages/branding/assets/oryumo-mark.png" alt="Oryumo 互联端口标志" width="80" height="80" />

Oryumo 是使用 Go 开发的内网穿透与连接管理项目，提供服务端、命令行客户端、Web 控制台和 macOS / Windows 桌面开发预览。

[源代码](https://github.com/Ele-W/oryumo) · [问题反馈](https://github.com/Ele-W/oryumo/issues) · [发行版本](https://github.com/Ele-W/oryumo/releases)

## V2 开发入口

当前 V2 已实现账户隔离、设备登记、真实 Agent、TCP/HTTP 转发、配置版本和应用回执。Rust + Slint 桌面端接入 macOS 和 Windows，复用独立 Go Agent。托盘、安装器、高级协议和完整性能验收尚未完成。

- [本地启动与开发说明](v2/README.md)
- [实际实现状态](docs/v2/implementation-status.md)
- [TCP/HTTP 穿透验证](docs/v2/engine-milestone.md)
- [Rust 桌面构建与使用](apps/desktop-native/README.md)
- [Windows Wails 对照版](apps/desktop/README.md)
- [架构及交互原型](docs/design/oryumo-v2/README.md)
- [命名与配置迁移](docs/branding.md)
- [Logo 与品牌资源](packages/branding/README.md)

V2 后端使用独立的 `github.com/Ele-W/oryumo/v2` 模块，需要 Go 1.26 或更新版本；前端需要 Node.js 22.12 或兼容的较新版本。

```powershell
cd apps/web
npm ci
npm run build
cd ../../v2
go run ./cmd/oryumo-v2 -create-user alice
go run ./cmd/oryumo-v2
```

创建账户时按终端提示输入密码。打开 <http://127.0.0.1:8090> 登录并登记设备，然后在 `v2` 目录执行 `go run ./cmd/oryumo-agent -insecure-loopback`。V2 没有默认账户或公开注册入口；远程 Agent 连接必须配置 TLS。

## 传统版本

根目录模块保留 TCP、UDP、HTTP、HTTPS、SOCKS5、P2P、配置文件及系统服务能力，与 V2 保持独立运行边界。

```sh
go build -o oryumo ./cmd/oryumo
go build -o oryumo-client ./cmd/oryumo-client
```

Windows 构建时为输出文件加上 `.exe`。服务端配置为 `conf/oryumo.conf`，客户端配置为 `conf/oryumo-client.conf`。在程序所在目录运行 `./oryumo`；客户端可运行 `./oryumo-client -server=服务器地址:8024 -vkey=客户端密钥`。

传统版本默认管理端口为 8080，配置中的示例管理账号为 `admin/123`，使用前必须自行修改；HTTP、HTTPS 和网桥默认端口为 80、443、8024。系统服务命令及高级设置见[传统版本文档](docs/README.md)。

## 构建与验证

```sh
go test ./bridge ./client ./lib/... ./server/... ./web/... ./cmd/oryumo ./cmd/oryumo-client
python scripts/check-branding.py
cd v2
go test ./...
go vet ./...
```

Web 前端在 `apps/web` 执行 `npm run build`；Rust 桌面包在仓库根目录执行 `python3 apps/desktop-native/scripts/build.py`。真实转发的浏览器检查流程见 [V2 开发说明](v2/README.md)。

## 许可证

项目保留 GNU GPL 第三版许可，全文见 [COPYING](COPYING)。第三方图标及其他依赖保留各自的许可证；连接复用内部包的来源和许可见 [lib/mux/README.md](lib/mux/README.md)。
