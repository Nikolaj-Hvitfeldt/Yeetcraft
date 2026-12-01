/**
 * Write-access token utilities for shared-link editing.
 *
 * Editors open the site via a link like:
 * https://yoursite.com/#token=friend-secret-key
 *
 * The key lives in the URL fragment, which browsers never send to the server,
 * so it stays out of hosting logs. Older `?token=` links are still read during
 * the transition. Both forms are stripped from the address bar immediately.
 *
 * The key is stored locally and sent only on writes and the editor-only review
 * reads (X-API-Key header, never in API URLs). Public reads do not use it.
 */

const TOKEN_STORAGE_KEY = 'yeetcraft_token'
const TOKEN_REJECTED_STORAGE_KEY = 'yeetcraft_token_rejected'
const TOKEN_PARAM = 'token'

type WriteAccessListener = (canWrite: boolean) => void

const writeAccessListeners = new Set<WriteAccessListener>()

/**
 * In-memory copies used when `localStorage` is blocked or throws (strict
 * privacy settings, some embedded webviews). Access then lasts for this tab.
 */
const memoryStore = new Map<string, string>()
/** Set once reading `localStorage` throws; from then on reads use `memoryStore`. */
let storageUnavailable = false
/**
 * Keys whose last write failed while reads still work (Safari private mode
 * with a zero quota, a full quota). Reads of these keys use `memoryStore`, so
 * the value this tab just set wins over a stale or missing persisted one.
 */
const memoryOnlyKeys = new Set<string>()

/** A link key that differs from the stored one, waiting for the editor to confirm. */
let pendingLinkToken: string | null = null

function readStored(key: string): string | null {
  if (!storageUnavailable && !memoryOnlyKeys.has(key)) {
    try {
      return globalThis.localStorage.getItem(key)
    } catch {
      storageUnavailable = true
    }
  }
  return memoryStore.get(key) ?? null
}

// Writes always try localStorage too, so a key can go back to persisted
// storage as soon as a write succeeds again.
function writeStored(key: string, value: string): void {
  memoryStore.set(key, value)
  try {
    globalThis.localStorage.setItem(key, value)
    memoryOnlyKeys.delete(key)
  } catch {
    memoryOnlyKeys.add(key)
    // Drop any older persisted value so it cannot come back on reload (for
    // example the key the editor just chose to replace).
    try {
      globalThis.localStorage.removeItem(key)
    } catch {
      // Blocked: nothing persisted to remove.
    }
  }
}

function removeStored(key: string): void {
  memoryStore.delete(key)
  memoryOnlyKeys.delete(key)
  try {
    globalThis.localStorage.removeItem(key)
  } catch {
    // Blocked: nothing persisted to remove.
  }
}

/** Test-only: forget the in-memory fallback and any pending link key. */
export function __resetTokenStoreForTests(): void {
  memoryStore.clear()
  memoryOnlyKeys.clear()
  storageUnavailable = false
  pendingLinkToken = null
}

function notifyWriteAccessChanged(): void {
  const canWrite = hasWriteAccess()
  for (const listener of writeAccessListeners) {
    listener(canWrite)
  }
}

