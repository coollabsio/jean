import { useEffect, useState } from 'react'

/**
 * True while the refetch that started when `sessionId` opened with cached
 * messages is still running, and only after it has run for `delayMs`.
 * Later background refetches of the same session (cache invalidation after a
 * turn, a reconnect) never turn it on. Each session gets its own delay.
 */
export function useSessionOpenSync(
  sessionId: string | null,
  isRefetchingCached: boolean,
  delayMs: number
): boolean {
  // Which session is waiting for its opening refetch. Derived during render
  // so a session switch never shows the previous session's state.
  const [opening, setOpening] = useState({
    sessionId,
    pending: isRefetchingCached,
  })
  let pending = opening.pending
  if (opening.sessionId !== sessionId) {
    pending = isRefetchingCached
    setOpening({ sessionId, pending })
  } else if (pending && !isRefetchingCached) {
    pending = false
    setOpening({ sessionId, pending })
  }

  const [elapsedFor, setElapsedFor] = useState<string | null>(null)
  useEffect(() => {
    if (!pending || !sessionId) return
    const timer = setTimeout(() => setElapsedFor(sessionId), delayMs)
    return () => {
      clearTimeout(timer)
      setElapsedFor(null)
    }
  }, [pending, sessionId, delayMs])

  return pending && sessionId !== null && elapsedFor === sessionId
}
