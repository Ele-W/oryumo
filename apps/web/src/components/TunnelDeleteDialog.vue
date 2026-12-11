<script setup lang="ts">
import { onMounted, ref } from 'vue'
import type { Tunnel } from '../../../../packages/api-client'

// 确认框展示打开时的配置；轮询只用于发现资源已变动，不能替用户确认新版。
defineProps<{ tunnel: Tunnel; deviceName: string; latest?: Tunnel; busy: boolean; error: string }>()
const emit = defineEmits<{ close: []; confirm: [] }>()
const dialog = ref<HTMLDialogElement>()
onMounted(() => dialog.value?.showModal())
</script>

<template>
  <dialog ref="dialog" class="modal" aria-labelledby="delete-tunnel-title" @cancel="busy && $event.preventDefault()" @close="emit('close')">
    <header class="panel-header"><h2 id="delete-tunnel-title">删除隧道</h2></header>
    <div class="panel-form">
      <p>确定删除「{{ deviceName }}」上的「{{ tunnel.name }}」？</p>
      <dl><dt>本地目标</dt><dd>{{ tunnel.target }}</dd><dt>访问入口</dt><dd>{{ tunnel.private ? '仅本人访问' : tunnel.access_url || tunnel.public_endpoint }}</dd></dl>
      <p>已有连接会断开，{{ tunnel.private ? '私密入口将关闭' : '公开入口将释放' }}。删除后无法撤销。</p>
      <p v-if="!latest" class="notice" role="status">这条隧道已不在当前账户的列表中。</p>
      <p v-else-if="latest.version !== tunnel.version" class="notice" role="status">隧道配置已变更，请取消并重新核对。</p>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
      <div class="panel-actions">
        <button autofocus :disabled="busy" @click="dialog?.close()">取消</button>
        <button class="danger-button" :disabled="busy || !latest || latest.version !== tunnel.version" @click="emit('confirm')">{{ busy ? '正在删除…' : '确认删除' }}</button>
      </div>
    </div>
  </dialog>
</template>
