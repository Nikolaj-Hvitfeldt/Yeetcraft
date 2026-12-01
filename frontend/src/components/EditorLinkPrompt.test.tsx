import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PendingWrite } from '../lib/write-outbox/types'

const syncOutbox = vi.hoisted(() => vi.fn(() => Promise.resolve()))
vi.mock('../lib/write-outbox/sync', () => ({ syncOutbox }))

import { __resetWriteOutboxStoreForTests } from '../lib/write-outbox/store'
import { __resetTokenStoreForTests, captureTokenFromUrl, getAccessToken } from '../utils/token'
import { EditorLinkPrompt } from './EditorLinkPrompt'

function openLink(href: string) {
  const url = new URL(href)
  Object.defineProperty(window, 'location', {
    configurable: true,
    writable: true,
    value: { href, search: url.search, hash: url.hash },
  })
  act(() => {
    captureTokenFromUrl()
  })
}

function renderPrompt() {
  const queryClient = new QueryClient()
  return render(
    <QueryClientProvider client={queryClient}>
      <EditorLinkPrompt />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  __resetTokenStoreForTests()
  __resetWriteOutboxStoreForTests()
  syncOutbox.mockClear()
  vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('EditorLinkPrompt', () => {
  it('stays hidden when the link key is adopted without asking', () => {
    renderPrompt()
    openLink('http://example.com/#token=shared-key')

    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(getAccessToken()).toBe('shared-key')
  })

  it('asks before replacing a different stored key and swaps on confirm', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    renderPrompt()
    openLink('http://example.com/#token=other-key')

    expect(screen.getByRole('alertdialog')).toHaveTextContent('Use this editor link?')
    expect(screen.queryByText(/waiting to sync/)).not.toBeInTheDocument()
    expect(getAccessToken()).toBe('current-key')

    fireEvent.click(screen.getByRole('button', { name: 'Use new link' }))

    expect(getAccessToken()).toBe('other-key')
    expect(syncOutbox).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('moves focus to "Keep current" when it opens and returns it when it closes', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    const outside = document.createElement('button')
    outside.textContent = 'outside'
    document.body.appendChild(outside)
    outside.focus()
    renderPrompt()

    openLink('http://example.com/#token=other-key')

    expect(screen.getByRole('button', { name: 'Keep current' })).toHaveFocus()

    fireEvent.click(screen.getByRole('button', { name: 'Keep current' }))

    expect(outside).toHaveFocus()
    outside.remove()
  })

  it('keeps the current key when the editor declines', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    renderPrompt()
    openLink('http://example.com/#token=other-key')

    fireEvent.click(screen.getByRole('button', { name: 'Keep current' }))

    expect(getAccessToken()).toBe('current-key')
    expect(syncOutbox).not.toHaveBeenCalled()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('warns when edits are queued under the current key', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    __resetWriteOutboxStoreForTests([
      { id: 'w1' } as unknown as PendingWrite,
      { id: 'w2' } as unknown as PendingWrite,
    ])
    renderPrompt()
    openLink('http://example.com/#token=other-key')

    expect(screen.getByRole('alertdialog')).toHaveTextContent('2 edits are waiting to sync.')
  })
})
