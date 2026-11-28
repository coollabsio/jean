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
  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
      <ContextMenuContent className="w-48">
        <WorktreeMenuItems
          ui={contextMenuPrimitives}
          actions={actions}
          serverId={serverId}
        />
      </ContextMenuContent>
    </ContextMenu>
  )
}
