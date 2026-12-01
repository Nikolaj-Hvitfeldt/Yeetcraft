import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import type { CorrectionResponse, DeathEvent, DeathEventPage } from '../../api/types'
import { ApiError, RESPONSE_SCHEMA_MISMATCH_CODE } from '../../utils/api-error'
import { queryKeys } from '../query-keys'
import { __resetOutboxSyncForTests, retryOutboxSync, syncOutbox } from './sync'
import {
  __resetWriteOutboxStoreForTests,
  findCorrectDeathEventWrite,
  getOutboxWrites,
  upsertCorrectDeathEventWrite,
  type QueueCorrectionInput,
} from './store'
import { drainOutboxSync } from '../../test/outbox-sync'
import { discardConflictedWrite, reapplyConflictedCorrection } from './resolve-conflict'
import type { CorrectDeathEventWrite } from './types'

const fetchCreateCorrection = vi.fn()

vi.mock('../../api/api', () => ({
  fetchCreateCorrection: (...args: unknown[]) => fetchCreateCorrection(...args),
  fetchSetStatsBatch: vi.fn(),
}))

vi.mock('../../utils/token', () => ({
  getAccessToken: vi.fn(() => 'test-token'),
}))

const EVENT_ID = '44444444-4444-4444-8444-444444444444'

function queueInput(overrides: Partial<QueueCorrectionInput> = {}): QueueCorrectionInput {
  return {
    eventId: EVENT_ID,
    toCategory: 'yeet',
    expectedEventRevision: 1,
    context: {
      baseCategory: 'death',
      playerId: 'p1',
      seasonId: 's1',
      dungeonId: 'd1',
      label: 'Seb · Alpha',
    },
    ...overrides,
  }
}

function correctionResponse(
  toCategory: CorrectionResponse['correction']['toCategory'],
  eventRevisionAfter: number,
): CorrectionResponse {
  return {
    correction: {
      serverEventId: EVENT_ID,
      idempotencyKey: 'k',
      actor: 'website-editor',
      fromCategory: 'death',
      toCategory,
      eventRevisionBefore: eventRevisionAfter - 1,
      eventRevisionAfter,
      appliedAt: '2026-01-01T00:00:00Z',
    },
    aggregate: {
      playerId: 'p1',
      seasonId: 's1',
      dungeonId: 'd1',
      deaths: 2,
      yeets: 1,
      totalMistakes: 3,
      revision: 4,
    },
    replayed: false,
  }
}

function freshEvent(category: DeathEvent['category'], revision: number): DeathEvent {
  return {
    serverEventId: EVENT_ID,
    category,
    revision,
    deathInstant: '2025-03-01T20:10:00.000000000Z',
    diedAt: '2025-03-01T20:10:00Z',
    ordinal: 0,
    encounterId: null,
    player: { id: 'p1', displayName: 'Seb' },
    character: { id: 'c1', name: 'Testchar A1', classKey: 'warlock' },
    season: { id: 's1', name: 'Season' },
    dungeon: { id: 'd1', name: 'Alpha', shortName: null },
    run: { id: 'r1', keystoneLevel: 12, startedAt: '2025-03-01T20:00:00Z', challengeMapId: 9001 },
    primaryCause: null,
    lastCorrection: null,
  }
}

function staleEventRevision(): ApiError {
  return new ApiError('conflict', 'API error: 409', { status: 409, code: 'stale_event_revision' })
}

function onlyWrite(): CorrectDeathEventWrite {
  const writes = getOutboxWrites()
  expect(writes).toHaveLength(1)
  const write = writes[0]
  if (write.type !== 'correct-death-event') throw new Error('expected a correction write')
  return write
}

