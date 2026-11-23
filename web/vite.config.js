import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

const devHost = 'localhost:5173'
const devOrigin = `http://${devHost}`
const backend = 'http://127.0.0.1:8796'

export default defineConfig({
  plugins: [vue()],
  server: {
    host: 'localhost',
    port: 5173,
    strictPort: true,
    cors: false,
    proxy: {
      '/api/': {
        target: backend,
        changeOrigin: true,
        ws: true,
        bypass(req) {
          if (req.headers.host !== devHost || (req.headers.origin && req.headers.origin !== devOrigin)) return false
        },
        configure(proxy) {
          // Only translate the known dev origin. Go still checks Origin and CSRF.
          const translateOrigin = (out, req) => {
            if (req.headers.origin === devOrigin) out.setHeader('Origin', backend)
          }
          proxy.on('proxyReq', translateOrigin)
          proxy.on('proxyReqWs', translateOrigin)
        },
      },
    },
  },
  build: { outDir: '../internal/httpapi/ui/dist', emptyOutDir: true },
})
