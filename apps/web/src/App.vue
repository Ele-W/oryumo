<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Activity, ChevronRight, Copy, Download, LayoutDashboard, LogOut, Monitor, Pause, Play, Plus, RefreshCw, Search, Star, Shield, Trash2, Waypoints, X, ChartNoAxesCombined } from 'lucide-vue-next'
import { ApiError, request, type Device, type Enrollment, type Tunnel, type TunnelInput } from '../../../packages/api-client'
import LoginView from './components/LoginView.vue'
import OryumoLogo from './components/OryumoLogo.vue'
import TunnelWizard from './components/TunnelWizard.vue'
import TunnelDetail from './components/TunnelDetail.vue'
import TunnelDeleteDialog from './components/TunnelDeleteDialog.vue'
import AccountManager from './components/AccountManager.vue'
import DeviceAccessManager from './components/DeviceAccessManager.vue'
import SharedResources from './components/SharedResources.vue'
import PasswordForm from './components/PasswordForm.vue'
import { message, useWorkspace } from './useWorkspace'

const { traffic, showTraffic, session, devices, tunnels, logins, favorites, activity, loading, error, refresh, login, logout, clear } = useWorkspace()
const loginNotice = ref('')
const nav = ref('tunnels')
// 切换至用量页时立即拉取，之后随工作台轮询刷新。
watch(nav, page => { showTraffic.value = page === 'usage'; if (showTraffic.value && session.value) void refresh() })
// 使用标准二进制单位，避免小流量被取整成零。
function formatBytes(bytes: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB', 'EiB']
  const power = bytes > 0 ? Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024))) : 0
  return `${(bytes / 1024 ** power).toLocaleString('zh-CN', { maximumFractionDigits: 1 })} ${units[power]}`
}
const search = ref('')
const filter = ref('all')
// 收藏筛选使用与桌面端相同的账户记录。
const favoritesOnly = ref(false)
const busy = ref(false)
const actionError = ref('')
const toast = ref('')
const wizard = ref(false)
// 设备行新建时锁定所属设备，列表页新建仍由用户选择。
const wizardDevice = ref('')
const selectedID = ref('')
// 列表和详情使用同一确认目标，设备重名时仍按最初看到的隧道编号和版本提交。
const tunnelToDelete = ref<{ tunnel: Tunnel; deviceName: string } | null>(null)
const latestDeleteTarget = computed(() => tunnels.value.find(t => t.id === tunnelToDelete.value?.tunnel.id))
const deviceDialog = ref<HTMLDialogElement>()
const deviceName = ref('')
const platform = ref('windows')
const enrollment = ref<Enrollment | null>(null)
// 保存打开弹层时选中的设备，以便用户确认断线影响后再签发新密钥。
const renewalTarget = ref<Device | null>(null)
const removalDialog = ref<HTMLDialogElement>()
const removalTarget = ref<Device | null>(null)
// 撤销会保留设备和公开入口，删除会释放入口；确认文案和接口由同一个操作类型决定。
const removalMode = ref<'revoke' | 'delete'>('revoke')
const affectedTunnels = computed(() => tunnels.value.filter(tunnel => tunnel.device_id === removalTarget.value?.id).length)
let toastTimer: ReturnType<typeof setTimeout>

const navigation = [
  { id: 'shared', title: '共享连接', icon: Waypoints },
  { id: 'overview', title: '概览', icon: LayoutDashboard }, { id: 'tunnels', title: '隧道', icon: Waypoints },
  { id: 'devices', title: '设备', icon: Monitor }, { id: 'usage', title: '用量', icon: ChartNoAxesCombined },
  { id: 'activity', title: '活动记录', icon: Activity }, { id: 'security', title: '账户安全', icon: Shield },
]
// 后台与个人资源共用导航框架，平台入口只向服务器确认的管理员显示。
const visibleNavigation = computed(() => session.value?.user.role === 'admin' ? [...navigation, {id:'users', title:'用户管理', icon:Shield}, {id:'access', title:'访问控制', icon:Shield}] : navigation)
const title = computed(() => visibleNavigation.value.find(item => item.id === nav.value)?.title ?? '隧道')
const activeDevices = computed(() => devices.value.filter(d => d.status !== 'revoked'))
const selected = computed(() => tunnels.value.find(t => t.id === selectedID.value))
const filtered = computed(() => tunnels.value.filter(t => (!favoritesOnly.value || favorites.value.includes(t.id)) && (filter.value === 'all' || t.state === filter.value) && `${devices.value.find(device => device.id === t.device_id)?.name ?? ''} ${t.name} ${t.target} ${t.public_endpoint}`.toLowerCase().includes(search.value.toLowerCase())))
const pending = computed(() => tunnels.value.filter(t => ['pending_engine', 'waiting_device', 'apply_failed'].includes(t.state)).length)
const running = computed(() => tunnels.value.filter(t => t.state === 'running').length)

