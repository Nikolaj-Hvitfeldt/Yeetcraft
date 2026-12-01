import { Link } from 'react-router-dom'
import type { NemesisBoss } from '../../api/types'
import { pluralize } from '../../utils/activity'
import { cn } from '../../utils/cn'
import { StatItem } from '../ui/StatItem'

/**
 * Nemesis Boss (Phase 7): the catalogued boss encounter where this player,
 * across all their characters, has the most accepted deaths this season.
 * Separate from the Nemesis Dungeon card; rendered only with real data.
 */
export function NemesisBossCard({ nemesisBoss, deathsPath, className }: NemesisBossCardProps) {
  const { encounter, dungeon } = nemesisBoss

  return (
    <article
      aria-labelledby="nemesis-boss-title"
      className={cn(
        'flex flex-col gap-xl rounded-3xl border border-accent-secondary bg-surface-section p-xl shadow-[0_25px_50px_-12px_rgba(0,0,0,0.25)]',
        className,
      )}
    >
      <div>
        <p className="text-xs font-bold leading-4 text-accent-primary">Nemesis Boss</p>
        <h2
          id="nemesis-boss-title"
          className="pt-xs font-heading text-3xl font-bold leading-9 text-text-primary"
        >
          {encounter.name}
        </h2>
        <p className="pt-sm text-sm leading-5 text-text-secondary">
          In {dungeon.name}. {nemesisBoss.sharePercent}% of their{' '}
          {pluralize(nemesisBoss.bossMistakes, 'boss death')} across all their characters happened
          here.
        </p>
      </div>

      <div className="grid gap-md sm:grid-cols-2 xl:grid-cols-4">
        <StatItem label="Total" value={nemesisBoss.totalMistakes} kind="total" />
        <StatItem label="Deaths" value={nemesisBoss.deaths} kind="deaths" />
        <StatItem label="Yeets" value={nemesisBoss.yeets} kind="yeets" />
        <StatItem
          label="Boss share"
          value={`${nemesisBoss.sharePercent}%`}
          kind="default"
          infoTooltip="The share of this player's uploaded boss deaths this season that happened at this boss. Trash deaths and totals typed in by hand do not count."
        />
      </div>

      {deathsPath ? (
        <Link
          to={deathsPath}
          className="self-start text-xs font-semibold text-text-link underline-offset-2 hover:underline"
        >
          See their deaths in {dungeon.name}
        </Link>
      ) : null}
    </article>
  )
}

interface NemesisBossCardProps {
  nemesisBoss: NemesisBoss
  deathsPath?: string
  className?: string
}
