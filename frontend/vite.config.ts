import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { VitePWA } from 'vite-plugin-pwa'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'

const PWA_THEME_COLOR = '#0f0a04'
const PWA_BACKGROUND_COLOR = '#0f0a04'

/**
 * Persisted query cache buster: a hash of the files that define what is
 * persisted (response schemas and query keys). A deploy that changes either
 * drops caches written by older bundles; other deploys keep the offline cache.
 */
function queryCacheSchemaHash(): string {
  const hash = createHash('sha256')
  for (const file of ['src/api/schemas.ts', 'src/lib/query-keys.ts']) {
    hash.update(readFileSync(new URL(file, import.meta.url)))
  }
  return hash.digest('hex').slice(0, 16)
}

// https://vitejs.dev/config/
export default defineConfig({
  define: {
    __QUERY_CACHE_SCHEMA_HASH__: JSON.stringify(queryCacheSchemaHash()),
  },
  plugins: [
    react(),
    VitePWA({
      registerType: 'prompt',
      injectRegister: false,
      includeAssets: [
        'favicon.ico',
        'yeetcraft-app-icon-192.png',
        'yeetcraft-app-icon-512.png',
        'yeetcraft-app-icon-512-maskable.png',
        'yeetcraft-screenshot-wide.png',
        'yeetcraft-screenshot-narrow.png',
      ],
      manifest: {
        id: '/',
        name: 'YeetCraft',
        short_name: 'YeetCraft',
        description: 'Track WoW dungeon deaths and mistakes. The Hall of Shame awaits!',
        theme_color: PWA_THEME_COLOR,
        background_color: PWA_BACKGROUND_COLOR,
        display: 'standalone',
        start_url: '/',
        scope: '/',
        icons: [
          {
            src: 'yeetcraft-app-icon-192.png',
            sizes: '192x192',
            type: 'image/png',
          },
          {
            src: 'yeetcraft-app-icon-512.png',
            sizes: '512x512',
            type: 'image/png',
          },
          {
            src: 'yeetcraft-app-icon-512-maskable.png',
            sizes: '512x512',
            type: 'image/png',
            purpose: 'maskable',
          },
        ],
        screenshots: [
          {
            src: 'yeetcraft-screenshot-wide.png',
            sizes: '1280x720',
            type: 'image/png',
            form_factor: 'wide',
            label: 'YeetCraft Hall of Shame on desktop',
          },
          {
            src: 'yeetcraft-screenshot-narrow.png',
            sizes: '390x844',
            type: 'image/png',
            form_factor: 'narrow',
            label: 'YeetCraft Hall of Shame on mobile',
          },
        ],
      },
      workbox: {
        // png/ico come from includeAssets only — avoid duplicate precache entries.
        globPatterns: ['**/*.{js,css,html,svg,woff2}'],
        cleanupOutdatedCaches: true,
        navigateFallback: '/index.html',
        navigateFallbackDenylist: [/^\/api(?:\/|$)/],
        runtimeCaching: [
          {
            urlPattern: ({ url }) =>
              url.origin === self.location.origin && url.pathname.startsWith('/api/'),
            handler: 'NetworkOnly',
          },
          {
            urlPattern: ({ request, url }) =>
              url.origin === self.location.origin &&
              request.destination === 'image' &&
              /\.(?:webp|png|svg)$/i.test(url.pathname),
            handler: 'CacheFirst',
            options: {
              cacheName: 'yeetcraft-local-images',
              expiration: {
                maxEntries: 80,
                maxAgeSeconds: 60 * 60 * 24 * 30,
              },
            },
          },
          {
            urlPattern: ({ request, url }) =>
              url.origin === self.location.origin &&
              (request.destination === 'font' || /\.woff2$/i.test(url.pathname)),
            handler: 'CacheFirst',
            options: {
              cacheName: 'yeetcraft-local-fonts',
              expiration: {
                maxEntries: 20,
                maxAgeSeconds: 60 * 60 * 24 * 365,
              },
            },
          },
        ],
      },
      devOptions: {
        enabled: false,
      },
    }),
  ],
  server: {
    port: 3000,
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
  preview: {
    port: 4173,
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
})
