import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 前端由 Go 服务内嵌在 /app/ 下交付（见 internal/adapter/httpapi/webui）。
// 开发时用 vite dev server，代理到本地 Go 服务默认监听地址。
export default defineConfig({
  base: '/app/',
  plugins: [vue()],
  resolve: {
    alias: { '@': new URL('./src', import.meta.url).pathname },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    proxy: {
      '/api': {
        target: process.env.METAWEAVE_API_ORIGIN ?? 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
})
