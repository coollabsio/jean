import * as React from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { XIcon } from '@/components/icons/reicon'

import { cn } from '@/lib/utils'

function Dialog({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Root>) {
  return <DialogPrimitive.Root data-slot="dialog" {...props} />
}

function DialogTrigger({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Trigger>) {
  return <DialogPrimitive.Trigger data-slot="dialog-trigger" {...props} />
}

function DialogPortal({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Portal>) {
  return <DialogPrimitive.Portal data-slot="dialog-portal" {...props} />
}

function DialogClose({
  ...props
}: React.ComponentProps<typeof DialogPrimitive.Close>) {
  return <DialogPrimitive.Close data-slot="dialog-close" {...props} />
}

const DialogOverlay = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Overlay>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Overlay>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Overlay
    ref={ref}
    data-slot="dialog-overlay"
    className={cn(
      'data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 fixed inset-0 z-[70] bg-black/50',
      className
    )}
    {...props}
  />
))
DialogOverlay.displayName = DialogPrimitive.Overlay.displayName

/** True if a popover/select opened after the dialog that holds `target`. */
function hasChildPopupOpen(target: EventTarget | null): boolean {
  const content =
    (target instanceof Element &&
      target.closest('[data-slot="dialog-content"]')) ||
    Array.from(document.querySelectorAll('[data-slot="dialog-content"]')).at(-1)
  return Array.from(
    document.querySelectorAll(
      '[data-slot="popover-content"], [data-slot="select-content"]'
    )
  ).some(
    popup =>
      !content ||
      Boolean(
        content.compareDocumentPosition(popup) &
        Node.DOCUMENT_POSITION_FOLLOWING
      )
  )
}

const DialogContent = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & {
    showCloseButton?: boolean
    preventClose?: boolean
    /** Extra classes for the dimmed overlay (e.g. higher z-index above sheets) */
    overlayClassName?: string
  }
>(
  (
    {
      className,
      children,
      showCloseButton = true,
      preventClose = false,
      overlayClassName,
      ['aria-describedby']: ariaDescribedBy,
      onEscapeKeyDown: onEscapeKeyDownProp,
      onInteractOutside: onInteractOutsideProp,
      onPointerDownOutside: onPointerDownOutsideProp,
      ...props
    },
    ref
  ) => (
    <DialogPortal data-slot="dialog-portal">
      <DialogOverlay className={overlayClassName} />
      <DialogPrimitive.Content
        ref={ref}
        data-slot="dialog-content"
        className={cn(
          'bg-background data-[state=open]:animate-in data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:fade-in-0 data-[state=closed]:zoom-out-95 data-[state=open]:zoom-in-95 fixed inset-0 m-auto z-[70] flex flex-col h-fit max-h-[calc(100%-2*max(1rem,env(safe-area-inset-top),env(safe-area-inset-bottom)))] overflow-y-auto place-self-center w-full max-w-[calc(100%-2rem)] gap-4 rounded-lg border p-6 shadow-lg duration-200 sm:max-w-lg',
          className
        )}
        onEscapeKeyDown={e => {
          // Stop ESC from reaching window-level handlers (e.g. SessionChatModal)
          // Radix listens on document, so stopPropagation prevents bubbling to window
          e.stopPropagation()
          console.log('[ESC-DEBUG] DialogContent onEscapeKeyDown', {
            preventClose,
            hasPopover: !!document.querySelector(
              '[data-slot="popover-content"]'
            ),
            hasSelect: !!document.querySelector('[data-slot="select-content"]'),
            hasCustomHandler: !!onEscapeKeyDownProp,
          })
          if (preventClose) {
            e.preventDefault()
            return
          }
          // Don't close dialog if a child popover/select dropdown is open.
          // A popover that opened this dialog (e.g. a list with a preview
          // button) is not a child, so it must not block ESC.
          if (hasChildPopupOpen(e.target)) {
            console.log('[ESC-DEBUG] DialogContent: BLOCKED (child popup open)')
            e.preventDefault()
            return
          }
          onEscapeKeyDownProp?.(e)
        }}
        onInteractOutside={e => {
          if (preventClose) {
            e.preventDefault()
          }
          onInteractOutsideProp?.(e)
        }}
        onPointerDownOutside={e => {
          const target = e.target as HTMLElement
          if (target?.closest?.('[data-drag-region]')) {
            e.preventDefault()
          }
          if (preventClose) {
            e.preventDefault()
          }
          onPointerDownOutsideProp?.(e)
        }}
        aria-describedby={ariaDescribedBy}
        {...props}
      >
        {children}
        {showCloseButton && (
          <DialogPrimitive.Close
            data-slot="dialog-close"
            className="ring-offset-background focus:ring-ring absolute top-4 right-5 inline-flex h-7 w-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground dark:hover:bg-accent/50 focus:ring-2 focus:ring-offset-2 focus:outline-hidden disabled:pointer-events-none [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4"
          >
            <XIcon />
            <span className="sr-only">Close</span>
          </DialogPrimitive.Close>
        )}
      </DialogPrimitive.Content>
    </DialogPortal>
  )
)
DialogContent.displayName = DialogPrimitive.Content.displayName

function DialogHeader({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="dialog-header"
      className={cn('flex flex-col gap-2 text-center sm:text-left', className)}
      {...props}
    />
  )
}

function DialogFooter({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="dialog-footer"
      className={cn(
        'flex flex-col-reverse gap-2 sm:flex-row sm:justify-end',
        className
      )}
      {...props}
    />
  )
}

const DialogTitle = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Title>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Title>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Title
    ref={ref}
    data-slot="dialog-title"
    className={cn('text-lg leading-none font-semibold', className)}
    {...props}
  />
))
DialogTitle.displayName = DialogPrimitive.Title.displayName

