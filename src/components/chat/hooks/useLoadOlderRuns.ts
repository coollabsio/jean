import { useCallback, useEffect, useState, type RefObject } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { loadOlderSessionRuns } from '@/services/chat'

/** Load older runs when the view is this close to the top of the chat. */
const NEAR_TOP_PX = 800

/**
 * Load the session's older runs page by page as the user scrolls to the top.
 * It also loads when the loaded runs do not fill the view, because then the
 * user cannot scroll. `messageCount` re-checks after each page lands.
 */
export function useLoadOlderRuns(
  sessionId: string | null | undefined,
  hasOlderRuns: boolean,
  viewportRef: RefObject<HTMLDivElement | null>,
  messageCount: number
): { loading: boolean; loadOlder: () => void } {
  const queryClient = useQueryClient()
  const [loading, setLoading] = useState(false)

  const loadOlder = useCallback(() => {
    if (!sessionId || !hasOlderRuns) return
    setLoading(true)
    void loadOlderSessionRuns(queryClient, sessionId).finally(() =>
      setLoading(false)
    )
  }, [queryClient, sessionId, hasOlderRuns])

  const loadIfNearTop = useCallback(() => {
    const viewport = viewportRef.current
    if (viewport && viewport.scrollTop <= NEAR_TOP_PX) loadOlder()
  }, [viewportRef, loadOlder])

  useEffect(() => {
    const viewport = viewportRef.current
    if (!viewport || !hasOlderRuns) return
    viewport.addEventListener('scroll', loadIfNearTop, { passive: true })
    return () => viewport.removeEventListener('scroll', loadIfNearTop)
  }, [viewportRef, hasOlderRuns, loadIfNearTop])

  // Check after the scroll position of the open session is restored.
  useEffect(() => {
    if (!hasOlderRuns) return
    const frame = requestAnimationFrame(loadIfNearTop)
    return () => cancelAnimationFrame(frame)
  }, [hasOlderRuns, loadIfNearTop, messageCount])

  return { loading, loadOlder }
}
