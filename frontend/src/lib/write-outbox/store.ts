import type { StatRow } from '../../api/types'
import type { SetPlayerStatsBatchRequest } from './types'
import { getAccessToken } from '../../utils/token'
import { mergeSetPlayerStatsPayload } from './merge'
import { loadOutboxSnapshot, persistOutboxSnapshot } from './storage'
import type { EventCategory } from '../../api/schemas'
import {
  buildCorrectDeathEventDedupeKey,
  CORRECTION_ACTOR,
  getSetPlayerStatsDedupeKey,
  getWriteVersion,
  OPTIMISTIC_WRITE_STATUSES,
  type CorrectDeathEventContext,
  type CorrectDeathEventWrite,
  type PendingWrite,
  type SetPlayerStatsWrite,
  type WriteStatus,
} from './types'

type OutboxListener = (writes: readonly PendingWrite[]) => void

/** Fields for a content change: new timestamp and the next version. */
function touched(
  write: Pick<PendingWrite, 'version'>,
): Pick<PendingWrite, 'updatedAt' | 'version'> {
  return { updatedAt: new Date().toISOString(), version: getWriteVersion(write) + 1 }
}

let writesCache: PendingWrite[] = []
let initPromise: Promise<void> | null = null
const listeners = new Set<OutboxListener>()

function notifyListeners(): void {
  const snapshot = [...writesCache]
  for (const listener of listeners) {
    listener(snapshot)
  }
}

async function persistCurrentWrites(): Promise<void> {
  await persistOutboxSnapshot(writesCache)
  notifyListeners()
}

export async function initWriteOutboxStore(): Promise<void> {
  if (!initPromise) {
    initPromise = (async () => {
      const snapshot = await loadOutboxSnapshot()
      writesCache = snapshot.writes.map((write) =>
        write.status === 'syncing'
          ? {
              ...write,
              status: 'pending' satisfies WriteStatus,
            }
          : write,
      )
      if (writesCache.some((write, index) => write !== snapshot.writes[index])) {
        await persistOutboxSnapshot(writesCache)
      }
      notifyListeners()
    })()
  }
  await initPromise
}

export function getOutboxWrites(): readonly PendingWrite[] {
  return writesCache
}

export function subscribeOutbox(listener: OutboxListener): () => void {
  listeners.add(listener)
  listener([...writesCache])
  return () => {
    listeners.delete(listener)
  }
}

export function findWriteByDedupeKey(dedupeKey: string): PendingWrite | undefined {
  return writesCache.find((write) => write.dedupeKey === dedupeKey)
}

export function findSetPlayerStatsWrite(
  playerId: string,
  seasonId: string,
): SetPlayerStatsWrite | undefined {
  const dedupeKey = getSetPlayerStatsDedupeKey({ playerId, seasonId, stats: [] })
  const write = findWriteByDedupeKey(dedupeKey)
  return write?.type === 'set-player-stats' ? write : undefined
}

export async function removeWriteByDedupeKey(dedupeKey: string): Promise<void> {
  await initWriteOutboxStore()
  const nextWrites = writesCache.filter((write) => write.dedupeKey !== dedupeKey)
  if (nextWrites.length === writesCache.length) return
  writesCache = nextWrites
  await persistCurrentWrites()
}

export function findWriteById(id: string): PendingWrite | undefined {
  return writesCache.find((write) => write.id === id)
}

/**
 * Queue an edit for automatic sync. If the player × season already has a
 * write in `conflict`, the edit is merged into it and the write stays in
 * `conflict`: the user must still resolve it before anything is sent.
 */
export async function upsertSetPlayerStatsWrite(
  payload: SetPlayerStatsBatchRequest,
): Promise<SetPlayerStatsWrite | null> {
  return upsertSetPlayerStatsWriteWithStatus(payload, { status: 'pending' })
}

/**
 * Keep an edit the server rejected with `stale_revision` so the user can
 * re-apply or discard it. Merges into any write already queued for the same
 * player × season and marks the whole write as a conflict.
 */
export async function recordSetPlayerStatsConflict(
  payload: SetPlayerStatsBatchRequest,
  message: string,
): Promise<SetPlayerStatsWrite | null> {
  return upsertSetPlayerStatsWriteWithStatus(payload, { status: 'conflict', lastError: message })
}

