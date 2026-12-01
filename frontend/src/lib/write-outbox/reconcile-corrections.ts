import type { InfiniteData, QueryClient } from '@tanstack/react-query'
import type { CorrectionResponse, DeathEventPage } from '../../api/types'
import { queryKeys } from '../query-keys'
import type { CorrectDeathEventContext } from './types'

/**
 * A correction changed (or may have changed) an event and its aggregate cell:
 * refetch the review feed, every aggregate read that shows the cell, and the
 * public event views.
 */
export async function invalidateCorrectionQueries(
  queryClient: QueryClient,
  context: Pick<CorrectDeathEventContext, 'playerId' | 'seasonId' | 'dungeonId'>,
): Promise<void> {
  await Promise.all(
    [
      queryKeys.deathEventsRoot(),
      queryKeys.deathEventRoot(),
      queryKeys.playerStats(context.playerId, context.seasonId),
      queryKeys.playerStatsBySlugRoot(),
      queryKeys.seasonLeaders(context.seasonId),
      queryKeys.seasonDungeons(context.seasonId),
      queryKeys.dungeonLeaderboard(context.seasonId, context.dungeonId),
      // Public event views (Phase 7) show the category, or hide ignored events.
      queryKeys.publicDeathsRoot(),
      queryKeys.publicRunsRoot(),
      queryKeys.nemesisBossRoot(),
    ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
  )
}

/**
 * Write an applied correction into every loaded review feed page, so the card
 * shows the new category and revision right away instead of flashing back to
 * the old value until the refetch lands.
 */
export function applyCorrectionToEventCaches(
  queryClient: QueryClient,
  correction: CorrectionResponse['correction'],
): void {
  queryClient.setQueriesData<InfiniteData<DeathEventPage>>(
    { queryKey: queryKeys.deathEventsRoot() },
    (data) => {
      if (!data) return data
      return {
        ...data,
        pages: data.pages.map((page) => ({
          ...page,
          events: page.events.map((event) =>
            event.serverEventId === correction.serverEventId &&
            event.revision < correction.eventRevisionAfter
              ? {
                  ...event,
                  category: correction.toCategory,
                  revision: correction.eventRevisionAfter,
                }
              : event,
          ),
        })),
      }
    },
  )
}
