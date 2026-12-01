import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchNemesisBoss, fetchPublicDeaths, fetchPublicRuns } from '../api/api'
import type { PublicDeath } from '../api/types'
import { isPersistedQueryRoot, queryKeys } from '../lib/query-keys'
import { useNemesisBoss, usePublicDeaths, usePublicRuns } from './usePublicEvents'

vi.mock('../api/api', () => ({
  fetchPublicDeaths: vi.fn(),
  fetchPublicRuns: vi.fn(),
  fetchNemesisBoss: vi.fn(),
}))

function death(id: string): PublicDeath {
  return {
    id,
    category: 'death',
    diedAt: '2025-03-01T20:10:00Z',
    player: { id: 'p-seb', displayName: 'Seb' },
    character: { id: 'c-1', name: 'Testchar A1', classKey: 'warlock' },
    dungeon: { id: 'd-alpha', name: 'Test Dungeon Alpha', shortName: null },
    run: { id: 'r-1', keystoneLevel: 12 },
    encounter: null,
    cause: null,
  }
}

function createWrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  }
  return { queryClient, Wrapper }
}

beforeEach(() => {
  vi.mocked(fetchPublicDeaths).mockReset()
  vi.mocked(fetchPublicRuns).mockReset()
  vi.mocked(fetchNemesisBoss).mockReset()
})

describe('public event query keys', () => {
  it('persist for offline use (they carry no GUIDs)', () => {
    expect(isPersistedQueryRoot('public-deaths')).toBe(true)
    expect(isPersistedQueryRoot('public-runs')).toBe(true)
    expect(isPersistedQueryRoot('nemesis-boss')).toBe(true)
  })

  it('key every filter', () => {
    expect(queryKeys.publicDeaths({ seasonId: 's1', runId: 'r1' })).toEqual([
      'public-deaths',
      's1',
      'all',
      'all',
      'r1',
    ])
    expect(queryKeys.publicRuns({ playerId: 'p1' })).toEqual([
      'public-runs',
      'current',
      'p1',
      'all',
    ])
  })
})

describe('usePublicDeaths', () => {
  it('pages with the server cursor', async () => {
    vi.mocked(fetchPublicDeaths)
      .mockResolvedValueOnce({ deaths: [death('e1')], nextCursor: 'cursor-1' })
      .mockResolvedValueOnce({ deaths: [death('e2')], nextCursor: null })
    const { Wrapper } = createWrapper()
    const filters = { seasonId: 's1', playerId: 'p-seb' }
    const { result } = renderHook(() => usePublicDeaths(filters, { enabled: true }), {
      wrapper: Wrapper,
    })

    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.hasNextPage).toBe(true)
    expect(fetchPublicDeaths).toHaveBeenLastCalledWith(filters, undefined)

    await act(async () => {
      await result.current.fetchNextPage()
    })
    expect(fetchPublicDeaths).toHaveBeenLastCalledWith(filters, 'cursor-1')
    await waitFor(() =>
      expect(result.current.data?.pages.flatMap((page) => page.deaths.map((d) => d.id))).toEqual([
        'e1',
        'e2',
      ]),
    )
    expect(result.current.hasNextPage).toBe(false)
  })

  it('does not fetch while disabled (filters unresolved)', () => {
    const { Wrapper } = createWrapper()
    renderHook(() => usePublicDeaths({}, { enabled: false }), { wrapper: Wrapper })
    expect(fetchPublicDeaths).not.toHaveBeenCalled()
  })
})

describe('usePublicRuns', () => {
  it('never sends the deaths-only run filter', async () => {
    vi.mocked(fetchPublicRuns).mockResolvedValue({ runs: [], nextCursor: null })
    const { Wrapper } = createWrapper()
    const { result } = renderHook(
      () => usePublicRuns({ seasonId: 's1', runId: 'r1' } as never, { enabled: true }),
      { wrapper: Wrapper },
    )
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(fetchPublicRuns).toHaveBeenCalledWith(
      { seasonId: 's1', playerId: undefined, dungeonId: undefined },
      undefined,
    )
  })
})

describe('useNemesisBoss', () => {
  it('waits for a player and a season', () => {
    const { Wrapper } = createWrapper()
    renderHook(() => useNemesisBoss(undefined, 's1'), { wrapper: Wrapper })
    renderHook(() => useNemesisBoss('p-seb', undefined), { wrapper: Wrapper })
    expect(fetchNemesisBoss).not.toHaveBeenCalled()
  })

  it('returns null when there is no encounter-backed data', async () => {
    vi.mocked(fetchNemesisBoss).mockResolvedValue(null)
    const { Wrapper } = createWrapper()
    const { result } = renderHook(() => useNemesisBoss('p-seb', 's1'), { wrapper: Wrapper })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(result.current.data).toBeNull()
    expect(fetchNemesisBoss).toHaveBeenCalledWith('p-seb', 's1')
  })
})
