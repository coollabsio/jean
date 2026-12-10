/**
 * Jean's phone app (mobile/) runs the native frontend with a phone core and
 * no local machine: every machine is a remote Jean server. The app marks its
 * user agent.
 */
const MOBILE_SHELL_UA = /\bJeanMobile\//

/** True when this page runs inside Jean's phone app. */
export function isJeanMobileShell(): boolean {
  return (
    typeof navigator !== 'undefined' &&
    MOBILE_SHELL_UA.test(navigator.userAgent)
  )
}

/**
 * Whether this app has a local machine (the desktop app's own Jean core). The
 * phone app has none: leave "Local" out of machines, projects and sessions,
 * and skip the jobs that check or clean up the local machine.
 */
export function hasLocalMachine(): boolean {
  return !isJeanMobileShell()
}
