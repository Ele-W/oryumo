import { ApiError, configureNativeTransport, type Session } from '../../../packages/api-client'

// 原生绑定仅暴露固定 API 和本机操作，不向脚本返回 Cookie、设备密钥或任意文件访问能力。
export interface Profile { server: string; bridge: string; ca: string; insecure_loopback: boolean }
export interface LocalStatus { bound: boolean; different_account: boolean; device_id?: string; running: boolean; connected: boolean; error?: string; logs?: { time: number; message: string }[] }
interface NativeResponse { status: number; body: string }
interface NativeApp {
  Boot(): Promise<{ profile: Profile; platform: string; hostname: string; background_available: boolean }>
  Login(profile: Profile, username: string, password: string): Promise<NativeResponse>
  Request(method: string, path: string, body: string): Promise<NativeResponse>
  Logout(): Promise<void>
  Local(operation: string): Promise<LocalStatus>
  BindDevice(name: string): Promise<LocalStatus>
  ResetLocal(confirm: boolean): Promise<void>
  Copy(text: string): Promise<void>
  CloseWindow(): Promise<void>
}
declare global { interface Window { go?: { desktop?: { App?: NativeApp } } } }

export function native(): NativeApp {
  const api = window.go?.desktop?.App
  if (!api) throw new Error('桌面原生绑定尚未就绪，请使用完整桌面程序启动')
  return api
}

// parse 与 Web 共用错误类型，版本冲突和认证失效均保留服务器真实状态。
export function parse<T>(response: NativeResponse): T {
  if (response.status === 204) return undefined as T
  let body
  try { body = JSON.parse(response.body) } catch { throw new Error('服务器响应格式无效') }
  if (response.status < 200 || response.status >= 300) throw new ApiError(response.status, body.error?.code ?? 'request_failed', body.error?.message ?? '操作未完成')
  return body as T
}
export async function login(profile: Profile, username: string, password: string) { return parse<Session>(await native().Login(profile, username, password)) }
export function errorMessage(error: unknown) { return error instanceof Error ? error.message : typeof error === 'string' ? error : '操作未完成，请重试' }

// 该传输只由桌面入口加载，网页控制台继续使用原来的同源 fetch。
configureNativeTransport(async (path, method, body) => parse(await native().Request(method, path, body === undefined ? '' : JSON.stringify(body))))
