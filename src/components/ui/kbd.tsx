import { cn } from '@/lib/utils'

/**
 * `modHint`: a hint for a shortcut that needs a modifier (⌘/Ctrl/Alt). It stays
 * hidden until the user holds a modifier key (see `lib/modifier-hints.ts`).
 * `solid`: an opaque popover surface, for hints on tabs and list rows. The default tint fits buttons, tooltips, and menus.
 */
function Kbd({
  className,
  modHint,
  solid,
  ...props
}: React.ComponentProps<'kbd'> & { modHint?: boolean; solid?: boolean }) {
  return (
    <kbd
      data-slot="kbd"
      data-mod-hint={modHint ? '' : undefined}
      className={cn(
        // Tinted from the parent text color, so it fits any surface and theme
        // (primary buttons, inverted toast buttons, tooltips, menus).
        'bg-current/10 border-current/20 pointer-events-none inline-flex w-fit items-center justify-center gap-1 rounded-md border px-1.5 py-0.5 font-sans text-2xs font-medium tabular-nums normal-case tracking-normal select-none',
        "[&_svg:not([class*='size-'])]:size-3",
        solid && 'border-border bg-popover text-popover-foreground',
        className
      )}
      {...props}
    />
  )
}

function KbdGroup({
  className,
  modHint,
  ...props
}: React.ComponentProps<'div'> & { modHint?: boolean }) {
  return (
    <kbd
      data-slot="kbd-group"
      data-mod-hint={modHint ? '' : undefined}
      className={cn('inline-flex items-center gap-1', className)}
      {...props}
    />
  )
}

export { Kbd, KbdGroup }
