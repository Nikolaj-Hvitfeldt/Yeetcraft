import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DeathEvent, DeathEventPage, ReviewQueue } from '../../api/types'
import { ApiError } from '../../utils/api-error'
import { __resetWriteOutboxStoreForTests, getOutboxWrites } from '../../lib/write-outbox/store'
import { __resetOutboxSyncForTests } from '../../lib/write-outbox/sync'

const api = vi.hoisted(() => ({
  fetchDeathEvents: vi.fn(),
  fetchDeathEvent: vi.fn(),
  fetchReviewQueue: vi.fn(),
  fetchCreateCorrection: vi.fn(),
  fetchReprocessReviewItems: vi.fn(),
  fetchAssignReviewCharacter: vi.fn(),
  fetchAssignReviewDungeon: vi.fn(),
  fetchSeasons: vi.fn(),
  fetchPlayerRoster: vi.fn(),
  fetchCurrentSeasonDungeons: vi.fn(),
  fetchSetStatsBatch: vi.fn(),
}))

vi.mock('../../api/api', () => api)

vi.mock('idb-keyval', () => ({
  get: vi.fn(async () => undefined),
  set: vi.fn(async () => undefined),
  del: vi.fn(async () => undefined),
}))

import { ReviewPage } from './ReviewPage'

const EVENT_ID = '44444444-4444-4444-8444-444444444444'

function deathEvent(overrides: Partial<DeathEvent> = {}): DeathEvent {
  return {
    serverEventId: EVENT_ID,
    category: 'death',
    revision: 1,
    deathInstant: '2025-03-01T20:10:00.000000000Z',
    diedAt: '2025-03-01T20:10:00Z',
    ordinal: 0,
    encounterId: 2093,
    player: { id: 'p1', displayName: 'Seb' },
    character: { id: 'c1', name: 'MostDope', classKey: 'warlock' },
    season: { id: 's1', name: 'Test Season' },
    dungeon: { id: 'd1', name: 'Test Dungeon Alpha', shortName: 'Alpha' },
    run: { id: 'r1', keystoneLevel: 12, startedAt: '2025-03-01T20:00:00Z', challengeMapId: 9001 },
    primaryCause: {
      sourceType: 'spell',
      spellId: 1234,
      creatureId: null,
      environmentalType: null,
      amount: 120000,
      overkill: 5000,
      confidence: 'medium',
    },
    lastCorrection: null,
    ...overrides,
  }
}

function page(events: DeathEvent[]): DeathEventPage {
  return { events, nextCursor: null }
}

function queue(overrides: Partial<ReviewQueue> = {}): ReviewQueue {
  return {
    items: [],
    total: 0,
    openCounts: { unknown_character: 0, unmapped_challenge_map: 0, season_needs_review: 0 },
    assignableCharacters: [],
    assignableDungeons: [],
    ...overrides,
  }
}

const heldItem: ReviewQueue['items'][number] = {
  id: 'item-1',
  reasonCode: 'unknown_character',
  status: 'open',
  characterGuid: 'Player-9999-0000FFFF',
  deathInstant: '2025-03-01T20:40:00.000000000Z',
  ordinal: 0,
  encounterId: null,
  run: { challengeMapId: 9001, keystoneLevel: 12, startedAt: '2025-03-01T20:00:00Z' },
  seasonHint: null,
  dungeon: { id: 'd1', name: 'Test Dungeon Alpha', shortName: null },
  character: null,
  primaryCause: null,
  firstSeenAt: '2026-01-01T00:00:00Z',
  lastSeenAt: '2026-01-01T00:00:00Z',
  resolvedEventId: null,
}

