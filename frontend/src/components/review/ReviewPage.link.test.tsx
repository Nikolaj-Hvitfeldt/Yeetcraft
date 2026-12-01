import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../api/api', () => ({
  fetchReviewQueue: vi.fn(),
  fetchDeathEvents: vi.fn(),
}))

import { ReviewPage } from './ReviewPage'

afterEach(() => {
  cleanup()
})

function renderReview() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={['/review']}>
        <ReviewPage />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

describe('ReviewPage editor link state', () => {
  it('says the editor link is no longer valid after a 401 rejected it', () => {
    localStorage.setItem('yeetcraft_token_rejected', '1')

    renderReview()

    expect(screen.getByRole('alert')).toHaveTextContent(
      'This editor link is no longer valid. Ask for a new one.',
    )
  })

  it('keeps the unlock hint when no key was ever rejected', () => {
    renderReview()

    expect(screen.getByRole('alert')).toHaveTextContent(
      'Open the shared editor link on this device to unlock it.',
    )
  })
})
