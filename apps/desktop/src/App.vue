<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { Activity, ArrowUpRight, Copy, LayoutDashboard, LogOut, Monitor, Pause, Play, Plus, RefreshCw, Settings2, ShieldCheck, Waypoints, X } from 'lucide-vue-next'
import { ApiError, request, type Device, type Session, type Tunnel, type TunnelInput } from '../../../packages/api-client'
import TunnelWizard from '../../web/src/components/TunnelWizard.vue'
import TunnelDetail from '../../web/src/components/TunnelDetail.vue'
import { errorMessage, login, native, type LocalStatus, type Profile } from './native'

const profile = ref<Profile>({ server: 'http://127.0.0.1:8090', bridge: '127.0.0.1:8025', ca: '', insecure_loopback: true })
const session = ref<Session | null>(null)
const username = ref('')
const password = ref('')
const deviceName = ref('我的电脑')
const devices = ref<Device[]>([])
const tunnels = ref<Tunnel[]>([])
const local = ref<LocalStatus>({ bound: false, different_account: false, running: false, connected: false })
const view = ref('overview')
const booting = ref(true)
const busy = ref(false)
const loading = ref(false)
const error = ref('')
const dialogError = ref('')
const toast = ref('')
const wizard = ref(false)
const selectedID = ref('')
const confirmDialog = ref<HTMLDialogElement>()
const confirmation = ref('')
const search = ref('')
let generation = 0
let toastTimer: ReturnType<typeof setTimeout>
const navigation = [{ id: 'overview', title: '连接概览', icon: LayoutDashboard }, { id: 'tunnels', title: '我的隧道', icon: Waypoints }, { id: 'logs', title: '诊断与日志', icon: Activity }, { id: 'settings', title: '偏好设置', icon: Settings2 }]
const title = computed(() => navigation.find(item => item.id === view.value)?.title)
const currentDevice = computed(() => local.value.different_account ? undefined : devices.value.find(d => d.id === local.value.device_id))
const ownTunnels = computed(() => local.value.different_account ? [] : tunnels.value.filter(t => t.device_id === local.value.device_id))
const visibleTunnels = computed(() => ownTunnels.value.filter(t => `${t.name} ${t.public_endpoint} ${t.target}`.toLowerCase().includes(search.value.toLowerCase())))
const selected = computed(() => ownTunnels.value.find(t => t.id === selectedID.value))
const statusText: Record<Tunnel['state'], string> = { pending_engine: '待应用', waiting_device: '待设备上线', running: '运行中', apply_failed: '应用失败', paused: '已暂停', device_revoked: '设备已撤销' }

// 先显示本地窗口与连接设置，启动过程不依赖云端响应或未经授权的资源缓存。
onMounted(async () => { try { const info = await native().Boot(); profile.value = info.profile; deviceName.value = info.hostname || '我的电脑' } catch (err) { error.value = errorMessage(err) } finally { booting.value = false } })
const poll = setInterval(() => { if (session.value && !busy.value && !loading.value && document.visibilityState === 'visible') void refresh() }, 2000)
onBeforeUnmount(() => { clearInterval(poll); clearTimeout(toastTimer) })

// 清空上下文时递增代数，取消晚到结果进入新账户界面的可能。
function clearContext() { generation++; session.value = null; devices.value = []; tunnels.value = []; local.value = { bound: false, different_account: false, running: false, connected: false }; wizard.value = false; selectedID.value = ''; search.value = ''; password.value = ''; toast.value = ''; confirmDialog.value?.close() }
function notify(text: string) { toast.value = text; clearTimeout(toastTimer); toastTimer = setTimeout(() => { toast.value = '' }, 4000) }

// 同时读取真实云端配置和经过账户校验的本机状态，不展示另一绑定账户的资源。
async function refresh() {
  if (!session.value) return
  const current = generation
  loading.value = true
  try {
    const identity = await request<Session>('/session')
    const [deviceData, tunnelData, localData] = await Promise.all([request<{ items: Device[] }>('/devices'), request<{ items: Tunnel[] }>('/tunnels'), native().Local('status')])
    if (current !== generation) return
    session.value = identity; devices.value = deviceData.items; tunnels.value = tunnelData.items; local.value = localData
  } catch (err) { if (current === generation) { error.value = errorMessage(err); if (err instanceof ApiError && err.status === 401) clearContext() } }
  finally { loading.value = false }
}

