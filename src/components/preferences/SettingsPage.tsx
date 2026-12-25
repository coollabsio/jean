import type { ReactNode } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { LinuxWindowControls } from '@/components/titlebar/LinuxWindowControls'
import { isNativeApp } from '@/lib/environment'
import { isClientLinux, isClientMacOS } from '@/lib/platform'
import { cn } from '@/lib/utils'

/**
 * Project-settings shell (no focus trap). Fills the window on desktop and
 * mobile. The content must keep its header below `--safe-area-top`.
 */
export function SettingsPage({
  open,
  onOpenChange,
  onEscapeKeyDown,
  title,
  children,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onEscapeKeyDown?: (event: KeyboardEvent) => void
  title: string
  children: ReactNode
}) {
  const native = isNativeApp()

  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange} modal={false}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Content
          aria-describedby={undefined}
          className={cn(
            'fixed inset-0 z-[70] overflow-hidden bg-background font-sans outline-none',
            native &&
              isClientMacOS &&
              '[&_[data-settings-title]]:pl-[calc(var(--mac-titlebar-action-left-inset)+1rem)]',
            native && isClientLinux && '[&_main>header]:pr-36'
          )}
          onInteractOutside={event => event.preventDefault()}
          onEscapeKeyDown={event => {
            event.stopPropagation()
            if (
              document.querySelector(
                '[data-slot="popover-content"], [data-slot="select-content"]'
              )
            ) {
              event.preventDefault()
              return
            }
            onEscapeKeyDown?.(event)
          }}
        >
          <DialogPrimitive.Title className="sr-only">
            {title}
          </DialogPrimitive.Title>
          {children}
          {native && isClientLinux && (
            <div className="absolute right-0 top-3">
              <LinuxWindowControls />
            </div>
          )}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
