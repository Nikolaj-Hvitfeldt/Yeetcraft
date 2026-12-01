export type ApiErrorKind =
  | 'network'
  | 'timeout'
  | 'abort'
  | 'server'
  | 'auth'
  | 'forbidden'
  | 'not_found'
  | 'validation'
  | 'conflict'
  | 'unknown'

/**
 * Code for a 2xx write response that parsed as JSON but did not match the
 * response schema. The server applied the write; only the answer is unreadable.
 */
export const RESPONSE_SCHEMA_MISMATCH_CODE = 'response_schema_mismatch'

/** Stable code for a revision-protected write based on outdated data (ADR 002). */
export const STALE_REVISION_CODE = 'stale_revision'

/** Stable code for a correction based on an outdated event revision (ADR 001). */
export const STALE_EVENT_REVISION_CODE = 'stale_event_revision'

export class ApiError extends Error {
  readonly kind: ApiErrorKind
  readonly status?: number
  /** Stable machine code from the error body, when the server sent one. */
  readonly code?: string

  constructor(
    kind: ApiErrorKind,
    message: string,
    options?: { status?: number; code?: string; cause?: unknown },
  ) {
    super(message)
    this.name = 'ApiError'
    this.kind = kind
    this.status = options?.status
    this.code = options?.code
  }
}

function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError
}

export function getApiErrorKind(error: unknown): ApiErrorKind {
  if (isApiError(error)) return error.kind
  return classifyLegacyApiError(error)
}

/** Only a message that says the token itself is bad; "Unexpected token '<'" is not an auth error. */
const LEGACY_TOKEN_ERROR_PATTERN =
  /\b(invalid|expired|missing)\b.*\btoken\b|\btoken\b.*\b(invalid|expired|missing)\b/i

function classifyLegacyApiError(error: unknown): ApiErrorKind {
  if (!(error instanceof Error)) return 'unknown'

  // e.g. response.json() on an HTML page: the body is unreadable, not an auth problem.
  if (error instanceof SyntaxError) return 'validation'

  const message = error.message

  if (message.includes('Unauthorized') || LEGACY_TOKEN_ERROR_PATTERN.test(message)) {
    return 'auth'
  }

  if (message.includes('403') || message.toLowerCase().includes('forbidden')) {
    return 'forbidden'
  }

  if (message.includes('404') || message.toLowerCase().includes('not found')) {
    return 'not_found'
  }

  if (message.includes('timed out') || message.includes('waking up')) {
    return 'timeout'
  }

  if (message.includes('Failed to fetch') || message.includes('NetworkError')) {
    return 'network'
  }

  if (message.includes('Invalid response')) {
    return 'validation'
  }

  if (/API error: 5\d{2}/.test(message) || message.includes('500')) {
    return 'server'
  }

  if (message.includes('Missing player') || message.includes('Missing season')) {
    return 'validation'
  }

  return 'unknown'
}

export const STALE_REVISION_MESSAGE =
  'These stats changed on the server after you edited them. Re-apply your edit on the latest stats or discard it.'

/**
 * True only for a 409 carrying the stable `stale_revision` code: "your edit
 * was based on an outdated revision". Any other 409 (another code, or a
 * code-less body from a proxy) is a plain non-retryable conflict, so it can't
 * trap a write in a re-apply loop that can never succeed.
 */
export function isStaleRevisionError(error: unknown): boolean {
  return isApiError(error) && error.kind === 'conflict' && error.code === STALE_REVISION_CODE
}

/**
 * True only for a 409 carrying `stale_event_revision`: the death event was
 * reclassified after the editor loaded it. Same rules as stale_revision: the
 * outbox parks the write in `conflict` and never resends it blindly.
 */
export function isStaleEventRevisionError(error: unknown): boolean {
  return isApiError(error) && error.kind === 'conflict' && error.code === STALE_EVENT_REVISION_CODE
}

/** Either revision conflict: the write was based on data the server has since changed. */
export function isRevisionConflictError(error: unknown): boolean {
  return isStaleRevisionError(error) || isStaleEventRevisionError(error)
}

export const STALE_EVENT_REVISION_MESSAGE =
  'This death was reclassified on the server after you changed it. Re-apply your change on the latest version or discard it.'

/**
 * True when a write reached the server and was applied (2xx), but its response
 * failed validation (schema drift). Resending it would replay or conflict with
 * its own success, so callers settle it as applied and refetch instead.
 */
export function isAppliedWriteWithUnreadableResponse(error: unknown): boolean {
  return (
    isApiError(error) &&
    error.kind === 'validation' &&
    error.code === RESPONSE_SCHEMA_MISMATCH_CODE &&
    error.status !== undefined &&
    error.status >= 200 &&
    error.status < 300
  )
}

export function isNotFoundApiError(error: unknown): boolean {
  return getApiErrorKind(error) === 'not_found'
}

/**
 * Editor copy for stable error codes the server returns on review and
 * correction routes. Checked before the generic kind-based message, so a 422
 * or 409 with a known code explains itself instead of "unexpected data".
 */
const STABLE_CODE_MESSAGES: Record<string, string> = {
  character_guid_conflict: 'That character is already linked to a different in-game character.',
  guid_already_assigned:
    'This in-game character is already linked to another character. Use Re-check instead.',
  dungeon_map_conflict: 'That dungeon is already linked to a different challenge map.',
  map_id_already_assigned:
    'This challenge map is already linked to another dungeon. Use Re-check instead.',
  negative_aggregate: 'This change would make a displayed total negative. Nothing was changed.',
  event_id_conflict: 'A held death conflicts with a stored one. Nothing was changed.',
  transition_not_allowed: 'The death already has that category. Discard this change.',
  correction_idempotency_conflict:
    'This change was already used for a different correction. Discard it and choose again.',
}

/** Shown when the API rejects the editor key (401), as a toast or on the page. */
export const INVALID_EDITOR_LINK_MESSAGE = 'This editor link is no longer valid. Ask for a new one.'

export function getUserFacingErrorMessage(error: unknown): string {
  const codeMessage = isApiError(error) && error.code ? STABLE_CODE_MESSAGES[error.code] : undefined
  if (codeMessage) return codeMessage

  switch (getApiErrorKind(error)) {
    case 'auth':
      return INVALID_EDITOR_LINK_MESSAGE
    case 'forbidden':
      return 'You do not have permission to view this data.'
    case 'not_found':
      return 'We could not find what you were looking for.'
    case 'network':
      return 'We could not reach the server. Check your connection and try again.'
    case 'timeout':
      return 'The server is still waking up. Try again in a moment.'
    case 'server':
      return 'The server had trouble loading data. Try again in a moment.'
    case 'validation':
      return 'The server returned unexpected data. Try refreshing the page.'
    case 'conflict':
      if (isStaleRevisionError(error)) return STALE_REVISION_MESSAGE
      if (isStaleEventRevisionError(error)) return STALE_EVENT_REVISION_MESSAGE
      return 'The server rejected this change because it conflicts with newer data.'
    case 'abort':
      return 'The request was cancelled.'
    case 'unknown':
    default:
      return 'Something went wrong. Please try again.'
  }
}

export function isRetryableError(error: unknown): boolean {
  const kind = getApiErrorKind(error)
  return (
    kind === 'network' ||
    kind === 'timeout' ||
    kind === 'server' ||
    (kind === 'unknown' && !(error instanceof ApiError && error.status === 400))
  )
}
