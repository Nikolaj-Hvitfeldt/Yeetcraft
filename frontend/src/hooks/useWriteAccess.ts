import { useSyncExternalStore } from 'react'
import {
  hasPendingLinkToken,
  hasWriteAccess,
  isAccessTokenRejected,
  subscribeWriteAccess,
} from '../utils/token'

function subscribe(onChange: () => void): () => void {
  return subscribeWriteAccess(() => onChange())
}

export function useWriteAccess(): boolean {
  return useSyncExternalStore(subscribe, hasWriteAccess)
}

/**
 * True when the API rejected the stored editor key (401) and no new key has
 * been adopted since.
 */
export function useAccessLinkRejected(): boolean {
  return useSyncExternalStore(subscribe, isAccessTokenRejected)
}

/**
 * True while a link with a different key waits for the editor to confirm.
 */
export function usePendingLinkToken(): boolean {
  return useSyncExternalStore(subscribe, hasPendingLinkToken)
}

export const INVALID_EDITOR_LINK_MESSAGE = 'This editor link is no longer valid. Ask for a new one.'
