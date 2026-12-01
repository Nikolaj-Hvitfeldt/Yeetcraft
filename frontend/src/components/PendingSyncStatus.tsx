import type { ReactNode } from 'react'
import type { QueuedStatLine } from '../lib/write-outbox/resolve-conflict'
import type { WriteStatus } from '../lib/write-outbox/types'

type PendingSyncStatusProps = {
  status: WriteStatus
  lastError?: string
  onRetry?: () => void
  /** Conflict only: queued edit lines to show the user what they would keep. */
  conflictDetails?: readonly QueuedStatLine[]
  /** Conflict only: re-base the queued edit on the latest stats and send it. */
  onReapply?: () => void
  /** Conflict only: drop the queued edit and keep the server totals. */
  onDiscard?: () => void
  isResolving?: boolean
  /** Per-status headline overrides (defaults describe a stats edit). */
  copy?: Partial<Record<WriteStatus, string>>
  reapplyLabel?: string
  discardLabel?: string
  /** Extra context shown after the headline, e.g. what the queued change is. */
  children?: ReactNode
}

const STATUS_COPY = {
  pending: 'Saved locally — waiting to sync',
  syncing: 'Syncing saved changes…',
  failed: "Couldn't sync changes",
  conflict: 'Your saved edit conflicts with newer stats',
} as const satisfies Record<WriteStatus, string>

const ACTION_CLASS =
  'text-accent-primary underline-offset-2 hover:underline disabled:opacity-40 disabled:no-underline'

export function PendingSyncStatus({
  status,
  lastError,
  onRetry,
  conflictDetails,
  onReapply,
  onDiscard,
  isResolving = false,
  copy,
  reapplyLabel = 'Re-apply my edit',
  discardLabel = 'Discard my edit',
  children,
}: PendingSyncStatusProps) {
  const showError = (status === 'failed' || status === 'conflict') && lastError

  return (
    <div
      role="status"
      aria-live="polite"
      className="inline-flex flex-wrap items-center gap-sm rounded-[12px] border border-amber-400/40 bg-amber-950/30 px-[10px] py-xs text-[11px] font-semibold text-amber-200"
    >
      <span>{copy?.[status] ?? STATUS_COPY[status]}</span>
      {children ? <span className="font-normal text-amber-100/80">{children}</span> : null}
      {showError ? <span className="font-normal text-amber-100/80">{lastError}</span> : null}
      {status === 'conflict' && conflictDetails && conflictDetails.length > 0 ? (
        <ul aria-label="Your saved edit" className="w-full font-normal text-amber-100/80">
          {conflictDetails.map((line) => (
            <li key={line.dungeonId}>{line.text}</li>
          ))}
        </ul>
      ) : null}
      {status === 'failed' && onRetry ? (
        <button type="button" onClick={onRetry} className={ACTION_CLASS}>
          Retry now
        </button>
      ) : null}
      {status === 'conflict' && onReapply ? (
        <button type="button" onClick={onReapply} disabled={isResolving} className={ACTION_CLASS}>
          {reapplyLabel}
        </button>
      ) : null}
      {status === 'conflict' && onDiscard ? (
        <button type="button" onClick={onDiscard} disabled={isResolving} className={ACTION_CLASS}>
          {discardLabel}
        </button>
      ) : null}
    </div>
  )
}
