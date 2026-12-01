/// <reference types="vite/client" />
/// <reference types="vite-plugin-pwa/client" />

interface ImportMetaEnv {
  readonly VITE_API_BASE_URL?: string
}

/** Hash of the persisted schemas and query keys, injected by vite.config.ts. */
declare const __QUERY_CACHE_SCHEMA_HASH__: string

interface ImportMeta {
  readonly env: ImportMetaEnv
}