function renderReview(path = '/review') {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/review" element={<ReviewPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('ReviewPage', () => {
  beforeEach(() => {
    for (const mock of Object.values(api)) mock.mockReset()
    api.fetchSeasons.mockResolvedValue([])
    api.fetchPlayerRoster.mockResolvedValue({ players: [] })
    api.fetchCurrentSeasonDungeons.mockResolvedValue({ season: null, dungeons: [] })
    api.fetchReviewQueue.mockResolvedValue(queue())
    __resetWriteOutboxStoreForTests()
    __resetOutboxSyncForTests()
    localStorage.setItem('yeetcraft_token', 'editor-token')
  })

  afterEach(() => {
    cleanup()
  })

  it('is locked without the editor link and loads nothing', () => {
    localStorage.removeItem('yeetcraft_token')
    renderReview()
    expect(screen.getByRole('alert')).toHaveTextContent(/for editors/)
    expect(api.fetchDeathEvents).not.toHaveBeenCalled()
    expect(api.fetchReviewQueue).not.toHaveBeenCalled()
  })

  it('shows an empty feed', async () => {
    api.fetchDeathEvents.mockResolvedValue(page([]))
    renderReview()
    expect(await screen.findByText(/No uploaded deaths yet/)).toBeInTheDocument()
  })

  it('shows a load error with a retry', async () => {
    api.fetchDeathEvents.mockRejectedValue(new ApiError('server', 'API error: 500'))
    renderReview()
    expect(await screen.findByText(/trouble loading data/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })

  it('reclassifies a death through the outbox with the event revision', async () => {
    api.fetchDeathEvents.mockResolvedValue(page([deathEvent({ revision: 3 })]))
    api.fetchCreateCorrection.mockResolvedValue({
      correction: {
        serverEventId: EVENT_ID,
        idempotencyKey: 'k',
        actor: 'website-editor',
        fromCategory: 'death',
        toCategory: 'yeet',
        eventRevisionBefore: 3,
        eventRevisionAfter: 4,
        appliedAt: '2026-01-01T00:00:00Z',
      },
      aggregate: {
        playerId: 'p1',
        seasonId: 's1',
        dungeonId: 'd1',
        deaths: 2,
        yeets: 2,
        totalMistakes: 4,
        revision: 5,
      },
      replayed: false,
    })
    renderReview()

    const card = await screen.findByRole('article', { name: /Seb/ })
    expect(within(card).getByRole('link', { name: /spell 1234/ })).toHaveAttribute(
      'href',
      'https://www.wowhead.com/spell=1234',
    )
    expect(within(card).getByRole('button', { name: 'Death' })).toHaveAttribute(
      'aria-pressed',
      'true',
    )

    fireEvent.click(within(card).getByRole('button', { name: 'Yeet' }))

    await waitFor(() => expect(api.fetchCreateCorrection).toHaveBeenCalledTimes(1))
    const [eventId, request] = api.fetchCreateCorrection.mock.calls[0]
    expect(eventId).toBe(EVENT_ID)
    expect(request).toMatchObject({
      actor: 'website-editor',
      expectedEventRevision: 3,
      toCategory: 'yeet',
    })
    await waitFor(() => expect(getOutboxWrites()).toHaveLength(0))
  })

  it('shows a stale revision conflict with re-apply and discard', async () => {
    api.fetchDeathEvents.mockResolvedValue(page([deathEvent()]))
    api.fetchCreateCorrection.mockRejectedValue(
      new ApiError('conflict', 'API error: 409', { status: 409, code: 'stale_event_revision' }),
    )
    renderReview()

    const card = await screen.findByRole('article', { name: /Seb/ })
    fireEvent.click(within(card).getByRole('button', { name: 'Ignored' }))

    expect(await within(card).findByText(/Someone else changed this death first/)).toBeVisible()
    expect(within(card).getByText(/You chose ignored; it is now death/)).toBeVisible()
    expect(within(card).getByRole('button', { name: 'Death' })).toHaveAttribute(
      'aria-pressed',
      'true',
    )

    fireEvent.click(within(card).getByRole('button', { name: 'Discard my change' }))
    await waitFor(() => expect(getOutboxWrites()).toHaveLength(0))
    expect(api.fetchCreateCorrection).toHaveBeenCalledTimes(1)
  })

  it('lists held uploads and links a character', async () => {
    api.fetchDeathEvents.mockResolvedValue(page([]))
    api.fetchReviewQueue.mockResolvedValue(
      queue({
        items: [heldItem],
        openCounts: { unknown_character: 1, unmapped_challenge_map: 0, season_needs_review: 0 },
        assignableCharacters: [
          {
            id: 'c2',
            name: 'Nudelkriger',
            classKey: 'priest',
            playerId: 'p1',
            playerDisplayName: 'Seb',
          },
        ],
      }),
    )
    api.fetchAssignReviewCharacter.mockResolvedValue({
      results: [
        { reviewItemId: 'item-1', outcome: 'accepted', code: 'accepted', serverEventId: 'e9' },
      ],
    })
    renderReview('/review?tab=held')

    expect(await screen.findByLabelText('1 held')).toBeInTheDocument()
    const card = await screen.findByRole('article', { name: /Unknown character/ })
    expect(within(card).getByText('Player-9999-0000FFFF')).toBeInTheDocument()

    const link = within(card).getByRole('button', { name: 'Link character' })
    expect(link).toBeDisabled()
    fireEvent.change(within(card).getByLabelText('Character to link'), {
      target: { value: 'c2' },
    })
    fireEvent.click(within(card).getByRole('button', { name: 'Link to Seb · Nudelkriger' }))

    await waitFor(() => expect(api.fetchAssignReviewCharacter).toHaveBeenCalledWith('item-1', 'c2'))
    expect(await screen.findByText('1 accepted.')).toBeInTheDocument()
  })

  it('explains a refused link', async () => {
    api.fetchDeathEvents.mockResolvedValue(page([]))
    api.fetchReviewQueue.mockResolvedValue(
      queue({
        items: [heldItem],
        openCounts: { unknown_character: 1, unmapped_challenge_map: 0, season_needs_review: 0 },
        assignableCharacters: [
          {
            id: 'c2',
            name: 'Nudelkriger',
            classKey: null,
            playerId: 'p1',
            playerDisplayName: 'Seb',
          },
        ],
      }),
    )
    api.fetchAssignReviewCharacter.mockRejectedValue(
      new ApiError('conflict', 'API error: 409', { status: 409, code: 'guid_already_assigned' }),
    )
    renderReview('/review?tab=held')

    const card = await screen.findByRole('article', { name: /Unknown character/ })
    fireEvent.change(within(card).getByLabelText('Character to link'), {
      target: { value: 'c2' },
    })
    fireEvent.click(within(card).getByRole('button', { name: /Link to/ }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /already linked to another character/,
    )
  })

  it('says when more uploads are held than listed', async () => {
    api.fetchDeathEvents.mockResolvedValue(page([]))
    api.fetchReviewQueue.mockResolvedValue(
      queue({
        items: [heldItem],
        total: 140,
        openCounts: { unknown_character: 140, unmapped_challenge_map: 0, season_needs_review: 0 },
      }),
    )
    renderReview('/review?tab=held')
    expect(await screen.findByText(/Showing the 1 most recent of 140/)).toBeInTheDocument()
    expect(api.fetchReviewQueue).toHaveBeenCalledWith('open')
  })

  it('shows an empty queue', async () => {
    api.fetchDeathEvents.mockResolvedValue(page([]))
    renderReview('/review?tab=held')
    expect(await screen.findByText(/Nothing is held/)).toBeInTheDocument()
  })
})
