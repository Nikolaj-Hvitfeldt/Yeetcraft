import { useMemo } from 'react'
import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query'
import {
  fetchAssignReviewCharacter,
  fetchAssignReviewDungeon,
  fetchDeathEvent,
  fetchDeathEvents,
  fetchReprocessReviewItems,
  fetchReviewQueue,
  type DeathEventFilters,
  type ReviewStatusFilter,
} from '../api/api'
import type { DeathEvent, EventCategory } from '../api/types'
import { queryKeys } from '../lib/query-keys'
import { upsertCorrectDeathEventWrite } from '../lib/write-outbox/store'
import { syncOutbox } from '../lib/write-outbox/sync'
import type { CorrectDeathEventWrite } from '../lib/write-outbox/types'
import { useWriteOutboxWrites } from './useWriteOutboxStatus'

/**
 * Editor-only review reads (Phase 5). Keys live under roots that are never
 * persisted to IndexedDB, and queries only run while the editor token is set.
 */
export function useDeathEvents(filters: DeathEventFilters, options: { enabled: boolean }) {
  return useInfiniteQuery({
    queryKey: queryKeys.deathEvents(filters),
    queryFn: ({ pageParam }) => fetchDeathEvents(filters, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) => lastPage.nextCursor ?? undefined,
    enabled: options.enabled,
    // No placeholder: after a filter change the old filter's deaths must not
    // stay on screen (with live controls) as if they matched the new one.
  })
}

export function useReviewQueue(status: ReviewStatusFilter, options: { enabled: boolean }) {
  return useQuery({
    queryKey: queryKeys.reviewItems(status),
    queryFn: () => fetchReviewQueue(status),
    enabled: options.enabled,
    placeholderData: keepPreviousData,
  })
}

/** Network read of one event for "re-apply my change" (never from cache). */
export function fetchFreshDeathEvent(
  queryClient: QueryClient,
  eventId: string,
): Promise<DeathEvent> {
  return queryClient.fetchQuery({
    queryKey: queryKeys.deathEvent(eventId),
    queryFn: () => fetchDeathEvent(eventId),
    staleTime: 0,
  })
}

/** Queued reclassifications by event id. */
export function useCorrectionWrites(): ReadonlyMap<string, CorrectDeathEventWrite> {
  const writes = useWriteOutboxWrites()
  return useMemo(() => {
    const byEvent = new Map<string, CorrectDeathEventWrite>()
    for (const write of writes) {
      if (write.type === 'correct-death-event') byEvent.set(write.payload.eventId, write)
    }
    return byEvent
  }, [writes])
}

function describeEventLabel(event: DeathEvent): string {
  return `${event.player.displayName} · ${event.dungeon.shortName ?? event.dungeon.name}`
}

/**
 * Queue a reclassification through the write outbox (offline-aware, retried,
 * conflicts parked for review) and start a sync.
 */
export function useQueueCorrection() {
  const queryClient = useQueryClient()
  return async (event: DeathEvent, toCategory: EventCategory) => {
    const result = await upsertCorrectDeathEventWrite({
      eventId: event.serverEventId,
      toCategory,
      expectedEventRevision: event.revision,
      context: {
        baseCategory: event.category,
        playerId: event.player.id,
        seasonId: event.season.id,
        dungeonId: event.dungeon.id,
        label: describeEventLabel(event),
      },
    })
    if (result.kind === 'queued') void syncOutbox(queryClient)
    return result
  }
}

async function invalidateAfterResolution(queryClient: QueryClient): Promise<void> {
  await Promise.all([
    queryClient.invalidateQueries({ queryKey: queryKeys.reviewItemsRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.deathEventsRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.seasonLeadersRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.seasonDungeonsRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.playerStatsRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.playerStatsBySlugRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.dungeonLeaderboardRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.publicDeathsRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.publicRunsRoot() }),
    queryClient.invalidateQueries({ queryKey: queryKeys.nemesisBossRoot() }),
  ])
}

export type ReviewResolutionAction =
  | { kind: 'reprocess'; itemIds: string[] }
  | { kind: 'assign-character'; itemId: string; characterId: string }
  | { kind: 'assign-dungeon'; itemId: string; dungeonId: string }

/**
 * Quarantine resolution. Online only: these change server mappings, are rare,
 * and the editor needs the outcome immediately, so they are not queued.
 */
export function useReviewResolution() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (action: ReviewResolutionAction) => {
      switch (action.kind) {
        case 'reprocess':
          return fetchReprocessReviewItems(action.itemIds)
        case 'assign-character':
          return fetchAssignReviewCharacter(action.itemId, action.characterId)
        case 'assign-dungeon':
          return fetchAssignReviewDungeon(action.itemId, action.dungeonId)
      }
    },
    networkMode: 'online',
    retry: false,
    onSettled: () => invalidateAfterResolution(queryClient),
  })
}
