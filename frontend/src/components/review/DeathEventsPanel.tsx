import { useMemo, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import type { DeathEventFilters } from '../../api/api'
import type { EventCategory } from '../../api/types'
import { usePlayerRoster } from '../../hooks/usePlayerRoster'
import {
  fetchFreshDeathEvent,
  useCorrectionWrites,
  useDeathEvents,
  useQueueCorrection,
} from '../../hooks/useReview'
import { useCurrentSeasonDungeons, useSeasons } from '../../hooks/useStats'
import { usePageConnection } from '../../hooks/usePageConnectionState'
import { hasRecoverableQueryError } from '../../lib/query-defaults'
import {
  discardConflictedWrite,
  reapplyConflictedCorrection,
} from '../../lib/write-outbox/resolve-conflict'
import { retryOutboxSync } from '../../lib/write-outbox/sync'
import { CATEGORY_LABELS, EVENT_CATEGORIES } from '../../utils/review-format'
import { formatSeasonLabel } from '../../utils/season'
import { PanelState } from '../ui/PanelState'
import { CorrectionSyncStatus } from './CorrectionSyncStatus'
import { DeathEventCard } from './DeathEventCard'

const FILTER_CLASS =
  'min-h-9 w-full rounded-md border border-border-subtle bg-surface-section px-md text-xs text-text-primary outline-none focus:border-accent-primary'

/**
 * `initialFilters` come from the Review page URL (editor links from the public
 * event views); after that the filter controls own the state.
 */
export function DeathEventsPanel({ initialFilters }: { initialFilters?: DeathEventFilters }) {
  const queryClient = useQueryClient()
  const [filters, setFilters] = useState<DeathEventFilters>(() => initialFilters ?? {})
  const [resolvingWriteId, setResolvingWriteId] = useState<string | null>(null)
  const { data: seasons } = useSeasons()
  const { data: roster } = usePlayerRoster()
  const { data: seasonDungeons } = useCurrentSeasonDungeons(filters.seasonId, {
    enabled: Boolean(filters.seasonId),
  })
  const eventsQuery = useDeathEvents(filters, { enabled: true })
  const correctionWrites = useCorrectionWrites()
  const queueCorrection = useQueueCorrection()

  const events = useMemo(
    () => eventsQuery.data?.pages.flatMap((page) => page.events) ?? [],
    [eventsQuery.data],
  )
  // Queued changes for deaths not on screen (filtered out or older than the
  // loaded pages) must stay visible, so a conflict is never silently hidden.
  const offscreenWrites = useMemo(() => {
    // Until the first page settles every write would look off-screen.
    if (eventsQuery.isPending) return []
    const shown = new Set(events.map((event) => event.serverEventId))
    return [...correctionWrites.values()].filter((write) => !shown.has(write.payload.eventId))
  }, [correctionWrites, events, eventsQuery.isPending])
  const isOfflineWithoutData = eventsQuery.isPending && eventsQuery.fetchStatus === 'paused'

  usePageConnection({
    hasCachedData: eventsQuery.data !== undefined,
    isFetching: eventsQuery.isFetching,
    isPending: eventsQuery.isPending,
    isError: eventsQuery.isError,
    hasRecoverableError: hasRecoverableQueryError(eventsQuery.isError, eventsQuery.failureCount),
    onRetry: () => void eventsQuery.refetch(),
  })

  function updateFilter(patch: Partial<DeathEventFilters>) {
    setFilters((current) => {
      const next = { ...current, ...patch }
      for (const key of Object.keys(next) as (keyof DeathEventFilters)[]) {
        if (!next[key]) delete next[key]
      }
      return next
    })
  }

  async function resolveConflict(writeId: string, action: 'reapply' | 'discard') {
    setResolvingWriteId(writeId)
    try {
      if (action === 'reapply') {
        await reapplyConflictedCorrection(queryClient, writeId, (eventId) =>
          fetchFreshDeathEvent(queryClient, eventId),
        )
      } else {
        await discardConflictedWrite(queryClient, writeId)
      }
    } finally {
      setResolvingWriteId(null)
    }
  }

  return (
    <section aria-labelledby="review-deaths-heading" className="flex flex-col gap-lg">
      <h2 id="review-deaths-heading" className="sr-only">
        Recent deaths
      </h2>
      <div className="grid grid-cols-2 gap-sm md:grid-cols-4">
        <label className="flex flex-col gap-xs text-[11px] font-semibold text-text-tertiary">
          Season
          <select
            className={FILTER_CLASS}
            value={filters.seasonId ?? ''}
            onChange={(event) => updateFilter({ seasonId: event.target.value, dungeonId: '' })}
          >
            <option value="">All seasons</option>
            {(seasons ?? []).map((season) => (
              <option key={season.id} value={season.id}>
                {formatSeasonLabel(season)}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-xs text-[11px] font-semibold text-text-tertiary">
          Player
          <select
            className={FILTER_CLASS}
            value={filters.playerId ?? ''}
            onChange={(event) => updateFilter({ playerId: event.target.value })}
          >
            <option value="">All players</option>
            {(roster?.players ?? []).map((player) => (
              <option key={player.id} value={player.id}>
                {player.displayName}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-xs text-[11px] font-semibold text-text-tertiary">
          Dungeon
          <select
            className={FILTER_CLASS}
            value={filters.dungeonId ?? ''}
            disabled={!filters.seasonId}
            title={filters.seasonId ? undefined : 'Pick a season first'}
            onChange={(event) => updateFilter({ dungeonId: event.target.value })}
          >
            <option value="">{filters.seasonId ? 'All dungeons' : 'Pick a season first'}</option>
            {(seasonDungeons ?? []).map((dungeon) => (
              <option key={dungeon.id} value={dungeon.id}>
                {dungeon.name}
              </option>
            ))}
          </select>
        </label>
        <label className="flex flex-col gap-xs text-[11px] font-semibold text-text-tertiary">
          Category
          <select
            className={FILTER_CLASS}
            value={filters.category ?? ''}
            onChange={(event) =>
              updateFilter({ category: (event.target.value || undefined) as EventCategory })
            }
          >
            <option value="">All categories</option>
            {EVENT_CATEGORIES.map((category) => (
              <option key={category} value={category}>
                {CATEGORY_LABELS[category]}
              </option>
            ))}
          </select>
        </label>
      </div>

      {offscreenWrites.length > 0 ? (
        <div className="flex flex-col gap-xs text-xs">
          <p className="font-semibold text-amber-200">Queued changes for deaths not shown here</p>
          <ul className="flex flex-col gap-xs">
            {offscreenWrites.map((write) => (
              <li key={write.id}>
                <CorrectionSyncStatus
                  write={write}
                  isResolving={resolvingWriteId === write.id}
                  onRetry={() => void retryOutboxSync(queryClient, write.id)}
                  onReapply={() => void resolveConflict(write.id, 'reapply')}
                  onDiscard={() => void resolveConflict(write.id, 'discard')}
                >
                  {write.context.label}: {CATEGORY_LABELS[write.context.baseCategory]} →{' '}
                  {CATEGORY_LABELS[write.payload.toCategory]}
                </CorrectionSyncStatus>
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {isOfflineWithoutData ? (
        <PanelState
          isEmpty
          emptyMessage="You're offline. Recent deaths load once you're back online; changes you already queued are kept."
        />
      ) : (
        <PanelState
          isLoading={eventsQuery.isPending}
          loadingMessage="Loading recent deaths..."
          error={eventsQuery.error}
          onRetry={() => void eventsQuery.refetch()}
          isEmpty={events.length === 0}
          emptyMessage={
            Object.keys(filters).length > 0
              ? 'No deaths match these filters.'
              : 'No uploaded deaths yet. They appear here once the companion app uploads a run.'
          }
          refreshError={eventsQuery.data ? eventsQuery.error : null}
          onRefreshRetry={() => void eventsQuery.refetch()}
        >
          {events.length > 0 ? (
            <>
              <ol className="flex flex-col gap-md" aria-label="Recent deaths">
                {events.map((event) => {
                  const write = correctionWrites.get(event.serverEventId)
                  return (
                    <li key={event.serverEventId}>
                      <DeathEventCard
                        event={event}
                        write={write}
                        isResolving={write !== undefined && resolvingWriteId === write.id}
                        onChoose={(category) => void queueCorrection(event, category)}
                        onRetry={() => write && void retryOutboxSync(queryClient, write.id)}
                        onReapply={() => write && void resolveConflict(write.id, 'reapply')}
                        onDiscard={() => write && void resolveConflict(write.id, 'discard')}
                      />
                    </li>
                  )
                })}
              </ol>
              {eventsQuery.hasNextPage ? (
                <button
                  type="button"
                  onClick={() => void eventsQuery.fetchNextPage()}
                  disabled={eventsQuery.isFetchingNextPage}
                  className="mx-auto mt-md block min-h-9 rounded-[20px] border border-border-subtle px-xl text-xs font-semibold text-text-secondary transition-colors hover:border-accent-primary hover:text-accent-primary disabled:opacity-40"
                >
                  {eventsQuery.isFetchingNextPage ? 'Loading…' : 'Load older deaths'}
                </button>
              ) : null}
            </>
          ) : null}
        </PanelState>
      )}
    </section>
  )
}
