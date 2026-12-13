/// <reference types="vitest/config" />
import { fileURLToPath, URL } from 'node:url'

import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

const backend = process.env.MM_BACKEND ?? 'http://localhost:3456'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  server: {
    port: 3000,
    proxy: {
      '/api': { target: backend, changeOrigin: true },
      '/health': { target: backend, changeOrigin: true },
      '/ready': { target: backend, changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    sourcemap: false,
    rolldownOptions: {
      output: {
        // Libraries go in their own files, grouped by what changes together,
        // so an app update does not make the browser download React again.
        codeSplitting: {
          groups: [
            { name: 'react', test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/ },
            { name: 'router', test: /node_modules[\\/]react-router[\\/]/ },
            { name: 'base-ui', test: /node_modules[\\/](@base-ui|@floating-ui|tabbable)[\\/]/ },
            { name: 'data', test: /node_modules[\\/](@tanstack|zod)[\\/]/ },
            { name: 'styling', test: /node_modules[\\/](tailwind-variants|tailwind-merge|clsx)[\\/]/ },
            { name: 'vendor', test: /node_modules[\\/]/ },
            // Shared app code (design system, api, helpers) used by most
            // screens, kept in one file instead of many small ones.
            { name: 'app', test: /src[\\/](design-system|components|api|lib|hooks)[\\/]/ },
          ],
        },
      },
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    css: false,
    restoreMocks: true,
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/design-system/**', 'src/test/**', 'src/main.tsx', 'src/**/*.test.{ts,tsx}', 'src/vite-env.d.ts'],
      thresholds: {
        lines: 80,
        branches: 80,
        'src/lib/**': { lines: 90, branches: 90 },
        'src/api/**': { lines: 90, branches: 90 },
      },
    },
  },
})
