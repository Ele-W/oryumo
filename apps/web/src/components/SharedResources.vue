<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { request, type Device, type Tunnel } from '../../../../packages/api-client'
import { message } from '../useWorkspace'

// 列表由服务端按当前账号或真实来源 IP 筛选，浏览器不推断设备身份。
const devices = ref<Device[]>([])
const tunnels = ref<Tunnel[]>([])
const loading = ref(false)
const error = ref('')
async function load() {
  loading.value = true; error.value = ''
  try { const data = await request<{devices: Device[]; items: Tunnel[]}>('/shared/catalog'); devices.value = data.devices; tunnels.value = data.items }
  catch (e) { devices.value = []; tunnels.value = []; error.value = message(e) }
  finally { loading.value = false }
}
onMounted(load)
</script>

<template>
  <section aria-label="获准访问的设备">
    <div class="account-tools"><h2>获准访问的连接</h2><button :disabled="loading" @click="load">刷新</button></div>
    <p class="muted">账号和设备授权请在新版客户端点击“快速打开”。直接访问下面的公网入口仍需匹配来源 IP 白名单。</p>
    <p v-if="error" role="alert" class="form-error">{{ error }}</p>
    <p v-if="!loading && !error && !devices.length" class="empty">当前身份和来源 IP 没有获准访问的设备，请联系服务器管理员配置白名单。</p>
    <section v-for="d in devices" :key="d.id" class="overview-panel"><h3>{{ d.name }}</h3><p class="muted">{{ d.online ? '在线' : '离线' }} · {{ d.platform }}</p>
      <ul class="device-list account-list"><li v-for="t in tunnels.filter(t => t.device_id === d.id)" :key="t.id"><div><strong>{{ t.name }} · {{ t.service_kind || t.protocol.toUpperCase() }}</strong><small>{{ t.private ? '仅所属账号和本设备访问' : (t.access_url || t.public_endpoint) }}</small><small>{{ t.state === 'running' ? '运行中' : '尚未运行' }} · {{ t.shared ? '授权使用' : '所属资源' }}</small></div></li></ul>
      <p v-if="!tunnels.some(t => t.device_id === d.id)" class="muted">此设备尚无获准使用的隧道。</p>
    </section>
  </section>
</template>
