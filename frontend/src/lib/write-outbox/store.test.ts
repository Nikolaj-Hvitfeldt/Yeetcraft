import { beforeEach, describe, expect, it, vi } from 'vitest'
import { OUTBOX_QUARANTINE_STORAGE_KEY, OUTBOX_STORAGE_KEY } from './storage'
import {
  __resetWriteOutboxStoreForTests,
  findSetPlayerStatsWrite,
  getOutboxWrites,
  initWriteOutboxStore,
  removeWriteByDedupeKey,
  resetWriteForManualRetry,
  upsertSetPlayerStatsWrite,
} from './store'
import { fingerprintAccessToken } from './auth-scope'
import type { OutboxSnapshot, SetPlayerStatsWrite } from './types'

import { failNextIdbGet, idbStorage as storage } from '../../test/idb-keyval-mock'

vi.mock('../../utils/token', () => ({
  getAccessToken: vi.fn(() => 'test-token'),
}))

function storedWrites(): OutboxSnapshot['writes'] {
  return (storage.get(OUTBOX_STORAGE_KEY) as OutboxSnapshot).writes
}

const legacyWrite: SetPlayerStatsWrite = {
  id: 'w-legacy',
  type: 'set-player-stats',
  createdAt: '2026-01-01T00:00:00.000Z',
  updatedAt: '2026-01-01T00:00:00.000Z',
  attempts: 0,
  status: 'pending',
  // Older builds stored the raw write key here.
  authScope: 'test-token',
  dedupeKey: 'set-player-stats:p1:s1',
  payload: { playerId: 'p1', seasonId: 's1', stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }] },
}

describe('write outbox store', () => {
  beforeEach(() => {
    __resetWriteOutboxStoreForTests()
  })

  describe('auth scope (Y3-07)', () => {
    it('stores a fingerprint of the write key, never the key', async () => {
      await upsertSetPlayerStatsWrite(legacyWrite.payload)

      const [stored] = storedWrites()
      expect(stored.authScope).toBe(await fingerprintAccessToken('test-token'))
      expect(stored.authScope).toMatch(/^sha256:[0-9a-f]{64}$/)
      expect(JSON.stringify(storage.get(OUTBOX_STORAGE_KEY))).not.toContain('test-token')
    })

    it('replaces a raw key stored by an older build on load', async () => {
      storage.set(OUTBOX_STORAGE_KEY, { version: 1, writes: [legacyWrite] })

      await initWriteOutboxStore()

      const fingerprint = await fingerprintAccessToken('test-token')
      expect(getOutboxWrites()[0]?.authScope).toBe(fingerprint)
      expect(storedWrites()[0]?.authScope).toBe(fingerprint)
      expect(JSON.stringify(storage.get(OUTBOX_STORAGE_KEY))).not.toContain('test-token')
    })
  })

  describe('loading (Y3-09)', () => {
    it('retries init after a failed read instead of caching the failure', async () => {
      storage.set(OUTBOX_STORAGE_KEY, { version: 1, writes: [legacyWrite] })
      failNextIdbGet()

      await expect(initWriteOutboxStore()).rejects.toThrow('IndexedDB read failed')
      await initWriteOutboxStore()

      expect(getOutboxWrites()).toHaveLength(1)
    })

    it('keeps an edit queueable after a failed startup read', async () => {
      failNextIdbGet()
      await expect(initWriteOutboxStore()).rejects.toThrow()

      const write = await upsertSetPlayerStatsWrite(legacyWrite.payload)

      expect(write?.status).toBe('pending')
      expect(storedWrites()).toHaveLength(1)
    })

    it('quarantines malformed stored entries and keeps the valid ones', async () => {
      const malformed = { ...legacyWrite, id: 'w-bad', dedupeKey: 'x', payload: undefined }
      storage.set(OUTBOX_STORAGE_KEY, { version: 1, writes: [legacyWrite, malformed] })

      await initWriteOutboxStore()

      expect(getOutboxWrites().map((write) => write.id)).toEqual(['w-legacy'])
      expect(storedWrites().map((write) => write.id)).toEqual(['w-legacy'])
      expect(storage.get(OUTBOX_QUARANTINE_STORAGE_KEY)).toEqual([malformed])
    })
  })

  it('persists writes across reload', async () => {
    await upsertSetPlayerStatsWrite({
      playerId: 'p1',
      seasonId: 's1',
      stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }],
    })

    __resetWriteOutboxStoreForTests()
    await initWriteOutboxStore()

    const write = findSetPlayerStatsWrite('p1', 's1')
    expect(write?.payload.stats).toEqual([{ dungeonId: 'd1', deaths: 1, yeets: 2 }])
    expect(storage.has(OUTBOX_STORAGE_KEY)).toBe(true)
  })

  it('consolidates multiple pending stats saves into one snapshot', async () => {
    await upsertSetPlayerStatsWrite({
      playerId: 'p1',
      seasonId: 's1',
      stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }],
    })

    await upsertSetPlayerStatsWrite({
      playerId: 'p1',
      seasonId: 's1',
      stats: [{ dungeonId: 'd2', deaths: 3, yeets: 4 }],
    })

    const writes = findSetPlayerStatsWrite('p1', 's1')
    expect(writes?.payload.stats).toEqual([
      { dungeonId: 'd1', deaths: 1, yeets: 2 },
      { dungeonId: 'd2', deaths: 3, yeets: 4 },
    ])

    const snapshot = storage.get(OUTBOX_STORAGE_KEY) as { writes: unknown[] }
    expect(snapshot.writes).toHaveLength(1)
  })

  it('removes a write by dedupe key', async () => {
    await upsertSetPlayerStatsWrite({
      playerId: 'p1',
      seasonId: 's1',
      stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }],
    })

    await removeWriteByDedupeKey('set-player-stats:p1:s1')

    expect(findSetPlayerStatsWrite('p1', 's1')).toBeUndefined()
  })

  it('does not enqueue writes without write access', async () => {
    const { getAccessToken } = await import('../../utils/token')
    vi.mocked(getAccessToken).mockReturnValueOnce(null)

    const write = await upsertSetPlayerStatsWrite({
      playerId: 'p1',
      seasonId: 's1',
      stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }],
    })

    expect(write).toBeNull()
    expect(findSetPlayerStatsWrite('p1', 's1')).toBeUndefined()
  })

  it('resets only the targeted failed write for manual retry', async () => {
    const first = await upsertSetPlayerStatsWrite({
      playerId: 'p1',
      seasonId: 's1',
      stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }],
    })
    const second = await upsertSetPlayerStatsWrite({
      playerId: 'p2',
      seasonId: 's1',
      stats: [{ dungeonId: 'd1', deaths: 2, yeets: 3 }],
    })

    expect(first).not.toBeNull()
    expect(second).not.toBeNull()

    __resetWriteOutboxStoreForTests([
      { ...first!, status: 'failed', attempts: 5, lastError: 'offline' },
      { ...second!, status: 'failed', attempts: 5, lastError: 'offline' },
    ])
    await initWriteOutboxStore()

    const didReset = await resetWriteForManualRetry(first!.id)
    expect(didReset).toBe(true)

    const writes = [findSetPlayerStatsWrite('p1', 's1'), findSetPlayerStatsWrite('p2', 's1')]
    expect(writes[0]?.status).toBe('pending')
    expect(writes[0]?.attempts).toBe(0)
    expect(writes[1]?.status).toBe('failed')
  })
})
