import { z } from 'zod'
import {
  CorrectionResponseSchema,
  CreateCorrectionRequestSchema,
  CurrentSeasonDungeonsResponseSchema,
  DeathEventPageSchema,
  DeathEventResponseSchema,
  DungeonLeaderboardResponseSchema,
  NemesisBossResponseSchema,
  PlayerStatsResponseSchema,
  PlayersResponseSchema,
  PublicDeathPageSchema,
  PublicRunPageSchema,
  ReprocessResponseSchema,
  ReviewQueueSchema,
  SeasonLeadersResponseSchema,
  SeasonsResponseSchema,
  SetStatsBatchRequestSchema,
  StatsBatchResponseSchema,
} from './schemas'
import type { CreateCorrectionRequest, EventCategory } from './schemas'
import { getAccessToken } from '../utils/token'
import { fetchWithTimeout } from '../lib/fetch-with-timeout'
import { parseApiResponse, throwForFailedResponse } from '../lib/api-response'
import { ApiError, RESPONSE_SCHEMA_MISMATCH_CODE } from '../utils/api-error'

// Default to same-origin /api so Vite proxies to the backend in dev.
const API_BASE_URL = import.meta.env.VITE_API_BASE_URL ?? ''

function buildSeasonQuery(seasonId?: string): string {
  return seasonId ? `?seasonId=${encodeURIComponent(seasonId)}` : ''
}

/**
 * Reads a 2xx body as JSON. A non-JSON body (e.g. an SPA rewrite serving
 * index.html for /api) is an unreadable response, not an auth problem.
 */
async function readJsonBody(response: Response, endpoint: string): Promise<unknown> {
  try {
    return await response.json()
  } catch {
    throw new ApiError('validation', `Invalid JSON from ${endpoint}`, { status: response.status })
  }
}

function buildWriteHeaders(): HeadersInit {
  const token = getAccessToken()
  return {
    'Content-Type': 'application/json',
    ...(token ? { 'X-API-Key': token } : {}),
  }
}

/**
 * Public read fetch wrapper. Does not send write-access headers.
 */
async function fetchApi<T>(endpoint: string, schema: z.ZodType<T>): Promise<T> {
  const response = await fetchWithTimeout(`${API_BASE_URL}${endpoint}`, {
    headers: {
      'Content-Type': 'application/json',
    },
  })

  if (!response.ok) {
    await throwForFailedResponse(response, null)
  }

  const json = await readJsonBody(response, endpoint)
  return parseApiResponse(json, schema, endpoint)
}

/**
 * Editor-only read (Phase 5 review routes). Sends X-API-Key; the server
 * answers 401 without it. Responses carry editor data (GUIDs, correction
 * audit), so their query keys are never persisted (see query-keys.ts).
 */
async function fetchEditorApi<T>(endpoint: string, schema: z.ZodType<T>): Promise<T> {
  const token = getAccessToken()
  const response = await fetchWithTimeout(`${API_BASE_URL}${endpoint}`, {
    headers: buildWriteHeaders(),
  })

  if (!response.ok) {
    await throwForFailedResponse(response, token)
  }

  const json = await readJsonBody(response, endpoint)
  return parseApiResponse(json, schema, endpoint)
}

/**
 * Protected write fetch wrapper. Sends X-API-Key when a write token is stored.
 */
async function fetchApiWithBody<T>(
  endpoint: string,
  method: 'PATCH' | 'POST',
  body: unknown,
  schema: z.ZodType<T>,
): Promise<T> {
  const token = getAccessToken()
  const response = await fetchWithTimeout(`${API_BASE_URL}${endpoint}`, {
    method,
    headers: buildWriteHeaders(),
    body: JSON.stringify(body),
  })

  if (!response.ok) {
    await throwForFailedResponse(response, token)
  }

  const json = await readJsonBody(response, endpoint)
  try {
    return parseApiResponse(json, schema, endpoint)
  } catch (error) {
    // The server answered 2xx with JSON, so the write was applied; only the
    // response shape is unexpected. Tag it so the caller does not resend it.
    if (error instanceof ApiError && error.kind === 'validation') {
      throw new ApiError('validation', error.message, {
        status: response.status,
        code: RESPONSE_SCHEMA_MISMATCH_CODE,
      })
    }
    throw error
  }
}

export async function fetchSeasonLeaders(seasonId?: string) {
  return fetchApi(`/api/seasons/leaders${buildSeasonQuery(seasonId)}`, SeasonLeadersResponseSchema)
}

export async function fetchPlayerRoster() {
  return fetchApi('/api/players', PlayersResponseSchema)
}

export async function fetchPlayerStats(playerId: string, seasonId?: string) {
  return fetchApi(
    `/api/players/${encodeURIComponent(playerId)}/stats${buildSeasonQuery(seasonId)}`,
    PlayerStatsResponseSchema,
  )
}

export async function fetchPlayerStatsBySlug(playerSlug: string, seasonId?: string) {
  return fetchApi(
    `/api/players/by-slug/${encodeURIComponent(playerSlug)}/stats${buildSeasonQuery(seasonId)}`,
    PlayerStatsResponseSchema,
  )
}

