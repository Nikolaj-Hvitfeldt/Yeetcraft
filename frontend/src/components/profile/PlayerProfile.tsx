import { useEffect, useMemo, useState } from 'react'
import { useLocation, useNavigate, useParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import {
  deriveLeaderboard,
  resolvePlayerCharacters,
  usePlayerProfileEdit,
  usePlayerRoster,
  usePlayerStatsBySlug,
  useSeasonId,
  useSeasonLeaders,
  useWriteAccess,
} from '../../hooks'
import { usePageConnection } from '../../hooks/usePageConnectionState'
import { INVALID_EDITOR_LINK_MESSAGE, useAccessLinkRejected } from '../../hooks/useWriteAccess'
import { useSetPlayerStatsOutboxStatus } from '../../hooks/useWriteOutboxStatus'
import { hasRecoverableQueryError } from '../../lib/query-defaults'
import { retryOutboxSync } from '../../lib/write-outbox/sync'
import {
  describeQueuedStats,
  discardConflictedWrite,
  reapplyConflictedWrite,
} from '../../lib/write-outbox/resolve-conflict'
import { fetchFreshPlayerStats } from '../../hooks/useStats'
import { PageBoundary } from '../layout/PageBoundary'
import { buildPlayerPath, type PageBackState } from '../../utils/routes'
import { playerSlug } from '../../utils/slug'
import { isNotFoundApiError } from '../../utils/api-error'
import { HomeNavigation } from '../home/HomeNavigation'
import { DungeonBreakdownSection } from './DungeonBreakdownSection'
import { NemesisCard } from './NemesisCard'
import { NemesisBossCard } from './NemesisBossCard'
import { ActivityLinks } from '../activity/ActivityLinks'
import { useNemesisBoss } from '../../hooks/usePublicEvents'
import { buildActivityPath } from '../../utils/activity'
import { PlayerProfileHeader } from './PlayerProfileHeader'
import { BackButton } from '../ui/BackButton'
import {
  getDungeonBannerImageFromStats,
  resolveDungeonBannerSeasonKey,
} from '../../utils/dungeon-image'
import { getPlayerFlavorTitle } from '../../utils/player-flavor-title'
import { getNemesisDungeon } from '../../utils/player-stats'

export function PlayerProfile() {
  const queryClient = useQueryClient()
  const { playerSlug: playerSlugParam } = useParams<{ playerSlug: string }>()
  const navigate = useNavigate()
  const location = useLocation()
  const { seasons, isSeasonReady, selectedSeasonId, selectedSeason, setSeasonId, homePath } =
    useSeasonId()
  const profileBackTo = (location.state as PageBackState | null)?.backTo ?? homePath

  const { data: seasonLeaders } = useSeasonLeaders(selectedSeasonId, {
    enabled: isSeasonReady,
  })

  const {
    data: playerStats,
    isPending: isPendingPlayerStats,
    isFetching: isFetchingPlayerStats,
    isFetched: hasFetchedPlayerStats,
    error: playerStatsError,
    failureCount: playerStatsFailureCount,
    refetch: refetchPlayerStats,
  } = usePlayerStatsBySlug(playerSlugParam, selectedSeasonId, { enabled: isSeasonReady })

  const { data: playerRoster } = usePlayerRoster()
  // Secondary card: hidden while loading, on error, and when there is no
  // encounter-backed data (null), so it never shows placeholder numbers.
  const { data: nemesisBoss } = useNemesisBoss(playerStats?.player.id, selectedSeasonId, {
    enabled: isSeasonReady,
  })

  const canWrite = useWriteAccess()
  const linkRejected = useAccessLinkRejected()

  const {
    breakdownMode,
    dungeonsForBreakdown,
    handleAdjustDraft,
    handleCancelEdit,
    handleDoneEdit,
    handleEnterEdit,
    isEditing,
    isSaving,
    toastMessage,
  } = usePlayerProfileEdit({
    canWrite,
    playerStats,
    playerSlugParam,
    selectedSeasonId,
  })

  const outboxStatus = useSetPlayerStatsOutboxStatus(playerStats?.player.id, selectedSeasonId)
  const [isResolvingConflict, setIsResolvingConflict] = useState(false)
  // Plain derivation: outboxStatus is a new object every render, so a memo
  // would never hit, and describeQueuedStats only runs while in conflict.
  const pendingSyncStatus =
    canWrite && outboxStatus
      ? {
          ...outboxStatus,
          conflictDetails:
            outboxStatus.status === 'conflict' && playerStats
              ? describeQueuedStats(outboxStatus.stats, playerStats.dungeons)
              : undefined,
        }
      : null

  async function resolveConflict(resolve: (writeId: string) => Promise<unknown>) {
    if (pendingSyncStatus?.status !== 'conflict' || isResolvingConflict) return
    setIsResolvingConflict(true)
    try {
      await resolve(pendingSyncStatus.id)
    } finally {
      setIsResolvingConflict(false)
    }
  }

  function handleConflictReapply() {
    void resolveConflict((writeId) =>
      reapplyConflictedWrite(queryClient, writeId, (playerId, seasonId) =>
        fetchFreshPlayerStats(queryClient, playerId, seasonId),
      ),
    )
  }

  function handleConflictDiscard() {
    void resolveConflict((writeId) => discardConflictedWrite(queryClient, writeId))
  }

  function handlePendingSyncRetry() {
    if (pendingSyncStatus?.id) {
      void retryOutboxSync(queryClient, pendingSyncStatus.id)
      return
    }

    void retryOutboxSync(queryClient)
  }

  const nemesis = useMemo(
    () => (playerStats ? getNemesisDungeon(playerStats.dungeons) : null),
    [playerStats],
  )

  const leaderboardRank = useMemo(() => {
    if (!playerStats) return null

    const leaderboard = deriveLeaderboard(seasonLeaders?.leaderboard ?? [])
    const rankIndex = leaderboard.findIndex((entry) => entry.playerId === playerStats.player.id)
    return rankIndex === -1 ? null : rankIndex + 1
  }, [playerStats, seasonLeaders?.leaderboard])

  const isKingOfYeets = playerStats?.player.id === seasonLeaders?.kingOfYeets?.playerId
  const isKingOfDeaths = playerStats?.player.id === seasonLeaders?.kingOfDeaths?.playerId

  const playerMeta = useMemo(() => {
    const characters = resolvePlayerCharacters({
      rosterPlayers: playerRoster?.players,
      playerId: playerStats?.player.id,
      displayName: playerStats?.player.displayName,
    })

    const flavor = playerStats
      ? getPlayerFlavorTitle({
          totalDeaths: playerStats.totalDeaths,
          totalYeets: playerStats.totalYeets,
          totalMistakes: playerStats.totalMistakes,
          dungeons: playerStats.dungeons,
          playerId: playerStats.player.id,
          seasonLeaders,
          leaderboardRank,
          nemesis,
        })
      : 'Season Adventurer'

    return { characters, flavor }
  }, [leaderboardRank, nemesis, playerRoster?.players, playerStats, seasonLeaders])

  const isPlayerNotFound = isNotFoundApiError(playerStatsError)
  const hasCachedData = playerStats !== undefined
  const profileError = isPlayerNotFound ? null : playerStatsError
  const hasRecoverableError = hasRecoverableQueryError(
    Boolean(profileError),
    playerStatsFailureCount,
  )
  const localOutboxScope = useMemo(
    () =>
      playerStats && selectedSeasonId
        ? { playerId: playerStats.player.id, seasonId: selectedSeasonId }
        : undefined,
    [playerStats, selectedSeasonId],
  )

  function handleRetry() {
    void refetchPlayerStats()
  }

  const { loadingMessage, showOfflineNoCache } = usePageConnection({
    hasCachedData,
    isFetching: isFetchingPlayerStats,
    isPending: isPendingPlayerStats && !hasCachedData && !isPlayerNotFound,
    isError: Boolean(profileError),
    hasRecoverableError,
    localOutboxScope,
    onRetry: handleRetry,
  })

  const isPageLoading =
    !showOfflineNoCache &&
    (!isSeasonReady || (isPendingPlayerStats && !playerStats && !isPlayerNotFound))
  const isRefreshingProfile = isFetchingPlayerStats && !!playerStats && !isPendingPlayerStats
  const notFoundMessage =
    isSeasonReady &&
    playerSlugParam &&
    hasFetchedPlayerStats &&
    !isFetchingPlayerStats &&
    (isPlayerNotFound || (!playerStats && !playerStatsError))
      ? 'Player stats were not found.'
      : null
  const blockingError = profileError && !hasCachedData ? profileError : null

  useEffect(() => {
    if (!playerStats || !selectedSeason || !playerSlugParam) return

    const canonicalSlug = playerSlug(playerStats.player)
    if (playerSlugParam === canonicalSlug) return

    navigate(buildPlayerPath(selectedSeason, playerStats.player), {
      replace: true,
      state: location.state,
    })
  }, [location.state, navigate, playerSlugParam, playerStats, selectedSeason])

  return (
    <PageBoundary
      isLoading={isPageLoading}
      isRefreshing={isRefreshingProfile}
      loadingMessage={loadingMessage}
      showOfflineNoCache={showOfflineNoCache}
      error={blockingError}
      notFoundMessage={notFoundMessage}
      onRetry={handleRetry}
    >
      {playerStats ? (
        <div className="flex flex-col gap-2xl">
          {toastMessage ? (
            <div
              role="alert"
              className="fixed bottom-4 right-4 z-50 animate-fade-in rounded-lg border border-red-400/40 bg-red-950/40 px-lg py-md text-sm font-semibold text-red-300 shadow-lg"
            >
              {toastMessage}
            </div>
          ) : null}

          <HomeNavigation homePath={homePath} />
          <BackButton to={profileBackTo} fallbackTo={homePath} className="self-start" />

          <PlayerProfileHeader
            playerStats={playerStats}
            seasons={seasons}
            selectedSeasonId={selectedSeasonId}
            onSeasonChange={setSeasonId}
            isEditing={isEditing}
            isKingOfYeets={isKingOfYeets}
            isKingOfDeaths={isKingOfDeaths}
            flavor={playerMeta.flavor}
            characters={playerMeta.characters}
          />

          {nemesis ? (
            <NemesisCard
              dungeon={nemesis.dungeon}
              sharePercent={nemesis.sharePercent}
              bannerImageUrl={getDungeonBannerImageFromStats(
                resolveDungeonBannerSeasonKey(playerStats.season.name),
                nemesis.dungeon,
              )}
            />
          ) : null}

          {nemesisBoss ? (
            <NemesisBossCard
              nemesisBoss={nemesisBoss}
              deathsPath={buildActivityPath(playerStats.season, 'deaths', {
                player: playerStats.player,
                dungeon: nemesisBoss.dungeon,
              })}
            />
          ) : null}

          <ActivityLinks
            label={`${playerStats.player.displayName}'s events`}
            season={playerStats.season}
            filters={{ player: playerStats.player }}
            review={{ playerId: playerStats.player.id }}
          />

          {!canWrite && linkRejected ? (
            <p
              role="status"
              className="rounded-md border border-border-subtle bg-surface-base px-lg py-md text-sm text-text-secondary"
            >
              {INVALID_EDITOR_LINK_MESSAGE}
            </p>
          ) : null}

          <DungeonBreakdownSection
            mode={breakdownMode}
            dungeons={dungeonsForBreakdown}
            canEdit={canWrite}
            onEnterEdit={handleEnterEdit}
            onCancel={handleCancelEdit}
            onDone={() => {
              void handleDoneEdit()
            }}
            isSaving={isSaving}
            onAdjust={handleAdjustDraft}
            season={playerStats.season}
            pendingSyncStatus={pendingSyncStatus}
            onPendingSyncRetry={handlePendingSyncRetry}
            onConflictReapply={handleConflictReapply}
            onConflictDiscard={handleConflictDiscard}
            isResolvingConflict={isResolvingConflict}
            dungeonBackTo={buildPlayerPath(playerStats.season, playerStats.player)}
            profileBackTo={profileBackTo}
          />
        </div>
      ) : null}
    </PageBoundary>
  )
}
