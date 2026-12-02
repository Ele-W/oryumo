import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 开发代理保留浏览器 Host；后端需设置 -origin http://127.0.0.1:5173。
export default defineConfig({
  plugins: [vue()],
  server: { port: 5173, strictPort: true, proxy: { '/api': { target: 'http://127.0.0.1:8090', changeOrigin: false } } },
  build: { outDir: 'dist' },
})