// 文案只描述当前实现阶段，不把已登记设备标为在线或把保存状态标为运行中。
const stateText: Record<string, string> = { pending_engine: '待应用', waiting_device: '待设备上线', running: '运行中', apply_failed: '应用失败', paused: '已暂停', device_revoked: '设备已撤销' }
const deviceText: Record<string, string> = { pending: '待登记', registered: '离线', revoked: '已撤销' }
// 活动记录显示账号操作类型，不记录或回显密码。
const actionText: Record<string, string> = { 'account.init_admin': '初始化平台管理员', 'account.create': '开通客户端用户', 'account.reset_password': '重置客户端密码', 'account.change_password': '修改本人密码', 'account.disable': '停用客户端用户', 'account.enable': '恢复客户端用户', 'session.login': '登录账户', 'session.revoke': '退出登录会话', 'device.privacy': '修改设备访问方式', 'tunnel.privacy': '修改隧道访问方式', 'device.create': '创建设备', 'device.enroll': '设备完成登记', 'device.enrollment_renew': '重新获取设备密钥', 'device.pause': '暂停设备连接', 'device.resume': '恢复设备连接', 'device.revoke': '撤销设备', 'device.delete': '删除设备', 'tunnel.create': '创建隧道配置', 'tunnel.update': '更新隧道配置', 'tunnel.delete': '删除隧道', 'tunnel.device_revoke': '因撤销设备停用隧道' }
onMounted(refresh)
// 状态从真实回执刷新；隐藏标签页暂停轮询，避免刷新覆盖用户正在编辑的草稿。
const poll = setInterval(() => { if (session.value && !busy.value && !loading.value && document.visibilityState === 'visible') void refresh() }, 2000)
onBeforeUnmount(() => { clearInterval(poll); clearTimeout(toastTimer) })
// 会话在刷新或其他标签页中失效时，同步销毁弹层草稿与一次性登记码。
watch(() => session.value?.user.id, (next, previous) => {
  if (previous && next !== previous) { closePanels(); nav.value = 'tunnels' }
  if (next) loginNotice.value = ''
})

// 改密成功时服务器已注销全部会话，同时清空本标签页旧快照和正在进行的请求。
function passwordChanged() {
  clear()
  loginNotice.value = '密码已更新，请用新密码登录。'
}

// 明确列出策略切换对现有访问的影响，以用户当前看到的配置版本提交。
async function changePrivacy(resource: Device | Tunnel) {
  const tunnel = 'device_id' in resource
  const value = !resource.private
  const effect = value ? '原公开入口及连接会关闭。' : tunnel ? '允许白名单内的访问者连接；公网直连需匹配来源 IP。' : '已有隧道继续保持私密，可逐条设置为公开。'
  if (!window.confirm(resource.name + '：' + effect)) return
  await mutate(async () => {
    await request('/' + (tunnel ? 'tunnels' : 'devices') + '/' + resource.id + '/privacy', 'PUT', {private:value, ...(tunnel ? {version:resource.version} : {})})
    await refresh()
    notify('访问方式已更新')
  })
}

// 撤销一个登录会话，后端同时断开该次登录的私密连接。
async function revokeLogin(id: string) {
  if (!window.confirm('退出这台电脑并断开它的私密访问？')) return
  await mutate(async () => {await request('/logins/' + id,'DELETE'); await refresh(); notify('已退出所选电脑')})
}

// notify 使用有界单条反馈，不堆积长时间驻留的消息。
function notify(text: string) { toast.value = text; clearTimeout(toastTimer); toastTimer = setTimeout(() => { toast.value = '' }, 4500) }

// 单条收藏按明确的目标状态提交，其他设备的收藏不受这次写入影响。
function toggleFavorite(tunnel: Tunnel) {
  return mutate(async () => {
    await request(`/tunnels/${tunnel.id}/favorite`, 'PATCH', { enabled: !favorites.value.includes(tunnel.id) })
    await refresh()
  })
}

