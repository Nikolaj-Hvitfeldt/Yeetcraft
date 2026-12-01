import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import { createLockManagerMock } from '../../test/navigator-locks-mock'
import { idbStorage } from '../../test/idb-keyval-mock'
import { OUTBOX_STORAGE_KEY } from './storage'
import { OUTBOX_STORE_LOCK_NAME } from './store'
import type { OutboxSnapshot, PendingWrite, SetPlayerStatsWrite } from './types'

const fetchSetStatsBatch = vi.fn()

vi.mock('../../api/api', () => ({
  fetchSetStatsBatch: (...args: unknown[]) => fetchSetStatsBatch(...args),
}))

vi.mock('../../utils/token', () => ({
  getAccessToken: () => 'test-token',
}))

type Tab = {
  store: typeof import('./store')
  sync: typeof import('./sync')
  queryClient: QueryClient
}

/**
 * A second tab: the same modules loaded again, so it has its own in-memory
 * outbox, its own sync state and its own BroadcastChannel, sharing only the
 * (mocked) IndexedDB and navigator.locks with the other tabs, like a browser.
 */
async function openTab(): Promise<Tab> {
  vi.resetModules()
  const store = await import('./store')
  const sync = await import('./sync')
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } },
  })
  vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
  await store.initWriteOutboxStore()
  return { store, sync, queryClient }
}

function storedWrites(): PendingWrite[] {
  return (idbStorage.get(OUTBOX_STORAGE_KEY) as OutboxSnapshot | undefined)?.writes ?? []
}

const editX = { playerId: 'p1', seasonId: 's1', stats: [{ dungeonId: 'd1', deaths: 1, yeets: 0 }] }
const editY = { playerId: 'p2', seasonId: 's1', stats: [{ dungeonId: 'd1', deaths: 2, yeets: 0 }] }

