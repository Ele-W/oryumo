# 当前 V2 API 契约

本契约覆盖当前管理面及 TCP/HTTP 实际应用状态。基础路径 `/api/v2`，常规请求与响应使用 JSON，私密访问成功后升级为双向字节流，写入请求体上限 32 KiB。没有密码默认值、公开注册或管理员提权接口。机器可读契约见 [openapi.json](openapi.json)，操作与真实验收见 [引擎里程碑](engine-milestone.md)。

## 身份与错误

网页登录通过 HttpOnly 会话 Cookie 认证。登录请求显式发送 `remember:false` 时使用浏览器会话 Cookie，服务端最多保留 12 小时；`remember:true` 为登录账号签发固定 30 天的登录，打开网页自动进入。桌面工作台勾选后使用相同的固定期限，仅将会话票据存入系统凭据存储。下次打开先验证会话，再同步账号的设备和隧道。未传此字段的旧客户端保持 12 小时行为。退出、密码变更及停用均从服务端撤销相应登录。所有写操作继续校验会话所绑定的 CSRF 令牌。Cookie 为 SameSite=Strict，HTTPS 来源启用 Secure。跨来源请求和公开 Host 不匹配返回 403；反向代理必须保留公开 Host。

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
| `POST /devices/{id}/enrollment` | 无请求体 → `{enrollment_code,expires_in:600,client_config?}`，未撤销设备可换发，旧码和旧设备凭据立即失效，保留设备与隧道 | 会话 + CSRF，仅本账户 |
| `PUT /devices/{id}/connection` | `{paused:true/false}` → 204，幂等；暂停同步断开本设备，恢复允许原凭据重连 | 会话 + CSRF，仅本账户 |
| `PATCH /devices/{id}` | `{name}` → 204，修改设备名称 | 会话 + CSRF，仅本账户 |
| `DELETE /devices/{id}` | 无请求体 → 204，永久删除设备、密钥、隧道与版本历史，释放端口或域名，保留账户活动记录；已删除或越权返回 404 | 会话 + CSRF，仅本账户 |
| `POST /devices/{id}/revoke` | 无请求体 → 204，重复撤销幂等；同步断开 V2 控制/数据/监听 | 会话 + CSRF，仅本账户 |
| `POST /devices/enroll` | `{code}` → `{device_id,device_token}`，一次性消费，原始凭据仅此响应返回 | 一次性登记码；来源检查及限速 |
| `GET /agent/identity` | `{device_id}`，不返回资源/配置，不更新在线状态 | `Authorization: Bearer <device_token>` |
| `GET /tunnels` | `{items: Tunnel[]}` | 会话，仅本账户 |
| `POST /tunnels` | `TunnelInput` → `Tunnel`，201；保存后异步应用，不能把 201 当成可访问 | 会话 + CSRF，仅本账户设备 |
| `GET /tunnels/{id}` | `Tunnel`，附版本 ETag | 会话，仅本账户 |
| `DELETE /tunnels/{id}` | `{version}` → 204，关闭连接并释放公开入口，已变更的版本返回 409 | 会话 + CSRF，仅本账户 |
| `PATCH /tunnels/{id}` | `{name,target,enabled,version}` → 新版本 `Tunnel`；暂停同步关闭入口，随后更新回执 | 会话 + CSRF，仅本账户，版本不匹配 409 |
| `GET /tunnels/{id}/revisions` | `{items: Revision[]}`，最近 100 个快照 | 会话，仅本账户 |
| `GET /activity` | `{items: AuditEvent[]}`，最近 100 条脱敏记录 | 会话，仅本账户 |

`GET /traffic` 返回当前账户的 `day`（北京时间）、`today`、`total` 和按累计流量排序的隧道 `items`。上传为访问者发往设备的字节，下载为设备返回的字节。公开 TCP、HTTP 和私密访问均从实际转发计量，HTTP 包含转发的报文头。删除隧道后历史用量继续计入。支持时会话声明 `traffic`、`login_devices` 和 `desktop_remember`。

删除隧道会释放其入口。更换现有隧道入口、批量操作、隧道导出、SSE尚未纳入本契约。桌面维护从当前电脑的 Agent 读取连接日志并执行诊断。服务端的 `GET /activity` 提供账户操作记录，跨设备调阅 Agent 日志和诊断报告仍缺少服务端接口。系统浏览器 PKCE 和刷新令牌也尚未纳入本契约。TypeScript 类型目前人工维护于 `packages/api-client`。

## 私密访问与已登录电脑（0.1.10 候选版）

