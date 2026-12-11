<script setup lang="ts">
import { ref } from 'vue'
import { request } from '../../../../packages/api-client'
import { message } from '../useWorkspace'

const emit = defineEmits<{ changed: [] }>()
const current = ref('')
const next = ref('')
const confirmation = ref('')
const error = ref('')
const busy = ref(false)

// 按 Unicode 字符计数，与服务端的长度校验一致。成功后所有设备均需重新登录。
async function submit() {
  if (busy.value) return
  error.value = ''
  if (Array.from(next.value).length < 8) { error.value = '新密码至少需要 8 个字符'; return }
  if (next.value !== confirmation.value) { error.value = '两次输入的新密码不一致'; return }
  busy.value = true
  try {
    await request('/account/password', 'PUT', { current_password: current.value, new_password: next.value })
    current.value = next.value = confirmation.value = ''
    emit('changed')
  } catch (err) { error.value = message(err) }
  finally { busy.value = false }
}
</script>
<template>
  <form class="credential-form" @submit.prevent="submit">
    <label>当前密码<input v-model="current" type="password" autocomplete="current-password" required /></label>
    <label>新密码<input v-model="next" type="password" autocomplete="new-password" required aria-describedby="password-rule" /></label>
    <small id="password-rule">至少 8 个字符。保存后，请在各台电脑上用新密码重新登录。</small>
    <label>确认新密码<input v-model="confirmation" type="password" autocomplete="new-password" required /></label>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <button class="primary" :disabled="busy">保存新密码</button>
  </form>
</template>
