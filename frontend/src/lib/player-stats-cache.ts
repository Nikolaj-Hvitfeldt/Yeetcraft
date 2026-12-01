import type { QueryClient } from '@tanstack/react-query'
import type { PlayerStatsResponse, StatRow } from '../api/types'
import type { SetPlayerStatsBatchRequest } from './write-outbox/types'
import { queryKeys } from './query-keys'

export function applyDungeonUpdates(
  playerStats: PlayerStatsResponse,
  updates: SetPlayerStatsBatchRequest['stats'],
): PlayerStatsResponse {
  const updatesByDungeonId = new Map(updates.map((update) => [update.dungeonId, update]))

  const dungeons = playerStats.dungeons.map((row) => {
    const update = updatesByDungeonId.get(row.dungeon.id)
    if (!update) return row

    return {
      ...row,
      deaths: update.deaths,
      yeets: update.yeets,
      totalMistakes: update.deaths + update.yeets,
    }
  })

  const totalDeaths = dungeons.reduce((sum, row) => sum + row.deaths, 0)
  const totalYeets = dungeons.reduce((sum, row) => sum + row.yeets, 0)

  return {
    ...playerStats,
    dungeons,
    totalDeaths,
    totalYeets,
    totalMistakes: totalDeaths + totalYeets,
  }
}

function applyRevisions(
  playerStats: PlayerStatsResponse,
  revisionsByDungeonId: ReadonlyMap<string, number>,
): PlayerStatsResponse {
  return {
    ...playerStats,
    dungeons: playerStats.dungeons.map((row) => {
      const revision = revisionsByDungeonId.get(row.dungeon.id)
      return revision === undefined ? row : { ...row, revision }
    }),
  }
}

/**
 * Write revisions returned by a successful PATCH into cached player stats, so
 * an edit made before the follow-up refetch lands is not based on the old
 * revision (which would come back as `stale_revision`).
 */
export function applyStatRowRevisionsToCache(
  queryClient: QueryClient,
  request: Pick<SetPlayerStatsBatchRequest, 'playerId' | 'seasonId'>,
  rows: readonly StatRow[],
): void {
  const revisionsByDungeonId = new Map<string, number>()
  for (const row of rows) {
    if (
      row.revision !== undefined &&
      row.playerId === request.playerId &&
      row.seasonId === request.seasonId
    ) {
      revisionsByDungeonId.set(row.dungeonId, row.revision)
    }
  }
  if (revisionsByDungeonId.size === 0) return

  const cached = getCachedPlayerStatsEntries(queryClient, request.playerId, request.seasonId)
  if (cached.byId) {
    queryClient.setQueryData(
      cached.byId.queryKey,
      applyRevisions(cached.byId.data, revisionsByDungeonId),
    )
  }
  for (const { queryKey, data } of cached.bySlug) {
    queryClient.setQueryData(queryKey, applyRevisions(data, revisionsByDungeonId))
  }
}

type PlayerStatsQueryKey = ReturnType<typeof queryKeys.playerStats>
type PlayerStatsBySlugQueryKey = ReturnType<typeof queryKeys.playerStatsBySlug>

export type CachedPlayerStatsEntries = {
  byId: { queryKey: PlayerStatsQueryKey; data: PlayerStatsResponse } | undefined
  bySlug: Array<{ queryKey: PlayerStatsBySlugQueryKey; data: PlayerStatsResponse }>
}

/**
 * Every cached player-stats response for one player × season: the by-id
 * entry and each by-slug entry. By-slug keys may omit the season (current
 * season), and dungeons are shared across seasons, so a slug entry matches
 * only when both its player and its resolved season match. Every cache
 * overlay and revision update goes through here.
 */
export function getCachedPlayerStatsEntries(
  queryClient: QueryClient,
  playerId: string,
  seasonId: string,
): CachedPlayerStatsEntries {
  const queryKey = queryKeys.playerStats(playerId, seasonId)
  const data = queryClient.getQueryData<PlayerStatsResponse>(queryKey)

  const bySlug: CachedPlayerStatsEntries['bySlug'] = []
  for (const [slugQueryKey, slugPlayerStats] of queryClient.getQueriesData<PlayerStatsResponse>({
    queryKey: queryKeys.playerStatsBySlugRoot(),
  })) {
    if (
      !slugPlayerStats ||
      slugPlayerStats.player.id !== playerId ||
      slugPlayerStats.season.id !== seasonId
    ) {
      continue
    }
    bySlug.push({ queryKey: slugQueryKey as PlayerStatsBySlugQueryKey, data: slugPlayerStats })
  }

  return { byId: data ? { queryKey, data } : undefined, bySlug }
}

/** Overlay absolute dungeon totals on every cached response for the player × season. */
export function applyDungeonUpdatesToCache(
  queryClient: QueryClient,
  request: SetPlayerStatsBatchRequest,
): CachedPlayerStatsEntries {
  const cached = getCachedPlayerStatsEntries(queryClient, request.playerId, request.seasonId)
  if (cached.byId) {
    queryClient.setQueryData(
      cached.byId.queryKey,
      applyDungeonUpdates(cached.byId.data, request.stats),
    )
  }
  for (const { queryKey, data } of cached.bySlug) {
    queryClient.setQueryData(queryKey, applyDungeonUpdates(data, request.stats))
  }
  return cached
}

export type PlayerStatsOptimisticContext = {
  previousPlayerStats: PlayerStatsResponse | undefined
  previousSlugQueries: Array<{
    queryKey: PlayerStatsBySlugQueryKey
    data: PlayerStatsResponse
  }>
}

export async function applyPlayerStatsUpdatesToCache(
  queryClient: QueryClient,
  request: SetPlayerStatsBatchRequest,
): Promise<PlayerStatsOptimisticContext> {
  await queryClient.cancelQueries({ queryKey: queryKeys.playerStatsRoot() })
  await queryClient.cancelQueries({ queryKey: queryKeys.playerStatsBySlugRoot() })

  const previous = applyDungeonUpdatesToCache(queryClient, request)
  return { previousPlayerStats: previous.byId?.data, previousSlugQueries: previous.bySlug }
}

export function rollbackPlayerStatsUpdates(
  queryClient: QueryClient,
  request: Pick<SetPlayerStatsBatchRequest, 'playerId' | 'seasonId'>,
  context: PlayerStatsOptimisticContext,
): void {
  if (context.previousPlayerStats) {
    queryClient.setQueryData(
      queryKeys.playerStats(request.playerId, request.seasonId),
      context.previousPlayerStats,
    )
  }

  for (const { queryKey, data } of context.previousSlugQueries) {
    queryClient.setQueryData(queryKey, data)
  }
}
