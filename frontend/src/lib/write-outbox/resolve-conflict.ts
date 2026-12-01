import type { QueryClient } from '@tanstack/react-query'
import type { DeathEvent, PlayerStatsResponse } from '../../api/types'
import { getUserFacingErrorMessage } from '../../utils/api-error'
import { applyPendingStatsWritesToQueryCache } from './apply-pending-to-cache'
import { invalidateCorrectionQueries } from './reconcile-corrections'
import { invalidateSetPlayerStatsQueries } from './reconcile-queries'
import { withExpectedRevision } from './merge'
import {
  findWriteById,
  refreshOutboxFromStorage,
  removeWriteByDedupeKey,
  requeueConflictedCorrection,
  requeueConflictedWrite,
  updateWrite,
} from './store'
import { syncOutbox } from './sync'
import type { SetPlayerStatsBatchRequest } from './types'

/**
 * Re-base a conflicted payload on fresh server revisions. The user's entered
 * absolute totals are kept; only `expectedRevision` changes. A dungeon that is
 * missing from the fresh read keeps its old revision, so the server rejects it
 * again instead of accepting a write nobody reviewed.
 */
export function rebaseSetPlayerStatsPayload(
  payload: SetPlayerStatsBatchRequest,
  fresh: PlayerStatsResponse,
): SetPlayerStatsBatchRequest {
  const freshByDungeonId = new Map(fresh.dungeons.map((row) => [row.dungeon.id, row]))

  return {
    ...payload,
    stats: payload.stats.map((row) => {
      const freshRow = freshByDungeonId.get(row.dungeonId)
      return freshRow ? withExpectedRevision(row, freshRow.revision) : row
    }),
  }
}

export type QueuedStatLine = {
  /** Dungeon id: unique per queued write, so it is safe as a React key. */
  dungeonId: string
  /** e.g. "Ara-Kara: 3 deaths, 1 yeet" */
  text: string
}

/** One readable line per queued dungeon row. */
export function describeQueuedStats(
  stats: SetPlayerStatsBatchRequest['stats'],
  dungeons: PlayerStatsResponse['dungeons'],
): QueuedStatLine[] {
  const namesById = new Map(
    dungeons.map((row) => [row.dungeon.id, row.dungeon.shortName ?? row.dungeon.name]),
  )
  return stats.map((row) => {
    const name = namesById.get(row.dungeonId) ?? 'Unknown dungeon'
    return {
      dungeonId: row.dungeonId,
      text: `${name}: ${pluralize(row.deaths, 'death')}, ${pluralize(row.yeets, 'yeet')}`,
    }
  })
}

function pluralize(count: number, noun: string): string {
  return `${count} ${noun}${count === 1 ? '' : 's'}`
}

export type ReapplyConflictResult =
  { ok: true } | { ok: false; reason: 'not_found' | 'fetch_failed' }

/**
 * "Use my edit": load the latest stats, re-base the queued totals on the
 * fresh revisions, and queue them again. The user chose this explicitly, which
 * is the conscious re-submit ADR 002 requires.
 */
export async function reapplyConflictedWrite(
  queryClient: QueryClient,
  writeId: string,
  loadFreshPlayerStats: (playerId: string, seasonId: string) => Promise<PlayerStatsResponse>,
): Promise<ReapplyConflictResult> {
  await refreshOutboxFromStorage()
  const write = findWriteById(writeId)
  if (!write || write.status !== 'conflict' || write.type !== 'set-player-stats') {
    return { ok: false, reason: 'not_found' }
  }

  let fresh: PlayerStatsResponse
  try {
    fresh = await loadFreshPlayerStats(write.payload.playerId, write.payload.seasonId)
  } catch (error) {
    await updateWrite(write.id, {
      lastError: `Couldn't load the latest stats to re-apply your edit. ${getUserFacingErrorMessage(error)}`,
    })
    return { ok: false, reason: 'fetch_failed' }
  }

  const requeued = await requeueConflictedWrite(
    write.id,
    rebaseSetPlayerStatsPayload(write.payload, fresh),
  )
  if (!requeued) return { ok: false, reason: 'not_found' }

  // The write is pending again, so show the user's totals optimistically.
  applyPendingStatsWritesToQueryCache(queryClient)
  await syncOutbox(queryClient)
  return { ok: true }
}

/** "Discard my edit": drop the conflicted write and show server totals. */
export async function discardConflictedWrite(
  queryClient: QueryClient,
  writeId: string,
): Promise<boolean> {
  await refreshOutboxFromStorage()
  const write = findWriteById(writeId)
  if (!write || write.status !== 'conflict') return false

  await removeWriteByDedupeKey(write.dedupeKey)
  if (write.type === 'set-player-stats') {
    await invalidateSetPlayerStatsQueries(queryClient, write.payload)
  } else {
    await invalidateCorrectionQueries(queryClient, write.context)
  }
  return true
}

export type ReapplyCorrectionResult =
  { ok: true; alreadyApplied: boolean } | { ok: false; reason: 'not_found' | 'fetch_failed' }

/**
 * "Re-apply my change" for a conflicted reclassification: load the event
 * fresh from the server, keep the category the editor chose, base it on the
 * current revision, and queue it again. If the event already has that
 * category the write is simply dropped.
 */
export async function reapplyConflictedCorrection(
  queryClient: QueryClient,
  writeId: string,
  loadFreshEvent: (eventId: string) => Promise<DeathEvent>,
): Promise<ReapplyCorrectionResult> {
  await refreshOutboxFromStorage()
  const write = findWriteById(writeId)
  if (!write || write.status !== 'conflict' || write.type !== 'correct-death-event') {
    return { ok: false, reason: 'not_found' }
  }

  let fresh: DeathEvent
  try {
    fresh = await loadFreshEvent(write.payload.eventId)
  } catch (error) {
    await updateWrite(write.id, {
      lastError: `Couldn't load the latest version of this death. ${getUserFacingErrorMessage(error)}`,
    })
    return { ok: false, reason: 'fetch_failed' }
  }

  const outcome = await requeueConflictedCorrection(write.id, fresh)
  if (outcome === 'not_found') return { ok: false, reason: 'not_found' }

  await invalidateCorrectionQueries(queryClient, write.context)
  if (outcome === 'requeued') await syncOutbox(queryClient)
  return { ok: true, alreadyApplied: outcome === 'already_applied' }
}
