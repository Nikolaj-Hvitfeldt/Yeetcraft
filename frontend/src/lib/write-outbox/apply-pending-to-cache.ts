import type { QueryClient } from '@tanstack/react-query'
import { applyDungeonUpdatesToCache } from '../player-stats-cache'
import { getOutboxWrites } from './store'
import { OPTIMISTIC_WRITE_STATUSES } from './types'

export function applyPendingStatsWritesToQueryCache(queryClient: QueryClient): void {
  for (const write of getOutboxWrites()) {
    if (write.type !== 'set-player-stats') continue
    if (!OPTIMISTIC_WRITE_STATUSES.includes(write.status)) continue
    applyDungeonUpdatesToCache(queryClient, write.payload)
  }
}
