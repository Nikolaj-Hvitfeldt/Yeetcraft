import { Link } from 'react-router-dom'
import type { PublicRun, SeasonSummary } from '../../api/types'
import { buildActivityPath, pluralize } from '../../utils/activity'
import { formatDateTime } from '../../utils/review-format'
import { buildDungeonPath, buildPlayerPath } from '../../utils/routes'

export function PublicRunRow({ run, season, highlightPlayerId }: PublicRunRowProps) {
  const started = formatDateTime(run.startedAt)

  return (
    <article
      aria-label={`${run.dungeon.name} +${run.keystoneLevel}, ${started}`}
      className="flex flex-col gap-md rounded-md border border-border-subtle bg-surface-base p-lg"
    >
      <div className="flex flex-wrap items-start justify-between gap-sm">
        <p className="text-sm font-semibold text-text-primary">
          <Link
            to={buildDungeonPath(season, run.dungeon)}
            className="outline-none hover:text-accent-primary focus-visible:text-accent-primary"
          >
            {run.dungeon.name}
          </Link>{' '}
          <span className="font-number text-accent-primary">+{run.keystoneLevel}</span>
        </p>
        <time dateTime={run.startedAt} className="shrink-0 text-xs text-text-tertiary">
          Started {started}
        </time>
      </div>

      <p className="text-sm text-text-secondary">
        <span className="font-semibold text-stat-deaths">{pluralize(run.deaths, 'death')}</span>
        {' · '}
        <span className="font-semibold text-stat-yeets">{pluralize(run.yeets, 'yeet')}</span>
        {' in this run'}
      </p>

      <ul className="flex flex-wrap gap-sm" aria-label="Deaths per player">
        {run.players.map((player) => (
          <li
            key={player.id}
            className={
              player.id === highlightPlayerId
                ? 'rounded-pill border border-accent-primary px-md py-xs text-xs'
                : 'rounded-pill border border-border-subtle px-md py-xs text-xs'
            }
          >
            <Link
              to={buildPlayerPath(season, player)}
              className="font-semibold text-text-primary hover:text-accent-primary"
            >
              {player.displayName}
            </Link>{' '}
            <span className="text-text-secondary">
              {pluralize(player.deaths, 'death')}, {pluralize(player.yeets, 'yeet')}
            </span>
          </li>
        ))}
      </ul>

      <Link
        to={buildActivityPath(season, 'deaths', { runId: run.id })}
        className="self-start text-xs font-semibold text-text-link underline-offset-2 hover:underline"
      >
        See the deaths in this run
      </Link>
    </article>
  )
}

interface PublicRunRowProps {
  run: PublicRun
  season: Pick<SeasonSummary, 'name'>
  highlightPlayerId?: string
}
