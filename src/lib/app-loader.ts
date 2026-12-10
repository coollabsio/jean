/**
 * The startup loading screen: the Jean logo, as on the iOS launch screen.
 * index.html paints it before the bundle loads; a JeanLoadingScreen mounted
 * before it first hides only holds it open. Startup goes through several
 * loading states one after another (preload, project restore, session
 * restore). They all share this one element, and it hides only after no
 * holder is left for HIDE_DELAY_MS, so the screen does not blink between
 * them. Once it has hidden, startup is over: later loading states (switching
 * projects) show their own screen, unless they ask for the logo (reconnecting).
 */

const ID = 'jean-loader'
const HIDE_DELAY_MS = 200

// The boot hold keeps the screen up until React has rendered once.
let holders = 1
let onTopHolders = 0
let hideTimer: ReturnType<typeof setTimeout> | undefined
let startupDone = false

/** True until the startup loading screen first hides. */
export function isAppStarting(): boolean {
  return !startupDone
}

function element(): HTMLElement {
  let el = document.getElementById(ID)
  if (!el) {
    el = document.createElement('div')
    el.id = ID
    el.setAttribute('role', 'status')
    el.setAttribute('aria-label', 'Loading')
    el.innerHTML = '<img src="/logo.png" alt="" />'
    document.body.appendChild(el)
  }
  return el
}

function update() {
  const el = element()
  el.classList.toggle('jean-loader-on-top', onTopHolders > 0)
  if (holders > 0) {
    clearTimeout(hideTimer)
    hideTimer = undefined
    el.hidden = false
    return
  }
  hideTimer ??= setTimeout(() => {
    hideTimer = undefined
    if (holders === 0) {
      element().hidden = true
      startupDone = true
    }
  }, HIDE_DELAY_MS)
}

/** Shows the loading screen until the returned function is called. */
export function holdAppLoader(onTop = false): () => void {
  holders++
  if (onTop) onTopHolders++
  update()
  let released = false
  return () => {
    if (released) return
    released = true
    holders--
    if (onTop) onTopHolders--
    update()
  }
}

/** Ends the boot hold. Call once, after the first React render. */
export const releaseBootLoader: () => void = (() => {
  let released = false
  return () => {
    if (released) return
    released = true
    holders--
    update()
  }
})()
