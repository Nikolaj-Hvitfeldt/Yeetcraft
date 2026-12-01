import { describe, expect, it } from 'vitest'
import { mergeSetPlayerStatsPayload } from './merge'

describe('mergeSetPlayerStatsPayload', () => {
  it('merges dungeon rows with newer values winning per dungeonId', () => {
    const merged = mergeSetPlayerStatsPayload(
      {
        playerId: 'p1',
        seasonId: 's1',
        stats: [
          { dungeonId: 'd1', deaths: 1, yeets: 2 },
          { dungeonId: 'd2', deaths: 3, yeets: 4 },
        ],
      },
      {
        playerId: 'p1',
        seasonId: 's1',
        stats: [
          { dungeonId: 'd1', deaths: 5, yeets: 6 },
          { dungeonId: 'd3', deaths: 7, yeets: 8 },
        ],
      },
    )

    expect(merged.stats).toEqual([
      { dungeonId: 'd1', deaths: 5, yeets: 6 },
      { dungeonId: 'd2', deaths: 3, yeets: 4 },
      { dungeonId: 'd3', deaths: 7, yeets: 8 },
    ])
  })
})

describe('mergeSetPlayerStatsPayload expectedRevision', () => {
  const existing = {
    playerId: 'p1',
    seasonId: 's1',
    stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2, expectedRevision: 4 }],
  }
  const incoming = {
    playerId: 'p1',
    seasonId: 's1',
    stats: [
      { dungeonId: 'd1', deaths: 5, yeets: 6, expectedRevision: 7 },
      { dungeonId: 'd2', deaths: 1, yeets: 0, expectedRevision: 2 },
    ],
  }

  it('keeps the queued baseline revision while the queued write is optimistic', () => {
    const merged = mergeSetPlayerStatsPayload(existing, incoming, { preserveQueuedRevision: true })

    expect(merged.stats).toEqual([
      { dungeonId: 'd1', deaths: 5, yeets: 6, expectedRevision: 4 },
      { dungeonId: 'd2', deaths: 1, yeets: 0, expectedRevision: 2 },
    ])
  })

  it('uses the incoming revision when the queued write is not optimistic', () => {
    const merged = mergeSetPlayerStatsPayload(existing, incoming)

    expect(merged.stats[0]).toEqual({ dungeonId: 'd1', deaths: 5, yeets: 6, expectedRevision: 7 })
  })

  it('falls back to the incoming revision when the queued row has none', () => {
    const merged = mergeSetPlayerStatsPayload(
      { ...existing, stats: [{ dungeonId: 'd1', deaths: 1, yeets: 2 }] },
      incoming,
      { preserveQueuedRevision: true },
    )

    expect(merged.stats[0]?.expectedRevision).toBe(7)
  })
})
