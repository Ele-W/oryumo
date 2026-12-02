import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 桌面资源直接嵌入 Go，目录内说明文件保留，生成文件不纳入版本管理。
export default defineConfig({ plugins: [vue()], resolve: { dedupe: ['vue'] }, build: { outDir: '../../v2/internal/desktopui/web', emptyOutDir: false } })
