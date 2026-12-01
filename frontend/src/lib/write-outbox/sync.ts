import type { QueryClient } from '@tanstack/react-query'
import {
  getUserFacingErrorMessage,
  isAppliedWriteWithUnreadableResponse,
  isRetryableError,
  isRevisionConflictError,
} from '../../utils/api-error'
import { applyStatRowRevisionsToCache } from '../player-stats-cache'
import { getAccessToken } from '../../utils/token'
import { getCurrentAuthScope } from './auth-scope'
import { sendWrite, type WriteSyncOutcome } from './handlers'
import { applyCorrectionToEventCaches, invalidateCorrectionQueries } from './reconcile-corrections'
import { invalidateSetPlayerStatsQueries } from './reconcile-queries'
import {
  claimWriteForSync,
  completeSyncedWrite,
  getOutboxWrites,
  refreshOutboxFromStorage,
  releaseOrphanedSyncingWrites,
  resetFailedWritesForManualRetry,
  resetWriteForManualRetry,
  settleCorrectDeathEventWriteAfterSync,
  settleSetPlayerStatsWriteAfterSync,
  updateWrite,
} from './store'
import { getWriteVersion, type PendingWrite } from './types'

export const MAX_AUTO_SYNC_ATTEMPTS = 5
export const OUTBOX_SYNC_LOCK_NAME = 'yeetcraft-outbox-sync'

const BASE_RETRY_DELAY_MS = 2_000
const MAX_RETRY_DELAY_MS = 30_000

let activeSync: Promise<void> | null = null
let rerunRequested = false
let retryTimer: ReturnType<typeof setTimeout> | null = null
let retryClient: QueryClient | null = null

export function getRetryDelayMs(attempts: number): number {
  return Math.min(MAX_RETRY_DELAY_MS, BASE_RETRY_DELAY_MS * 2 ** attempts)
}

function getAuthScopeMismatchMessage(): string {
  return 'Saved under a different access link. Restore the original link to sync.'
}

const MISSING_ACCESS_LINK_MESSAGE = 'Missing access link. Use the shared link to sync.'

type WriteAttemptEligibility = {
  attempt: boolean
  reason?: string
  stayPending?: boolean
}

function shouldAttemptWrite(
  write: PendingWrite,
  currentAuthScope: string | null,
  now: number,
): WriteAttemptEligibility {
  if (!currentAuthScope) {
    return {
      attempt: false,
      reason: MISSING_ACCESS_LINK_MESSAGE,
      stayPending: true,
    }
  }

  if (write.authScope === null) {
    return {
      attempt: false,
      reason: MISSING_ACCESS_LINK_MESSAGE,
      stayPending: true,
    }
  }

  if (write.authScope !== currentAuthScope) {
    return { attempt: false, reason: getAuthScopeMismatchMessage() }
  }

  // ADR 002: never blindly resend a payload the server already called stale.
  // `failed` waits for a manual retry; `syncing` is in flight.
  if (write.status !== 'pending') {
    return { attempt: false }
  }

  if (write.attempts >= MAX_AUTO_SYNC_ATTEMPTS) {
    return { attempt: false, reason: 'Automatic sync attempts exhausted. Retry manually.' }
  }

  // Backoff after a retryable failure: the retry timer comes back for it.
  if (write.nextAttemptAt !== undefined && write.nextAttemptAt > now) {
    return { attempt: false, stayPending: true }
  }

  return { attempt: true }
}

function hasCrossTabLocks(): boolean {
  return typeof navigator !== 'undefined' && Boolean(navigator.locks?.request)
}

async function runWithOptionalLock(task: () => Promise<void>): Promise<void> {
  if (hasCrossTabLocks()) {
    await navigator.locks.request(OUTBOX_SYNC_LOCK_NAME, task)
    return
  }

  await task()
}

/**
 * True when `current` is not the exact content that was sent: a different
 * write now holds the dedupe key (removed and recreated), or its version
 * moved. A counter, unlike a millisecond timestamp, can't miss an edit made
 * in the same millisecond the sync started.
 */
function changedSinceSend(current: PendingWrite, sent: PendingWrite, sentVersion: number): boolean {
  return current.id !== sent.id || getWriteVersion(current) !== sentVersion
}

function findCurrent(sent: PendingWrite): PendingWrite | undefined {
  return getOutboxWrites().find((write) => write.dedupeKey === sent.dedupeKey)
}

async function invalidateWriteQueries(
  queryClient: QueryClient,
  write: PendingWrite,
): Promise<void> {
  if (write.type === 'set-player-stats') {
    await invalidateSetPlayerStatsQueries(queryClient, write.payload)
  } else {
    await invalidateCorrectionQueries(queryClient, write.context)
  }
}

