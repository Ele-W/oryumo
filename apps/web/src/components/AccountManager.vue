<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { request, type ManagedAccount } from '../../../../packages/api-client'
import { message } from '../useWorkspace'

const accounts = ref<ManagedAccount[]>([])
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const dialog = ref<HTMLDialogElement>()
const target = ref<ManagedAccount>()
const operation = ref<'create' | 'reset' | 'status'>('create')
const name = ref('')
const password = ref('')
const formError = ref('')

// 列表只读管理字段，手动刷新不会触碰现有登录或用户资源。
async function load() {
  loading.value = true
  error.value = ''
  try { accounts.value = (await request<{items: ManagedAccount[]}>('/admin/users')).items }
  catch (err) { error.value = message(err) }
  finally { loading.value = false }
}
onMounted(load)

// 原生对话框约束键盘焦点；打开时清空上次输入的密码和错误提示。
async function open(mode: typeof operation.value, user?: ManagedAccount) {
  operation.value = mode
  target.value = user
  name.value = user?.username ?? ''
  password.value = formError.value = notice.value = ''
  await nextTick()
  dialog.value?.showModal()
}

// 只在后端明确成功后关闭表单。状态切换发送目标值，重复请求可安全重试。
async function submit() {
  if (busy.value) return
  // 按 Unicode 字符计数，中文及表情与服务端使用同一规则。
  if (operation.value !== 'status' && Array.from(password.value).length < 8) {
    formError.value = '密码至少需要 8 个字符'
    return
  }
  busy.value = true
  formError.value = ''
  try {
    if (operation.value === 'create') {
      await request('/admin/users', 'POST', {username: name.value.trim(), password: password.value})
      notice.value = '已创建 ' + name.value + '，可以直接登录。'
    } else if (target.value) {
      const path = '/admin/users/' + target.value.id
      if (operation.value === 'reset') {
        await request(path + '/password', 'PUT', {password: password.value})
        notice.value = '密码已重置，原有登录已退出。'
      } else {
        await request(path + '/status', 'PUT', {active: !target.value.active})
        notice.value = target.value.active ? '账号已停用，登录和隧道连接已断开。' : '账号已恢复，可以重新登录。'
      }
    }
    dialog.value?.close()
    await load()
  } catch (err) { formError.value = message(err) }
  finally { busy.value = false }
}
</script>

<template>
  <section aria-label="客户端用户">
    <div class="account-tools"><h2>客户端用户</h2><button :disabled="busy || loading" @click="load">刷新列表</button><button class="primary" @click="open('create')">新建用户</button></div>
    <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="!loading && !error && !accounts.length" class="empty">还没有客户端用户。</p>
    <ul class="device-list account-list"><li v-for="user in accounts" :key="user.id">
      <div><strong>{{ user.username }}</strong><small>{{ user.active ? '启用中' : '已停用' }}</small></div>
      <div class="row-actions"><button @click="open('reset', user)">重置密码</button><button @click="open('status', user)">{{ user.active ? '停用' : '恢复' }}</button></div>
    </li></ul>
    <dialog ref="dialog" class="account-dialog" aria-labelledby="account-task" @close="password = ''; formError = ''" @cancel="busy && $event.preventDefault()">
      <form class="credential-form" @submit.prevent="submit">
        <h2 id="account-task">{{ operation === 'create' ? '新建客户端用户' : operation === 'reset' ? '重置密码 · ' + name : (target?.active ? '停用' : '恢复') + ' · ' + name }}</h2>
        <label v-if="operation === 'create'">用户名<input v-model="name" autocomplete="off" required maxlength="48" pattern="[A-Za-z0-9][A-Za-z0-9_.\-]{2,47}" /></label>
        <template v-if="operation !== 'status'"><label>{{ operation === 'reset' ? '新密码' : '密码' }}<input v-model="password" type="password" autocomplete="new-password" required /></label><small>至少 8 个字符。{{ operation === 'reset' ? '重置后会退出该用户的全部登录。' : '' }}</small></template>
        <p v-else>{{ target?.active ? '将退出该用户的所有登录，断开设备和隧道。设备及配置保留。' : '允许重新登录，原设备可使用已有配置重新接入。' }}</p>
        <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
        <div class="row-actions"><button type="button" :disabled="busy" @click="dialog?.close()">取消</button><button class="primary" :disabled="busy">{{ operation === 'create' ? '创建账号' : operation === 'reset' ? '确认重置' : target?.active ? '确认停用' : '确认恢复' }}</button></div>
      </form>
    </dialog>
  </section>
</template>
