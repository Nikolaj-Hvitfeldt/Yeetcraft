import { useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useSearchParams } from 'react-router-dom'
import {
  INVALID_EDITOR_LINK_MESSAGE,
  useAccessLinkRejected,
  useWriteAccess,
} from '../../hooks/useWriteAccess'
import { useReviewQueue } from '../../hooks/useReview'
import { cn } from '../../utils/cn'
import { readReviewFilters } from '../../utils/activity'
import { countOpenItems } from '../../utils/review-format'
import { BackButton } from '../ui/BackButton'
import { DeathEventsPanel } from './DeathEventsPanel'
import { ReviewQueuePanel } from './ReviewQueuePanel'

type ReviewTab = 'deaths' | 'held'

const REVIEW_TABS: readonly ReviewTab[] = ['deaths', 'held']

/**
 * Editor-only Review page (Phase 5): reclassify uploaded deaths and fix held
 * companion uploads. Unlocked by the shared `#token=` editor link like every edit.
 */
export function ReviewPage() {
  const canWrite = useWriteAccess()
  const linkRejected = useAccessLinkRejected()
  const [searchParams, setSearchParams] = useSearchParams()
  const tab: ReviewTab = searchParams.get('tab') === 'held' ? 'held' : 'deaths'
  // Filters from editor links on the public event views, read once on open.
  const [initialFilters] = useState(() => readReviewFilters(searchParams))
  const openQueue = useReviewQueue('open', { enabled: canWrite })
  const heldCount = openQueue.data ? countOpenItems(openQueue.data.openCounts) : null

  function selectTab(next: ReviewTab) {
    setSearchParams(next === 'held' ? { tab: 'held' } : {}, { replace: true })
  }

  const tabRefs = useRef<Partial<Record<ReviewTab, HTMLButtonElement | null>>>({})

  // ARIA tabs pattern (automatic activation): arrows move and select, Home/End
  // jump to the ends. Only the selected tab is in the Tab order.
  function handleTabKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const index = REVIEW_TABS.indexOf(tab)
    let nextIndex: number
    if (event.key === 'ArrowRight') nextIndex = (index + 1) % REVIEW_TABS.length
    else if (event.key === 'ArrowLeft')
      nextIndex = (index - 1 + REVIEW_TABS.length) % REVIEW_TABS.length
    else if (event.key === 'Home') nextIndex = 0
    else if (event.key === 'End') nextIndex = REVIEW_TABS.length - 1
    else return

    event.preventDefault()
    const next = REVIEW_TABS[nextIndex]
    if (next !== tab) selectTab(next)
    tabRefs.current[next]?.focus()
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
          <div
            role="tablist"
            aria-label="Review sections"
            onKeyDown={handleTabKeyDown}
            className="flex gap-sm"
          >
            <TabButton
              buttonRef={(element) => {
                tabRefs.current.deaths = element
              }}
              id="review-tab-deaths"
              controls="review-panel-deaths"
              selected={tab === 'deaths'}
              onSelect={() => selectTab('deaths')}
            >
              Recent deaths
            </TabButton>
            <TabButton
              buttonRef={(element) => {
                tabRefs.current.held = element
              }}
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
            {tab === 'deaths' ? (
              <DeathEventsPanel initialFilters={initialFilters} />
            ) : (
              <ReviewQueuePanel />
            )}
          </div>
        </>
      )}
    </div>
  )
}

function TabButton({
  buttonRef,
  id,
  controls,
  selected,
  onSelect,
  children,
}: {
  buttonRef: (element: HTMLButtonElement | null) => void
  id: string
  controls: string
  selected: boolean
  onSelect: () => void
  children: ReactNode
}) {
  return (
    <button
      ref={buttonRef}
      id={id}
      type="button"
      role="tab"
      aria-selected={selected}
      // Only the selected tab's panel is rendered, so only it may reference one.
      aria-controls={selected ? controls : undefined}
      tabIndex={selected ? 0 : -1}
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