async function handleSyncSuccess(
  queryClient: QueryClient,
  write: PendingWrite,
  sentVersion: number,
  outcome: WriteSyncOutcome,
): Promise<void> {
  const completion = await completeSyncedWrite(write, sentVersion)

  if (completion.removed) {
    if (write.type === 'set-player-stats' && outcome.type === 'set-player-stats') {
      applyStatRowRevisionsToCache(queryClient, write.payload, outcome.rows)
      await invalidateSetPlayerStatsQueries(queryClient, write.payload)
    }
    if (write.type === 'correct-death-event' && outcome.type === 'correct-death-event') {
      applyCorrectionToEventCaches(queryClient, outcome.response.correction)
      await invalidateCorrectionQueries(queryClient, write.context)
    }
    return
  }

  const current = completion.current
  if (!current) return

  // Edited mid-flight: keep only what the server has not applied yet,
  // never resend the rows it just accepted, and never lift a conflict.
  if (
    current.type === 'set-player-stats' &&
    write.type === 'set-player-stats' &&
    outcome.type === 'set-player-stats'
  ) {
    await settleSetPlayerStatsWriteAfterSync(current.id, write.payload, outcome.rows)
    applyStatRowRevisionsToCache(queryClient, write.payload, outcome.rows)
  }
  if (current.type === 'correct-death-event' && outcome.type === 'correct-death-event') {
    await settleCorrectDeathEventWriteAfterSync(current.id, outcome.response.correction)
    applyCorrectionToEventCaches(queryClient, outcome.response.correction)
    await invalidateCorrectionQueries(queryClient, current.context)
  }
}

/**
 * The server applied the write (2xx) but its response failed validation.
 * Settle it as applied and refetch, never resend it: a stats write would
 * conflict with its own success, a correction would be replayed.
 */
async function handleAppliedWithoutResponse(
  queryClient: QueryClient,
  write: PendingWrite,
  sentVersion: number,
): Promise<void> {
  const completion = await completeSyncedWrite(write, sentVersion)
  const current = completion.removed ? undefined : completion.current

  if (current && current.id === write.id) {
    if (current.type === 'set-player-stats' && write.type === 'set-player-stats') {
      // Revisions are unknown: kept rows keep their baseline, so a row edited
      // on top of the sent value comes back as a conflict to review.
      await settleSetPlayerStatsWriteAfterSync(current.id, write.payload, [])
    } else if (current.status === 'syncing') {
      await updateWrite(current.id, { status: 'pending' })
    }
  }

  await invalidateWriteQueries(queryClient, write)
}

async function handleSyncError(
  queryClient: QueryClient,
  write: PendingWrite,
  sentVersion: number,
  error: unknown,
): Promise<void> {
  if (isAppliedWriteWithUnreadableResponse(error)) {
    await handleAppliedWithoutResponse(queryClient, write, sentVersion)
    return
  }

  await refreshOutboxFromStorage()
  const current = findCurrent(write)
  const message = getUserFacingErrorMessage(error)
  const nextAttempts = write.attempts + 1

  // Checked before the "changed during sync" branch: the server rejected the
  // whole batch as stale, and rows merged in mid-flight keep the same stale
  // baseline, so the write must not go back to pending for a blind resend.
  // Only the write that was sent can be in conflict: a write created under the
  // same key while the request was in flight was never sent.
  if (current && current.id === write.id && isRevisionConflictError(error)) {
    // Keep the payload for review; drop the optimistic overlay by
    // refetching so the user sees the newer server totals.
    await updateWrite(current.id, {
      status: 'conflict',
      attempts: nextAttempts,
      lastError: message,
      nextAttemptAt: undefined,
    })
    await invalidateWriteQueries(queryClient, current)
    return
  }

  if (!current || changedSinceSend(current, write, sentVersion)) {
    if (current?.id === write.id && current.status === 'syncing') {
      await updateWrite(current.id, { status: 'pending' })
    }
    return
  }

  if (!isRetryableError(error) || nextAttempts >= MAX_AUTO_SYNC_ATTEMPTS) {
    await updateWrite(write.id, {
      status: 'failed',
      attempts: nextAttempts,
      lastError: message,
      nextAttemptAt: undefined,
    })
    return
  }

  // Back off without holding up the loop (or the cross-tab lock): the write
  // stays pending and the retry timer sends it once `nextAttemptAt` passes.
  await updateWrite(write.id, {
    status: 'pending',
    attempts: nextAttempts,
    lastError: message,
    nextAttemptAt: Date.now() + getRetryDelayMs(nextAttempts),
  })
}

