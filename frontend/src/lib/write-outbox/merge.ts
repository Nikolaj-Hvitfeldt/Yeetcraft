import type { SetPlayerStatsBatchRequest } from './types'

type MergeOptions = {
  /**
   * Keep the queued row's `expectedRevision` when a newer edit for the same
   * dungeon arrives. Use this while the queued write is overlaid on the cache:
   * the newer edit was made on top of the queued values, so its true baseline
   * is still the revision the queued row was based on.
   */
  preserveQueuedRevision?: boolean
}

export function mergeSetPlayerStatsPayload(
  existing: SetPlayerStatsBatchRequest,
  incoming: SetPlayerStatsBatchRequest,
  options: MergeOptions = {},
): SetPlayerStatsBatchRequest {
  const byDungeonId = new Map(existing.stats.map((row) => [row.dungeonId, row]))

  for (const row of incoming.stats) {
    const queued = byDungeonId.get(row.dungeonId)
    const expectedRevision =
      options.preserveQueuedRevision && queued?.expectedRevision !== undefined
        ? queued.expectedRevision
        : row.expectedRevision

    byDungeonId.set(row.dungeonId, withExpectedRevision(row, expectedRevision))
  }

  return {
    playerId: incoming.playerId,
    seasonId: incoming.seasonId,
    stats: Array.from(byDungeonId.values()),
  }
}

/** The row with `expectedRevision` replaced, or removed when undefined. */
export function withExpectedRevision(
  row: SetPlayerStatsBatchRequest['stats'][number],
  expectedRevision: number | undefined,
): SetPlayerStatsBatchRequest['stats'][number] {
  return {
    dungeonId: row.dungeonId,
    deaths: row.deaths,
    yeets: row.yeets,
    ...(expectedRevision === undefined ? {} : { expectedRevision }),
  }
}
