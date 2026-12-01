import { describe, expect, it } from 'vitest'
import {
  describeCause,
  describeReprocess,
  describeReviewErrorCode,
  displayedCategory,
  spellLink,
  summarizeReprocess,
} from './review-format'

describe('review formatting', () => {
  it('describes the rank-1 cause from ids only', () => {
    expect(
      describeCause({
        sourceType: 'spell',
        spellId: 1234,
        creatureId: 5,
        environmentalType: null,
        amount: 120000,
        overkill: 5000,
        confidence: 'high',
      }),
    ).toBe('Spell: spell 1234, 120,000 damage (5,000 overkill)')
    expect(
      describeCause({
        sourceType: 'environmental',
        spellId: null,
        creatureId: null,
        environmentalType: 'FALLING',
        amount: 10,
        overkill: 0,
        confidence: 'low',
      }),
    ).toBe('Environment: falling, 10 damage')
    expect(describeCause(null)).toBe('Cause unknown')
  })

  it('links spells to Wowhead and nothing else', () => {
    expect(
      spellLink({
        sourceType: 'melee',
        spellId: null,
        creatureId: 1,
        environmentalType: null,
        amount: 1,
        overkill: 0,
        confidence: 'high',
      }),
    ).toBeNull()
    expect(
      spellLink({
        sourceType: 'spell',
        spellId: 42,
        creatureId: null,
        environmentalType: null,
        amount: 1,
        overkill: 0,
        confidence: 'high',
      }),
    ).toBe('https://www.wowhead.com/spell=42')
  })

  it('shows queued changes optimistically except in conflict', () => {
    const event = { category: 'death' as const }
    const payload = {
      eventId: 'e',
      idempotencyKey: 'k',
      actor: 'a',
      expectedEventRevision: 1,
      toCategory: 'yeet' as const,
    }
    expect(displayedCategory(event, undefined)).toBe('death')
    expect(displayedCategory(event, { status: 'pending', payload })).toBe('yeet')
    expect(displayedCategory(event, { status: 'failed', payload })).toBe('yeet')
    expect(displayedCategory(event, { status: 'conflict', payload })).toBe('death')
  })

  it('summarizes re-check outcomes', () => {
    const summary = summarizeReprocess({
      results: [
        { reviewItemId: '1', outcome: 'accepted', code: 'accepted', serverEventId: 'e1' },
        { reviewItemId: '2', outcome: 'duplicate', code: 'duplicate', serverEventId: 'e2' },
        { reviewItemId: '3', outcome: 'needs_review', code: 'season_needs_review' },
      ],
    })
    expect(summary).toEqual({ accepted: 2, stillHeld: 1, failed: 0 })
    expect(describeReprocess(summary)).toBe('2 accepted, 1 still held.')
    expect(describeReprocess({ accepted: 0, stillHeld: 0, failed: 0 })).toBe(
      'Nothing was waiting for this fix.',
    )
  })

  it('maps stable resolution codes to editor copy', () => {
    expect(describeReviewErrorCode('guid_already_assigned')).toMatch(/Re-check/)
    expect(describeReviewErrorCode('unknown_code')).toBeNull()
    expect(describeReviewErrorCode(undefined)).toBeNull()
  })
})
