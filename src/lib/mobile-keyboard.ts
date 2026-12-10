/**
 * iOS soft-keyboard helpers (iPhone app and mobile Safari web access).
 *
 * iOS does not shrink the layout viewport when the keyboard opens, so a
 * full-height layout keeps the chat input under the keyboard. iOS also opens
 * the keyboard only for a focus() call made during a user tap, so an input
 * that mounts after an async step (a new session) cannot open it.
 */

const INSET_VAR = '--keyboard-inset'

/** Height of the soft keyboard over the layout viewport, in CSS pixels. */
export function measureKeyboardInset(
  layoutHeight: number,
  visualHeight: number
): number {
  const inset = Math.round(layoutHeight - visualHeight)
  // Ignore small differences (pinch zoom rounding, toolbar animation).
  return inset > 40 ? inset : 0
}

/**
 * Keeps `--keyboard-inset` on <html> equal to the keyboard height (and
 * `data-keyboard-open` set while it shows), so the app shell can stop above
 * the keyboard. Returns a cleanup function.
 */
export function trackKeyboardInset(): () => void {
  const vv = window.visualViewport
  if (!vv) return () => undefined

  const root = document.documentElement
  let current = -1
  const update = () => {
    const inset = measureKeyboardInset(window.innerHeight, vv.height)
    if (inset !== current) {
      current = inset
      root.style.setProperty(INSET_VAR, `${inset}px`)
      root.toggleAttribute('data-keyboard-open', inset > 0)
    }
    // iOS pans the page to show the focused input. The shell is now short
    // enough to show it, so undo the pan; else the top bar moves off screen.
    if (inset > 0 && (window.scrollY !== 0 || vv.offsetTop !== 0)) {
      window.scrollTo(0, 0)
    }
  }

  update()
  vv.addEventListener('resize', update)
  vv.addEventListener('scroll', update)
  return () => {
    vv.removeEventListener('resize', update)
    vv.removeEventListener('scroll', update)
    root.style.removeProperty(INSET_VAR)
    root.removeAttribute('data-keyboard-open')
  }
}

let proxy: HTMLTextAreaElement | null = null
let proxyTimer: ReturnType<typeof setTimeout> | null = null
let focusRequested = false

function removeProxy(): void {
  if (proxyTimer) clearTimeout(proxyTimer)
  proxyTimer = null
  proxy?.remove()
  proxy = null
}

/**
 * Call synchronously in a tap handler before an input mounts. It focuses a
 * hidden textarea so iOS opens the keyboard now, and asks the next chat input
 * to take the focus (see `takeChatInputFocusRequest`). iOS keeps the keyboard
 * open when focus then moves to the real input.
 */
export function primeKeyboardForChatInput(): void {
  focusRequested = true
  if (!proxy) {
    proxy = document.createElement('textarea')
    proxy.setAttribute('aria-hidden', 'true')
    proxy.tabIndex = -1
    // 16px stops iOS from zooming in on focus.
    proxy.style.cssText =
      'position:fixed;top:0;left:0;width:1px;height:1px;opacity:0;font-size:16px;border:0;padding:0;pointer-events:none;'
    proxy.addEventListener('blur', removeProxy)
    document.body.appendChild(proxy)
  }
  proxy.focus({ preventScroll: true })
  // If no chat input takes the focus (creation failed), close the keyboard.
  if (proxyTimer) clearTimeout(proxyTimer)
  proxyTimer = setTimeout(() => {
    focusRequested = false
    proxy?.blur()
    removeProxy()
  }, 5000)
}

/** True once after `primeKeyboardForChatInput`: the chat input should focus. */
export function takeChatInputFocusRequest(): boolean {
  const requested = focusRequested
  focusRequested = false
  return requested
}
