const PERSISTED_QUERY_ROOTS = [
  'seasons',
  'season-leaders',
  'season-dungeons',
  // GET /api/players roster: queried as `player-roster`; both names persist.
  'players',
  'player-roster',
  'player-stats',
  'player-stats-by-slug',
  'dungeon-leaderboard',
  // Public event views (Phase 7): GUID-free, so they persist for offline use.
  'public-deaths',
  'public-runs',
  'nemesis-boss',
] as const

/**
 * Editor-only review queries (Phase 5). Never persisted: the review queue
 * carries raw character GUIDs and must not land in IndexedDB.
 */
export const EDITOR_ONLY_QUERY_ROOTS = ['death-events', 'death-event', 'review-items'] as const

export type PersistedQueryRoot = (typeof PERSISTED_QUERY_ROOTS)[number]

const persistedQueryRootSet = new Set<string>(PERSISTED_QUERY_ROOTS)

export function isPersistedQueryRoot(root: string): root is PersistedQueryRoot {
  return persistedQueryRootSet.has(root)
}

export const queryKeys = {
  seasons: () => ['seasons'] as const,
  seasonLeaders: (seasonId: string | undefined) =>
    ['season-leaders', seasonId ?? 'current'] as const,
  seasonDungeons: (seasonId: string | undefined) =>
    ['season-dungeons', seasonId ?? 'current'] as const,
  playerRoster: () => ['player-roster'] as const,
  playerStats: (playerId: string | undefined, seasonId: string | undefined) =>
    ['player-stats', playerId, seasonId] as const,
  playerStatsRoot: () => ['player-stats'] as const,
  playerStatsBySlug: (playerSlug: string | undefined, seasonId: string | undefined) =>
    ['player-stats-by-slug', playerSlug, seasonId] as const,
  playerStatsBySlugRoot: () => ['player-stats-by-slug'] as const,
  dungeonLeaderboard: (seasonId: string | undefined, dungeonId: string | undefined) =>
    ['dungeon-leaderboard', seasonId, dungeonId] as const,
  dungeonLeaderboardRoot: () => ['dungeon-leaderboard'] as const,
  seasonLeadersRoot: () => ['season-leaders'] as const,
  seasonDungeonsRoot: () => ['season-dungeons'] as const,
  deathEvents: (filters: {
    seasonId?: string
    playerId?: string
    dungeonId?: string
    category?: string
  }) =>
    [
      'death-events',
      filters.seasonId ?? 'all',
      filters.playerId ?? 'all',
      filters.dungeonId ?? 'all',
      filters.category ?? 'all',
    ] as const,
  deathEventsRoot: () => ['death-events'] as const,
  deathEvent: (eventId: string) => ['death-event', eventId] as const,
  deathEventRoot: () => ['death-event'] as const,
  reviewItems: (status: string) => ['review-items', status] as const,
  reviewItemsRoot: () => ['review-items'] as const,
  publicDeaths: (filters: {
    seasonId?: string
    playerId?: string
    dungeonId?: string
    runId?: string
  }) =>
    [
      'public-deaths',
      filters.seasonId ?? 'current',
      filters.playerId ?? 'all',
      filters.dungeonId ?? 'all',
      filters.runId ?? 'all',
    ] as const,
  publicDeathsRoot: () => ['public-deaths'] as const,
  publicRuns: (filters: { seasonId?: string; playerId?: string; dungeonId?: string }) =>
    [
      'public-runs',
      filters.seasonId ?? 'current',
      filters.playerId ?? 'all',
      filters.dungeonId ?? 'all',
    ] as const,
  publicRunsRoot: () => ['public-runs'] as const,
  nemesisBoss: (playerId: string | undefined, seasonId: string | undefined) =>
    ['nemesis-boss', playerId, seasonId] as const,
  nemesisBossRoot: () => ['nemesis-boss'] as const,
}
