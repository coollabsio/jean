import { Suspense, lazy, useCallback } from 'react'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useUIStore } from '@/store/ui-store'

const RightPanel = lazy(() =>
  import('@/components/layout/RightPanel').then(mod => ({
    default: mod.RightPanel,
  }))
)

interface MobileFileBrowserProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

/**
 * Mobile right panel (files, terminal, browser, scripts) as a right overlay
 * drawer.
 */
export function MobileFileBrowser({
  open,
  onOpenChange,
}: MobileFileBrowserProps) {
  // While a file is open, ignore sheet dismiss (outside tap / focus steal).
  // The file viewer is closed only via its own X; reopening the browser is fine.
  const handleOpenChange = useCallback(
    (next: boolean) => {
      if (!next && useUIStore.getState().viewingFilePath) {
        return
      }
      onOpenChange(next)
    },
    [onOpenChange]
  )

  return (
    <Sheet open={open} onOpenChange={handleOpenChange}>
      <SheetContent
        side="right"
        showCloseButton={false}
        onOpenAutoFocus={e => e.preventDefault()}
        onEscapeKeyDown={e => {
          // Escape belongs to the terminal program, not the drawer
          const target = e.target as HTMLElement | null
          if (target?.closest?.('[data-terminal-root="true"]')) {
            e.preventDefault()
          }
        }}
        onInteractOutside={e => {
          // File viewer dialog sits above this sheet; never treat it as "outside"
          // dismiss for the browser (would race-close both layers on mobile).
          const target = e.target as HTMLElement | null
          if (
            target?.closest?.(
              '[data-slot="dialog-content"], [data-slot="dialog-overlay"], [data-slot="dialog-close"]'
            )
          ) {
            e.preventDefault()
          }
        }}
        // Full screen; the panel's X button closes it.
        className="bg-sidebar text-sidebar-foreground h-dvh w-screen max-w-none gap-0 border-0 p-0 pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)] sm:max-w-none"
        data-testid="mobile-file-browser"
      >
        <SheetHeader className="sr-only">
          <SheetTitle>Right panel</SheetTitle>
          <SheetDescription>
            Files, terminal, browser and scripts for the current worktree
          </SheetDescription>
        </SheetHeader>
        <Suspense fallback={null}>
          <RightPanel />
        </Suspense>
      </SheetContent>
    </Sheet>
  )
}

export default MobileFileBrowser
