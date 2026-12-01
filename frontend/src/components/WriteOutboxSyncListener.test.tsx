import { act, cleanup, render } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { OnlineStatusContext } from '../hooks/online-status-context'
import type { OutboxRemoteChangeListener } from '../lib/write-outbox/store'
import type { PendingWrite } from '../lib/write-outbox/types'
import { WriteOutboxSyncListener } from './WriteOutboxSyncListener'

const syncOutbox = vi.fn(async () => undefined)
let remoteListener: OutboxRemoteChangeListener | null = null

vi.mock('../lib/write-outbox/sync', () => ({
  syncOutbox: () => syncOutbox(),
}))

vi.mock('../lib/write-outbox/store', () => ({
  initWriteOutboxStore: async () => undefined,
  getOutboxWrites: () => [],
  subscribeOutboxRemoteChanges: (listener: OutboxRemoteChangeListener) => {
    remoteListener = listener
    return () => {
      remoteListener = null
    }
  },
}))

function renderListener(isOnline: boolean) {
  const queryClient = new QueryClient()
  vi.spyOn(queryClient, 'invalidateQueries').mockResolvedValue()
  render(
    <QueryClientProvider client={queryClient}>
      <OnlineStatusContext.Provider value={isOnline}>
        <WriteOutboxSyncListener />
      </OnlineStatusContext.Provider>
    </QueryClientProvider>,
  )
  return queryClient
}

describe('WriteOutboxSyncListener', () => {
  beforeEach(() => {
    syncOutbox.mockClear()
    remoteListener = null
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('syncs again when the window regains focus or becomes visible (Y3-02)', async () => {
    renderListener(true)
    await vi.waitFor(() => expect(syncOutbox).toHaveBeenCalledTimes(1))

    act(() => {
      window.dispatchEvent(new Event('focus'))
    })
    expect(syncOutbox).toHaveBeenCalledTimes(2)

    act(() => {
      document.dispatchEvent(new Event('visibilitychange'))
    })
    expect(syncOutbox).toHaveBeenCalledTimes(3)
  })

  it('does not sync on focus while offline', async () => {
    renderListener(false)

    act(() => {
      window.dispatchEvent(new Event('focus'))
    })

    expect(syncOutbox).not.toHaveBeenCalled()
  })

  it("refetches what another tab's write touched once it leaves the queue (Y3-01)", async () => {
    const queryClient = renderListener(true)
    await vi.waitFor(() => expect(remoteListener).not.toBeNull())
    const synced: PendingWrite = {
      id: 'w1',
      type: 'set-player-stats',
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
      attempts: 0,
      status: 'syncing',
      authScope: null,
      dedupeKey: 'set-player-stats:p1:s1',
      payload: {
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 1, yeets: 0 }],
      },
    }

    act(() => {
      remoteListener?.([synced], [])
    })

    expect(queryClient.invalidateQueries).toHaveBeenCalled()
  })

  it('refetches when another tab parks a queued write in conflict', async () => {
    const queryClient = renderListener(true)
    await vi.waitFor(() => expect(remoteListener).not.toBeNull())
    const queued: PendingWrite = {
      id: 'w1',
      type: 'set-player-stats',
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
      attempts: 0,
      status: 'pending',
      authScope: null,
      dedupeKey: 'set-player-stats:p1:s1',
      payload: {
        playerId: 'p1',
        seasonId: 's1',
        stats: [{ dungeonId: 'd1', deaths: 1, yeets: 0 }],
      },
    }

    act(() => {
      remoteListener?.([queued], [{ ...queued, status: 'conflict' }])
    })
    expect(queryClient.invalidateQueries).toHaveBeenCalled()

    vi.mocked(queryClient.invalidateQueries).mockClear()
    act(() => {
      remoteListener?.([queued], [{ ...queued, updatedAt: '2026-01-02T00:00:00.000Z' }])
    })
    expect(queryClient.invalidateQueries).not.toHaveBeenCalled()
  })
})
