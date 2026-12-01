import { renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { SeasonSummary } from '../api/types'
import { useSeasonId } from './useSeasonId'
import { useSeasons } from './useStats'

vi.mock('./useStats', () => ({
  useSeasons: vi.fn(),
}))

const seasonOne: SeasonSummary = {
  id: '11111111-1111-4111-8111-111111111111',
  name: 'Midnight Season 1',
  expansion: 'Midnight',
  isCurrent: false,
}
const seasonTwo: SeasonSummary = {
  id: '22222222-2222-4222-8222-222222222222',
  name: 'Midnight Season 2',
  expansion: 'Midnight',
  isCurrent: true,
}

function mockSeasons(data: SeasonSummary[] | undefined, isPending = false) {
  vi.mocked(useSeasons).mockReturnValue({ data, isPending } as ReturnType<typeof useSeasons>)
}

function renderSeasonHook(path: string) {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/:seasonSlug/*" element={children} />
        <Route path="*" element={children} />
      </Routes>
    </MemoryRouter>
  )
  return renderHook(() => ({ season: useSeasonId(), location: useLocation() }), { wrapper })
}

describe('useSeasonId', () => {
  beforeEach(() => {
    vi.mocked(useSeasons).mockReset()
  })

  it('selects the season named by the slug', () => {
    mockSeasons([seasonOne, seasonTwo])
    const { result } = renderSeasonHook('/midnight-season-1/player/seb')

    expect(result.current.season.selectedSeason).toBe(seasonOne)
    expect(result.current.season.selectedSeasonId).toBe(seasonOne.id)
    expect(result.current.season.isSeasonReady).toBe(true)
    expect(result.current.location.pathname).toBe('/midnight-season-1/player/seb')
  })

  it('falls back to the current season without a slug and does not navigate', () => {
    mockSeasons([seasonOne, seasonTwo])
    const { result } = renderSeasonHook('/')

    expect(result.current.season.selectedSeasonId).toBe(seasonTwo.id)
    expect(result.current.season.homePath).toBe('/midnight-season-2')
    expect(result.current.location.pathname).toBe('/')
  })

  it('redirects an unknown slug to the current season home', async () => {
    mockSeasons([seasonOne, seasonTwo])
    const { result } = renderSeasonHook('/not-a-season/player/seb')

    expect(result.current.season.selectedSeasonId).toBe(seasonTwo.id)
    await waitFor(() => expect(result.current.location.pathname).toBe('/midnight-season-2'))
  })

  it('is not ready and has no season while seasons load or are empty', () => {
    mockSeasons(undefined, true)
    const pending = renderSeasonHook('/midnight-season-1')
    expect(pending.result.current.season.selectedSeasonId).toBeUndefined()
    expect(pending.result.current.season.isSeasonReady).toBe(false)
    expect(pending.result.current.season.homePath).toBe('/')

    mockSeasons([])
    const empty = renderSeasonHook('/midnight-season-1')
    expect(empty.result.current.season.selectedSeason).toBeUndefined()
    expect(empty.result.current.season.isSeasonReady).toBe(false)
    expect(empty.result.current.location.pathname).toBe('/midnight-season-1')
  })
})
