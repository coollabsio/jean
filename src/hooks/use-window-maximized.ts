import { useEffect, useState } from 'react'
import { isLinux, isWindows } from '@/lib/platform'
import { isNativeApp } from '@/lib/environment'
import {
  isWindowMaximized,
  onWindowMaximizedChanged,
} from '@/lib/native-window'

/**
 * Hook to track whether the current window is maximized.
 * Useful for adjusting UI elements like border radius when maximized.
 *
 * Only relevant for the native window on Windows and Linux — returns false in web mode.
 */
export function useWindowMaximized() {
  const [isMaximized, setIsMaximized] = useState(false)

  useEffect(() => {
    if ((!isWindows && !isLinux) || !isNativeApp()) return

    let unlisten: (() => void) | null = null
    let cancelled = false

    isWindowMaximized()
      .then(maximized => {
        if (!cancelled) setIsMaximized(maximized)
      })
      .catch(() => undefined)

    onWindowMaximizedChanged(setIsMaximized)
      .then(fn => {
        if (cancelled) fn()
        else unlisten = fn
      })
      .catch(() => undefined)

    return () => {
      cancelled = true
      unlisten?.()
    }
  }, [])

  return isMaximized
}
