import { useEffect } from 'react'
import { dragHasFiles } from '@/lib/drag-drop-utils'

/**
 * Global safety net for file drops.
 *
 * The desktop window leaves file drops to the page (so the browser
 * DataTransfer API works for chat image drops), and a browser tab does the
 * same. Neither stops the webview from navigating to a dropped file, so any
 * view WITHOUT its own drop handler
 * (terminal, settings, dashboard, onboarding…) would otherwise let a stray
 * image drop open it fullscreen as `file://`, locking the whole window.
 *
 * This catch-all calls `preventDefault()` on `dragover`/`drop` for file drags
 * so the webview can never navigate. It NEVER calls `stopPropagation`, so
 * view-specific handlers (chat image drop, terminal drop) still receive and
 * process the event normally.
 */
export function usePreventFileDropNavigation(): void {
  useEffect(() => {
    const preventFileDrop = (event: DragEvent) => {
      if (dragHasFiles(event.dataTransfer)) event.preventDefault()
    }

    window.addEventListener('dragover', preventFileDrop)
    window.addEventListener('drop', preventFileDrop)
    return () => {
      window.removeEventListener('dragover', preventFileDrop)
      window.removeEventListener('drop', preventFileDrop)
    }
  }, [])
}
