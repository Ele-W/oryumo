import { ref } from 'vue'
import { ApiError, bindAccount, request, type TrafficReport, type AuditEvent, type LoginSession, type Device, type Session, type Tunnel } from '../../../packages/api-client'

// 每次会话改变都取消旧请求并递增代数，防止晚到响应污染新账户界面。
export function useWorkspace() {
  const session = ref<Session | null>(null)
  const devices = ref<Device[]>([])
  const tunnels = ref<Tunnel[]>([])
  // 收藏随已验证的账户快照刷新，退出后立即清空。
  // 会话清单与账户快照一起替换，切换账号时及时清空。
  // 统计只在用量页加载，退出和账号切换时立即清除。
  const traffic = ref<TrafficReport | null>(null)
  const showTraffic = ref(false)
  const logins = ref<LoginSession[]>([])
  const favorites = ref<string[]>([])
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
    logins.value = []
    traffic.value = null
    favorites.value = []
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
      if (session.value && session.value.user.id !== identity.user.id) { devices.value = []; tunnels.value = []; favorites.value = []; logins.value = []; traffic.value = null; activity.value = [] }
      session.value = identity
      bindAccount(identity.user.id)
      const [deviceData, tunnelData, eventData, favoriteData, loginData, trafficData] = await Promise.all([
        request<{ items: Device[] }>('/devices', 'GET', undefined, controller.signal),
        request<{ items: Tunnel[] }>('/tunnels', 'GET', undefined, controller.signal),
        request<{ items: AuditEvent[] }>('/activity', 'GET', undefined, controller.signal),
        identity.capabilities.account_favorites ? request<{ items: string[] }>('/favorites', 'GET', undefined, controller.signal) : { items: [] },
        (identity.capabilities.login_devices || identity.capabilities.private_access) ? request<{ items: LoginSession[] }>('/logins', 'GET', undefined, controller.signal) : { items: [] },
        showTraffic.value && identity.capabilities.traffic ? request<TrafficReport>('/traffic', 'GET', undefined, controller.signal) : null,
      ])
      if (current !== generation || snapshotID !== refreshID) return
      devices.value = deviceData.items
      tunnels.value = tunnelData.items
      activity.value = eventData.items
      traffic.value = trafficData
      logins.value = loginData.items
      favorites.value = favoriteData.items
    } catch (err) {
      if (current !== generation || snapshotID !== refreshID) return
      if (err instanceof ApiError && err.status === 401) clear()
      else error.value = message(err)
    } finally { if (current === generation && snapshotID === refreshID) loading.value = false; else if (!session.value) loading.value = false }
  }

  // login 完成服务端认证后才加载资源；失败不保留旧账户上下文。
  async function login(username: string, password: string, remember: boolean) {
    clear()
    await request('/auth/login', 'POST', { username, password, remember }, controller.signal)
    await refresh()
  }

  // logout 只有服务器确认撤销后才退出；失败时保留错误及重试路径。
  async function logout() {
    await request('/auth/logout', 'POST', undefined, controller.signal)
    clear()
  }

  return { traffic, showTraffic, session, devices, tunnels, logins, favorites, activity, loading, error, refresh, login, logout, clear }
}

// message 给网络和业务错误提供统一中文回退，不把未知对象直接展示为字符串。
export function message(error: unknown) { return error instanceof ApiError ? error.message : '暂时无法连接服务器，请检查服务后重试' }
