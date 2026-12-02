import { createApp } from 'vue'
import App from './App.vue'
import '../../../packages/design-tokens/tokens.css'
import './style.css'

// 单一 Vue 根实例管理会话；切换账户时整个资源上下文会被清空。
createApp(App).mount('#app')
