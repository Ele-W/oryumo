# TCP / HTTP 实际穿透里程碑

日期：2026-11-25。本次在原 V2 管理面上打通真实反向通道。代码与测试均在本地完成，没有修改生产配置、导入旧数据或发布服务。

## 本次完成的闭环

`网页登录 → 接入设备 → oryumo-agent 兑换一次性登记码 → 建立控制连接 → 创建 TCP/HTTP → 保存版本与事件 → Agent 探测本地目标并回执 → 服务端实际启动入口 → 外部请求经数据通道访问 → 暂停并关闭已有连接 → 恢复`。

目标地址由 Agent 在设备侧拨号，服务端没有直接访问目标的回退路径。退出网页登录保持 Agent 连接；停止 Agent 会使设备离线并回收入口；重启 Agent 按数据库最新版本恢复。设备撤销会同步断开控制、数据和公开监听，凭据不能再次接入。

## 架构落点及旧版边界

旧 `bridge.Bridge` 在认证、客户端编号和健康检查中直接读取 `lib/file` 全局状态，HTTP 核心也通过旧全局域名表路由；旧启动路径还有 `os.Exit` 和异步监听结果。直接嵌入会绕过新账户归属，并且无法可靠判断监听是否成功。

因此本次保留 Go、旧模块和旧协议代码，通过独立 `engine.Engine` 窄接口落地 TCP/HTTP 所需的新反向适配。**当前并未声称直接复用了旧 Bridge/代理实现或兼容旧 oryumo-client**。数据通道使用有界控制帧和每条连接独立的反向 TCP/TLS 通道；没有把引入旧全局身份作为兼容手段。UDP、SOCKS5、P2P、旧多路复用和迁移仍在后续范围，不能用这两类协议的成功推断其他能力已回归。

本次代码：`v2/internal/engine`（运行态、监听、Host 路由、连接回收）、`agent`（目标拨号、回执、重连）、`wire`（有界帧、半关闭）、`reconcile`（最新期望快照及事件结果）、`cmd/oryumo-agent`（登记和凭据文件）。HTTP 采用 Go 标准反向代理并清理伪造来源头，不开放任意目的地址的正向代理。

## 本地完整操作

先按 [V2 README](../../v2/README.md)构建 Web、创建账户。服务端示例，在 `v2` 目录运行：

```powershell
go run ./cmd/oryumo-v2 -domain-suffix tunnels.example.com
```

打开 <http://127.0.0.1:8090>，在设备页接入一台设备并获得一次性登记码。设备侧启动一个真实本地服务，例如已有开发服务 `127.0.0.1:3000`。另一个终端进入 `v2`：

```powershell
go run ./cmd/oryumo-agent -server http://127.0.0.1:8090 -bridge 127.0.0.1:8025 -insecure-loopback
```

按提示输入登记码；输入不回显。Agent 默认将设备身份保存在 `data/agent-credentials.json`，下次启动直接复用。登记码不放入命令行；自动化可使用 `ORYUMO_ENROLLMENT_CODE` 环境变量。每个凭据文件固定绑定管理面和 Bridge，意外更换地址会拒绝发送旧凭据。

1. 设备显示在线后，新建 **TCP**，目标 `127.0.0.1:3000`，公开端口选择 20000。等待“运行中”、生效版本与期望版本一致，再访问 <http://127.0.0.1:20000>。目标本身也可以是 SSH 或任意 TCP 服务。
2. 新建 **HTTP**，目标同上，平台子域名填 `web`。等待运行中，复制完整访问 URL。域名由 `web + 两段完整账户命名空间 + tunnels.example.com` 组成，URL 带默认公网端口 8081。
3. 本地没有该域名 DNS 时，向入口发送明确 Host：

```powershell
curl.exe -H 'Host: 从网页复制的完整域名，不含协议和端口' http://127.0.0.1:8081/
```

4. 点击暂停，TCP 监听关闭、HTTP Host 路由删除，已有数据连接和设备侧目标连接同步关闭；预留端口/域名仍属于当前账户。恢复后等实际回执再访问。
5. 撤销设备后，相关入口停止，旧凭据接入被拒绝。需要重新接入时创建新设备；本次没有提供已登记设备的凭据轮换功能。

