<script setup lang="ts">
import { ref } from 'vue'
import { ShieldCheck } from 'lucide-vue-next'
import OryumoLogo from './OryumoLogo.vue'
import SharedResources from './SharedResources.vue'
import { message } from '../useWorkspace'

const props = defineProps<{ login: (username: string, password: string, remember: boolean) => Promise<void>; notice?: string }>()
const username = ref('')
const password = ref('')
// 只有本人勾选时才在该浏览器保留登录凭据，密码不写入本地存储。
const remember = ref(false)
const busy = ref(false)
const error = ref('')
// 匿名访问仅按真实来源 IP 授权，展开列表不会授予登录或管理权限。
const showShared = ref(false)

// 登录失败保留用户名；密码仅存在当前表单内存，不放入 localStorage。
async function submit() {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await props.login(username.value, password.value, remember.value); password.value = '' }
  catch (err) { error.value = message(err) }
  finally { busy.value = false }
}
</script>

<template>
  <main class="login-screen">
    <section class="login-card" aria-labelledby="login-title">
      <OryumoLogo caption="控制台" />
      <h1 id="login-title">连接你的个人空间</h1>
      <p class="muted">管理设备、隧道和公开入口。</p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <form @submit.prevent="submit">
        <label>用户名<input v-model="username" name="username" autocomplete="username" required maxlength="48" autofocus /></label>
        <label>密码<input v-model="password" name="password" type="password" autocomplete="current-password" required maxlength="72" /></label>
        <label class="remember-login"><input v-model="remember" type="checkbox" />记住登录，30 天内自动进入</label>
        <p v-if="error" role="alert" class="form-error">{{ error }}</p>
        <button class="primary" :disabled="busy">{{ busy ? '正在登录…' : '登录' }}</button>
      </form>
      <p class="login-note"><ShieldCheck /> 账户由服务器管理员创建，默认不开放注册。</p>
      <button type="button" @click="showShared = !showShared">{{ showShared ? '收起授权连接' : '免登录查看授权连接' }}</button>
      <SharedResources v-if="showShared" />
    </section>
  </main>
</template>
