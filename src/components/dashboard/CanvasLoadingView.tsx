import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { Skeleton } from '@/components/ui/skeleton'
import { JeanLoadingScreen } from '@/components/shared/JeanLoadingScreen'
import { isAppStarting } from '@/lib/app-loader'

/** Fast loads finish before this, so they show no loader at all. */
const SHOW_DELAY_MS = 200

/**
 * Loading state of the project canvas. It fills only the canvas area, so the
 * sidebar and title bar stay in place when you change projects. At startup it
 * keeps the full-screen Jean logo instead.
 */
export function CanvasLoadingView({
  projectName,
  titleBarNameSlot,
  skeleton = true,
}: {
  projectName: string
  titleBarNameSlot: HTMLElement | null
  /** False keeps the area empty, e.g. while a session reopens over it. */
  skeleton?: boolean
}) {
  const [startup] = useState(isAppStarting)
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    const timer = setTimeout(() => setVisible(true), SHOW_DELAY_MS)
    return () => clearTimeout(timer)
  }, [])

  if (startup) return <JeanLoadingScreen />

  return (
    <div className="flex h-full flex-col" aria-busy="true">
      {titleBarNameSlot &&
        createPortal(
          <h2 className="truncate text-sm font-medium">{projectName}</h2>,
          titleBarNameSlot
        )}
      {skeleton && visible && (
        <div
          role="status"
          aria-label="Loading worktrees"
          className="space-y-1 p-4"
        >
          {[0, 1, 2, 3, 4].map(i => (
            <Skeleton key={i} className="h-9 w-full opacity-60" />
          ))}
        </div>
      )}
    </div>
  )
}