describe('death event corrections in the outbox', () => {
  let queryClient: QueryClient

  beforeEach(async () => {
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: Number.POSITIVE_INFINITY } },
    })
    fetchCreateCorrection.mockReset()
    __resetWriteOutboxStoreForTests()
    __resetOutboxSyncForTests()
    vi.useFakeTimers()
    vi.stubGlobal('navigator', {
      ...globalThis.navigator,
      locks: { request: async (_name: string, callback: () => Promise<void>) => callback() },
    })
    const { getAccessToken } = await import('../../utils/token')
    vi.mocked(getAccessToken).mockReturnValue('test-token')
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  async function flush(promise: Promise<unknown>) {
    await vi.runAllTimersAsync()
    await promise
  }

  it('sends the queued correction with its revision and removes it on success', async () => {
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const result = await upsertCorrectDeathEventWrite(queueInput())
    expect(result.kind).toBe('queued')
    const queued = onlyWrite()

    fetchCreateCorrection.mockResolvedValueOnce(correctionResponse('yeet', 2))
    await flush(syncOutbox(queryClient))

    expect(fetchCreateCorrection).toHaveBeenCalledWith(EVENT_ID, {
      idempotencyKey: queued.payload.idempotencyKey,
      actor: 'website-editor',
      expectedEventRevision: 1,
      toCategory: 'yeet',
    })
    expect(getOutboxWrites()).toHaveLength(0)
    expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.deathEventsRoot() })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.seasonLeaders('s1') })
    expect(invalidate).toHaveBeenCalledWith({ queryKey: queryKeys.dungeonLeaderboard('s1', 'd1') })
  })

  it('writes the applied category into loaded feed pages', async () => {
    const page: DeathEventPage = { events: [freshEvent('death', 1)], nextCursor: null }
    queryClient.setQueryData(queryKeys.deathEvents({}), { pages: [page], pageParams: [undefined] })
    vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()

    await upsertCorrectDeathEventWrite(queueInput())
    fetchCreateCorrection.mockResolvedValueOnce(correctionResponse('yeet', 2))
    await flush(syncOutbox(queryClient))

    const cached = queryClient.getQueryData<{ pages: DeathEventPage[] }>(queryKeys.deathEvents({}))
    expect(cached?.pages[0].events[0]).toMatchObject({ category: 'yeet', revision: 2 })
  })

  it('retries a network failure with the same idempotency key', async () => {
    await upsertCorrectDeathEventWrite(queueInput())
    const key = onlyWrite().payload.idempotencyKey

    fetchCreateCorrection.mockRejectedValueOnce(new ApiError('network', 'Failed to fetch'))
    fetchCreateCorrection.mockResolvedValueOnce(correctionResponse('yeet', 2))
    await syncOutbox(queryClient)
    expect(onlyWrite().status).toBe('pending')
    expect(onlyWrite().nextAttemptAt).toBeGreaterThan(Date.now())

    // The backoff timer sends it again; no other trigger is needed.
    await drainOutboxSync()
    expect(fetchCreateCorrection).toHaveBeenCalledTimes(2)
    expect(fetchCreateCorrection.mock.calls[1][1].idempotencyKey).toBe(key)
    expect(getOutboxWrites()).toHaveLength(0)
  })

  it('parks a stale event revision in conflict and never resends it automatically', async () => {
    await upsertCorrectDeathEventWrite(queueInput())
    fetchCreateCorrection.mockRejectedValue(staleEventRevision())

    await flush(syncOutbox(queryClient))
    const parked = onlyWrite()
    expect(parked.status).toBe('conflict')
    expect(parked.lastError).toMatch(/reclassified on the server/)

    await flush(syncOutbox(queryClient))
    await flush(retryOutboxSync(queryClient))
    expect(fetchCreateCorrection).toHaveBeenCalledTimes(1)
    expect(onlyWrite().status).toBe('conflict')
  })

  it('treats 422 transition_not_allowed as a permanent failure', async () => {
    await upsertCorrectDeathEventWrite(queueInput())
    fetchCreateCorrection.mockRejectedValueOnce(
      new ApiError('validation', 'API error: 422', { status: 422, code: 'transition_not_allowed' }),
    )
    await flush(syncOutbox(queryClient))
    expect(onlyWrite().status).toBe('failed')
    expect(fetchCreateCorrection).toHaveBeenCalledTimes(1)
  })

  it('replaces a queued target with a new key, keeps the base revision, and cancels on the base category', async () => {
    await upsertCorrectDeathEventWrite(queueInput({ toCategory: 'yeet' }))
    const first = onlyWrite()

    await upsertCorrectDeathEventWrite(
      queueInput({ toCategory: 'ignored', expectedEventRevision: 7 }),
    )
    const second = onlyWrite()
    expect(second.payload.toCategory).toBe('ignored')
    expect(second.payload.expectedEventRevision).toBe(1)
    expect(second.payload.idempotencyKey).not.toBe(first.payload.idempotencyKey)

    const cancelled = await upsertCorrectDeathEventWrite(queueInput({ toCategory: 'death' }))
    expect(cancelled.kind).toBe('cancelled')
    expect(getOutboxWrites()).toHaveLength(0)

    const unchanged = await upsertCorrectDeathEventWrite(queueInput({ toCategory: 'death' }))
    expect(unchanged.kind).toBe('unchanged')
    expect(getOutboxWrites()).toHaveLength(0)
  })

  it('needs the editor token to queue anything', async () => {
    const { getAccessToken } = await import('../../utils/token')
    vi.mocked(getAccessToken).mockReturnValue(null)
    const result = await upsertCorrectDeathEventWrite(queueInput())
    expect(result.kind).toBe('no_access')
    expect(getOutboxWrites()).toHaveLength(0)
  })

  it('re-applies a conflict on the fresh revision with a new key', async () => {
    await upsertCorrectDeathEventWrite(queueInput({ toCategory: 'yeet' }))
    fetchCreateCorrection.mockRejectedValueOnce(staleEventRevision())
    await flush(syncOutbox(queryClient))
    const parked = onlyWrite()

    fetchCreateCorrection.mockResolvedValueOnce(correctionResponse('yeet', 4))
    const reapply = reapplyConflictedCorrection(queryClient, parked.id, async () =>
      freshEvent('ignored', 3),
    )
    await flush(reapply)
    await expect(reapply).resolves.toEqual({ ok: true, alreadyApplied: false })

    expect(fetchCreateCorrection).toHaveBeenCalledTimes(2)
    const resent = fetchCreateCorrection.mock.calls[1][1]
    expect(resent.expectedEventRevision).toBe(3)
    expect(resent.toCategory).toBe('yeet')
    expect(resent.idempotencyKey).not.toBe(parked.payload.idempotencyKey)
    expect(getOutboxWrites()).toHaveLength(0)
  })

  it('drops a conflict when the event already has the chosen category', async () => {
    await upsertCorrectDeathEventWrite(queueInput({ toCategory: 'yeet' }))
    fetchCreateCorrection.mockRejectedValueOnce(staleEventRevision())
    await flush(syncOutbox(queryClient))

    const result = await reapplyConflictedCorrection(queryClient, onlyWrite().id, async () =>
      freshEvent('yeet', 2),
    )
    expect(result).toEqual({ ok: true, alreadyApplied: true })
    expect(getOutboxWrites()).toHaveLength(0)
    expect(fetchCreateCorrection).toHaveBeenCalledTimes(1)
  })

  it('keeps the conflict with a reason when the fresh read fails', async () => {
    await upsertCorrectDeathEventWrite(queueInput())
    fetchCreateCorrection.mockRejectedValueOnce(staleEventRevision())
    await flush(syncOutbox(queryClient))

    const result = await reapplyConflictedCorrection(queryClient, onlyWrite().id, async () => {
      throw new ApiError('network', 'Failed to fetch')
    })
    expect(result).toEqual({ ok: false, reason: 'fetch_failed' })
    expect(onlyWrite().status).toBe('conflict')
    expect(onlyWrite().lastError).toMatch(/latest version/)
  })

  it('discards a conflict', async () => {
    await upsertCorrectDeathEventWrite(queueInput())
    fetchCreateCorrection.mockRejectedValueOnce(staleEventRevision())
    await flush(syncOutbox(queryClient))

    await expect(discardConflictedWrite(queryClient, onlyWrite().id)).resolves.toBe(true)
    expect(findCorrectDeathEventWrite(EVENT_ID)).toBeUndefined()
  })

  it('settles a correction the server applied but answered unreadably, without replaying it (Y3-10)', async () => {
    await upsertCorrectDeathEventWrite(queueInput())
    fetchCreateCorrection.mockRejectedValueOnce(
      new ApiError('validation', 'Invalid response', {
        status: 201,
        code: RESPONSE_SCHEMA_MISMATCH_CODE,
      }),
    )

    await flush(syncOutbox(queryClient))
    await flush(retryOutboxSync(queryClient))

    expect(getOutboxWrites()).toHaveLength(0)
    expect(fetchCreateCorrection).toHaveBeenCalledTimes(1)
  })

  it('re-bases a write changed while its request was in flight', async () => {
    await upsertCorrectDeathEventWrite(queueInput({ toCategory: 'yeet' }))
    let release: (value: CorrectionResponse) => void = () => {}
    fetchCreateCorrection.mockImplementationOnce(
      () => new Promise<CorrectionResponse>((resolve) => (release = resolve)),
    )
    const sync = syncOutbox(queryClient)
    await vi.waitFor(() => expect(onlyWrite().status).toBe('syncing'))

    await upsertCorrectDeathEventWrite(queueInput({ toCategory: 'ignored' }))
    release(correctionResponse('yeet', 2))
    await flush(sync)

    const rebased = onlyWrite()
    expect(rebased.payload.toCategory).toBe('ignored')
    expect(rebased.payload.expectedEventRevision).toBe(2)
    expect(rebased.context.baseCategory).toBe('yeet')
  })
})
