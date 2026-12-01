import type { StatRow } from '../../api/types'
import type { SetPlayerStatsBatchRequest } from './types'
import { mergeSetPlayerStatsPayload } from './merge'
import { loadOutboxSnapshot, persistOutboxSnapshot, quarantineOutboxEntries } from './storage'
import { fingerprintAccessToken, getCurrentAuthScope, isAuthScopeFingerprint } from './auth-scope'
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

/*
 * IndexedDB is the source of truth for the outbox, shared by every open tab.
 * Each change re-reads the stored snapshot and writes it back inside one
 * critical section (an in-tab queue plus a cross-tab navigator.locks lock), so
 * a tab never saves its stale copy over another tab's change. `writesCache` is
 * only this tab's latest read, for synchronous UI reads. After a change the
 * tab broadcasts on a BroadcastChannel; other tabs re-read and notify their
 * subscribers.
 */

type OutboxListener = (writes: readonly PendingWrite[]) => void

/** Called when another tab changed the outbox, after this tab re-read it. */
export type OutboxRemoteChangeListener = (
  previous: readonly PendingWrite[],
  next: readonly PendingWrite[],
) => void

export const OUTBOX_STORE_LOCK_NAME = 'yeetcraft-outbox-store'
export const OUTBOX_CHANNEL_NAME = 'yeetcraft-outbox'

/** Longer than the 45 s request timeout, so a live send never loses its lease. */
export const SYNC_LEASE_MS = 2 * 60_000

/**
 * Owner id for `syncing` leases taken by this tab. Only needs to differ
 * between tabs, so it doesn't use crypto.randomUUID (missing outside secure
 * contexts, which would break the app on import, not only on writes).
 */
export const OUTBOX_TAB_ID = `tab-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`

/** Fields for a content change: new timestamp and the next version. */
function touched(
  write: Pick<PendingWrite, 'version'>,
): Pick<PendingWrite, 'updatedAt' | 'version'> {
  return { updatedAt: new Date().toISOString(), version: getWriteVersion(write) + 1 }
}

/** A write leaving `syncing` drops its lease. */
function withoutLease<T extends PendingWrite>(write: T): T {
  if (write.status === 'syncing' || write.syncLease === undefined) return write
  const rest = { ...write }
  delete rest.syncLease
  return rest
}

let writesCache: PendingWrite[] = []
let writesCacheJson = '[]'
let initPromise: Promise<void> | null = null
let lockTail: Promise<unknown> = Promise.resolve()
let channel: BroadcastChannel | null | undefined
const listeners = new Set<OutboxListener>()
const remoteListeners = new Set<OutboxRemoteChangeListener>()

function notifyListeners(): void {
  const snapshot = [...writesCache]
  for (const listener of listeners) {
    listener(snapshot)
  }
}

/** Replace this tab's copy. Returns false (and keeps the old reference) when nothing changed. */
function setCache(next: PendingWrite[]): boolean {
  const json = JSON.stringify(next)
  if (json === writesCacheJson) return false
  writesCache = next
  writesCacheJson = json
  return true
}

function requestCrossTabLock<T>(task: () => Promise<T>): Promise<T> {
  const locks = typeof navigator === 'undefined' ? undefined : navigator.locks
  if (locks?.request) {
    return locks.request(OUTBOX_STORE_LOCK_NAME, task) as Promise<T>
  }
  return task()
}

/**
 * Critical section for every read-modify-write of the stored outbox. The
 * in-tab queue keeps this tab's changes ordered even where navigator.locks is
 * missing; the lock keeps tabs from interleaving. Never nest calls.
 */
function withStoreLock<T>(task: () => Promise<T>): Promise<T> {
  const run = lockTail.then(() => requestCrossTabLock(task))
  lockTail = run.catch(() => undefined)
  return run
}

function ensureChannel(): void {
  if (channel !== undefined) return
  channel =
    typeof BroadcastChannel === 'function' ? new BroadcastChannel(OUTBOX_CHANNEL_NAME) : null
  if (!channel) return
  channel.addEventListener('message', () => {
    void handleRemoteChange()
  })
  // Node (unit tests) would otherwise stay alive for an open channel.
  ;(channel as unknown as { unref?: () => void }).unref?.()
}

