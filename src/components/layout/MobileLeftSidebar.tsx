import { Suspense, lazy, useEffect, useState, type CSSProperties } from 'react'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { SidebarWidthProvider } from './SidebarWidthContext'

const LeftSideBar = lazy(() =>
  import('./LeftSideBar').then(mod => ({
    default: mod.LeftSideBar,
  }))
)

/** Real drawer width in px, so sidebar content can size itself correctly. */
function useDrawerWidth() {
  const [width, setWidth] = useState(() => window.innerWidth)

  useEffect(() => {
    const onResize = () => setWidth(window.innerWidth)
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])

  return width
}

interface MobileLeftSidebarProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  isDragging?: boolean
  dragOffset?: number
  dragTransition?: string
}

/**
 * Mobile left sidebar as an overlay drawer.
 * Full screen; does not shift the main layout. The sidebar's own close button closes it.
 */
export function MobileLeftSidebar({
  open,
  onOpenChange,
  isDragging = false,
  dragOffset = 0,
  dragTransition = '',
}: MobileLeftSidebarProps) {
  const [openedByDrag, setOpenedByDrag] = useState(false)
  const width = useDrawerWidth()

  // Adjusted during render so the open animation is suppressed on the same
  // frame the drag starts.
  if (isDragging) {
    if (!openedByDrag) setOpenedByDrag(true)
  } else if (!open && openedByDrag) {
    setOpenedByDrag(false)
  }

  return (
    <Sheet
      open={open || isDragging}
      onOpenChange={nextOpen => {
        if (!isDragging) onOpenChange(nextOpen)
      }}
    >
      <SheetContent
        side="left"
        showCloseButton={false}
        // Don't autofocus the first tree control (Expand all) — that opens its
        // tooltip on focus when the drawer slides in on mobile.
        onOpenAutoFocus={e => e.preventDefault()}
        // Full screen; the sidebar's close button closes it.
        className="bg-sidebar text-sidebar-foreground h-dvh w-screen max-w-none gap-0 border-0 p-0 sm:max-w-none"
        style={
          {
            ...(isDragging
              ? {
                  transform: `translate3d(min(0px, calc(-100% + ${dragOffset}px)), 0, 0)`,
                  transition: dragTransition || 'none',
                  willChange: 'transform',
                }
              : {}),
            ...(isDragging || (open && openedByDrag)
              ? { animation: 'none' }
              : {}),
          } as CSSProperties
        }
        data-testid="mobile-left-sidebar"
        data-swipe-dragging={isDragging}
      >
        <SheetHeader className="sr-only">
          <SheetTitle>Projects</SheetTitle>
          <SheetDescription>
            Navigate projects and worktrees.
          </SheetDescription>
        </SheetHeader>
        <SidebarWidthProvider value={width}>
          <div className="h-full w-full overflow-hidden pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]">
            <Suspense fallback={null}>
              <LeftSideBar />
            </Suspense>
          </div>
        </SidebarWidthProvider>
      </SheetContent>
    </Sheet>
  )
}