async function processWrite(
  queryClient: QueryClient,
  queued: PendingWrite,
  currentAuthScope: string | null,
): Promise<void> {
  // The loop's list is a snapshot from when the loop started, and earlier
  // writes may have taken a while. Re-read storage (another tab may have sent,
  // removed or edited it) and send what is queued now.
  await refreshOutboxFromStorage()
  const write = getOutboxWrites().find((entry) => entry.id === queued.id)
  if (!write) return

  const eligibility = shouldAttemptWrite(write, currentAuthScope, Date.now())
  if (!eligibility.attempt) {
    if (eligibility.reason && write.status === 'pending' && !eligibility.stayPending) {
      await updateWrite(write.id, {
        status: 'failed',
        lastError: eligibility.reason,
      })
    }
    return
  }

  const sentVersion = getWriteVersion(write)
  const claimed = await claimWriteForSync(write.id, sentVersion)
  if (!claimed) return

  let outcome: WriteSyncOutcome
  try {
    outcome = await sendWrite(claimed)
  } catch (error) {
    await handleSyncError(queryClient, claimed, sentVersion, error)
    return
  }
  await handleSyncSuccess(queryClient, claimed, sentVersion, outcome)
}

async function runSyncLoop(queryClient: QueryClient): Promise<void> {
  // Runs inside the cross-tab sync lock (when available), so no other tab is
  // sending: any `syncing` write left behind belongs to a closed tab.
  await releaseOrphanedSyncingWrites({ holdsCrossTabSyncLock: hasCrossTabLocks() })

  const currentAuthScope = await getCurrentAuthScope()
  const pendingWrites = (await refreshOutboxFromStorage()).filter(
    (write) => write.status === 'pending',
  )

  for (const write of pendingWrites) {
    await processWrite(queryClient, write, currentAuthScope)
  }
}

function clearRetryTimer(): void {
  if (retryTimer !== null) {
    clearTimeout(retryTimer)
    retryTimer = null
  }
}

/**
 * Never fire sooner than this. A write that was already due but skipped (it
 * became due while the loop was busy, or there is no access link) must not
 * turn the timer into a busy loop.
 */
const MIN_RETRY_TIMER_MS = 1_000

/**
 * Schedule the next automatic attempt for the earliest backed-off write.
 * Offline, the timer does nothing: reconnecting triggers a sync anyway.
 * Without an access link nothing can be sent; restoring the link reloads the
 * page and syncs on startup.
 */
function scheduleRetry(queryClient: QueryClient): void {
  clearRetryTimer()
  if (!getAccessToken()) return
  const due = getOutboxWrites()
    .filter(
      (write) =>
        write.status === 'pending' &&
        write.attempts < MAX_AUTO_SYNC_ATTEMPTS &&
        write.nextAttemptAt !== undefined,
    )
    .map((write) => write.nextAttemptAt as number)
  if (due.length === 0) return

  const delay = Math.max(MIN_RETRY_TIMER_MS, Math.min(...due) - Date.now())
  retryClient = queryClient
  retryTimer = setTimeout(() => {
    retryTimer = null
    const client = retryClient
    if (!client) return
    if (typeof navigator !== 'undefined' && navigator.onLine === false) return
    void syncOutbox(client)
  }, delay)
}

export async function syncOutbox(queryClient: QueryClient): Promise<void> {
  if (activeSync) {
    // The active loop took its pending list before this call, so a write
    // queued since (a new edit, a re-applied conflict) would be missed.
    // Ask the loop to run again before it settles.
    rerunRequested = true
    return activeSync
  }

  clearRetryTimer()

  activeSync = runWithOptionalLock(async () => {
    do {
      rerunRequested = false
      await runSyncLoop(queryClient)
    } while (rerunRequested)
  }).finally(() => {
    activeSync = null
    scheduleRetry(queryClient)
  })

  return activeSync
}

export async function retryOutboxSync(queryClient: QueryClient, writeId?: string): Promise<void> {
  if (writeId) {
    await resetWriteForManualRetry(writeId)
  } else {
    await resetFailedWritesForManualRetry()
  }
  await syncOutbox(queryClient)
}

export function __resetOutboxSyncForTests(): void {
  clearRetryTimer()
  activeSync = null
  rerunRequested = false
  retryClient = null
}

/** Resolves once no sync loop is running in this tab. */
export async function __waitForOutboxSyncIdleForTests(): Promise<void> {
  while (activeSync) {
    await activeSync.catch(() => undefined)
  }
}

export async function __processWriteForTests(
  queryClient: QueryClient,
  write: PendingWrite,
): Promise<void> {
  await processWrite(queryClient, write, await getCurrentAuthScope())
}
