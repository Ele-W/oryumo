<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { request, type Device, type ManagedAccount } from '../../../../packages/api-client'
import { message } from '../useWorkspace'

// 生效列表使用服务端回执，编辑区使用独立副本，避免把草稿误认为已保存规则。
type Rule = { kind: 'account' | 'device' | 'ip'; value: string }
type Access = { version: number; rules: Rule[] }
type AccessDevice = Device & { owner_id: string; owner_name: string; owner_active?: boolean; access?: Access }
const devices = ref<AccessDevice[]>([])
const accounts = ref<ManagedAccount[]>([])
const selected = ref('')
const version = ref(0)
const rules = ref<Rule[]>([])
const saved = ref<Record<string, Access>>({})
const kind = ref<Rule['kind']>('account')
const value = ref('')
const busy = ref(false)
const loading = ref(false)
const error = ref('')
const notice = ref('')
const editor = ref<HTMLElement>()
const typeName = {account: '账号', device: '设备', ip: '来源 IP'}
const dirty = computed(() => value.value.trim() !== '' || JSON.stringify(rules.value) !== JSON.stringify(saved.value[selected.value]?.rules ?? []))
const activeDevice = computed(() => devices.value.find(d => d.id === selected.value))
const configured = computed(() => devices.value.filter(d => (saved.value[d.id]?.rules.length ?? 0) > 0))
const ruleCount = computed(() => configured.value.reduce((sum, d) => sum + (saved.value[d.id]?.rules.length ?? 0), 0))
// 用户管理列表不含管理员，设备所属账号资料可补全已有管理员的白名单选项。
const accountChoices = computed(() => {
  const result = new Map(accounts.value.map(a => [a.id, {id: a.id, username: a.username, active: a.active}]))
  for (const d of devices.value) if (!result.has(d.owner_id)) result.set(d.owner_id, {id: d.owner_id, username: d.owner_name, active: d.owner_active !== false})
  return [...result.values()]
})

// 新服务端批量返回生效规则，兼容旧接口时才逐设备读取详情。
async function load() {
  if (busy.value || loading.value) return
  loading.value = true; error.value = ''
  try {
    const [d, a] = await Promise.all([request<{items: AccessDevice[]}>('/admin/access/devices'), request<{items: ManagedAccount[]}>('/admin/users')])
    const entries = await Promise.all(d.items.map(async device => [device.id, device.access ?? await request<Access>('/admin/access/devices/' + device.id)] as const))
    devices.value = d.items; accounts.value = a.items; saved.value = Object.fromEntries(entries)
  } catch (e) { error.value = message(e) }
  finally { loading.value = false }
}
onMounted(load)

// 切换设备时读取真实版本，生效列表和编辑区始终分别保存。
async function selectDevice() {
  version.value = 0; rules.value = []; value.value = ''; notice.value = ''; error.value = ''; busy.value = true
  const id = selected.value
  try {
    if (!id) return
    const result = await request<Access>('/admin/access/devices/' + id)
    if (selected.value === id) { saved.value[id] = result; version.value = result.version; rules.value = result.rules.map(r => ({...r})) }
  } catch (e) { error.value = message(e) }
  finally { busy.value = false }
}
async function editDevice(id: string) {
  selected.value = id; await selectDevice(); editor.value?.scrollIntoView({block: 'start', behavior: 'smooth'})
}

// 批量添加可先存入草稿；直接保存也会包含当前选中但尚未加入草稿的访问者。
function addRule() {
  const text = value.value.trim()
  if (!text) return
  if (!rules.value.some(r => r.kind === kind.value && r.value === text)) rules.value.push({kind: kind.value, value: text})
  value.value = ''; notice.value = ''
}
function label(rule: Rule) {
  if (rule.kind === 'account') return accountChoices.value.find(a => a.id === rule.value)?.username ?? rule.value
  if (rule.kind === 'device') { const d = devices.value.find(d => d.id === rule.value); return d ? `${d.owner_name} / ${d.name}` : rule.value }
  return rule.value
}

// 服务器确认后才更新已设定列表，失败及版本冲突均保留本次编辑内容。
async function save() {
  if (busy.value || !version.value) return
  addRule()
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const result = await request<Access>('/admin/access/devices/' + selected.value, 'PUT', {version: version.value, rules: rules.value})
    saved.value[selected.value] = result; version.value = result.version; rules.value = result.rules.map(r => ({...r}))
    // 回执明确写出设备和授权对象，避免把选择过或尚未加入的账号误认为已经生效。
    const subjects = result.rules.map(rule => `${typeName[rule.kind]} · ${label(rule)}`).join('、')
    notice.value = `${activeDevice.value?.name ?? '设备'}：白名单已生效，已保存 ${result.rules.length} 条授权。${subjects || '仅所属账号和本设备可访问'}。访问者刷新客户端后可读取。`
  } catch (e) { error.value = message(e) }
  finally { busy.value = false }
}
</script>

