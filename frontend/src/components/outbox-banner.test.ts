import { describe, expect, it } from 'vitest'
import type {
  CorrectDeathEventWrite,
  PendingWrite,
  SetPlayerStatsWrite,
} from '../lib/write-outbox/types'
import { getOutboxConflictMessage, isReviewPathname } from './outbox-banner'

const base = {
  createdAt: '2026-01-01T00:00:00.000Z',
  updatedAt: '2026-01-01T00:00:00.000Z',
  attempts: 1,
  status: 'conflict' as const,
  authScope: null,
}

const statsConflict: SetPlayerStatsWrite = {
  ...base,
  id: 'stats-1',
  type: 'set-player-stats',
  dedupeKey: 'set-player-stats:p1:s1',
  payload: { playerId: 'p1', seasonId: 's1', stats: [] },
}

const reviewConflict: CorrectDeathEventWrite = {
  ...base,
  id: 'review-1',
  type: 'correct-death-event',
  dedupeKey: 'correct-death-event:e1',
  payload: {
    eventId: 'e1',
    idempotencyKey: 'k1',
    actor: 'website-editor',
    expectedEventRevision: 1,
    toCategory: 'yeet',
  },
  context: {
    baseCategory: 'death',
    playerId: 'p1',
    seasonId: 's1',
    dungeonId: 'd1',
    label: 'Player · Dungeon',
  },
}

describe('getOutboxConflictMessage', () => {
  it('returns null without conflicts', () => {
    expect(getOutboxConflictMessage([])).toBeNull()
  })

  it('points to the profile for a stats conflict', () => {
    expect(getOutboxConflictMessage([statsConflict])).toMatch(/player’s profile/)
    expect(getOutboxConflictMessage([statsConflict])).not.toMatch(/Review page/)
  })

  it('points to the Review page for a reclassification conflict', () => {
    expect(getOutboxConflictMessage([reviewConflict])).toMatch(/Review page/)
    expect(getOutboxConflictMessage([reviewConflict])).not.toMatch(/profile/)
  })

  it('names both pages when both kinds are queued', () => {
    const message = getOutboxConflictMessage([statsConflict, reviewConflict] as PendingWrite[])
    expect(message).toMatch(/player’s profile/)
    expect(message).toMatch(/Review page/)
  })
})

describe('isReviewPathname', () => {
  it.each(['/review', '/review/', '/Review'])('matches %s', (pathname) => {
    expect(isReviewPathname(pathname)).toBe(true)
  })

  it.each(['/', '/season-1', '/review/extra', '/reviews', '/season-1/review'])(
    'does not match %s',
    (pathname) => {
      expect(isReviewPathname(pathname)).toBe(false)
    },
  )
})
