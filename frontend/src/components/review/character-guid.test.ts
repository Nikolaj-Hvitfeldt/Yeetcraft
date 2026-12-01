import { describe, expect, it } from 'vitest'
import { maskCharacterGuid } from './character-guid'

describe('maskCharacterGuid', () => {
  it.each([
    ['Player-9999-0000FFFF', 'Player-9999-…FFFF'],
    ['Player-1234-0A1B2C3D', 'Player-1234-…2C3D'],
    ['Player-1-ABC', 'Player-1-…'],
    ['not-a-guid-value', '…alue'],
    ['abc', '…'],
  ])('masks %s as %s', (guid, masked) => {
    expect(maskCharacterGuid(guid)).toBe(masked)
  })

  it('never returns the full per-character id', () => {
    expect(maskCharacterGuid('Player-9999-0000FFFF')).not.toContain('0000FFFF')
  })
})