const DialogDescription = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Description>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Description>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Description
    ref={ref}
    data-slot="dialog-description"
    className={cn('text-muted-foreground text-sm', className)}
    {...props}
  />
))
DialogDescription.displayName = DialogPrimitive.Description.displayName

/**
 * Full-screen mobile dialogs: keep the content between the status bar and the
 * home indicator, and fill those strips with the background color.
 * `place-self-stretch` is required: with the base `place-self-center`, WebKit
 * shrinks a fixed box with `height: auto` to its content and centers it.
 */
export const MOBILE_FULLSCREEN_SAFE_AREA_CLASS =
  'max-sm:!top-[env(safe-area-inset-top)] max-sm:!bottom-[env(safe-area-inset-bottom)] max-sm:!h-auto max-sm:!max-h-none max-sm:!place-self-stretch max-sm:shadow-[0_0_0_100vmax_var(--background)]'

/**
 * Preview dialogs (files, images, skills): full screen and solid on mobile,
 * with the close button below the status bar; a centered card from `sm` up.
 */
export const PREVIEW_DIALOG_CONTENT_CLASS =
  '!w-screen !h-dvh !max-w-screen !max-h-none !rounded-none gap-0 sm:gap-4 overflow-hidden border-0 p-0 bg-background sm:!w-[calc(100vw-4rem)] sm:!max-w-[calc(100vw-4rem)] sm:!h-fit sm:max-h-[85vh] sm:!rounded-lg sm:border sm:p-4 sm:bg-background/95 [&>[data-slot=dialog-close]]:top-[calc(env(safe-area-inset-top)+0.5rem)] sm:[&>[data-slot=dialog-close]]:top-4'

/** Preview dialog title row: a divided header below the status bar on mobile. */
export const PREVIEW_DIALOG_HEADER_CLASS =
  'shrink-0 flex min-w-0 items-center gap-2 border-b px-4 pt-[calc(env(safe-area-inset-top)+0.75rem)] pb-3 pr-14 text-sm font-medium sm:border-b-0 sm:p-0 sm:pr-10'

/** Preview dialog scroll body: fills the free height on mobile. */
export const PREVIEW_DIALOG_BODY_CLASS =
  'min-h-0 flex-1 px-4 py-3 sm:h-[calc(85vh-8rem)] sm:flex-none sm:p-0 sm:mt-2'

/** Preview dialog action bar: kept above the home indicator on mobile. */
export const PREVIEW_DIALOG_FOOTER_CLASS =
  'shrink-0 flex items-center gap-1 border-t border-border/50 px-2 pt-2 pb-[calc(env(safe-area-inset-bottom)+0.5rem)] sm:px-0 sm:pb-0'

/** Preview dialog footer action: quiet text button with an icon. */
export const PREVIEW_DIALOG_FOOTER_BUTTON_CLASS =
  'min-h-10 sm:min-h-0 px-3 py-1.5 rounded-md text-muted-foreground hover:text-foreground hover:bg-muted transition-colors flex items-center gap-1.5 text-xs disabled:pointer-events-none disabled:opacity-50'

/** Preview dialog footer primary action (for example Save). */
export const PREVIEW_DIALOG_FOOTER_PRIMARY_BUTTON_CLASS =
  'min-h-10 sm:min-h-0 px-3 py-1.5 rounded-md text-primary-foreground bg-primary hover:bg-primary/90 transition-colors flex items-center gap-1.5 text-xs disabled:pointer-events-none disabled:opacity-50'

export {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogOverlay,
  DialogPortal,
  DialogTitle,
  DialogTrigger,
}
