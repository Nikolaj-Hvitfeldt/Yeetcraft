import { useEffect, useMemo } from 'react'
import { useLocation, useNavigate, useParams } from 'react-router-dom'
import {
  useCurrentSeasonDungeons,
  useDungeonLeaderboard,
  useSeasonId,
  useSeasonLeaders,
} from '../../hooks'
import { usePageConnection } from '../../hooks/usePageConnectionState'
import { hasRecoverableQueryError } from '../../lib/query-defaults'
import { PageBoundary } from '../layout/PageBoundary'
import { HomeNavigation } from '../home/HomeNavigation'
import { SpotlightCard } from '../ui/SpotlightCard'
import { buildDungeonPath, type DungeonDetailLocationState } from '../../utils/routes'
import { dungeonSlug, findDungeonBySlug } from '../../utils/slug'
import {
  getDungeonAchievements,
  getDungeonHighlights,
  getDungeonReputationScores,
  getMeatGrinderSummary,
  getMistakeMix,
  sortDungeonLeaderboard,
} from '../../utils/dungeon-stats'
import { getDungeonBannerImage, resolveDungeonBannerSeasonKey } from '../../utils/dungeon-image'
import { BackButton } from '../ui/BackButton'
import { ActivityLinks } from '../activity/ActivityLinks'
import { AchievementsSection } from './AchievementsSection'
import { DungeonHeroSection } from './DungeonHeroSection'
import { DungeonLeaderboardSection } from './DungeonLeaderboardSection'
import { DungeonReputationSection } from './DungeonReputationSection'
import { MistakeMixSection } from './MistakeMixSection'

