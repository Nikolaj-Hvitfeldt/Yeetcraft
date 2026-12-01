import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { Suspense, useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ErrorBoundary } from '../ErrorBoundary'
import vercelConfig from '../../../vercel.json'
import { CHUNK_RELOAD_FLAG, importWithReload, isChunkLoadError } from './lazy-with-reload'

const chunkError = () =>
  new TypeError('Failed to fetch dynamically imported module: https://site/assets/Review-abc.js')

beforeEach(() => {
  sessionStorage.clear()
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('isChunkLoadError', () => {
  it.each([
    'Failed to fetch dynamically imported module: /assets/x.js',
    'error loading dynamically imported module: /assets/x.js',
    'Importing a module script failed.',
    "Failed to load module script: Expected a JavaScript module script but the server responded with a MIME type of 'text/html'. Strict MIME type checking is enforced for module scripts per HTML spec. 'text/html' is not a valid JavaScript MIME type.",
    'Unable to preload CSS for /assets/x.css',
  ])('recognises %s', (message) => {
    expect(isChunkLoadError(new TypeError(message))).toBe(true)
  })

  it('ignores other errors', () => {
    expect(isChunkLoadError(new Error('boom'))).toBe(false)
    expect(isChunkLoadError('Failed to fetch dynamically imported module')).toBe(false)
  })
})

describe('importWithReload', () => {
  it('returns the module and clears a previous reload flag', async () => {
    sessionStorage.setItem(CHUNK_RELOAD_FLAG, '1')
    const reload = vi.fn()

    await expect(importWithReload(async () => 'module', reload)).resolves.toBe('module')
    expect(reload).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(CHUNK_RELOAD_FLAG)).toBeNull()
  })

  it('reloads once on a missing chunk and does not settle', async () => {
    const reload = vi.fn()
    const settled = vi.fn()

    void importWithReload(() => Promise.reject(chunkError()), reload).then(settled, settled)
    await vi.waitFor(() => expect(reload).toHaveBeenCalledTimes(1))
    await Promise.resolve()

    expect(settled).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(CHUNK_RELOAD_FLAG)).not.toBeNull()
  })

  it('rethrows instead of reloading again after one reload in this session', async () => {
    sessionStorage.setItem(CHUNK_RELOAD_FLAG, '1')
    const reload = vi.fn()

    await expect(importWithReload(() => Promise.reject(chunkError()), reload)).rejects.toThrow(
      /dynamically imported module/,
    )
    expect(reload).not.toHaveBeenCalled()
  })

  it('rethrows other errors without reloading', async () => {
    const reload = vi.fn()

    await expect(importWithReload(() => Promise.reject(new Error('boom')), reload)).rejects.toThrow(
      'boom',
    )
    expect(reload).not.toHaveBeenCalled()
    expect(sessionStorage.getItem(CHUNK_RELOAD_FLAG)).toBeNull()
  })

  it('does not reload when sessionStorage is unavailable (no loop guard)', async () => {
    vi.spyOn(window, 'sessionStorage', 'get').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })
    const reload = vi.fn()

    await expect(importWithReload(() => Promise.reject(chunkError()), reload)).rejects.toThrow(
      /dynamically imported module/,
    )
    expect(reload).not.toHaveBeenCalled()
  })
})

describe('ErrorBoundary', () => {
  function Thrower({ error }: { error: Error }): never {
    throw error
  }

  function Harness({ error }: { error: Error }) {
    const [key, setKey] = useState(0)
    const [broken, setBroken] = useState(true)
    return (
      <>
        <button type="button" onClick={() => setKey((current) => current + 1)}>
          navigate
        </button>
        <button type="button" onClick={() => setBroken(false)}>
          fix
        </button>
        <ErrorBoundary resetKey={key} variant="content">
          {broken ? <Thrower error={error} /> : <p>route content</p>}
        </ErrorBoundary>
      </>
    )
  }

  it('explains a missing chunk and resets when the reset key changes', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    render(<Harness error={chunkError()} />)

    expect(screen.getByText(/site may have been updated/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Reload Page' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'fix' }))
    // Same key: the fallback stays.
    expect(screen.queryByText('route content')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'navigate' }))
    expect(screen.getByText('route content')).toBeInTheDocument()
  })

  it('keeps the generic message for other errors', () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    render(
      <Suspense fallback={null}>
        <ErrorBoundary>
          <Thrower error={new Error('boom')} />
        </ErrorBoundary>
      </Suspense>,
    )

    expect(screen.getByRole('heading', { name: 'Something went wrong' })).toBeInTheDocument()
    expect(screen.queryByText(/site may have been updated/)).not.toBeInTheDocument()
  })
})

describe('vercel.json SPA rewrite', () => {
  const config = vercelConfig
  const spaRewrite = config.rewrites.find((rewrite) => rewrite.destination === '/index.html')
  if (!spaRewrite) throw new Error('vercel.json has no SPA rewrite')
  const matches = (path: string) => new RegExp(`^${spaRewrite.source}$`).test(path)

  it('serves index.html for app routes', () => {
    expect(matches('/')).toBe(true)
    expect(matches('/review')).toBe(true)
    expect(matches('/season-1/player/seb')).toBe(true)
  })

  it('lets missing assets and API routes 404 instead of returning HTML', () => {
    expect(matches('/assets/ReviewPage-abc123.js')).toBe(false)
    expect(matches('/api/players')).toBe(false)
  })
})
