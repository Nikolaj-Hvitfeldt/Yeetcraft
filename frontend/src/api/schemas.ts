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
