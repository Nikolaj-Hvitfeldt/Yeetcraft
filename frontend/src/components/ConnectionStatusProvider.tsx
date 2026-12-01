import { useCallback, useMemo, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useLocation } from 'react-router-dom'
import { useOnlineStatus } from '../hooks/online-status-context'
import { useQueryRestorePending } from '../hooks/query-restore-context'
import { useConnectionTimingSignals } from '../hooks/usePageConnectionState'
import { useWriteOutboxWrites } from '../hooks/useWriteOutboxStatus'
import { useWriteAccess } from '../hooks/useWriteAccess'
import {
  ConnectionRefreshRegistrarContext,
  ConnectionStatusContext,
  ConnectionStatusRegistrarContext,
  usePageConnectionRegistrar,
  type PageConnectionRegistration,
} from '../hooks/connection-status-context'
import { isBackgroundRefreshConnectionState } from '../lib/connection-state'
import { getPageConnectionResults } from '../lib/page-connection'
import { retryOutboxSync } from '../lib/write-outbox/sync'
import type { PendingWrite } from '../lib/write-outbox/types'
import { REVIEW_PATH } from '../utils/routes'

/** Writes not already surfaced by the current page's local sync status. */
function getGlobalOutboxWrites(
  writes: readonly PendingWrite[],
  localOutboxScope?: { playerId: string; seasonId: string },
  isReviewPage = false,
): readonly PendingWrite[] {
  return writes.filter((write) => {
    // The Review page shows every queued reclassification next to its death.
    if (write.type === 'correct-death-event') return !isReviewPage
    if (!localOutboxScope) return true

    return !(
      write.payload.playerId === localOutboxScope.playerId &&
      write.payload.seasonId === localOutboxScope.seasonId
    )
  })
}

const DEFAULT_PAGE_INPUT: PageConnectionRegistration = {
  hasCachedData: false,
  isFetching: false,
  isPending: false,
  isError: false,
}

export function ConnectionStatusProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const [pageInput, setPageInput] = useState<PageConnectionRegistration | null>(null)
  const [isPageRefreshing, setIsPageRefreshing] = useState(false)
  const registerPageConnection = usePageConnectionRegistrar(setPageInput)
  const registerPageRefresh = useCallback((isRefreshing: boolean) => {
    setIsPageRefreshing(isRefreshing)
  }, [])
  const outboxWrites = useWriteOutboxWrites()
  const canWrite = useWriteAccess()
  const isOnline = useOnlineStatus()
  const isRestorePending = useQueryRestorePending()
  const hasCachedData = pageInput?.hasCachedData ?? DEFAULT_PAGE_INPUT.hasCachedData
  const isFetching = pageInput?.isFetching ?? DEFAULT_PAGE_INPUT.isFetching
  const isPending = pageInput?.isPending ?? DEFAULT_PAGE_INPUT.isPending
  const isError = pageInput?.isError ?? DEFAULT_PAGE_INPUT.isError
  const hasRecoverableError = pageInput?.hasRecoverableError ?? false
  const localOutboxScope = pageInput?.localOutboxScope
  const isReviewPage = useLocation().pathname === REVIEW_PATH
  const isFetchActive = isFetching || isPending

  const { slowFetch, justReconnected } = useConnectionTimingSignals(isOnline, isFetchActive)

  const pageResults = useMemo(
    () =>
      getPageConnectionResults(
        {
          hasCachedData,
          isFetching,
          isPending,
          isError,
          hasRecoverableError,
        },
        {
          isOnline,
          isRestorePending,
          slowFetch,
          justReconnected,
        },
      ),
    [
      hasCachedData,
      isFetching,
      isPending,
      isError,
      hasRecoverableError,
      isOnline,
      isRestorePending,
      slowFetch,
      justReconnected,
    ],
  )

  const handleOutboxRetry = useCallback(() => {
    void retryOutboxSync(queryClient)
  }, [queryClient])

  // One outbox subscription, split by status. `outboxWrites` is subscription
  // state, so this only recomputes when the outbox or page scope changes.
  const { globalFailedWrites, globalConflictedWrites } = useMemo(() => {
    if (!canWrite) return { globalFailedWrites: [], globalConflictedWrites: [] }
    const unscoped = getGlobalOutboxWrites(outboxWrites, localOutboxScope, isReviewPage)
    return {
      globalFailedWrites: unscoped.filter((write) => write.status === 'failed'),
      globalConflictedWrites: unscoped.filter((write) => write.status === 'conflict'),
    }
  }, [canWrite, outboxWrites, localOutboxScope, isReviewPage])

  const bannerContent = useMemo(() => {
    if (globalFailedWrites.length > 0) {
      return {
        message: "Couldn't sync changes",
        showRetry: true,
      }
    }

    // Conflicts are resolved on the player's profile (re-apply or discard);
    // a global retry would resend stale data, so none is offered here.
    if (globalConflictedWrites.length > 0) {
      const statsConflict = globalConflictedWrites.some(
        (write) => write.type === 'set-player-stats',
      )
      return {
        message: statsConflict
          ? 'A saved edit conflicts with newer stats. Open that player’s profile to review it.'
          : 'A saved reclassification conflicts with a newer change. Open the Review page to resolve it.',
        showRetry: false,
      }
    }

    if (isPageRefreshing && isBackgroundRefreshConnectionState(pageResults.connectionState)) {
      return null
    }

    return pageResults.bannerContent
  }, [
    globalFailedWrites.length,
    globalConflictedWrites,
    isPageRefreshing,
    pageResults.bannerContent,
    pageResults.connectionState,
  ])

  const onRetry = useMemo(() => {
    if (globalFailedWrites.length > 0) {
      return handleOutboxRetry
    }

    return pageInput?.onRetry
  }, [globalFailedWrites.length, handleOutboxRetry, pageInput?.onRetry])

  const contextValue = useMemo(
    () => ({
      bannerContent,
      onRetry,
      loadingMessage: pageResults.loadingMessage,
      showOfflineNoCache: pageResults.showOfflineNoCache,
    }),
    [bannerContent, onRetry, pageResults.loadingMessage, pageResults.showOfflineNoCache],
  )

  return (
    <ConnectionStatusContext.Provider value={contextValue}>
      <ConnectionStatusRegistrarContext.Provider value={registerPageConnection}>
        <ConnectionRefreshRegistrarContext.Provider value={registerPageRefresh}>
          {children}
        </ConnectionRefreshRegistrarContext.Provider>
      </ConnectionStatusRegistrarContext.Provider>
    </ConnectionStatusContext.Provider>
  )
}
