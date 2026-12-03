# 当前 V2 API 契约

本契约覆盖当前管理面及 TCP/HTTP 实际应用状态。基础路径 `/api/v2`，请求与响应均为 JSON，写入请求体上限 32 KiB。没有密码默认值、公开注册或管理员提权接口。机器可读契约见 [openapi.json](openapi.json)，操作与真实验收见 [引擎里程碑](engine-milestone.md)。

## 身份与错误

网页登录通过 `oryumo_v2_session` HttpOnly Cookie 认证，有效期 12 小时。所有会话写操作要求 `X-CSRF-Token`，其值来自同源的 `oryumo_v2_csrf` Cookie。Cookie 为 SameSite=Strict，HTTPS 来源启用 Secure。GET 不产生配置变更。跨来源请求和公开 Host 不匹配返回 403；反向代理必须保留公开 Host。

所有者由会话推导，不能在请求体传入。额外字段会被拒绝。

Web 还会发送可选 `X-ORYUMO-Account` 头，绑定当前标签页已经加载的账户；与真实会话不一致时返回 401 并清空旧页上下文，防止其他标签页切换共享 Cookie 后发生串台。此头不能指定或替代认证身份。

```json
{"error":{"code":"conflict","message":"资源已变更或公开入口已被占用，请刷新后重试"}}
```

状态码：400 输入错误；401 登录或设备凭据无效；403 来源/CSRF 拒绝；404 资源不存在或无权访问；409 版本冲突、入口冲突或配额已满；415 请求体非 JSON；429 尝试过于频繁；500 存储/内部错误，原始细节不返回客户端。列表空结果始终为 `{"items":[]}`。

## 已实现接口

| 方法与路径 | 请求 / 响应 | 授权 |
|---|---|---|
| `POST /auth/login` | `{username,password}` → `{user}`，设置会话与 CSRF Cookie | 无会话；来源检查及每 IP/路径每分钟 10 次限速 |
| `GET /session` | `{user,policy,capabilities}`；完整服务 `capabilities.engine=true` | 会话 |
| `POST /auth/logout` | 无请求体 → 204，撤销当前会话及清除 Cookie | 会话 + CSRF |
| `GET /devices` | `{items: Device[]}` | 会话，仅本账户 |
| `POST /devices` | `{name,platform}` → `{device,enrollment_code,expires_in:600,client_config?}` | 会话 + CSRF |
| `POST /devices/{id}/enrollment` | 无请求体 → `{enrollment_code,expires_in:600,client_config?}`，仅待登记设备 | 会话 + CSRF，仅本账户 |
| `POST /devices/{id}/revoke` | 无请求体 → 204，重复撤销幂等；同步断开 V2 控制/数据/监听 | 会话 + CSRF，仅本账户 |
| `POST /devices/enroll` | `{code}` → `{device_id,device_token}`，一次性消费，原始凭据仅此响应返回 | 一次性登记码；来源检查及限速 |
| `GET /agent/identity` | `{device_id}`，不返回资源/配置，不更新在线状态 | `Authorization: Bearer <device_token>` |
| `GET /tunnels` | `{items: Tunnel[]}` | 会话，仅本账户 |
| `POST /tunnels` | `TunnelInput` → `Tunnel`，201；保存后异步应用，不能把 201 当成可访问 | 会话 + CSRF，仅本账户设备 |
| `GET /tunnels/{id}` | `Tunnel`，附版本 ETag | 会话，仅本账户 |
| `PATCH /tunnels/{id}` | `{name,target,enabled,version}` → 新版本 `Tunnel`；暂停同步关闭入口，随后更新回执 | 会话 + CSRF，仅本账户，版本不匹配 409 |
| `GET /tunnels/{id}/revisions` | `{items: Revision[]}`，最近 100 个快照 | 会话，仅本账户 |
| `GET /activity` | `{items: AuditEvent[]}`，最近 100 条脱敏记录 | 会话，仅本账户 |

