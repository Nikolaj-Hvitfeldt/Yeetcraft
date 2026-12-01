import { describe, expect, it } from 'vitest'
import type { SeasonSummary } from '../api/types'
import { findSelectedSeason, formatSeasonLabel } from './season'
import { toSlug } from './slug'

const seasonOneId = '11111111-1111-4111-8111-111111111111'
const seasonTwoId = '22222222-2222-4222-8222-222222222222'

const seasons: SeasonSummary[] = [
  { id: seasonOneId, name: 'Midnight Season 1', expansion: 'Midnight', isCurrent: false },
  { id: seasonTwoId, name: 'Midnight Season 2', expansion: 'Midnight', isCurrent: true },
]

describe('formatSeasonLabel', () => {
  it('combines expansion and season name', () => {
    expect(formatSeasonLabel(seasons[0])).toBe('Midnight Midnight Season 1')
  })

  it('returns fallback when season is missing', () => {
    expect(formatSeasonLabel(undefined)).toBe('Unknown season')
    expect(formatSeasonLabel(undefined, 'Select season')).toBe('Select season')
  })
})

describe('findSelectedSeason', () => {
  it('returns requested season when valid slug', () => {
    expect(findSelectedSeason(seasons, toSlug('Midnight Season 1'))?.id).toBe(seasonOneId)
  })

  it('falls back to current season', () => {
    expect(findSelectedSeason(seasons, null)?.id).toBe(seasonTwoId)
    expect(findSelectedSeason(seasons, undefined)?.id).toBe(seasonTwoId)
    expect(findSelectedSeason(seasons, '')?.id).toBe(seasonTwoId)
  })

  it('falls back to the first season when none is current', () => {
    const noCurrent = seasons.map((season) => ({ ...season, isCurrent: false }))
    expect(findSelectedSeason(noCurrent, null)?.id).toBe(seasonOneId)
  })

  it('returns undefined before seasons list is loaded', () => {
    expect(findSelectedSeason([], toSlug('Midnight Season 1'))).toBeUndefined()
    expect(findSelectedSeason([], null)).toBeUndefined()
  })

  it('ignores invalid requested season slugs once seasons are loaded', () => {
    expect(findSelectedSeason(seasons, 'missing')?.id).toBe(seasonTwoId)
    expect(findSelectedSeason(seasons, 'not-a-real-season')?.id).toBe(seasonTwoId)
  })
})
