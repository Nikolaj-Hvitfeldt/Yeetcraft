import type { DeathEvent, EventCategory } from '../../api/types'
import { classes, type ClassKey } from '../../assets/classes'
import type { CorrectDeathEventWrite } from '../../lib/write-outbox/types'
import {
  CATEGORY_LABELS,
  describeCause,
  displayedCategory,
  describeEncounter,
  formatDateTime,
  spellLink,
} from '../../utils/review-format'
import { ClassIcon } from '../ClassIcon'
import { CategoryControl } from './CategoryControl'
import { CorrectionSyncStatus } from './CorrectionSyncStatus'

function isClassKey(value: string | null): value is ClassKey {
  return value !== null && value in classes
}

export function DeathEventCard({
  event,
  write,
  onChoose,
  onRetry,
  onReapply,
  onDiscard,
  isResolving = false,
}: DeathEventCardProps) {
  const category = displayedCategory(event, write)
  const link = spellLink(event.primaryCause)
  const isSyncing = write?.status === 'syncing'

  return (
    <article
      aria-label={`${event.player.displayName}, ${event.dungeon.name}, ${formatDateTime(event.diedAt)}`}
      className="flex flex-col gap-md rounded-md border border-border-subtle bg-surface-base p-lg"
    >
      <div className="flex flex-wrap items-start justify-between gap-sm">
        <div className="min-w-0">
          <p className="flex items-center gap-sm text-sm font-semibold text-text-primary">
            {isClassKey(event.character.classKey) ? (
              <ClassIcon classKey={event.character.classKey} size={18} />
            ) : null}
            <span>{event.player.displayName}</span>
            <span className="font-normal text-text-secondary">{event.character.name}</span>
          </p>
          <p className="mt-xs text-xs text-text-secondary">
            {event.dungeon.name} +{event.run.keystoneLevel} · {describeEncounter(event.encounterId)}{' '}
            · {event.season.name}
          </p>
        </div>
        <time dateTime={event.diedAt} className="shrink-0 text-xs text-text-tertiary">
          {formatDateTime(event.diedAt)}
        </time>
      </div>

      <p className="text-xs text-text-secondary">
        {link ? (
          <a
            href={link}
            target="_blank"
            rel="noreferrer noopener"
            className="text-text-link underline-offset-2 hover:underline"
          >
            {describeCause(event.primaryCause)}
          </a>
        ) : (
          describeCause(event.primaryCause)
        )}
        {event.primaryCause ? (
          <span className="text-text-tertiary"> · {event.primaryCause.confidence} confidence</span>
        ) : null}
      </p>

      <div className="flex flex-wrap items-center justify-between gap-sm">
        <CategoryControl
          value={category}
          disabled={isSyncing || isResolving}
          onChange={onChoose}
          label={`Classify ${event.player.displayName}'s death`}
        />
        {event.lastCorrection ? (
          <span className="text-[11px] text-text-tertiary">
            Changed from {CATEGORY_LABELS[event.lastCorrection.fromCategory].toLowerCase()}{' '}
            {formatDateTime(event.lastCorrection.appliedAt)}
          </span>
        ) : null}
      </div>

      {write ? (
        <CorrectionSyncStatus
          write={write}
          isResolving={isResolving}
          onRetry={onRetry}
          onReapply={onReapply}
          onDiscard={onDiscard}
        >
          {write.status === 'conflict'
            ? `You chose ${CATEGORY_LABELS[write.payload.toCategory].toLowerCase()}; it is now ${CATEGORY_LABELS[event.category].toLowerCase()}.`
            : null}
        </CorrectionSyncStatus>
      ) : null}
    </article>
  )
}

interface DeathEventCardProps {
  event: DeathEvent
  write?: CorrectDeathEventWrite
  onChoose: (category: EventCategory) => void
  onRetry: () => void
  onReapply: () => void
  onDiscard: () => void
  isResolving?: boolean
}
