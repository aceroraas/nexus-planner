import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const apiTarget = process.env.NEXUS_API_URL ?? 'http://127.0.0.1:8080'

// Keep the embedded UI in cacheable pieces instead of one >500 kB chunk:
// React/router, the icon set and the markdown stack change rarely, while the
// app code changes often. Page-level lazy loading lives in App.tsx.
function manualChunks(id: string): string | undefined {
  if (!id.includes('node_modules')) return undefined
  if (id.includes('@phosphor-icons')) return 'vendor-icons'
  if (
    id.includes('react-markdown') ||
    id.includes('remark-') ||
    id.includes('micromark') ||
    id.includes('mdast') ||
    id.includes('hast') ||
    id.includes('unist') ||
    id.includes('vfile') ||
    id.includes('devlop') ||
    id.includes('property-information') ||
    id.includes('space-separated-tokens') ||
    id.includes('comma-separated-tokens') ||
    id.includes('decode-named-character-reference') ||
    id.includes('character-entities') ||
    id.includes('zwitch') ||
    id.includes('longest-streak') ||
    id.includes('ccount') ||
    id.includes('escape-string-regexp') ||
    id.includes('markdown-table') ||
    id.includes('trim-lines') ||
    id.includes('trough') ||
    id.includes('bail') ||
    id.includes('is-plain-obj')
  ) {
    return 'vendor-markdown'
  }
  if (
    id.includes('/react/') ||
    id.includes('/react-dom/') ||
    id.includes('react-router') ||
    id.includes('scheduler')
  ) {
    return 'vendor-react'
  }
  return 'vendor'
}

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: { '/api': { target: apiTarget, changeOrigin: false } },
  },
  build: {
    rollupOptions: {
      output: { manualChunks },
    },
  },
})
