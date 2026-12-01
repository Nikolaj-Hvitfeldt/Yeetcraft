import { Link, useSearchParams } from 'react-router-dom'
import type { PlayerRosterEntry, SeasonSummary } from '../../api/types'
import { useCurrentSeasonDungeons, usePlayerRoster, useSeasonId, useWriteAccess } from '../../hooks'
import { usePageConnection } from '../../hooks/usePageConnectionState'
import { usePublicDeaths, usePublicRuns } from '../../hooks/usePublicEvents'
import { hasRecoverableQueryError } from '../../lib/query-defaults'
import {
  ACTIVITY_PARAMS,
  ACTIVITY_VIEW_TITLES,
  ACTIVITY_VIEWS,
  buildActivityPath,
  buildReviewPath,
  isUuid,
  type ActivityPathFilters,
  type ActivityView,
} from '../../utils/activity'
import { cn } from '../../utils/cn'
import { findDungeonBySlug, playerSlug, toSlug } from '../../utils/slug'
import { HomeNavigation } from '../home/HomeNavigation'
import { PageBoundary } from '../layout/PageBoundary'
import { BackButton } from '../ui/BackButton'
import { PanelState } from '../ui/PanelState'
import { PublicDeathRow } from './PublicDeathRow'
import { PublicRunRow } from './PublicRunRow'

const VIEW_INTRO: Record<ActivityView, string> = {
  deaths:
    'Deaths uploaded by the companion app, newest first. Totals typed in by hand have no details, so they are not listed here.',
  runs: 'Keys known from uploaded deaths, newest first. A run without an uploaded death is not listed, and whether the key was completed is not uploaded.',
}

type DungeonRef = { id: string; name: string }

/** A slug URL param in canonical form; text that slugs to nothing stays as is (and matches nothing). */
function normalizeSlugParam(value: string | null): string | null {
  if (!value) return null
  return toSlug(value) || value
}

/**
 * Public event views (Phase 7): `/:seasonSlug/deaths` (recent deaths) and
 * `/:seasonSlug/runs` (run history). Filters ride in the URL as slugs
 * (`?player=seb&dungeon=...`) plus a run id on the deaths view.
 */
