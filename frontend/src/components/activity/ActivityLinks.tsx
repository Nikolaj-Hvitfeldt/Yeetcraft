import { Link } from 'react-router-dom'
import type { SeasonSummary } from '../../api/types'
import { useWriteAccess } from '../../hooks/useWriteAccess'
import {
  ACTIVITY_VIEW_TITLES,
  ACTIVITY_VIEWS,
  buildActivityPath,
  buildReviewPath,
  type ActivityPathFilters,
} from '../../utils/activity'

const LINK_CLASS =
  'inline-flex h-9 items-center rounded-[20px] border border-border-subtle bg-surface-base px-md text-xs font-semibold text-text-secondary outline-none transition-colors hover:border-accent-primary hover:text-accent-primary focus-visible:border-accent-primary'

/**
 * Links from a profile or dungeon page into the public event views, plus an
 * editor-only Review link (shown only while the editor link is unlocked).
 * Imported directly, not through the activity index, so the profile and
 * dungeon chunks do not pull in the activity page.
 */
export function ActivityLinks({ season, filters, review, label }: ActivityLinksProps) {
  const canWrite = useWriteAccess()

  return (
    <nav aria-label={label} className="flex flex-wrap items-center gap-sm">
      {ACTIVITY_VIEWS.map((view) => (
        <Link key={view} to={buildActivityPath(season, view, filters)} className={LINK_CLASS}>
          {ACTIVITY_VIEW_TITLES[view]}
        </Link>
      ))}
      {canWrite ? (
        <Link
          to={buildReviewPath({ seasonId: season.id, ...review })}
          className="inline-flex h-9 items-center rounded-[20px] border border-accent-primary px-md text-xs font-semibold text-accent-primary outline-none transition-colors hover:bg-overlay-dark focus-visible:bg-overlay-dark"
        >
          Review deaths
        </Link>
      ) : null}
    </nav>
  )
}

interface ActivityLinksProps {
  season: Pick<SeasonSummary, 'id' | 'name'>
  filters: ActivityPathFilters
  review: { playerId?: string; dungeonId?: string }
  label: string
}