async function upsertSetPlayerStatsWriteWithStatus(
  payload: SetPlayerStatsBatchRequest,
  next: { status: 'pending' } | { status: 'conflict'; lastError: string },
): Promise<SetPlayerStatsWrite | null> {
  await initWriteOutboxStore()

  const authScope = getAccessToken()
  if (!authScope) {
    return null
  }

  const dedupeKey = getSetPlayerStatsDedupeKey(payload)
  const now = new Date().toISOString()
  const existingIndex = writesCache.findIndex((write) => write.dedupeKey === dedupeKey)

  if (existingIndex === -1) {
    const created: SetPlayerStatsWrite = {
      id: crypto.randomUUID(),
      type: 'set-player-stats',
      createdAt: now,
      updatedAt: now,
      version: 0,
      attempts: 0,
      status: next.status,
      lastError: next.status === 'conflict' ? next.lastError : undefined,
      authScope,
      dedupeKey,
      payload,
    }
    writesCache = [...writesCache, created]
    await persistCurrentWrites()
    return created
  }

  const existing = writesCache[existingIndex]
  if (existing.type !== 'set-player-stats') {
    throw new Error(`Unexpected write type for dedupe key ${dedupeKey}`)
  }

  const staysInConflict = existing.status === 'conflict' || next.status === 'conflict'

  const updated: SetPlayerStatsWrite = {
    ...existing,
    ...touched(existing),
    status: staysInConflict ? 'conflict' : 'pending',
    lastError:
      next.status === 'conflict'
        ? next.lastError
        : existing.status === 'conflict'
          ? existing.lastError
          : undefined,
    authScope,
    payload: mergeSetPlayerStatsPayload(existing.payload, payload, {
      preserveQueuedRevision: OPTIMISTIC_WRITE_STATUSES.includes(existing.status),
    }),
  }

  writesCache = writesCache.map((write, index) => (index === existingIndex ? updated : write))
  await persistCurrentWrites()
  return updated
}

/**
 * A direct (online) save succeeded for some dungeons. Drop only those rows
 * from the queued write so queued edits for other dungeons, including rows in
 * `conflict`, are kept. Removes the write when no rows remain.
 */
export async function removeSupersededSetPlayerStatsRows(
  request: SetPlayerStatsBatchRequest,
): Promise<void> {
  await initWriteOutboxStore()
  const dedupeKey = getSetPlayerStatsDedupeKey(request)
  const existing = writesCache.find((write) => write.dedupeKey === dedupeKey)
  if (!existing || existing.type !== 'set-player-stats') return
  // Also applies while the write is `syncing`: bumping the version makes the
  // in-flight sync settle against the trimmed payload, so a failed sync can
  // never resend an older row over this newer save.

  const savedDungeonIds = new Set(request.stats.map((row) => row.dungeonId))
  const remaining = existing.payload.stats.filter((row) => !savedDungeonIds.has(row.dungeonId))

  if (remaining.length === 0) {
    await removeWriteByDedupeKey(dedupeKey)
    return
  }

  if (remaining.length === existing.payload.stats.length) return

  writesCache = writesCache.map((write) =>
    write.id === existing.id
      ? {
          ...existing,
          ...touched(existing),
          payload: { ...existing.payload, stats: remaining },
        }
      : write,
  )
  await persistCurrentWrites()
}

function isSameRow(
  left: SetPlayerStatsBatchRequest['stats'][number],
  right: SetPlayerStatsBatchRequest['stats'][number],
): boolean {
  return (
    left.dungeonId === right.dungeonId &&
    left.deaths === right.deaths &&
    left.yeets === right.yeets &&
    left.expectedRevision === right.expectedRevision
  )
}

/**
 * A sync succeeded, but the write changed while the request was in flight.
 * The server applied every sent row, so drop rows that are unchanged since
 * the send, and keep the rest. A kept row for a dungeon the server just saved
 * was edited on top of the sent value, so its baseline becomes the revision
 * the server returned. Rows of a write in `conflict` keep their revisions and
 * status: they still need review. Removes the write when nothing is left.
 */
export async function settleSetPlayerStatsWriteAfterSync(
  writeId: string,
  sentPayload: SetPlayerStatsBatchRequest,
  savedRows: readonly StatRow[],
): Promise<void> {
  await initWriteOutboxStore()
  const target = writesCache.find((write) => write.id === writeId)
  if (!target || target.type !== 'set-player-stats') return

  const remaining = target.payload.stats.filter(
    (row) => !sentPayload.stats.some((sent) => isSameRow(row, sent)),
  )

  if (remaining.length === 0) {
    await removeWriteByDedupeKey(target.dedupeKey)
    return
  }

  const savedRevisions = new Map<string, number>()
  for (const row of savedRows) {
    if (row.revision !== undefined) savedRevisions.set(row.dungeonId, row.revision)
  }

  const stats =
    target.status === 'conflict'
      ? remaining
      : remaining.map((row) => {
          const revision = savedRevisions.get(row.dungeonId)
          return revision === undefined ? row : { ...row, expectedRevision: revision }
        })

  const status: WriteStatus =
    target.status === 'conflict' || target.status === 'failed' ? target.status : 'pending'

  writesCache = writesCache.map((write) =>
    write.id === writeId
      ? {
          ...target,
          ...touched(target),
          status,
          payload: { ...target.payload, stats },
        }
      : write,
  )
  await persistCurrentWrites()
}

