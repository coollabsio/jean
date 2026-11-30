import type { ThemeColourToken } from './custom-themes'

export type Rgb = readonly [number, number, number]

/** WCAG 2.x relative luminance, 0 (black) to 1 (white). */
export function luminance(rgb: Rgb): number {
  const [r = 0, g = 0, b = 0] = rgb.map(c => {
    const s = c / 255
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** WCAG 2.x contrast ratio, 1 to 21. */
export function contrastRatio(a: Rgb, b: Rgb): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return ((hi ?? 0) + 0.05) / ((lo ?? 0) + 0.05)
}

/** 4.5:1 for text (WCAG 1.4.3), 3:1 for icons, borders and focus rings (1.4.11). */
const TEXT = 4.5
const UI = 3

type Rule = [fg: ThemeColourToken, against: [ThemeColourToken, number][]]

const SURFACES: ThemeColourToken[] = ['background', 'card', 'popover']
const ROWS: ThemeColourToken[] = ['muted', 'accent', 'secondary']
const onAll = (min: number, tokens = [...SURFACES, ...ROWS]) =>
  tokens.map(token => [token, min] as [ThemeColourToken, number])

/**
 * Foreground tokens and the surfaces each one is drawn on. Only the foreground
 * side changes. Order matters: a colour is fixed before its `-foreground` pair
 * (for example `primary` before `primary-foreground`).
 */
const RULES: Rule[] = [
  ['foreground', onAll(TEXT)],
  ['card-foreground', onAll(TEXT, ['card'])],
  ['popover-foreground', onAll(TEXT, ['popover'])],
  ['secondary-foreground', onAll(TEXT, ['secondary'])],
  ['accent-foreground', onAll(TEXT, ['accent'])],
  ['muted-foreground', onAll(TEXT)],
  ['primary', onAll(UI, SURFACES)],
  ['primary-foreground', onAll(TEXT, ['primary'])],
  // Status colours are text on surfaces and icons on selected rows.
  ...(['destructive', 'warning', 'success', 'info', 'merged'] as const).map(
    (token): Rule => [token, [...onAll(TEXT, SURFACES), ...onAll(UI, ROWS)]]
  ),
  ['destructive-foreground', onAll(TEXT, ['destructive'])],
  ['warning-foreground', onAll(TEXT, ['warning'])],
  ['success-foreground', onAll(TEXT, ['success'])],
  ['info-foreground', onAll(TEXT, ['info'])],
  ['ring', onAll(UI, SURFACES)],
  ['sidebar-foreground', onAll(TEXT, ['sidebar', 'sidebar-accent'])],
  ['sidebar-accent-foreground', onAll(TEXT, ['sidebar-accent'])],
  ['sidebar-primary-foreground', onAll(TEXT, ['sidebar-primary'])],
]

const mix = (from: Rgb, to: Rgb, t: number): Rgb =>
  from.map((c, i) => Math.round(c + ((to[i] ?? 0) - c) * t)) as unknown as Rgb

const WHITE: Rgb = [255, 255, 255]
const BLACK: Rgb = [0, 0, 0]

const worst = (fg: Rgb, against: [Rgb, number][]) =>
  Math.min(...against.map(([bg, min]) => contrastRatio(fg, bg) / min))

/**
 * Move `fg` toward white or black, in small steps, until it meets every
 * minimum. Keeps the hue as long as possible. Returns `fg` unchanged when it
 * already passes, and the best attempt when no step passes.
 */
export function ensureContrast(fg: Rgb, against: [Rgb, number][]): Rgb {
  if (against.length === 0 || worst(fg, against) >= 1) return fg
  const steps = (target: Rgb) =>
    Array.from({ length: 20 }, (_, i) => mix(fg, target, (i + 1) / 20))
  const firstPass = (target: Rgb) =>
    steps(target).find(step => worst(step, against) >= 1)
  const toWhite = firstPass(WHITE)
  const toBlack = firstPass(BLACK)
  if (toWhite && toBlack) {
    // Take the direction that changes the colour less.
    const distance = (c: Rgb) =>
      c.reduce((sum, v, i) => sum + Math.abs(v - (fg[i] ?? 0)), 0)
    return distance(toWhite) <= distance(toBlack) ? toWhite : toBlack
  }
  return (
    toWhite ??
    toBlack ??
    (worst(WHITE, against) >= worst(BLACK, against) ? WHITE : BLACK)
  )
}

export const toHex = (rgb: Rgb) =>
  '#' + rgb.map(c => c.toString(16).padStart(2, '0')).join('')

/**
 * Token colours that fail WCAG contrast against their surfaces, with the
 * adjusted colour as `#rrggbb`. Tokens that pass are left out.
 */
export function fixThemeContrast(
  colours: Partial<Record<ThemeColourToken, Rgb>>
): Partial<Record<ThemeColourToken, string>> {
  const resolved = { ...colours }
  const fixes: Partial<Record<ThemeColourToken, string>> = {}
  for (const [token, rules] of RULES) {
    const fg = resolved[token]
    if (!fg) continue
    const against = rules.flatMap(([bg, min]): [Rgb, number][] => {
      const colour = resolved[bg]
      return colour ? [[colour, min]] : []
    })
    const fixed = ensureContrast(fg, against)
    if (fixed !== fg) {
      resolved[token] = fixed
      fixes[token] = toHex(fixed)
    }
  }
  return fixes
}

/**
 * Resolve any CSS colour the browser supports (oklch, hsl, alpha, …) to an
 * opaque RGB, by painting it over `base` on a 1×1 canvas.
 */
function createColourReader() {
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = 1
  let ctx: CanvasRenderingContext2D | null = null
  try {
    ctx = canvas.getContext('2d', { willReadFrequently: true })
  } catch {
    // jsdom without the canvas package throws "not implemented".
  }
  if (!ctx) return undefined
  return (colour: string, base = '#000'): Rgb | undefined => {
    if (!CSS.supports('color', colour)) return undefined
    ctx.clearRect(0, 0, 1, 1)
    ctx.fillStyle = base
    ctx.fillRect(0, 0, 1, 1)
    ctx.fillStyle = colour
    ctx.fillRect(0, 0, 1, 1)
    const [r = 0, g = 0, b = 0] = ctx.getImageData(0, 0, 1, 1).data
    return [r, g, b]
  }
}

const RULE_TOKENS = [
  ...new Set(RULES.flatMap(([fg, against]) => [fg, ...against.map(a => a[0])])),
]

/**
 * Raise contrast for the colours now in effect on `root` (theme overrides plus
 * the built-in palette for tokens the theme leaves out). Fixes are written as
 * inline custom properties, so `applyThemeColours` clears them on the next
 * theme change.
 */
export function applyContrastFixes(root: HTMLElement): void {
  const read = createColourReader()
  if (!read) return
  const style = getComputedStyle(root)
  const value = (token: string) =>
    style.getPropertyValue(`--${token}`).trim() || undefined
  const background = value('background') ?? '#fff'
  const colours: Partial<Record<ThemeColourToken, Rgb>> = {}
  for (const token of RULE_TOKENS) {
    const raw = value(token)
    const rgb = raw && read(raw, background)
    if (rgb) colours[token] = rgb
  }
  for (const [token, colour] of Object.entries(fixThemeContrast(colours))) {
    root.style.setProperty(`--${token}`, colour)
  }
}
