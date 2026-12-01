import { getAccessToken } from '../../utils/token'

/**
 * Outbox entries store a fingerprint of the write key, never the key itself:
 * the sync only needs to know whether a write was queued under the key in use
 * now. The prefix tells a fingerprint apart from a raw key stored by older
 * builds, which `isAuthScopeFingerprint` lets the store migrate on load.
 */
const AUTH_SCOPE_PREFIX = 'sha256:'

export function isAuthScopeFingerprint(authScope: string): boolean {
  return authScope.startsWith(AUTH_SCOPE_PREFIX)
}

let lastFingerprint: { token: string; fingerprint: Promise<string> } | null = null

async function computeFingerprint(token: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(token))
  const hex = Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0'))
  return `${AUTH_SCOPE_PREFIX}${hex.join('')}`
}

/** Memoized for the last key: the sync asks for it on every loop. */
export function fingerprintAccessToken(token: string): Promise<string> {
  if (lastFingerprint?.token !== token) {
    const fingerprint = computeFingerprint(token)
    lastFingerprint = { token, fingerprint }
    fingerprint.catch(() => {
      if (lastFingerprint?.fingerprint === fingerprint) lastFingerprint = null
    })
  }
  return lastFingerprint.fingerprint
}

/** Fingerprint of the stored write key, or null without write access. */
export async function getCurrentAuthScope(): Promise<string | null> {
  const token = getAccessToken()
  return token ? fingerprintAccessToken(token) : null
}