仅在会话能力 `private_access` 为真时显示新操作。Windows 客户端登录时在 `X-Oryumo-Desktop` 头提交经过 URL 编码的电脑名称，名称只用于展示。远程私密连接使用 HTTPS，开发明文仅允许回环。客户端直接使用当前登录会话发起每次连接，服务端验证会话期限、账号归属、生效版本及私密策略后才交付数据流。Agent 侧继续使用既有单次票据。

| 接口 | 行为 |
| --- | --- |
| `PUT /devices/{id}/privacy` | 请求体为 `{"private":true}` 或 `{"private":false}`。整台私密会关闭已有公开入口和连接，之后新建隧道继承限制。解除整机限制仍保留每条隧道的私密状态。 |
| `PUT /tunnels/{id}/privacy` | 提交 `private` 和当前 `version`。整台设备私密时拒绝单独公开。版本过期返回 409。 |
| `POST /tunnels/{id}/access` | 已登录的桌面客户端提交空正文、会话 Cookie、CSRF、`Connection: Upgrade` 和 `Upgrade: oryumo-stream`，使用 HTTP/1.1。成功返回 101，随后传输该隧道的业务数据。反向代理部署时需透传这两个升级头并允许长连接。 |
| `GET /logins` | 返回本账号有效登录的 `id, name, current, expires_at`，没有电脑标签的条目为普通网页或旧版会话。 |
| `DELETE /logins/{id}` | 退出选中的登录并结束该会话的私密数据流。其他电脑和现场设备继续运行。会话自然到期也会终止其私密连接。 |

新建请求可传 `private`。新版桌面和 Web 默认选“仅本人访问”，旧客户端省略此字段时沿用原公开语义。数据库升级到版本 5 时保留旧资源的策略。新私密隧道无需占用公网端口或域名，首次明确公开时才分配入口。原公开隧道改私密时保留其地址预留，随后重新公开可恢复原地址。私密草稿在不支持该能力的旧服务端上保留在本机。

## 客户端接入文件

完整服务启动后，创建设备和重新签发响应附带 `client_config`，网页将其下载为 `.oryumo.json`。字段为 `format="oryumo-client-config"`、`version=1`、`name`、`profile={server,bridge,ca,insecure_loopback}`、`enrollment_code` 和 Unix 秒 `expires_at`。文件与本次登记码共用有效期，不含账户密码、会话或长期设备令牌。未提供公开连接参数的嵌入式 API 实例省略此字段，保留原有响应兼容性。

管理地址绑定部署的公开 `-origin`，不读取请求的转发头；双网页模式的附加 HTTP 管理入口使用自己的来源；独立 HTTP 网页模式导出的桌面接入配置使用主 HTTPS 来源。Agent 地址默认使用主管理入口主机和实际监听端口，支持 `-agent-public-address` 覆盖端口映射或独立域名。证书以公开 PEM 内容内嵌，自签名证书自动随附，私有 CA 可用 `-client-ca` 提供；包含私钥的文件拒绝使用。

客户端通过原生 `import_config` 操作选择文件，校验格式、版本、64 KiB 大小上限、有效期、地址和证书后，复用设备密钥登记流程完成连接。服务端仍执行一次性消费和账户/撤销校验。已绑定连接拒绝覆盖；同地址未绑定项可重新导入恢复，原始登记码不写入客户端公开配置或日志。

## 模型语义

`User`：`id, username`。`Device`：`id, name, platform, status, connection_paused, created_at, online`。平台为 `windows/macos/linux/other`，状态为 `pending/registered/revoked`；`registered` 仅代表已兑换凭据，`online` 来自真实控制连接。`connection_paused` 跨重启保留，允许在暂停时签发和兑换密钥。持有效凭据的暂停设备访问身份和工作台接口返回 403（`device_paused`）；换钥后的旧凭据返回 401。

`TunnelInput`：`device_id, name, protocol, target, public_port, subdomain, enabled`。协议目前仅 `tcp/http`。TCP 必须从管理员策略端口池申请，`subdomain` 为空；HTTP 必须启用平台域名后缀，`public_port=0` 且 `subdomain` 为合法小写 DNS 标签。不接受任意自定义域名。目标为 `host:port` 或 `[IPv6]:port`。

`Tunnel`：`id, device_id, name, protocol, target, public_endpoint, access_url, enabled, version, applied_version, last_error, state, created_at`。`enabled/version` 为期望配置，`applied_version` 为真实生效版本，0 表示没有活动版本。`state=pending_engine/waiting_device/running/apply_failed/paused/device_revoked`。变更目标探测失败时保留上一活动版本，并提供脱敏 `last_error`；回执不确定时主动断开并重建，不能假报旧版本仍可用。