function broadcastChange(): void {
  channel?.postMessage({ type: 'changed', from: OUTBOX_TAB_ID })
}

/**
 * What remote listeners last saw. Compared against instead of this tab's
 * cache: a local read may already have picked up the other tab's change
 * before its message arrived, and listeners must still hear about it.
 */
let remoteBaseline: readonly PendingWrite[] = []

async function handleRemoteChange(): Promise<void> {
  let next: readonly PendingWrite[]
  try {
    next = await refreshOutboxFromStorage()
  } catch {
    // The next change or read re-reads storage anyway.
    return
  }
  const previous = remoteBaseline
  if (next === previous) return
  remoteBaseline = next
  for (const listener of remoteListeners) {
    listener(previous, next)
  }
}

/** Raw keys stored by older builds become fingerprints. */
async function migrateRawAuthScopes(writes: PendingWrite[]): Promise<PendingWrite[]> {
  const needsMigration = writes.some(
    (write) => write.authScope !== null && !isAuthScopeFingerprint(write.authScope),
  )
  if (!needsMigration) return writes
  return Promise.all(
    writes.map(async (write) =>
      write.authScope === null || isAuthScopeFingerprint(write.authScope)
        ? write
        : { ...write, authScope: await fingerprintAccessToken(write.authScope) },
    ),
  )
}

/** Read, validate and migrate the stored outbox. Call only inside `withStoreLock`. */
async function readStoredWrites(): Promise<PendingWrite[]> {
  const { writes, invalid } = await loadOutboxSnapshot()
  const migrated = await migrateRawAuthScopes(writes)
  if (invalid.length > 0) {
    await quarantineOutboxEntries(invalid)
  }
  if (invalid.length > 0 || migrated !== writes) {
    await persistOutboxSnapshot(migrated)
  }
  return migrated
}

type OutboxTransform<T> = (writes: readonly PendingWrite[]) => {
  /** The new outbox; omit when nothing changed. */
  writes?: PendingWrite[]
  result: T
}

/** Re-read the stored outbox, apply `transform`, and save the result, all under the lock. */
async function mutateOutbox<T>(transform: OutboxTransform<T>): Promise<T> {
  ensureChannel()
  return withStoreLock(async () => {
    const stored = await readStoredWrites()
    const { writes: next, result } = transform(stored)
    if (next) {
      await persistOutboxSnapshot(next)
      broadcastChange()
    }
    if (setCache(next ?? stored)) notifyListeners()
    return result
  })
}

/** Re-read the stored outbox into this tab's copy and return it. */
export async function refreshOutboxFromStorage(): Promise<readonly PendingWrite[]> {
  ensureChannel()
  return withStoreLock(async () => {
    const stored = await readStoredWrites()
    if (setCache(stored)) notifyListeners()
    return writesCache
  })
}

/**
 * First read of the stored outbox. A failed read is not cached: the next call
 * tries again, so one IndexedDB hiccup at startup doesn't break the outbox
 * until reload.
 */
