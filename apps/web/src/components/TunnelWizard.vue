<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ArrowLeft, ArrowRight, Check, X } from 'lucide-vue-next'
import type { Device, Policy, TunnelInput } from '../../../../packages/api-client'

const props = defineProps<{ devices: Device[]; policy: Policy; initialDevice: string; autoPort: boolean; privateAccess: boolean; busy: boolean; error: string }>()
const emit = defineEmits<{ close: []; save: [value: TunnelInput] }>()
const dialog = ref<HTMLDialogElement>()
const step = ref(1)
const localError = ref('')
const purpose = ref('website')
const name = ref('')
// 仅有一台设备时可自动选中。多台设备由用户明确选择，避免同名隧道挂错设备。
const availableDevices = props.devices.filter(d => d.status !== 'revoked')
const deviceID = ref(props.initialDevice || (availableDevices.length === 1 ? availableDevices[0].id : ''))
const protocol = ref<'tcp' | 'http'>('tcp')
const target = ref('127.0.0.1:3000')
// 新服务端允许留空自动分配，旧服务端继续要求从端口池选择。
const port = ref<number | ''> (props.autoPort ? '' : props.policy.port_min)
const subdomain = ref('')
// 整机私密优先于单条选择，旧服务端继续使用原有创建语义。
const privateChoice = ref(true)
const forced = computed(() => !!props.devices.find(d => d.id === deviceID.value)?.private)
const privateTunnel = computed(() => props.privateAccess && (forced.value || privateChoice.value))
const enabled = ref(true)
const validDevices = computed(() => props.devices.filter(d => d.status !== 'revoked'))
onMounted(() => dialog.value?.showModal())

// 场景模板只填充本地默认值，实际协议始终可见、可编辑。
function selectPurpose(value: string) {
  purpose.value = value
  target.value = `127.0.0.1:${value === 'ssh' ? 22 : value === 'rdp' ? 3389 : 3000}`
  protocol.value = 'tcp'
}

// 分步校验保留原输入；最终的端口占用、资源归属与配额仍由服务端决定。
function next() {
  localError.value = ''
  if (step.value === 2) {
    if (!name.value.trim() || !deviceID.value || !/^(.+):\d+$/.test(target.value)) { localError.value = '请填写名称、设备以及主机:端口格式的本地目标。'; return }
    if (!privateTunnel.value && protocol.value === 'tcp' && !(props.autoPort && port.value === '') && (typeof port.value !== 'number' || !Number.isInteger(port.value) || port.value < props.policy.port_min || port.value > props.policy.port_max)) { localError.value = '公开端口超出服务器允许范围。'; return }
    if (!privateTunnel.value && protocol.value === 'http' && !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(subdomain.value)) { localError.value = '子域名只能使用小写字母、数字和中间的短横线。'; return }
  }
  if (step.value < 3) step.value++
  else emit('save', { ...(props.privateAccess ? { private: privateTunnel.value } : {}), device_id: deviceID.value, name: name.value.trim(), protocol: protocol.value, target: target.value.trim(), public_port: !privateTunnel.value && protocol.value === 'tcp' ? Number(port.value) : 0, subdomain: !privateTunnel.value && protocol.value === 'http' ? subdomain.value : '', enabled: enabled.value })
}
</script>

