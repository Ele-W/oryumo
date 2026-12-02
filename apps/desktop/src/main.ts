import { createApp } from 'vue'
import './native'
import App from './App.vue'
import '../../../packages/design-tokens/tokens.css'
import '../../web/src/style.css'
import './style.css'

// 桌面独立挂载，仅复用共享控件和令牌，不加载整个管理后台。
createApp(App).mount('#app')
