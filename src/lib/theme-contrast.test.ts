import { describe, expect, it } from 'vitest'
import type { ThemeColourToken, ThemeColours } from './custom-themes'
import {
  contrastRatio,
  ensureContrast,
  fixThemeContrast,
  type Rgb,
} from './theme-contrast'
import { THEME_PRESETS } from './theme-presets'

const hex = (value: string): Rgb => {
  const n = (i: number) => parseInt(value.slice(i, i + 2), 16)
  return [n(1), n(3), n(5)]
}

const toRgb = (colours: ThemeColours) =>
  Object.fromEntries(
    Object.entries(colours).map(([token, value]) => [token, hex(value)])
  ) as Partial<Record<ThemeColourToken, Rgb>>

describe('contrastRatio', () => {
  it('matches the WCAG reference values', () => {
    expect(contrastRatio([0, 0, 0], [255, 255, 255])).toBeCloseTo(21)
    expect(contrastRatio([119, 119, 119], [255, 255, 255])).toBeCloseTo(4.48, 2)
    expect(contrastRatio([10, 10, 10], [10, 10, 10])).toBe(1)
  })
})

describe('ensureContrast', () => {
  it('keeps a colour that already passes', () => {
    const fg: Rgb = [250, 250, 250]
    expect(ensureContrast(fg, [[[16, 16, 16], 4.5]])).toBe(fg)
  })

  it('lightens text on a dark surface until it passes', () => {
    const bg: Rgb = [40, 20, 60]
    const fixed = ensureContrast([90, 70, 110], [[bg, 4.5]])
    expect(contrastRatio(fixed, bg)).toBeGreaterThanOrEqual(4.5)
    expect(fixed[0]).toBeGreaterThan(90)
  })

  it('darkens text on a light surface until it passes', () => {
    const bg: Rgb = [245, 245, 245]
    const fixed = ensureContrast([170, 170, 170], [[bg, 4.5]])
    expect(contrastRatio(fixed, bg)).toBeGreaterThanOrEqual(4.5)
    expect(fixed[0]).toBeLessThan(170)
  })
})

describe('fixThemeContrast', () => {
  it('fixes muted text and status colours on a saturated accent row', () => {
    const fixes = fixThemeContrast({
      background: hex('#0b0a14'),
      card: hex('#0b0a14'),
      popover: hex('#0b0a14'),
      muted: hex('#1a1726'),
      secondary: hex('#1a1726'),
      accent: hex('#6b2fa0'),
      foreground: hex('#f0f0f0'),
      'muted-foreground': hex('#7a6a99'),
      success: hex('#2f9e44'),
    })
    expect(Object.keys(fixes).sort()).toEqual(['muted-foreground', 'success'])
    const accent = hex('#6b2fa0')
    expect(
      contrastRatio(hex(fixes['muted-foreground'] ?? ''), accent)
    ).toBeGreaterThanOrEqual(4.5)
    expect(
      contrastRatio(hex(fixes.success ?? ''), accent)
    ).toBeGreaterThanOrEqual(3)
  })

  it('fixes a -foreground token against its adjusted base colour', () => {
    const fixes = fixThemeContrast({
      background: hex('#101010'),
      card: hex('#101010'),
      popover: hex('#101010'),
      primary: hex('#202020'),
      'primary-foreground': hex('#303030'),
    })
    const primary = hex(fixes.primary ?? '')
    expect(contrastRatio(primary, hex('#101010'))).toBeGreaterThanOrEqual(3)
    expect(
      contrastRatio(hex(fixes['primary-foreground'] ?? ''), primary)
    ).toBeGreaterThanOrEqual(4.5)
  })
})

describe('THEME_PRESETS contrast', () => {
  const modes = THEME_PRESETS.flatMap(preset =>
    (['light', 'dark'] as const).flatMap(mode => {
      const colours = preset[mode]
      return colours ? [{ name: `${preset.name} ${mode}`, colours }] : []
    })
  )

  // Classic palettes (Solarized, Nord, …) fail some pairs on purpose; the
  // runtime fix must leave every pair passing in one pass.
  it.each(modes)('$name passes WCAG contrast after one fix', ({ colours }) => {
    const fixed = { ...colours, ...fixThemeContrast(toRgb(colours)) }
    expect(fixThemeContrast(toRgb(fixed))).toEqual({})
  })
})
