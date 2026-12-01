import { cleanup, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, describe, expect, it } from 'vitest'
import { ThemeProvider } from '../../hooks'
import { HomeNavigation } from './HomeNavigation'

function renderNavigation() {
  return render(
    <ThemeProvider>
      <MemoryRouter>
        <HomeNavigation homePath="/season" />
      </MemoryRouter>
    </ThemeProvider>,
  )
}

describe('HomeNavigation', () => {
  afterEach(() => cleanup())

  it('shows no Review link to visitors', () => {
    renderNavigation()
    expect(screen.queryByRole('link', { name: 'Review' })).not.toBeInTheDocument()
  })

  it('links editors to the Review page', () => {
    localStorage.setItem('yeetcraft_token', 'editor-token')
    renderNavigation()
    expect(screen.getByRole('link', { name: 'Review' })).toHaveAttribute('href', '/review')
  })
})
