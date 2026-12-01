import { get, set, del } from 'idb-keyval'
import { createAsyncStoragePersister } from '@tanstack/query-async-storage-persister'
import type { Query } from '@tanstack/react-query'
import type { PersistQueryClientOptions } from '@tanstack/react-query-persist-client'
import { isPersistedQueryRoot } from './query-keys'

/**
 * IndexedDB storage key. Schema and query-key changes are handled by
 * QUERY_CACHE_BUSTER; bump the suffix only when the serialization changes.
 */
export const QUERY_CACHE_STORAGE_KEY = 'yeetcraft-query-cache-v1'

/**
 * Restored queries skip Zod (it runs on fetch only), so a cache written by a
 * bundle with other response shapes must not be restored. The build injects a
 * hash of the schema and query-key sources; the persister discards a cache
 * whose buster differs. Falls back to a fixed value where nothing is injected
 * (unit tests).
 */
export const QUERY_CACHE_BUSTER =
  typeof __QUERY_CACHE_SCHEMA_HASH__ === 'string' ? __QUERY_CACHE_SCHEMA_HASH__ : 'unversioned'

/** IndexedDB persistence TTL across sessions (see READ_QUERY_* in query-defaults.ts). */
export const QUERY_CACHE_MAX_AGE_MS = 7 * 24 * 60 * 60 * 1000

export function isPersistedQueryKey(queryKey: readonly unknown[]): boolean {
  const root = queryKey[0]
  return typeof root === 'string' && isPersistedQueryRoot(root)
}

export function shouldDehydratePersistedQuery(query: Query): boolean {
  if (query.state.status !== 'success') return false
  return isPersistedQueryKey(query.queryKey)
}

export const queryPersister = createAsyncStoragePersister({
  storage: {
    getItem: async (key) => (await get<string>(key)) ?? null,
    setItem: async (key, value) => {
      await set(key, value)
    },
    removeItem: async (key) => {
      await del(key)
    },
  },
  key: QUERY_CACHE_STORAGE_KEY,
})

/** PersistQueryClientProvider options: persisted roots only, 7-day TTL, schema buster. */
export const queryPersistOptions = {
  persister: queryPersister,
  maxAge: QUERY_CACHE_MAX_AGE_MS,
  buster: QUERY_CACHE_BUSTER,
  dehydrateOptions: {
    shouldDehydrateQuery: shouldDehydratePersistedQuery,
  },
} satisfies Omit<PersistQueryClientOptions, 'queryClient'>
