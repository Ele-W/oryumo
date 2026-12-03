# Oryumo V2 开发入口

2026-11-25 开始按已提交的[架构与交互设计](../docs/superpowers/specs/2026-11-24-oryumo-v2-design.md)实施。当前已打通**账户登录 → 设备登记 → 真实 Agent → 创建 TCP/HTTP → 应用回执 → 访问 → 暂停/恢复**，并提供配置历史、配额和脱敏活动记录。

配置保存和实际生效仍分别追踪；只有设备目标探测成功并完成公开监听后才显示“运行中”。[Rust + Slint 桌面预览](../apps/desktop-native/README.md)支持 macOS / Windows，窗口与独立 Go Agent 分开运行。托盘、安装器和双平台性能验收尚未完成。引擎操作与验收见 [TCP/HTTP 实际穿透里程碑](../docs/v2/engine-milestone.md)。

## 目录与构建边界

- `v2/cmd/oryumo-v2`：管理面、反向通道和转发服务入口；`v2/cmd/oryumo-agent`：设备侧无界面客户端。
- `v2/internal/domain`、`auth`、`application`、`repository`、`api`：资源、凭据、用例、事务存储和 HTTP 接口。
- `v2/internal/engine`、`agent`、`wire`、`reconcile`：真实转发、设备生命周期、有界控制帧和配置调和。
- `apps/web`：Vue 3 + TypeScript + Vite 中文用户控制台。
- `packages/api-client`、`packages/design-tokens`：当前接口类型与共享设计令牌。
- [实现状态与验证记录](../docs/v2/implementation-status.md)、[当前 API 契约](../docs/v2/api-contract.md)。

迁移期采用独立 Go 模块，最低 Go **1.26**，不会升级旧模块的 Go 1.15 声明、网络依赖或写入旧版数据。后续 Engine 适配稳定后再决定合并构建。前端需要 Node.js 22.12+ 或兼容的较新版本；本次使用 Node.js 24.19、Go 1.27.4 完成验证。

## 本地启动

在仓库根目录先构建 Web：

```powershell
cd apps/web
npm ci
npm run build
cd ../../v2
go run ./cmd/oryumo-v2 -create-user alice
go run ./cmd/oryumo-v2
```

创建账户时在终端输入密码，输入不回显。用户名支持 3–48 位字母、数字及 `_.-`，密码为 12–72 字节。**没有默认账户、默认密码或公开注册接口。** 需要另一个隔离账户时再执行一次 `-create-user`。自动化环境可通过 `ORYUMO_INITIAL_PASSWORD` 传递初始密码，不要把密码写进命令行或提交到仓库。

打开 <http://127.0.0.1:8090>，接入设备后在另一个终端进入 `v2`，启动客户端并按提示输入一次性登记码：

```powershell
go run ./cmd/oryumo-agent -insecure-loopback
```

网页显示设备“在线”后创建 TCP 隧道，填写设备侧真实监听的目标，例如 `127.0.0.1:3000`。等待“运行中”，再通过公开入口访问。HTTP 流程及远程 TLS 参数见配套[里程碑文档](../docs/v2/engine-milestone.md)。

浏览器必须使用 `127.0.0.1`，不能在未调整 `-origin` 时改成 `localhost`；API 会验证公开 Host 与请求 Origin。默认数据库为 `v2/data/oryumo-v2.db`，Agent 凭据为 `v2/data/agent-credentials.json`，已加入 Git 忽略。首次启动会将数据库 schema 1 原子升级为 2，保留资源、入口、版本和事件。正常关闭服务后备份整个数据目录，避免只复制仍在写入的 SQLite 主文件而遗漏 WAL。

本次工作区的临时工具链为 `../.tools/go/bin/go.exe`，未修改系统 PATH，也不纳入仓库；其他机器请安装自己的 Go。没有系统 `go` 命令时可在 `v2` 中以 `& '../.tools/go/bin/go.exe'` 替代上述 `go`。

## 入口策略与配置状态

