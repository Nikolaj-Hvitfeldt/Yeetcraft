import { describe, expect, it } from 'vitest'
import {
  ApiError,
  getApiErrorKind,
  getUserFacingErrorMessage,
  isAppliedWriteWithUnreadableResponse,
  isNotFoundApiError,
  isRetryableError,
  RESPONSE_SCHEMA_MISMATCH_CODE,
} from './api-error'

describe('ApiError classification', () => {
  it('preserves typed ApiError kinds', () => {
    expect(getApiErrorKind(new ApiError('timeout', 'Request timed out'))).toBe('timeout')
    expect(getApiErrorKind(new ApiError('auth', 'Unauthorized', { status: 401 }))).toBe('auth')
    expect(getApiErrorKind(new ApiError('forbidden', 'Forbidden', { status: 403 }))).toBe(
      'forbidden',
    )
    expect(getApiErrorKind(new ApiError('not_found', 'Not found', { status: 404 }))).toBe(
      'not_found',
    )
    expect(getApiErrorKind(new ApiError('server', 'Server error', { status: 500 }))).toBe('server')
    expect(getApiErrorKind(new ApiError('network', 'Failed to reach the server'))).toBe('network')
  })

  it('classifies legacy string errors', () => {
    expect(getApiErrorKind(new Error('Failed to fetch'))).toBe('network')
    expect(getApiErrorKind(new Error('API error: 500 Internal Server Error'))).toBe('server')
    expect(getApiErrorKind(new Error('Unauthorized'))).toBe('auth')
  })

  it('maps not found helpers', () => {
    expect(isNotFoundApiError(new ApiError('not_found', 'missing'))).toBe(true)
    expect(isNotFoundApiError(new Error('API error: 404'))).toBe(true)
  })
})

describe('getUserFacingErrorMessage', () => {
  it('maps auth errors', () => {
    expect(getUserFacingErrorMessage(new ApiError('auth', 'Unauthorized'))).toBe(
      'This editor link is no longer valid. Ask for a new one.',
    )
  })

  it('maps forbidden errors', () => {
    expect(getUserFacingErrorMessage(new ApiError('forbidden', 'Forbidden'))).toContain(
      'permission',
    )
  })

  it('maps server errors', () => {
    expect(getUserFacingErrorMessage(new ApiError('server', 'API error: 500'))).toContain(
      'server had trouble',
    )
  })

  it('maps network errors', () => {
    expect(
      getUserFacingErrorMessage(new ApiError('network', 'Failed to reach the server')),
    ).toContain('connection')
  })

  it('maps timeout errors', () => {
    expect(getUserFacingErrorMessage(new ApiError('timeout', 'Request timed out'))).toContain(
      'waking up',
    )
  })
})

describe('isRetryableError', () => {
  it('returns false for auth, forbidden, not found, validation, and abort errors', () => {
    expect(isRetryableError(new ApiError('auth', 'Unauthorized'))).toBe(false)
    expect(isRetryableError(new ApiError('forbidden', 'Forbidden'))).toBe(false)
    expect(isRetryableError(new ApiError('not_found', 'Not found'))).toBe(false)
    expect(isRetryableError(new ApiError('validation', 'Bad request'))).toBe(false)
    expect(isRetryableError(new ApiError('abort', 'Aborted'))).toBe(false)
  })

  it('returns true for network, timeout, and server errors', () => {
    expect(isRetryableError(new ApiError('network', 'Failed to reach the server'))).toBe(true)
    expect(isRetryableError(new ApiError('timeout', 'Request timed out'))).toBe(true)
    expect(isRetryableError(new ApiError('server', 'API error: 500'))).toBe(true)
  })
})

describe('stable error codes', () => {
  it('explains a 422 transition_not_allowed instead of "unexpected data"', () => {
    const error = new ApiError('validation', 'API error: 422', {
      status: 422,
      code: 'transition_not_allowed',
    })
    expect(getUserFacingErrorMessage(error)).toBe(
      'The death already has that category. Discard this change.',
    )
    expect(isRetryableError(error)).toBe(false)
  })

  it('explains review resolution refusals', () => {
    const error = new ApiError('conflict', 'API error: 409', {
      status: 409,
      code: 'guid_already_assigned',
    })
    expect(getUserFacingErrorMessage(error)).toMatch(/Use Re-check instead/)
  })

  it('falls back to the kind message for unknown codes', () => {
    const error = new ApiError('validation', 'API error: 422', { status: 422, code: 'whatever' })
    expect(getUserFacingErrorMessage(error)).toMatch(/unexpected data/)
  })
})

describe('legacy error classification (non-ApiError)', () => {
  it('treats a JSON parse error as unreadable data, not auth', () => {
    const parseError = new SyntaxError(`Unexpected token '<', "<!doctype "... is not valid JSON`)
    expect(getApiErrorKind(parseError)).toBe('validation')
    expect(getApiErrorKind(new Error("Unexpected token '<' in JSON at position 0"))).not.toBe(
      'auth',
    )
    expect(isRetryableError(parseError)).toBe(false)
  })

  it('still treats messages about a bad token as auth', () => {
    expect(getApiErrorKind(new Error('Invalid token'))).toBe('auth')
    expect(getApiErrorKind(new Error('token expired'))).toBe('auth')
  })
})

describe('isAppliedWriteWithUnreadableResponse', () => {
  it('is true only for a 2xx response schema mismatch', () => {
    expect(
      isAppliedWriteWithUnreadableResponse(
        new ApiError('validation', 'Invalid response', {
          status: 200,
          code: RESPONSE_SCHEMA_MISMATCH_CODE,
        }),
      ),
    ).toBe(true)
    expect(
      isAppliedWriteWithUnreadableResponse(new ApiError('validation', 'Invalid response')),
    ).toBe(false)
    expect(
      isAppliedWriteWithUnreadableResponse(
        new ApiError('validation', 'Invalid JSON from /api/stats/batch', { status: 200 }),
      ),
    ).toBe(false)
    expect(
      isAppliedWriteWithUnreadableResponse(
        new ApiError('validation', 'Bad request', {
          status: 400,
          code: RESPONSE_SCHEMA_MISMATCH_CODE,
        }),
      ),
    ).toBe(false)
  })
})
