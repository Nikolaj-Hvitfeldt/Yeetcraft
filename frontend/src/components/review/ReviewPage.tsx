import type { ReactNode } from 'react'
import { useSearchParams } from 'react-router-dom'
import {
  INVALID_EDITOR_LINK_MESSAGE,
  useAccessLinkRejected,
  useWriteAccess,
} from '../../hooks/useWriteAccess'
import { useReviewQueue } from '../../hooks/useReview'
import { cn } from '../../utils/cn'
import { BackButton } from '../ui/BackButton'
import { DeathEventsPanel } from './DeathEventsPanel'
import { ReviewQueuePanel } from './ReviewQueuePanel'

type ReviewTab = 'deaths' | 'held'

/**
 * Editor-only Review page (Phase 5): reclassify uploaded deaths and fix held
 * companion uploads. Unlocked by the shared `#token=` editor link like every edit.
 */
export function ReviewPage() {
  const canWrite = useWriteAccess()
  const linkRejected = useAccessLinkRejected()
  const [searchParams, setSearchParams] = useSearchParams()
  const tab: ReviewTab = searchParams.get('tab') === 'held' ? 'held' : 'deaths'
  const openQueue = useReviewQueue('open', { enabled: canWrite })
  const heldCount = openQueue.data
    ? Object.values(openQueue.data.openCounts).reduce((sum, count) => sum + count, 0)
    : null

  function selectTab(next: ReviewTab) {
    setSearchParams(next === 'held' ? { tab: 'held' } : {}, { replace: true })
  }

  return (
    <div className="mx-auto flex w-full max-w-[880px] flex-col gap-xl">
      <div className="flex flex-col gap-lg">
        <BackButton fallbackTo="/" label="Leaderboards" className="self-start" />
        <header>
          <h1 className="font-heading text-2xl font-bold text-text-primary">Review</h1>
          <p className="mt-xs text-sm text-text-secondary">
            Uploaded deaths start as deaths. Mark the ones that were yeets, or ignore ones that
            should not count. Held uploads wait here until they match a character, dungeon, and
            season.
          </p>
        </header>
      </div>

      {!canWrite ? (
        <div
          role="alert"
          className="rounded-md border border-border-subtle bg-surface-base px-2xl py-4xl text-center text-sm text-text-secondary"
        >
          {linkRejected
            ? INVALID_EDITOR_LINK_MESSAGE
            : 'Reviewing deaths is for editors. Open the shared editor link on this device to unlock it.'}
        </div>
      ) : (
        <>
          <div role="tablist" aria-label="Review sections" className="flex gap-sm">
            <TabButton
              id="review-tab-deaths"
              controls="review-panel-deaths"
              selected={tab === 'deaths'}
              onSelect={() => selectTab('deaths')}
            >
              Recent deaths
            </TabButton>
            <TabButton
              id="review-tab-held"
              controls="review-panel-held"
              selected={tab === 'held'}
              onSelect={() => selectTab('held')}
            >
              Held uploads
              {heldCount !== null ? (
                <span
                  className={cn(
                    'ml-sm rounded-pill px-sm text-[11px]',
                    heldCount > 0 ? 'bg-amber-500/20 text-amber-300' : 'text-text-tertiary',
                  )}
                  aria-label={`${heldCount} held`}
                >
                  {heldCount}
                </span>
              ) : null}
            </TabButton>
          </div>

          <div
            role="tabpanel"
            id={tab === 'deaths' ? 'review-panel-deaths' : 'review-panel-held'}
            aria-labelledby={tab === 'deaths' ? 'review-tab-deaths' : 'review-tab-held'}
          >
            {tab === 'deaths' ? <DeathEventsPanel /> : <ReviewQueuePanel />}
          </div>
        </>
      )}
    </div>
  )
}

function TabButton({
  id,
  controls,
  selected,
  onSelect,
  children,
}: {
  id: string
  controls: string
  selected: boolean
  onSelect: () => void
  children: ReactNode
}) {
  return (
    <button
      id={id}
      type="button"
      role="tab"
      aria-selected={selected}
      aria-controls={controls}
      onClick={onSelect}
      className={cn(
        'inline-flex min-h-10 items-center rounded-2xl border px-lg text-sm font-semibold transition-colors',
        selected
          ? 'border-accent-primary bg-overlay-dark text-accent-primary'
          : 'border-border-subtle bg-surface-base text-text-secondary hover:border-accent-primary',
      )}
    >
      {children}
    </button>
  )
}
