import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    restoreMocks: true,
    onConsoleLog(log) {
      // useLiveKitRoom emits verbose [LiveKit] debug traces; keep test output focused.
      return !log.startsWith('[LiveKit]')
    },
  },
})