// 所有提交禁止重复点击，错误保留当前表单输入并区分面板与全局提示。
async function perform(action: () => Promise<void>, inDialog = false) {
  if (busy.value) return
  busy.value = true; error.value = ''; dialogError.value = ''
  try { await action() } catch (err) { if (inDialog) dialogError.value = errorMessage(err); else error.value = errorMessage(err); if (err instanceof ApiError && err.status === 401) clearContext() }
  finally { busy.value = false }
}
async function submitLogin() {
  const secret = password.value
  await perform(async () => { clearContext(); session.value = await login(profile.value, username.value, secret); await refresh() })
}
async function bindDevice() { await perform(async () => { local.value = await native().BindDevice(deviceName.value.trim()); await refresh(); notify('当前电脑已接入，正在建立连接') }) }
async function localAction(operation: string) { await perform(async () => { local.value = await native().Local(operation); await refresh(); notify(operation === 'pause' ? '本机后台连接已暂停' : '正在重新连接') }) }
async function copy(text: string) { try { await native().Copy(text); notify('已复制访问地址') } catch (err) { error.value = errorMessage(err) } }
function openWizard() { if (!local.value.bound || local.value.different_account) { error.value = '请先将当前电脑接入本账户'; return }; dialogError.value = ''; wizard.value = true }
async function saveTunnel(value: TunnelInput) { await perform(async () => { await request('/tunnels', 'POST', { ...value, device_id: local.value.device_id }); wizard.value = false; await refresh(); notify('配置已保存，等待真实应用回执') }, true) }
async function saveDetail(value: { name: string; target: string; enabled: boolean; version: number }) { await perform(async () => { await request(`/tunnels/${selectedID.value}`, 'PATCH', value); selectedID.value = ''; await refresh(); notify('配置新版本已保存') }, true) }
async function toggle(t: Tunnel) { await perform(async () => { await request(`/tunnels/${t.id}`, 'PATCH', { name: t.name, target: t.target, enabled: !t.enabled, version: t.version }); await refresh(); notify('期望状态已更新') }) }
async function ask(action: string) { confirmation.value = action; dialogError.value = ''; await nextTick(); confirmDialog.value?.showModal() }

// 注销、解除、重置和停止后台分别确认；系统关闭窗口不终止后台进程。
async function confirmAction() {
  await perform(async () => {
    if (confirmation.value === 'logout') { await native().Logout(); clearContext() }
    else if (confirmation.value === 'reset') { await native().ResetLocal(true); local.value = { bound: false, different_account: false, running: false, connected: false }; await refresh() }
    else if (confirmation.value === 'detach') { local.value = await native().Local('detach'); await refresh() }
    else if (confirmation.value === 'shutdown') { await native().Local('shutdown'); await native().CloseWindow() }
    confirmDialog.value?.close()
  }, true)
}
</script>

