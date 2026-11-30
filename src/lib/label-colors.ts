import type { CSSProperties } from 'react'

// Label color utilities

/** Colors that need black text for contrast (light backgrounds) */
export const LABEL_CONTRAST_LIGHT_COLORS = [
  '#eab308', // Yellow
  '#22c55e', // Green
  '#3b82f6', // Blue
  '#06b6d4', // Cyan
  '#84cc16', // Lime
  '#f97316', // Orange
]

/**
 * Get the appropriate text color (black or white) for a label background color.
 * Uses white text for better visibility on most colors.
 */
export function getLabelTextColor(bgColor: string): 'black' | 'white' {
  return LABEL_CONTRAST_LIGHT_COLORS.includes(bgColor) ? 'black' : 'white'
}

/**
 * Style for a tinted label pill (GitHub, Linear) from the label's own colour.
 * The text mixes the label colour into `--foreground`, which keeps WCAG
 * contrast on every surface and selected row; the raw colour (for example
 * GitHub's dark red `b60205`) is often unreadable on dark or tinted rows.
 * Accepts `#rrggbb` or GitHub's bare `rrggbb`.
 */
export function labelPillStyle(color: string): CSSProperties {
  const hex = color.startsWith('#') ? color : `#${color}`
  return {
    backgroundColor: `color-mix(in srgb, ${hex} 18%, transparent)`,
    color: `color-mix(in srgb, ${hex} 30%, var(--foreground))`,
    border: `1px solid color-mix(in srgb, ${hex} 45%, transparent)`,
  }
}
