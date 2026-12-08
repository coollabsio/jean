import { invoke } from '@/lib/transport'
import { isSessionCurrentlyViewed } from '@/lib/session-notifications'
import { isWindowActive, onWindowActivated } from '@/lib/native-window'

/** Sessions that finished on screen while this window had no focus. */
const pendingUntilFocus = new Set<string>()
let stopWaitingForFocus: (() => void) | null = null

/** Set last_opened_at so the session leaves the unread list. */
export function markSessionOpened(sessionId: string): void {
  invoke('set_session_last_opened', { sessionId })
    .then(() => window.dispatchEvent(new CustomEvent('session-opened')))
    .catch(() => undefined)
}

function flushPendingUntilFocus(): void {
  stopWaitingForFocus?.()
  stopWaitingForFocus = null
  for (const sessionId of pendingUntilFocus) {
    if (isSessionCurrentlyViewed(sessionId)) markSessionOpened(sessionId)
  }
  pendingUntilFocus.clear()
}

/**
 * Mark a session read after its run ends while it is open in this window.
 *
 * An open modal is not proof that the user saw the result: the window can be
 * in the background (another app, another browser tab, or another Jean client
 * the user is looking at). Marking read then hides the session from the unread
 * indicator on every client. So only mark read when the window is active;
 * otherwise wait until it is and check that the session is still on screen.
 */
export function markSessionOpenedWhenSeen(sessionId: string): void {
  if (isWindowActive()) {
    markSessionOpened(sessionId)
    return
  }
  stopWaitingForFocus ??= onWindowActivated(flushPendingUntilFocus)
  pendingUntilFocus.add(sessionId)
}
