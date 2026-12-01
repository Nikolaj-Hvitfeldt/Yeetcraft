import { act, renderHook } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PlayerStatsResponse } from '../api/types'
import { queryKeys } from '../lib/query-keys'
import {
  __resetWriteOutboxStoreForTests,
  findSetPlayerStatsWrite,
  recordSetPlayerStatsConflict,
  upsertSetPlayerStatsWrite,
} from '../lib/write-outbox/store'
import { __resetOutboxSyncForTests } from '../lib/write-outbox/sync'
import { ApiError, RESPONSE_SCHEMA_MISMATCH_CODE, STALE_REVISION_MESSAGE } from '../utils/api-error'
import { useSetPlayerStats, type SetPlayerStatsResult } from './useSetPlayerStats'

const fetchSetStatsBatch = vi.fn()

vi.mock('../api/api', () => ({
  fetchSetStatsBatch: (...args: unknown[]) => fetchSetStatsBatch(...args),
}))

vi.mock('../utils/token', () => ({
  getAccessToken: vi.fn(() => 'test-token'),
}))

const cachedStats: PlayerStatsResponse = {
  player: { id: 'p1', displayName: 'Alpha', avatarUrl: null },
  season: { id: 's1', name: 'Season 1', expansion: null, isCurrent: true },
  totalDeaths: 1,
  totalYeets: 0,
  totalMistakes: 1,
  dungeons: [
    {
      dungeon: {
        id: 'd1',
        name: 'Dungeon 1',
        shortName: null,
        displayOrder: 1,
        totalDeaths: 1,
        totalYeets: 0,
        totalMistakes: 1,
      },
      deaths: 1,
      yeets: 0,
      totalMistakes: 1,
      revision: 4,
    },
  ],
}

const request = {
  playerId: 'p1',
  seasonId: 's1',
  stats: [{ dungeonId: 'd1', deaths: 2, yeets: 0, expectedRevision: 4 }],
}

function setup() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } },
  })
  queryClient.setQueryData(queryKeys.playerStats('p1', 's1'), cachedStats)
  vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  const { result } = renderHook(() => useSetPlayerStats(), { wrapper })
  return { queryClient, result }
}

function cachedDungeon(queryClient: QueryClient) {
  return queryClient.getQueryData<PlayerStatsResponse>(queryKeys.playerStats('p1', 's1'))
    ?.dungeons[0]
}

