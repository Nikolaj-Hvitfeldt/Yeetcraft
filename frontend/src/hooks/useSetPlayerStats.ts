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
  hasOptimisticSetPlayerStatsWrite,
  recordSetPlayerStatsConflict,
  removeSupersededSetPlayerStatsRows,
} from '../lib/write-outbox/store'
import {
  type SetPlayerStatsBatchRequest,
  type SetPlayerStatsWrite,
} from '../lib/write-outbox/types'
import {
  ApiError,
  getUserFacingErrorMessage,
  isAppliedWriteWithUnreadableResponse,
  isRetryableError,
  isStaleRevisionError,
} from '../utils/api-error'

export type { SetPlayerStatsBatchRequest }

export type SetPlayerStatsResult =
  /** Sent directly and applied. `rows` is empty when the response was unreadable. */
  | { kind: 'saved'; rows: StatRow[] }
  /** Joined the outbox, which sends it (unless it merged into a conflict). */
  | { kind: 'queued'; write: SetPlayerStatsWrite }

export function useSetPlayerStats() {
  const queryClient = useQueryClient()

  return useMutation({
    scope: {
      id: 'set-player-stats',
    },
    // TanStack's default ('online') pauses a mutation while offline, so the
    // save would wait in memory instead of reaching the outbox. Always run it:
    // offline the request fails with a network error and onError queues it.
    networkMode: 'always',
    mutationFn: async (request: SetPlayerStatsBatchRequest): Promise<SetPlayerStatsResult> => {
      // A queued or in-flight outbox write for this player × season would race
      // a direct save with the same baseline revision. Join the outbox instead:
      // the merge keeps the queued baseline and the outbox sends in order.
      if (await hasOptimisticSetPlayerStatsWrite(request.playerId, request.seasonId)) {
        const write = await enqueueSetPlayerStatsWrite(queryClient, request)
        // Same outcome as a direct save without a key: the server's 401.
        if (!write) throw new ApiError('auth', 'Unauthorized. Missing access link.')
        return { kind: 'queued', write }
      }

      try {
        return { kind: 'saved', rows: await fetchSetStatsBatch(request) }
      } catch (error) {
        // 2xx with an unexpected body: the server applied it. Treat it as
        // saved (and refetch) instead of reopening the edit for a resend.
        if (isAppliedWriteWithUnreadableResponse(error)) {
          return { kind: 'saved', rows: [] }
        }
        throw error
      }
    },
    onMutate: async (request) => {
      return applyPlayerStatsUpdatesToCache(queryClient, request)
    },
    onSuccess: async (result, request, context) => {
      if (result.kind === 'queued') {
        // Merged into a write awaiting conflict review: it will not sync, so
        // don't keep showing the new totals as if they were saving.
        if (result.write.status === 'conflict' && context) {
          rollbackPlayerStatsUpdates(queryClient, request, context)
        }
        return
      }
      applyStatRowRevisionsToCache(queryClient, request, result.rows)
      await removeSupersededSetPlayerStatsRows(request)
    },
    onError: async (error, request, context) => {
      if (isRetryableError(error)) {
        const queued = await enqueueSetPlayerStatsWrite(queryClient, request)
        // Merged into a write awaiting conflict review: it will not sync, so
        // don't keep showing the new totals as if they were saving. The edit
        // is listed in the conflict banner instead.
        if (queued?.status === 'conflict' && context) {
          rollbackPlayerStatsUpdates(queryClient, request, context)
        }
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
    onSettled: async (result, error, request) => {
      if (error && isRetryableError(error)) {
        return
      }

      if (result?.kind === 'saved') {
        await invalidateSetPlayerStatsQueries(queryClient, request)
      }
    },
  })
}
