import {
  createContext,
  useContext,
  useState,
  useEffect,
  useCallback,
  createElement,
  type ReactNode,
} from 'react'
import { themeBackgroundImages } from '../assets/background-themes'
import { applyColorTheme, applyGlobalTheme, type ThemeName } from '../themes'

export type Theme = ThemeName

const STORAGE_KEY = 'yeetcraft-theme'
const DEFAULT_THEME: Theme = 'daytime'

export const ThemeContext = createContext<ThemeContextValue | null>(null)

/** In-memory choice used when `localStorage` is blocked or throws. */
let memoryTheme: Theme | null = null

function readStoredTheme(): string | null {
  try {
    return globalThis.localStorage.getItem(STORAGE_KEY)
  } catch {
    return memoryTheme
  }
}

function writeStoredTheme(theme: Theme): void {
  memoryTheme = theme
  try {
    globalThis.localStorage.setItem(STORAGE_KEY, theme)
  } catch {
    // Storage blocked or full: the in-memory choice lasts for this tab.
  }
}

export function getInitialTheme(): Theme {
  if (typeof window === 'undefined') return DEFAULT_THEME
  const stored = readStoredTheme()
  if (stored === 'daytime' || stored === 'midnight') return stored
  return DEFAULT_THEME
}

function applyThemeBackgroundImage(theme: Theme) {
  document.documentElement.style.setProperty(
    '--background-theme-image',
    `url("${themeBackgroundImages[theme]}")`,
  )
}

function applyTheme(theme: Theme) {
  document.documentElement.setAttribute('data-theme', theme)
  applyGlobalTheme()
  applyColorTheme(theme)
  applyThemeBackgroundImage(theme)
}

// Applied at import so the first paint already has the theme. Guarded so a
// failure here can never abort startup (main.tsx still strips the editor link
// and mounts); ThemeProvider applies the theme again on mount.
if (typeof window !== 'undefined') {
  try {
    applyTheme(getInitialTheme())
  } catch {
    // ThemeProvider retries on mount.
  }
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setThemeState] = useState<Theme>(getInitialTheme)

  useEffect(() => {
    applyTheme(theme)
  }, [theme])

  const setTheme = useCallback((t: Theme) => {
    setThemeState(t)
    writeStoredTheme(t)
    applyTheme(t)
  }, [])

  return createElement(ThemeContext.Provider, { value: { theme, setTheme } }, children)
}

export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext)
  if (!ctx) throw new Error('useTheme must be used within a ThemeContext.Provider')
  return ctx
}

interface ThemeContextValue {
  theme: Theme
  setTheme: (theme: Theme) => void
}
