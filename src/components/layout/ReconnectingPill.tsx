import { useEffect, useState } from 'react'
import { Loader2 } from '@/components/icons/reicon'

/** A reconnect that ends before this shows nothing, so a quick resume does
 *  not flash the sign. */
export const RECONNECTING_PILL_DELAY_MS = 400

/**
 * A small "Reconnecting" sign at the top of a phone screen. The page keeps
 * the last data under it, instead of a full-screen loading screen. With
 * `syncing`, the socket is back and the page loads what changed in the gap.
 */
export function ReconnectingPill({
  name,
  onRetry,
  syncing = false,
}: {
  name?: string
  onRetry?: () => void
  syncing?: boolean
}) {
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setVisible(true), RECONNECTING_PILL_DELAY_MS)
    return () => clearTimeout(timer)
  }, [])
  if (!visible) return null

  const label = syncing
    ? name
      ? `Syncing with ${name}…`
      : 'Syncing…'
    : name
      ? `Reconnecting to ${name}…`
      : 'Reconnecting…'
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
