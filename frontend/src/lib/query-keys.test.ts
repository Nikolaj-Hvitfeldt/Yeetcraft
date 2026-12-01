import { describe, expect, it } from 'vitest'
import { EDITOR_ONLY_QUERY_ROOTS, isPersistedQueryRoot, queryKeys } from './query-keys'

describe('queryKeys', () => {
  it('builds stable read query keys', () => {
    expect(queryKeys.seasons()).toEqual(['seasons'])
    expect(queryKeys.seasonLeaders(undefined)).toEqual(['season-leaders', 'current'])
    expect(queryKeys.seasonLeaders('s1')).toEqual(['season-leaders', 's1'])
    expect(queryKeys.playerStats('p1', 's1')).toEqual(['player-stats', 'p1', 's1'])
    expect(queryKeys.playerRoster()).toEqual(['player-roster'])
    expect(queryKeys.playerStatsBySlug('alpha', 's1')).toEqual([
      'player-stats-by-slug',
      'alpha',
      's1',
    ])
    expect(queryKeys.dungeonLeaderboard('s1', 'd1')).toEqual(['dungeon-leaderboard', 's1', 'd1'])
  })

  it('identifies persisted query roots', () => {
    expect(isPersistedQueryRoot('player-stats')).toBe(true)
    expect(isPersistedQueryRoot('players')).toBe(true)
    expect(isPersistedQueryRoot('player-roster')).toBe(true)
    expect(isPersistedQueryRoot('mutations')).toBe(false)
  })
})

describe('editor-only review keys', () => {
  it('are never persisted to IndexedDB (the review queue carries GUIDs)', () => {
    for (const root of EDITOR_ONLY_QUERY_ROOTS) {
      expect(isPersistedQueryRoot(root)).toBe(false)
    }
    expect(queryKeys.deathEvents({})[0]).toBe('death-events')
    expect(queryKeys.deathEvent('e1')[0]).toBe('death-event')
    expect(queryKeys.reviewItems('open')[0]).toBe('review-items')
  })

  it('keys the feed by every filter', () => {
    expect(queryKeys.deathEvents({ seasonId: 's1', category: 'yeet' })).toEqual([
      'death-events',
      's1',
      'all',
      'all',
      'yeet',
    ])
  })
})
