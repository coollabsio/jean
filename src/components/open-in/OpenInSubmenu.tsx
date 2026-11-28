import { useCallback } from 'react'
import {
  Code,
  Terminal,
  FolderOpen,
  Github,
  ExternalLink,
  Settings,
} from '@/components/icons/reicon'
import { GitLabIcon } from '@/components/icons/GitLabIcon'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from '@/components/ui/dropdown-menu'
import {
  useOpenWorktreeInEditor,
  useOpenWorktreeInTerminal,
  useOpenWorktreeInFinder,
  useOpenBranchOnGitHub,
} from '@/services/projects'
import { usePreferences } from '@/services/preferences'
import { getOpenInDefaultLabel } from '@/types/preferences'
import { providerLabels, useProjectGitProvider } from '@/services/git-provider'
import {
  canOpenInEditor,
  canOpenInFinder,
  canOpenInTerminal,
} from '@/lib/environment'
import { useUIStore } from '@/store/ui-store'
import type { ProjectServer } from '@/types/projects'
import {
  canOpenServerInFinder,
  openServerIn,
} from '@/components/projects/servers/server-open'

interface OpenInSubmenuProps {
  worktreeId: string
  worktreePath: string
  serverId?: string
  branch?: string | null
  /** Server project: open its home directory (remote over SSH), no GitHub */
  server?: ProjectServer | null
}

/** "Open in" submenu (editor, terminal, Finder, forge) for hosting inside another menu. */
export function OpenInSubmenu({
  worktreeId,
  worktreePath,
  serverId,
  branch: worktreeBranch,
  server,
}: OpenInSubmenuProps) {
  const branch = server ? null : worktreeBranch
  const { data: preferences } = usePreferences()
  const openInEditor = useOpenWorktreeInEditor()
  const openInTerminal = useOpenWorktreeInTerminal()
  const openInFinder = useOpenWorktreeInFinder()
  const openOnGitHub = useOpenBranchOnGitHub()
  const { data: gitProviderInfo } = useProjectGitProvider(
    server ? null : worktreePath,
    { worktreeId }
  )
  const gitProvider = gitProviderInfo?.provider ?? 'github'
  const forgeName = providerLabels(gitProvider).name

  const canFinder =
    canOpenInFinder(serverId) &&
    (!server || canOpenServerInFinder(server, serverId))
  const canEditor = canOpenInEditor()
  const canTerminal = canOpenInTerminal()

  const openAction = useCallback(
    (target: string) => {
      if (server) {
        void openServerIn(
          server,
          target === 'terminal' || target === 'finder' ? target : 'editor',
          { editor: preferences?.editor, terminal: preferences?.terminal },
          serverId
        )
        return
      }
      switch (target) {
        case 'terminal':
          openInTerminal.mutate({
            worktreePath,
            worktreeId,
            terminal: preferences?.terminal,
          })
          break
        case 'finder':
          openInFinder.mutate({ worktreePath, worktreeId })
          break
        case 'github':
          if (branch)
            openOnGitHub.mutate({ repoPath: worktreePath, worktreeId, branch })
          else
            openInEditor.mutate({
              worktreePath,
              worktreeId,
              editor: preferences?.editor,
            })
          break
        default:
          openInEditor.mutate({
            worktreePath,
            worktreeId,
            editor: preferences?.editor,
          })
      }
    },
    [
      openInEditor,
      openInTerminal,
      openInFinder,
      openOnGitHub,
      worktreeId,
      worktreePath,
      branch,
      server,
      serverId,
      preferences?.editor,
      preferences?.terminal,
    ]
  )

  // Prefer the user's default when that target is available on this host.
  const preferred = preferences?.open_in ?? 'editor'
  const effectiveDefault =
    preferred === 'editor' && canEditor
      ? 'editor'
      : preferred === 'terminal' && canTerminal
        ? preferred
        : preferred === 'finder' && canFinder
          ? preferred
          : preferred === 'github' && branch
            ? 'github'
            : canEditor
              ? 'editor'
              : branch
                ? 'github'
                : 'editor'

  const defaultLabel =
    effectiveDefault === 'github'
      ? forgeName
      : getOpenInDefaultLabel(
          effectiveDefault,
          preferences?.editor,
          preferences?.terminal
        )

  if (!canEditor && !canTerminal && !canFinder) return null

  const targets = [
    canEditor && {
      id: 'editor',
      Icon: Code,
      label: getOpenInDefaultLabel(
        'editor',
        preferences?.editor,
        preferences?.terminal
      ),
    },
    canTerminal && {
      id: 'terminal',
      Icon: Terminal,
      label: getOpenInDefaultLabel(
        'terminal',
        preferences?.editor,
        preferences?.terminal
      ),
    },
    canFinder && { id: 'finder', Icon: FolderOpen, label: 'Finder' },
    branch && {
      id: 'github',
      Icon: gitProvider === 'gitlab' ? GitLabIcon : Github,
      label: forgeName,
    },
  ].filter(target => !!target)
  // The default target comes first.
  targets.sort(
    (a, b) =>
      Number(b.id === effectiveDefault) - Number(a.id === effectiveDefault)
  )

  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger className="gap-2">
        <ExternalLink className="h-4 w-4 text-muted-foreground" />
        <span className="flex-1">Open in</span>
        <span className="ml-3 text-2xs text-muted-foreground">
          {defaultLabel}
        </span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="min-w-44">
        {targets.map(({ id, Icon, label }) => (
          <DropdownMenuItem key={id} onSelect={() => openAction(id)}>
            <Icon className="h-4 w-4" />
            {label}
            {id === effectiveDefault && (
              <DropdownMenuShortcut>Default</DropdownMenuShortcut>
            )}
          </DropdownMenuItem>
        ))}
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onSelect={() => useUIStore.getState().openPreferencesPane('general')}
        >
          <Settings className="h-4 w-4" />
          Change default...
        </DropdownMenuItem>
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  )
}