function parseHashParams(hash: string): URLSearchParams {
  return new URLSearchParams(hash.replace(/^#/, ''))
}

/**
 * Reads the key from `#token=` (preferred) or a legacy `?token=` link.
 */
function readTokenFromUrl(): string | null {
  const hashParams = parseHashParams(window.location.hash)
  const fromHash = hashParams.get(TOKEN_PARAM)?.trim()
  if (fromHash) return fromHash

  const fromQuery = new URLSearchParams(window.location.search).get(TOKEN_PARAM)?.trim()
  return fromQuery || null
}

function adoptToken(token: string): void {
  pendingLinkToken = null
  writeStored(TOKEN_STORAGE_KEY, token)
  removeStored(TOKEN_REJECTED_STORAGE_KEY)
  notifyWriteAccessChanged()
}

/**
 * Reads the key from the URL once at startup. Call before React mounts so the
 * first write can include the header.
 *
 * The URL is stripped first, whatever happens next. The key is adopted only
 * when no key is stored or it equals the stored one. A different key is held
 * as pending until the editor confirms the swap (see `acceptPendingLinkToken`),
 * so a stray link cannot silently replace a working key.
 */
export function captureTokenFromUrl(): void {
  let urlToken: string | null = null
  try {
    urlToken = readTokenFromUrl()
  } finally {
    cleanTokenFromUrl()
  }
  if (!urlToken) return

  const storedToken = getAccessToken()
  if (storedToken === null || storedToken === urlToken) {
    adoptToken(urlToken)
    return
  }

  pendingLinkToken = urlToken
  notifyWriteAccessChanged()
}

/**
 * Whether a link with a different key is waiting for the editor to confirm.
 */
export function hasPendingLinkToken(): boolean {
  return pendingLinkToken !== null
}

/**
 * Replaces the stored key with the pending link key.
 */
export function acceptPendingLinkToken(): void {
  if (pendingLinkToken === null) return
  adoptToken(pendingLinkToken)
}

/**
 * Keeps the stored key and forgets the pending link key.
 */
export function dismissPendingLinkToken(): void {
  if (pendingLinkToken === null) return
  pendingLinkToken = null
  notifyWriteAccessChanged()
}

/**
 * Gets the stored write-access token.
 */
export function getAccessToken(): string | null {
  const storedToken = readStored(TOKEN_STORAGE_KEY)?.trim()
  return storedToken || null
}

/**
 * Whether the current session has a stored token for write operations.
 */
export function hasWriteAccess(): boolean {
  return getAccessToken() !== null
}

/**
 * Whether the last stored key was cleared because the API rejected it (401).
 * Cleared again when a new key is adopted.
 */
export function isAccessTokenRejected(): boolean {
  return readStored(TOKEN_REJECTED_STORAGE_KEY) === '1'
}

/**
 * Clears the stored key after a 401, but only when it is the key that was
 * sent. A newer key (opened in this tab or another one while the request was
 * in flight) is kept. Records that the key was rejected so the UI can explain.
 */
export function clearAccessTokenIfMatches(sentToken: string): void {
  if (getAccessToken() !== sentToken.trim()) return
  writeStored(TOKEN_REJECTED_STORAGE_KEY, '1')
  removeStored(TOKEN_STORAGE_KEY)
  notifyWriteAccessChanged()
}

/**
 * Subscribes to write-access changes: capture, clear, a pending link, or
 * another tab updating the stored key.
 */
export function subscribeWriteAccess(listener: WriteAccessListener): () => void {
  writeAccessListeners.add(listener)
  return () => {
    writeAccessListeners.delete(listener)
  }
}

function handleStorageEvent(event: StorageEvent): void {
  // key === null means another tab called localStorage.clear().
  if (
    event.key === null ||
    event.key === TOKEN_STORAGE_KEY ||
    event.key === TOKEN_REJECTED_STORAGE_KEY
  ) {
    // Another tab wrote storage, so it is the newer truth than this tab's
    // memory-only copy.
    if (event.key === null) memoryOnlyKeys.clear()
    else memoryOnlyKeys.delete(event.key)
    notifyWriteAccessChanged()
  }
}

function handleHashChange(): void {
  // Opening a `#token=` link in a tab already on the same page only changes
  // the fragment (no reload), so capture and strip it here too.
  if (parseHashParams(window.location.hash).has(TOKEN_PARAM)) {
    captureTokenFromUrl()
  }
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', handleStorageEvent)
  window.addEventListener('hashchange', handleHashChange)
}

/**
 * Removes `#token=` and `?token=` from the URL without reloading the page.
 * Leaves the history entry untouched when neither is present.
 */
function cleanTokenFromUrl(): void {
  const url = new URL(window.location.href)
  const hashParams = parseHashParams(url.hash)
  const hasHashToken = hashParams.has(TOKEN_PARAM)
  const hasQueryToken = url.searchParams.has(TOKEN_PARAM)
  if (!hasHashToken && !hasQueryToken) return

  url.searchParams.delete(TOKEN_PARAM)
  if (hasHashToken) {
    hashParams.delete(TOKEN_PARAM)
    const remainingHash = hashParams.toString()
    url.hash = remainingHash ? `#${remainingHash}` : ''
  }
  window.history.replaceState(window.history.state, '', url.toString())
}
