import { z } from 'zod'

export const SeasonSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  expansion: z.string().nullable(),
  isCurrent: z.boolean(),
})

export const LeaderboardEntrySchema = z.object({
  playerId: z.string(),
  displayName: z.string(),
  avatarUrl: z.string().nullable(),
  totalDeaths: z.number(),
  totalYeets: z.number(),
  totalMistakes: z.number(),
})

export const PlayerSummarySchema = z.object({
  id: z.string(),
  displayName: z.string(),
  avatarUrl: z.string().nullable(),
})

export const CharacterRosterSchema = z.object({
  id: z.string(),
  name: z.string(),
  realm: z.string().nullable(),
  region: z.string().nullable(),
  classKey: z.string().nullable(),
  active: z.boolean(),
  displayOrder: z.number(),
})

export const PlayerRosterEntrySchema = z.object({
  id: z.string(),
  displayName: z.string(),
  avatarUrl: z.string().nullable(),
  characters: z.array(CharacterRosterSchema),
})

export const PlayersResponseSchema = z.object({
  players: z.array(PlayerRosterEntrySchema),
})

export const DungeonSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  shortName: z.string().nullable(),
  displayOrder: z.number(),
  totalDeaths: z.number(),
  totalYeets: z.number(),
  totalMistakes: z.number(),
})

export const PlayerDungeonSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  shortName: z.string().nullable(),
  displayOrder: z.number(),
  totalDeaths: z.number().optional().default(0),
  totalYeets: z.number().optional().default(0),
  totalMistakes: z.number().optional().default(0),
})

/**
 * Aggregate revision for one player × season × dungeon cell (ADR 002).
 * Optional on reads and writes so the client keeps working against a backend
 * that has not shipped revision support yet.
 */
export const AggregateRevisionSchema = z.number().int().min(0)

export const PlayerDungeonStatsSchema = z.object({
  dungeon: PlayerDungeonSummarySchema,
  deaths: z.number(),
  yeets: z.number(),
  totalMistakes: z.number(),
  revision: AggregateRevisionSchema.optional(),
})

export const PlayerStatsResponseSchema = z.object({
  player: PlayerSummarySchema,
  season: SeasonSummarySchema,
  totalDeaths: z.number(),
  totalYeets: z.number(),
  totalMistakes: z.number(),
  dungeons: z.array(PlayerDungeonStatsSchema),
})

export const StatRowSchema = z.object({
  playerId: z.string(),
  seasonId: z.string(),
  dungeonId: z.string(),
  deaths: z.number(),
  yeets: z.number(),
  totalMistakes: z.number(),
  revision: AggregateRevisionSchema.optional(),
})

export const SetStatsBatchDungeonUpdateSchema = z.object({
  dungeonId: z.string(),
  deaths: z.number().int().min(0),
  yeets: z.number().int().min(0),
  /** Revision this edit was based on; omitted when the read exposed none. */
  expectedRevision: AggregateRevisionSchema.optional(),
})

export const SetStatsBatchRequestSchema = z.object({
  playerId: z.string(),
  seasonId: z.string(),
  stats: z.array(SetStatsBatchDungeonUpdateSchema).min(1),
})

export const StatsBatchResponseSchema = z.object({
  stats: z.array(StatRowSchema),
})

export const SeasonsResponseSchema = z.object({
  seasons: z.array(SeasonSummarySchema),
})

export const CurrentSeasonDungeonsResponseSchema = z.object({
  season: SeasonSummarySchema,
  dungeons: z.array(DungeonSummarySchema),
})

export const SeasonLeaderPlayerSchema = z.object({
  playerId: z.string(),
  displayName: z.string(),
  avatarUrl: z.string().nullable(),
  yeets: z.number(),
  deaths: z.number(),
})

export const SeasonTopPlayerSchema = z.object({
  playerId: z.string(),
  displayName: z.string(),
  avatarUrl: z.string().nullable(),
  totalMistakes: z.number(),
  totalYeets: z.number(),
  totalDeaths: z.number(),
})

