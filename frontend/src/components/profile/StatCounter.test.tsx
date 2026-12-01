import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { StatCounter } from './StatCounter'

afterEach(() => {
  cleanup()
})

describe('StatCounter', () => {
  it('names each button with the field and row label', () => {
    const onDelta = vi.fn()
    render(<StatCounter value={3} field="deaths" label="Test Dungeon Alpha" onDelta={onDelta} />)

    fireEvent.click(screen.getByRole('button', { name: 'Increase deaths for Test Dungeon Alpha' }))
    fireEvent.click(screen.getByRole('button', { name: 'Decrease deaths for Test Dungeon Alpha' }))

    expect(onDelta).toHaveBeenNthCalledWith(1, 1)
    expect(onDelta).toHaveBeenNthCalledWith(2, -1)
  })

  it('falls back to the field name without a label', () => {
    render(<StatCounter value={0} field="yeets" onDelta={vi.fn()} />)

    expect(screen.getByRole('button', { name: 'Increase yeets' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Decrease yeets' })).toBeDisabled()
  })

  it('announces value changes through a polite live region', () => {
    const { rerender } = render(
      <StatCounter value={3} field="deaths" label="Test Dungeon Alpha" onDelta={vi.fn()} />,
    )

    const value = screen.getByText('3').closest('[aria-live]')
    expect(value).toHaveAttribute('aria-live', 'polite')
    expect(value).toHaveAttribute('aria-atomic', 'true')
    expect(value).toHaveTextContent('3 deaths for Test Dungeon Alpha')

    rerender(<StatCounter value={4} field="deaths" label="Test Dungeon Alpha" onDelta={vi.fn()} />)
    expect(value).toHaveTextContent('4 deaths for Test Dungeon Alpha')
  })
})
