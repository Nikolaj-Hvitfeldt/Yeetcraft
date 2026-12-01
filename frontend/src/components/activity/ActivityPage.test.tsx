import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  fetchCurrentSeasonDungeons,
  fetchPlayerRoster,
  fetchPublicDeaths,
  fetchPublicRuns,
  fetchSeasons,
} from '../../api/api'
import type { DungeonSummary, PublicDeath, PublicRun, SeasonSummary } from '../../api/types'
import { ThemeProvider } from '../../hooks'
import { ApiError } from '../../utils/api-error'
import { __resetTokenStoreForTests } from '../../utils/token'

vi.mock('../../api/api', () => ({
  fetchSeasons: vi.fn(),
  fetchPlayerRoster: vi.fn(),
  fetchCurrentSeasonDungeons: vi.fn(),
  fetchPublicDeaths: vi.fn(),
  fetchPublicRuns: vi.fn(),
}))

const connection = { loadingMessage: undefined, showOfflineNoCache: false }
vi.mock('../../hooks/usePageConnectionState', () => ({
  usePageConnection: () => connection,
}))

import { ActivityPage } from './ActivityPage'

const season: SeasonSummary = {
  id: 'eeee0001-0000-4000-8000-000000000001',
  name: 'E2E Test Season',
  expansion: null,
  isCurrent: true,
}
const SEB_ID = 'eeee0002-0000-4000-8000-000000000001'
const ALPHA_ID = 'eeee0003-0000-4000-8000-000000000001'
const RUN_ID = '88888888-8888-4888-8888-888888888888'

const alpha: DungeonSummary = {
  id: ALPHA_ID,
  name: 'Test Dungeon Alpha',
  shortName: 'Alpha',
  displayOrder: 1,
  totalDeaths: 0,
  totalYeets: 0,
  totalMistakes: 0,
}

function death(overrides: Partial<PublicDeath> = {}): PublicDeath {
  return {
    id: '99999999-9999-4999-8999-999999999991',
    category: 'death',
    diedAt: '2025-03-01T20:10:00Z',
    player: { id: SEB_ID, displayName: 'Seb' },
    character: { id: 'c-1', name: 'Testchar A1', classKey: 'warlock' },
    dungeon: { id: ALPHA_ID, name: 'Test Dungeon Alpha', shortName: 'Alpha' },
    run: { id: RUN_ID, keystoneLevel: 12 },
    encounter: { id: 90011, name: 'Test Boss Alpha One' },
    cause: {
      sourceType: 'spell',
      spellId: 1234,
      spellName: 'Test Searing Bolt',
      creatureId: 165251,
      creatureName: 'Test Gargoyle',
      environmentalType: null,
    },
    ...overrides,
  }
}

const run: PublicRun = {
  id: RUN_ID,
  startedAt: '2025-03-01T20:00:00Z',
  keystoneLevel: 12,
  dungeon: { id: ALPHA_ID, name: 'Test Dungeon Alpha', shortName: 'Alpha' },
  deaths: 2,
  yeets: 1,
  players: [
    { id: 'p-martin', displayName: 'Martin', deaths: 1, yeets: 0 },
    { id: SEB_ID, displayName: 'Seb', deaths: 1, yeets: 1 },
  ],
}

function renderActivity(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={queryClient}>
      <ThemeProvider>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route path="/:seasonSlug/deaths" element={<ActivityPage view="deaths" />} />
            <Route path="/:seasonSlug/runs" element={<ActivityPage view="runs" />} />
            <Route path="/review" element={<p>Review page</p>} />
          </Routes>
        </MemoryRouter>
      </ThemeProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  connection.showOfflineNoCache = false
  vi.mocked(fetchSeasons).mockResolvedValue({ seasons: [season] })
  vi.mocked(fetchPlayerRoster).mockResolvedValue({
    players: [{ id: SEB_ID, displayName: 'Seb', avatarUrl: null, characters: [] }],
  })
  vi.mocked(fetchCurrentSeasonDungeons).mockResolvedValue({ season, dungeons: [alpha] })
  vi.mocked(fetchPublicDeaths).mockResolvedValue({ deaths: [death()], nextCursor: null })
  vi.mocked(fetchPublicRuns).mockResolvedValue({ runs: [run], nextCursor: null })
})

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  __resetTokenStoreForTests()
})

