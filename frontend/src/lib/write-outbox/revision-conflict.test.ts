import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import type { PlayerStatsResponse } from '../../api/types'
import { ApiError, STALE_REVISION_CODE, STALE_REVISION_MESSAGE } from '../../utils/api-error'
import { queryKeys } from '../query-keys'
import {
  describeQueuedStats,
  discardConflictedWrite,
  reapplyConflictedWrite,
  rebaseSetPlayerStatsPayload,
} from './resolve-conflict'
import {
  __resetWriteOutboxStoreForTests,
  findSetPlayerStatsWrite,
  getOutboxWrites,
  recordSetPlayerStatsConflict,
  removeSupersededSetPlayerStatsRows,
  resetWriteForManualRetry,
  updateWrite,
  upsertSetPlayerStatsWrite,
} from './store'
import { __resetOutboxSyncForTests, retryOutboxSync, syncOutbox } from './sync'
import { enqueueSetPlayerStatsWrite } from './enqueue'
import type { SetPlayerStatsBatchRequest } from './types'

const fetchSetStatsBatch = vi.fn()

vi.mock('../../api/api', () => ({
  fetchSetStatsBatch: (...args: unknown[]) => fetchSetStatsBatch(...args),
}))

vi.mock('idb-keyval', () => ({
  get: vi.fn(async () => undefined),
  set: vi.fn(async () => undefined),
  del: vi.fn(async () => undefined),
}))

vi.mock('../../utils/token', () => ({
  getAccessToken: vi.fn(() => 'test-token'),
}))

function staleRevisionError(): ApiError {
  return new ApiError('conflict', 'API error: 409', { status: 409, code: STALE_REVISION_CODE })
}

function freshStats(revisions: Record<string, number | undefined>): PlayerStatsResponse {
  const dungeons = Object.entries(revisions).map(([id, revision], index) => ({
    dungeon: {
      id,
      name: `Dungeon ${id}`,
      shortName: id.toUpperCase(),
      displayOrder: index,
      totalDeaths: 9,
      totalYeets: 9,
      totalMistakes: 18,
    },
    deaths: 9,
    yeets: 9,
    totalMistakes: 18,
    ...(revision === undefined ? {} : { revision }),
  }))
  return {
    player: { id: 'p1', displayName: 'Alpha', avatarUrl: null },
    season: { id: 's1', name: 'Season 1', expansion: null, isCurrent: true },
    totalDeaths: 9 * dungeons.length,
    totalYeets: 9 * dungeons.length,
    totalMistakes: 18 * dungeons.length,
    dungeons,
  }
}

const queuedEdit: SetPlayerStatsBatchRequest = {
  playerId: 'p1',
  seasonId: 's1',
  stats: [{ dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 4 }],
}

