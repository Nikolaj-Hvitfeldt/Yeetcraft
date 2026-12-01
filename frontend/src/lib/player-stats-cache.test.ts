import { describe, expect, it } from 'vitest'
import { QueryClient } from '@tanstack/react-query'
import type { PlayerStatsResponse } from '../api/types'
import {
  applyDungeonUpdates,
  applyPlayerStatsUpdatesToCache,
  applyStatRowRevisionsToCache,
  rollbackPlayerStatsUpdates,
} from './player-stats-cache'
import { queryKeys } from './query-keys'
import { applyPendingStatsWritesToQueryCache } from './write-outbox/apply-pending-to-cache'
import { __resetWriteOutboxStoreForTests } from './write-outbox/store'

const playerStats: PlayerStatsResponse = {
  player: { id: 'p1', displayName: 'Alpha', avatarUrl: null },
  season: { id: 's1', name: 'Season 1', expansion: null, isCurrent: true },
  totalDeaths: 1,
  totalYeets: 2,
  totalMistakes: 3,
  dungeons: [
    {
      dungeon: {
        id: 'd1',
        name: 'Dungeon 1',
        shortName: null,
        displayOrder: 1,
        totalDeaths: 1,
        totalYeets: 2,
        totalMistakes: 3,
      },
      deaths: 1,
      yeets: 2,
      totalMistakes: 3,
      revision: 1,
    },
  ],
}

/** Same player and dungeon (dungeons are shared across seasons), another season. */
const seasonTwoStats: PlayerStatsResponse = {
  ...playerStats,
  season: { id: 's2', name: 'Season 2', expansion: null, isCurrent: false },
}

describe('applyDungeonUpdates', () => {
  it('applies absolute dungeon stat updates and recalculates totals', () => {
    const updated = applyDungeonUpdates(playerStats, [{ dungeonId: 'd1', deaths: 4, yeets: 5 }])

    expect(updated.dungeons[0]?.deaths).toBe(4)
    expect(updated.dungeons[0]?.yeets).toBe(5)
    expect(updated.totalDeaths).toBe(4)
    expect(updated.totalYeets).toBe(5)
    expect(updated.totalMistakes).toBe(9)
  })
})

describe('cache overlays stay within one season', () => {
  function cacheWithBothSeasons() {
    const queryClient = new QueryClient()
    // By-slug keys: the current-season key has no season id, so only the
    // response says which season it holds.
    queryClient.setQueryData(queryKeys.playerStatsBySlug('alpha', undefined), playerStats)
    queryClient.setQueryData(queryKeys.playerStatsBySlug('alpha', 's2'), seasonTwoStats)
    queryClient.setQueryData(queryKeys.playerStats('p1', 's2'), seasonTwoStats)
    return queryClient
  }

  const seasonTwoEdit = {
    playerId: 'p1',
    seasonId: 's2',
    stats: [{ dungeonId: 'd1', deaths: 9, yeets: 9 }],
  }

  const slugDeaths = (queryClient: QueryClient, seasonId: string | undefined) =>
    queryClient.getQueryData<PlayerStatsResponse>(queryKeys.playerStatsBySlug('alpha', seasonId))
      ?.dungeons[0]?.deaths

  it('applies an optimistic edit only to the edited season', async () => {
    const queryClient = cacheWithBothSeasons()

    const context = await applyPlayerStatsUpdatesToCache(queryClient, seasonTwoEdit)

    expect(slugDeaths(queryClient, 's2')).toBe(9)
    expect(slugDeaths(queryClient, undefined)).toBe(1)
    expect(context.previousSlugQueries).toHaveLength(1)

    rollbackPlayerStatsUpdates(queryClient, seasonTwoEdit, context)
    expect(slugDeaths(queryClient, 's2')).toBe(1)
  })

  it('overlays a queued outbox edit only on the edited season', () => {
    const queryClient = cacheWithBothSeasons()
    __resetWriteOutboxStoreForTests([
      {
        id: 'w1',
        type: 'set-player-stats',
        createdAt: '2026-01-01T00:00:00.000Z',
        updatedAt: '2026-01-01T00:00:00.000Z',
        attempts: 0,
        status: 'pending',
        authScope: null,
        dedupeKey: 'set-player-stats:p1:s2',
        payload: seasonTwoEdit,
      },
    ])

    applyPendingStatsWritesToQueryCache(queryClient)

    expect(slugDeaths(queryClient, 's2')).toBe(9)
    expect(slugDeaths(queryClient, undefined)).toBe(1)
    expect(
      queryClient.getQueryData<PlayerStatsResponse>(queryKeys.playerStats('p1', 's2'))?.dungeons[0]
        ?.deaths,
    ).toBe(9)
  })

  it('writes returned revisions only into the saved season', () => {
    const queryClient = cacheWithBothSeasons()

    applyStatRowRevisionsToCache(queryClient, { playerId: 'p1', seasonId: 's2' }, [
      {
        playerId: 'p1',
        seasonId: 's2',
        dungeonId: 'd1',
        deaths: 9,
        yeets: 9,
        totalMistakes: 18,
        revision: 7,
      },
    ])

    const revision = (seasonId: string | undefined) =>
      queryClient.getQueryData<PlayerStatsResponse>(queryKeys.playerStatsBySlug('alpha', seasonId))
        ?.dungeons[0]?.revision
    expect(revision('s2')).toBe(7)
    expect(revision(undefined)).toBe(1)
  })
})
