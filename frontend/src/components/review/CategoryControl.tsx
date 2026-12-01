import type { EventCategory } from '../../api/types'
import { cn } from '../../utils/cn'
import { CATEGORY_LABELS, EVENT_CATEGORIES } from '../../utils/review-format'

const SELECTED_CLASS: Record<EventCategory, string> = {
  death: 'border-stat-deaths bg-overlay-dark text-stat-deaths',
  yeet: 'border-stat-yeets bg-overlay-dark text-stat-yeets',
  ignored: 'border-text-secondary bg-overlay-dark text-text-primary',
}

/** Death / Yeet / Ignored segmented control for one event. */
export function CategoryControl({ value, disabled, onChange, label }: CategoryControlProps) {
  return (
    <div role="group" aria-label={label} className="inline-flex gap-xs">
      {EVENT_CATEGORIES.map((category) => {
        const selected = category === value
        return (
          <button
            key={category}
            type="button"
            aria-pressed={selected}
            disabled={disabled}
            onClick={() => {
              if (!selected) onChange(category)
            }}
            className={cn(
              'min-h-9 min-w-[72px] rounded-pill border px-md text-xs font-semibold transition-colors',
              'outline-none focus-visible:ring-2 focus-visible:ring-accent-primary',
              'disabled:cursor-not-allowed disabled:opacity-50',
              selected
                ? SELECTED_CLASS[category]
                : 'border-border-subtle bg-surface-base text-text-secondary hover:border-accent-primary hover:text-text-primary',
            )}
          >
            {CATEGORY_LABELS[category]}
          </button>
        )
      })}
    </div>
  )
}

interface CategoryControlProps {
  value: EventCategory
  disabled?: boolean
  onChange: (category: EventCategory) => void
  label: string
}
