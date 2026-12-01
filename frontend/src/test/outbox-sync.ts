import { vi } from 'vitest'
import { __waitForOutboxSyncIdleForTests } from '../lib/write-outbox/sync'

/**
 * With fake timers: let the outbox sync settle, firing scheduled timers (such
 * as a backoff retry) until no sync is running and no timer is left.
 */
export async function drainOutboxSync(maxRounds = 20): Promise<void> {
  for (let round = 0; round < maxRounds; round += 1) {
    await __waitForOutboxSyncIdleForTests()
    if (vi.getTimerCount() === 0) return
    await vi.runOnlyPendingTimersAsync()
  }
  await __waitForOutboxSyncIdleForTests()
}
