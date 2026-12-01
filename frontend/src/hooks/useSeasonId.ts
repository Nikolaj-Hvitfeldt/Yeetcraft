import { useEffect, useMemo } from 'react'
import { useNavigate, useParams, useLocation } from 'react-router-dom'
import { findSelectedSeason } from '../utils/season'
import { buildSeasonHomePath, replaceSeasonSlugInPath } from '../utils/routes'
import { findSeasonBySlug } from '../utils/slug'
import { useSeasons } from './useStats'

export function useSeasonId() {
  const { seasonSlug } = useParams<{ seasonSlug?: string }>()
  const navigate = useNavigate()
  const location = useLocation()
  const { data: seasons, isPending: isPendingSeasons } = useSeasons()

  const seasonList = useMemo(() => seasons ?? [], [seasons])

  const selectedSeason = useMemo(
    () => findSelectedSeason(seasonList, seasonSlug),
    [seasonList, seasonSlug],
  )

  const selectedSeasonId = selectedSeason?.id

  const isSeasonReady = !isPendingSeasons && selectedSeasonId !== undefined

  useEffect(() => {
    if (isPendingSeasons || !seasonSlug || !selectedSeason) return
    if (findSeasonBySlug(seasonList, seasonSlug)) return

    // The slug matched nothing, so `selectedSeason` is the current-season fallback.
    navigate(replaceSeasonSlugInPath(location.pathname, seasonList, selectedSeason), {
      replace: true,
    })
  }, [isPendingSeasons, location.pathname, navigate, seasonList, seasonSlug, selectedSeason])

  function setSeasonId(seasonId: string) {
    const nextSeason = seasonList.find((season) => season.id === seasonId)
    if (!nextSeason) return

    if (!seasonSlug) {
      navigate(buildSeasonHomePath(nextSeason), { replace: true })
      return
    }

    navigate(replaceSeasonSlugInPath(location.pathname, seasonList, nextSeason), {
      replace: true,
    })
  }

  return {
    seasons: seasonList,
    isPendingSeasons,
    isSeasonReady,
    selectedSeasonId,
    selectedSeason,
    setSeasonId,
    homePath: selectedSeason ? buildSeasonHomePath(selectedSeason) : '/',
  }
}
