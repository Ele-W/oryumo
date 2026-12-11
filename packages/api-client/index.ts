// 本文件描述当前已经实现的 V2 API；契约扩展时需同步 api-contract.md 和隔离测试。
// 旧服务端不会发送角色；只有明确的管理员角色才显示平台入口。
export interface User { id: string; username: string; role?: 'admin' | 'client'; must_change_password?: boolean }
export interface ManagedAccount extends User { active: boolean; created_at: number }
// connection_paused 表示服务端的连接许可，与设备是否已登记分别保存。
// 访问方式由服务端执行，私密资源只在登录客户端打开。
export interface LoginSession { id: string; name: string; current: boolean; expires_at: number }
export interface Device { shared?: boolean; private?: boolean; id: string; name: string; platform: string; status: 'pending' | 'registered' | 'revoked'; connection_paused: boolean; created_at: number; online: boolean }
export interface Tunnel { access_controlled?: boolean; shared?: boolean; service_kind?: string; private?: boolean; id: string; device_id: string; name: string; protocol: 'tcp' | 'http'; target: string; public_endpoint: string; access_url: string; enabled: boolean; version: number; applied_version: number; last_error: string; state: 'pending_engine' | 'waiting_device' | 'running' | 'apply_failed' | 'paused' | 'device_revoked'; created_at: number }
export interface Policy { public_host: string; domain_suffix: string; port_min: number; port_max: number; device_limit: number; tunnel_limit: number; http_port: number }
// 统计方向以访问隧道的一端为准，服务端按北京时间汇总今日流量。
export interface ByteCount { upload: number; download: number }
export interface TrafficReport { day: string; today: ByteCount; total: ByteCount; items: (ByteCount & { id: string; name: string; device_id: string; device: string })[] }
// 服务端显式声明单条隧道删除能力，兼容仍在使用旧接口的部署。
export interface Session { user: User; policy: Policy; capabilities: { access_control?: boolean; engine: boolean; device_registration: boolean; tunnel_delete?: boolean; private_access?: boolean; account_favorites?: boolean; auto_tcp_port?: boolean; traffic?: boolean; login_devices?: boolean } }
export interface AuditEvent { id: number; action: string; resource_id: string; created_at: number }
export interface Revision { version: number; snapshot: Tunnel; created_at: number }
// ClientConfig 为可移植的一次性接入文件，证书以内容携带，不能包含服务端路径或长期令牌。
export interface ClientConfig { format: 'oryumo-client-config'; version: 1; name: string; profile: { server: string; bridge: string; ca: string; insecure_loopback: boolean }; enrollment_code: string; expires_at: number }
export interface Enrollment { enrollment_code: string; expires_in: number; client_config?: ClientConfig }
export interface TunnelInput { private?: boolean; device_id: string; name: string; protocol: 'tcp' | 'http'; target: string; public_port: number; subdomain: string; enabled: boolean }

// ApiError 保留 HTTP 状态，使页面能分别处理登录失效、版本冲突和普通校验错误。
export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) { super(message) }
}

// 当前标签页绑定的账户用于阻止其他标签页切换 Cookie 后，旧页面继续操作新账户资源。
let accountID = ''
export function bindAccount(id: string) { accountID = id }

// 桌面可注入受控原生传输；Web 仍使用同源 fetch，不共享任何登录凭据。
type NativeTransport = (path: string, method: string, body?: unknown) => Promise<unknown>
let nativeTransport: NativeTransport | undefined
export function configureNativeTransport(transport: NativeTransport) { nativeTransport = transport }

// request 每次读取当前 CSRF Cookie，避免切换账户后复用旧令牌；超时会终止请求。
export async function request<T>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal): Promise<T> {
  if (nativeTransport) return await nativeTransport(path, method, body) as T
  // 同一主机的 HTTP 网页和 TLS 桌面入口可能共存，优先选取网页专用令牌。
  const plainWeb = window.location.protocol === 'http:'
  const cookies = document.cookie.split('; ')
  const token = (name: string) => cookies.find(item => item.startsWith(name + '='))?.split('=')[1]
  const csrf = (plainWeb ? token('oryumo_v2_csrf_http') : undefined) ?? token('oryumo_v2_csrf') ?? ''
  const timeout = AbortSignal.timeout(15000)
  const response = await fetch(`/api/v2${path}`, {
    method, credentials: 'same-origin', signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    headers: { ...(plainWeb ? { 'X-Oryumo-Web': '1' } : {}), ...(accountID ? { 'X-ORYUMO-Account': accountID } : {}), ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}), ...(method !== 'GET' ? { 'X-CSRF-Token': csrf } : {}) },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (response.status === 204) return undefined as T
  const data = await response.json()
  if (!response.ok) throw new ApiError(response.status, data.error?.code ?? 'request_failed', data.error?.message ?? '请求失败，请重试')
  return data as T
}
