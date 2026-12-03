<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Activity, ChevronRight, Copy, Download, LayoutDashboard, LogOut, Monitor, Pause, Play, Plus, RefreshCw, Search, Shield, Waypoints, X, ChartNoAxesCombined } from 'lucide-vue-next'
import { ApiError, request, type Device, type Enrollment, type Tunnel, type TunnelInput } from '../../../packages/api-client'
import LoginView from './components/LoginView.vue'
import OryumoLogo from './components/OryumoLogo.vue'
import TunnelWizard from './components/TunnelWizard.vue'
import TunnelDetail from './components/TunnelDetail.vue'
import { message, useWorkspace } from './useWorkspace'

const { session, devices, tunnels, activity, loading, error, refresh, login, logout } = useWorkspace()
const nav = ref('tunnels')
const search = ref('')
const filter = ref('all')
const busy = ref(false)
const actionError = ref('')
const toast = ref('')
const wizard = ref(false)
const selectedID = ref('')
const deviceDialog = ref<HTMLDialogElement>()
const deviceName = ref('')
const platform = ref('windows')
const enrollment = ref<Enrollment | null>(null)
const revokeDialog = ref<HTMLDialogElement>()
const revoking = ref<Device | null>(null)
let toastTimer: ReturnType<typeof setTimeout>

const navigation = [
  { id: 'overview', title: '概览', icon: LayoutDashboard }, { id: 'tunnels', title: '隧道', icon: Waypoints },
  { id: 'devices', title: '设备', icon: Monitor }, { id: 'usage', title: '用量', icon: ChartNoAxesCombined },
  { id: 'activity', title: '活动记录', icon: Activity }, { id: 'security', title: '账户安全', icon: Shield },
]
const title = computed(() => navigation.find(item => item.id === nav.value)?.title ?? '隧道')
const activeDevices = computed(() => devices.value.filter(d => d.status !== 'revoked'))
const selected = computed(() => tunnels.value.find(t => t.id === selectedID.value))
const filtered = computed(() => tunnels.value.filter(t => (filter.value === 'all' || t.state === filter.value) && `${t.name} ${t.target} ${t.public_endpoint}`.toLowerCase().includes(search.value.toLowerCase())))
const pending = computed(() => tunnels.value.filter(t => ['pending_engine', 'waiting_device', 'apply_failed'].includes(t.state)).length)
const running = computed(() => tunnels.value.filter(t => t.state === 'running').length)

// 文案只描述当前实现阶段，不把已登记设备标为在线或把保存状态标为运行中。
const stateText: Record<string, string> = { pending_engine: '待应用', waiting_device: '待设备上线', running: '运行中', apply_failed: '应用失败', paused: '已暂停', device_revoked: '设备已撤销' }
const deviceText: Record<string, string> = { pending: '待登记', registered: '离线', revoked: '已撤销' }
const actionText: Record<string, string> = { 'session.login': '登录控制台', 'device.create': '创建设备', 'device.enroll': '设备完成登记', 'device.enrollment_renew': '重新生成登记码', 'device.revoke': '撤销设备', 'tunnel.create': '创建隧道配置', 'tunnel.update': '更新隧道配置', 'tunnel.device_revoke': '因撤销设备停用隧道' }
onMounted(refresh)
// 状态从真实回执刷新；隐藏标签页暂停轮询，避免刷新覆盖用户正在编辑的草稿。
const poll = setInterval(() => { if (session.value && !busy.value && !loading.value && document.visibilityState === 'visible') void refresh() }, 2000)
onBeforeUnmount(() => { clearInterval(poll); clearTimeout(toastTimer) })
// 会话在刷新或其他标签页中失效时，同步销毁弹层草稿与一次性登记码。
watch(() => session.value?.user.id, (next, previous) => { if (previous && next !== previous) closePanels() })

// notify 使用有界单条反馈，不堆积长时间驻留的消息。
function notify(text: string) { toast.value = text; clearTimeout(toastTimer); toastTimer = setTimeout(() => { toast.value = '' }, 4500) }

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
function closePanels() { wizard.value = false; selectedID.value = ''; enrollment.value = null; deviceName.value = ''; search.value = ''; filter.value = 'all'; toast.value = ''; deviceDialog.value?.close(); revokeDialog.value?.close(); revoking.value = null }

// signOut 撤销服务器会话后再卸载账户相关组件。
async function signOut() { await mutate(async () => { await logout(); closePanels(); nav.value = 'tunnels' }) }

// openWizard 首次使用时先引导创建设备，不能提交缺少设备归属的配置。
async function openWizard() { actionError.value = ''; if (activeDevices.value.length === 0) { await openDevice(); return }; wizard.value = true }