describe('ActivityPage recent deaths', () => {
  it('shows each death with boss, ability, and source names', async () => {
    renderActivity('/e2e-test-season/deaths')

    const row = await screen.findByRole('article', { name: /Seb, death in Test Dungeon Alpha/ })
    expect(within(row).getByText('Testchar A1')).toBeInTheDocument()
    expect(within(row).getByText('Boss: Test Boss Alpha One')).toBeInTheDocument()
    expect(within(row).getByRole('link', { name: 'Test Searing Bolt' })).toHaveAttribute(
      'href',
      'https://www.wowhead.com/spell=1234',
    )
    expect(within(row).getByText('Test Gargoyle')).toBeInTheDocument()
    expect(within(row).getByRole('link', { name: 'Seb' })).toHaveAttribute(
      'href',
      '/e2e-test-season/player/seb',
    )
    expect(screen.getByRole('heading', { name: 'Recent deaths' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Recent deaths' })).toHaveAttribute(
      'aria-current',
      'page',
    )
    expect(fetchPublicDeaths).toHaveBeenCalledWith(
      { seasonId: season.id, playerId: undefined, dungeonId: undefined, runId: undefined },
      undefined,
    )
  })

  it('shows trash deaths and unnamed causes without inventing names', async () => {
    vi.mocked(fetchPublicDeaths).mockResolvedValue({
      deaths: [
        death({
          category: 'yeet',
          encounter: null,
          cause: {
            sourceType: 'melee',
            spellId: null,
            spellName: null,
            creatureId: 4242,
            creatureName: null,
            environmentalType: null,
          },
        }),
      ],
      nextCursor: null,
    })
    renderActivity('/e2e-test-season/deaths')

    const row = await screen.findByRole('article', { name: /Seb, yeet in/ })
    expect(within(row).getByText('Trash')).toBeInTheDocument()
    expect(within(row).getByText('Melee')).toBeInTheDocument()
    expect(within(row).getByText('NPC 4242')).toBeInTheDocument()
  })

  it('resolves player and dungeon slugs to ids and shows removable filters', async () => {
    renderActivity(`/e2e-test-season/deaths?player=seb&dungeon=test-dungeon-alpha&run=${RUN_ID}`)

    await screen.findByRole('article', { name: /Seb, death/ })
    expect(fetchPublicDeaths).toHaveBeenCalledWith(
      { seasonId: season.id, playerId: SEB_ID, dungeonId: ALPHA_ID, runId: RUN_ID },
      undefined,
    )
    expect(screen.getByRole('link', { name: 'Remove filter Seb' })).toHaveAttribute(
      'href',
      `/e2e-test-season/deaths?dungeon=test-dungeon-alpha&run=${RUN_ID}`,
    )
    expect(screen.getByRole('link', { name: 'Run history' })).toHaveAttribute(
      'href',
      '/e2e-test-season/runs?player=seb&dungeon=test-dungeon-alpha',
    )
  })

  it('says when a filter names an unknown player, without fetching deaths', async () => {
    renderActivity('/e2e-test-season/deaths?player=nobody')

    expect(await screen.findByText('That player was not found.')).toBeInTheDocument()
    expect(fetchPublicDeaths).not.toHaveBeenCalled()
  })

  it('rejects a run link that is not an id', async () => {
    renderActivity('/e2e-test-season/deaths?run=../../etc')
    expect(await screen.findByText('That run link is not valid.')).toBeInTheDocument()
    expect(fetchPublicDeaths).not.toHaveBeenCalled()
  })

  it('shows the empty state', async () => {
    vi.mocked(fetchPublicDeaths).mockResolvedValue({ deaths: [], nextCursor: null })
    renderActivity('/e2e-test-season/deaths')
    expect(await screen.findByText('No uploaded deaths match yet.')).toBeInTheDocument()
  })

  it('shows a retryable error when nothing is cached', async () => {
    vi.mocked(fetchPublicDeaths).mockRejectedValue(new ApiError('server', 'boom', { status: 503 }))
    renderActivity('/e2e-test-season/deaths')

    expect(
      await screen.findByText('The server had trouble loading data. Try again in a moment.'),
    ).toBeInTheDocument()
    vi.mocked(fetchPublicDeaths).mockResolvedValue({ deaths: [death()], nextCursor: null })
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('article', { name: /Seb, death/ })).toBeInTheDocument()
  })

  it('shows the offline state when there is no saved data', async () => {
    connection.showOfflineNoCache = true
    renderActivity('/e2e-test-season/deaths')
    expect(await screen.findByRole('heading', { name: 'No saved data yet' })).toBeInTheDocument()
  })

  it('loads more pages on request', async () => {
    vi.mocked(fetchPublicDeaths)
      .mockResolvedValueOnce({ deaths: [death()], nextCursor: 'next' })
      .mockResolvedValueOnce({
        deaths: [
          death({
            id: '99999999-9999-4999-8999-999999999992',
            player: { id: 'p2', displayName: 'Niko' },
          }),
        ],
        nextCursor: null,
      })
    renderActivity('/e2e-test-season/deaths')

    fireEvent.click(await screen.findByRole('button', { name: 'Show more' }))
    expect(await screen.findByRole('article', { name: /Niko, death/ })).toBeInTheDocument()
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Show more' })).not.toBeInTheDocument(),
    )
    expect(fetchPublicDeaths).toHaveBeenLastCalledWith(expect.anything(), 'next')
  })

  it('offers the review link only to editors', async () => {
    renderActivity('/e2e-test-season/deaths?player=seb')
    await screen.findByRole('article', { name: /Seb, death/ })
    expect(screen.queryByRole('link', { name: 'Review these deaths' })).not.toBeInTheDocument()
    cleanup()

    localStorage.setItem('yeetcraft_token', 'editor-token-for-tests-0000000000000')
    __resetTokenStoreForTests()
    renderActivity('/e2e-test-season/deaths?player=seb')
    expect(await screen.findByRole('link', { name: 'Review these deaths' })).toHaveAttribute(
      'href',
      `/review?seasonId=${season.id}&playerId=${SEB_ID}`,
    )
  })
})

