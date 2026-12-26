import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 前端产物输出到 web/dist，base 为 /，由 Go embed.FS 嵌入单二进制。
// 开发态下 /api 与 /site-files 代理到本机后端（后端并行开发时可按需改地址）。
export default defineConfig({
  base: '/',
  plugins: [vue()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 900
  },
  server: {
    host: '0.0.0.0',
    port: 5173,
    proxy: {
      // 面板主入口统一为 80；本地 dev 后端默认监听 80（可用 VITE_API_TARGET 覆盖）。
      '/api': { target: process.env.VITE_API_TARGET || 'http://127.0.0.1', changeOrigin: true },
      '/site-files': { target: process.env.VITE_API_TARGET || 'http://127.0.0.1', changeOrigin: true }
    }
  }
})
