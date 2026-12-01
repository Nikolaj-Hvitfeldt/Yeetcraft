import { z } from 'zod'
import { ApiError } from '../utils/api-error'
import { clearAccessTokenIfMatches } from '../utils/token'

export function toHttpApiError(status: number, message: string, code?: string): ApiError {
  if (status === 409) {
    return new ApiError('conflict', message, { status, code })
  }

  if (status === 401) {
    return new ApiError('auth', message, { status })
  }

  if (status === 403) {
    return new ApiError('forbidden', message, { status })
  }

  if (status === 404) {
    return new ApiError('not_found', message, { status })
  }

  if (status >= 500) {
    return new ApiError('server', message, { status })
  }

  // 400 and 422: the request itself is wrong (422 carries a stable semantic
  // code, e.g. transition_not_allowed). Resending the same body cannot help.
  if (status === 400 || status === 422) {
    return new ApiError('validation', message, { status, code })
  }

  return new ApiError('unknown', message, { status })
}

export async function throwForFailedResponse(
  response: Response,
  token: string | null,
): Promise<never> {
  if (response.status === 401) {
    // Clear only the key that was rejected: a newer key stored while this
    // request was in flight must survive the old request's 401.
    if (token) {
      clearAccessTokenIfMatches(token)
    }
    const error = await response.json().catch(() => ({ message: 'Unauthorized' }))
    throw toHttpApiError(
      401,
      error.message || 'Unauthorized. Please use the shared link with a valid token.',
    )
  }

  const errorText = await response.text().catch(() => response.statusText)
  throw toHttpApiError(
    response.status,
    `API error: ${response.status} ${errorText}`,
    extractErrorCode(errorText),
  )
}

const STABLE_CODE_PATTERN = /^[a-z][a-z0-9_]*$/

function asStableCode(value: unknown): string | undefined {
  return typeof value === 'string' && STABLE_CODE_PATTERN.test(value) ? value : undefined
}

/**
 * Reads a stable machine code from an error body. Accepts `{ error: "code" }`
 * (existing Go `WriteError` helper), `{ code: "code" }`, and the companion
 * envelope `{ error: { code: "code" } }`. Human text such as
 * `"Bad Request"` is not a stable code and is ignored.
 */
export function extractErrorCode(bodyText: string): string | undefined {
  let body: unknown
  try {
    body = JSON.parse(bodyText)
  } catch {
    return undefined
  }

  if (!body || typeof body !== 'object') return undefined
  const record = body as Record<string, unknown>

  const nested =
    record.error && typeof record.error === 'object'
      ? asStableCode((record.error as Record<string, unknown>).code)
      : undefined

  return nested ?? asStableCode(record.code) ?? asStableCode(record.error)
}

export function parseApiResponse<T>(json: unknown, schema: z.ZodType<T>, endpoint: string): T {
  try {
    return schema.parse(json)
  } catch (error) {
    if (error instanceof z.ZodError) {
      throw new ApiError('validation', `Invalid response from ${endpoint}: ${error.message}`)
    }
    throw error
  }
}