// changeNav 清空局部面板，保留各页面的资源上下文。
function changeNav(value: string) { nav.value = value; selectedID.value = ''; actionError.value = '' }

// mutate 统一禁止重复提交；失败保留表单，认证失效则清空全部个人视图。
async function mutate(action: () => Promise<void>) {
  if (busy.value) return
  busy.value = true; actionError.value = ''
  try { await action() }
  catch (err) {
    actionError.value = message(err)
    if (err instanceof ApiError && err.status === 401) { closePanels(); await refresh() }
  } finally { busy.value = false }
}

// closePanels 在会话结束时清除登记码与草稿，防止新账户看到旧账户的本地内容。
function closePanels() { tunnelToDelete.value = null; favoritesOnly.value = false; renewalTarget.value = null; wizard.value = false; selectedID.value = ''; enrollment.value = null; deviceName.value = ''; search.value = ''; filter.value = 'all'; toast.value = ''; deviceDialog.value?.close(); removalDialog.value?.close(); removalTarget.value = null }

// signOut 撤销服务器会话后再卸载账户相关组件。
async function signOut() { await mutate(async () => { await logout(); closePanels(); nav.value = 'tunnels' }) }

// openWizard 首次使用时先引导创建设备，不能提交缺少设备归属的配置。
async function openWizard(deviceId = '') { wizardDevice.value = deviceId; actionError.value = ''; if (activeDevices.value.length === 0) { await openDevice(); return }; wizard.value = true }

// saveTunnel 完成真实保存后刷新资源；后续刷新失败不会诱导重复提交已经成功的配置。
async function saveTunnel(value: TunnelInput) { await mutate(async () => { await request<Tunnel>('/tunnels', 'POST', value); wizard.value = false; await refresh(); notify('配置已保存，正在等待应用回执') }) }

// saveDetail 必须携带表单打开时的版本；冲突后由用户选择重新载入。
async function saveDetail(value: { name: string; target: string; enabled: boolean; version: number }) {
  await mutate(async () => { await request(`/tunnels/${selectedID.value}`, 'PATCH', value); selectedID.value = ''; await refresh(); notify('新配置版本已保存') })
}

// 捕获服务端已保存的配置，即使详情页有编辑草稿也能明确区分删除对象。
function confirmTunnelDeletion(tunnel: Tunnel) {
  if (busy.value || !session.value?.capabilities.tunnel_delete) return
  actionError.value = ''
  tunnelToDelete.value = { tunnel: { ...tunnel }, deviceName: devices.value.find(device => device.id === tunnel.device_id)?.name ?? '所属设备' }
}

// 服务端核对归属与版本。删除成功后立即移除本地记录，再刷新活动、设备计数与收藏。
async function deleteTunnel() {
  const selection = tunnelToDelete.value
  if (!selection || latestDeleteTarget.value?.version !== selection.tunnel.version) return
  const { id, version } = selection.tunnel
  await mutate(async () => {
    let result = '隧道已删除'
    try {
      await request(`/tunnels/${id}`, 'DELETE', { version })
    } catch (err) {
      // 应答丢失后重试或另一端先删除均可收起旧记录；版本冲突必须重新核对。
      if (err instanceof ApiError && err.status === 404) result = '隧道已不存在'
      else {
        if (err instanceof ApiError && err.status === 409) await refresh()
        throw err
      }
    }
    if (tunnelToDelete.value?.tunnel.id !== id) return
    tunnelToDelete.value = null
    if (selectedID.value === id) selectedID.value = ''
    tunnels.value = tunnels.value.filter(t => t.id !== id)
    favorites.value = favorites.value.filter(favorite => favorite !== id)
    notify(result)
    await refresh()
  })
}

// toggle 提交期望状态，界面继续按真实回执显示暂停、运行或失败。
async function toggle(tunnel: Tunnel) {
  await mutate(async () => { await request(`/tunnels/${tunnel.id}`, 'PATCH', { name: tunnel.name, target: tunnel.target, enabled: !tunnel.enabled, version: tunnel.version }); await refresh(); notify('期望状态已更新') })
}

// copy 在权限被拒绝时给出可操作回退，不能无条件显示复制成功。
async function copy(value: string) {
  try {
    if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(value)
    else {
      // 公网 HTTP 页面通常没有 Clipboard API，使用当前点击事件复制，并恢复焦点。
      const field = document.createElement('textarea')
      const focus = document.activeElement
      field.value = value
      field.readOnly = true
      field.className = 'copy-source'
      const container = document.querySelector('dialog[open]') ?? document.body
      container.appendChild(field)
      try {
        field.select()
        if (!document.execCommand('copy')) throw new Error()
      } finally { field.remove(); if (focus instanceof HTMLElement) focus.focus() }
    }
    notify('已复制')
  } catch { notify('复制失败，请在详情中选中地址后手动复制') }
}