/**
 * Conscious re-submit of a conflicted write: replace its payload (rebased on
 * fresh revisions) and queue it again. Returns false unless the write is
 * still in `conflict`.
 */
export async function requeueConflictedWrite(
  writeId: string,
  payload: SetPlayerStatsBatchRequest,
): Promise<boolean> {
  await initWriteOutboxStore()
  const target = writesCache.find((write) => write.id === writeId)
  if (!target || target.status !== 'conflict' || target.type !== 'set-player-stats') return false

  writesCache = writesCache.map((write) =>
    write.id === writeId
      ? {
          ...target,
          ...touched(target),
          payload,
          status: 'pending' satisfies WriteStatus,
          attempts: 0,
          lastError: undefined,
        }
      : write,
  )
  await persistCurrentWrites()
  return true
}

/**
 * Sync bookkeeping (status, attempts, lastError). Does not bump `version`:
 * these updates are not content changes and must not look like one.
 */
export async function updateWrite(
  id: string,
  patch: Partial<Pick<PendingWrite, 'status' | 'attempts' | 'lastError'>>,
): Promise<void> {
  await initWriteOutboxStore()
  writesCache = writesCache.map((write) =>
    write.id === id
      ? {
          ...write,
          ...patch,
          updatedAt: new Date().toISOString(),
        }
      : write,
  )
  await persistCurrentWrites()
}

export async function resetWriteForManualRetry(writeId: string): Promise<boolean> {
  await initWriteOutboxStore()
  const target = writesCache.find((write) => write.id === writeId)
  if (!target || target.status !== 'failed') return false

  writesCache = writesCache.map((write) =>
    write.id === writeId
      ? {
          ...write,
          ...touched(write),
          status: 'pending' satisfies WriteStatus,
          attempts: 0,
          lastError: undefined,
        }
      : write,
  )
  await persistCurrentWrites()
  return true
}

export async function resetFailedWritesForManualRetry(): Promise<void> {
  await initWriteOutboxStore()
  writesCache = writesCache.map((write) =>
    write.status === 'failed'
      ? {
          ...write,
          ...touched(write),
          status: 'pending' satisfies WriteStatus,
          attempts: 0,
          lastError: undefined,
        }
      : write,
  )
  await persistCurrentWrites()
}

export function findCorrectDeathEventWrite(eventId: string): CorrectDeathEventWrite | undefined {
  const write = findWriteByDedupeKey(buildCorrectDeathEventDedupeKey(eventId))
  return write?.type === 'correct-death-event' ? write : undefined
}

export type QueueCorrectionInput = {
  eventId: string
  toCategory: EventCategory
  /** Event revision the editor saw. Ignored when a write for the event is already queued. */
  expectedEventRevision: number
  context: CorrectDeathEventContext
}

export type QueueCorrectionResult =
  | { kind: 'queued'; write: CorrectDeathEventWrite }
  /** The editor chose the server category again: the queued change was dropped. */
  | { kind: 'cancelled' }
  /** Nothing to send: no queued change and the category is unchanged. */
  | { kind: 'unchanged' }
  | { kind: 'no_access' }

/**
 * Queue a reclassification. A newer choice for the same event replaces the
 * queued target (with a new idempotency key) but keeps the revision it was
 * based on, so the server still rejects it if someone else changed the event
 * meanwhile. A write in `conflict` stays in `conflict`.
 */