export function ActivityPage({ view }: ActivityPageProps) {
  const [searchParams] = useSearchParams()
  const { isSeasonReady, selectedSeasonId, selectedSeason, homePath } = useSeasonId()
  const canWrite = useWriteAccess()

  // Slugs are compared normalized, so hand-typed links like ?player=Seb work.
  const playerParam = normalizeSlugParam(searchParams.get(ACTIVITY_PARAMS.player))
  const dungeonParam = normalizeSlugParam(searchParams.get(ACTIVITY_PARAMS.dungeon))
  const runParam = view === 'deaths' ? searchParams.get(ACTIVITY_PARAMS.run) : null

  const roster = usePlayerRoster({ enabled: Boolean(playerParam) })
  const seasonDungeons = useCurrentSeasonDungeons(selectedSeasonId, {
    enabled: isSeasonReady && Boolean(dungeonParam),
  })

  const player: PlayerRosterEntry | undefined = playerParam
    ? roster.data?.players.find((candidate) => playerSlug(candidate) === playerParam)
    : undefined
  const dungeon: DungeonRef | undefined =
    dungeonParam && seasonDungeons.data
      ? findDungeonBySlug(seasonDungeons.data, dungeonParam)
      : undefined
  const runId = isUuid(runParam) ? runParam.toLowerCase() : undefined

  const isResolvingFilters =
    (Boolean(playerParam) && !roster.data && !roster.error) ||
    (Boolean(dungeonParam) && !seasonDungeons.data && !seasonDungeons.error)
  const filterError =
    (playerParam && !roster.data ? roster.error : null) ??
    (dungeonParam && !seasonDungeons.data ? seasonDungeons.error : null)
  let unknownFilterMessage: string | null = null
  if (playerParam && roster.data && !player) unknownFilterMessage = 'That player was not found.'
  else if (dungeonParam && seasonDungeons.data && !dungeon)
    unknownFilterMessage = 'That dungeon is not part of this season.'
  else if (runParam && !runId) unknownFilterMessage = 'That run link is not valid.'

  const filtersReady =
    isSeasonReady && !isResolvingFilters && !filterError && unknownFilterMessage === null
  const filters = {
    seasonId: selectedSeasonId,
    playerId: player?.id,
    dungeonId: dungeon?.id,
    runId,
  }
  const deathsQuery = usePublicDeaths(filters, { enabled: filtersReady && view === 'deaths' })
  const runsQuery = usePublicRuns(filters, { enabled: filtersReady && view === 'runs' })
  const query = view === 'deaths' ? deathsQuery : runsQuery

  const hasCachedData = query.data !== undefined
  const error = query.error ?? filterError
  const onRetry = () => {
    if (filterError) {
      if (roster.error) void roster.refetch()
      if (seasonDungeons.error) void seasonDungeons.refetch()
      return
    }
    void query.refetch()
  }

  // A failed "Show more" retries that page, not every page already loaded.
  const retryAfterRefreshError = query.isFetchNextPageError
    ? () => void query.fetchNextPage()
    : onRetry

  const { loadingMessage, showOfflineNoCache } = usePageConnection({
    hasCachedData,
    isFetching: query.isFetching,
    isPending: (filtersReady && query.isPending && !hasCachedData) || isResolvingFilters,
    isError: Boolean(error),
    hasRecoverableError: hasRecoverableQueryError(Boolean(error), query.failureCount),
    onRetry,
  })

  const isPageLoading =
    !showOfflineNoCache &&
    (!isSeasonReady || isResolvingFilters || (filtersReady && query.isPending && !hasCachedData))
  const blockingError = error && !hasCachedData ? error : null
  const isRefreshing = query.isFetching && hasCachedData && !query.isFetchingNextPage

  return (
    <PageBoundary
      isLoading={isPageLoading}
      isRefreshing={isRefreshing}
      loadingMessage={loadingMessage}
      showOfflineNoCache={showOfflineNoCache}
      error={blockingError}
      notFoundMessage={unknownFilterMessage}
      onRetry={onRetry}
    >
      {selectedSeason && filtersReady && hasCachedData ? (
        <div className="mx-auto flex w-full max-w-[880px] flex-col gap-xl">
          <div className="flex flex-col gap-lg">
            <HomeNavigation homePath={homePath} />
            <BackButton fallbackTo={homePath} className="self-start" />
            <header>
              <h1 className="font-heading text-2xl font-bold text-text-primary">
                {ACTIVITY_VIEW_TITLES[view]}
              </h1>
              <p className="mt-xs text-sm text-text-secondary">{VIEW_INTRO[view]}</p>
            </header>
          </div>

          <ActivityViewLinks view={view} season={selectedSeason} filters={{ player, dungeon }} />

          <ActiveFilters
            view={view}
            season={selectedSeason}
            player={player}
            dungeon={dungeon}
            runId={runId}
          />

          {canWrite ? (
            <Link
              to={buildReviewPath({
                seasonId: selectedSeasonId,
                playerId: player?.id,
                dungeonId: dungeon?.id,
              })}
              className="self-start rounded-[20px] border border-accent-primary px-lg py-sm text-xs font-semibold text-accent-primary outline-none transition-colors hover:bg-overlay-dark focus-visible:bg-overlay-dark"
            >
              Review these deaths
            </Link>
          ) : null}

          {view === 'deaths' ? (
            <PanelState
              isEmpty={(deathsQuery.data?.pages[0]?.deaths.length ?? 0) === 0}
              emptyMessage="No uploaded deaths match yet."
              refreshError={query.error}
              onRefreshRetry={retryAfterRefreshError}
            >
              {deathsQuery.data && deathsQuery.data.pages[0]?.deaths.length ? (
                <ol className="flex flex-col gap-md" aria-label={ACTIVITY_VIEW_TITLES.deaths}>
                  {deathsQuery.data.pages.flatMap((page) =>
                    page.deaths.map((death) => (
                      <li key={death.id}>
                        <PublicDeathRow death={death} season={selectedSeason} />
                      </li>
                    )),
                  )}
                </ol>
              ) : null}
            </PanelState>
          ) : (
            <PanelState
              isEmpty={(runsQuery.data?.pages[0]?.runs.length ?? 0) === 0}
              emptyMessage="No runs with uploaded deaths match yet."
              refreshError={query.error}
              onRefreshRetry={retryAfterRefreshError}
            >
              {runsQuery.data && runsQuery.data.pages[0]?.runs.length ? (
                <ol className="flex flex-col gap-md" aria-label={ACTIVITY_VIEW_TITLES.runs}>
                  {runsQuery.data.pages.flatMap((page) =>
                    page.runs.map((run) => (
                      <li key={run.id}>
                        <PublicRunRow
                          run={run}
                          season={selectedSeason}
                          highlightPlayerId={player?.id}
                        />
                      </li>
                    )),
                  )}
                </ol>
              ) : null}
            </PanelState>
          )}

          {query.hasNextPage ? (
            <button
              type="button"
              onClick={() => void query.fetchNextPage()}
              disabled={query.isFetchingNextPage}
              className="self-center rounded-[20px] border border-border-subtle bg-surface-base px-lg py-sm text-xs font-semibold text-text-secondary outline-none transition-colors hover:border-accent-primary hover:text-accent-primary focus-visible:border-accent-primary disabled:opacity-60"
            >
              {query.isFetchingNextPage ? 'Loading…' : 'Show more'}
            </button>
          ) : null}
        </div>
      ) : null}
    </PageBoundary>
  )
}