describe('ActivityPage run history', () => {
  it('shows runs with per-player counts and a link to their deaths', async () => {
    renderActivity('/e2e-test-season/runs?player=seb')

    const row = await screen.findByRole('article', { name: /Test Dungeon Alpha \+12/ })
    expect(within(row).getByText('2 deaths')).toBeInTheDocument()
    expect(within(row).getByText('1 yeet')).toBeInTheDocument()
    const perPlayer = within(row).getByRole('list', { name: 'Deaths per player' })
    expect(within(perPlayer).getByText('1 death, 1 yeet')).toBeInTheDocument()
    expect(within(row).getByRole('link', { name: 'See the deaths in this run' })).toHaveAttribute(
      'href',
      `/e2e-test-season/deaths?run=${RUN_ID}`,
    )
    expect(fetchPublicRuns).toHaveBeenCalledWith(
      { seasonId: season.id, playerId: SEB_ID, dungeonId: undefined },
      undefined,
    )
    expect(fetchPublicDeaths).not.toHaveBeenCalled()
  })

  it('shows the empty state', async () => {
    vi.mocked(fetchPublicRuns).mockResolvedValue({ runs: [], nextCursor: null })
    renderActivity('/e2e-test-season/runs')
    expect(await screen.findByText('No runs with uploaded deaths match yet.')).toBeInTheDocument()
  })
})

describe('ActivityPage filter links and paging retries', () => {
  it('accepts hand-typed slugs in any case', async () => {
    renderActivity('/e2e-test-season/deaths?player=Seb&dungeon=Test%20Dungeon%20Alpha')

    await screen.findByRole('article', { name: /Seb, death/ })
    expect(fetchPublicDeaths).toHaveBeenCalledWith(
      { seasonId: season.id, playerId: SEB_ID, dungeonId: ALPHA_ID, runId: undefined },
      undefined,
    )
  })

  it('retries only the failed next page', async () => {
    vi.mocked(fetchPublicDeaths)
      .mockResolvedValueOnce({ deaths: [death()], nextCursor: 'next' })
      .mockRejectedValueOnce(new ApiError('server', 'boom', { status: 503 }))
      .mockResolvedValueOnce({
        deaths: [
          death({
            id: '99999999-9999-4999-8999-999999999993',
            player: { id: 'p3', displayName: 'Martin' },
          }),
        ],
        nextCursor: null,
      })
    renderActivity('/e2e-test-season/deaths')

    fireEvent.click(await screen.findByRole('button', { name: 'Show more' }))
    const alert = await screen.findByRole('alert')
    fireEvent.click(within(alert).getByRole('button', { name: 'Try again' }))

    expect(await screen.findByRole('article', { name: /Martin, death/ })).toBeInTheDocument()
    const calls = vi.mocked(fetchPublicDeaths).mock.calls.map((call) => call[1])
    expect(calls).toEqual([undefined, 'next', 'next'])
  })
})
