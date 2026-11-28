import {
  ArrowUpToLine,
  Code,
  ExternalLink,
  Folder,
  FolderOpen,
  Home,
  Download,
  Plus,
  Settings,
  Terminal,
  Trash2,
} from '@/components/icons/reicon'
import { getEditorLabel, getTerminalLabel } from '@/types/preferences'
import { getFileManagerName } from '@/lib/platform'
import { canOpenInFinder } from '@/lib/environment'
import type { MenuPrimitives } from './menu-primitives'
import type { ProjectMenuActions } from './useProjectMenuActions'

interface ProjectMenuItemsProps {
  ui: MenuPrimitives
  actions: ProjectMenuActions
}

/** Sidebar project actions, shared by the right-click and "⋯" menus. */
export function ProjectMenuItems({ ui, actions }: ProjectMenuItemsProps) {
  const { project, preferences, worktreeCount, isNested } = actions

  return (
    <>
      <ui.Item onClick={actions.handleNewWorktree}>
        <Plus className="mr-2 h-4 w-4" />
        New Worktree
      </ui.Item>

      <ui.Item onClick={actions.handleImportWorktree}>
        <Download className="mr-2 h-4 w-4" />
        Import Existing Worktree
      </ui.Item>

      <ui.Item onClick={actions.handleNewBaseSession}>
        <Home className="mr-2 h-4 w-4" />
        Open Base Session
      </ui.Item>

      <ui.Item onClick={actions.handleOpenSettings}>
        <Settings className="mr-2 h-4 w-4" />
        Project Settings
      </ui.Item>

      <ui.Separator />

      <ui.Item onClick={actions.handleOpenInEditor}>
        <Code className="mr-2 h-4 w-4" />
        Open in {getEditorLabel(preferences?.editor)}
      </ui.Item>

      {canOpenInFinder(project.serverId) && (
        <ui.Item onClick={actions.handleOpenInFinder}>
          <FolderOpen className="mr-2 h-4 w-4" />
          Open in {getFileManagerName()}
        </ui.Item>
      )}

      <ui.Item onClick={actions.handleOpenInTerminal}>
        <Terminal className="mr-2 h-4 w-4" />
        Open in {getTerminalLabel(preferences?.terminal)}
      </ui.Item>

      <ui.Separator />

      <ui.Item onClick={actions.handleOpenWorktreesFolder}>
        <Folder className="mr-2 h-4 w-4" />
        Open Worktrees Folder
      </ui.Item>

      <ui.Item onClick={actions.handleOpenOnGitHub}>
        <ExternalLink className="mr-2 h-4 w-4" />
        Open on GitHub
      </ui.Item>

      <ui.Separator />

      {isNested && (
        <ui.Item onClick={actions.handleMoveToRoot}>
          <ArrowUpToLine className="mr-2 h-4 w-4" />
          Move to Root
        </ui.Item>
      )}

      <ui.Item
        variant="destructive"
        onClick={actions.handleRemoveProject}
        disabled={worktreeCount > 0}
        className="whitespace-nowrap"
      >
        <Trash2 className="mr-2 h-4 w-4 shrink-0" />
        Remove Project
        {worktreeCount > 0 && (
          <span className="ml-auto text-xs opacity-60 shrink-0">
            ({worktreeCount} worktrees)
          </span>
        )}
      </ui.Item>
    </>
  )
}
