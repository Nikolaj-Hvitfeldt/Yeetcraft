import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import { ApiError, RESPONSE_SCHEMA_MISMATCH_CODE, STALE_REVISION_CODE } from '../../utils/api-error'
import {
  __resetOutboxSyncForTests,
  __waitForOutboxSyncIdleForTests,
  getRetryDelayMs,
  syncOutbox,
} from './sync'
import {
  __resetWriteOutboxStoreForTests,
  findSetPlayerStatsWrite,
  getOutboxWrites,
  removeWriteByDedupeKey,
  upsertSetPlayerStatsWrite,
} from './store'
import type { SetPlayerStatsWrite } from './types'
import { getAccessToken } from '../../utils/token'

const fetchSetStatsBatch = vi.fn()

vi.mock('../../api/api', () => ({
  fetchSetStatsBatch: (...args: unknown[]) => fetchSetStatsBatch(...args),
}))

vi.mock('../../utils/token', () => ({
  getAccessToken: vi.fn(() => 'test-token'),
}))

const editP1 = {
  playerId: 'p1',
  seasonId: 's1',
  stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }],
}
const editP2 = {
  playerId: 'p2',
  seasonId: 's1',
  stats: [{ dungeonId: 'd1', deaths: 3, yeets: 4 }],
}

function stubNavigator(onLine: boolean) {
  vi.stubGlobal('navigator', {
    ...globalThis.navigator,
    onLine,
    locks: {
      request: async (_name: string, callback: () => Promise<void>) => callback(),
    },
  })
}

describe('outbox sync scheduling and settling', () => {
  let queryClient: QueryClient

  beforeEach(() => {
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } },
    })
    vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
    fetchSetStatsBatch.mockReset()
    vi.mocked(getAccessToken).mockReturnValue('test-token')
    __resetWriteOutboxStoreForTests()
    __resetOutboxSyncForTests()
    vi.useFakeTimers()
    stubNavigator(true)
  })

  afterEach(() => {
    __resetOutboxSyncForTests()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  describe('retry backoff (Y3-02)', () => {
    it('retries a retryable failure on its own once the backoff elapses', async () => {
      fetchSetStatsBatch.mockRejectedValueOnce(new ApiError('timeout', 'Request timed out'))
      fetchSetStatsBatch.mockResolvedValueOnce([])
      await upsertSetPlayerStatsWrite(editP1)

      await syncOutbox(queryClient)
      const backedOff = findSetPlayerStatsWrite('p1', 's1')
      expect(backedOff?.status).toBe('pending')
      expect(backedOff?.attempts).toBe(1)
      expect(backedOff?.nextAttemptAt).toBe(Date.now() + getRetryDelayMs(1))

      // Nothing else triggers a sync: no reconnect, no edit, no manual retry.
      await vi.advanceTimersByTimeAsync(getRetryDelayMs(1) - 1)
      await __waitForOutboxSyncIdleForTests()
      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)

      await vi.advanceTimersByTimeAsync(1)
      await __waitForOutboxSyncIdleForTests()
      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(2)
      expect(getOutboxWrites()).toHaveLength(0)
    })

    it('does not resend a backed-off write early on another trigger', async () => {
      fetchSetStatsBatch.mockRejectedValue(new ApiError('network', 'Failed to fetch'))
      await upsertSetPlayerStatsWrite(editP1)

      await syncOutbox(queryClient)
      await syncOutbox(queryClient)

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
    })

    it('does not hold up other queued writes while one backs off', async () => {
      fetchSetStatsBatch.mockImplementation(async (payload: { playerId: string }) => {
        if (payload.playerId === 'p1') throw new ApiError('server', 'API error: 503')
        return []
      })
      await upsertSetPlayerStatsWrite(editP1)
      await upsertSetPlayerStatsWrite(editP2)

      // Resolves without advancing fake timers: nothing sleeps inside the loop.
      await syncOutbox(queryClient)

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(2)
      expect(findSetPlayerStatsWrite('p2', 's1')).toBeUndefined()
      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('pending')
    })

    it('does not spin on a due write it cannot send (no access link)', async () => {
      fetchSetStatsBatch.mockRejectedValueOnce(new ApiError('network', 'Failed to fetch'))
      await upsertSetPlayerStatsWrite(editP1)
      await syncOutbox(queryClient)
      vi.mocked(getAccessToken).mockReturnValue(null)

      await vi.advanceTimersByTimeAsync(getRetryDelayMs(1))
      await __waitForOutboxSyncIdleForTests()
      await vi.advanceTimersByTimeAsync(60_000)
      await __waitForOutboxSyncIdleForTests()

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
      expect(vi.getTimerCount()).toBe(0)
      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('pending')
    })

    it('leaves the retry to the reconnect while the browser is offline', async () => {
      fetchSetStatsBatch.mockRejectedValueOnce(new ApiError('network', 'Failed to fetch'))
      await upsertSetPlayerStatsWrite(editP1)
      await syncOutbox(queryClient)
      stubNavigator(false)

      await vi.advanceTimersByTimeAsync(getRetryDelayMs(1))
      await __waitForOutboxSyncIdleForTests()

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
    })
  })

  describe('applied writes with an unreadable response (Y3-10)', () => {
    it('removes the write and refetches instead of marking it failed', async () => {
      fetchSetStatsBatch.mockRejectedValueOnce(
        new ApiError('validation', 'Invalid response from /api/stats/batch', {
          status: 200,
          code: RESPONSE_SCHEMA_MISMATCH_CODE,
        }),
      )
      await upsertSetPlayerStatsWrite(editP1)

      await syncOutbox(queryClient)
      await syncOutbox(queryClient)

      expect(getOutboxWrites()).toHaveLength(0)
      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
      expect(queryClient.invalidateQueries).toHaveBeenCalled()
    })

    it('still fails a write whose 2xx body is not JSON at all', async () => {
      fetchSetStatsBatch.mockRejectedValueOnce(
        new ApiError('validation', 'Invalid JSON from /api/stats/batch', { status: 200 }),
      )
      await upsertSetPlayerStatsWrite(editP1)

      await syncOutbox(queryClient)

      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('failed')
    })
  })

  describe('revision conflict ownership (Y3-11)', () => {
    it('does not park a write created under the same key mid-flight in conflict', async () => {
      let rejectSend!: (error: unknown) => void
      fetchSetStatsBatch.mockReturnValueOnce(
        new Promise((_resolve, reject) => {
          rejectSend = reject
        }),
      )
      await upsertSetPlayerStatsWrite(editP1)
      const sent = findSetPlayerStatsWrite('p1', 's1') as SetPlayerStatsWrite

      const sync = syncOutbox(queryClient)
      await vi.waitFor(() => expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('syncing'))

      // A direct save removed every queued row, then a new offline edit
      // created a fresh write under the same dedupe key.
      await removeWriteByDedupeKey(sent.dedupeKey)
      const replacement = await upsertSetPlayerStatsWrite({
        ...editP1,
        stats: [{ dungeonId: 'd2', deaths: 5, yeets: 0 }],
      })
      fetchSetStatsBatch.mockResolvedValue([])

      rejectSend(
        new ApiError('conflict', 'API error: 409', { status: 409, code: STALE_REVISION_CODE }),
      )
      await sync
      await __waitForOutboxSyncIdleForTests()

      const current = findSetPlayerStatsWrite('p1', 's1')
      expect(current?.status).not.toBe('conflict')
      expect(current?.id === undefined || current.id === replacement?.id).toBe(true)
    })
  })
})
