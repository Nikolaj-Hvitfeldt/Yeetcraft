import { useId, useState } from 'react'
import { maskCharacterGuid } from './character-guid'

/**
 * A combat-log character GUID, masked by default. Editors can reveal the full
 * id on demand; it is never put in a `title` or other attribute while masked.
 */
export function CharacterGuid({ guid }: { guid: string }) {
  const [revealed, setRevealed] = useState(false)
  const valueId = useId()

  return (
    <span className="inline-flex flex-wrap items-baseline gap-x-sm">
      <span id={valueId} className="break-all font-mono">
        {revealed ? guid : maskCharacterGuid(guid)}
      </span>
      <button
        type="button"
        aria-controls={valueId}
        onClick={() => setRevealed((current) => !current)}
        className="font-sans text-[11px] font-semibold text-accent-primary underline-offset-2 hover:underline focus-visible:underline"
      >
        {revealed ? 'Hide full ID' : 'Show full ID'}
      </button>
    </span>
  )
}