桌面系统浏览器 PKCE、刷新令牌、密码修改、删除/更换隧道入口、批量、隧道导出、日志、SSE、流量、管理员操作不属于当前契约。TypeScript 类型目前人工维护于 `packages/api-client`，尚未宣称由 OpenAPI 自动生成。

## 客户端接入文件

完整服务启动后，创建设备和重新签发响应附带 `client_config`，网页将其下载为 `.oryumo.json`。字段为 `format="oryumo-client-config"`、`version=1`、`name`、`profile={server,bridge,ca,insecure_loopback}`、`enrollment_code` 和 Unix 秒 `expires_at`。文件与本次登记码共用有效期，不含账户密码、会话或长期设备令牌。未提供公开连接参数的嵌入式 API 实例省略此字段，保留原有响应兼容性。

管理地址绑定部署的公开 `-origin`，不读取请求的转发头；附加 HTTP 管理入口使用自己的来源。Agent 地址默认使用主管理入口主机和实际监听端口，支持 `-agent-public-address` 覆盖端口映射或独立域名。证书以公开 PEM 内容内嵌，自签名证书自动随附，私有 CA 可用 `-client-ca` 提供；包含私钥的文件拒绝使用。

客户端通过原生 `import_config` 操作选择文件，校验格式、版本、64 KiB 大小上限、有效期、地址和证书后，复用设备密钥登记流程完成连接。服务端仍执行一次性消费和账户/撤销校验。已绑定连接拒绝覆盖；同地址未绑定项可重新导入恢复，原始登记码不写入客户端公开配置或日志。

## 模型语义

`User`：`id, username`。`Device`：`id, name, platform, status, created_at, online`。平台为 `windows/macos/linux/other`，状态为 `pending/registered/revoked`；`registered` 仅代表已兑换凭据，`online` 来自真实控制连接。

`TunnelInput`：`device_id, name, protocol, target, public_port, subdomain, enabled`。协议目前仅 `tcp/http`。TCP 必须从管理员策略端口池申请，`subdomain` 为空；HTTP 必须启用平台域名后缀，`public_port=0` 且 `subdomain` 为合法小写 DNS 标签。不接受任意自定义域名。目标为 `host:port` 或 `[IPv6]:port`。

`Tunnel`：`id, device_id, name, protocol, target, public_endpoint, access_url, enabled, version, applied_version, last_error, state, created_at`。`enabled/version` 为期望配置，`applied_version` 为真实生效版本，0 表示没有活动版本。`state=pending_engine/waiting_device/running/apply_failed/paused/device_revoked`。变更目标探测失败时保留上一活动版本，并提供脱敏 `last_error`；回执不确定时主动断开并重建，不能假报旧版本仍可用。

`access_url` 对 TCP 为主机与端口，对 HTTP 为包含外部端口的完整 URL。`public_endpoint` 是入口预留标识，必须结合实际状态判断能否访问。HTTP 同时需要 DNS 指向公开入口。暂停和撤销停止真实连接，但不释放数据库预留。

`Revision`：`version, snapshot: Tunnel, created_at`。创建初始版本为 1，每次有效保存递增；冲突不生成版本。快照、outbox 和变更审计同事务提交。调和器合并为最新期望状态，按真实结果标记事件，旧回执不能覆盖新版本。当前 Web 每两秒拉取快照，未实现 SSE。

`AuditEvent`：`id, action, resource_id, created_at`。不记录名称、目标、密码、会话令牌或设备原始凭据。时间为 Unix 秒，界面按浏览器本地时区显示。

`Policy`：`public_host, domain_suffix, port_min, port_max, device_limit, tunnel_limit, http_port`，由服务启动参数决定；不是用户可写配置。

## Agent 数据通道

设备通过独立 `-agent-listen` 地址建立控制及数据连接，不占用管理 API 路径。远程必须使用经过证书验证的 TLS；显式回环 IP 可以使用开发明文例外。控制消息采用不超过 16 KiB 的长度前缀 JSON，原始业务数据位于数据握手之后。服务端以设备凭据推导唯一设备，数据连接还必须兑换当前会话及隧道绑定的一次性票据。此协议不兼容旧 oryumo-client/vkey，不提供用户资源读取权限。
