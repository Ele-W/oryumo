<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { request, type Device, type ManagedAccount } from '../../../../packages/api-client'
import { message } from '../useWorkspace'

// 白名单由服务器保存；本地表单仅是待提交副本，不用隐藏界面代替实际授权。
type AccessDevice = Device & { owner_id: string; owner_name: string }
type Rule = { kind: 'account' | 'device' | 'ip'; value: string }
const devices = ref<AccessDevice[]>([])
const accounts = ref<ManagedAccount[]>([])
const selected = ref('')
const version = ref(0)
const rules = ref<Rule[]>([])
const kind = ref<Rule['kind']>('account')
const value = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')

// 设备与账号资料只通过管理员接口读取，名称相同时仍以独立标识授权。
async function load() {
  busy.value = true
  try {
    const [d, a] = await Promise.all([request<{items: AccessDevice[]}>('/admin/access/devices'), request<{items: ManagedAccount[]}>('/admin/users')])
    devices.value = d.items; accounts.value = a.items
  } catch (e) { error.value = message(e) }
  finally { busy.value = false }
}
onMounted(load)

// 切换对象时丢弃旧表单，加载完成前禁止提交，避免规则被保存到错误设备。
async function selectDevice() {
  version.value = 0; rules.value = []; notice.value = ''; error.value = ''; busy.value = true
  const id = selected.value
  try {
    if (!id) return
    const result = await request<{version: number; rules: Rule[]}>('/admin/access/devices/' + id)
    if (selected.value === id) { version.value = result.version; rules.value = result.rules }
  } catch (e) { error.value = message(e) }
  finally { busy.value = false }
}

// 添加规则不会立即开放连接；重复项在本地及服务端均被拒绝。
function addRule() {
  const text = value.value.trim()
  if (!text || rules.value.some(r => r.kind === kind.value && r.value === text)) return
  rules.value.push({kind: kind.value, value: text}); value.value = ''; notice.value = ''
}
function label(rule: Rule) {
  if (rule.kind === 'account') return accounts.value.find(a => a.id === rule.value)?.username ?? rule.value
  if (rule.kind === 'device') { const d = devices.value.find(d => d.id === rule.value); return d ? `${d.owner_name} / ${d.name}` : rule.value }
  return rule.value
}

// 使用打开时的独立版本提交，冲突时保留草稿供检查，绝不自动覆盖他人的授权变更。
async function save() {
  if (busy.value || !version.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const result = await request<{version: number; rules: Rule[]}>('/admin/access/devices/' + selected.value, 'PUT', {version: version.value, rules: rules.value})
    version.value = result.version; rules.value = result.rules
    notice.value = '白名单已生效，旧连接已关闭；允许的访问者可重新连接。'
  } catch (e) { error.value = message(e) }
  finally { busy.value = false }
}
</script>

<template>
  <section class="access-manager" aria-label="设备访问白名单">
    <p class="muted">公开设备的隧道继承此白名单。所属账号和本设备始终可访问；其他访问者须匹配下面任一规则。私密隧道继续仅限所属账号和本设备。</p>
    <label>选择设备<select v-model="selected" :disabled="busy" @change="selectDevice"><option value="">请选择设备</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.owner_name }} / {{ d.name }} · {{ d.id.slice(0, 8) }}</option></select></label>
    <template v-if="version">
      <p>账号和设备授权请通过新版客户端“快速打开”连接。直接连接公网端口只按来源 IP 判断，服务端不信任代理转发头。</p>
      <form class="access-add" @submit.prevent="addRule">
        <label>授权类型<select v-model="kind" :disabled="busy" @change="value = ''"><option value="account">账号</option><option value="device">已接入设备</option><option value="ip">来源 IP / CIDR</option></select></label>
        <label>允许访问者
          <select v-if="kind === 'account'" v-model="value" :disabled="busy"><option value="">请选择账号</option><option v-for="a in accounts.filter(a => a.active)" :key="a.id" :value="a.id">{{ a.username }}</option></select>
          <select v-else-if="kind === 'device'" v-model="value" :disabled="busy"><option value="">请选择已接入设备</option><option v-for="d in devices.filter(d => d.status === 'registered')" :key="d.id" :value="d.id">{{ d.owner_name }} / {{ d.name }} · {{ d.id.slice(0, 8) }}</option></select>
          <input v-else v-model="value" :disabled="busy" placeholder="例如 203.0.113.8 或 192.168.10.0/24" maxlength="64" />
        </label><button :disabled="busy || !value">加入待保存列表</button>
      </form>
      <ul class="device-list account-list"><li v-for="(rule, index) in rules" :key="rule.kind + '/' + rule.value"><div><small>{{ {account:'账号', device:'设备', ip:'来源 IP'}[rule.kind] }}</small><strong>{{ label(rule) }}</strong></div><button :disabled="busy" @click="rules.splice(index, 1); notice = ''">移除</button></li></ul>
      <p v-if="!rules.length" class="empty">没有额外授权：仅所属账号和本设备可见、可连接。</p>
      <div class="row-actions"><button :disabled="busy" @click="selectDevice">重新载入</button><button class="primary" :disabled="busy" @click="save">{{ busy ? '保存中…' : '保存白名单' }}</button></div>
    </template>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p><p v-if="notice" role="status">{{ notice }}</p>
  </section>
</template>

<style scoped>
.access-manager{max-width:960px}.access-manager label{display:flex;flex-direction:column;gap:8px;min-width:0}.access-manager select,.access-manager input{width:100%;min-height:42px;padding:8px;border:1px solid var(--line,#ddd);border-radius:8px;background:var(--surface,#fff);color:inherit}.access-add{display:grid;grid-template-columns:160px minmax(220px,1fr) auto;align-items:end;gap:12px;margin:24px 0}.access-manager strong{overflow-wrap:anywhere}.access-manager .row-actions{justify-content:flex-end}@media(max-width:760px){.access-add{grid-template-columns:1fr}.access-add button{min-height:42px}}
</style>
