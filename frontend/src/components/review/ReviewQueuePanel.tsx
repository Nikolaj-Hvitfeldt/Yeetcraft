import { useState } from 'react'
import type { ReviewStatusFilter } from '../../api/api'
import type { ReviewItem } from '../../api/types'
import { useOnlineStatus } from '../../hooks/online-status-context'
import {
  useReviewQueue,
  useReviewResolution,
  type ReviewResolutionAction,
} from '../../hooks/useReview'
import { getUserFacingErrorMessage } from '../../utils/api-error'
import { describeReprocess, summarizeReprocess } from '../../utils/review-format'
import { PanelState } from '../ui/PanelState'
import { ReviewItemCard } from './ReviewItemCard'

const STATUS_OPTIONS: { value: ReviewStatusFilter; label: string }[] = [
  { value: 'open', label: 'Held' },
  { value: 'resolved', label: 'Accepted' },
  { value: 'all', label: 'All' },
]

type Feedback = { tone: 'success' | 'error'; message: string }

export function ReviewQueuePanel() {
  const [status, setStatus] = useState<ReviewStatusFilter>('open')
  const [feedback, setFeedback] = useState<Feedback | null>(null)
  const isOnline = useOnlineStatus()
  const queueQuery = useReviewQueue(status, { enabled: true })
  const resolution = useReviewResolution()
  const queue = queueQuery.data
  const items = queue?.items ?? []
  const openTotal = queue
    ? Object.values(queue.openCounts).reduce((sum, count) => sum + count, 0)
    : 0
  const disabled = !isOnline || resolution.isPending

  function run(action: ReviewResolutionAction) {
    setFeedback(null)
    resolution.mutate(action, {
      onSuccess: (response) =>
        setFeedback({ tone: 'success', message: describeReprocess(summarizeReprocess(response)) }),
      onError: (error) => setFeedback({ tone: 'error', message: getUserFacingErrorMessage(error) }),
    })
  }

  const isOfflineWithoutData = queueQuery.isPending && queueQuery.fetchStatus === 'paused'

  return (
    <section aria-labelledby="review-queue-heading" className="flex flex-col gap-lg">
      <h2 id="review-queue-heading" className="sr-only">
        Held uploads
      </h2>
      <div className="flex flex-wrap items-center justify-between gap-sm">
        <div role="group" aria-label="Show" className="inline-flex gap-xs">
          {STATUS_OPTIONS.map((option) => (
            <button
              key={option.value}
              type="button"
              aria-pressed={status === option.value}
              onClick={() => setStatus(option.value)}
              className={
                status === option.value
                  ? 'min-h-9 rounded-pill border border-accent-primary bg-overlay-dark px-md text-xs font-semibold text-accent-primary'
                  : 'min-h-9 rounded-pill border border-border-subtle px-md text-xs font-semibold text-text-secondary hover:border-accent-primary'
              }
            >
              {option.label}
            </button>
          ))}
        </div>
        {status !== 'resolved' && openTotal > 0 ? (
          <button
            type="button"
            disabled={disabled}
            onClick={() => run({ kind: 'reprocess', itemIds: [] })}
            className="min-h-9 rounded-[20px] border border-border-subtle px-lg text-xs font-semibold text-text-secondary transition-colors hover:border-accent-primary hover:text-accent-primary disabled:opacity-40"
          >
            Re-check all held uploads
          </button>
        ) : null}
      </div>

      {!isOnline ? (
        <p role="status" className="text-xs text-text-secondary">
          You&apos;re offline. Fixing held uploads needs a connection.
        </p>
      ) : null}

      {feedback ? (
        <p
          role={feedback.tone === 'error' ? 'alert' : 'status'}
          className={
            feedback.tone === 'error'
              ? 'rounded-md border border-red-400/30 bg-red-950/20 px-md py-sm text-xs text-red-300'
              : 'rounded-md border border-emerald-400/30 bg-emerald-950/20 px-md py-sm text-xs text-emerald-300'
          }
        >
          {feedback.message}
        </p>
      ) : null}

      {isOfflineWithoutData ? (
        <PanelState
          isEmpty
          emptyMessage="You're offline. Held uploads load once you're back online."
        />
      ) : (
        <PanelState
          isLoading={queueQuery.isPending}
          loadingMessage="Loading held uploads..."
          error={queueQuery.error}
          onRetry={() => void queueQuery.refetch()}
          isEmpty={items.length === 0}
          emptyMessage={
            status === 'open'
              ? 'Nothing is held. Every uploaded death matched a known character, dungeon, and season.'
              : 'No accepted uploads from the review queue yet.'
          }
          refreshError={queue ? queueQuery.error : null}
          onRefreshRetry={() => void queueQuery.refetch()}
        >
          {items.length > 0 && queue ? (
            <>
              {queue.total > items.length ? (
                <p
                  role="status"
                  className="mb-md rounded-md border border-amber-400/40 bg-amber-950/30 px-md py-sm text-xs text-amber-200"
                >
                  Showing the {items.length} most recent of {queue.total}. The rest appear here as
                  these are fixed or re-checked; linking a character or dungeon also re-checks
                  matching uploads that are not listed.
                </p>
              ) : null}
              <ol className="flex flex-col gap-md" aria-label="Held uploads">
                {items.map((item: ReviewItem) => (
                  <li key={item.id}>
                    <ReviewItemCard
                      item={item}
                      assignableCharacters={queue.assignableCharacters}
                      assignableDungeons={queue.assignableDungeons}
                      disabled={disabled}
                      onAssignCharacter={(target, characterId) =>
                        run({ kind: 'assign-character', itemId: target.id, characterId })
                      }
                      onAssignDungeon={(target, dungeonId) =>
                        run({ kind: 'assign-dungeon', itemId: target.id, dungeonId })
                      }
                      onRecheck={(target) => run({ kind: 'reprocess', itemIds: [target.id] })}
                    />
                  </li>
                ))}
              </ol>
            </>
          ) : null}
        </PanelState>
      )}
    </section>
  )
}
