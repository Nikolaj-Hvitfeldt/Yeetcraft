import { act, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ThemeProvider, getInitialTheme, useTheme } from './useTheme'

function wrapper({ children }: { children: ReactNode }) {
  return <ThemeProvider>{children}</ThemeProvider>
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('useTheme storage', () => {
  it('reads and saves the theme in localStorage', () => {
    localStorage.setItem('yeetcraft-theme', 'midnight')

    const { result } = renderHook(() => useTheme(), { wrapper })
    expect(result.current.theme).toBe('midnight')

    act(() => result.current.setTheme('daytime'))

    expect(localStorage.getItem('yeetcraft-theme')).toBe('daytime')
    expect(document.documentElement.getAttribute('data-theme')).toBe('daytime')
  })

  it('falls back to the default and keeps working when storage throws', () => {
    const blocked = () => {
      throw new DOMException('blocked', 'SecurityError')
    }
    vi.spyOn(localStorage, 'getItem').mockImplementation(blocked)
    vi.spyOn(localStorage, 'setItem').mockImplementation(blocked)

    expect(getInitialTheme()).toBe('daytime')

    const { result } = renderHook(() => useTheme(), { wrapper })

    act(() => result.current.setTheme('midnight'))

    expect(result.current.theme).toBe('midnight')
    expect(document.documentElement.getAttribute('data-theme')).toBe('midnight')
    expect(getInitialTheme()).toBe('midnight')
  })
})