## 远程连接参数

服务端配置自己的管理 HTTPS 来源、Agent 证书、公网绑定与域名，例如：

```powershell
go run ./cmd/oryumo-v2 -listen 127.0.0.1:8090 -origin https://oryumo.example.com -agent-listen 0.0.0.0:8025 -agent-cert certs/agent.pem -agent-key certs/agent-key.pem -public-ip 0.0.0.0 -public-host oryumo.example.com -domain-suffix tunnels.example.com -http-listen 0.0.0.0:8081 -http-public-port 8081
```

管理面 HTTPS 反向代理保留公开 Host。Agent 通道由本进程终止 TLS 1.3，证书须匹配设备使用的 Bridge 主机名。设备使用：

```powershell
go run ./cmd/oryumo-agent -server https://oryumo.example.com -bridge oryumo.example.com:8025 -credentials data/agent-credentials.json
```

私有 CA 通过 `-ca certs/ca.pem` 增补系统信任；需要独立证书主机名时用 `-tls-server-name`。没有跳过远程证书验证的参数。`-insecure-loopback` 仅允许显式回环 IP 的开发链路，不能用于远程连接。

HTTP 入口目前是明文 HTTP，`-http-public-port` 应对应真实外部端口，内置站点 HTTPS 证书管理未实现。公开端口、域名 DNS、防火墙与反向代理需要按部署环境配置；本地测试不证明真实公网已可达。

Agent CLI 凭据是文件存储：Unix 创建权限为 0600；Windows 继承所在目录的访问控制，应放在运行用户的受限数据目录。系统凭据存储、受保护 IPC 和桌面安装仍属于 P4。

## 状态、失败和恢复语义

| 情况 | 实际行为 |
|---|---|
| 保存成功 | 新版本、快照、outbox 同事务提交，先返回待应用，不预报运行成功。 |
| 目标可连接且监听成功 | 写入 `running` 和 `applied_version`；设备在线来自控制连接，不来自登记记录。 |
| 设备离线 | 回收公开入口和已有连接，显示 `waiting_device`；上线自动重建。 |
| 目标不可连接 | `apply_failed` 与脱敏原因；若是变更探测失败，保留已工作的上一版本。 |
| 公开端口被外部程序占用 | 不报成功；释放端口后自动重试同一版本，不另造配置版本。 |
| 回执丢失、版本不确定 | 主动断开会话并按最新快照重建，不宣称旧版本仍然可用。 |
| 暂停 | 先同步停止入口和现有流量，再由调和器记录目标暂停版本；保留数据库入口预留。 |
| 重复事件/过期回执 | 同版本应用幂等；状态条件写入当前版本，旧回执不能覆盖新版本。 |
| 服务重启 | 清除旧进程的运行状态，再由最新快照和设备回执恢复监听。 |

调和器合并历史待处理事件，只应用最新期望快照；成功/失败结果关联当前 outbox 版本，过期 pending 标为 failed 而不重新启用旧配置。心跳独立于目标探测，慢目标不会阻塞其他设备保活。当前仅为单服务进程模型，不支持多个服务端同时调和同一个数据库。

## 本次验证

- `go test ./... -count=1 -timeout=120s`：首阶段隔离与事务测试继续通过；新增真实 TLS Agent/API/TCP/HTTP 集成、二进制与半关闭、活动 HTTP 流暂停、端口冲突自动重试、失败变更保留旧版本、断线/重连/引擎重启、撤销断连、票据跨设备替换和重放拒绝、过期回执、schema 1→2 保留验证。
- `go vet ./...`、Windows `oryumo-v2` 和 `oryumo-agent` 构建；前端 TypeScript 与生产构建。
- `npm run verify`：启动独立服务端和实际 Agent，通过界面创建 TCP、HTTP，实际访问设备目标并验证暂停、恢复、撤销；同时验证账户切换、版本冲突草稿、复制地址、五种宽度和深色模式。测试使用回环临时端口，不占用生产入口。

尚未验证：公网/跨机现场链路、系统休眠与长时间弱网、压测/吞吐、macOS 运行与安装、桌面内存指标、旧 oryumo-client 协议兼容、高级协议、生产迁移、发布和回退演练。
