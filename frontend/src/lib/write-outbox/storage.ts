import { get, set } from 'idb-keyval'
import { z } from 'zod'
import { EventCategorySchema, SetStatsBatchRequestSchema } from '../../api/schemas'
import type { OutboxSnapshot, PendingWrite } from './types'

export const OUTBOX_STORAGE_KEY = 'yeetcraft-write-outbox-v1'

/**
 * Entries that failed validation on load. Kept, not deleted, so a malformed
 * entry (e.g. from an older build) can't break the outbox and is still
 * recoverable by hand.
 */
export const OUTBOX_QUARANTINE_STORAGE_KEY = 'yeetcraft-write-outbox-v1-quarantine'

const WriteBaseShape = {
  id: z.string().min(1),
  createdAt: z.string(),
  updatedAt: z.string(),
  version: z.number().int().nonnegative().optional(),
  attempts: z.number().int().nonnegative(),
  status: z.enum(['pending', 'syncing', 'failed', 'conflict']),
  lastError: z.string().optional(),
  authScope: z.string().nullable(),
  dedupeKey: z.string().min(1),
  nextAttemptAt: z.number().optional(),
  syncLease: z.object({ owner: z.string(), expiresAt: z.number() }).optional(),
}

// Loose objects keep fields this build does not know about, so a newer
// build's entries survive a round trip through an older tab.
const StoredWriteSchema = z.discriminatedUnion('type', [
  z.looseObject({
    ...WriteBaseShape,
    type: z.literal('set-player-stats'),
    payload: SetStatsBatchRequestSchema,
  }),
  z.looseObject({
    ...WriteBaseShape,
    type: z.literal('correct-death-event'),
    payload: z.object({
      eventId: z.string().min(1),
      idempotencyKey: z.string().min(1),
      actor: z.string().min(1),
      expectedEventRevision: z.number().int(),
      toCategory: EventCategorySchema,
    }),
    context: z.object({
      baseCategory: EventCategorySchema,
      playerId: z.string(),
      seasonId: z.string(),
      dungeonId: z.string(),
      label: z.string(),
    }),
  }),
])

export type LoadedOutbox = {
  writes: PendingWrite[]
  /** Raw entries that failed validation and were left out of `writes`. */
  invalid: unknown[]
}

export async function loadOutboxSnapshot(): Promise<LoadedOutbox> {
  const stored = await get<unknown>(OUTBOX_STORAGE_KEY)
  if (!stored || typeof stored !== 'object') return { writes: [], invalid: [] }

  const snapshot = stored as Partial<OutboxSnapshot>
  if (snapshot.version !== 1 || !Array.isArray(snapshot.writes)) {
    return { writes: [], invalid: [] }
  }

  const writes: PendingWrite[] = []
  const invalid: unknown[] = []
  for (const entry of snapshot.writes as unknown[]) {
    const parsed = StoredWriteSchema.safeParse(entry)
    if (parsed.success) {
      writes.push(parsed.data as PendingWrite)
    } else {
      invalid.push(entry)
    }
  }
  return { writes, invalid }
}

export async function persistOutboxSnapshot(writes: PendingWrite[]): Promise<void> {
  const snapshot: OutboxSnapshot = {
    version: 1,
    writes,
  }
  await set(OUTBOX_STORAGE_KEY, snapshot)
}

export async function quarantineOutboxEntries(entries: unknown[]): Promise<void> {
  if (entries.length === 0) return
  const existing = await get<unknown>(OUTBOX_QUARANTINE_STORAGE_KEY)
  const kept = Array.isArray(existing) ? existing : []
  await set(OUTBOX_QUARANTINE_STORAGE_KEY, [...kept, ...entries])
}
