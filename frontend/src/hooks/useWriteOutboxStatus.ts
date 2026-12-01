import { useEffect, useState } from 'react'
import { initWriteOutboxStore, subscribeOutbox } from '../lib/write-outbox/store'
import type { PendingWrite, SetPlayerStatsWrite } from '../lib/write-outbox/types'

export function useWriteOutboxWrites(): readonly PendingWrite[] {
  const [writes, setWrites] = useState<readonly PendingWrite[]>([])

  useEffect(() => {
    void initWriteOutboxStore()
    return subscribeOutbox(setWrites)
  }, [])

  return writes
}

export function useSetPlayerStatsOutboxStatus(playerId?: string, seasonId?: string) {
  const writes = useWriteOutboxWrites()

  if (!playerId || !seasonId) {
    return null
  }

  const write = writes.find(
    (entry): entry is SetPlayerStatsWrite =>
      entry.type === 'set-player-stats' &&
      entry.payload.playerId === playerId &&
      entry.payload.seasonId === seasonId,
  )

  if (!write) return null

  return {
    id: write.id,
    status: write.status,
    lastError: write.lastError,
    stats: write.payload.stats,
  }
}
