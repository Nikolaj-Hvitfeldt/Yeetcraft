import type { QueryClient } from '@tanstack/react-query'
import type { SetPlayerStatsBatchRequest, SetPlayerStatsWrite } from './types'
import { upsertSetPlayerStatsWrite } from './store'
import { syncOutbox } from './sync'

/**
 * Queue an edit and kick off a sync. Returns the queued write, or null when
 * there is no write access. The write may be in `conflict` when it merged
 * into one awaiting review; it is not sent until the user resolves it.
 */
export async function enqueueSetPlayerStatsWrite(
  queryClient: QueryClient,
  request: SetPlayerStatsBatchRequest,
): Promise<SetPlayerStatsWrite | null> {
  const write = await upsertSetPlayerStatsWrite(request)
  if (!write) return null
  void syncOutbox(queryClient)
  return write
}
