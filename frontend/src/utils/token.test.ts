import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  __resetTokenStoreForTests,
  acceptPendingLinkToken,
  captureTokenFromUrl,
  clearAccessTokenIfMatches,
  dismissPendingLinkToken,
  getAccessToken,
  hasPendingLinkToken,
  hasWriteAccess,
  isAccessTokenRejected,
  subscribeWriteAccess,
} from './token'

function mockLocation(href: string) {
  const url = new URL(href)
  Object.defineProperty(window, 'location', {
    configurable: true,
    writable: true,
    value: { href, search: url.search, hash: url.hash },
  })
}

let replaceState: ReturnType<typeof vi.spyOn>

beforeEach(() => {
  __resetTokenStoreForTests()
  replaceState = vi.spyOn(window.history, 'replaceState').mockImplementation(() => {})
})

afterEach(() => {
  vi.restoreAllMocks()
})

function lastReplacedUrl(): string | undefined {
  const call = replaceState.mock.calls.at(-1)
  return call?.[2] as string | undefined
}

describe('captureTokenFromUrl', () => {
  it('reads the key from #token= and strips the fragment', () => {
    mockLocation('http://example.com/players/seb#token=shared-key')

    captureTokenFromUrl()

    expect(getAccessToken()).toBe('shared-key')
    expect(lastReplacedUrl()).toBe('http://example.com/players/seb')
  })

  it('keeps other fragment params and the query when stripping #token=', () => {
    mockLocation('http://example.com/?tab=held#token=shared-key&x=1')

    captureTokenFromUrl()

    expect(lastReplacedUrl()).toBe('http://example.com/?tab=held#x=1')
  })

  it('still reads legacy ?token= links and strips them', () => {
    mockLocation('http://example.com/?token=shared-key&tab=held')

    captureTokenFromUrl()

    expect(getAccessToken()).toBe('shared-key')
    expect(lastReplacedUrl()).toBe('http://example.com/?tab=held')
  })

  it('prefers the fragment key and strips both forms', () => {
    mockLocation('http://example.com/?token=old-key#token=new-key')

    captureTokenFromUrl()

    expect(getAccessToken()).toBe('new-key')
    expect(lastReplacedUrl()).toBe('http://example.com/')
  })

  it('leaves history alone when the URL has no key', () => {
    mockLocation('http://example.com/?tab=held#section')

    captureTokenFromUrl()

    expect(replaceState).not.toHaveBeenCalled()
    expect(getAccessToken()).toBeNull()
  })

  it('notifies subscribers when the key is adopted', () => {
    mockLocation('http://example.com/#token=shared-key')
    const listener = vi.fn()
    const unsubscribe = subscribeWriteAccess(listener)

    captureTokenFromUrl()

    expect(listener).toHaveBeenCalledWith(true)
    unsubscribe()
  })

  it('adopts a link with the same key as the stored one and clears a rejection', () => {
    localStorage.setItem('yeetcraft_token', 'shared-key')
    localStorage.setItem('yeetcraft_token_rejected', '1')
    mockLocation('http://example.com/#token=shared-key')

    captureTokenFromUrl()

    expect(getAccessToken()).toBe('shared-key')
    expect(hasPendingLinkToken()).toBe(false)
    expect(isAccessTokenRejected()).toBe(false)
  })

  it('does not silently replace a different stored key', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    mockLocation('http://example.com/#token=other-key')

    captureTokenFromUrl()

    expect(getAccessToken()).toBe('current-key')
    expect(hasPendingLinkToken()).toBe(true)
    expect(lastReplacedUrl()).toBe('http://example.com/')
  })

  it('replaces the stored key only after the editor accepts', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    mockLocation('http://example.com/#token=other-key')
    captureTokenFromUrl()

    acceptPendingLinkToken()

    expect(getAccessToken()).toBe('other-key')
    expect(hasPendingLinkToken()).toBe(false)
  })

  it('keeps the stored key when the editor dismisses the link', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    mockLocation('http://example.com/#token=other-key')
    captureTokenFromUrl()

    dismissPendingLinkToken()
    acceptPendingLinkToken()

    expect(getAccessToken()).toBe('current-key')
    expect(hasPendingLinkToken()).toBe(false)
  })

  it('strips the URL even when storage throws, and keeps access in memory', () => {
    vi.spyOn(localStorage, 'getItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })
    vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new DOMException('blocked', 'SecurityError')
    })
    mockLocation('http://example.com/#token=shared-key')

    expect(() => captureTokenFromUrl()).not.toThrow()

    expect(lastReplacedUrl()).toBe('http://example.com/')
    expect(getAccessToken()).toBe('shared-key')
    expect(hasWriteAccess()).toBe(true)
  })

  it('still removes a rejected key from storage when another write fails', () => {
    localStorage.setItem('yeetcraft_token', 'old-key')
    vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })

    clearAccessTokenIfMatches('old-key')

    expect(localStorage.getItem('yeetcraft_token')).toBeNull()
    expect(getAccessToken()).toBeNull()
  })

  it('adopts the key in memory when saving fails but reading works', () => {
    vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new DOMException('quota 0', 'QuotaExceededError')
    })
    mockLocation('http://example.com/#token=shared-key')

    captureTokenFromUrl()

    expect(localStorage.getItem('yeetcraft_token')).toBeNull()
    expect(getAccessToken()).toBe('shared-key')
    expect(hasWriteAccess()).toBe(true)
  })

  it('replaces the saved key in memory on accept when saving fails', () => {
    localStorage.setItem('yeetcraft_token', 'current-key')
    vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    mockLocation('http://example.com/#token=other-key')
    captureTokenFromUrl()

    acceptPendingLinkToken()

    expect(getAccessToken()).toBe('other-key')
    // The replaced key must not come back on reload.
    expect(localStorage.getItem('yeetcraft_token')).toBeNull()
  })

  it('follows another tab that saved a key after this tab fell back to memory', () => {
    const setItem = vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    mockLocation('http://example.com/#token=memory-key')
    captureTokenFromUrl()
    setItem.mockRestore()

    localStorage.setItem('yeetcraft_token', 'other-tab-key')
    window.dispatchEvent(new StorageEvent('storage', { key: 'yeetcraft_token' }))

    expect(getAccessToken()).toBe('other-tab-key')
  })

  it('strips the URL even when reading it throws', () => {
    Object.defineProperty(window, 'location', {
      configurable: true,
      writable: true,
      value: {
        href: 'http://example.com/#token=shared-key',
        search: '',
        get hash(): string {
          throw new Error('boom')
        },
      },
    })

    expect(() => captureTokenFromUrl()).toThrow('boom')
    expect(lastReplacedUrl()).toBe('http://example.com/')
  })
})

