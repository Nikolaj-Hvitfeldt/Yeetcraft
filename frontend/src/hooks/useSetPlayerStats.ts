import { useMutation, useQueryClient } from '@tanstack/react-query'
import { fetchSetStatsBatch } from '../api/api'
import type { StatRow } from '../api/types'
import {
  applyPlayerStatsUpdatesToCache,
  applyStatRowRevisionsToCache,
  rollbackPlayerStatsUpdates,
} from '../lib/player-stats-cache'
import { invalidateSetPlayerStatsQueries } from '../lib/write-outbox/reconcile-queries'
import { enqueueSetPlayerStatsWrite } from '../lib/write-outbox/enqueue'
import {
  recordSetPlayerStatsConflict,
  removeSupersededSetPlayerStatsRows,
} from '../lib/write-outbox/store'
import { type SetPlayerStatsBatchRequest } from '../lib/write-outbox/types'
import {
  getUserFacingErrorMessage,
  isRetryableError,
  isStaleRevisionError,
} from '../utils/api-error'

export type { SetPlayerStatsBatchRequest }

export function useSetPlayerStats() {
  const queryClient = useQueryClient()

  return useMutation({
    scope: {
      id: 'set-player-stats',
    },
    mutationFn: async (request: SetPlayerStatsBatchRequest): Promise<StatRow[]> => {
      return fetchSetStatsBatch(request)
    },
    onMutate: async (request) => {
      return applyPlayerStatsUpdatesToCache(queryClient, request)
    },
    onSuccess: async (data, request) => {
      applyStatRowRevisionsToCache(queryClient, request, data)
      await removeSupersededSetPlayerStatsRows(request)
    },
    onError: async (error, request, context) => {
      if (isRetryableError(error)) {
        await enqueueSetPlayerStatsWrite(queryClient, request)
        return
      }

      if (context) {
        rollbackPlayerStatsUpdates(queryClient, request, context)
      }

      if (isStaleRevisionError(error)) {
        // Keep the edit for review in the outbox instead of dropping it, and
        // refetch so the user sees the newer server totals.
        await recordSetPlayerStatsConflict(request, getUserFacingErrorMessage(error))
        await invalidateSetPlayerStatsQueries(queryClient, request)
      }
    },
    onSettled: async (data, error, request) => {
      if (error && isRetryableError(error)) {
        return
      }

      if (data) {
        await invalidateSetPlayerStatsQueries(queryClient, request)
      }
    },
  })
}
