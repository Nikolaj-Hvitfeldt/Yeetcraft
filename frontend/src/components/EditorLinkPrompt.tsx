import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { usePendingLinkToken } from '../hooks/useWriteAccess'
import { subscribeOutbox } from '../lib/write-outbox/store'
import { syncOutbox } from '../lib/write-outbox/sync'
import { acceptPendingLinkToken, dismissPendingLinkToken } from '../utils/token'

/**
 * Asks before an editor link replaces a different key already saved on this
 * device, and warns when queued edits were saved under the current key.
 */
export function EditorLinkPrompt() {
  const queryClient = useQueryClient()
  const isPending = usePendingLinkToken()
  const [queuedCount, setQueuedCount] = useState(0)
  const keepButtonRef = useRef<HTMLButtonElement>(null)
  const returnFocusRef = useRef<HTMLElement | null>(null)

  // alertdialog: move focus to the safe choice when the prompt opens, and give
  // it back to where it was when the prompt closes.
  useEffect(() => {
    if (!isPending) return
    returnFocusRef.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null
    keepButtonRef.current?.focus()
    return () => {
      const previous = returnFocusRef.current
      if (previous && previous.isConnected) previous.focus()
    }
  }, [isPending])

  useEffect(() => {
    if (!isPending) return
    return subscribeOutbox((writes) => setQueuedCount(writes.length))
  }, [isPending])

  if (!isPending) return null

  function handleUseNewLink() {
    acceptPendingLinkToken()
    // Queued edits under the old key are marked as needing the original link.
    void syncOutbox(queryClient)
  }

  return (
    <div
      role="alertdialog"
      aria-labelledby="editor-link-prompt-title"
      aria-describedby="editor-link-prompt-body"
      className="fixed top-4 left-1/2 z-50 w-[min(92vw,28rem)] -translate-x-1/2 rounded-2xl border border-border-subtle bg-surface-secondary/95 px-md py-sm shadow-lg backdrop-blur-sm"
    >
      <p id="editor-link-prompt-title" className="text-sm font-semibold text-text-primary">
        Use this editor link?
      </p>
      <div id="editor-link-prompt-body" className="pt-xs text-xs leading-5 text-text-secondary">
        <p>This link has a different editor key than the one saved on this device.</p>
        {queuedCount > 0 ? (
          <p className="pt-xs font-semibold text-amber-300">
            {queuedCount === 1
              ? '1 edit is waiting to sync.'
              : `${queuedCount} edits are waiting to sync.`}{' '}
            They were saved with the current key and will not sync with the new link.
          </p>
        ) : null}
      </div>
      <div className="flex gap-sm pt-sm">
        <button
          type="button"
          onClick={handleUseNewLink}
          className="rounded-[20px] border border-accent-primary px-md py-xs text-xs font-semibold text-accent-primary transition-colors hover:bg-overlay-dark"
        >
          Use new link
        </button>
        <button
          ref={keepButtonRef}
          type="button"
          onClick={dismissPendingLinkToken}
          className="rounded-[20px] border border-border-subtle px-md py-xs text-xs font-semibold text-text-secondary transition-colors hover:bg-overlay-dark"
        >
          Keep current
        </button>
      </div>
    </div>
  )
}