function ActivityViewLinks({ view, season, filters }: ActivityViewLinksProps) {
  return (
    <nav aria-label="Event views" className="flex gap-sm">
      {ACTIVITY_VIEWS.map((candidate) => {
        const isCurrent = candidate === view
        return (
          <Link
            key={candidate}
            to={buildActivityPath(season, candidate, filters)}
            aria-current={isCurrent ? 'page' : undefined}
            className={cn(
              'inline-flex h-9 items-center rounded-[20px] border px-lg text-xs font-semibold outline-none transition-colors focus-visible:border-accent-primary',
              isCurrent
                ? 'border-accent-primary bg-overlay-dark text-accent-primary'
                : 'border-border-subtle bg-surface-base text-text-secondary hover:border-accent-primary hover:text-accent-primary',
            )}
          >
            {ACTIVITY_VIEW_TITLES[candidate]}
          </Link>
        )
      })}
    </nav>
  )
}

function ActiveFilters({ view, season, player, dungeon, runId }: ActiveFiltersProps) {
  const chips: { label: string; removeTo: string }[] = []
  if (player)
    chips.push({
      label: player.displayName,
      removeTo: buildActivityPath(season, view, { dungeon, runId }),
    })
  if (dungeon)
    chips.push({
      label: dungeon.name,
      removeTo: buildActivityPath(season, view, { player, runId }),
    })
  if (runId)
    chips.push({ label: 'One run', removeTo: buildActivityPath(season, view, { player, dungeon }) })

  return (
    <div className="flex flex-wrap items-center gap-sm text-xs text-text-secondary">
      <span>
        {season.name}
        {chips.length === 0 ? ' · everyone, every dungeon' : ''}
      </span>
      {chips.map((chip) => (
        <span
          key={chip.label}
          className="inline-flex items-center gap-xs rounded-pill border border-border-subtle bg-surface-base py-xs pl-md pr-xs font-semibold text-text-primary"
        >
          {chip.label}
          <Link
            to={chip.removeTo}
            aria-label={`Remove filter ${chip.label}`}
            className="inline-flex size-6 items-center justify-center rounded-pill text-text-secondary outline-none hover:text-accent-primary focus-visible:text-accent-primary"
          >
            ×
          </Link>
        </span>
      ))}
    </div>
  )
}

interface ActivityPageProps {
  view: ActivityView
}

interface ActivityViewLinksProps {
  view: ActivityView
  season: Pick<SeasonSummary, 'name'>
  filters: ActivityPathFilters
}

interface ActiveFiltersProps {
  view: ActivityView
  season: Pick<SeasonSummary, 'name'>
  player?: PlayerRosterEntry
  dungeon?: DungeonRef
  runId?: string
}
