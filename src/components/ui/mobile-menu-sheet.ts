import * as React from 'react'
import type * as DropdownMenuPrimitive from '@radix-ui/react-dropdown-menu'
import {
  BOTTOM_SHEET_SAFE_PADDING_CLASS,
  BOTTOM_SHEET_SURFACE_CLASS,
} from '@/components/ui/bottom-sheet'
import { cn } from '@/lib/utils'

// On mobile every dropdown menu and select opens as a bottom sheet, with the
// same look and motion as `BottomSheet`.
// App.css pins the Radix popper wrapper of `[data-mobile-sheet]` content to
// the bottom edge. These classes come after the caller's className so they
// win over desktop sizing such as `w-56` or `max-h-[300px]`.
export const MOBILE_MENU_SHEET_CLASS = cn(
  BOTTOM_SHEET_SURFACE_CLASS,
  'text-foreground z-[80] w-full min-w-0 max-w-none overflow-x-hidden overflow-y-auto overscroll-contain rounded-b-none border-x-0 border-b-0 px-2 pt-2',
  BOTTOM_SHEET_SAFE_PADDING_CLASS
)

// Radix menus close on `pointerdown` outside. On a touch screen the browser
// then sends the compat mouse events and the `click` of the same tap to the
// element under the closed sheet, so one tap closes the sheet AND activates
// that element. Swallow the rest of the dismissing gesture. The next
// `pointerdown` starts a new gesture and removes the guard.
const DISMISS_GESTURE_EVENTS = ['pointerup', 'mousedown', 'mouseup', 'click']

function swallowRestOfGesture() {
  const swallow = (e: Event) => {
    e.preventDefault()
    e.stopPropagation()
    if (e.type === 'click') cleanup()
  }
  const cleanup = () => {
    for (const type of DISMISS_GESTURE_EVENTS) {
      document.removeEventListener(type, swallow, true)
    }
    document.removeEventListener('pointerdown', cleanup, true)
  }
  for (const type of DISMISS_GESTURE_EVENTS) {
    document.addEventListener(type, swallow, true)
  }
  document.addEventListener('pointerdown', cleanup, true)
}

type PointerDownOutsideEvent = Parameters<
  NonNullable<
    React.ComponentProps<
      typeof DropdownMenuPrimitive.Content
    >['onPointerDownOutside']
  >
>[0]

export function useMobileSheetPointerDownOutside(
  isMobile: boolean,
  onPointerDownOutside?: (event: PointerDownOutsideEvent) => void
) {
  return React.useCallback(
    (e: PointerDownOutsideEvent) => {
      onPointerDownOutside?.(e)
      if (isMobile && !e.defaultPrevented) swallowRestOfGesture()
    },
    [isMobile, onPointerDownOutside]
  )
}
