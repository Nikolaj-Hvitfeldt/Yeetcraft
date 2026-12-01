import { describe, expect, it } from 'vitest'
import {
  PlayerStatsResponseSchema,
  PlayersResponseSchema,
  SetStatsBatchRequestSchema,
  StatsBatchResponseSchema,
} from './schemas'

const validCharacter = {
  id: 'c-1',
  name: 'MostDope',
  realm: null,
  region: null,
  classKey: 'warlock',
  active: true,
  displayOrder: 0,
}

const validPlayer = {
  id: 'p-seb',
  displayName: 'Seb',
  avatarUrl: null,
  characters: [validCharacter],
}

describe('PlayersResponseSchema', () => {
  it('parses a roster with multiple characters', () => {
    const parsed = PlayersResponseSchema.parse({
      players: [
        {
          ...validPlayer,
          characters: [
            validCharacter,
            {
              id: 'c-2',
              name: 'Nudelkriger',
              realm: 'Test Realm',
              region: 'EU',
              classKey: 'priest',
              active: true,
              displayOrder: 1,
            },
          ],
        },
      ],
    })

    expect(parsed.players).toHaveLength(1)
    expect(parsed.players[0]?.characters.map((character) => character.name)).toEqual([
      'MostDope',
      'Nudelkriger',
    ])
    expect(parsed.players[0]?.characters[1]).toEqual({
      id: 'c-2',
      name: 'Nudelkriger',
      realm: 'Test Realm',
      region: 'EU',
      classKey: 'priest',
      active: true,
      displayOrder: 1,
    })
  })

  it('parses empty character arrays and nullable class metadata', () => {
    const parsed = PlayersResponseSchema.parse({
      players: [
        {
          id: 'p-empty',
          displayName: 'Empty',
          avatarUrl: null,
          characters: [],
        },
        {
          id: 'p-null-class',
          displayName: 'NullClass',
          avatarUrl: null,
          characters: [
            {
              id: 'c-null',
              name: 'NoClass',
              realm: null,
              region: null,
              classKey: null,
              active: false,
              displayOrder: 0,
            },
          ],
        },
      ],
    })

    expect(parsed.players[0]?.characters).toEqual([])
    expect(parsed.players[1]?.characters[0]?.classKey).toBeNull()
  })

  it('strips character guid fields from public roster JSON', () => {
    const parsed = PlayersResponseSchema.parse({
      players: [
        {
          ...validPlayer,
          guid: 'Player-1-should-not-leak',
          characters: [
            {
              ...validCharacter,
              guid: 'Player-1-should-not-leak',
            },
          ],
        },
      ],
    })

    expect(JSON.stringify(parsed)).not.toContain('guid')
    expect(JSON.stringify(parsed)).not.toContain('Player-1-should-not-leak')
  })
})

describe('ADR 002 revision fields', () => {
  const dungeonRow = {
    dungeon: {
      id: 'd1',
      name: 'Dungeon One',
      shortName: 'D1',
      displayOrder: 1,
      totalDeaths: 3,
      totalYeets: 1,
      totalMistakes: 4,
    },
    deaths: 3,
    yeets: 1,
    totalMistakes: 4,
  }

  const playerStats = {
    player: { id: 'p1', displayName: 'Alpha', avatarUrl: null },
    season: { id: 's1', name: 'Season 1', expansion: null, isCurrent: true },
    totalDeaths: 3,
    totalYeets: 1,
    totalMistakes: 4,
  }

  it('parses the aggregate revision on editor reads', () => {
    const parsed = PlayerStatsResponseSchema.parse({
      ...playerStats,
      dungeons: [{ ...dungeonRow, revision: 4 }],
    })

    expect(parsed.dungeons[0]?.revision).toBe(4)
  })

  it('accepts editor reads without a revision (pre-ADR 002 backend)', () => {
    const parsed = PlayerStatsResponseSchema.parse({ ...playerStats, dungeons: [dungeonRow] })

    expect(parsed.dungeons[0]?.revision).toBeUndefined()
  })

  it.each([-1, 1.5, '4', null])('rejects an invalid revision %p', (revision) => {
    const result = PlayerStatsResponseSchema.safeParse({
      ...playerStats,
      dungeons: [{ ...dungeonRow, revision }],
    })

    expect(result.success).toBe(false)
  })

  it('accepts PATCH rows with and without expectedRevision', () => {
    const parsed = SetStatsBatchRequestSchema.parse({
      playerId: 'p1',
      seasonId: 's1',
      stats: [
        { dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 4 },
        { dungeonId: 'd2', deaths: 0, yeets: 0 },
      ],
    })

    expect(parsed.stats[0]?.expectedRevision).toBe(4)
    expect(parsed.stats[1]).not.toHaveProperty('expectedRevision')
  })

  it('rejects a negative expectedRevision', () => {
    const result = SetStatsBatchRequestSchema.safeParse({
      playerId: 'p1',
      seasonId: 's1',
      stats: [{ dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: -1 }],
    })

    expect(result.success).toBe(false)
  })

  it('parses an optional revision on PATCH response rows', () => {
    const parsed = StatsBatchResponseSchema.parse({
      stats: [
        {
          playerId: 'p1',
          seasonId: 's1',
          dungeonId: 'd1',
          deaths: 3,
          yeets: 1,
          totalMistakes: 4,
          revision: 5,
        },
        { playerId: 'p1', seasonId: 's1', dungeonId: 'd2', deaths: 0, yeets: 0, totalMistakes: 0 },
      ],
    })

    expect(parsed.stats.map((row) => row.revision)).toEqual([5, undefined])
  })
})
