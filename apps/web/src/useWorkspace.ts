import { ref } from 'vue'
import { ApiError, bindAccount, request, type AuditEvent, type Device, type Session, type Tunnel } from '../../../packages/api-client'

// 每次会话改变都取消旧请求并递增代数，防止晚到响应污染新账户界面。
export function useWorkspace() {
  const session = ref<Session | null>(null)
  const devices = ref<Device[]>([])
  const tunnels = ref<Tunnel[]>([])
  const activity = ref<AuditEvent[]>([])
  const loading = ref(false)
  const error = ref('')
  let controller = new AbortController()
  let generation = 0
  let refreshID = 0

  // clear 清理全部个人数据，取消订阅式请求；UI 不在本地持久化资源或凭据。
  function clear() {
    generation++
    bindAccount('')
    controller.abort()
    controller = new AbortController()
    session.value = null
    devices.value = []
    tunnels.value = []
    activity.value = []
    error.value = ''
  }

  // refresh 先完整读取当前账户快照再替换，任一接口失败时保留已显示的数据并提示重试。
  async function refresh() {
    const current = generation
    const snapshotID = ++refreshID
    loading.value = true
    error.value = ''
    try {
      const identity = await request<Session>('/session', 'GET', undefined, controller.signal)
      if (current !== generation || snapshotID !== refreshID) return
      // 已认证但资源读取失败时仍保留工作台与重试入口，避免无提示地返回登录表单。
      if (session.value && session.value.user.id !== identity.user.id) { devices.value = []; tunnels.value = []; activity.value = [] }
      session.value = identity
      bindAccount(identity.user.id)
      const [deviceData, tunnelData, eventData] = await Promise.all([
        request<{ items: Device[] }>('/devices', 'GET', undefined, controller.signal),
        request<{ items: Tunnel[] }>('/tunnels', 'GET', undefined, controller.signal),
        request<{ items: AuditEvent[] }>('/activity', 'GET', undefined, controller.signal),
      ])
      if (current !== generation || snapshotID !== refreshID) return
      devices.value = deviceData.items
      tunnels.value = tunnelData.items
      activity.value = eventData.items
    } catch (err) {
      if (current !== generation || snapshotID !== refreshID) return
      if (err instanceof ApiError && err.status === 401) clear()
      else error.value = message(err)
    } finally { if (current === generation && snapshotID === refreshID) loading.value = false; else if (!session.value) loading.value = false }
  }

  // login 完成服务端认证后才加载资源；失败不保留旧账户上下文。
  async function login(username: string, password: string) {
    clear()
    await request('/auth/login', 'POST', { username, password }, controller.signal)
    await refresh()
  }

  // logout 只有服务器确认撤销后才退出；失败时保留错误及重试路径。
  async function logout() {
    await request('/auth/logout', 'POST', undefined, controller.signal)
    clear()
  }

  return { session, devices, tunnels, activity, loading, error, refresh, login, logout, clear }
}

// message 给网络和业务错误提供统一中文回退，不把未知对象直接展示为字符串。
export function message(error: unknown) { return error instanceof ApiError ? error.message : '暂时无法连接服务器，请检查服务后重试' }
