import type {
  ComponentProps,
  ComponentType,
  ReactNode,
  SyntheticEvent,
} from 'react'
import { MoreHorizontal } from '@/components/icons/reicon'
import {
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
} from '@/components/ui/context-menu'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { cn } from '@/lib/utils'

// The intersection is what both wrappers accept, so either set assigns.
type Slot<C, D> = ComponentType<C & D>

/** The menu parts an item list renders with, so one list serves both menus. */
export interface MenuPrimitives {
  Item: Slot<
    ComponentProps<typeof ContextMenuItem>,
    ComponentProps<typeof DropdownMenuItem>
  >
  Separator: Slot<
    ComponentProps<typeof ContextMenuSeparator>,
    ComponentProps<typeof DropdownMenuSeparator>
  >
  Sub: Slot<
    ComponentProps<typeof ContextMenuSub>,
    ComponentProps<typeof DropdownMenuSub>
  >
  SubTrigger: Slot<
    ComponentProps<typeof ContextMenuSubTrigger>,
    ComponentProps<typeof DropdownMenuSubTrigger>
  >
  SubContent: Slot<
    ComponentProps<typeof ContextMenuSubContent>,
    ComponentProps<typeof DropdownMenuSubContent>
  >
}

export const contextMenuPrimitives: MenuPrimitives = {
  Item: ContextMenuItem,
  Separator: ContextMenuSeparator,
  Sub: ContextMenuSub,
  SubTrigger: ContextMenuSubTrigger,
  SubContent: ContextMenuSubContent,
}

export const dropdownMenuPrimitives: MenuPrimitives = {
  Item: DropdownMenuItem,
  Separator: DropdownMenuSeparator,
  Sub: DropdownMenuSub,
  SubTrigger: DropdownMenuSubTrigger,
  SubContent: DropdownMenuSubContent,
}

const stopPropagation = (event: SyntheticEvent) => event.stopPropagation()

// React bubbles portal events through the component tree, so menu clicks
// and keys would also select, open, rename, or middle-click-close the row.
// The content also stops `contextmenu`, which would open the row's menu.
const isolateFromRow = {
  onClick: stopPropagation,
  onDoubleClick: stopPropagation,
  onKeyDown: stopPropagation,
  onAuxClick: stopPropagation,
}

interface RowOptionsMenuProps {
  label: string
  isMobile: boolean
  contentClassName?: string
  children: ReactNode
}

/** "⋯" button at a sidebar row's right end. The row must be `relative group`. */
export function RowOptionsMenu({
  label,
  isMobile,
  contentClassName,
  children,
}: RowOptionsMenuProps) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          data-row-menu=""
          aria-label={label}
          className={cn(
            'absolute right-2 top-1.5 z-10 flex size-5 items-center justify-center rounded-md text-muted-foreground transition-opacity hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring data-[state=open]:bg-accent data-[state=open]:text-foreground data-[state=open]:opacity-100',
            isMobile
              ? 'opacity-60'
              : 'opacity-0 focus-visible:opacity-100 group-hover:opacity-100 group-focus-visible:opacity-100'
          )}
          {...isolateFromRow}
        >
          <MoreHorizontal className="size-3.5" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        className={contentClassName}
        {...isolateFromRow}
        onContextMenu={stopPropagation}
      >
        {children}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
