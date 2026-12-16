import { nativeInvoke } from '@/lib/native-bridge'
import { isJeanMobileShell } from '@/lib/mobile-shell'

/** The CSS colour as `#rrggbb` (themes use oklch, which MyGo cannot parse). */
function toHex(colour: string): string | null {
  const ctx = document.createElement('canvas').getContext('2d')
  if (!ctx) return null
  ctx.fillStyle = colour
  ctx.fillRect(0, 0, 1, 1)
  const [r = 0, g = 0, b = 0] = ctx.getImageData(0, 0, 1, 1).data
  return '#' + [r, g, b].map(v => v.toString(16).padStart(2, '0')).join('')
}

/**
 * In the phone app, gives the native web view the theme's background and the
 * status bar icons that suit it. iOS 26 shows the web view's background, not
 * the page, behind the status bar.
 */
export function syncMobileTheme(root: HTMLElement, dark: boolean): void {
  if (!isJeanMobileShell()) return
  const background = getComputedStyle(root)
    .getPropertyValue('--background')
    .trim()
  const hex = background && toHex(background)
  if (!hex) return
  nativeInvoke('set_mobile_theme', { background: hex, dark }).catch(err =>
    console.warn('set_mobile_theme failed', err)
  )
}