// saveTunnel 完成真实保存后刷新资源；后续刷新失败不会诱导重复提交已经成功的配置。
async function saveTunnel(value: TunnelInput) { await mutate(async () => { await request<Tunnel>('/tunnels', 'POST', value); wizard.value = false; await refresh(); notify('配置已保存，正在等待应用回执') }) }

// saveDetail 必须携带表单打开时的版本；冲突后由用户选择重新载入。
async function saveDetail(value: { name: string; target: string; enabled: boolean; version: number }) {
  await mutate(async () => { await request(`/tunnels/${selectedID.value}`, 'PATCH', value); selectedID.value = ''; await refresh(); notify('新配置版本已保存') })
}

// toggle 提交期望状态，界面继续按真实回执显示暂停、运行或失败。
async function toggle(tunnel: Tunnel) {
  await mutate(async () => { await request(`/tunnels/${tunnel.id}`, 'PATCH', { name: tunnel.name, target: tunnel.target, enabled: !tunnel.enabled, version: tunnel.version }); await refresh(); notify('期望状态已更新') })
}

// copy 在权限被拒绝时给出可操作回退，不能无条件显示复制成功。
async function copy(value: string) { try { await navigator.clipboard.writeText(value); notify('已复制') } catch { notify('复制失败，请在详情中选中地址后手动复制') } }

// openDevice 使用原生 dialog 提供焦点约束和 Escape 关闭行为。
async function openDevice() { actionError.value = ''; enrollment.value = null; deviceName.value = ''; platform.value = 'windows'; await nextTick(); deviceDialog.value?.showModal() }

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

// renew 只为待登记设备签发新码，旧码立即失效。
async function renew(device: Device) {
  await mutate(async () => { deviceName.value = device.name; enrollment.value = await request<Enrollment>(`/devices/${device.id}/enrollment`, 'POST'); deviceDialog.value?.showModal(); await refresh() })
}

// confirmRevoke 在最终操作前明确展示受影响隧道数量。
function confirmRevoke(device: Device) { actionError.value = ''; revoking.value = device; revokeDialog.value?.showModal() }
async function revoke() {
  if (!revoking.value) return
  await mutate(async () => { await request(`/devices/${revoking.value!.id}/revoke`, 'POST'); revokeDialog.value?.close(); revoking.value = null; await refresh(); notify('设备凭据已撤销') })
}
</script>

