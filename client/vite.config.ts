import { defineConfig, type UserConfig } from 'vite'
import type { TestUserConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import { resolve } from 'path'

const devApiTarget = process.env.RPBOX_DEV_API_TARGET || 'http://127.0.0.1:9010'

const config: UserConfig & { test: TestUserConfig } = {
  plugins: [vue()],
  resolve: {
    // Release builds install dependencies only in client. Shared components
    // need the same runtime and injection keys as the desktop application.
    dedupe: ['vue', 'vue-i18n', 'pinia'],
    alias: {
      '@': resolve(__dirname, 'src'),
      '@shared': resolve(__dirname, '../shared'),
    },
  },
  clearScreen: false,
  server: {
    host: '127.0.0.1',
    port: 3102,
    strictPort: true,
    proxy: {
      '/api': {
        target: devApiTarget,
        changeOrigin: true,
      },
      '/uploads': {
        target: devApiTarget,
        changeOrigin: true,
      },
      '/releases': {
        target: devApiTarget,
        changeOrigin: true,
      },
      '/emotes': {
        target: devApiTarget,
        changeOrigin: true,
      },
    },
  },
  envPrefix: ['VITE_'],
  test: {
    globals: true,
    environment: 'happy-dom',
  },
}

export default defineConfig(config)
