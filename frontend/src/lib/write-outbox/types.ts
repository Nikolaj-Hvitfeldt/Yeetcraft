import { z } from 'zod'
import { SetStatsBatchRequestSchema } from '../../api/schemas'
import type { EventCategory } from '../../api/schemas'

export type SetPlayerStatsBatchRequest = z.infer<typeof SetStatsBatchRequestSchema>

/**
 * - `pending` / `syncing`: queued and sent automatically.
 * - `failed`: stopped; a manual retry resends the same payload.
 * - `conflict`: the server answered `stale_revision` (ADR 002). Never retried
 *   automatically or by "retry all"; the user must re-apply on fresh stats
 *   (rebase) or discard.
 */
export type WriteStatus = 'pending' | 'syncing' | 'failed' | 'conflict'

/** Statuses whose payload is overlaid on cached reads as optimistic data. */
export const OPTIMISTIC_WRITE_STATUSES: readonly WriteStatus[] = ['pending', 'syncing']

export type WriteType = 'set-player-stats' | 'correct-death-event'

type PendingWriteBase = {
  id: string
  createdAt: string
  /** Wall-clock time of the last change. Display only; not for change detection. */
  updatedAt: string
  /**
   * Content version, bumped by every payload or user-driven status change
   * (never by sync bookkeeping). Sync compares it to detect a write that
   * changed while its request was in flight; a counter can't collide the way
   * two edits in the same millisecond can. Missing on writes persisted before
   * this field; read it with `getWriteVersion`.
   */
  version?: number
  attempts: number
  status: WriteStatus
  lastError?: string
  /**
   * SHA-256 fingerprint (`sha256:<hex>`, see auth-scope.ts) of the write key
   * the edit was queued under; never the key itself. Null on legacy unscoped
   * writes.
   */
  authScope: string | null
  dedupeKey: string
  /**
   * Epoch ms before which an automatic retry must not send this write (backoff
   * after a retryable failure). The sync schedules a timer for the earliest one.
   */
  nextAttemptAt?: number
  /**
   * Set while `syncing`: which tab sends it and until when. Another tab
   * reclaims a `syncing` write only once it holds the cross-tab sync lock (the
   * sender has finished or closed) or, without navigator.locks, after the
   * lease expired.
   */
  syncLease?: SyncLease
}

export type SyncLease = {
  owner: string
  expiresAt: number
}

export type SetPlayerStatsWrite = PendingWriteBase & {
  type: 'set-player-stats'
  payload: SetPlayerStatsBatchRequest
}

/**
 * Website reclassification of one ingested death (ADR 001), sent to
 * POST /api/death-events/{eventId}/corrections. One write per event.
 */
export type CorrectDeathEventPayload = {
  eventId: string
  /**
   * Regenerated whenever `toCategory` or `expectedEventRevision` changes, so a
   * retry of the same body is idempotent and a changed body never reuses a key.
   */
  idempotencyKey: string
  actor: string
  expectedEventRevision: number
  toCategory: EventCategory
}

export type CorrectDeathEventContext = {
  /** Server category at `expectedEventRevision`. Choosing it again cancels the queued change. */
  baseCategory: EventCategory
  playerId: string
  seasonId: string
  dungeonId: string
  /** Display only, e.g. "Seb · Ara-Kara". */
  label: string
}

export type CorrectDeathEventWrite = PendingWriteBase & {
  type: 'correct-death-event'
  payload: CorrectDeathEventPayload
  context: CorrectDeathEventContext
}

export type PendingWrite = SetPlayerStatsWrite | CorrectDeathEventWrite

/** Audit actor for website corrections. The fixed-group MVP has one shared API_KEY principal. */
export const CORRECTION_ACTOR = 'website-editor'

export function buildCorrectDeathEventDedupeKey(eventId: string): string {
  return `correct-death-event:${eventId}`
}

export type OutboxSnapshot = {
  version: 1
  writes: PendingWrite[]
}

export function getWriteVersion(write: Pick<PendingWrite, 'version'>): number {
  return write.version ?? 0
}

export function buildSetPlayerStatsDedupeKey(playerId: string, seasonId: string): string {
  return `set-player-stats:${playerId}:${seasonId}`
}

export function getSetPlayerStatsDedupeKey(payload: SetPlayerStatsBatchRequest): string {
  return buildSetPlayerStatsDedupeKey(payload.playerId, payload.seasonId)
}
