import { describe, expect, it } from 'vitest'
import {
  CreateCorrectionRequestSchema,
  DeathEventPageSchema,
  PlayerStatsResponseSchema,
  PlayersResponseSchema,
  ReviewQueueSchema,
  SetStatsBatchRequestSchema,
  StatsBatchResponseSchema,
} from './schemas'

const validCharacter = {
  id: 'c-1',
  name: 'Testchar A1',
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
              name: 'Testchar A2',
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
      'Testchar A1',
      'Testchar A2',
    ])
    expect(parsed.players[0]?.characters[1]).toEqual({
      id: 'c-2',
      name: 'Testchar A2',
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

describe('Phase 5 review schemas', () => {
  const event = {
    serverEventId: '44444444-4444-4444-8444-444444444444',
    category: 'yeet',
    revision: 2,
    deathInstant: '2025-03-01T20:10:00.000000000Z',
    diedAt: '2025-03-01T20:10:00Z',
    ordinal: 0,
    encounterId: 2093,
    player: { id: 'p1', displayName: 'Seb' },
    character: { id: 'c1', name: 'Testchar A1', classKey: 'warlock' },
    season: { id: 's1', name: 'Season' },
    dungeon: { id: 'd1', name: 'Alpha', shortName: null },
    run: { id: 'r1', keystoneLevel: 12, startedAt: '2025-03-01T20:00:00Z', challengeMapId: 9001 },
    primaryCause: {
      sourceType: 'spell',
      spellId: 1234,
      creatureId: null,
      environmentalType: null,
      amount: 120000,
      overkill: 5000,
      confidence: 'medium',
    },
    lastCorrection: {
      actor: 'website-editor',
      fromCategory: 'death',
      toCategory: 'yeet',
      appliedAt: '2026-01-01T00:00:00Z',
    },
  }

  it('parses a feed page and rejects unknown categories', () => {
    const page = DeathEventPageSchema.parse({ events: [event], nextCursor: null })
    expect(page.events[0].revision).toBe(2)
    expect(() =>
      DeathEventPageSchema.parse({
        events: [{ ...event, category: 'possible_yeet' }],
        nextCursor: null,
      }),
    ).toThrow()
    expect(() =>
      DeathEventPageSchema.parse({ events: [{ ...event, revision: 0 }], nextCursor: null }),
    ).toThrow()
  })

  it('parses the review queue with assignable options', () => {
    const queue = ReviewQueueSchema.parse({
      items: [
        {
          id: 'i1',
          reasonCode: 'unknown_character',
          status: 'open',
          characterGuid: 'Player-9999-0000FFFF',
          deathInstant: '2025-03-01T20:10:00.000000000Z',
          ordinal: 0,
          encounterId: null,
          run: { challengeMapId: 9001, keystoneLevel: 12, startedAt: '2025-03-01T20:00:00Z' },
          seasonHint: null,
          dungeon: { id: 'd1', name: 'Alpha', shortName: null },
          character: null,
          primaryCause: null,
          firstSeenAt: '2026-01-01T00:00:00Z',
          lastSeenAt: '2026-01-01T00:00:00Z',
          resolvedEventId: null,
        },
      ],
      total: 1,
      openCounts: { unknown_character: 1, unmapped_challenge_map: 0, season_needs_review: 0 },
      assignableCharacters: [
        { id: 'c2', name: 'Alt', classKey: null, playerId: 'p1', playerDisplayName: 'Seb' },
      ],
      assignableDungeons: [],
    })
    expect(queue.items[0].reasonCode).toBe('unknown_character')
  })

  it('validates correction requests before sending', () => {
    expect(() =>
      CreateCorrectionRequestSchema.parse({
        idempotencyKey: 'not-a-uuid',
        actor: 'website-editor',
        expectedEventRevision: 1,
        toCategory: 'yeet',
      }),
    ).toThrow()
    expect(
      CreateCorrectionRequestSchema.parse({
        idempotencyKey: '00000000-0000-4000-8000-000000000001',
        actor: 'website-editor',
        expectedEventRevision: 1,
        toCategory: 'ignored',
      }).toCategory,
    ).toBe('ignored')
  })
})
