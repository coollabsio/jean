import { useLayoutEffect, useState } from 'react'
import { holdAppLoader, isAppStarting } from '@/lib/app-loader'

/**
 * A full-screen loading screen. During startup, and always with `logo`, it
 * holds the Jean logo screen open (see lib/app-loader); else it shows
 * `message`. `onTop` puts it above modals, for overlays on a mounted view.
 */
export function JeanLoadingScreen({
  message = 'Loading Jean...',
  onTop = false,
  logo = false,
}: {
  message?: string
  onTop?: boolean
  logo?: boolean
}) {
  const [startup] = useState(isAppStarting)
  const showLogo = logo || startup
  useLayoutEffect(() => {
    if (showLogo) return holdAppLoader(onTop)
  }, [showLogo, onTop])
  if (showLogo) return null

  return (
    <div
      className="fixed inset-0 z-[70] flex items-center justify-center bg-background"
      style={onTop ? { zIndex: 120 } : undefined}
    >
      <p
        role="status"
        className="whitespace-nowrap text-[16px] leading-[26px] text-muted-foreground"
        style={{
          fontFamily: 'system-ui, -apple-system, "Segoe UI", sans-serif',
        }}
      >
        {message}
      </p>
    </div>
  )
}
