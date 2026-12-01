import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import {
  fetchNemesisBoss,
  fetchPublicDeaths,
  fetchPublicRuns,
  type PublicEventFilters,
} from '../api/api'
import { queryKeys } from '../lib/query-keys'

/**
 * Public event views (Phase 7). GUID-free public reads under persisted roots,
 * so they work offline from the cache like the leaderboards. Pages load with
 * "Show more" (keyset cursor). No placeholder data: after a filter change the
 * previous filter's rows must not stay on screen as if they matched.
 */
export function usePublicDeaths(filters: PublicEventFilters, options: { enabled: boolean }) {
  return useInfiniteQuery({
    queryKey: queryKeys.publicDeaths(filters),
    queryFn: ({ pageParam }) => fetchPublicDeaths(filters, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) => lastPage.nextCursor ?? undefined,
    enabled: options.enabled,
  })
}

export function usePublicRuns(
  filters: Omit<PublicEventFilters, 'runId'>,
  options: { enabled: boolean },
) {
  const runFilters = {
    seasonId: filters.seasonId,
    playerId: filters.playerId,
    dungeonId: filters.dungeonId,
  }
  return useInfiniteQuery({
    queryKey: queryKeys.publicRuns(runFilters),
    queryFn: ({ pageParam }) => fetchPublicRuns(runFilters, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (lastPage) => lastPage.nextCursor ?? undefined,
    enabled: options.enabled,
  })
}

/**
 * The player's Nemesis Boss for a season, or null when they have no accepted
 * death at a catalogued boss (the card is then hidden).
 */
export function useNemesisBoss(
  playerId: string | undefined,
  seasonId: string | undefined,
  options?: { enabled?: boolean },
) {
  return useQuery({
    queryKey: queryKeys.nemesisBoss(playerId, seasonId),
    queryFn: () => {
      if (!playerId) throw new Error('Missing player id')
      return fetchNemesisBoss(playerId, seasonId)
    },
    enabled: (options?.enabled ?? true) && !!playerId && !!seasonId,
  })
}