export async function initWriteOutboxStore(): Promise<void> {
  if (!initPromise) {
    const attempt = refreshOutboxFromStorage().then(() => undefined)
    initPromise = attempt
    attempt.catch(() => {
      if (initPromise === attempt) initPromise = null
    })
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

export function subscribeOutboxRemoteChanges(listener: OutboxRemoteChangeListener): () => void {
  ensureChannel()
  if (remoteListeners.size === 0) remoteBaseline = writesCache
  remoteListeners.add(listener)
  return () => {
    remoteListeners.delete(listener)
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

/**
 * True when the stored outbox (re-read, so it includes other tabs) has a
 * `pending` or `syncing` write for the player × season. A new edit for that
 * cell must then join the outbox instead of racing the queued send.
 */
export async function hasOptimisticSetPlayerStatsWrite(
  playerId: string,
  seasonId: string,
): Promise<boolean> {
  await refreshOutboxFromStorage()
  const write = findSetPlayerStatsWrite(playerId, seasonId)
  return write !== undefined && OPTIMISTIC_WRITE_STATUSES.includes(write.status)
}

export async function removeWriteByDedupeKey(dedupeKey: string): Promise<void> {
  await mutateOutbox((writes) => {
    const next = writes.filter((write) => write.dedupeKey !== dedupeKey)
    return next.length === writes.length
      ? { result: undefined }
      : { writes: next, result: undefined }
  })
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
  const authScope = await getCurrentAuthScope()
  if (!authScope) {
    return null
  }

  const dedupeKey = getSetPlayerStatsDedupeKey(payload)

  return mutateOutbox<SetPlayerStatsWrite>((writes) => {
    const now = new Date().toISOString()
    const existing = writes.find((write) => write.dedupeKey === dedupeKey)

    if (!existing) {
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
      return { writes: [...writes, created], result: created }
    }

    if (existing.type !== 'set-player-stats') {
      throw new Error(`Unexpected write type for dedupe key ${dedupeKey}`)
    }

    const staysInConflict = existing.status === 'conflict' || next.status === 'conflict'

    const updated: SetPlayerStatsWrite = withoutLease({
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
    })

    return {
      writes: writes.map((write) => (write.id === existing.id ? updated : write)),
      result: updated,
    }
  })
}

/**
 * A direct (online) save succeeded for some dungeons. Drop only those rows
 * from the queued write so queued edits for other dungeons, including rows in
 * `conflict`, are kept. Removes the write when no rows remain.
 */
export async function removeSupersededSetPlayerStatsRows(
  request: SetPlayerStatsBatchRequest,
): Promise<void> {
  const dedupeKey = getSetPlayerStatsDedupeKey(request)
  await mutateOutbox((writes) => {
    const existing = writes.find((write) => write.dedupeKey === dedupeKey)
    if (!existing || existing.type !== 'set-player-stats') return { result: undefined }
    // Also applies while the write is `syncing`: bumping the version makes the
    // in-flight sync settle against the trimmed payload, so a failed sync can
    // never resend an older row over this newer save.

    const savedDungeonIds = new Set(request.stats.map((row) => row.dungeonId))
    const remaining = existing.payload.stats.filter((row) => !savedDungeonIds.has(row.dungeonId))

    if (remaining.length === 0) {
      return { writes: writes.filter((write) => write.id !== existing.id), result: undefined }
    }

    if (remaining.length === existing.payload.stats.length) return { result: undefined }

    return {
      writes: writes.map((write) =>
        write.id === existing.id
          ? {
              ...existing,
              ...touched(existing),
              payload: { ...existing.payload, stats: remaining },
            }
          : write,
      ),
      result: undefined,
    }
  })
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
  await mutateOutbox((writes) => {
    const target = writes.find((write) => write.id === writeId)
    if (!target || target.type !== 'set-player-stats') return { result: undefined }

    const remaining = target.payload.stats.filter(
      (row) => !sentPayload.stats.some((sent) => isSameRow(row, sent)),
    )

    if (remaining.length === 0) {
      return { writes: writes.filter((write) => write.id !== writeId), result: undefined }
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

    const settled: SetPlayerStatsWrite = withoutLease({
      ...target,
      ...touched(target),
      status,
      nextAttemptAt: undefined,
      payload: { ...target.payload, stats },
    })

    return {
      writes: writes.map((write) => (write.id === writeId ? settled : write)),
      result: undefined,
    }
  })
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
  return mutateOutbox((writes) => {
    const target = writes.find((write) => write.id === writeId)
    if (!target || target.status !== 'conflict' || target.type !== 'set-player-stats') {
      return { result: false }
    }

    return {
      writes: writes.map((write) =>
        write.id === writeId
          ? {
              ...target,
              ...touched(target),
              payload,
              status: 'pending' satisfies WriteStatus,
              attempts: 0,
              lastError: undefined,
              nextAttemptAt: undefined,
            }
          : write,
      ),
      result: true,
    }
  })
}

export type WriteBookkeepingPatch = Partial<
  Pick<PendingWrite, 'status' | 'attempts' | 'lastError' | 'nextAttemptAt'>
>

/**
 * Sync bookkeeping (status, attempts, lastError, backoff). Does not bump
 * `version`: these updates are not content changes and must not look like one.
 */
export async function updateWrite(id: string, patch: WriteBookkeepingPatch): Promise<void> {
  await mutateOutbox((writes) => {
    if (!writes.some((write) => write.id === id)) return { result: undefined }
    return {
      writes: writes.map((write) =>
        write.id === id
          ? withoutLease({ ...write, ...patch, updatedAt: new Date().toISOString() })
          : write,
      ),
      result: undefined,
    }
  })
}

/**
 * Take a `pending` write for sending: mark it `syncing` with this tab's lease.
 * Returns null (and changes nothing) when the stored write is gone, no longer
 * `pending`, or has changed since `expectedVersion`.
 */
export async function claimWriteForSync(
  id: string,
  expectedVersion: number,
): Promise<PendingWrite | null> {
  return mutateOutbox<PendingWrite | null>((writes) => {
    const target = writes.find((write) => write.id === id)
    if (!target || target.status !== 'pending' || getWriteVersion(target) !== expectedVersion) {
      return { result: null }
    }
    const claimed: PendingWrite = {
      ...target,
      status: 'syncing',
      syncLease: { owner: OUTBOX_TAB_ID, expiresAt: Date.now() + SYNC_LEASE_MS },
      updatedAt: new Date().toISOString(),
    }
    return {
      writes: writes.map((write) => (write.id === id ? claimed : write)),
      result: claimed,
    }
  })
}

export type SyncFailure = {
  message: string
  /** The server called the sent revision stale (`stale_revision` and the like). */
  revisionConflict: boolean
  /** A network, timeout or 5xx failure worth an automatic retry. */
  retryable: boolean
  /** Attempts after which a retryable failure is `failed` instead of retried. */
  maxAttempts: number
  /** Backoff before the next automatic attempt, given the attempts made. */
  retryDelayMs: (attempts: number) => number
}

export type SyncFailureResult =
  /** The sent write is now in `conflict` (as stored). */
  | { kind: 'conflict'; write: PendingWrite }
  /** Gone, replaced, or edited while in flight: left queued, no failure recorded. */
  | { kind: 'changed' }
  | { kind: 'failed' }
  | { kind: 'retry' }

/**
 * Record a failed send of `sent`. Reading the stored write and updating its
 * status happen in one critical section, so an edit another tab makes after
 * the failure is never given this send's status: it is either seen here (and
 * left queued) or applied after the status was recorded.
 */
export async function recordSyncFailure(
  sent: PendingWrite,
  sentVersion: number,
  failure: SyncFailure,
): Promise<SyncFailureResult> {
  return mutateOutbox<SyncFailureResult>((writes) => {
    const current = writes.find((write) => write.dedupeKey === sent.dedupeKey)
    const nextAttempts = sent.attempts + 1
    const patchCurrent = (patch: WriteBookkeepingPatch): PendingWrite[] =>
      writes.map((write) =>
        current && write.id === current.id
          ? withoutLease({ ...write, ...patch, updatedAt: new Date().toISOString() })
          : write,
      )

    // Checked before the "changed during sync" branch: the server rejected the
    // whole batch as stale, and rows merged in mid-flight keep the same stale
    // baseline, so the write must not go back to pending for a blind resend.
    // Only the write that was sent can be in conflict: a write created under
    // the same key while the request was in flight was never sent.
    if (current && current.id === sent.id && failure.revisionConflict) {
      const next = patchCurrent({
        status: 'conflict',
        attempts: nextAttempts,
        lastError: failure.message,
        nextAttemptAt: undefined,
      })
      const write = next.find((entry) => entry.id === current.id) as PendingWrite
      return { writes: next, result: { kind: 'conflict', write } }
    }

    // Not the exact content that was sent: another write now holds the key, or
    // its version moved (a counter, unlike a timestamp, can't miss an edit
    // made in the same millisecond the send started).
    if (!current || current.id !== sent.id || getWriteVersion(current) !== sentVersion) {
      if (current?.id === sent.id && current.status === 'syncing') {
        return { writes: patchCurrent({ status: 'pending' }), result: { kind: 'changed' } }
      }
      return { result: { kind: 'changed' } }
    }

    if (!failure.retryable || nextAttempts >= failure.maxAttempts) {
      return {
        writes: patchCurrent({
          status: 'failed',
          attempts: nextAttempts,
          lastError: failure.message,
          nextAttemptAt: undefined,
        }),
        result: { kind: 'failed' },
      }
    }

    // Back off without holding up the loop (or the cross-tab lock): the write
    // stays pending and the retry timer sends it once `nextAttemptAt` passes.
    return {
      writes: patchCurrent({
        status: 'pending',
        attempts: nextAttempts,
        lastError: failure.message,
        nextAttemptAt: Date.now() + failure.retryDelayMs(nextAttempts),
      }),
      result: { kind: 'retry' },
    }
  })
}

export type CompleteSyncResult =
  | { removed: true }
  /** The write changed (or was replaced) while in flight; `current` holds its dedupe key now. */
  | { removed: false; current: PendingWrite | undefined }

/**
 * The server applied `sent`. Remove it if the stored write is still exactly
 * what was sent; otherwise return what holds its dedupe key now, for the
 * caller to settle.
 */
export async function completeSyncedWrite(
  sent: PendingWrite,
  sentVersion: number,
): Promise<CompleteSyncResult> {
  return mutateOutbox<CompleteSyncResult>((writes) => {
    const current = writes.find((write) => write.dedupeKey === sent.dedupeKey)
    if (current && current.id === sent.id && getWriteVersion(current) === sentVersion) {
      return {
        writes: writes.filter((write) => write.id !== sent.id),
        result: { removed: true },
      }
    }
    return { result: { removed: false, current } }
  })
}

/**
 * Put `syncing` writes whose sender is gone back to `pending`. With
 * navigator.locks the caller holds the cross-tab sync lock and has nothing in
 * flight, so every `syncing` write is orphaned (its tab closed or crashed
 * mid-send). Without it, only expired leases are released.
 */
export async function releaseOrphanedSyncingWrites(options: {
  holdsCrossTabSyncLock: boolean
}): Promise<void> {
  const now = Date.now()
  await mutateOutbox((writes) => {
    const isOrphaned = (write: PendingWrite) =>
      write.status === 'syncing' &&
      (options.holdsCrossTabSyncLock ||
        !write.syncLease ||
        write.syncLease.owner === OUTBOX_TAB_ID ||
        write.syncLease.expiresAt <= now)
    if (!writes.some(isOrphaned)) return { result: undefined }
    return {
      writes: writes.map((write) =>
        isOrphaned(write) ? withoutLease({ ...write, status: 'pending' }) : write,
      ),
      result: undefined,
    }
  })
}

const MANUAL_RETRY_RESET = {
  status: 'pending',
  attempts: 0,
  lastError: undefined,
  nextAttemptAt: undefined,
} as const

export async function resetWriteForManualRetry(writeId: string): Promise<boolean> {
  return mutateOutbox((writes) => {
    const target = writes.find((write) => write.id === writeId)
    if (!target || target.status !== 'failed') return { result: false }

    return {
      writes: writes.map((write) =>
        write.id === writeId ? { ...write, ...touched(write), ...MANUAL_RETRY_RESET } : write,
      ),
      result: true,
    }
  })
}

export async function resetFailedWritesForManualRetry(): Promise<void> {
  await mutateOutbox((writes) => {
    if (!writes.some((write) => write.status === 'failed')) return { result: undefined }
    return {
      writes: writes.map((write) =>
        write.status === 'failed' ? { ...write, ...touched(write), ...MANUAL_RETRY_RESET } : write,
      ),
      result: undefined,
    }
  })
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
  const authScope = await getCurrentAuthScope()
  if (!authScope) return { kind: 'no_access' }

  const dedupeKey = buildCorrectDeathEventDedupeKey(input.eventId)

  return mutateOutbox<QueueCorrectionResult>((writes) => {
    const existing = writes.find((write) => write.dedupeKey === dedupeKey)

    if (!existing) {
      if (input.toCategory === input.context.baseCategory) return { result: { kind: 'unchanged' } }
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
      return { writes: [...writes, created], result: { kind: 'queued', write: created } }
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
      return {
        writes: writes.filter((write) => write.id !== existing.id),
        result: { kind: 'cancelled' },
      }
    }

    if (input.toCategory === existing.payload.toCategory) {
      return { result: { kind: 'queued', write: existing } }
    }

    const updated: CorrectDeathEventWrite = withoutLease({
      ...existing,
      ...touched(existing),
      status: inConflict ? 'conflict' : 'pending',
      attempts: inConflict ? existing.attempts : 0,
      lastError: inConflict ? existing.lastError : undefined,
      nextAttemptAt: inConflict ? existing.nextAttemptAt : undefined,
      authScope,
      payload: {
        ...existing.payload,
        idempotencyKey: crypto.randomUUID(),
        toCategory: input.toCategory,
      },
    })
    return {
      writes: writes.map((write) => (write.id === existing.id ? updated : write)),
      result: { kind: 'queued', write: updated },
    }
  })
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
  await mutateOutbox((writes) => {
    const target = writes.find((write) => write.id === writeId)
    if (!target || target.type !== 'correct-death-event') return { result: undefined }

    if (target.payload.toCategory === applied.toCategory) {
      return { writes: writes.filter((write) => write.id !== writeId), result: undefined }
    }

    const status: WriteStatus =
      target.status === 'conflict' || target.status === 'failed' ? target.status : 'pending'

    const settled: CorrectDeathEventWrite = withoutLease({
      ...target,
      ...touched(target),
      status,
      nextAttemptAt: undefined,
      payload: {
        ...target.payload,
        idempotencyKey: crypto.randomUUID(),
        expectedEventRevision: applied.eventRevisionAfter,
      },
      context: { ...target.context, baseCategory: applied.toCategory },
    })

    return {
      writes: writes.map((write) => (write.id === writeId ? settled : write)),
      result: undefined,
    }
  })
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
  return mutateOutbox<'requeued' | 'already_applied' | 'not_found'>((writes) => {
    const target = writes.find((write) => write.id === writeId)
    if (!target || target.status !== 'conflict' || target.type !== 'correct-death-event') {
      return { result: 'not_found' }
    }

    if (fresh.category === target.payload.toCategory) {
      return { writes: writes.filter((write) => write.id !== writeId), result: 'already_applied' }
    }

    return {
      writes: writes.map((write) =>
        write.id === writeId
          ? {
              ...target,
              ...touched(target),
              status: 'pending' satisfies WriteStatus,
              attempts: 0,
              lastError: undefined,
              nextAttemptAt: undefined,
              payload: {
                ...target.payload,
                idempotencyKey: crypto.randomUUID(),
                expectedEventRevision: fresh.revision,
              },
              context: { ...target.context, baseCategory: fresh.category },
            }
          : write,
      ),
      result: 'requeued',
    }
  })
}

/**
 * Without `writes`: forget this tab's copy, like a reload (storage is kept;
 * the test setup clears it before each test). With `writes`: replace the
 * outbox in memory and in (mocked) storage. The test idb-keyval mock stores
 * synchronously, so the stored copy is in place when this returns.
 */
export function __resetWriteOutboxStoreForTests(writes?: PendingWrite[]): void {
  writesCache = writes ?? []
  writesCacheJson = JSON.stringify(writesCache)
  initPromise = null
  lockTail = Promise.resolve()
  if (writes) void persistOutboxSnapshot(writes)
  notifyListeners()
}
