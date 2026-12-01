import resolveConfig from 'tailwindcss/resolveConfig'
import { describe, expect, it } from 'vitest'
// @ts-expect-error -- tailwind.config.js is plain JS without type declarations
import tailwindConfig from '../../tailwind.config.js'
import { colorThemes, type ThemeName } from './colors'

function channelToLinear(channel: number): number {
  const value = channel / 255
  return value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4
}

function relativeLuminance(hex: string): number {
  const match = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex)
  if (!match) throw new Error(`Expected #RRGGBB, got ${hex}`)
  const [r, g, b] = match.slice(1).map((part) => channelToLinear(Number.parseInt(part, 16)))
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

function contrastRatio(foreground: string, background: string): number {
  const [light, dark] = [relativeLuminance(foreground), relativeLuminance(background)].sort(
    (a, b) => b - a,
  )
  return (light + 0.05) / (dark + 0.05)
}

const THEMES: ThemeName[] = ['daytime', 'midnight']

describe('theme accent colours', () => {
  it.each(THEMES)('%s accent text meets WCAG AA (4.5:1) on every surface', (theme) => {
    const colors = colorThemes[theme]
    const surfaces = [
      colors.background.default,
      colors.surface.base,
      colors.surface.section,
      colors.surface.secondary,
    ]

    for (const surface of surfaces) {
      expect(contrastRatio(colors.accent.primaryText, surface)).toBeGreaterThanOrEqual(4.5)
    }
  })

  it.each(THEMES)('%s text on an accent-primary fill meets WCAG AA (4.5:1)', (theme) => {
    const colors = colorThemes[theme]
    expect(contrastRatio(colors.accent.onPrimary, colors.accent.primary)).toBeGreaterThanOrEqual(
      4.5,
    )
  })

  it('reuses existing palette colours for text on the accent fill', () => {
    expect(colorThemes.daytime.accent.onPrimary).toBe(colorThemes.daytime.background.default)
    expect(colorThemes.midnight.accent.onPrimary).toBe(colorThemes.midnight.text.primary)
  })

  it('keeps the Midnight fill/border accent unchanged', () => {
    expect(colorThemes.midnight.accent.primary).toBe('#9333EA')
  })

  it('maps text-accent-primary to the text token and other utilities to the fill token', () => {
    const { theme } = resolveConfig(tailwindConfig)
    const textAccent = (theme.textColor as Record<string, Record<string, string>>).accent
    const borderAccent = (theme.borderColor as Record<string, Record<string, string>>).accent
    const bgAccent = (theme.backgroundColor as Record<string, Record<string, string>>).accent

    expect(textAccent.primary).toBe('var(--color-accent-primary-text)')
    expect(textAccent['on-primary']).toBe('var(--color-accent-on-primary)')
    expect(textAccent.secondary).toBe('var(--color-accent-secondary)')
    expect(borderAccent.primary).toBe('var(--color-accent-primary)')
    expect(bgAccent.primary).toBe('var(--color-accent-primary)')
  })
})
