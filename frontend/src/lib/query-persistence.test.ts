import { describe, expect, it } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import { persistQueryClientRestore } from '@tanstack/react-query-persist-client'
import { idbStorage } from '../test/idb-keyval-mock'
import {
  isPersistedQueryKey,
  QUERY_CACHE_BUSTER,
  QUERY_CACHE_STORAGE_KEY,
  queryPersistOptions,
  shouldDehydratePersistedQuery,
} from './query-persistence'

describe('persisted cache buster', () => {
  function seedPersistedCache(buster: string) {
    const now = Date.now()
    idbStorage.set(
      QUERY_CACHE_STORAGE_KEY,
      JSON.stringify({
        buster,
        timestamp: now,
        clientState: {
          mutations: [],
          queries: [
            {
              queryKey: ['seasons'],
              queryHash: '["seasons"]',
              state: {
                data: { seasons: [] },
                dataUpdateCount: 1,
                dataUpdatedAt: now,
                error: null,
                errorUpdateCount: 0,
                errorUpdatedAt: 0,
                fetchFailureCount: 0,
                fetchFailureReason: null,
                fetchMeta: null,
                isInvalidated: false,
                status: 'success',
                fetchStatus: 'idle',
              },
            },
          ],
        },
      }),
    )
  }

  it('uses the build-injected schema hash as the buster', () => {
    expect(QUERY_CACHE_BUSTER).toBe('test-schema-hash')
    expect(queryPersistOptions.buster).toBe(QUERY_CACHE_BUSTER)
  })

  it('does not restore a cache written by a bundle with other schemas', async () => {
    seedPersistedCache('older-schema-hash')
    const queryClient = new QueryClient()

    await persistQueryClientRestore({ queryClient, ...queryPersistOptions })

    expect(queryClient.getQueryData(['seasons'])).toBeUndefined()
    expect(idbStorage.has(QUERY_CACHE_STORAGE_KEY)).toBe(false)
  })

  it('restores a cache written with the same schemas', async () => {
    seedPersistedCache(QUERY_CACHE_BUSTER)
    const queryClient = new QueryClient()

    await persistQueryClientRestore({ queryClient, ...queryPersistOptions })

    expect(queryClient.getQueryData(['seasons'])).toEqual({ seasons: [] })
  })
})

describe('query persistence allowlist', () => {
  it('allows approved read query roots', () => {
    expect(isPersistedQueryKey(['seasons'])).toBe(true)
    expect(isPersistedQueryKey(['season-leaders', 'season-1'])).toBe(true)
    expect(isPersistedQueryKey(['season-dungeons', 's1'])).toBe(true)
    expect(isPersistedQueryKey(['player-stats', 'p1', 's1'])).toBe(true)
    expect(isPersistedQueryKey(['player-stats-by-slug', 'alpha', 's1'])).toBe(true)
    expect(isPersistedQueryKey(['players'])).toBe(true)
    expect(isPersistedQueryKey(['player-roster'])).toBe(true)
    expect(isPersistedQueryKey(['dungeon-leaderboard', 's1', 'd1'])).toBe(true)
  })

  it('rejects unknown query roots', () => {
    expect(isPersistedQueryKey(['mutations'])).toBe(false)
    expect(isPersistedQueryKey([])).toBe(false)
  })

  it('dehydrates only successful allowlisted queries', () => {
    expect(
      shouldDehydratePersistedQuery({
        queryKey: ['seasons'],
        state: { status: 'success' },
      } as never),
    ).toBe(true)

    expect(
      shouldDehydratePersistedQuery({
        queryKey: ['seasons'],
        state: { status: 'error' },
      } as never),
    ).toBe(false)

    expect(
      shouldDehydratePersistedQuery({
        queryKey: ['unknown'],
        state: { status: 'success' },
      } as never),
    ).toBe(false)
  })
})
