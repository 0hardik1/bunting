import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'

export default defineConfig({
  plugins: [svelte()],
  build: {
    target: 'safari16',
    cssMinify: true,
    reportCompressedSize: false,
  },
  server: { strictPort: false },
})
