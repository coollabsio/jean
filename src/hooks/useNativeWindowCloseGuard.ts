import { useEffect } from 'react'
import { isNativeApp } from '@/lib/environment'
import { logger } from '@/lib/logger'
import { onWindowCloseRequested } from '@/lib/native-window'

/**
 * Register a production-only close guard that always finishes quit via
 * `destroyAppWindow()`. Must live at App root so it stays active during
 * preloading overlays (when MainWindow is unmounted) and while reconnecting
 * to a server.
 *
 * While the guard is registered, the Go side keeps every close request
 * (title bar, Cmd+Q, menu) open and asks this handler instead.
 */
export function useNativeWindowCloseGuard(): void {
  useEffect(() => {
    // Dev mode allows immediate quit without confirmation.
    if (import.meta.env.DEV) return
    if (!isNativeApp()) return

    let unlisten: (() => void) | null = null
    let cleaned = false

    onWindowCloseRequested(async () => {
      try {
        const { checkHasRunningSessions, destroyAppWindow } =
          await import('@/lib/window-close')
        if (await checkHasRunningSessions()) {
          window.dispatchEvent(new CustomEvent('quit-confirmation-requested'))
          return
        }
        await destroyAppWindow()
      } catch (error) {
        logger.error('Failed to handle close request', { error })
        try {
          const { destroyAppWindow } = await import('@/lib/window-close')
          await destroyAppWindow()
        } catch (destroyError) {
          logger.error('Failed to destroy window after close error', {
            error: destroyError,
          })
        }
      }
    })
      .then(fn => {
        if (cleaned) fn()
        else unlisten = fn
      })
      .catch(error => {
        logger.error('Failed to setup close listener', { error })
      })

    return () => {
      cleaned = true
      unlisten?.()
    }
  }, [])
}
