import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  define: {
    // vite.config.ts injects a hash of the schema sources; tests use a fixed value.
    __QUERY_CACHE_SCHEMA_HASH__: JSON.stringify('test-schema-hash'),
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.ts', 'src/**/*.test.tsx', 'e2e/helpers/**/*.test.ts'],
  },
})
