import { act, renderHook } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { clearAccessTokenIfMatches } from '../utils/token'
import { useAccessLinkRejected, useWriteAccess } from './useWriteAccess'

describe('useWriteAccess', () => {
  it('reflects stored write access', () => {
    localStorage.setItem('yeetcraft_token', 'shared-key')

    const { result } = renderHook(() => useWriteAccess())

    expect(result.current).toBe(true)
  })

  it('updates when a 401 clears the key', () => {
    localStorage.setItem('yeetcraft_token', 'shared-key')

    const { result } = renderHook(() => useWriteAccess())

    act(() => {
      clearAccessTokenIfMatches('shared-key')
    })

    expect(result.current).toBe(false)
  })

  it('updates when another tab stores or clears the key', () => {
    const { result } = renderHook(() => useWriteAccess())
    expect(result.current).toBe(false)

    act(() => {
      localStorage.setItem('yeetcraft_token', 'shared-key')
      window.dispatchEvent(new StorageEvent('storage', { key: 'yeetcraft_token' }))
    })
    expect(result.current).toBe(true)

    act(() => {
      localStorage.removeItem('yeetcraft_token')
      window.dispatchEvent(new StorageEvent('storage', { key: 'yeetcraft_token' }))
    })
    expect(result.current).toBe(false)
  })
})

describe('useAccessLinkRejected', () => {
  it('turns true when a 401 rejects the stored key', () => {
    localStorage.setItem('yeetcraft_token', 'shared-key')
    const { result } = renderHook(() => useAccessLinkRejected())
    expect(result.current).toBe(false)

    act(() => {
      clearAccessTokenIfMatches('shared-key')
    })

    expect(result.current).toBe(true)
  })

  it('stays false when another tab removes the key', () => {
    localStorage.setItem('yeetcraft_token', 'shared-key')
    const { result } = renderHook(() => useAccessLinkRejected())

    act(() => {
      localStorage.removeItem('yeetcraft_token')
      window.dispatchEvent(new StorageEvent('storage', { key: 'yeetcraft_token' }))
    })

    expect(result.current).toBe(false)
  })
})
