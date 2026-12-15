/**
 * Tells every connected machine that someone is at this desktop or web
 * client (`report_desktop_activity`), so a machine holds back phone pushes
 * while the user is here (push_away_minutes, internal/push).
 *
 * Only real input counts (keys, pointer, scroll, touch), and only while the
 * window has focus: a focused window with nobody at it is "away". The report
 * goes at most once a minute, so the machine sees activity up to a minute
 * late. The phone app and phone-sized browsers do not report: the phone app
 * has its own presence.
 */
import { logger } from '@/lib/logger'
import { hasLocalMachine } from '@/lib/mobile-shell'
import {
  invokeOnServer,
  serverConnectionManager,
} from '@/lib/server-connections'
import { invoke } from '@/lib/transport'
import { isMobileViewport } from '@/lib/viewport'

export const DESKTOP_ACTIVITY_INTERVAL_MS = 60_000

const INPUT_EVENTS = [
  'keydown',
  'pointerdown',
  'pointermove',
  'wheel',
  'touchstart',
] as const

/** Whether an input at `now` must be reported, given the last report. */
export function shouldReportActivity(
  now: number,
  lastReportAt: number | null
): boolean {
  return (
    lastReportAt === null || now - lastReportAt >= DESKTOP_ACTIVITY_INTERVAL_MS
  )
}

function report(): void {
  const calls: Promise<unknown>[] = []
  for (const server of serverConnectionManager.getSnapshot().values()) {
    if (server.status === 'online') {
      calls.push(invokeOnServer(server.serverId, 'report_desktop_activity', {}))
    }
  }
  if (hasLocalMachine()) calls.push(invoke('report_desktop_activity', {}))
  // Older machines answer "Unknown command": they have no pushes to hold back.
  void Promise.allSettled(calls).then(results => {
    for (const r of results) {
      if (r.status === 'rejected') {
        logger.debug('Desktop activity report failed', { error: r.reason })
      }
    }
  })
}

/** Starts reporting input activity; returns its stop function. */
export function startDesktopActivityReporting(): () => void {
  let lastReportAt: number | null = null
  const onInput = () => {
    // A phone-sized browser is not "at the computer".
    if (!document.hasFocus() || isMobileViewport()) return
    const now = Date.now()
    if (!shouldReportActivity(now, lastReportAt)) return
    lastReportAt = now
    report()
  }
  for (const event of INPUT_EVENTS) {
    window.addEventListener(event, onInput, { capture: true, passive: true })
  }
  return () => {
    for (const event of INPUT_EVENTS) {
      window.removeEventListener(event, onInput, { capture: true })
    }
  }
}
