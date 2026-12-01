import { z } from 'zod'
import { SetStatsBatchRequestSchema } from '../../api/schemas'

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

export type WriteType = 'set-player-stats'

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
  authScope: string | null
  dedupeKey: string
}

export type SetPlayerStatsWrite = PendingWriteBase & {
  type: 'set-player-stats'
  payload: SetPlayerStatsBatchRequest
}

export type PendingWrite = SetPlayerStatsWrite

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
