import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { RootErrorBoundary } from './RootErrorBoundary'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function ThrowingProvider(): never {
  throw new Error('provider failed')
}

describe('RootErrorBoundary', () => {
  it('renders children when nothing throws', () => {
    render(
      <RootErrorBoundary>
        <p>app</p>
      </RootErrorBoundary>,
    )

    expect(screen.getByText('app')).toBeInTheDocument()
  })

  it('shows a reload fallback without any provider context', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})

    render(
      <RootErrorBoundary>
        <ThrowingProvider />
      </RootErrorBoundary>,
    )

    expect(screen.getByRole('alert')).toHaveTextContent('Something went wrong')
    expect(screen.getByRole('button', { name: 'Reload Page' })).toBeInTheDocument()
  })
})
