import { fetchSetStatsBatch } from '../../../api/api'
import type { StatRow } from '../../../api/types'
import type { SetPlayerStatsWrite } from '../types'

/**
 * Sends the queued payload as-is, including each row's `expectedRevision`.
 * A `stale_revision` 409 propagates to the sync loop, which parks the write
 * in `conflict`; this handler never rewrites revisions to force a write.
 */
export async function syncSetPlayerStats(write: SetPlayerStatsWrite): Promise<StatRow[]> {
  return fetchSetStatsBatch(write.payload)
}
