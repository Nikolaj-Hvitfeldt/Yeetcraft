import { useEffect, useState } from 'react'
import {
  hasPendingLinkToken,
  hasWriteAccess,
  isAccessTokenRejected,
  subscribeWriteAccess,
} from '../utils/token'

export function useWriteAccess(): boolean {
  const [canWrite, setCanWrite] = useState(() => hasWriteAccess())

  useEffect(() => subscribeWriteAccess(setCanWrite), [])

  return canWrite
}

/**
 * True when the API rejected the stored editor key (401) and no new key has
 * been adopted since.
 */
export function useAccessLinkRejected(): boolean {
  const [rejected, setRejected] = useState(() => isAccessTokenRejected())

  useEffect(() => subscribeWriteAccess(() => setRejected(isAccessTokenRejected())), [])

  return rejected
}

/**
 * True while a link with a different key waits for the editor to confirm.
 */
export function usePendingLinkToken(): boolean {
  const [pending, setPending] = useState(() => hasPendingLinkToken())

  useEffect(() => subscribeWriteAccess(() => setPending(hasPendingLinkToken())), [])

  return pending
}

export const INVALID_EDITOR_LINK_MESSAGE = 'This editor link is no longer valid. Ask for a new one.'
