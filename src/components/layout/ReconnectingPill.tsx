import { useEffect, useState } from 'react'
import { Loader2 } from '@/components/icons/reicon'

/** Most reconnects after a resume end before this, and then nothing shows. */
export const RECONNECTING_PILL_DELAY_MS = 1500

/**
 * A small "Reconnecting" sign at the top of a phone screen. The page keeps
 * the last data under it, instead of a full-screen loading screen.
 */
export function ReconnectingPill({
  name,
  onRetry,
}: {
  name?: string
  onRetry?: () => void
}) {
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setVisible(true), RECONNECTING_PILL_DELAY_MS)
    return () => clearTimeout(timer)
  }, [])
  if (!visible) return null

  const label = name ? `Reconnecting to ${name}…` : 'Reconnecting…'
  return (
    // z-[120] sits above dialogs and the session modal, as the loader did.
    <div
      className="pointer-events-none fixed inset-x-0 z-[120] flex justify-center px-4 font-sans"
      style={{ top: 'calc(env(safe-area-inset-top) + 8px)' }}
    >
      <button
        type="button"
        role="status"
        data-testid="reconnecting-pill"
        onClick={onRetry}
        disabled={!onRetry}
        className="pointer-events-auto flex max-w-full items-center gap-2 rounded-full border bg-popover/95 px-3 py-1.5 text-xs text-popover-foreground shadow-md backdrop-blur"
      >
        <Loader2 className="size-3.5 shrink-0 animate-spin text-muted-foreground" />
        <span className="truncate">{label}</span>
        {onRetry && (
          <span className="shrink-0 text-muted-foreground">Retry</span>
        )}
      </button>
    </div>
  )
}
