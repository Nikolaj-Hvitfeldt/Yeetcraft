import type { InfiniteData, QueryClient } from '@tanstack/react-query'
import type { CorrectionResponse, DeathEventPage } from '../../api/types'
import { queryKeys } from '../query-keys'
import type { CorrectDeathEventContext } from './types'

/**
 * A correction changed (or may have changed) an event and its aggregate cell:
 * refetch the review feed and every aggregate read that shows the cell.
 */
export async function invalidateCorrectionQueries(
  queryClient: QueryClient,
  context: Pick<CorrectDeathEventContext, 'playerId' | 'seasonId' | 'dungeonId'>,
): Promise<void> {
  await queryClient.invalidateQueries({ queryKey: queryKeys.deathEventsRoot() })
  await queryClient.invalidateQueries({ queryKey: ['death-event'] })
  await queryClient.invalidateQueries({
    queryKey: queryKeys.playerStats(context.playerId, context.seasonId),
  })
  await queryClient.invalidateQueries({ queryKey: queryKeys.playerStatsBySlugRoot() })
  await queryClient.invalidateQueries({ queryKey: queryKeys.seasonLeaders(context.seasonId) })
  await queryClient.invalidateQueries({ queryKey: queryKeys.seasonDungeons(context.seasonId) })
  await queryClient.invalidateQueries({
    queryKey: queryKeys.dungeonLeaderboard(context.seasonId, context.dungeonId),
  })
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