describe('stale_revision outbox handling', () => {
  let queryClient: QueryClient

  beforeEach(() => {
    queryClient = new QueryClient({
      // gcTime: fake timers would otherwise garbage-collect observer-less cache entries.
      defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } },
    })
    fetchSetStatsBatch.mockReset()
    __resetWriteOutboxStoreForTests()
    __resetOutboxSyncForTests()
    vi.useFakeTimers()
    vi.stubGlobal('navigator', {
      ...globalThis.navigator,
      locks: {
        request: async (_name: string, callback: () => Promise<void>) => callback(),
      },
    })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  async function runSync(run: () => Promise<void> = () => syncOutbox(queryClient)) {
    const promise = run()
    await vi.runAllTimersAsync()
    await promise
  }

  describe('sync', () => {
    it('sends the queued expectedRevision unchanged', async () => {
      fetchSetStatsBatch.mockResolvedValue([])
      await upsertSetPlayerStatsWrite(queuedEdit)

      await runSync()

      expect(fetchSetStatsBatch).toHaveBeenCalledWith(queuedEdit)
    })

    it('parks a stale write in conflict, keeps its payload and refetches', async () => {
      fetchSetStatsBatch.mockRejectedValue(staleRevisionError())
      await upsertSetPlayerStatsWrite(queuedEdit)
      const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries')

      await runSync()

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
      const write = findSetPlayerStatsWrite('p1', 's1')
      expect(write?.status).toBe('conflict')
      expect(write?.payload).toEqual(queuedEdit)
      expect(write?.lastError).toBe(STALE_REVISION_MESSAGE)
      expect(invalidateSpy).toHaveBeenCalledWith({
        queryKey: queryKeys.playerStats('p1', 's1'),
      })
    })

    it('never retries a conflict automatically or through retry-all', async () => {
      fetchSetStatsBatch.mockRejectedValue(staleRevisionError())
      await upsertSetPlayerStatsWrite(queuedEdit)
      await runSync()
      fetchSetStatsBatch.mockClear()

      await runSync()
      await runSync(() => retryOutboxSync(queryClient))

      expect(fetchSetStatsBatch).not.toHaveBeenCalled()
      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('conflict')
    })

    it('does not let a targeted manual retry resend a conflict', async () => {
      await recordSetPlayerStatsConflict(queuedEdit, STALE_REVISION_MESSAGE)
      const write = findSetPlayerStatsWrite('p1', 's1')

      expect(await resetWriteForManualRetry(write?.id ?? '')).toBe(false)
      await runSync(() => retryOutboxSync(queryClient, write?.id))

      expect(fetchSetStatsBatch).not.toHaveBeenCalled()
      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('conflict')
    })

    it('writes returned revisions into cached player stats after a successful sync', async () => {
      queryClient.setQueryData(queryKeys.playerStats('p1', 's1'), freshStats({ d1: 4 }))
      fetchSetStatsBatch.mockResolvedValue([
        {
          playerId: 'p1',
          seasonId: 's1',
          dungeonId: 'd1',
          deaths: 3,
          yeets: 1,
          totalMistakes: 4,
          revision: 5,
        },
      ])
      vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
      await upsertSetPlayerStatsWrite(queuedEdit)

      await runSync()

      const cached = queryClient.getQueryData<PlayerStatsResponse>(
        queryKeys.playerStats('p1', 's1'),
      )
      expect(cached?.dungeons[0]?.revision).toBe(5)
      expect(getOutboxWrites()).toHaveLength(0)
    })
  })

  describe('writes that change while a sync is in flight', () => {
    function deferFetch() {
      let resolve!: (rows: unknown[]) => void
      let reject!: (error: unknown) => void
      fetchSetStatsBatch.mockImplementationOnce(
        () =>
          new Promise((res, rej) => {
            resolve = res
            reject = rej
          }),
      )
      return {
        resolve: (rows: unknown[]) => resolve(rows),
        reject: (error: unknown) => reject(error),
      }
    }

    async function startSync() {
      const promise = syncOutbox(queryClient)
      for (let tick = 0; tick < 50; tick += 1) {
        if (findSetPlayerStatsWrite('p1', 's1')?.status === 'syncing') break
        await Promise.resolve()
      }
      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('syncing')
      // Fake timers freeze Date, so every mid-flight change below lands in the
      // same millisecond as the send. Change detection must still see it.
      return { promise }
    }

    async function finish(promise: Promise<void>) {
      await vi.runAllTimersAsync()
      await promise
    }

    beforeEach(() => {
      vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
    })

    it('never resends an older row after a direct save covered it mid-sync', async () => {
      const fetch = deferFetch()
      fetchSetStatsBatch.mockResolvedValue([])
      await upsertSetPlayerStatsWrite({
        playerId: 'p1',
        seasonId: 's1',
        stats: [
          { dungeonId: 'd1', deaths: 3, yeets: 0, expectedRevision: 4 },
          { dungeonId: 'd2', deaths: 1, yeets: 0, expectedRevision: 2 },
        ],
      })
      const { promise: sync } = await startSync()

      // Online save of d1 = 5 succeeds while the queued d1 = 3 is in flight.
      await removeSupersededSetPlayerStatsRows({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 5, yeets: 0, expectedRevision: 4 }],
      })
      fetch.reject(new ApiError('network', 'Failed to fetch'))
      await finish(sync)

      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('pending')
      await runSync()

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(2)
      expect(fetchSetStatsBatch).toHaveBeenLastCalledWith({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd2', deaths: 1, yeets: 0, expectedRevision: 2 }],
      })
    })

    it('drops rows the server accepted and rebases rows edited on top of them', async () => {
      const fetch = deferFetch()
      fetchSetStatsBatch.mockResolvedValue([])
      await upsertSetPlayerStatsWrite({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 3, yeets: 0, expectedRevision: 4 }],
      })
      const { promise: sync } = await startSync()

      // Same path as a real retryable save: queue, then ask for a sync.
      await enqueueSetPlayerStatsWrite(queryClient, {
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 6, yeets: 0, expectedRevision: 4 }],
      })
      fetch.resolve([
        {
          playerId: 'p1',
          seasonId: 's1',
          dungeonId: 'd1',
          deaths: 3,
          yeets: 0,
          totalMistakes: 3,
          revision: 5,
        },
      ])
      await finish(sync)

      // The rerun sends the newer value on top of the revision just saved.
      expect(fetchSetStatsBatch).toHaveBeenLastCalledWith({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 6, yeets: 0, expectedRevision: 5 }],
      })
      expect(getOutboxWrites()).toHaveLength(0)
    })

    it('keeps a conflict recorded mid-sync instead of making it pending', async () => {
      const fetch = deferFetch()
      await upsertSetPlayerStatsWrite(queuedEdit)
      const { promise: sync } = await startSync()

      await recordSetPlayerStatsConflict(
        {
          playerId: 'p1',
          seasonId: 's1',
          stats: [{ dungeonId: 'd2', deaths: 2, yeets: 2, expectedRevision: 1 }],
        },
        STALE_REVISION_MESSAGE,
      )
      fetch.resolve([])
      await finish(sync)

      const write = findSetPlayerStatsWrite('p1', 's1')
      expect(write?.status).toBe('conflict')
      expect(write?.payload.stats).toEqual([
        { dungeonId: 'd2', deaths: 2, yeets: 2, expectedRevision: 1 },
      ])
      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
    })

    it('parks a write in conflict on a stale 409 even if it changed mid-sync', async () => {
      const fetch = deferFetch()
      await upsertSetPlayerStatsWrite(queuedEdit)
      const { promise: sync } = await startSync()

      await upsertSetPlayerStatsWrite({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd2', deaths: 1, yeets: 1, expectedRevision: 2 }],
      })
      fetch.reject(staleRevisionError())
      await finish(sync)

      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('conflict')
      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
    })

    it('keeps a write recreated under the same key mid-sync (same version, new id)', async () => {
      const fetch = deferFetch()
      await upsertSetPlayerStatsWrite(queuedEdit)
      const { promise: sync } = await startSync()

      // A direct save covers every row (write removed), then a new edit for
      // the same player/season is queued: same dedupe key, version 0 again.
      await removeSupersededSetPlayerStatsRows(queuedEdit)
      const recreated = { ...queuedEdit, stats: [{ dungeonId: 'd3', deaths: 1, yeets: 1 }] }
      await upsertSetPlayerStatsWrite(recreated)
      fetch.resolve([])
      await finish(sync)

      const write = findSetPlayerStatsWrite('p1', 's1')
      expect(write?.payload).toEqual(recreated)
    })

    it('sends the latest payload when a write changes while an earlier one syncs', async () => {
      const fetch = deferFetch()
      fetchSetStatsBatch.mockResolvedValue([])
      await upsertSetPlayerStatsWrite(queuedEdit)
      const second = { ...queuedEdit, playerId: 'p2' }
      await upsertSetPlayerStatsWrite(second)
      const { promise: sync } = await startSync()

      // p2 sits in the running loop's snapshot; edit it before its turn.
      const edited = { ...second, stats: [{ dungeonId: 'd1', deaths: 9, yeets: 9 }] }
      await upsertSetPlayerStatsWrite(edited)
      fetch.resolve([])
      await finish(sync)

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(2)
      expect(fetchSetStatsBatch).toHaveBeenLastCalledWith({
        ...second,
        stats: [{ dungeonId: 'd1', deaths: 9, yeets: 9, expectedRevision: 4 }],
      })
      expect(getOutboxWrites()).toHaveLength(0)
    })

    it('sends a write queued while a sync loop is already running', async () => {
      const fetch = deferFetch()
      fetchSetStatsBatch.mockResolvedValue([])
      await upsertSetPlayerStatsWrite(queuedEdit)
      const { promise: sync } = await startSync()

      const other = { ...queuedEdit, playerId: 'p2' }
      await upsertSetPlayerStatsWrite(other)
      const joined = syncOutbox(queryClient)
      fetch.resolve([])
      await finish(sync)
      await joined

      expect(fetchSetStatsBatch).toHaveBeenLastCalledWith(other)
      expect(getOutboxWrites()).toHaveLength(0)
    })
  })

  describe('write version', () => {
    it('bumps on content changes but not on sync bookkeeping', async () => {
      const created = await upsertSetPlayerStatsWrite(queuedEdit)
      expect(created?.version).toBe(0)

      await upsertSetPlayerStatsWrite({
        ...queuedEdit,
        stats: [{ dungeonId: 'd2', deaths: 1, yeets: 0 }],
      })
      expect(findSetPlayerStatsWrite('p1', 's1')?.version).toBe(1)

      await updateWrite(created?.id ?? '', { status: 'syncing', attempts: 2, lastError: 'x' })
      expect(findSetPlayerStatsWrite('p1', 's1')?.version).toBe(1)
    })

    it('syncs and removes a legacy write persisted without a version', async () => {
      fetchSetStatsBatch.mockResolvedValue([])
      __resetWriteOutboxStoreForTests(
        [
          {
            id: 'legacy',
            type: 'set-player-stats',
            createdAt: '2026-01-01T00:00:00.000Z',
            updatedAt: '2026-01-01T00:00:00.000Z',
            attempts: 0,
            status: 'pending',
            authScope: 'test-token',
            dedupeKey: 'set-player-stats:p1:s1',
            payload: {
              playerId: 'p1',
              seasonId: 's1',
              stats: [{ dungeonId: 'd1', deaths: 1, yeets: 0 }],
            },
          },
        ],
        { keepInMemory: true },
      )

      await runSync()

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
      expect(getOutboxWrites()).toHaveLength(0)
    })
  })

  describe('store', () => {
    it('records a conflict for an online stale save', async () => {
      const write = await recordSetPlayerStatsConflict(queuedEdit, STALE_REVISION_MESSAGE)

      expect(write?.status).toBe('conflict')
      expect(write?.payload).toEqual(queuedEdit)
      expect(write?.lastError).toBe(STALE_REVISION_MESSAGE)
    })

    it('keeps a write in conflict when a newer edit is merged into it', async () => {
      await recordSetPlayerStatsConflict(queuedEdit, STALE_REVISION_MESSAGE)

      await upsertSetPlayerStatsWrite({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd2', deaths: 1, yeets: 1, expectedRevision: 2 }],
      })

      const write = findSetPlayerStatsWrite('p1', 's1')
      expect(write?.status).toBe('conflict')
      expect(write?.lastError).toBe(STALE_REVISION_MESSAGE)
      expect(write?.payload.stats).toEqual([
        { dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 4 },
        { dungeonId: 'd2', deaths: 1, yeets: 1, expectedRevision: 2 },
      ])
    })

    it('keeps the queued baseline revision when merging into a pending write', async () => {
      await upsertSetPlayerStatsWrite(queuedEdit)

      await upsertSetPlayerStatsWrite({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 4, yeets: 1, expectedRevision: 6 }],
      })

      expect(findSetPlayerStatsWrite('p1', 's1')?.payload.stats).toEqual([
        { dungeonId: 'd1', deaths: 4, yeets: 1, expectedRevision: 4 },
      ])
    })

    it('drops only superseded rows after a direct save and keeps the conflict', async () => {
      await recordSetPlayerStatsConflict(
        {
          ...queuedEdit,
          stats: [
            ...queuedEdit.stats,
            { dungeonId: 'd2', deaths: 2, yeets: 2, expectedRevision: 1 },
          ],
        },
        STALE_REVISION_MESSAGE,
      )

      await removeSupersededSetPlayerStatsRows({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd2', deaths: 5, yeets: 5, expectedRevision: 3 }],
      })

      const write = findSetPlayerStatsWrite('p1', 's1')
      expect(write?.status).toBe('conflict')
      expect(write?.payload.stats).toEqual(queuedEdit.stats)
    })

    it('removes the write once a direct save supersedes every row', async () => {
      await upsertSetPlayerStatsWrite(queuedEdit)

      await removeSupersededSetPlayerStatsRows(queuedEdit)

      expect(getOutboxWrites()).toHaveLength(0)
    })
  })

  describe('resolution', () => {
    it('re-bases queued totals on fresh revisions', () => {
      const rebased = rebaseSetPlayerStatsPayload(
        {
          ...queuedEdit,
          stats: [
            ...queuedEdit.stats,
            { dungeonId: 'd2', deaths: 2, yeets: 0, expectedRevision: 1 },
            { dungeonId: 'gone', deaths: 1, yeets: 1, expectedRevision: 3 },
          ],
        },
        freshStats({ d1: 7, d2: undefined }),
      )

      expect(rebased.stats).toEqual([
        { dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 7 },
        { dungeonId: 'd2', deaths: 2, yeets: 0 },
        { dungeonId: 'gone', deaths: 1, yeets: 1, expectedRevision: 3 },
      ])
    })

    it('re-apply loads fresh stats, re-queues and sends the fresh revision', async () => {
      fetchSetStatsBatch.mockResolvedValue([])
      vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
      const write = await recordSetPlayerStatsConflict(queuedEdit, STALE_REVISION_MESSAGE)
      const loadFresh = vi.fn(async () => freshStats({ d1: 9 }))

      let result: Awaited<ReturnType<typeof reapplyConflictedWrite>> | undefined
      await runSync(async () => {
        result = await reapplyConflictedWrite(queryClient, write?.id ?? '', loadFresh)
      })

      expect(result).toEqual({ ok: true })
      expect(loadFresh).toHaveBeenCalledWith('p1', 's1')
      expect(fetchSetStatsBatch).toHaveBeenCalledWith({
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 9 }],
      })
      expect(getOutboxWrites()).toHaveLength(0)
    })

    it('stays in conflict when the fresh stats cannot be loaded', async () => {
      const write = await recordSetPlayerStatsConflict(queuedEdit, STALE_REVISION_MESSAGE)

      const result = await reapplyConflictedWrite(queryClient, write?.id ?? '', async () => {
        throw new ApiError('network', 'Failed to fetch')
      })

      expect(result).toEqual({ ok: false, reason: 'fetch_failed' })
      const current = findSetPlayerStatsWrite('p1', 's1')
      expect(current?.status).toBe('conflict')
      expect(current?.payload).toEqual(queuedEdit)
      expect(current?.lastError).toContain("Couldn't load the latest stats")
      expect(fetchSetStatsBatch).not.toHaveBeenCalled()
    })

    it('goes back to conflict if the server moved on again before the re-apply landed', async () => {
      fetchSetStatsBatch.mockRejectedValue(staleRevisionError())
      vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
      const write = await recordSetPlayerStatsConflict(queuedEdit, STALE_REVISION_MESSAGE)

      await runSync(async () => {
        await reapplyConflictedWrite(queryClient, write?.id ?? '', async () =>
          freshStats({ d1: 9 }),
        )
      })

      expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
      expect(findSetPlayerStatsWrite('p1', 's1')?.status).toBe('conflict')
    })

    it('only re-applies writes that are in conflict', async () => {
      const write = await upsertSetPlayerStatsWrite(queuedEdit)
      const loadFresh = vi.fn()

      const result = await reapplyConflictedWrite(queryClient, write?.id ?? '', loadFresh)

      expect(result).toEqual({ ok: false, reason: 'not_found' })
      expect(loadFresh).not.toHaveBeenCalled()
    })

    it('discard removes the conflict and refetches server totals', async () => {
      const invalidateSpy = vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
      const write = await recordSetPlayerStatsConflict(queuedEdit, STALE_REVISION_MESSAGE)

      expect(await discardConflictedWrite(queryClient, write?.id ?? '')).toBe(true)

      expect(getOutboxWrites()).toHaveLength(0)
      expect(invalidateSpy).toHaveBeenCalledWith({
        queryKey: queryKeys.playerStats('p1', 's1'),
      })
      expect(fetchSetStatsBatch).not.toHaveBeenCalled()
    })

    it('discard ignores writes that are not in conflict', async () => {
      const write = await upsertSetPlayerStatsWrite(queuedEdit)

      expect(await discardConflictedWrite(queryClient, write?.id ?? '')).toBe(false)
      expect(getOutboxWrites()).toHaveLength(1)
    })

    it('describes queued rows with dungeon names', () => {
      expect(
        describeQueuedStats(
          [
            { dungeonId: 'd1', deaths: 1, yeets: 3 },
            { dungeonId: 'x', deaths: 0, yeets: 1 },
          ],
          freshStats({ d1: 1 }).dungeons,
        ),
      ).toEqual([
        { dungeonId: 'd1', text: 'D1: 1 death, 3 yeets' },
        { dungeonId: 'x', text: 'Unknown dungeon: 0 deaths, 1 yeet' },
      ])
    })

    it('keys lines by dungeon id so identical text cannot collide', () => {
      const lines = describeQueuedStats(
        [
          { dungeonId: 'x1', deaths: 0, yeets: 1 },
          { dungeonId: 'x2', deaths: 0, yeets: 1 },
        ],
        [],
      )

      expect(lines.map((line) => line.text)).toEqual([
        'Unknown dungeon: 0 deaths, 1 yeet',
        'Unknown dungeon: 0 deaths, 1 yeet',
      ])
      expect(new Set(lines.map((line) => line.dungeonId)).size).toBe(2)
    })
  })
})