// openDevice 使用原生 dialog 提供焦点约束和 Escape 关闭行为。
async function openDevice() { actionError.value = ''; enrollment.value = null; renewalTarget.value = null; deviceName.value = ''; platform.value = 'windows'; await nextTick(); deviceDialog.value?.showModal() }

// createDevice 登记码仅保存在当前弹层，关闭后清除；服务端保存其摘要。
async function createDevice() {
  await mutate(async () => { enrollment.value = await request<Enrollment>('/devices', 'POST', { name: deviceName.value.trim(), platform: platform.value }); await refresh() })
}

// exportClientConfig 只导出当前弹层签发的配置，不重新兑换或延长一次性登记码。
// 下载链接及时回收；原始配置不进入本地存储、URL 参数或活动记录。
function exportClientConfig() {
  const config = enrollment.value?.client_config
  if (!config) return
  if (config.expires_at <= Math.floor(Date.now() / 1000)) {
    actionError.value = '接入配置已过期，请关闭后重新生成'
    return
  }
  const url = URL.createObjectURL(new Blob([JSON.stringify(config, null, 2)], { type: 'application/json;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  // 文件名只保留可移植字符，中文设备名保留以便用户区分不同电脑。
  link.download = `${deviceName.value.replace(/[<>:"/\\|?*\u0000-\u001f]/g, '_').slice(0, 64) || 'Oryumo接入配置'}.oryumo.json`
  document.body.appendChild(link)
  link.click()
  link.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
  notify('配置已导出，在客户端点击“导入配置并连接”即可接入')
}

// 打开确认页不会更改凭据；取消后旧码和已建立的连接均可继续使用。
function confirmRenew(device: Device) {
  actionError.value = ''
  enrollment.value = null
  renewalTarget.value = device
  deviceName.value = device.name
  deviceDialog.value?.showModal()
}

// 在当前弹层显示新密钥，复用既有复制和配置导出流程，关闭时清除明文。
async function renew() {
  const device = renewalTarget.value
  if (!device) return
  await mutate(async () => {
    enrollment.value = await request<Enrollment>(`/devices/${device.id}/enrollment`, 'POST')
    await refresh()
  })
}

// 提交明确的暂停或恢复指令，操作完成后重新读取设备和隧道的实际状态。
async function changeConnection(device: Device) {
  const paused = !device.connection_paused
  await mutate(async () => {
    await request(`/devices/${device.id}/connection`, 'PUT', { paused })
    await refresh()
    notify(paused ? '设备连接已暂停' : '已允许设备重新连接')
  })
}

// 提交前展示目标设备及受影响的隧道数，取消只关闭弹层。
function confirmRemoval(device: Device, mode: 'revoke' | 'delete') {
  actionError.value = ''
  removalMode.value = mode
  removalTarget.value = device
  removalDialog.value?.showModal()
}

// 后端确认连接收回后再刷新列表；失败时保留弹层及错误信息以便重试。
async function submitRemoval() {
  const device = removalTarget.value
  if (!device) return
  await mutate(async () => {
    if (removalMode.value === 'delete') {
      await request(`/devices/${device.id}`, 'DELETE')
      notify('设备已删除')
    } else {
      await request(`/devices/${device.id}/revoke`, 'POST')
      notify('设备凭据已撤销')
    }
    removalDialog.value?.close()
    await refresh()
  })
}
</script>

<template>
  <LoginView v-if="!session && !loading" :login="login" :notice="loginNotice" />
  <div v-else-if="!session" class="startup" role="status">正在读取个人空间…</div>
  <div v-else class="app-shell">
    <aside class="sidebar">
      <OryumoLogo caption="控制台" />
      <div class="account"><span class="avatar">{{ session.user.username[0]?.toUpperCase() }}</span><span>{{ session.user.username }}<small>{{ session.user.role === 'admin' ? '平台管理员' : '个人账户' }}</small></span></div>
      <span class="nav-label">工作空间</span>
      <nav aria-label="主导航"><button v-for="item in visibleNavigation" :key="item.id" :class="{ selected: nav === item.id }" :aria-current="nav === item.id ? 'page' : undefined" @click="changeNav(item.id)"><component :is="item.icon" />{{ item.title }}<small v-if="item.id === 'tunnels'">{{ tunnels.length }}</small></button></nav>
      <div class="sidebar-bottom"><span class="server-dot"></span><span>管理服务已连接<small>个人空间 · 独立资源</small></span></div>
    </aside>
    <main class="main">
      <header class="topbar"><span>工作空间 <span class="muted">/</span> {{ title }}</span><div><span class="badge">个人版</span><button class="icon-button" aria-label="刷新资源" :disabled="loading || busy" @click="refresh"><RefreshCw :class="{ refreshing: loading }" /></button><button class="icon-button" aria-label="退出登录" :disabled="busy" @click="signOut"><LogOut /></button></div></header>
      <div class="page-head"><div><span v-if="nav !== 'users'" class="eyebrow">管理连接与公开入口</span><h1>{{ title }}</h1><p class="muted">{{ nav === 'access' ? '配置设备的额外访问者，同时限制列表可见性和真实连接。' : nav === 'shared' ? '查看当前身份或来源 IP 获准使用的设备与服务。' : nav === 'users' ? '分配客户端账号，管理密码和登录权限。' : nav === 'devices' ? '登记可信设备，独立管理每台设备的凭据。' : nav === 'tunnels' ? '把本地服务连接到外部，配置与运行状态一目了然。' : '只呈现当前账户的资源与操作记录。' }}</p></div><button v-if="nav === 'devices'" class="primary" :disabled="busy" @click="openDevice"><Plus />接入设备</button><button v-else-if="nav === 'tunnels' || nav === 'overview'" class="primary" :disabled="busy" @click="openWizard()"><Plus />新建隧道</button></div>
      <div class="page-body" :aria-busy="loading">
        <div v-if="error" class="form-error" role="alert">{{ error }} <button :disabled="loading" @click="refresh">重新加载</button></div>
        <div v-if="actionError && !tunnelToDelete && !wizard && !selected && !deviceDialog?.open && !removalDialog?.open" class="form-error" role="alert">{{ actionError }}</div>
        <p v-if="!['users', 'security', 'access', 'shared'].includes(nav)" class="notice phase-notice">TCP 与 HTTP 已支持自动应用。请按实际回执确认状态；设备离线时入口会关闭。</p>
        <template v-if="nav === 'tunnels' || nav === 'overview'">
          <div class="metrics"><span><strong>{{ tunnels.length }}</strong>全部隧道</span><span><strong>{{ pending }}</strong>待处理</span><span><strong>{{ running }}</strong>运行中</span></div>
          <template v-if="nav === 'overview'"><section class="overview-panel"><h2>开始连接</h2><p class="muted">{{ activeDevices.length ? '已创建设备，可继续配置隧道。登记设备不会自动建立网络连接。' : '先接入第一台设备，再创建隧道配置。' }}</p><button @click="changeNav(activeDevices.length ? 'tunnels' : 'devices')">{{ activeDevices.length ? '管理隧道' : '接入第一台设备' }}<ChevronRight /></button></section></template>
          <section v-else aria-label="隧道列表">
            <div class="toolbar"><label class="search"><Search /><input v-model="search" aria-label="搜索隧道" placeholder="搜索设备、隧道或地址" /><button v-if="search" class="icon-button" aria-label="清空搜索" @click="search = ''"><X /></button></label><button v-if="session.capabilities.account_favorites" :aria-pressed="favoritesOnly" @click="favoritesOnly = !favoritesOnly"><Star :fill="favoritesOnly ? 'currentColor' : 'none'" />收藏</button><select v-model="filter" aria-label="筛选隧道状态"><option value="all">全部状态</option><option value="pending_engine">待应用</option><option value="waiting_device">待设备上线</option><option value="running">运行中</option><option value="apply_failed">应用失败</option><option value="paused">已暂停</option><option value="device_revoked">设备已撤销</option></select></div>
            <div v-if="!tunnels.length" class="empty"><Waypoints /><h2>创建你的第一条隧道</h2><p>先选择设备和本地服务，再预留公开入口。</p><button class="primary" @click="openWizard()">{{ activeDevices.length ? '新建隧道' : '先接入设备' }}</button></div>
            <div v-else-if="!filtered.length" class="empty"><Search /><h2>没有匹配的隧道</h2><p>尝试其他名称，或清空搜索和筛选。</p><button @click="search = ''; filter = 'all'; favoritesOnly = false">清空条件</button></div>
            <div v-else class="table-wrap"><table><thead><tr><th>名称 / 设备</th><th>状态</th><th>公开入口</th><th class="align-right">操作</th></tr></thead><tbody><tr v-for="tunnel in filtered" :key="tunnel.id"><td><button class="text-button" @click="selectedID = tunnel.id; actionError = ''">{{ tunnel.name }}</button><small>{{ tunnel.protocol.toUpperCase() }} · {{ devices.find(d => d.id === tunnel.device_id)?.name }}</small></td><td><span class="badge" :class="{ warning: ['pending_engine', 'waiting_device'].includes(tunnel.state), good: tunnel.state === 'running', danger: ['device_revoked', 'apply_failed'].includes(tunnel.state) }">{{ stateText[tunnel.state] }}</span></td><td class="endpoint"><span class="mono">{{ tunnel.private ? '仅本人访问' : tunnel.access_url || tunnel.public_endpoint }}</span><small>→ {{ tunnel.target }}</small></td><td><div class="row-actions"><button v-if="!tunnel.private" class="icon-button" :aria-label="`复制${tunnel.name}的预留入口`" @click="copy(tunnel.access_url || tunnel.public_endpoint)"><Copy /></button><button class="icon-button" :disabled="busy || tunnel.state === 'device_revoked'" :aria-label="`${tunnel.enabled ? '暂停' : '启用'}${tunnel.name}的配置`" @click="toggle(tunnel)"><Pause v-if="tunnel.enabled" /><Play v-else /></button><button v-if="session.capabilities.account_favorites" class="icon-button" :aria-label="`${favorites.includes(tunnel.id) ? '取消收藏' : '收藏'}${tunnel.name}`" :aria-pressed="favorites.includes(tunnel.id)" :disabled="busy" @click="toggleFavorite(tunnel)"><Star :fill="favorites.includes(tunnel.id) ? 'currentColor' : 'none'" /></button><button v-if="session.capabilities.tunnel_delete" class="icon-button danger-text" :disabled="busy" :aria-label="`删除隧道：${tunnel.name}`" title="删除隧道" @click="confirmTunnelDeletion(tunnel)"><Trash2 /></button><button class="icon-button" :aria-label="`查看${tunnel.name}详情`" @click="selectedID = tunnel.id; actionError = ''"><ChevronRight /></button></div></td></tr></tbody></table></div>
            <p v-if="tunnels.length" class="list-caption">显示 {{ filtered.length }} 条 · 所有配置仅属于当前个人空间</p>
          </section>
        </template>
        <section v-else-if="nav === 'devices'" aria-label="设备列表">
          <div v-if="!devices.length" class="empty">
            <Monitor /><h2>接入你的第一台设备</h2><p>设备凭据独立于登录密码，撤销后立即失效。</p>
            <button class="primary" @click="openDevice">接入设备</button>
          </div>
          <ul v-else class="device-list">
            <li v-for="device in devices" :key="device.id">
              <Monitor />
              <div>
                <strong>{{ device.name }}</strong>
                <small>{{ device.platform }} · {{ tunnels.filter(t => t.device_id === device.id).length }} 条隧道</small>
              </div>
              <!-- 已暂停设备仍可换钥，换钥不会自动恢复连接。 -->
              <span class="badge" :class="{ danger: device.status === 'revoked', warning: device.connection_paused }">
                {{ device.connection_paused ? '连接已暂停' : device.online ? '在线' : deviceText[device.status] }}
              </span>
              <div class="row-actions">
                <template v-if="device.status !== 'revoked'">
                  <button v-if="session.capabilities.private_access" :disabled="busy" @click="changePrivacy(device)">{{ device.private ? '整台私密 · 允许逐条设置' : '设为整台私密' }}</button>
                  <button :disabled="busy" @click="openWizard(device.id)">新建隧道</button>
                  <button :disabled="busy" @click="confirmRenew(device)">重新获取密钥</button>
                  <button :disabled="busy" @click="changeConnection(device)">{{ device.connection_paused ? '恢复连接' : '暂停连接' }}</button>
                  <button class="danger-text" :disabled="busy" @click="confirmRemoval(device, 'revoke')">撤销</button>
                </template>
                <button class="danger-text" :disabled="busy" @click="confirmRemoval(device, 'delete')">删除设备</button>
              </div>
            </li>
          </ul>
        </section>
        <section v-else-if="nav === 'usage'" class="overview-panel"><h2>资源配额</h2><dl><dt>有效设备</dt><dd>{{ activeDevices.length }} / {{ session.policy.device_limit }}</dd><dt>隧道配置</dt><dd>{{ tunnels.length }} / {{ session.policy.tunnel_limit }}</dd><dt>TCP 端口池</dt><dd>{{ session.policy.port_min }}–{{ session.policy.port_max }}</dd></dl>
          <!-- 今日按北京时间结算，明细与账号累计使用相同的计量来源。 -->
          <h2>流量统计</h2><template v-if="traffic">
            <dl><dt>今日 · {{ traffic.day }}（北京时间）</dt><dd>上传 {{ formatBytes(traffic.today.upload) }}　下载 {{ formatBytes(traffic.today.download) }}</dd>
              <dt>累计</dt><dd>上传 {{ formatBytes(traffic.total.upload) }}　下载 {{ formatBytes(traffic.total.download) }}</dd></dl>
            <div v-if="traffic.items.length" class="table-wrap"><table><thead><tr><th>设备 / 隧道</th><th>累计上传</th><th>累计下载</th></tr></thead>
              <tbody><tr v-for="item in traffic.items" :key="item.id"><td>{{ item.name }}<small>{{ item.device }}</small></td><td>{{ formatBytes(item.upload) }}</td><td>{{ formatBytes(item.download) }}</td></tr></tbody></table></div>
            <p v-else>尚无转发流量。</p></template><p v-else>{{ session.capabilities.traffic ? '正在读取流量…' : '当前服务端尚未提供流量统计。' }}</p></section>
        <section v-else-if="nav === 'activity'" aria-label="活动记录"><p class="muted">最近 100 条账户操作，不包含密码、凭据与目标地址。</p><ul class="event-list"><li v-for="event in activity" :key="event.id"><Activity /><strong>{{ actionText[event.action] ?? event.action }}</strong><time>{{ new Date(event.created_at * 1000).toLocaleString('zh-CN') }}</time></li></ul><p v-if="!activity.length" class="empty">暂无操作记录</p></section>
        <AccountManager v-else-if="nav === 'users' && session.user.role === 'admin'" :key="session.user.id" />
        <DeviceAccessManager v-else-if="nav === 'access' && session.user.role === 'admin'" :key="session.user.id" />
        <SharedResources v-else-if="nav === 'shared'" :key="session.user.id" />
        <section v-else class="overview-panel"><h2>账户安全</h2>
          <details v-if="session.user.role"><summary>修改我的密码</summary><PasswordForm @changed="passwordChanged" /></details>
          <template v-if="session.capabilities.login_devices || session.capabilities.private_access"><h3>已登录的电脑与网页</h3>
            <div v-for="entry in logins" :key="entry.id" class="row-actions"><span>{{ entry.name || '网页会话' }} · {{ entry.current ? '当前登录' : entry.id.slice(0,8) }}</span><small>{{ new Date(entry.expires_at*1000).toLocaleString() }} 到期</small><button v-if="!entry.current" :disabled="busy" @click="revokeLogin(entry.id)">退出此会话</button></div>
          </template><button :disabled="busy" @click="signOut"><LogOut />退出当前登录</button></section>
      </div>
      <footer class="footer"><span>{{ nav === 'access' ? '平台设备访问控制' : nav === 'shared' ? '仅显示获准访问的资源' : nav === 'users' ? '平台用户管理' : '仅显示当前账户资源' }}</span><span>配置保存与生效分别跟踪</span></footer>
    </main>
    <TunnelWizard v-if="wizard" :devices="devices" :policy="session.policy" :initial-device="wizardDevice" :private-access="!!session.capabilities.private_access" :auto-port="!!session.capabilities.auto_tcp_port" :busy="busy" :error="actionError" @close="wizard = false; actionError = ''" @save="saveTunnel" />
    <TunnelDetail v-if="selected" :key="selected.id" :tunnel="selected" :devices="devices" :can-delete="!!session.capabilities.tunnel_delete" @remove="confirmTunnelDeletion(selected)" :private-access="!!session.capabilities.private_access" @privacy="changePrivacy(selected)" :busy="busy" :error="tunnelToDelete ? '' : actionError" @close="selectedID = ''; actionError = ''" @refresh="refresh" @save="saveDetail" />
    <!-- 两个入口共享原生模态确认，取消后仍可继续原来的编辑。 -->
    <TunnelDeleteDialog v-if="tunnelToDelete" :tunnel="tunnelToDelete.tunnel" :device-name="tunnelToDelete.deviceName" :latest="latestDeleteTarget" :busy="busy" :error="actionError" @close="tunnelToDelete = null; actionError = ''" @confirm="deleteTunnel" />
    <dialog ref="deviceDialog" class="modal" aria-labelledby="device-title" @cancel="busy && $event.preventDefault()" @close="enrollment = null; renewalTarget = null; actionError = ''">
      <header class="panel-header">
        <h2 id="device-title">{{ enrollment ? '设备登记码' : renewalTarget ? '重新获取密钥' : '接入设备' }}</h2>
        <button class="icon-button" aria-label="关闭设备登记" :disabled="busy" @click="deviceDialog?.close()"><X /></button>
      </header>
      <div v-if="enrollment" class="panel-form">
        <p>登记码有效期 10 分钟，只能兑换一次。关闭后不再显示。</p>
        <p v-if="renewalTarget?.status === 'registered'">在原客户端移除旧的本机密钥，再使用新密钥或导出的配置重新接入。</p>
        <button v-if="enrollment.client_config" class="primary" :disabled="busy" @click="exportClientConfig"><Download />导出客户端配置</button>
        <p v-if="enrollment.client_config" class="notice">将文件带到目标电脑，在 Oryumo Connect 点击“导入配置并连接”，无需再填写服务器、通道或密钥。文件包含一次性登记码，请仅交给目标设备使用。</p>
        <p v-if="actionError" class="form-error" role="alert">{{ actionError }}</p>
        <label>一次性登记码<textarea readonly :value="enrollment.enrollment_code" rows="3" aria-label="一次性登记码"></textarea></label>
        <button @click="copy(enrollment.enrollment_code)"><Copy />复制登记码</button>
        <p class="notice">也可手动复制登记码接入；连接地址与 TLS 参数见部署说明。此码不能用作旧版 oryumo-client 的 vkey。</p>
      </div>
      <!-- 换钥确认与结果共用一个弹层，避免刷新时丢失一次性密钥。 -->
      <div v-else-if="renewalTarget" class="panel-form">
        <p>为“{{ renewalTarget.name }}”签发新密钥后，旧登记码和已保存的设备凭据将立即失效，当前连接会断开。设备和隧道配置会保留。</p>
        <p v-if="actionError" class="form-error" role="alert">{{ actionError }}</p>
        <div class="panel-actions">
          <button :disabled="busy" @click="deviceDialog?.close()">取消</button>
          <button class="primary" :disabled="busy" @click="renew">确认换发密钥</button>
        </div>
      </div>
      <form v-else class="panel-form fields" @submit.prevent="createDevice"><label>设备名称<input v-model="deviceName" placeholder="例如：我的 Windows 电脑" required maxlength="80" /></label><label>操作系统<select v-model="platform"><option value="windows">Windows</option><option value="macos">macOS</option><option value="linux">Linux</option><option value="other">其他</option></select></label><p v-if="actionError" class="form-error" role="alert">{{ actionError }}</p><button class="primary" :disabled="busy">{{ busy ? '正在创建…' : '创建并生成登记码' }}</button></form></dialog>
    <dialog ref="removalDialog" class="modal" aria-labelledby="removal-title" @cancel="busy && $event.preventDefault()" @close="removalTarget = null">
      <header class="panel-header">
        <h2 id="removal-title">{{ removalMode === 'delete' ? '删除设备' : '撤销设备' }}</h2>
      </header>
      <div class="panel-form">
        <p v-if="removalMode === 'delete'">将永久删除“{{ removalTarget?.name }}”和关联的 {{ affectedTunnels }} 条隧道，释放公开入口。当前连接会断开，设备密钥将失效。此操作无法撤销。</p>
        <p v-else>将撤销“{{ removalTarget?.name }}”的登记码和设备凭据，同时停用 {{ affectedTunnels }} 条关联隧道配置。公开入口仍保留预留。</p>
        <p v-if="actionError" class="form-error" role="alert">{{ actionError }}</p>
        <div class="panel-actions">
          <button :disabled="busy" @click="removalDialog?.close()">取消</button>
          <button class="danger-button" :disabled="busy" @click="submitRemoval">{{ removalMode === 'delete' ? '确认删除' : '确认撤销' }}</button>
        </div>
      </div>
    </dialog>
    <div v-if="toast" class="toast" role="status" aria-live="polite">{{ toast }}</div>
  </div>
</template>
