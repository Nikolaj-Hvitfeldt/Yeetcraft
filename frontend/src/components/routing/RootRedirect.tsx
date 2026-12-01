import { Navigate } from 'react-router-dom'
import { LoadingSpinner } from '../LoadingSpinner'
import { useSeasons } from '../../hooks'
import { buildSeasonHomePath } from '../../utils/routes'
import { findSelectedSeason } from '../../utils/season'

export function RootRedirect() {
  const { data: seasons, isPending } = useSeasons()

  const currentSeason = seasons ? findSelectedSeason(seasons, null) : undefined
  if (isPending || !currentSeason) {
    return <LoadingSpinner />
  }

  return <Navigate to={buildSeasonHomePath(currentSeason)} replace />
}
