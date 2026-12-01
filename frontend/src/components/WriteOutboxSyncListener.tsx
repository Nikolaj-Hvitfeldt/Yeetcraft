import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useOnlineStatus } from '../hooks/online-status-context'
import { useQueryRestorePending } from '../hooks/query-restore-context'
import { applyPendingStatsWritesToQueryCache } from '../lib/write-outbox/apply-pending-to-cache'
import { invalidateCorrectionQueries } from '../lib/write-outbox/reconcile-corrections'
import { invalidateSetPlayerStatsQueries } from '../lib/write-outbox/reconcile-queries'
import { initWriteOutboxStore, subscribeOutboxRemoteChanges } from '../lib/write-outbox/store'
import { syncOutbox } from '../lib/write-outbox/sync'
import { OPTIMISTIC_WRITE_STATUSES } from '../lib/write-outbox/types'

export function WriteOutboxSyncListener() {
  const queryClient = useQueryClient()
  const isRestorePending = useQueryRestorePending()
  const isOnline = useOnlineStatus()

  useEffect(() => {
    if (isRestorePending) return

    void (async () => {
      await initWriteOutboxStore()
      applyPendingStatsWritesToQueryCache(queryClient)

      if (isOnline) {
        await syncOutbox(queryClient)
      }
    })()
  }, [isRestorePending, isOnline, queryClient])

  // Coming back to the tab: send anything still queued (e.g. after a backoff
  // that elapsed while the tab was throttled in the background).
  useEffect(() => {
    if (isRestorePending || !isOnline) return

    const syncNow = () => {
      if (document.visibilityState === 'hidden') return
      void syncOutbox(queryClient)
    }
    window.addEventListener('focus', syncNow)
    document.addEventListener('visibilitychange', syncNow)
    return () => {
      window.removeEventListener('focus', syncNow)
      document.removeEventListener('visibilitychange', syncNow)
    }
  }, [isRestorePending, isOnline, queryClient])

  // Another tab changed the outbox: show its queued edits here too, and
  // refetch what its writes touched once they stop being shown optimistically
  // (synced and removed, or parked in conflict / failed).
  useEffect(() => {
    if (isRestorePending) return

    return subscribeOutboxRemoteChanges((previous, next) => {
      applyPendingStatsWritesToQueryCache(queryClient)
      const stillOptimistic = new Set(
        next
          .filter((write) => OPTIMISTIC_WRITE_STATUSES.includes(write.status))
          .map((write) => write.id),
      )
      for (const write of previous) {
        if (!OPTIMISTIC_WRITE_STATUSES.includes(write.status)) continue
        if (stillOptimistic.has(write.id)) continue
        if (write.type === 'set-player-stats') {
          void invalidateSetPlayerStatsQueries(queryClient, write.payload)
        } else {
          void invalidateCorrectionQueries(queryClient, write.context)
        }
      }
    })
  }, [isRestorePending, queryClient])

  return null
}
