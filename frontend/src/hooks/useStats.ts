import { keepPreviousData, useQuery, type QueryClient } from '@tanstack/react-query'
import {
  fetchCurrentSeasonDungeons,
  fetchDungeonLeaderboard,
  fetchPlayerStats,
  fetchPlayerStatsBySlug,
  fetchSeasonLeaders,
  fetchSeasons,
} from '../api/api'
import type { LeaderboardEntry, PlayerStatsResponse } from '../api/types'
import { queryKeys } from '../lib/query-keys'

export interface LeaderboardPlayerStats {
  playerId: string
  playerName: string
  avatarUrl: string | null
  total: number
  deaths: number
  yeets: number
}

interface QueryEnabledOptions {
  enabled?: boolean
}

export function useSeasonLeaders(seasonId?: string, options?: QueryEnabledOptions) {
  return useQuery({
    queryKey: queryKeys.seasonLeaders(seasonId),
    queryFn: () => fetchSeasonLeaders(seasonId),
    enabled: (options?.enabled ?? true) && seasonId !== undefined,
    placeholderData: keepPreviousData,
  })
}

/**
 * Player stats query (also the editor read). Each dungeon row carries the
 * optional aggregate `revision` that editors send back as `expectedRevision`.
 */
function playerStatsQueryOptions(playerId: string | undefined, seasonId: string | undefined) {
  return {
    queryKey: queryKeys.playerStats(playerId, seasonId),
    queryFn: () => {
      if (!playerId) throw new Error('Missing player id')
      if (!seasonId) throw new Error('Missing season id')
      return fetchPlayerStats(playerId, seasonId)
    },
  }
}

export function usePlayerStats(
  playerId: string | undefined,
  seasonId?: string,
  options?: QueryEnabledOptions,
) {
  return useQuery({
    ...playerStatsQueryOptions(playerId, seasonId),
    enabled: (options?.enabled ?? true) && !!playerId && !!seasonId,
    placeholderData: keepPreviousData,
  })
}

/**
 * Always hits the network (ignores cached data) and stores the result in the
 * player stats query. Used to resolve a `stale_revision` conflict against the
 * latest totals and revisions.
 */
export function fetchFreshPlayerStats(
  queryClient: QueryClient,
  playerId: string,
  seasonId: string,
): Promise<PlayerStatsResponse> {
  return queryClient.fetchQuery({ ...playerStatsQueryOptions(playerId, seasonId), staleTime: 0 })
}

export function usePlayerStatsBySlug(
  playerSlug: string | undefined,
  seasonId?: string,
  options?: QueryEnabledOptions,
) {
  return useQuery({
    queryKey: queryKeys.playerStatsBySlug(playerSlug, seasonId),
    queryFn: () => {
      if (!playerSlug) throw new Error('Missing player slug')
      if (!seasonId) throw new Error('Missing season id')
      return fetchPlayerStatsBySlug(playerSlug, seasonId)
    },
    enabled: (options?.enabled ?? true) && !!playerSlug && !!seasonId,
    placeholderData: keepPreviousData,
  })
}

export function useSeasons() {
  return useQuery({
    queryKey: queryKeys.seasons(),
    queryFn: async () => {
      const response = await fetchSeasons()
      return response.seasons
    },
  })
}

export function useCurrentSeasonDungeons(seasonId?: string, options?: QueryEnabledOptions) {
  return useQuery({
    queryKey: queryKeys.seasonDungeons(seasonId),
    queryFn: async () => {
      const response = await fetchCurrentSeasonDungeons(seasonId)
      return response.dungeons
    },
    enabled: (options?.enabled ?? true) && seasonId !== undefined,
    placeholderData: keepPreviousData,
  })
}

export function useDungeonLeaderboard(
  seasonId: string | undefined,
  dungeonId: string | undefined,
  options?: QueryEnabledOptions,
) {
  return useQuery({
    queryKey: queryKeys.dungeonLeaderboard(seasonId, dungeonId),
    queryFn: () => {
      if (!seasonId) throw new Error('Missing season id')
      if (!dungeonId) throw new Error('Missing dungeon id')
      return fetchDungeonLeaderboard(seasonId, dungeonId)
    },
    enabled: (options?.enabled ?? true) && !!seasonId && !!dungeonId,
    placeholderData: keepPreviousData,
  })
}

export function deriveLeaderboard(entries: LeaderboardEntry[]): LeaderboardPlayerStats[] {
  return entries.map((entry) => ({
    playerId: entry.playerId,
    playerName: entry.displayName,
    avatarUrl: entry.avatarUrl,
    total: entry.totalMistakes,
    deaths: entry.totalDeaths,
    yeets: entry.totalYeets,
  }))
}

export function calculateTotalStats(entries: LeaderboardEntry[]) {
  return entries.reduce(
    (totals, entry) => ({
      total: totals.total + entry.totalMistakes,
      deaths: totals.deaths + entry.totalDeaths,
      yeets: totals.yeets + entry.totalYeets,
    }),
    { total: 0, deaths: 0, yeets: 0 },
  )
}