<template>
  <dialog ref="dialog" class="sheet" aria-labelledby="wizard-title" @cancel="busy ? $event.preventDefault() : emit('close')" @close="emit('close')">
    <header class="panel-header"><div><span class="eyebrow">创建连接</span><h2 id="wizard-title">新建隧道</h2></div><button class="icon-button" type="button" :disabled="busy" aria-label="关闭新建隧道" @click="emit('close')"><X /></button></header>
    <ol class="steps" aria-label="创建步骤"><li v-for="(label, index) in ['选择用途', '连接配置', '检查与保存']" :key="label" :class="{ current: step === index + 1, done: step > index + 1 }"><span><Check v-if="step > index + 1" /><template v-else>{{ index + 1 }}</template></span>{{ label }}</li></ol>
    <form class="panel-form" @submit.prevent="next">
      <div v-if="step === 1" class="purpose-list">
        <h3>你想连接什么？</h3><p class="muted">选择模板快速填入默认配置。</p>
        <button v-for="item in [{ id: 'website', title: '本地网站', text: '开发服务、管理面板与应用' }, { id: 'ssh', title: 'SSH 终端', text: '远程访问本地 22 端口' }, { id: 'rdp', title: '远程桌面', text: '连接 Windows 3389 端口' }, { id: 'custom', title: '自定义 TCP', text: '指定本地服务与公开端口' }]" :key="item.id" type="button" class="purpose" :class="{ chosen: purpose === item.id }" :aria-pressed="purpose === item.id" @click="selectPurpose(item.id)"><strong>{{ item.title }}</strong><span class="muted">{{ item.text }}</span></button>
      </div>
      <div v-else-if="step === 2" class="fields">
        <label>隧道名称<input v-model="name" maxlength="80" placeholder="例如：本地开发站点" /></label>
        <label>所属设备<select v-model="deviceID" :disabled="!!initialDevice"><option disabled value="">请选择设备</option><option v-for="device in validDevices" :key="device.id" :value="device.id">{{ device.name }}</option></select></label>
        <label v-if="privateAccess">访问方式<select :value="privateTunnel ? 'private' : 'public'" :disabled="forced" @change="privateChoice = ($event.target as HTMLSelectElement).value === 'private'"><option value="private">仅本人访问</option><option v-if="!forced" value="public">公开</option></select><small v-if="forced">整台设备仅本人访问</small></label>
        <label>实际协议<select v-model="protocol"><option value="tcp">TCP</option><option v-if="policy.domain_suffix || privateTunnel" value="http">HTTP</option></select></label>
        <label>本地目标<input v-model="target" placeholder="127.0.0.1:3000" /><small>设备能够访问的主机和端口，IPv6 使用 [::1]:3000。</small></label>
        <label v-if="!privateTunnel && protocol === 'tcp'">公开端口<input v-model.number="port" type="number" :placeholder="autoPort ? '自动分配' : undefined" :min="policy.port_min" :max="policy.port_max" /><small>{{ autoPort ? '留空由服务器分配，也可指定端口。' : '请选择端口。' }}可用范围 {{ policy.port_min }}–{{ policy.port_max }}。</small></label>
        <label v-else-if="!privateTunnel">平台子域名<input v-model="subdomain" placeholder="dev" maxlength="63" /><small>入口将位于当前账户的独立域名空间。</small></label>
        <label class="check-label"><input v-model="enabled" type="checkbox" />保存为期望启用</label>
      </div>
      <div v-else class="review">
        <h3>检查连接配置</h3><dl><dt>名称</dt><dd>{{ name }}</dd><dt>设备</dt><dd>{{ devices.find(d => d.id === deviceID)?.name }}</dd><dt>实际协议</dt><dd>{{ protocol.toUpperCase() }}</dd><dt>本地目标</dt><dd class="mono">{{ target }}</dd><dt>访问入口</dt><dd>{{ privateTunnel ? '仅本人登录客户端访问' : protocol === 'tcp' ? (port === '' ? '由服务器分配' : `${policy.public_host}:${port}`) : `${subdomain} · 账户域名空间` }}</dd><dt>期望状态</dt><dd>{{ enabled ? '启用' : '暂停' }}</dd></dl>
        <p class="notice">保存后自动应用。设备离线时等待上线，目标服务和公开监听确认成功后才显示“运行中”。暂停或修改配置可能中断现有连接。</p>
      </div>
      <p v-if="localError || error" role="alert" class="form-error">{{ localError || error }}</p>
      <footer class="panel-actions"><button v-if="step > 1" type="button" :disabled="busy" @click="step--; localError = ''"><ArrowLeft />上一步</button><button class="primary" :disabled="busy || validDevices.length === 0">{{ busy ? '正在保存…' : step === 3 ? '保存配置' : '下一步' }}<ArrowRight v-if="step < 3" /></button></footer>
    </form>
  </dialog>
</template>