默认管理面为 `127.0.0.1:8090`，Agent 通道为 `127.0.0.1:8025`，TCP 监听绑定 `127.0.0.1`、端口池为 20000–29999；每个账户最多 10 个有效设备、50 条隧道。可通过以下启动参数修改：

```powershell
go run ./cmd/oryumo-v2 -public-host edge.example.com -port-min 20000 -port-max 29999 -domain-suffix tunnels.example.com
```

HTTP 默认关闭；提供 `-domain-suffix` 后启用 `127.0.0.1:8081` 的 Host 路由监听。`-http-listen` 设置监听，`-http-public-port` 设置对外访问端口，网页给出含该端口的完整 HTTP URL。平台入口使用“用户标签 + 完整账户命名空间 + 平台后缀”，不允许直接填写任意自定义域名。访问前须将网页生成的域名解析至服务器；本地测试可使用 `curl.exe -H 'Host: 网页生成的域名' http://127.0.0.1:8081/`。

登记码为十分钟有效的一次性高熵码，供新 Agent 兑换，不能当作旧 oryumo-client 的 vkey。只有真实控制连接存在时才显示设备“在线”。关闭登记码弹层后不再显示原码；待登记设备可以重新生成，并使旧码失效。已经登记的 Agent 重启会复用凭据文件，无需再次兑换。

Windows 客户端可在创建设备后直接“导出客户端配置”，再在 Oryumo Connect 点击“导入配置并连接”，无需手填服务器、通道和密钥。配置沿用登记码的十分钟有效期。公开 Agent 地址默认采用 `-origin` 主机与实际 Agent 端口；NAT 或独立通道域名通过 `-agent-public-address 主机:端口` 指定。自签名证书自动随附，私有 CA 可通过 `-client-ca 公开根证书.pem` 随附；禁止提供私钥文件。

状态包括待应用、待设备上线、运行中、应用失败、已暂停和设备已撤销。暂停会关闭入口及已有连接，同时保留数据库预留；当前尚无删除或更换公开入口功能。配置修改创建新版本，旧版本写入返回 409。调和器将快照与 outbox 结果关联，失败自动重试；服务重启会重新验证和建立监听，过期回执不能覆盖新版本。

退出网页登录只撤销当前会话，Agent 继续连接。设备页“撤销”会删除凭据、停用配置并同步断开 V2 控制和数据连接。新反向协议不接收旧 oryumo-client/vkey，旧版 Bridge 保留独立运行边界。

## 开发与验证

后端，在 `v2` 中：

```powershell
go test ./... -count=1 -timeout=120s
go vet ./...
go build -o bin/oryumo-v2.exe ./cmd/oryumo-v2
go build -o bin/oryumo-agent.exe ./cmd/oryumo-agent
```

前端，在 `apps/web` 中：

```powershell
npm ci
npm run build
npm run verify
```

浏览器验证创建临时数据库、随机密码和两个测试账户，启动服务端、实际 Agent 和设备侧目标，验证 TCP/HTTP 应用、访问、暂停、恢复、撤销及隔离后关闭进程。Windows 默认使用本机 Chrome；可用 `ORYUMO_WEB_BROWSER` 指定浏览器路径，也可安装 Playwright Chromium。非 Windows 平台编译为 `v2/bin/oryumo-v2` 和 `v2/bin/oryumo-agent`。报告与截图位于 `apps/web/.verification/`，不提交测试数据库。

需要 Vite 热更新时，在后端使用 `-origin http://127.0.0.1:5173`，然后在 `apps/web` 执行 `npm run dev`。开发代理保留公开 Host。生产构建与 API 默认同源，不开放通配跨域。

远程访问须配置监听地址与 `-origin`。管理 HTTPS 可由同源反向代理终止并保留公开 Host。非回环 Agent 通道强制 TLS，使用 `-agent-cert`、`-agent-key`；新 Agent 默认校验证书，可用 `-ca` 添加私有 CA。开发明文例外仅限显式回环 IP。HTTP 网站入口当前为明文 HTTP Host 路由，尚无内置 HTTPS 站点证书管理；生产发布验收未完成。
