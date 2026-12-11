import { Slot } from '@radix-ui/react-slot'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuTrigger,
} from '@/components/ui/context-menu'
import { contextMenuPrimitives } from './menu-primitives'
import type { useWorktreeMenuActions } from './useWorktreeMenuActions'
import { WorktreeMenuItems } from './WorktreeMenuItems'

interface WorktreeContextMenuProps {
  // Computed once by the parent (WorktreeItem) and shared with its "⋯" menu.
  actions: ReturnType<typeof useWorktreeMenuActions>
  serverId?: string
  children: React.ReactNode
}

export function WorktreeContextMenu({
  actions,
  serverId,
  children,
}: WorktreeContextMenuProps) {
  // No items: swallow the right-click so neither an empty menu nor the
  // sidebar's own menu opens on this row.
  if (!actions.hasMenuItems) {
    return (
      <Slot
        onContextMenu={event => {
          event.preventDefault()
          event.stopPropagation()
        }}
      >
        {children}
      </Slot>
    )
  }
  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
      <ContextMenuContent className="w-64">
        <WorktreeMenuItems
          ui={contextMenuPrimitives}
          actions={actions}
          serverId={serverId}
        />
      </ContextMenuContent>
    </ContextMenu>
  )
}