<template>
  <section class="access-manager" aria-label="设备访问白名单">
    <div class="account-tools"><h2>已设定规则</h2><button :disabled="loading || busy" @click="load">刷新已设定列表</button></div>
    <p class="muted">共 {{ configured.length }} 台设备，{{ ruleCount }} 条已保存授权。仅公开设备和公开隧道可以共享；未完成接入或隧道仍为私密时，对方不会看到它。</p>
    <p v-if="loading" role="status">正在读取已保存授权…</p>
    <ul class="saved-access-list" aria-label="已设定规则列表">
      <li v-for="d in configured" :key="d.id" :data-device-id="d.id">
        <div class="saved-device"><strong>{{ d.name }}</strong><small>{{ d.owner_name }} · {{ d.id.slice(0, 8) }}</small><small>{{ d.status === 'pending' ? '尚未完成设备接入' : d.status === 'revoked' ? '设备已撤销' : d.private ? '整台设备私密' : '允许公开隧道按白名单共享' }}</small></div>
        <div class="saved-rules"><span v-for="rule in saved[d.id]?.rules ?? []" :key="rule.kind + '/' + rule.value" class="rule-chip">{{ typeName[rule.kind] }} · {{ label(rule) }}</span><small>已保存 {{ saved[d.id]?.rules.length }} 条 · 版本 {{ saved[d.id]?.version }}</small></div>
        <button :disabled="busy || loading" @click="editDevice(d.id)">编辑白名单</button>
      </li>
    </ul>
    <p v-if="!loading && !error && !configured.length" class="empty">还没有已设定的额外规则。请在下方选择设备、添加访问者并保存。</p>
    <section ref="editor" class="access-editor" aria-label="编辑白名单">
      <h2>编辑授权</h2><p class="muted">所属账号和本设备始终可访问。账号、设备和来源 IP 规则任一匹配即可使用，不授予配置修改权限。</p>
      <label>选择设备<select v-model="selected" :disabled="busy || loading" @change="selectDevice"><option value="">请选择设备</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.owner_name }} / {{ d.name }} · {{ d.id.slice(0, 8) }}</option></select></label>
      <template v-if="version">
        <p v-if="activeDevice?.status === 'pending'" class="notice">此设备尚未完成接入：请先导出本设备配置并在对应电脑导入。白名单不能代替设备接入。</p>
        <p v-if="activeDevice?.private" class="notice">整台设备当前为私密，保存白名单不会自动公开设备或隧道。</p>
        <p>账号和设备授权请通过新版客户端“快速打开”连接。公网端口直连只按来源 IP 判断。</p>
        <form class="access-add" @submit.prevent="addRule">
          <label>授权类型<select v-model="kind" :disabled="busy" @change="value = ''"><option value="account">账号</option><option value="device">已接入设备</option><option value="ip">来源 IP / CIDR</option></select></label>
          <label>允许访问者
            <select v-if="kind === 'account'" v-model="value" :disabled="busy"><option value="">请选择账号</option><option v-for="a in accountChoices.filter(a => a.active)" :key="a.id" :value="a.id">{{ a.username }}</option></select>
            <select v-else-if="kind === 'device'" v-model="value" :disabled="busy"><option value="">请选择已接入设备</option><option v-for="d in devices.filter(d => d.status === 'registered' && d.owner_active !== false)" :key="d.id" :value="d.id">{{ d.owner_name }} / {{ d.name }} · {{ d.id.slice(0, 8) }}</option></select>
            <input v-else v-model="value" :disabled="busy" placeholder="例如 203.0.113.8 或 192.168.10.0/24" maxlength="64" />
          </label><button :disabled="busy || !value">加入待保存列表</button>
        </form>
        <h3>编辑中的授权 <small>{{ dirty ? '尚未保存' : '与已保存一致' }}</small></h3>
        <ul class="device-list account-list"><li v-for="(rule, index) in rules" :key="rule.kind + '/' + rule.value"><div><small>{{ typeName[rule.kind] }}</small><strong>{{ label(rule) }}</strong></div><button :disabled="busy" @click="rules.splice(index, 1); notice = ''">移除</button></li></ul>
        <p v-if="!rules.length" class="empty">没有额外授权：仅所属账号和本设备可见、可连接。</p>
        <div class="row-actions"><button :disabled="busy" @click="selectDevice">重新载入</button><button class="primary" :disabled="busy || !dirty" @click="save">{{ busy ? '保存中…' : '保存白名单' }}</button></div>
        <p class="muted">选好访问者后可直接保存，当前输入会一并提交。</p>
      </template>
    </section>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p><p v-if="notice" role="status">{{ notice }}</p>
  </section>
</template>

<style scoped>
.access-manager{max-width:1060px}.access-manager label{display:flex;flex-direction:column;gap:8px;min-width:0}.access-manager select,.access-manager input{width:100%;min-height:42px;padding:8px;border:1px solid var(--line,#ddd);border-radius:8px;background:var(--bg);color:inherit}.access-add{display:grid;grid-template-columns:160px minmax(180px,1fr) auto;align-items:end;gap:12px;margin:24px 0}.access-manager strong,.rule-chip{overflow-wrap:anywhere}.access-manager .row-actions{justify-content:flex-end}.saved-access-list{list-style:none;margin:0 0 30px;padding:0}.saved-access-list li{display:grid;grid-template-columns:minmax(160px,1fr) minmax(180px,2fr) auto;align-items:start;gap:18px;padding:20px 0;border-bottom:1px solid var(--line)}.saved-device,.saved-rules{min-width:0;display:flex;flex-direction:column;gap:7px}.saved-rules{align-items:flex-start}.rule-chip{display:inline-block;max-width:100%;padding:5px 9px;border-radius:7px;background:var(--soft);font-size:12px}.access-editor{scroll-margin-top:20px;border-top:1px solid var(--line);padding-top:22px}.access-manager h3 small{font-weight:400;font-size:12px;color:var(--muted)}@media(max-width:760px){.access-add,.saved-access-list li{grid-template-columns:1fr}.access-add button{min-height:42px}.saved-access-list li>button{justify-self:start}}
</style>