<template>
  <main v-if="!session" class="desktop-login login-screen"><section class="login-card">
    <div class="brand"><span class="brand-mark">n<ArrowUpRight /></span><strong>NEXIO <small>Connect</small></strong></div>
    <h1>连接你的个人空间</h1><p class="muted">桌面窗口管理连接，后台 Agent 持续运行。</p>
    <p v-if="booting" role="status" class="muted">正在读取本机设置…</p>
    <form v-else @submit.prevent="submitLogin">
      <label>服务器地址<input v-model="profile.server" placeholder="https://nexio.example.com" required /></label>
      <label>用户名<input v-model="username" autocomplete="username" required maxlength="48" /></label>
      <label>密码<input v-model="password" type="password" autocomplete="off" required maxlength="72" /></label>
      <details><summary>连接高级设置</summary><div class="fields"><label>Agent 通道<input v-model="profile.bridge" placeholder="nexio.example.com:8025" required /></label><label>私有 CA 证书<textarea v-model="profile.ca" rows="3" placeholder="可选，粘贴 PEM 根证书"></textarea></label><label class="check-label"><input v-model="profile.insecure_loopback" type="checkbox" />允许本机回环明文验证</label></div></details>
      <p v-if="error" role="alert" class="form-error">{{ error }}</p><button class="primary" :disabled="busy">{{ busy ? '正在登录…' : '登录并进入' }}</button>
    </form><p class="login-note"><ShieldCheck />登录凭据由原生客户端管理，不保存在网页本地存储。</p>
  </section></main>
  <div v-else class="app-shell desktop-shell">
    <aside class="sidebar"><div class="brand"><span class="brand-mark">n<ArrowUpRight /></span><strong>NEXIO <small>Connect</small></strong></div><div class="account"><span class="avatar">{{ session.user.username[0]?.toUpperCase() }}</span><span>{{ session.user.username }}<small>个人账户</small></span></div><span class="nav-label">工作空间</span><nav aria-label="桌面导航"><button v-for="item in navigation" :key="item.id" :class="{ selected: view === item.id }" :aria-current="view === item.id ? 'page' : undefined" @click="view = item.id; error = ''"><component :is="item.icon" />{{ item.title }}<small v-if="item.id === 'tunnels'">{{ ownTunnels.length }}</small></button></nav><div class="sidebar-bottom"><span class="server-dot"></span><span>我的服务器<small>{{ profile.server }}</small></span></div></aside>
    <main class="main"><header class="topbar"><span>个人连接工作台 <span class="muted">/</span> {{ title }}</span><div><button class="icon-button" aria-label="刷新桌面状态" :disabled="busy || loading" @click="refresh"><RefreshCw /></button><button class="icon-button" aria-label="退出桌面登录" :disabled="busy" @click="ask('logout')"><LogOut /></button></div></header>
      <div class="page-head"><div><span class="eyebrow">我的工作空间 / 当前设备</span><h1>{{ title }}</h1></div><button v-if="['overview', 'tunnels'].includes(view)" class="primary" :disabled="busy || !local.bound || local.different_account" @click="openWizard"><Plus />新建隧道</button></div>
      <div class="page-body"><p v-if="error" role="alert" class="form-error">{{ error }}</p>
        <section v-if="local.different_account" class="overview-panel"><h2>本机已绑定另一账户</h2><p class="muted">当前账户无法查看或控制原账户的本机设备、配置和日志。请由原账户登录后解除，或明确执行本地重置。</p><button class="danger-text" :disabled="busy" @click="ask('reset')">本地重置</button></section>
        <template v-else>
          <section v-if="view === 'overview'" class="connection-card"><div class="connection-title"><span class="device-icon"><Monitor /></span><div><h2>{{ currentDevice?.name || '接入当前电脑' }}</h2><p class="muted">{{ profile.server }}</p></div><span class="badge" :class="{ good: local.connected, warning: local.bound && !local.connected }">{{ local.connected ? '已连接' : local.running ? '正在连接' : local.bound ? '本机已暂停' : '尚未接入' }}</span></div>
            <template v-if="!local.bound"><p class="muted">为这台电脑登记独立设备身份，随后可以创建 TCP 和 HTTP 隧道。</p><form class="enroll-row" @submit.prevent="bindDevice"><label>本机设备名称<input v-model="deviceName" required maxlength="80" /></label><button class="primary" :disabled="busy">{{ busy ? '正在接入…' : '接入此电脑' }}</button></form></template>
            <template v-else><div class="connection-meta"><span>Agent 通道<strong>{{ profile.bridge }}</strong></span><span>当前隧道<strong>{{ ownTunnels.length }} 条配置</strong></span></div><div class="connection-actions"><p class="muted">关闭窗口后，后台继续保持连接。</p><button v-if="local.running" :disabled="busy" @click="localAction('pause')"><Pause />暂停本机连接</button><button v-else :disabled="busy" @click="localAction('start')"><Play />重新连接</button></div></template><p v-if="local.error" class="form-error" role="alert">{{ local.error }}</p>
          </section>
          <section v-if="view === 'overview' || view === 'tunnels'" class="desktop-tunnels"><div class="section-heading"><h2>{{ view === 'overview' ? '当前设备隧道' : '我的隧道' }}</h2><input v-if="view === 'tunnels'" v-model="search" aria-label="搜索本机隧道" placeholder="搜索名称、目标或入口" /></div><div v-if="!visibleTunnels.length" class="empty"><Waypoints /><h2>{{ local.bound ? '创建第一条隧道' : '先接入当前电脑' }}</h2><p>配置与应用状态分别跟踪，运行中表示实际入口已启动。</p><button v-if="local.bound" :disabled="busy" @click="openWizard">新建隧道</button></div>
            <div v-for="t in visibleTunnels" :key="t.id" class="desktop-tunnel-row"><span class="protocol-mark">{{ t.protocol.toUpperCase() }}</span><div class="desktop-tunnel-name"><button class="text-button" @click="selectedID = t.id; dialogError = ''">{{ t.name }}</button><small class="mono">{{ t.access_url }}</small><small>→ {{ t.target }}</small><small v-if="t.last_error" class="danger-text">{{ t.last_error }}</small></div><span class="badge" :class="{ good: t.state === 'running', warning: ['waiting_device', 'pending_engine'].includes(t.state), danger: t.state === 'apply_failed' }">{{ statusText[t.state] }}</span><div class="row-actions"><button class="icon-button" :aria-label="`复制${t.name}的访问地址`" @click="copy(t.access_url)"><Copy /></button><button class="icon-button" :disabled="busy || t.state === 'device_revoked'" :aria-label="`${t.enabled ? '暂停' : '启用'}${t.name}`" @click="toggle(t)"><Pause v-if="t.enabled" /><Play v-else /></button></div></div>
          </section>
          <section v-if="view === 'logs'" class="overview-panel"><h2>本机连接诊断</h2><dl><dt>后台服务</dt><dd>{{ local.running ? '运行中' : '已暂停' }}</dd><dt>控制连接</dt><dd>{{ local.connected ? '已建立' : '未连接' }}</dd><dt>应用失败</dt><dd>{{ ownTunnels.filter(t => t.state === 'apply_failed').length }} 条配置</dd></dl><button :disabled="busy || loading" @click="refresh">重新检测</button><ul class="event-list"><li v-for="(entry, index) in local.logs" :key="index"><Activity /><span>{{ entry.message }}</span><time>{{ new Date(entry.time * 1000).toLocaleTimeString('zh-CN') }}</time></li></ul><p v-if="!local.logs?.length" class="muted">暂无本机活动记录。</p></section>
          <section v-if="view === 'settings'" class="overview-panel"><h2>连接与后台</h2><dl><dt>服务器</dt><dd>{{ profile.server }}</dd><dt>后台通道</dt><dd>{{ profile.bridge }}</dd><dt>关闭窗口</dt><dd>退出窗口进程，后台保持当前连接</dd><dt>登录状态</dt><dd>关闭窗口后不保存网页登录会话，重开需要重新登录</dd></dl><p class="muted">登录系统后自动启动、托盘及安装器将在后续版本接入。</p><div class="settings-actions"><button :disabled="busy" @click="ask('logout')">退出登录</button><button :disabled="busy || !local.bound" @click="ask('detach')">解除当前设备</button><button class="danger-text" :disabled="busy" @click="ask('shutdown')">退出并停止后台</button><button class="danger-text" :disabled="busy" @click="ask('reset')">本地重置</button></div></section>
        </template>
      </div><footer class="footer"><span>{{ local.different_account ? '当前账户没有本机资源权限' : local.running ? '后台服务运行中' : '后台连接未启动' }}</span><span>关闭窗口后保持连接</span></footer>
    </main>
    <TunnelWizard v-if="wizard && currentDevice" :devices="[currentDevice]" :policy="session.policy" :busy="busy" :error="dialogError" @close="wizard = false" @save="saveTunnel" />
    <TunnelDetail v-if="selected" :key="selected.id" :tunnel="selected" :devices="devices" :busy="busy" :error="dialogError" @close="selectedID = ''" @refresh="refresh" @save="saveDetail" />
    <dialog ref="confirmDialog" class="modal" aria-labelledby="confirm-title" @cancel="busy && $event.preventDefault()"><header class="panel-header"><h2 id="confirm-title">{{ confirmation === 'logout' ? '退出登录' : confirmation === 'detach' ? '解除当前设备' : confirmation === 'reset' ? '确认本地重置' : '退出并停止后台' }}</h2><button class="icon-button" aria-label="取消操作" :disabled="busy" @click="confirmDialog?.close()"><X /></button></header><div class="panel-form"><p>{{ confirmation === 'logout' ? '将退出当前网页登录，后台设备与隧道继续运行。' : confirmation === 'detach' ? '将撤销服务端设备凭据并停止本机所有隧道，需要重新登记才能连接。' : confirmation === 'reset' ? '本地重置将停止这台电脑的所有连接并删除本机设备凭据。原账户的服务端记录保留为离线，不会转移给当前账户。' : '将停止后台 Agent，并关闭本机全部连接与桌面窗口。' }}</p><p v-if="dialogError" class="form-error" role="alert">{{ dialogError }}</p><div class="panel-actions"><button :disabled="busy" @click="confirmDialog?.close()">取消</button><button class="primary" :disabled="busy" @click="confirmAction">{{ busy ? '正在处理…' : '确认' }}</button></div></div></dialog>
    <div v-if="toast" class="toast" role="status">{{ toast }}</div>
  </div>
</template>