export function DungeonDetail() {
  const { dungeonSlug: dungeonSlugParam } = useParams<{ dungeonSlug: string }>()
  const navigate = useNavigate()
  const location = useLocation()
  const { isSeasonReady, selectedSeasonId, selectedSeason, homePath } = useSeasonId()
  const locationState = location.state as DungeonDetailLocationState | null
  const backTo = locationState?.backTo ?? homePath
  const {
    data: dungeonsData,
    isPending: isPendingDungeons,
    isFetching: isFetchingDungeons,
    isFetched: hasFetchedDungeons,
    error: dungeonsError,
    failureCount: dungeonsFailureCount,
    refetch: refetchDungeons,
  } = useCurrentSeasonDungeons(selectedSeasonId, { enabled: isSeasonReady })

  const dungeons = useMemo(() => dungeonsData ?? [], [dungeonsData])
  const dungeon = findDungeonBySlug(dungeons, dungeonSlugParam)

  const {
    data: dungeonLeaderboardData,
    isPending: isPendingLeaderboard,
    isFetching: isFetchingLeaderboard,
    error: leaderboardError,
    failureCount: leaderboardFailureCount,
    refetch: refetchLeaderboard,
  } = useDungeonLeaderboard(selectedSeasonId, dungeon?.id, {
    enabled: isSeasonReady && !!dungeon,
  })

  const { data: seasonLeaders } = useSeasonLeaders(selectedSeasonId, {
    enabled: isSeasonReady,
  })

  const bannerSeasonKey = selectedSeason
    ? resolveDungeonBannerSeasonKey(selectedSeason.name)
    : 'season1'
  const bannerImageUrl = dungeon ? getDungeonBannerImage(bannerSeasonKey, dungeon) : null

  const sortedLeaderboard = useMemo(
    () => sortDungeonLeaderboard(dungeonLeaderboardData?.leaderboard ?? []),
    [dungeonLeaderboardData?.leaderboard],
  )

  const highlights = useMemo(() => getDungeonHighlights(sortedLeaderboard), [sortedLeaderboard])

  const mistakeMix = useMemo(
    () => (dungeon ? getMistakeMix(dungeon) : { deathsPercent: 0, yeetsPercent: 0 }),
    [dungeon],
  )

  const reputationScores = useMemo(
    () =>
      dungeon
        ? getDungeonReputationScores(dungeon, dungeons, sortedLeaderboard)
        : { dangerRating: 0, yeetFactor: 0, blameShare: 0 },
    [dungeon, dungeons, sortedLeaderboard],
  )

  const achievements = useMemo(
    () =>
      dungeon
        ? getDungeonAchievements({
            dungeon,
            leaderboard: sortedLeaderboard,
            reputationScores,
            mistakeMix,
            seasonLeaders,
          })
        : [],
    [dungeon, sortedLeaderboard, reputationScores, mistakeMix, seasonLeaders],
  )

  const meatGrinderSummary = useMemo(
    () =>
      dungeon
        ? getMeatGrinderSummary(dungeon, sortedLeaderboard, dungeons, {
            dungeonMistakeLeaders: seasonLeaders?.dungeonMistakeLeaders,
          })
        : {
            title: 'The Season Regular',
            description: '',
          },
    [dungeon, sortedLeaderboard, dungeons, seasonLeaders?.dungeonMistakeLeaders],
  )

  const error = dungeonsError ?? leaderboardError
  const hasRecoverableError =
    hasRecoverableQueryError(Boolean(dungeonsError), dungeonsFailureCount) ||
    hasRecoverableQueryError(Boolean(leaderboardError), leaderboardFailureCount)
  const hasCachedData =
    dungeonsData !== undefined && (!dungeon || dungeonLeaderboardData !== undefined)

  function handleRetry() {
    void refetchDungeons()
    void refetchLeaderboard()
  }

  const { loadingMessage, showOfflineNoCache } = usePageConnection({
    hasCachedData,
    isFetching: isFetchingDungeons || isFetchingLeaderboard,
    isPending: !isSeasonReady || ((isPendingDungeons || isPendingLeaderboard) && !hasCachedData),
    isError: Boolean(error),
    hasRecoverableError,
    onRetry: handleRetry,
  })

  const isPageLoading =
    !showOfflineNoCache &&
    (!isSeasonReady || ((isPendingDungeons || isPendingLeaderboard) && !hasCachedData))
  const isRefreshingDetail =
    (isFetchingDungeons || isFetchingLeaderboard) && hasCachedData && !isPageLoading
  const blockingError = error && !hasCachedData ? error : null

  const notFoundMessage =
    isSeasonReady &&
    hasFetchedDungeons &&
    !isFetchingDungeons &&
    !error &&
    dungeonSlugParam &&
    !dungeon
      ? 'Dungeon was not found.'
      : null

  useEffect(() => {
    if (!dungeon || !selectedSeason || !dungeonSlugParam) return

    const canonicalSlug = dungeonSlug(dungeon)
    if (dungeonSlugParam === canonicalSlug) return

    navigate(buildDungeonPath(selectedSeason, dungeon), {
      replace: true,
      state: location.state,
    })
  }, [dungeon, dungeonSlugParam, location.state, navigate, selectedSeason])

  return (
    <PageBoundary
      isLoading={isPageLoading}
      isRefreshing={isRefreshingDetail}
      loadingMessage={loadingMessage}
      showOfflineNoCache={showOfflineNoCache}
      error={blockingError}
      notFoundMessage={notFoundMessage}
      onRetry={handleRetry}
    >
      {dungeon ? (
        <div className="flex flex-col gap-2xl">
          <HomeNavigation homePath={homePath} />
          <BackButton
            to={backTo}
            toState={locationState?.returnState}
            fallbackTo={homePath}
            className="self-start"
          />

          <DungeonHeroSection
            dungeon={dungeon}
            season={selectedSeason}
            dungeons={dungeons}
            bannerImageUrl={bannerImageUrl}
            navigationState={locationState}
          />

          {selectedSeason ? (
            <ActivityLinks
              label={`${dungeon.name} events`}
              season={selectedSeason}
              filters={{ dungeon }}
              review={{ dungeonId: dungeon.id }}
            />
          ) : null}

          <div className="grid gap-lg md:grid-cols-3">
            <SpotlightCard
              category="Biggest Yeeter"
              categoryKind="yeets"
              title={highlights.biggestYeeter?.displayName ?? 'No yeets yet'}
              subtitle={highlights.biggestYeeter?.subtitle ?? 'biggest yeeter'}
              value={highlights.biggestYeeter?.value ?? 0}
            />
            <SpotlightCard
              category="Most Deaths"
              categoryKind="deaths"
              title={highlights.mostDeaths?.displayName ?? 'No deaths yet'}
              subtitle={highlights.mostDeaths?.subtitle ?? 'most deaths'}
              value={highlights.mostDeaths?.value ?? 0}
            />
            <SpotlightCard
              category="Safest Player"
              categoryKind="default"
              title={highlights.safestPlayer?.displayName ?? 'Everyone stayed clean'}
              subtitle={highlights.safestPlayer?.subtitle ?? 'mistakes'}
              value={highlights.safestPlayer?.value ?? 0}
            />
          </div>

          <div className="grid gap-2xl lg:grid-cols-[minmax(0,1.6fr)_minmax(280px,1fr)]">
            <DungeonLeaderboardSection
              leaderboard={sortedLeaderboard}
              season={selectedSeason}
              playerBackTo={selectedSeason ? buildDungeonPath(selectedSeason, dungeon) : undefined}
              isLoading={isPendingLeaderboard && !dungeonLeaderboardData}
              error={leaderboardError}
              onRetry={handleRetry}
            />

            <aside className="flex h-full min-h-0 flex-col gap-lg">
              <MistakeMixSection mix={mistakeMix} />
              <AchievementsSection achievements={achievements} className="mt-auto" />
            </aside>
          </div>

          <DungeonReputationSection
            summary={meatGrinderSummary}
            scores={reputationScores}
            dungeonTotalMistakes={dungeon.totalMistakes}
            dungeonTotalYeets={dungeon.totalYeets}
          />
        </div>
      ) : null}
    </PageBoundary>
  )
}