describe('useSetPlayerStats revision handling (ADR 002)', () => {
  beforeEach(() => {
    fetchSetStatsBatch.mockReset()
    __resetWriteOutboxStoreForTests()
    __resetOutboxSyncForTests()
  })

  it('keeps a stale online save in the outbox as a conflict and rolls back the cache', async () => {
    fetchSetStatsBatch.mockRejectedValue(
      new ApiError('conflict', 'API error: 409', { status: 409, code: 'stale_revision' }),
    )
    const { queryClient, result } = setup()

    await act(async () => {
      await result.current.mutateAsync(request).catch(() => undefined)
    })

    const write = findSetPlayerStatsWrite('p1', 's1')
    expect(write?.status).toBe('conflict')
    expect(write?.payload).toEqual(request)
    expect(write?.lastError).toBe(STALE_REVISION_MESSAGE)
    expect(cachedDungeon(queryClient)?.deaths).toBe(1)
  })

  it('rolls back optimistic totals when a retryable failure joins a write in conflict', async () => {
    await recordSetPlayerStatsConflict(
      {
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd9', deaths: 7, yeets: 7, expectedRevision: 1 }],
      },
      STALE_REVISION_MESSAGE,
    )
    fetchSetStatsBatch.mockRejectedValue(new ApiError('network', 'Failed to fetch'))
    const { queryClient, result } = setup()

    await act(async () => {
      await result.current.mutateAsync(request).catch(() => undefined)
    })

    expect(cachedDungeon(queryClient)?.deaths).toBe(1)
    const write = findSetPlayerStatsWrite('p1', 's1')
    expect(write?.status).toBe('conflict')
    expect(write?.payload.stats).toContainEqual(request.stats[0])
  })

  describe('while the browser is offline', () => {
    afterEach(() => {
      onlineManager.setOnline(true)
    })

    it('queues the save in the outbox instead of pausing the mutation', async () => {
      onlineManager.setOnline(false)
      fetchSetStatsBatch.mockRejectedValue(new ApiError('network', 'Failed to fetch'))
      const { queryClient, result } = setup()

      await act(async () => {
        await result.current.mutateAsync(request).catch(() => undefined)
      })

      expect(result.current.isPaused).toBe(false)
      expect(fetchSetStatsBatch).toHaveBeenCalled()
      const write = findSetPlayerStatsWrite('p1', 's1')
      expect(write?.status).toBe('pending')
      expect(write?.payload).toEqual(request)
      expect(cachedDungeon(queryClient)?.deaths).toBe(2)
    })
  })

  it('keeps optimistic totals when a retryable failure is queued normally', async () => {
    fetchSetStatsBatch.mockRejectedValue(new ApiError('network', 'Failed to fetch'))
    const { queryClient, result } = setup()

    await act(async () => {
      await result.current.mutateAsync(request).catch(() => undefined)
    })

    expect(cachedDungeon(queryClient)?.deaths).toBe(2)
    expect(findSetPlayerStatsWrite('p1', 's1')?.status).not.toBe('conflict')
  })

  it('stores returned revisions and keeps unrelated conflicted rows after a direct save', async () => {
    await recordSetPlayerStatsConflict(
      {
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd9', deaths: 7, yeets: 7, expectedRevision: 1 }],
      },
      STALE_REVISION_MESSAGE,
    )
    fetchSetStatsBatch.mockResolvedValue([
      {
        playerId: 'p1',
        seasonId: 's1',
        dungeonId: 'd1',
        deaths: 2,
        yeets: 0,
        totalMistakes: 2,
        revision: 5,
      },
    ])
    const { queryClient, result } = setup()

    await act(async () => {
      await result.current.mutateAsync(request)
    })

    expect(cachedDungeon(queryClient)?.revision).toBe(5)
    const write = findSetPlayerStatsWrite('p1', 's1')
    expect(write?.status).toBe('conflict')
    expect(write?.payload.stats).toEqual([
      { dungeonId: 'd9', deaths: 7, yeets: 7, expectedRevision: 1 },
    ])
  })

  describe('while an outbox write for the player × season is queued (Y3-04)', () => {
    it('joins the outbox instead of racing the queued send with the same baseline', async () => {
      await upsertSetPlayerStatsWrite({
        playerId: 'p1',
        seasonId: 's1',
        stats: [
          { dungeonId: 'd1', deaths: 5, yeets: 0, expectedRevision: 4 },
          { dungeonId: 'd9', deaths: 1, yeets: 1, expectedRevision: 2 },
        ],
      })
      fetchSetStatsBatch.mockReturnValue(new Promise(() => undefined))
      const { queryClient, result } = setup()

      let outcome: SetPlayerStatsResult | undefined
      await act(async () => {
        outcome = await result.current.mutateAsync(request)
      })

      expect(outcome?.kind).toBe('queued')
      // Every send is the merged outbox write; the edit never goes out alone.
      for (const [sent] of fetchSetStatsBatch.mock.calls) {
        expect(sent.stats).toContainEqual({
          dungeonId: 'd9',
          deaths: 1,
          yeets: 1,
          expectedRevision: 2,
        })
      }
      const write = findSetPlayerStatsWrite('p1', 's1')
      expect(write?.payload.stats).toContainEqual({
        dungeonId: 'd1',
        deaths: 2,
        yeets: 0,
        expectedRevision: 4,
      })
      expect(cachedDungeon(queryClient)?.deaths).toBe(2)
    })

    it('still saves directly when the queued write is only awaiting conflict review', async () => {
      await recordSetPlayerStatsConflict(
        {
          playerId: 'p1',
          seasonId: 's1',
          stats: [{ dungeonId: 'd9', deaths: 7, yeets: 7, expectedRevision: 1 }],
        },
        STALE_REVISION_MESSAGE,
      )
      fetchSetStatsBatch.mockResolvedValue([])
      const { result } = setup()

      let outcome: SetPlayerStatsResult | undefined
      await act(async () => {
        outcome = await result.current.mutateAsync(request)
      })

      expect(outcome?.kind).toBe('saved')
      expect(fetchSetStatsBatch).toHaveBeenCalledWith(request)
    })
  })

  it('treats a 2xx save with an unreadable body as saved, not as an error (Y3-10)', async () => {
    fetchSetStatsBatch.mockRejectedValue(
      new ApiError('validation', 'Invalid response from /api/stats/batch', {
        status: 200,
        code: RESPONSE_SCHEMA_MISMATCH_CODE,
      }),
    )
    const { queryClient, result } = setup()

    let outcome: SetPlayerStatsResult | undefined
    await act(async () => {
      outcome = await result.current.mutateAsync(request)
    })

    expect(outcome).toEqual({ kind: 'saved', rows: [] })
    expect(cachedDungeon(queryClient)?.deaths).toBe(2)
    expect(findSetPlayerStatsWrite('p1', 's1')).toBeUndefined()
    expect(queryClient.invalidateQueries).toHaveBeenCalled()
  })
})