export async function fetchSeasons() {
  return fetchApi('/api/seasons', SeasonsResponseSchema)
}

export async function fetchCurrentSeasonDungeons(seasonId?: string) {
  return fetchApi(
    `/api/seasons/current/dungeons${buildSeasonQuery(seasonId)}`,
    CurrentSeasonDungeonsResponseSchema,
  )
}

export async function fetchDungeonLeaderboard(seasonId: string, dungeonId: string) {
  return fetchApi(
    `/api/seasons/${encodeURIComponent(seasonId)}/dungeons/${encodeURIComponent(dungeonId)}/leaderboard`,
    DungeonLeaderboardResponseSchema,
  )
}

export async function fetchSetStatsBatch(request: z.infer<typeof SetStatsBatchRequestSchema>) {
  SetStatsBatchRequestSchema.parse(request)
  return fetchApiWithBody('/api/stats/batch', 'PATCH', request, StatsBatchResponseSchema).then(
    (response) => response.stats,
  )
}

export type DeathEventFilters = {
  seasonId?: string
  playerId?: string
  dungeonId?: string
  category?: EventCategory
}

export async function fetchDeathEvents(filters: DeathEventFilters, before?: string) {
  const params = new URLSearchParams()
  if (filters.seasonId) params.set('seasonId', filters.seasonId)
  if (filters.playerId) params.set('playerId', filters.playerId)
  if (filters.dungeonId) params.set('dungeonId', filters.dungeonId)
  if (filters.category) params.set('category', filters.category)
  if (before) params.set('before', before)
  const query = params.toString()
  return fetchEditorApi(`/api/death-events${query ? `?${query}` : ''}`, DeathEventPageSchema)
}

export async function fetchDeathEvent(eventId: string) {
  return fetchEditorApi(
    `/api/death-events/${encodeURIComponent(eventId)}`,
    DeathEventResponseSchema,
  ).then((response) => response.event)
}

export type ReviewStatusFilter = 'open' | 'resolved' | 'all'

const REVIEW_QUEUE_LIMIT = 500

export async function fetchReviewQueue(status: ReviewStatusFilter) {
  // The server lists at most 500; `total` says when more are held than listed.
  return fetchEditorApi(
    `/api/review-items?status=${encodeURIComponent(status)}&limit=${REVIEW_QUEUE_LIMIT}`,
    ReviewQueueSchema,
  )
}

export async function fetchCreateCorrection(eventId: string, request: CreateCorrectionRequest) {
  CreateCorrectionRequestSchema.parse(request)
  return fetchApiWithBody(
    `/api/death-events/${encodeURIComponent(eventId)}/corrections`,
    'POST',
    request,
    CorrectionResponseSchema,
  )
}

export async function fetchReprocessReviewItems(reviewItemIds: string[]) {
  return fetchApiWithBody(
    '/api/review-items/reprocess',
    'POST',
    { reviewItemIds },
    ReprocessResponseSchema,
  )
}

export async function fetchAssignReviewCharacter(itemId: string, characterId: string) {
  return fetchApiWithBody(
    `/api/review-items/${encodeURIComponent(itemId)}/assign-character`,
    'POST',
    { characterId },
    ReprocessResponseSchema,
  )
}

export async function fetchAssignReviewDungeon(itemId: string, dungeonId: string) {
  return fetchApiWithBody(
    `/api/review-items/${encodeURIComponent(itemId)}/assign-dungeon`,
    'POST',
    { dungeonId },
    ReprocessResponseSchema,
  )
}

/** Public event filters (Phase 7). Season empty = current season on the server. */
export type PublicEventFilters = {
  seasonId?: string
  playerId?: string
  dungeonId?: string
  /** Deaths only: one run. */
  runId?: string
}

/** Page size for the public event views; the server allows at most 50. */
export const PUBLIC_EVENT_PAGE_SIZE = 20

function buildPublicEventQuery(filters: PublicEventFilters, before?: string): string {
  const params = new URLSearchParams()
  if (filters.seasonId) params.set('seasonId', filters.seasonId)
  if (filters.playerId) params.set('playerId', filters.playerId)
  if (filters.dungeonId) params.set('dungeonId', filters.dungeonId)
  if (filters.runId) params.set('runId', filters.runId)
  params.set('limit', String(PUBLIC_EVENT_PAGE_SIZE))
  if (before) params.set('before', before)
  return `?${params.toString()}`
}

export async function fetchPublicDeaths(filters: PublicEventFilters, before?: string) {
  return fetchApi(`/api/deaths${buildPublicEventQuery(filters, before)}`, PublicDeathPageSchema)
}

export async function fetchPublicRuns(filters: PublicEventFilters, before?: string) {
  return fetchApi(`/api/runs${buildPublicEventQuery(filters, before)}`, PublicRunPageSchema)
}

export async function fetchNemesisBoss(playerId: string, seasonId?: string) {
  return fetchApi(
    `/api/players/${encodeURIComponent(playerId)}/nemesis-boss${buildSeasonQuery(seasonId)}`,
    NemesisBossResponseSchema,
  ).then((response) => response.nemesisBoss)
}
