import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PendingSyncStatus } from './PendingSyncStatus'

describe('PendingSyncStatus conflict state', () => {
  afterEach(() => {
    cleanup()
  })

  it('shows the queued edit with re-apply and discard actions, and no retry', () => {
    const onReapply = vi.fn()
    const onDiscard = vi.fn()

    render(
      <PendingSyncStatus
        status="conflict"
        lastError="Stats changed on the server."
        conflictDetails={[{ dungeonId: 'd1', text: 'D1: 2 deaths, 0 yeets' }]}
        onRetry={vi.fn()}
        onReapply={onReapply}
        onDiscard={onDiscard}
      />,
    )

    expect(screen.getByText('Your saved edit conflicts with newer stats')).toBeInTheDocument()
    expect(screen.getByText('Stats changed on the server.')).toBeInTheDocument()
    expect(screen.getByText('D1: 2 deaths, 0 yeets')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Retry now' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Re-apply my edit' }))
    fireEvent.click(screen.getByRole('button', { name: 'Discard my edit' }))

    expect(onReapply).toHaveBeenCalledTimes(1)
    expect(onDiscard).toHaveBeenCalledTimes(1)
  })

  it('disables conflict actions while resolving', () => {
    render(
      <PendingSyncStatus status="conflict" onReapply={vi.fn()} onDiscard={vi.fn()} isResolving />,
    )

    expect(screen.getByRole('button', { name: 'Re-apply my edit' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Discard my edit' })).toBeDisabled()
  })

  it('does not show conflict actions for other statuses', () => {
    render(<PendingSyncStatus status="pending" onReapply={vi.fn()} onDiscard={vi.fn()} />)

    expect(screen.queryByRole('button', { name: 'Re-apply my edit' })).not.toBeInTheDocument()
  })
})
