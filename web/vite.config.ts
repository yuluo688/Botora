import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

const devHost = 'localhost:5173'
const devOrigin = `http://${devHost}`
const backend = 'http://127.0.0.1:8796'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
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
          if (req.headers.host !== devHost || (req.headers.origin && req.headers.origin !== devOrigin)) {
            return false
          }
          return undefined
        },
        configure(proxy) {
          // Only translate the known dev origin. Go still checks Origin and CSRF.
          const translateOrigin = (out: { setHeader: (name: string, value: string) => void }, req: { headers: { origin?: string } }) => {
            if (req.headers.origin === devOrigin) {
              out.setHeader('Origin', backend)
            }
          }
          proxy.on('proxyReq', translateOrigin)
          proxy.on('proxyReqWs', translateOrigin)
        },
      },
    },
  },
  build: {
    target: 'es2022',
    outDir: '../internal/httpapi/ui/dist',
    emptyOutDir: true,
  },
})
