<script setup lang="ts">
import { ref } from 'vue'
import { ArrowUpRight, ShieldCheck } from 'lucide-vue-next'
import { message } from '../useWorkspace'

const props = defineProps<{ login: (username: string, password: string) => Promise<void> }>()
const username = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')

// 登录失败保留用户名；密码仅存在当前表单内存，不放入 localStorage。
async function submit() {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await props.login(username.value, password.value); password.value = '' }
  catch (err) { error.value = message(err) }
  finally { busy.value = false }
}
</script>

<template>
  <main class="login-screen">
    <section class="login-card" aria-labelledby="login-title">
      <div class="brand"><span class="brand-mark">n<ArrowUpRight /></span><strong>NEXIO <small>控制台</small></strong></div>
      <h1 id="login-title">连接你的个人空间</h1>
      <p class="muted">管理设备、隧道和公开入口。</p>
      <form @submit.prevent="submit">
        <label>用户名<input v-model="username" name="username" autocomplete="username" required maxlength="48" autofocus /></label>
        <label>密码<input v-model="password" name="password" type="password" autocomplete="current-password" required maxlength="72" /></label>
        <p v-if="error" role="alert" class="form-error">{{ error }}</p>
        <button class="primary" :disabled="busy">{{ busy ? '正在登录…' : '登录' }}</button>
      </form>
      <p class="login-note"><ShieldCheck /> 账户由服务器管理员创建，默认不开放注册。</p>
    </section>
  </main>
</template>
