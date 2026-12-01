import { Link } from 'react-router-dom'
import type { PublicDeath, SeasonSummary } from '../../api/types'
import { isClassKey } from '../../assets/classes'
import { describePublicCause, describePublicEncounter, publicSpellLink } from '../../utils/activity'
import { formatDateTime } from '../../utils/review-format'
import { buildDungeonPath, buildPlayerPath } from '../../utils/routes'
import { STAT_COLOR_BY_KIND } from '../../utils/stat-colors'
import { cn } from '../../utils/cn'
import { ClassIcon } from '../ClassIcon'

const CATEGORY_LABEL = { death: 'Death', yeet: 'Yeet' } as const

export function PublicDeathRow({ death, season }: PublicDeathRowProps) {
  const cause = describePublicCause(death.cause)
  const link = publicSpellLink(death.cause)
  const classKey = death.character.classKey
  const when = formatDateTime(death.diedAt)

  return (
    <article
      aria-label={`${death.player.displayName}, ${CATEGORY_LABEL[death.category].toLowerCase()} in ${death.dungeon.name}, ${when}`}
      className="flex flex-col gap-sm rounded-md border border-border-subtle bg-surface-base p-lg"
    >
      <div className="flex flex-wrap items-start justify-between gap-sm">
        <p className="flex min-w-0 flex-wrap items-center gap-sm text-sm font-semibold text-text-primary">
          <span
            className={cn(
              'rounded-pill border border-border-subtle px-sm py-[2px] text-[11px] font-bold uppercase tracking-wide',
              STAT_COLOR_BY_KIND[death.category === 'death' ? 'deaths' : 'yeets'],
            )}
          >
            {CATEGORY_LABEL[death.category]}
          </span>
          <Link
            to={buildPlayerPath(season, death.player)}
            className="outline-none hover:text-accent-primary focus-visible:text-accent-primary"
          >
            {death.player.displayName}
          </Link>
          <span className="flex items-center gap-xs font-normal text-text-secondary">
            {classKey && isClassKey(classKey) ? <ClassIcon classKey={classKey} size={16} /> : null}
            {death.character.name}
          </span>
        </p>
        <time dateTime={death.diedAt} className="shrink-0 text-xs text-text-tertiary">
          {when}
        </time>
      </div>

      <p className="text-xs text-text-secondary">
        <Link
          to={buildDungeonPath(season, death.dungeon)}
          className="text-text-link underline-offset-2 hover:underline"
        >
          {death.dungeon.name}
        </Link>{' '}
        +{death.run.keystoneLevel} ·{' '}
        <span className={death.encounter ? 'font-semibold text-text-primary' : undefined}>
          {death.encounter ? `Boss: ${describePublicEncounter(death.encounter)}` : 'Trash'}
        </span>
      </p>

      <p className="text-sm text-text-primary">
        {cause ? (
          <>
            <span className="text-text-secondary">Killed by </span>
            {link ? (
              <a
                href={link}
                target="_blank"
                rel="noreferrer noopener"
                className="font-semibold text-text-link underline-offset-2 hover:underline"
              >
                {cause.ability}
              </a>
            ) : (
              <span className="font-semibold">{cause.ability}</span>
            )}
            {cause.source ? (
              <>
                <span className="text-text-secondary"> from </span>
                <span className="font-semibold">{cause.source}</span>
              </>
            ) : null}
          </>
        ) : (
          <span className="text-text-secondary">Cause unknown</span>
        )}
      </p>
    </article>
  )
}

interface PublicDeathRowProps {
  death: PublicDeath
  season: Pick<SeasonSummary, 'name'>
}
