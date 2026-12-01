import { describe, expect, it } from 'vitest'
import type { PublicCause } from '../api/types'
import {
  buildActivityPath,
  buildReviewPath,
  describePublicCause,
  describePublicCauseText,
  describePublicEncounter,
  isUuid,
  pluralize,
  publicSpellLink,
  readReviewFilters,
} from './activity'

const season = { name: 'E2E Test Season' }
const RUN_ID = '88888888-8888-4888-8888-888888888888'

function cause(overrides: Partial<PublicCause>): PublicCause {
  return {
    sourceType: 'spell',
    spellId: null,
    spellName: null,
    creatureId: null,
    creatureName: null,
    environmentalType: null,
    ...overrides,
  }
}

describe('activity paths', () => {
  it('builds season-scoped view paths with slug filters', () => {
    expect(buildActivityPath(season, 'deaths')).toBe('/e2e-test-season/deaths')
    expect(
      buildActivityPath(season, 'runs', {
        player: { displayName: 'Seb' },
        dungeon: { name: 'Test Dungeon Alpha' },
      }),
    ).toBe('/e2e-test-season/runs?player=seb&dungeon=test-dungeon-alpha')
  })

  it('keeps the run filter on the deaths view only', () => {
    expect(buildActivityPath(season, 'deaths', { runId: RUN_ID })).toBe(
      `/e2e-test-season/deaths?run=${RUN_ID}`,
    )
    expect(buildActivityPath(season, 'runs', { runId: RUN_ID })).toBe('/e2e-test-season/runs')
  })

  it('builds editor review links and reads them back', () => {
    const path = buildReviewPath({ seasonId: RUN_ID, playerId: RUN_ID })
    expect(path).toBe(`/review?seasonId=${RUN_ID}&playerId=${RUN_ID}`)
    expect(buildReviewPath({})).toBe('/review')

    const params = new URLSearchParams(path.split('?')[1])
    expect(readReviewFilters(params)).toEqual({ seasonId: RUN_ID, playerId: RUN_ID })
  })

  it('drops review filters that are not UUIDs, and a dungeon without a season', () => {
    expect(readReviewFilters(new URLSearchParams('seasonId=x&playerId=<script>'))).toEqual({})
    expect(readReviewFilters(new URLSearchParams(`dungeonId=${RUN_ID}`))).toEqual({})
    expect(readReviewFilters(new URLSearchParams(`seasonId=${RUN_ID.toUpperCase()}`))).toEqual({
      seasonId: RUN_ID,
    })
  })

  it('recognizes UUIDs only', () => {
    expect(isUuid(RUN_ID)).toBe(true)
    expect(isUuid('not-a-uuid')).toBe(false)
    expect(isUuid(null)).toBe(false)
  })
})

describe('describePublicCause', () => {
  it('uses catalog names for ability and source', () => {
    const described = describePublicCause(
      cause({ spellId: 1234, spellName: 'Test Searing Bolt', creatureId: 5, creatureName: 'Imp' }),
    )
    expect(described).toEqual({ ability: 'Test Searing Bolt', source: 'Imp' })
    expect(describePublicCauseText(cause({ spellId: 1234, spellName: 'Bolt' }))).toBe('Bolt')
  })

  it('falls back to ids when a name is not in the catalog', () => {
    expect(describePublicCause(cause({ spellId: 4321, creatureId: 77 }))).toEqual({
      ability: 'Spell 4321',
      source: 'NPC 77',
    })
  })

  it('describes melee and environmental deaths', () => {
    expect(
      describePublicCauseText(
        cause({ sourceType: 'melee', creatureId: 165251, creatureName: 'Test Gargoyle' }),
      ),
    ).toBe('Melee from Test Gargoyle')
    expect(
      describePublicCause(cause({ sourceType: 'environmental', environmentalType: 'FALLING' })),
    ).toEqual({ ability: 'Falling', source: null })
  })

  it('handles a missing cause', () => {
    expect(describePublicCause(null)).toBeNull()
    expect(describePublicCauseText(null)).toBe('Cause unknown')
    expect(publicSpellLink(null)).toBeNull()
    expect(publicSpellLink(cause({ spellId: 12 }))).toBe('https://www.wowhead.com/spell=12')
  })
})

describe('describePublicEncounter', () => {
  it('separates trash, named, and uncatalogued bosses', () => {
    expect(describePublicEncounter(null)).toBe('Trash')
    expect(describePublicEncounter({ id: 90011, name: 'Test Boss Alpha One' })).toBe(
      'Test Boss Alpha One',
    )
    expect(describePublicEncounter({ id: 2093, name: null })).toBe('Unnamed boss')
  })

  it('pluralizes counts', () => {
    expect(pluralize(1, 'death')).toBe('1 death')
    expect(pluralize(0, 'yeet')).toBe('0 yeets')
  })
})
