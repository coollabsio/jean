import { useLayoutEffect } from 'react'
import { holdAppLoader } from '@/lib/app-loader'

/**
 * Shows the app's one loading screen while mounted (see lib/app-loader).
 * `onTop` puts it above modals, for overlays on a mounted view.
 */
export function JeanLoadingScreen({ onTop = false }: { onTop?: boolean }) {
  useLayoutEffect(() => holdAppLoader(onTop), [onTop])
  return null
}
