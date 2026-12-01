import { cleanup, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it } from 'vitest'
import type { NemesisBoss } from '../../api/types'
import { NemesisBossCard } from './NemesisBossCard'

afterEach(() => {
  cleanup()
})

const nemesisBoss: NemesisBoss = {
  encounter: { id: 90011, name: 'Test Boss Alpha One' },
  dungeon: { id: 'd-alpha', name: 'Test Dungeon Alpha', shortName: 'Alpha' },
  deaths: 2,
  yeets: 1,
  totalMistakes: 3,
  bossMistakes: 4,
  sharePercent: 75,
  lastDiedAt: '2025-03-01T20:10:00Z',
}

describe('NemesisBossCard', () => {
  it('names the boss, its dungeon, and the share of boss deaths', () => {
    render(
      <MemoryRouter>
        <NemesisBossCard
          nemesisBoss={nemesisBoss}
          deathsPath="/e2e-test-season/deaths?player=seb&dungeon=test-dungeon-alpha"
        />
      </MemoryRouter>,
    )

    const card = screen.getByRole('article', { name: 'Test Boss Alpha One' })
    expect(card).toHaveTextContent('Nemesis Boss')
    expect(card).toHaveTextContent('In Test Dungeon Alpha. 75% of their 4 boss deaths')
    expect(card).toHaveTextContent('3')
    expect(
      screen.getByRole('link', { name: 'See their deaths in Test Dungeon Alpha' }),
    ).toHaveAttribute('href', '/e2e-test-season/deaths?player=seb&dungeon=test-dungeon-alpha')
    // Distinct from the Nemesis Dungeon card.
    expect(card).not.toHaveTextContent('Nemesis Dungeon')
  })
})