describe('outbox across tabs (Y3-01)', () => {
  beforeEach(() => {
    fetchSetStatsBatch.mockReset()
    vi.stubGlobal('navigator', {
      ...globalThis.navigator,
      onLine: true,
      locks: createLockManagerMock(),
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it("keeps both tabs' queued edits instead of the last tab's copy", async () => {
    const tabA = await openTab()
    const tabB = await openTab()

    await tabA.store.upsertSetPlayerStatsWrite(editX)
    await tabB.store.upsertSetPlayerStatsWrite(editY)

    const stored = storedWrites() as SetPlayerStatsWrite[]
    expect(stored.map((write) => write.payload.playerId).sort()).toEqual(['p1', 'p2'])
    expect((await tabA.store.refreshOutboxFromStorage()).length).toBe(2)
  })

  it('does not resend a write another tab already synced', async () => {
    const tabA = await openTab()
    await tabA.store.upsertSetPlayerStatsWrite(editX)
    const tabB = await openTab()
    expect(tabB.store.getOutboxWrites()).toHaveLength(1)

    fetchSetStatsBatch.mockResolvedValue([])
    await tabA.sync.syncOutbox(tabA.queryClient)
    await tabB.sync.syncOutbox(tabB.queryClient)

    expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
    expect(storedWrites()).toHaveLength(0)
    expect(tabB.store.getOutboxWrites()).toHaveLength(0)
  })

  it("does not take over another tab's in-flight write when a new tab opens", async () => {
    let releaseSend!: (rows: unknown[]) => void
    fetchSetStatsBatch.mockReturnValueOnce(
      new Promise((resolve) => {
        releaseSend = resolve
      }),
    )
    const tabA = await openTab()
    await tabA.store.upsertSetPlayerStatsWrite(editX)
    const syncA = tabA.sync.syncOutbox(tabA.queryClient)
    await vi.waitFor(() => expect(storedWrites()[0]?.status).toBe('syncing'))

    const tabC = await openTab()
    expect(storedWrites()[0]?.status).toBe('syncing')
    expect(tabC.store.getOutboxWrites()[0]?.syncLease?.owner).toBe(tabA.store.OUTBOX_TAB_ID)

    // C's sync waits for A's cross-tab sync lock, then finds nothing to send.
    const syncC = tabC.sync.syncOutbox(tabC.queryClient)
    releaseSend([])
    await Promise.all([syncA, syncC])

    expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
    expect(storedWrites()).toHaveLength(0)
  })

  it('sends a write left syncing by a tab that closed mid-send', async () => {
    const tabA = await openTab()
    const queued = await tabA.store.upsertSetPlayerStatsWrite(editX)
    idbStorage.set(OUTBOX_STORAGE_KEY, {
      version: 1,
      writes: [
        {
          ...queued,
          status: 'syncing',
          syncLease: { owner: 'closed-tab', expiresAt: Date.now() + 60_000 },
        },
      ],
    })

    fetchSetStatsBatch.mockResolvedValue([])
    const tabB = await openTab()
    await tabB.sync.syncOutbox(tabB.queryClient)

    expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
    expect(storedWrites()).toHaveLength(0)
  })

  it("reports another tab's change even when a local read already picked it up", async () => {
    const tabA = await openTab()
    await tabA.store.upsertSetPlayerStatsWrite(editX)
    const tabB = await openTab()
    const onRemoteChange = vi.fn()
    tabB.store.subscribeOutboxRemoteChanges(onRemoteChange)

    fetchSetStatsBatch.mockResolvedValue([])
    await tabA.sync.syncOutbox(tabA.queryClient)
    // B reads storage for its own reasons before A's message is handled.
    await tabB.store.refreshOutboxFromStorage()

    await vi.waitFor(() => expect(onRemoteChange).toHaveBeenCalled())
    const calls = onRemoteChange.mock.calls as Array<[PendingWrite[], PendingWrite[]]>
    expect(calls.some(([previous, next]) => previous.length === 1 && next.length === 0)).toBe(true)
  })

  it('tells other tabs about a change so they re-read the outbox', async () => {
    const tabA = await openTab()
    const tabB = await openTab()
    const onRemoteChange = vi.fn()
    tabB.store.subscribeOutboxRemoteChanges(onRemoteChange)

    await tabA.store.upsertSetPlayerStatsWrite(editX)

    await vi.waitFor(() => expect(onRemoteChange).toHaveBeenCalled())
    expect(tabB.store.getOutboxWrites()).toHaveLength(1)
    const [previous, next] = onRemoteChange.mock.calls[onRemoteChange.mock.calls.length - 1] as [
      PendingWrite[],
      PendingWrite[],
    ]
    expect(previous).toHaveLength(0)
    expect(next).toHaveLength(1)
  })

  it("does not give another tab's edit the status of a send that failed before it", async () => {
    // navigator.locks that lets the test act as another tab at an exact point:
    // its edit queues for the store lock right behind the first store-lock
    // request tab A makes after the send failed.
    const locks = createLockManagerMock()
    let onNextStoreLock: (() => void) | null = null
    vi.stubGlobal('navigator', {
      ...globalThis.navigator,
      onLine: true,
      locks: {
        request: ((name: string, callback: () => Promise<unknown>) => {
          const run = locks.request(name, callback)
          if (name === OUTBOX_STORE_LOCK_NAME && onNextStoreLock) {
            const hook = onNextStoreLock
            onNextStoreLock = null
            hook()
          }
          return run
        }) as LockManager['request'],
      },
    })

    const tabA = await openTab()
    const { ApiError } = await import('../../utils/api-error')
    const queued = await tabA.store.upsertSetPlayerStatsWrite(editX)
    expect(queued).not.toBeNull()

    const otherTabEdit = { dungeonId: 'd1', deaths: 5, yeets: 0 }
    let otherTabEdited!: Promise<unknown>
    fetchSetStatsBatch.mockImplementationOnce(async () => {
      onNextStoreLock = () => {
        // Another tab's read-modify-write of the stored outbox (what its
        // upsert does): a new edit for the same key, back to pending.
        otherTabEdited = navigator.locks.request(OUTBOX_STORE_LOCK_NAME, async () => {
          const writes = storedWrites().map((write) =>
            write.type === 'set-player-stats'
              ? {
                  ...write,
                  version: (write.version ?? 0) + 1,
                  status: 'pending' as const,
                  lastError: undefined,
                  syncLease: undefined,
                  payload: { ...write.payload, stats: [otherTabEdit] },
                }
              : write,
          )
          idbStorage.set(OUTBOX_STORAGE_KEY, { version: 1, writes })
        })
      }
      // Not retryable: the sent write would be marked failed.
      throw new ApiError('validation', 'API error: 400', { status: 400 })
    })

    await tabA.sync.syncOutbox(tabA.queryClient)
    await otherTabEdited

    const [stored] = storedWrites() as SetPlayerStatsWrite[]
    expect(stored?.payload.stats).toEqual([otherTabEdit])
    expect(stored?.status).toBe('pending')
    expect(stored?.lastError).toBeUndefined()
    expect(fetchSetStatsBatch).toHaveBeenCalledTimes(1)
  })
})
