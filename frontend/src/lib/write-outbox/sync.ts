import type { QueryClient } from '@tanstack/react-query'
import {
  getUserFacingErrorMessage,
  isRetryableError,
  isRevisionConflictError,
} from '../../utils/api-error'
import { applyStatRowRevisionsToCache } from '../player-stats-cache'
import { getAccessToken } from '../../utils/token'
import { sendWrite } from './handlers'
import { applyCorrectionToEventCaches, invalidateCorrectionQueries } from './reconcile-corrections'
import { invalidateSetPlayerStatsQueries } from './reconcile-queries'
import {
  findWriteByDedupeKey,
  findWriteById,
  getOutboxWrites,
  initWriteOutboxStore,
  removeWriteByDedupeKey,
  resetFailedWritesForManualRetry,
  settleCorrectDeathEventWriteAfterSync,
  settleSetPlayerStatsWriteAfterSync,
  resetWriteForManualRetry,
  updateWrite,
} from './store'
import { getWriteVersion, type PendingWrite } from './types'

export const MAX_AUTO_SYNC_ATTEMPTS = 5
export const OUTBOX_SYNC_LOCK_NAME = 'yeetcraft-outbox-sync'

const BASE_RETRY_DELAY_MS = 2_000
const MAX_RETRY_DELAY_MS = 30_000

let activeSync: Promise<void> | null = null
let syncGeneration = 0
let rerunRequested = false

function getRetryDelayMs(attempts: number): number {
  return Math.min(MAX_RETRY_DELAY_MS, BASE_RETRY_DELAY_MS * 2 ** attempts)
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    window.setTimeout(resolve, ms)
  })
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

function shouldAttemptWrite(write: PendingWrite): WriteAttemptEligibility {
  const currentToken = getAccessToken()

  if (!currentToken) {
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

  if (write.authScope !== currentToken) {
    return { attempt: false, reason: getAuthScopeMismatchMessage() }
  }

  if (write.status === 'failed') {
    return { attempt: false }
  }

  if (write.status === 'syncing') {
    return { attempt: false }
  }

  // ADR 002: never blindly resend a payload the server already called stale.
  if (write.status === 'conflict') {
    return { attempt: false }
  }

  if (write.attempts >= MAX_AUTO_SYNC_ATTEMPTS) {
    return { attempt: false, reason: 'Automatic sync attempts exhausted. Retry manually.' }
  }

  return { attempt: true }
}

async function runWithOptionalLock(task: () => Promise<void>): Promise<void> {
  if (typeof navigator !== 'undefined' && 'locks' in navigator && navigator.locks?.request) {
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

async function releaseStaleSyncingWrite(write: PendingWrite, sentVersion: number): Promise<void> {
  const current = findWriteByDedupeKey(write.dedupeKey)
  if (!current || current.id !== write.id || current.status !== 'syncing') return
  if (changedSinceSend(current, write, sentVersion)) {
    await updateWrite(current.id, { status: 'pending' })
  }
}

async function processWrite(
  queryClient: QueryClient,
  queued: PendingWrite,
  generation: number,
): Promise<void> {
  // The loop's list is a snapshot from when the loop started, and earlier
  // writes may have taken a while (requests, backoff). Send what is queued
  // now, so an edit made in between is neither sent stale nor masked.
  const write = findWriteById(queued.id)
  if (!write) return

  const eligibility = shouldAttemptWrite(write)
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
  await updateWrite(write.id, { status: 'syncing' })

  try {
    const outcome = await sendWrite(write)

    if (generation !== syncGeneration) {
      await releaseStaleSyncingWrite(write, sentVersion)
      return
    }

    const current = findWriteByDedupeKey(write.dedupeKey)
    if (!current) return

    if (changedSinceSend(current, write, sentVersion)) {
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
      return
    }

    await removeWriteByDedupeKey(write.dedupeKey)
    if (write.type === 'set-player-stats' && outcome.type === 'set-player-stats') {
      applyStatRowRevisionsToCache(queryClient, write.payload, outcome.rows)
      await invalidateSetPlayerStatsQueries(queryClient, write.payload)
    }
    if (write.type === 'correct-death-event' && outcome.type === 'correct-death-event') {
      applyCorrectionToEventCaches(queryClient, outcome.response.correction)
      await invalidateCorrectionQueries(queryClient, write.context)
    }
  } catch (error) {
    if (generation !== syncGeneration) {
      await releaseStaleSyncingWrite(write, sentVersion)
      return
    }

    const current = findWriteByDedupeKey(write.dedupeKey)
    const message = getUserFacingErrorMessage(error)
    const nextAttempts = write.attempts + 1

    // Checked before the "changed during sync" branch: the server rejected the
    // whole batch as stale, and rows merged in mid-flight keep the same stale
    // baseline, so the write must not go back to pending for a blind resend.
    if (current && isRevisionConflictError(error)) {
      // Keep the payload for review; drop the optimistic overlay by
      // refetching so the user sees the newer server totals.
      await updateWrite(current.id, {
        status: 'conflict',
        attempts: nextAttempts,
        lastError: message,
      })
      if (current.type === 'set-player-stats') {
        await invalidateSetPlayerStatsQueries(queryClient, current.payload)
      } else {
        await invalidateCorrectionQueries(queryClient, current.context)
      }
      return
    }

    if (!current || changedSinceSend(current, write, sentVersion)) {
      if (current?.status === 'syncing') {
        await updateWrite(current.id, { status: 'pending' })
      }
      return
    }

    if (!isRetryableError(error)) {
      await updateWrite(write.id, {
        status: 'failed',
        attempts: nextAttempts,
        lastError: message,
      })
      return
    }

    if (nextAttempts >= MAX_AUTO_SYNC_ATTEMPTS) {
      await updateWrite(write.id, {
        status: 'failed',
        attempts: nextAttempts,
        lastError: message,
      })
      return
    }

    await updateWrite(write.id, {
      status: 'pending',
      attempts: nextAttempts,
      lastError: message,
    })

    await sleep(getRetryDelayMs(nextAttempts))
  }
}

async function runSyncLoop(queryClient: QueryClient, generation: number): Promise<void> {
  await initWriteOutboxStore()

  const pendingWrites = getOutboxWrites().filter((write) => write.status === 'pending')

  for (const write of pendingWrites) {
    if (generation !== syncGeneration) return
    await processWrite(queryClient, write, generation)
  }
}

export async function syncOutbox(queryClient: QueryClient): Promise<void> {
  if (activeSync) {
    // The active loop took its pending list before this call, so a write
    // queued since (a new edit, a re-applied conflict) would be missed.
    // Ask the loop to run again before it settles.
    rerunRequested = true
    return activeSync
  }

  const generation = ++syncGeneration

  activeSync = runWithOptionalLock(async () => {
    do {
      rerunRequested = false
      await runSyncLoop(queryClient, generation)
    } while (rerunRequested && generation === syncGeneration)
  }).finally(() => {
    activeSync = null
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
  activeSync = null
  syncGeneration = 0
  rerunRequested = false
}

export async function __processWriteForTests(
  queryClient: QueryClient,
  write: PendingWrite,
  generation: number,
): Promise<void> {
  await processWrite(queryClient, write, generation)
}