export const DungeonMistakeLeaderSchema = z.object({
  dungeonId: z.string(),
  playerId: z.string(),
  totalMistakes: z.number(),
})

export const DungeonReferenceSchema = z.object({
  id: z.string(),
  name: z.string(),
  shortName: z.string().nullable(),
  displayOrder: z.number(),
})

export const DungeonLeaderboardEntrySchema = z.object({
  playerId: z.string(),
  displayName: z.string(),
  avatarUrl: z.string().nullable(),
  deaths: z.number(),
  yeets: z.number(),
  totalMistakes: z.number(),
})

export const DungeonLeaderboardResponseSchema = z.object({
  season: SeasonSummarySchema,
  dungeon: DungeonReferenceSchema,
  leaderboard: z.array(DungeonLeaderboardEntrySchema).default([]),
})

export const SeasonLeadersResponseSchema = z.object({
  season: SeasonSummarySchema,
  leaderboard: z.array(LeaderboardEntrySchema).default([]),
  kingOfYeets: SeasonLeaderPlayerSchema.nullable(),
  kingOfDeaths: SeasonLeaderPlayerSchema.nullable(),
  topPlayer: SeasonTopPlayerSchema.nullable(),
  dungeonMistakeLeaders: z.array(DungeonMistakeLeaderSchema).default([]),
})

export type SeasonSummary = z.infer<typeof SeasonSummarySchema>
export type LeaderboardEntry = z.infer<typeof LeaderboardEntrySchema>
export type PlayerSummary = z.infer<typeof PlayerSummarySchema>
export type CharacterRosterEntry = z.infer<typeof CharacterRosterSchema>
export type PlayerRosterEntry = z.infer<typeof PlayerRosterEntrySchema>
export type PlayersResponse = z.infer<typeof PlayersResponseSchema>
export type DungeonSummary = z.infer<typeof DungeonSummarySchema>
export type DungeonReference = z.infer<typeof DungeonReferenceSchema>
export type DungeonLeaderboardEntry = z.infer<typeof DungeonLeaderboardEntrySchema>
export type DungeonLeaderboardResponse = z.infer<typeof DungeonLeaderboardResponseSchema>
export type DungeonStats = z.infer<typeof PlayerDungeonStatsSchema>
export type PlayerStatsResponse = z.infer<typeof PlayerStatsResponseSchema>
export type SeasonsResponse = z.infer<typeof SeasonsResponseSchema>
export type CurrentSeasonDungeonsResponse = z.infer<typeof CurrentSeasonDungeonsResponseSchema>
export type SeasonLeaderPlayer = z.infer<typeof SeasonLeaderPlayerSchema>
export type SeasonTopPlayer = z.infer<typeof SeasonTopPlayerSchema>
export type DungeonMistakeLeader = z.infer<typeof DungeonMistakeLeaderSchema>
export type SeasonLeadersResponse = z.infer<typeof SeasonLeadersResponseSchema>
export type StatRow = z.infer<typeof StatRowSchema>

// Website review (Phase 5). Editor-only routes behind API_KEY.

export const EventCategorySchema = z.enum(['death', 'yeet', 'ignored'])

export const ReviewReasonCodeSchema = z.enum([
  'unknown_character',
  'unmapped_challenge_map',
  'season_needs_review',
])

export const EventCauseSchema = z.object({
  sourceType: z.string(),
  spellId: z.number().int().nullable(),
  creatureId: z.number().int().nullable(),
  environmentalType: z.string().nullable(),
  amount: z.number(),
  overkill: z.number(),
  confidence: z.string(),
})

export const DeathEventSchema = z.object({
  serverEventId: z.string(),
  category: EventCategorySchema,
  revision: z.number().int().min(1),
  deathInstant: z.string(),
  diedAt: z.string(),
  ordinal: z.number().int(),
  encounterId: z.number().int().nullable(),
  player: z.object({ id: z.string(), displayName: z.string() }),
  character: z.object({ id: z.string(), name: z.string(), classKey: z.string().nullable() }),
  season: z.object({ id: z.string(), name: z.string() }),
  dungeon: z.object({ id: z.string(), name: z.string(), shortName: z.string().nullable() }),
  run: z.object({
    id: z.string(),
    keystoneLevel: z.number().int(),
    startedAt: z.string(),
    challengeMapId: z.number().int(),
  }),
  primaryCause: EventCauseSchema.nullable(),
  lastCorrection: z
    .object({
      actor: z.string(),
      fromCategory: EventCategorySchema,
      toCategory: EventCategorySchema,
      appliedAt: z.string(),
    })
    .nullable(),
})

