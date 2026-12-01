import { cn } from '../../utils/cn'
import { STAT_COLOR_BY_KIND, type StatKind } from '../../utils/stat-colors'

const STAT_COUNTER_BUTTON_CLASS =
  'flex h-full w-7 items-center justify-center rounded-sm border border-transparent text-text-secondary outline-none transition-colors focus:border-accent-primary focus-visible:border-accent-primary disabled:cursor-not-allowed'

export function StatCounter({
  value,
  field,
  label,
  onDelta,
  disabled = false,
  className,
}: StatCounterProps) {
  const colorClass = STAT_COLOR_BY_KIND[field]
  const isMinusDisabled = disabled || value <= 0
  const target = label ? `${field} for ${label}` : field

  return (
    <div
      className={cn(
        'flex h-[34px] w-[88px] items-center justify-between gap-xs rounded-sm border border-border-subtle px-xs',
        className,
      )}
    >
      <button
        type="button"
        aria-label={`Decrease ${target}`}
        disabled={isMinusDisabled}
        onClick={() => onDelta(-1)}
        className={cn(STAT_COUNTER_BUTTON_CLASS, isMinusDisabled ? 'opacity-40' : 'opacity-100')}
      >
        &minus;
      </button>

      <p
        aria-live="polite"
        aria-atomic="true"
        className={cn('w-[32px] text-center font-number text-sm leading-[18px]', colorClass)}
      >
        {value}
        <span className="sr-only"> {target}</span>
      </p>

      <button
        type="button"
        aria-label={`Increase ${target}`}
        disabled={disabled}
        onClick={() => onDelta(1)}
        className={cn(STAT_COUNTER_BUTTON_CLASS, disabled ? 'opacity-40' : 'opacity-100')}
      >
        +
      </button>
    </div>
  )
}

interface StatCounterProps {
  value: number
  field: StatKind
  /** Row context (e.g. the dungeon name) so each control has a unique accessible name. */
  label?: string
  onDelta: (delta: 1 | -1) => void
  disabled?: boolean
  className?: string
}
