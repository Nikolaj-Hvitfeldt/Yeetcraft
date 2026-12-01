import type { CorrectionResponse, StatRow } from '../../../api/types'
import type { PendingWrite } from '../types'
import { syncCorrectDeathEvent } from './correct-death-event'
import { syncSetPlayerStats } from './set-player-stats'

export type WriteSyncOutcome =
  | { type: 'set-player-stats'; rows: StatRow[] }
  | { type: 'correct-death-event'; response: CorrectionResponse }

/** Sends one queued write with the handler for its type. */
export async function sendWrite(write: PendingWrite): Promise<WriteSyncOutcome> {
  switch (write.type) {
    case 'set-player-stats':
      return { type: write.type, rows: await syncSetPlayerStats(write) }
    case 'correct-death-event':
      return { type: write.type, response: await syncCorrectDeathEvent(write) }
  }
}
