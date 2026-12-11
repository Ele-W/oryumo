<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { History, X } from 'lucide-vue-next'
import { request, type Device, type Revision, type Tunnel } from '../../../../packages/api-client'
import { message } from '../useWorkspace'

const props = defineProps<{ tunnel: Tunnel; devices: Device[]; privateAccess: boolean; canDelete: boolean; busy: boolean; error: string }>()
const emit = defineEmits<{ close: []; refresh: []; privacy: []; remove: []; save: [value: { name: string; target: string; enabled: boolean; version: number }] }>()
const dialog = ref<HTMLDialogElement>()
const name = ref(props.tunnel.name)
const target = ref(props.tunnel.target)
const enabled = ref(props.tunnel.enabled)
const version = ref(props.tunnel.version)
const revisions = ref<Revision[]>([])
const historyError = ref('')
const historyLoading = ref(false)
const controller = new AbortController()
onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => controller.abort())

// 外部刷新只更新资源快照，不覆盖用户正在输入的编辑草稿；显式重载才替换表单。
function reloadDraft() { name.value = props.tunnel.name; target.value = props.tunnel.target; enabled.value = props.tunnel.enabled; version.value = props.tunnel.version }

// 每次资源版本改变后重新拉取真实历史；销毁面板会取消请求。
watch(() => props.tunnel.version, async () => {
  historyLoading.value = true; historyError.value = ''
  try { revisions.value = (await request<{ items: Revision[] }>(`/tunnels/${props.tunnel.id}/revisions`, 'GET', undefined, controller.signal)).items }
  catch (err) { if (!controller.signal.aborted) historyError.value = message(err) }
  finally { historyLoading.value = false }
}, { immediate: true })
</script>

<template>
  <dialog ref="dialog" class="sheet" aria-labelledby="detail-title" @cancel="busy ? $event.preventDefault() : emit('close')" @close="emit('close')">
    <header class="panel-header"><div><span class="eyebrow">配置与应用阶段</span><h2 id="detail-title">{{ tunnel.name }}</h2></div><button class="icon-button" :disabled="busy" aria-label="关闭隧道详情" @click="emit('close')"><X /></button></header>
    <div class="panel-form">
      <p class="notice">{{ tunnel.state === 'device_revoked' ? '所属设备已撤销，连接已停止。' : tunnel.state === 'paused' ? '公开入口和已有连接已停止，入口预留保留。' : tunnel.state === 'running' ? '设备已确认配置，公开入口已启动。' : tunnel.state === 'waiting_device' ? '等待设备上线，当前公开入口未启动。' : tunnel.state === 'apply_failed' ? tunnel.last_error : '已保存，正在等待应用回执。' }}<span v-if="tunnel.state === 'apply_failed' && tunnel.applied_version > 0"> 仍保留原生效配置 v{{ tunnel.applied_version }}。</span></p>
      <dl><dt>所属设备</dt><dd>{{ devices.find(d => d.id === tunnel.device_id)?.name }}</dd><dt>访问入口</dt><dd>{{ tunnel.private ? '仅本人登录客户端访问' : tunnel.access_url || tunnel.public_endpoint }}
        <button v-if="privateAccess" type="button" :disabled="busy || !!devices.find(d => d.id === tunnel.device_id)?.private" @click="emit('privacy')">{{ tunnel.private ? '设为公开' : '设为仅本人' }}</button></dd><dt>期望版本</dt><dd>v{{ tunnel.version }}</dd><dt>生效版本</dt><dd>{{ tunnel.applied_version ? `v${tunnel.applied_version}` : '尚未生效' }}</dd></dl>
      <form class="fields" @submit.prevent="emit('save', { name, target, enabled, version })">
        <label>隧道名称<input v-model="name" required maxlength="80" :disabled="tunnel.state === 'device_revoked'" /></label>
        <label>本地目标<input v-model="target" required :disabled="tunnel.state === 'device_revoked'" /></label>
        <label class="check-label"><input v-model="enabled" type="checkbox" :disabled="tunnel.state === 'device_revoked'" />期望启用</label>
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div v-if="tunnel.version !== version" class="notice">有更新版本。当前草稿基于 v{{ version }}。<button type="button" @click="reloadDraft">载入最新配置</button></div>
        <div class="panel-actions"><button type="button" :disabled="busy" @click="emit('refresh')">刷新最新状态</button><button class="primary" :disabled="busy || tunnel.state === 'device_revoked'">{{ busy ? '正在保存…' : '保存新版本' }}</button></div>
      </form>
      <!-- 删除按钮独立于编辑表单，避免回车保存时触发破坏性操作。 -->
      <button v-if="canDelete" type="button" class="danger-text" :disabled="busy" @click="emit('remove')">删除隧道</button>
      <section class="history"><h3><History />配置历史</h3><p v-if="historyLoading" class="muted">正在读取历史…</p><p v-if="historyError" class="form-error" role="alert">{{ historyError }}</p><ol><li v-for="revision in revisions" :key="revision.version"><strong>v{{ revision.version }}</strong><span>{{ revision.snapshot.enabled ? '期望启用' : '期望暂停' }}</span><time>{{ new Date(revision.created_at * 1000).toLocaleString('zh-CN') }}</time></li></ol></section>
    </div>
  </dialog>
</template>
