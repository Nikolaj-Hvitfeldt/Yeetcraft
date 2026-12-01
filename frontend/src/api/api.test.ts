import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchPlayerRoster, fetchSeasons, fetchSetStatsBatch } from './api'
import {
  ApiError,
  getUserFacingErrorMessage,
  isAppliedWriteWithUnreadableResponse,
  isRetryableError,
  isStaleRevisionError,
  STALE_REVISION_MESSAGE,
} from '../utils/api-error'

vi.mock('../lib/fetch-with-timeout', () => ({
  fetchWithTimeout: vi.fn(),
}))

vi.mock('../utils/token', () => ({
  getAccessToken: vi.fn(() => 'stored-token'),
}))

import { fetchWithTimeout } from '../lib/fetch-with-timeout'

describe('api request auth headers', () => {
  beforeEach(() => {
    vi.mocked(fetchWithTimeout).mockReset()
    vi.mocked(fetchWithTimeout).mockResolvedValue(
      new Response(JSON.stringify({ seasons: [] }), { status: 200 }),
    )
  })

  it('does not send X-API-Key on public GET requests', async () => {
    await fetchSeasons()

    const [, options] = vi.mocked(fetchWithTimeout).mock.calls[0] ?? []
    const headers = options?.headers as Record<string, string> | undefined

    expect(headers?.['X-API-Key']).toBeUndefined()
  })

  it('fetches the public player roster without write-auth headers', async () => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response(JSON.stringify({ players: [] }), { status: 200 }),
    )

    await fetchPlayerRoster()

    const [endpoint, options] = vi.mocked(fetchWithTimeout).mock.calls[0] ?? []
    const headers = options?.headers as Record<string, string> | undefined

    expect(endpoint).toContain('/api/players')
    expect(headers?.['X-API-Key']).toBeUndefined()
  })
})

describe('PATCH /api/stats/batch revision handling', () => {
  const request = {
    playerId: 'p1',
    seasonId: 's1',
    stats: [
      { dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 4 },
      { dungeonId: 'd2', deaths: 2, yeets: 0 },
    ],
  }

  beforeEach(() => {
    vi.mocked(fetchWithTimeout).mockReset()
  })

  it('sends expectedRevision per row with the write key', async () => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          stats: [
            {
              playerId: 'p1',
              seasonId: 's1',
              dungeonId: 'd1',
              deaths: 3,
              yeets: 1,
              totalMistakes: 4,
              revision: 5,
            },
          ],
        }),
        { status: 200 },
      ),
    )

    const rows = await fetchSetStatsBatch(request)

    const [endpoint, options] = vi.mocked(fetchWithTimeout).mock.calls[0] ?? []
    const headers = options?.headers as Record<string, string> | undefined
    expect(endpoint).toContain('/api/stats/batch')
    expect(options?.method).toBe('PATCH')
    expect(headers?.['X-API-Key']).toBe('stored-token')
    expect(JSON.parse(String(options?.body))).toEqual({
      playerId: 'p1',
      seasonId: 's1',
      stats: [
        { dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 4 },
        { dungeonId: 'd2', deaths: 2, yeets: 0 },
      ],
    })
    expect(rows[0]?.revision).toBe(5)
  })

  it.each([
    ['error string (Go WriteError)', { error: 'stale_revision', message: 'Stale.' }],
    ['top-level code', { code: 'stale_revision', message: 'Stale.' }],
    ['companion envelope', { error: { code: 'stale_revision', message: 'Stale.' } }],
    [
      'backend StaleRevisionResponse (handler/stats.go)',
      {
        error: 'stale_revision',
        message: 'One or more stats were changed on the server since they were loaded.',
        conflicts: [{ dungeonId: 'd1', expectedRevision: 4, currentRevision: 5 }],
      },
    ],
  ])('maps a 409 with %s to a non-retryable stale revision error', async (_label, body) => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response(JSON.stringify(body), { status: 409 }),
    )

    const error = await fetchSetStatsBatch(request).catch((caught: unknown) => caught)

    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).kind).toBe('conflict')
    expect((error as ApiError).code).toBe('stale_revision')
    expect(isStaleRevisionError(error)).toBe(true)
    expect(isRetryableError(error)).toBe(false)
  })

  it.each([
    ['human-text error', JSON.stringify({ error: 'Conflict', message: 'Conflict.' })],
    ['non-JSON proxy body', '<html>409 Conflict</html>'],
  ])('does not treat a code-less 409 (%s) as stale', async (_label, body) => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(new Response(body, { status: 409 }))

    const error = await fetchSetStatsBatch(request).catch((caught: unknown) => caught)

    expect((error as ApiError).kind).toBe('conflict')
    expect((error as ApiError).code).toBeUndefined()
    expect(isStaleRevisionError(error)).toBe(false)
    expect(isRetryableError(error)).toBe(false)
    expect(getUserFacingErrorMessage(error)).not.toBe(STALE_REVISION_MESSAGE)
  })

  it('does not treat a 409 with another code as stale', async () => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response(JSON.stringify({ error: 'batch_conflict', message: 'Other.' }), { status: 409 }),
    )

    const error = await fetchSetStatsBatch(request).catch((caught: unknown) => caught)

    expect((error as ApiError).kind).toBe('conflict')
    expect(isStaleRevisionError(error)).toBe(false)
    expect(isRetryableError(error)).toBe(false)
  })
})

describe('unreadable 2xx responses', () => {
  const request = {
    playerId: 'p1',
    seasonId: 's1',
    stats: [{ dungeonId: 'd1', deaths: 3, yeets: 1, expectedRevision: 4 }],
  }

  beforeEach(() => {
    vi.mocked(fetchWithTimeout).mockReset()
  })

  it('reports a non-JSON body as unreadable data, not an expired link', async () => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response('<!doctype html><html></html>', {
        status: 200,
        headers: { 'Content-Type': 'text/html' },
      }),
    )

    const error = await fetchSeasons().catch((caught: unknown) => caught)

    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).kind).toBe('validation')
    expect((error as ApiError).message).toContain('Invalid JSON from /api/seasons')
    expect(getUserFacingErrorMessage(error)).not.toContain('access link')
    expect(isAppliedWriteWithUnreadableResponse(error)).toBe(false)
  })

  it('does not count a non-JSON write response as applied', async () => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response('<!doctype html>', { status: 200 }),
    )

    const error = await fetchSetStatsBatch(request).catch((caught: unknown) => caught)

    expect((error as ApiError).kind).toBe('validation')
    expect(isAppliedWriteWithUnreadableResponse(error)).toBe(false)
  })

  it('marks a 2xx write whose JSON fails the schema as applied', async () => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response(JSON.stringify({ stats: [{ playerId: 42 }] }), { status: 200 }),
    )

    const error = await fetchSetStatsBatch(request).catch((caught: unknown) => caught)

    expect((error as ApiError).kind).toBe('validation')
    expect((error as ApiError).status).toBe(200)
    expect(isAppliedWriteWithUnreadableResponse(error)).toBe(true)
  })

  it('does not mark a public read schema mismatch as an applied write', async () => {
    vi.mocked(fetchWithTimeout).mockResolvedValueOnce(
      new Response(JSON.stringify({ seasons: 'nope' }), { status: 200 }),
    )

    const error = await fetchSeasons().catch((caught: unknown) => caught)

    expect((error as ApiError).kind).toBe('validation')
    expect(isAppliedWriteWithUnreadableResponse(error)).toBe(false)
  })
})
