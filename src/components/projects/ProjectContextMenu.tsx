import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuTrigger,
} from '@/components/ui/context-menu'
import { contextMenuPrimitives } from './menu-primitives'
import { ProjectMenuItems } from './ProjectMenuItems'
import type { ProjectMenuActions } from './useProjectMenuActions'

interface ProjectContextMenuProps {
  // Computed once by the parent (ProjectTreeItem) and shared with its "⋯" menu.
  actions: ProjectMenuActions
  children: React.ReactNode
}

export function ProjectContextMenu({
  actions,
  children,
}: ProjectContextMenuProps) {
  if (actions.project.offline) return <>{children}</>

  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
      <ContextMenuContent className="w-64">
        <ProjectMenuItems ui={contextMenuPrimitives} actions={actions} />
      </ContextMenuContent>
    </ContextMenu>
  )
}