<template>
  <LoginView v-if="!session && !loading" :login="login" />
  <div v-else-if="!session" class="startup" role="status">正在读取个人空间…</div>
  <div v-else class="app-shell">
    <aside class="sidebar">
      <OryumoLogo caption="控制台" />
      <div class="account"><span class="avatar">{{ session.user.username[0]?.toUpperCase() }}</span><span>{{ session.user.username }}<small>个人账户</small></span></div>
      <span class="nav-label">工作空间</span>
      <nav aria-label="主导航"><button v-for="item in navigation" :key="item.id" :class="{ selected: nav === item.id }" :aria-current="nav === item.id ? 'page' : undefined" @click="changeNav(item.id)"><component :is="item.icon" />{{ item.title }}<small v-if="item.id === 'tunnels'">{{ tunnels.length }}</small></button></nav>
      <div class="sidebar-bottom"><span class="server-dot"></span><span>管理服务已连接<small>个人空间 · 独立资源</small></span></div>
    </aside>
    <main class="main">
      <header class="topbar"><span>工作空间 <span class="muted">/</span> {{ title }}</span><div><span class="badge">个人版</span><button class="icon-button" aria-label="刷新资源" :disabled="loading || busy" @click="refresh"><RefreshCw :class="{ refreshing: loading }" /></button><button class="icon-button" aria-label="退出登录" :disabled="busy" @click="signOut"><LogOut /></button></div></header>
      <div class="page-head"><div><span class="eyebrow">管理连接与公开入口</span><h1>{{ title }}</h1><p class="muted">{{ nav === 'devices' ? '登记可信设备，独立管理每台设备的凭据。' : nav === 'tunnels' ? '把本地服务连接到外部，配置与运行状态一目了然。' : '只呈现当前账户的资源与操作记录。' }}</p></div><button v-if="nav === 'devices'" class="primary" :disabled="busy" @click="openDevice"><Plus />接入设备</button><button v-else-if="nav === 'tunnels' || nav === 'overview'" class="primary" :disabled="busy" @click="openWizard"><Plus />新建隧道</button></div>
      <div class="page-body" :aria-busy="loading">
        <div v-if="error" class="form-error" role="alert">{{ error }} <button :disabled="loading" @click="refresh">重新加载</button></div>
        <div v-if="actionError && !wizard && !selected && !deviceDialog?.open && !revokeDialog?.open" class="form-error" role="alert">{{ actionError }}</div>
        <p class="notice phase-notice">TCP 与 HTTP 已支持自动应用。请按实际回执确认状态；设备离线时入口会关闭。</p>
        <template v-if="nav === 'tunnels' || nav === 'overview'">
          <div class="metrics"><span><strong>{{ tunnels.length }}</strong>全部隧道</span><span><strong>{{ pending }}</strong>待处理</span><span><strong>{{ running }}</strong>运行中</span></div>
          <template v-if="nav === 'overview'"><section class="overview-panel"><h2>开始连接</h2><p class="muted">{{ activeDevices.length ? '已创建设备，可继续配置隧道。登记设备不会自动建立网络连接。' : '先接入第一台设备，再创建隧道配置。' }}</p><button @click="changeNav(activeDevices.length ? 'tunnels' : 'devices')">{{ activeDevices.length ? '管理隧道' : '接入第一台设备' }}<ChevronRight /></button></section></template>
          <section v-else aria-label="隧道列表">
            <div class="toolbar"><label class="search"><Search /><input v-model="search" aria-label="搜索隧道" placeholder="搜索名称、入口或目标" /><button v-if="search" class="icon-button" aria-label="清空搜索" @click="search = ''"><X /></button></label><select v-model="filter" aria-label="筛选隧道状态"><option value="all">全部状态</option><option value="pending_engine">待应用</option><option value="waiting_device">待设备上线</option><option value="running">运行中</option><option value="apply_failed">应用失败</option><option value="paused">已暂停</option><option value="device_revoked">设备已撤销</option></select></div>
            <div v-if="!tunnels.length" class="empty"><Waypoints /><h2>创建你的第一条隧道</h2><p>先选择设备和本地服务，再预留公开入口。</p><button class="primary" @click="openWizard">{{ activeDevices.length ? '新建隧道' : '先接入设备' }}</button></div>
            <div v-else-if="!filtered.length" class="empty"><Search /><h2>没有匹配的隧道</h2><p>尝试其他名称，或清空搜索和筛选。</p><button @click="search = ''; filter = 'all'">清空条件</button></div>
            <div v-else class="table-wrap"><table><thead><tr><th>名称 / 设备</th><th>状态</th><th>公开入口</th><th class="align-right">操作</th></tr></thead><tbody><tr v-for="tunnel in filtered" :key="tunnel.id"><td><button class="text-button" @click="selectedID = tunnel.id; actionError = ''">{{ tunnel.name }}</button><small>{{ tunnel.protocol.toUpperCase() }} · {{ devices.find(d => d.id === tunnel.device_id)?.name }}</small></td><td><span class="badge" :class="{ warning: ['pending_engine', 'waiting_device'].includes(tunnel.state), good: tunnel.state === 'running', danger: ['device_revoked', 'apply_failed'].includes(tunnel.state) }">{{ stateText[tunnel.state] }}</span></td><td class="endpoint"><span class="mono">{{ tunnel.access_url || tunnel.public_endpoint }}</span><small>→ {{ tunnel.target }}</small></td><td><div class="row-actions"><button class="icon-button" :aria-label="`复制${tunnel.name}的预留入口`" @click="copy(tunnel.access_url || tunnel.public_endpoint)"><Copy /></button><button class="icon-button" :disabled="busy || tunnel.state === 'device_revoked'" :aria-label="`${tunnel.enabled ? '暂停' : '启用'}${tunnel.name}的配置`" @click="toggle(tunnel)"><Pause v-if="tunnel.enabled" /><Play v-else /></button><button class="icon-button" :aria-label="`查看${tunnel.name}详情`" @click="selectedID = tunnel.id; actionError = ''"><ChevronRight /></button></div></td></tr></tbody></table></div>
            <p v-if="tunnels.length" class="list-caption">显示 {{ filtered.length }} 条 · 所有配置仅属于当前个人空间</p>
          </section>
        </template>
        <section v-else-if="nav === 'devices'" aria-label="设备列表"><div v-if="!devices.length" class="empty"><Monitor /><h2>接入你的第一台设备</h2><p>设备凭据独立于登录密码，撤销后立即失效。</p><button class="primary" @click="openDevice">接入设备</button></div><ul v-else class="device-list"><li v-for="device in devices" :key="device.id"><Monitor /><div><strong>{{ device.name }}</strong><small>{{ device.platform }} · {{ tunnels.filter(t => t.device_id === device.id).length }} 条隧道</small></div><span class="badge" :class="{ danger: device.status === 'revoked' }">{{ device.online ? '在线' : deviceText[device.status] }}</span><div class="row-actions"><button v-if="device.status === 'pending'" :disabled="busy" @click="renew(device)">生成登记码</button><button v-if="device.status !== 'revoked'" class="danger-text" :disabled="busy" @click="confirmRevoke(device)">撤销</button></div></li></ul></section>
        <section v-else-if="nav === 'usage'" class="overview-panel"><h2>资源配额</h2><dl><dt>有效设备</dt><dd>{{ activeDevices.length }} / {{ session.policy.device_limit }}</dd><dt>隧道配置</dt><dd>{{ tunnels.length }} / {{ session.policy.tunnel_limit }}</dd><dt>TCP 端口池</dt><dd>{{ session.policy.port_min }}–{{ session.policy.port_max }}</dd><dt>流量统计</dt><dd>尚未接入转发计量</dd></dl></section>
        <section v-else-if="nav === 'activity'" aria-label="活动记录"><p class="muted">最近 100 条账户操作，不包含密码、凭据与目标地址。</p><ul class="event-list"><li v-for="event in activity" :key="event.id"><Activity /><strong>{{ actionText[event.action] ?? event.action }}</strong><time>{{ new Date(event.created_at * 1000).toLocaleString('zh-CN') }}</time></li></ul><p v-if="!activity.length" class="empty">暂无操作记录</p></section>
        <section v-else class="overview-panel"><h2>当前账户</h2><dl><dt>用户名</dt><dd>{{ session.user.username }}</dd><dt>登录有效期</dt><dd>12 小时，到期后重新登录</dd><dt>设备凭据</dt><dd>独立登记，退出控制台后继续保留</dd></dl><p class="muted">需要解除设备时，请在设备页面撤销。密码修改与桌面登录将在后续阶段接入。</p><button :disabled="busy" @click="signOut"><LogOut />退出登录</button></section>
      </div>
      <footer class="footer"><span>仅显示当前账户资源</span><span>配置保存与生效分别跟踪</span></footer>
    </main>
    <TunnelWizard v-if="wizard" :devices="devices" :policy="session.policy" :busy="busy" :error="actionError" @close="wizard = false; actionError = ''" @save="saveTunnel" />
    <TunnelDetail v-if="selected" :key="selected.id" :tunnel="selected" :devices="devices" :busy="busy" :error="actionError" @close="selectedID = ''; actionError = ''" @refresh="refresh" @save="saveDetail" />
    <dialog ref="deviceDialog" class="modal" aria-labelledby="device-title" @cancel="busy && $event.preventDefault()" @close="enrollment = null; actionError = ''"><header class="panel-header"><h2 id="device-title">{{ enrollment ? '设备登记码' : '接入设备' }}</h2><button class="icon-button" aria-label="关闭设备登记" :disabled="busy" @click="deviceDialog?.close()"><X /></button></header><div v-if="enrollment" class="panel-form"><p>登记码有效期 10 分钟，只能兑换一次。关闭后不再显示。</p><button v-if="enrollment.client_config" class="primary" :disabled="busy" @click="exportClientConfig"><Download />导出客户端配置</button><p v-if="enrollment.client_config" class="notice">将文件带到目标电脑，在 Oryumo Connect 点击“导入配置并连接”，无需再填写服务器、通道或密钥。文件包含一次性登记码，请仅交给目标设备使用。</p><p v-if="actionError" class="form-error" role="alert">{{ actionError }}</p><label>一次性登记码<textarea readonly :value="enrollment.enrollment_code" rows="3" aria-label="一次性登记码"></textarea></label><button @click="copy(enrollment.enrollment_code)"><Copy />复制登记码</button><p class="notice">也可手动复制登记码接入；连接地址与 TLS 参数见部署说明。此码不能用作旧版 oryumo-client 的 vkey。</p></div><form v-else class="panel-form fields" @submit.prevent="createDevice"><label>设备名称<input v-model="deviceName" placeholder="例如：我的 Windows 电脑" required maxlength="80" /></label><label>操作系统<select v-model="platform"><option value="windows">Windows</option><option value="macos">macOS</option><option value="linux">Linux</option><option value="other">其他</option></select></label><p v-if="actionError" class="form-error" role="alert">{{ actionError }}</p><button class="primary" :disabled="busy">{{ busy ? '正在创建…' : '创建并生成登记码' }}</button></form></dialog>
    <dialog ref="revokeDialog" class="modal" aria-labelledby="revoke-title" @cancel="busy && $event.preventDefault()" @close="revoking = null"><header class="panel-header"><h2 id="revoke-title">撤销设备</h2></header><div class="panel-form"><p>将撤销“{{ revoking?.name }}”的登记码和设备凭据，同时停用 {{ tunnels.filter(t => t.device_id === revoking?.id).length }} 条关联隧道配置。公开入口仍保留预留。</p><p v-if="actionError" class="form-error" role="alert">{{ actionError }}</p><div class="panel-actions"><button :disabled="busy" @click="revokeDialog?.close()">取消</button><button class="danger-button" :disabled="busy" @click="revoke">{{ busy ? '正在撤销…' : '确认撤销' }}</button></div></div></dialog>
    <div v-if="toast" class="toast" role="status" aria-live="polite">{{ toast }}</div>
  </div>
</template>