export const DeathEventPageSchema = z.object({
  events: z.array(DeathEventSchema),
  nextCursor: z.string().nullable(),
})

export const DeathEventResponseSchema = z.object({
  event: DeathEventSchema,
})

export const ReviewItemSchema = z.object({
  id: z.string(),
  reasonCode: ReviewReasonCodeSchema,
  status: z.enum(['open', 'resolved']),
  characterGuid: z.string(),
  deathInstant: z.string(),
  ordinal: z.number().int(),
  encounterId: z.number().int().nullable(),
  run: z.object({
    challengeMapId: z.number().int(),
    keystoneLevel: z.number().int(),
    startedAt: z.string(),
  }),
  seasonHint: z.object({ id: z.string(), name: z.string() }).nullable(),
  dungeon: z
    .object({ id: z.string(), name: z.string(), shortName: z.string().nullable() })
    .nullable(),
  character: z
    .object({
      id: z.string(),
      name: z.string(),
      playerId: z.string(),
      playerDisplayName: z.string(),
    })
    .nullable(),
  primaryCause: EventCauseSchema.nullable(),
  firstSeenAt: z.string(),
  lastSeenAt: z.string(),
  resolvedEventId: z.string().nullable(),
})

export const ReviewQueueSchema = z.object({
  items: z.array(ReviewItemSchema),
  /** Items matching the status filter; more than items.length when the list is capped. */
  total: z.number().int().min(0),
  openCounts: z.record(z.string(), z.number().int().min(0)),
  assignableCharacters: z.array(
    z.object({
      id: z.string(),
      name: z.string(),
      classKey: z.string().nullable(),
      playerId: z.string(),
      playerDisplayName: z.string(),
    }),
  ),
  assignableDungeons: z.array(
    z.object({ id: z.string(), name: z.string(), shortName: z.string().nullable() }),
  ),
})

export const ReprocessResponseSchema = z.object({
  results: z.array(
    z.object({
      reviewItemId: z.string(),
      outcome: z.enum(['accepted', 'duplicate', 'needs_review', 'rejected']),
      code: z.string(),
      serverEventId: z.string().optional(),
    }),
  ),
})

export const CreateCorrectionRequestSchema = z.object({
  idempotencyKey: z.string().uuid(),
  actor: z.string().min(1).max(128),
  expectedEventRevision: z.number().int().min(1),
  toCategory: EventCategorySchema,
})

export const CorrectionResponseSchema = z.object({
  correction: z.object({
    serverEventId: z.string(),
    idempotencyKey: z.string(),
    actor: z.string(),
    fromCategory: EventCategorySchema,
    toCategory: EventCategorySchema,
    eventRevisionBefore: z.number().int(),
    eventRevisionAfter: z.number().int(),
    appliedAt: z.string(),
  }),
  aggregate: StatRowSchema,
  replayed: z.boolean(),
})

export type EventCategory = z.infer<typeof EventCategorySchema>
export type ReviewReasonCode = z.infer<typeof ReviewReasonCodeSchema>
export type EventCause = z.infer<typeof EventCauseSchema>
export type DeathEvent = z.infer<typeof DeathEventSchema>
export type DeathEventPage = z.infer<typeof DeathEventPageSchema>
export type ReviewItem = z.infer<typeof ReviewItemSchema>
export type ReviewQueue = z.infer<typeof ReviewQueueSchema>
export type ReprocessResponse = z.infer<typeof ReprocessResponseSchema>
export type CreateCorrectionRequest = z.infer<typeof CreateCorrectionRequestSchema>
export type CorrectionResponse = z.infer<typeof CorrectionResponseSchema>