describe('hashchange', () => {
  it('captures and strips a #token= opened in an already loaded tab', () => {
    mockLocation('http://example.com/players/seb#token=shared-key')

    window.dispatchEvent(new HashChangeEvent('hashchange'))

    expect(getAccessToken()).toBe('shared-key')
    expect(lastReplacedUrl()).toBe('http://example.com/players/seb')
  })

  it('ignores fragment changes without a key', () => {
    mockLocation('http://example.com/players/seb#section')

    window.dispatchEvent(new HashChangeEvent('hashchange'))

    expect(replaceState).not.toHaveBeenCalled()
  })
})

describe('stored key', () => {
  it('reports write access from stored token', () => {
    localStorage.setItem('yeetcraft_token', 'shared-key')

    expect(hasWriteAccess()).toBe(true)
  })

  it('exposes no unconditional clear: a 401 must go through clearAccessTokenIfMatches', async () => {
    const tokenModule = await import('./token')

    expect('clearAccessToken' in tokenModule).toBe(false)
  })

  it('clears the key on a 401 only when it is the key that was sent', () => {
    localStorage.setItem('yeetcraft_token', 'new-key')

    clearAccessTokenIfMatches('old-key')

    expect(getAccessToken()).toBe('new-key')
    expect(isAccessTokenRejected()).toBe(false)
  })

  it('records the rejection when the sent key is cleared', () => {
    localStorage.setItem('yeetcraft_token', 'old-key')
    const listener = vi.fn()
    const unsubscribe = subscribeWriteAccess(listener)

    clearAccessTokenIfMatches('old-key')

    expect(getAccessToken()).toBeNull()
    expect(isAccessTokenRejected()).toBe(true)
    expect(listener).toHaveBeenCalledWith(false)
    unsubscribe()
  })

  it('notifies subscribers when another tab changes the key', () => {
    const listener = vi.fn()
    const unsubscribe = subscribeWriteAccess(listener)

    localStorage.setItem('yeetcraft_token', 'shared-key')
    window.dispatchEvent(new StorageEvent('storage', { key: 'yeetcraft_token' }))
    expect(listener).toHaveBeenLastCalledWith(true)

    localStorage.removeItem('yeetcraft_token')
    window.dispatchEvent(new StorageEvent('storage', { key: null }))
    expect(listener).toHaveBeenLastCalledWith(false)

    listener.mockClear()
    window.dispatchEvent(new StorageEvent('storage', { key: 'yeetcraft-theme' }))
    expect(listener).not.toHaveBeenCalled()
    unsubscribe()
  })
})
