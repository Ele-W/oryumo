// 本文件描述当前已经实现的 V2 API；契约扩展时需同步 api-contract.md 和隔离测试。
export interface User { id: string; username: string }
export interface Device { id: string; name: string; platform: string; status: 'pending' | 'registered' | 'revoked'; created_at: number; online: boolean }
export interface Tunnel { id: string; device_id: string; name: string; protocol: 'tcp' | 'http'; target: string; public_endpoint: string; access_url: string; enabled: boolean; version: number; applied_version: number; last_error: string; state: 'pending_engine' | 'waiting_device' | 'running' | 'apply_failed' | 'paused' | 'device_revoked'; created_at: number }
export interface Policy { public_host: string; domain_suffix: string; port_min: number; port_max: number; device_limit: number; tunnel_limit: number; http_port: number }
export interface Session { user: User; policy: Policy; capabilities: { engine: boolean; device_registration: boolean } }
export interface AuditEvent { id: number; action: string; resource_id: string; created_at: number }
export interface Revision { version: number; snapshot: Tunnel; created_at: number }
// ClientConfig 为可移植的一次性接入文件，证书以内容携带，不能包含服务端路径或长期令牌。
export interface ClientConfig { format: 'oryumo-client-config'; version: 1; name: string; profile: { server: string; bridge: string; ca: string; insecure_loopback: boolean }; enrollment_code: string; expires_at: number }
export interface Enrollment { enrollment_code: string; expires_in: number; client_config?: ClientConfig }
export interface TunnelInput { device_id: string; name: string; protocol: 'tcp' | 'http'; target: string; public_port: number; subdomain: string; enabled: boolean }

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
  const csrf = document.cookie.split('; ').find(item => item.startsWith('oryumo_v2_csrf='))?.split('=')[1] ?? ''
  const timeout = AbortSignal.timeout(15000)
  const response = await fetch(`/api/v2${path}`, {
    method, credentials: 'same-origin', signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
    headers: { ...(accountID ? { 'X-ORYUMO-Account': accountID } : {}), ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}), ...(method !== 'GET' ? { 'X-CSRF-Token': csrf } : {}) },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (response.status === 204) return undefined as T
  const data = await response.json()
  if (!response.ok) throw new ApiError(response.status, data.error?.code ?? 'request_failed', data.error?.message ?? '请求失败，请重试')
  return data as T
}