export async function upsertCorrectDeathEventWrite(
  input: QueueCorrectionInput,
): Promise<QueueCorrectionResult> {
  await initWriteOutboxStore()

  const authScope = getAccessToken()
  if (!authScope) return { kind: 'no_access' }

  const dedupeKey = buildCorrectDeathEventDedupeKey(input.eventId)
  const existing = writesCache.find((write) => write.dedupeKey === dedupeKey)

  if (!existing) {
    if (input.toCategory === input.context.baseCategory) return { kind: 'unchanged' }
    const now = new Date().toISOString()
    const created: CorrectDeathEventWrite = {
      id: crypto.randomUUID(),
      type: 'correct-death-event',
      createdAt: now,
      updatedAt: now,
      version: 0,
      attempts: 0,
      status: 'pending',
      authScope,
      dedupeKey,
      payload: {
        eventId: input.eventId,
        idempotencyKey: crypto.randomUUID(),
        actor: CORRECTION_ACTOR,
        expectedEventRevision: input.expectedEventRevision,
        toCategory: input.toCategory,
      },
      context: input.context,
    }
    writesCache = [...writesCache, created]
    await persistCurrentWrites()
    return { kind: 'queued', write: created }
  }

  if (existing.type !== 'correct-death-event') {
    throw new Error(`Unexpected write type for dedupe key ${dedupeKey}`)
  }

  const inConflict = existing.status === 'conflict'
  if (
    !inConflict &&
    existing.status !== 'syncing' &&
    input.toCategory === existing.context.baseCategory
  ) {
    await removeWriteByDedupeKey(dedupeKey)
    return { kind: 'cancelled' }
  }

  if (input.toCategory === existing.payload.toCategory) {
    return { kind: 'queued', write: existing }
  }

  const updated: CorrectDeathEventWrite = {
    ...existing,
    ...touched(existing),
    status: inConflict ? 'conflict' : 'pending',
    attempts: inConflict ? existing.attempts : 0,
    lastError: inConflict ? existing.lastError : undefined,
    authScope,
    payload: {
      ...existing.payload,
      idempotencyKey: crypto.randomUUID(),
      toCategory: input.toCategory,
    },
  }
  writesCache = writesCache.map((write) => (write.id === existing.id ? updated : write))
  await persistCurrentWrites()
  return { kind: 'queued', write: updated }
}

/**
 * A correction was applied, but the editor changed the queued target while
 * the request was in flight. Drop the write if it now asks for what the
 * server just did; otherwise re-base it on the revision the server returned
 * (new idempotency key). A write in `conflict` or `failed` keeps its status.
 */
export async function settleCorrectDeathEventWriteAfterSync(
  writeId: string,
  applied: { toCategory: EventCategory; eventRevisionAfter: number },
): Promise<void> {
  await initWriteOutboxStore()
  const target = writesCache.find((write) => write.id === writeId)
  if (!target || target.type !== 'correct-death-event') return

  if (target.payload.toCategory === applied.toCategory) {
    await removeWriteByDedupeKey(target.dedupeKey)
    return
  }

  const status: WriteStatus =
    target.status === 'conflict' || target.status === 'failed' ? target.status : 'pending'

  writesCache = writesCache.map((write) =>
    write.id === writeId
      ? {
          ...target,
          ...touched(target),
          status,
          payload: {
            ...target.payload,
            idempotencyKey: crypto.randomUUID(),
            expectedEventRevision: applied.eventRevisionAfter,
          },
          context: { ...target.context, baseCategory: applied.toCategory },
        }
      : write,
  )
  await persistCurrentWrites()
}

/**
 * Conscious re-submit of a conflicted correction on the latest event state.
 * Returns `already_applied` (and drops the write) when the event already has
 * the category the editor wanted.
 */
export async function requeueConflictedCorrection(
  writeId: string,
  fresh: { category: EventCategory; revision: number },
): Promise<'requeued' | 'already_applied' | 'not_found'> {
  await initWriteOutboxStore()
  const target = writesCache.find((write) => write.id === writeId)
  if (!target || target.status !== 'conflict' || target.type !== 'correct-death-event') {
    return 'not_found'
  }

  if (fresh.category === target.payload.toCategory) {
    await removeWriteByDedupeKey(target.dedupeKey)
    return 'already_applied'
  }

  writesCache = writesCache.map((write) =>
    write.id === writeId
      ? {
          ...target,
          ...touched(target),
          status: 'pending' satisfies WriteStatus,
          attempts: 0,
          lastError: undefined,
          payload: {
            ...target.payload,
            idempotencyKey: crypto.randomUUID(),
            expectedEventRevision: fresh.revision,
          },
          context: { ...target.context, baseCategory: fresh.category },
        }
      : write,
  )
  await persistCurrentWrites()
  return 'requeued'
}

export function __resetWriteOutboxStoreForTests(
  writes: PendingWrite[] = [],
  options?: { keepInMemory?: boolean },
): void {
  writesCache = writes
  initPromise = options?.keepInMemory ? Promise.resolve() : null
  notifyListeners()
}
