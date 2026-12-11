import {
  Code,
  FolderOpen,
  GitBranchPlus,
  Play,
  Terminal,
  Trash2,
} from '@/components/icons/reicon'
import { getEditorLabel, getTerminalLabel } from '@/types/preferences'
import {
  canOpenInEditor,
  canOpenInFinder,
  canOpenInTerminal,
} from '@/lib/environment'
import { getFileManagerName } from '@/lib/platform'
import type { MenuPrimitives } from './menu-primitives'
import type { useWorktreeMenuActions } from './useWorktreeMenuActions'

interface WorktreeMenuItemsProps {
  ui: MenuPrimitives
  actions: ReturnType<typeof useWorktreeMenuActions>
  serverId?: string
}

/** Sidebar worktree actions, shared by the right-click and "⋯" menus. */
export function WorktreeMenuItems({
  ui,
  actions,
  serverId,
}: WorktreeMenuItemsProps) {
  const {
    setShowDeleteConfirm,
    isBase,
    canNewWorktreeFromBranch,
    runScripts,
    preferences,
    handleRun,
    handleRunCommand,
    handleNewWorktreeFromBranch,
    handleOpenInFinder,
    handleOpenInTerminal,
    handleOpenInEditor,
  } = actions

  return (
    <>
      {canNewWorktreeFromBranch && (
        <ui.Item onClick={handleNewWorktreeFromBranch}>
          <GitBranchPlus className="mr-2 h-4 w-4" />
          New Worktree from Branch
        </ui.Item>
      )}
      {runScripts.length === 1 && (
        <ui.Item onClick={handleRun}>
          <Play className="mr-2 h-4 w-4" />
          Run
        </ui.Item>
      )}
      {runScripts.length > 1 && (
        <ui.Sub>
          <ui.SubTrigger>
            <Play className="mr-2 h-4 w-4" />
            Run
          </ui.SubTrigger>
          <ui.SubContent>
            {runScripts.map(cmd => (
              <ui.Item
                key={cmd}
                onSelect={() => handleRunCommand(cmd)}
                className="font-mono text-xs"
              >
                {cmd}
              </ui.Item>
            ))}
          </ui.SubContent>
        </ui.Sub>
      )}

      {(canOpenInEditor() ||
        canOpenInTerminal() ||
        canOpenInFinder(serverId)) && <ui.Separator />}

      {canOpenInEditor() && (
        <ui.Item onClick={handleOpenInEditor}>
          <Code className="mr-2 h-4 w-4" />
          Open in {getEditorLabel(preferences?.editor)}
        </ui.Item>
      )}

      {canOpenInFinder(serverId) && (
        <ui.Item onClick={handleOpenInFinder}>
          <FolderOpen className="mr-2 h-4 w-4" />
          Open in {getFileManagerName()}
        </ui.Item>
      )}

      {canOpenInTerminal() && (
        <ui.Item onClick={handleOpenInTerminal}>
          <Terminal className="mr-2 h-4 w-4" />
          Open in {getTerminalLabel(preferences?.terminal)}
        </ui.Item>
      )}

      {!isBase && (
        <>
          <ui.Separator />
          <ui.Item onClick={() => setShowDeleteConfirm(true)}>
            <Trash2 className="mr-2 h-4 w-4 text-destructive" />
            Delete Worktree
          </ui.Item>
        </>
      )}
    </>
  )
}
