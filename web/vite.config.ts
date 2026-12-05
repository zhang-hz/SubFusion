import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发期通过 Vite 代理把管理 API 转到 Go 服务；运行期由 Go 直接提供 web/dist。
const apiTarget = process.env.VITE_API_TARGET ?? 'http://127.0.0.1:8080'

export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      '/api': { target: apiTarget, changeOrigin: false },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
  },
})
