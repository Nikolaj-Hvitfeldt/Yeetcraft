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

  const queryKey = queryKeys.playerStats(request.playerId, request.seasonId)
  const cached = queryClient.getQueryData<PlayerStatsResponse>(queryKey)
  if (cached) {
    queryClient.setQueryData(queryKey, applyRevisions(cached, revisionsByDungeonId))
  }

  for (const [slugQueryKey, slugPlayerStats] of queryClient.getQueriesData<PlayerStatsResponse>({
    queryKey: queryKeys.playerStatsBySlugRoot(),
  })) {
    if (
      !slugPlayerStats ||
      slugPlayerStats.player.id !== request.playerId ||
      slugPlayerStats.season.id !== request.seasonId
    ) {
      continue
    }
    queryClient.setQueryData(slugQueryKey, applyRevisions(slugPlayerStats, revisionsByDungeonId))
  }
}

type PlayerStatsBySlugQueryKey = ReturnType<typeof queryKeys.playerStatsBySlug>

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
  const queryKey = queryKeys.playerStats(request.playerId, request.seasonId)

  await queryClient.cancelQueries({ queryKey: queryKeys.playerStatsRoot() })
  await queryClient.cancelQueries({ queryKey: queryKeys.playerStatsBySlugRoot() })

  const previousPlayerStats = queryClient.getQueryData<PlayerStatsResponse>(queryKey)
  const previousSlugQueries: PlayerStatsOptimisticContext['previousSlugQueries'] = []

  if (previousPlayerStats) {
    queryClient.setQueryData<PlayerStatsResponse>(
      queryKey,
      applyDungeonUpdates(previousPlayerStats, request.stats),
    )
  }

  for (const [slugQueryKey, slugPlayerStats] of queryClient.getQueriesData<PlayerStatsResponse>({
    queryKey: queryKeys.playerStatsBySlugRoot(),
  })) {
    if (!slugPlayerStats || slugPlayerStats.player.id !== request.playerId) continue

    previousSlugQueries.push({
      queryKey: slugQueryKey as PlayerStatsBySlugQueryKey,
      data: slugPlayerStats,
    })
    queryClient.setQueryData(slugQueryKey, applyDungeonUpdates(slugPlayerStats, request.stats))
  }

  return { previousPlayerStats, previousSlugQueries }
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