`access_url` 对 TCP 为主机与端口，对 HTTP 为包含外部端口的完整 URL。`public_endpoint` 是入口预留标识，必须结合实际状态判断能否访问。HTTP 同时需要 DNS 指向公开入口。暂停和撤销停止真实连接，但不释放数据库预留。

`Revision`：`version, snapshot: Tunnel, created_at`。创建初始版本为 1，每次有效保存递增；冲突不生成版本。快照、outbox 和变更审计同事务提交。调和器合并为最新期望状态，按真实结果标记事件，旧回执不能覆盖新版本。当前 Web 每两秒拉取快照，未实现 SSE。

`AuditEvent`：`id, action, resource_id, created_at`。不记录名称、目标、密码、会话令牌或设备原始凭据。时间为 Unix 秒，界面按浏览器本地时区显示。

`Policy`：`public_host, domain_suffix, port_min, port_max, device_limit, tunnel_limit, http_port`，由服务启动参数决定；不是用户可写配置。

## Agent 数据通道

设备通过独立 `-agent-listen` 地址建立控制及数据连接，不占用管理 API 路径。远程必须使用经过证书验证的 TLS；显式回环 IP 可以使用开发明文例外。控制消息采用不超过 16 KiB 的长度前缀 JSON，原始业务数据位于数据握手之后。服务端以设备凭据推导唯一设备，数据连接还必须兑换当前会话及隧道绑定的一次性票据。此协议不兼容旧 oryumo-client/vkey，不提供用户资源读取权限。

### 个人工作台同步

登录后从当前账户读取设备、隧道和收藏。设备密钥可读取本机已有隧道，账户会话授权创建、修改和删除服务端资源。未登录创建的草稿保存在本机；接入目标设备并登录其所属账户后自动发布。退出后后台连接继续运行。

| 请求 | 行为 |
| --- | --- |
| `GET /api/v2/favorites` | 返回当前账户已收藏的隧道标识数组 `items`。 |
| `PATCH /api/v2/tunnels/{id}/favorite` | 提交布尔字段 `enabled`。旧收藏迁移使用 `if_unset: true`，保留云端已有决定。删除隧道会同步清理收藏。 |
| `POST /api/v2/tunnels` | TCP 的 `public_port` 传零或省略时，在允许范围内分配未预留的端口；暂停保留入口，删除释放入口。池满返回 409 和 `port_pool_full`。 |
| 同一草稿重试 | 可选 `request_id` 为 64 位小写十六进制。在同一账户重复提交相同请求会返回首次创建的记录。参数不同返回 409，已删除返回 410。 |

会话能力字段 `account_favorites`、`auto_tcp_port` 和 `local_drafts` 由服务端声明。旧服务端继续使用本地收藏和显式端口，草稿会留在本机。
### 平台用户管理与本人改密

会话的 `user.role` 为 `admin` 或 `client`。所有接口继续执行会话、同源和写请求 CSRF 检查，平台角色不扩大个人资源的访问范围。密码至少 8 个 Unicode 字符。新开、重置和原先标记待改密的用户都可直接登录和使用工作台。兼容字段 `user.must_change_password` 返回 `false`。账号管理可使用显式启用的独立 HTTP 网页、HTTPS 或本机回环入口。独立 HTTP 网页以 `X-Oryumo-Web: 1` 选择 `oryumo_v2_session_http` 和 `oryumo_v2_csrf_http`，写请求仍需原会话的 CSRF 令牌。

| 接口 | 请求和结果 |
| --- | --- |
| `GET /admin/users` | 仅管理员。返回客户端账户的 ID、用户名、角色、状态、是否待改密及创建时间。 |
| `POST /admin/users` | 仅管理员。`{username,password}` 创建普通用户并返回 201，重名返回 409。 |
| `PUT /admin/users/{id}/password` | 仅管理员。`{password}` 重置普通用户的密码，收回该用户全部登录，成功返回 204。 |
| `PUT /admin/users/{id}/status` | 仅管理员。`{active}` 停用或恢复普通账号，保留设备、隧道与入口预留；成功返回 204。 |
| `PUT /account/password` | 登录用户。`{current_password,new_password}` 验证原密码后更新，结束该账户全部登录，返回 204。 |

### 设备白名单与免账号管理

会话增加 `access_control` 能力。公开入口按账号、设备或真实来源 IP 的设备白名单授权，默认仅所属账号和本设备可见、可用；私密策略优先。新增管理员 `/admin/access/devices`、共享 `/shared/catalog` 和 `/shared/tunnels/{id}/access` 接口，并为 `/agent/tunnels` 增加本设备写入。完整规则、请求格式和升级边界见 [设备访问白名单](device-access.md)。
