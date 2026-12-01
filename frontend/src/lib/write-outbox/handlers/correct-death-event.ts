import { fetchCreateCorrection } from '../../../api/api'
import type { CorrectionResponse } from '../../../api/types'
import type { CorrectDeathEventWrite } from '../types'

/**
 * Sends the queued correction as-is. A `stale_event_revision` 409 propagates
 * to the sync loop, which parks the write in `conflict`; the revision is never
 * rewritten here to force a change through.
 */
export async function syncCorrectDeathEvent(
  write: CorrectDeathEventWrite,
): Promise<CorrectionResponse> {
  const { eventId, ...request } = write.payload
  return fetchCreateCorrection(eventId, request)
}
