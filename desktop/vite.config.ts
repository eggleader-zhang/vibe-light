import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ command }) => ({
  root: fileURLToPath(new URL('./renderer/', import.meta.url)),
  base: './',
  plugins: [
    react(),
    {
      name: 'vibe-content-security-policy',
      transformIndexHtml() {
        const policy = command === 'serve'
          ? "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self' ws://127.0.0.1:*"
          : "default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'none'"
        return [{ tag: 'meta', attrs: {
          'http-equiv': 'Content-Security-Policy',
          content: policy + "; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'none'; frame-src 'none'",
        }, injectTo: 'head-prepend' }]
      },
    },
  ],
  server: { host: '127.0.0.1' },
  build: {
    outDir: fileURLToPath(new URL('./dist/renderer/', import.meta.url)),
    emptyOutDir: true,
  },
}))
