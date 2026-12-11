import {
  Activity,
  AlertCircle,
  Category,
  CircleDot,
  Code,
  FolderOpen,
  GitBranch,
  GitBranchPlus,
  GitPullRequestArrow,
  Globe,
  Maximize,
  MoreHorizontal,
  Play,
  Plus,
  Settings,
  ShieldAlert,
  Star,
  Terminal,
  Trash2,
  X,
} from '@/components/icons/reicon'
import { useCallback, useMemo } from 'react'
import { useQueryClient } from '@tanstack/react-query'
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
import { Button } from '@/components/ui/button'
import type { Project, Worktree } from '@/types/projects'
import { getEditorLabel, getTerminalLabel } from '@/types/preferences'
import { ghCliQueryKeys, useGhCliAuth } from '@/services/gh-cli'
import { useGlabCliAuth } from '@/services/glab-cli'
import { useTeaCliAuth } from '@/services/tea-cli'
import { providerLabels, useProjectGitProvider } from '@/services/git-provider'
import {
  useDependabotAlerts,
  useGitHubIssues,
  useGitHubPRs,
  useRepositoryAdvisories,
  useWorkflowRuns,
} from '@/services/github'
import {
  canOpenInEditor,
  canOpenInFinder,
  canOpenInTerminal,
  isNativeApp,
} from '@/lib/environment'
import { cn } from '@/lib/utils'
import { usePatchPreferences } from '@/services/preferences'
import { useProjectsStore } from '@/store/projects-store'
import {
  canOpenServerInFinder,
  openServerIn,
  type ServerOpenTarget,
} from './servers/server-open'
import { useUIStore } from '@/store/ui-store'
import { useIsMobile } from '@/hooks/use-mobile'
import { countUnreadFailedWorkflowRuns } from '@/components/shared/workflow-run-utils'
import type { GhAuthStatus } from '@/types/gh-cli'
import type { PackageScript } from '@/services/projects'
import { useWorktreeMenuActions } from './useWorktreeMenuActions'
import { DeleteWorktreeDialog } from './DeleteWorktreeDialog'

interface WorktreeDropdownMenuProps {
  worktree: Worktree
  projectId: string
  projectPath: string
  uncommittedAdded?: number
  uncommittedRemoved?: number
  branchDiffAdded?: number
  branchDiffRemoved?: number
  onUncommittedDiffClick?: () => void
  onBranchDiffClick?: () => void
  onToggleTerminal?: () => void
  onToggleBrowser?: () => void
  packageScripts?: PackageScript[]
  onRunPackageScript?: (script: PackageScript) => void
  /** Server project (Servers tab): no git, GitHub, browser or project settings */
  serverProject?: Project | null
  /** Closes the open chat session (not the worktree) */
  onCloseSession?: () => void
  /** Renders the trigger as a window title bar button */
  inTitleBar?: boolean
}

const BADGE_STALE_TIME = 5 * 60 * 1000

export function WorktreeDropdownMenu({
  worktree,
  projectId,
  projectPath,
  uncommittedAdded = 0,
  uncommittedRemoved = 0,
  branchDiffAdded = 0,
  branchDiffRemoved = 0,
  onUncommittedDiffClick,
  onBranchDiffClick,
  onToggleTerminal,
  onToggleBrowser,
  packageScripts = [],
  onRunPackageScript,
  serverProject,
  onCloseSession,
  inTitleBar = false,
}: WorktreeDropdownMenuProps) {
  const server = serverProject?.server
  const isServer = !!server
  const queryClient = useQueryClient()
  const {
    showDeleteConfirm,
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
    handleDelete,
  } = useWorktreeMenuActions({ worktree, projectId })
  const isMobile = useIsMobile()
  const patchPreferences = usePatchPreferences()
  const favoriteKeys = preferences?.favorite_package_scripts ?? []
  const favoritePrefix = `${projectId}:`
  const favoriteScriptNames = new Set(
    favoriteKeys.flatMap(key =>
      key.startsWith(favoritePrefix) ? [key.slice(favoritePrefix.length)] : []
    )
  )
  const sortedPackageScripts = [...packageScripts].sort(
    (a, b) =>
      Number(favoriteScriptNames.has(b.name)) -
      Number(favoriteScriptNames.has(a.name))
  )
  const showPackageScripts = !isNativeApp() && !isMobile

  const togglePackageScriptFavorite = (scriptName: string) => {
    const key = `${projectId}:${scriptName}`
    patchPreferences.mutate({
      favorite_package_scripts: favoriteKeys.includes(key)
        ? favoriteKeys.filter(favorite => favorite !== key)
        : [...favoriteKeys, key],
    })
  }
  // On native desktop the auth query runs in App.tsx; on web/mobile access it doesn't.
  // Trigger it here on mobile so counts populate without depending on cache.
  useGhCliAuth({ enabled: isMobile })
  const authData = queryClient.getQueryData<GhAuthStatus>([
    ...ghCliQueryKeys.auth(),
    'local',
  ])
  const isGitHubAuthenticated = authData?.authenticated ?? false
  const { data: gitProviderInfo } = useProjectGitProvider(
    isServer ? null : projectPath,
    { projectId }
  )
  const gitProvider = gitProviderInfo?.provider ?? 'github'
  const isGithub = gitProvider === 'github'
  const forgeLabels = providerLabels(gitProvider)
  const { data: glabAuth } = useGlabCliAuth({
    enabled: !isServer && gitProvider === 'gitlab',
    hostname: gitProvider === 'gitlab' ? gitProviderInfo?.host : null,
  })
  const { data: teaAuth } = useTeaCliAuth({
    enabled: !isServer && gitProvider === 'gitea',
    hostname: gitProvider === 'gitea' ? gitProviderInfo?.host : null,
  })
  const forgeAuthenticated = {
    github: isGitHubAuthenticated,
    gitlab: glabAuth?.authenticated ?? false,
    gitea: teaAuth?.authenticated ?? false,
  }[gitProvider]
  const { data: issueResult } = useGitHubIssues(projectPath, 'open', {
    enabled: !isServer && (forgeAuthenticated || projectId.includes(':')),
    staleTime: BADGE_STALE_TIME,
    ownerId: projectId,
  })
  const { data: prs } = useGitHubPRs(projectPath, 'open', {
    enabled: !isServer && (forgeAuthenticated || projectId.includes(':')),
    staleTime: BADGE_STALE_TIME,
    ownerId: projectId,
  })
  const { data: alerts } = useDependabotAlerts(projectPath, projectId, 'open', {
    enabled: !isServer && isGitHubAuthenticated && isGithub,
    staleTime: BADGE_STALE_TIME,
  })
  const { data: advisories } = useRepositoryAdvisories(
    projectPath,
    projectId,
    undefined,
    {
      enabled: !isServer && isGitHubAuthenticated && isGithub,
      staleTime: BADGE_STALE_TIME,
    }
  )
  const { data: workflowRuns } = useWorkflowRuns(
    projectPath,
    projectId,
    undefined,
    {
      enabled: !isServer && isGitHubAuthenticated && isGithub,
      staleTime: BADGE_STALE_TIME,
    }
  )
  const seenFailedWorkflowRunIds = useUIStore(
    state => state.seenFailedWorkflowRunIds
  )
  const issueCount = issueResult?.totalCount ?? 0
  const prCount = prs?.length ?? 0
  const securityCount =
    (alerts?.length ?? 0) +
    (advisories?.filter(a => a.state === 'draft' || a.state === 'triage')
      .length ?? 0)
  const workflowRunCount = workflowRuns?.runs?.length ?? 0
  const failedWorkflowCount = useMemo(
    () =>
      countUnreadFailedWorkflowRuns(
        workflowRuns?.runs ?? [],
        seenFailedWorkflowRunIds
      ),
    [workflowRuns?.runs, seenFailedWorkflowRunIds]
  )
  const hasDiff = uncommittedAdded > 0 || uncommittedRemoved > 0
  const hasBranchDiff = branchDiffAdded > 0 || branchDiffRemoved > 0
  const showMobileGitHubItems = isMobile
  // Header diff badges hide when the tree is clean, so keep a menu entry to
  // the Git changes view on mobile/web access.
  const showGitItem =
    !isServer && !!onUncommittedDiffClick && (isMobile || !isNativeApp())

  const openOnServer = (target: ServerOpenTarget) => {
    if (!server) return
    void openServerIn(
      server,
      target,
      { editor: preferences?.editor, terminal: preferences?.terminal },
      worktree.serverId
    )
  }

  const handleNewWorktree = useCallback(() => {
    useProjectsStore.getState().selectProject(projectId)
    useUIStore.getState().setNewWorktreeModalOpen(true)
  }, [projectId])

  const handleOpenIssues = useCallback(() => {
    useProjectsStore.getState().selectProject(projectId)
    const { setNewWorktreeModalDefaultTab, setNewWorktreeModalOpen } =
      useUIStore.getState()
    setNewWorktreeModalDefaultTab('issues')
    setNewWorktreeModalOpen(true)
  }, [projectId])

  const handleOpenPRs = useCallback(() => {
    useProjectsStore.getState().selectProject(projectId)
    const { setNewWorktreeModalDefaultTab, setNewWorktreeModalOpen } =
      useUIStore.getState()
    setNewWorktreeModalDefaultTab('prs')
    setNewWorktreeModalOpen(true)
  }, [projectId])

  const handleOpenSecurity = useCallback(() => {
    useProjectsStore.getState().selectProject(projectId)
    const { setNewWorktreeModalDefaultTab, setNewWorktreeModalOpen } =
      useUIStore.getState()
    setNewWorktreeModalDefaultTab('security')
    setNewWorktreeModalOpen(true)
  }, [projectId])

  const handleOpenWorkflowRuns = useCallback(() => {
    useUIStore
      .getState()
      .setWorkflowRunsModalOpen(true, { projectId, projectPath })
  }, [projectId, projectPath])

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          {inTitleBar ? (
            <Button
              variant="ghost"
              size="icon-xs"
              className="rounded-none text-foreground/70 hover:text-foreground"
              onClick={e => e.stopPropagation()}
              aria-label="Actions"
            >
              <Category className="size-3.5" />
            </Button>
          ) : (
            <Button
              variant="ghost"
              size="icon-sm"
              className="text-muted-foreground hover:text-foreground"
              onClick={e => e.stopPropagation()}
              aria-label="Actions"
            >
              <MoreHorizontal className="h-4 w-4" />
            </Button>
          )}
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="w-48">
          <DropdownMenuItem
            onClick={() =>
              window.dispatchEvent(new CustomEvent('create-new-session'))
            }
          >
            <Plus className="mr-2 h-4 w-4" />
            New Session
          </DropdownMenuItem>

          {!isServer && (
            <DropdownMenuItem onClick={handleNewWorktree}>
              <GitBranch className="mr-2 h-4 w-4" />
              New Worktree
            </DropdownMenuItem>
          )}

          {!isServer && canNewWorktreeFromBranch && (
            <DropdownMenuItem onClick={handleNewWorktreeFromBranch}>
              <GitBranchPlus className="mr-2 h-4 w-4" />
              New Worktree from Branch
            </DropdownMenuItem>
          )}

          {isMobile && (
            <DropdownMenuItem
              onClick={() => useUIStore.getState().toggleZenMode()}
              data-testid="menu-toggle-zen-mode"
            >
              <Maximize className="mr-2 h-4 w-4" />
              Zen mode
            </DropdownMenuItem>
          )}

          {!isMobile && runScripts.length === 1 && (
            <DropdownMenuItem onClick={handleRun}>
              <Play className="mr-2 h-4 w-4" />
              <span className="flex-1">Run</span>
              <span className="ml-3 text-2xs text-muted-foreground">
                jean.json
              </span>
            </DropdownMenuItem>
          )}
          {!isMobile && runScripts.length > 1 && (
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <Play className="mr-2 h-4 w-4" />
                <span className="flex-1">Run</span>
                <span className="ml-3 text-2xs text-muted-foreground">
                  jean.json
                </span>
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent>
                {runScripts.map(cmd => (
                  <DropdownMenuItem
                    key={cmd}
                    onSelect={() => handleRunCommand(cmd)}
                    className="font-mono text-xs"
                  >
                    {cmd}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuSubContent>
            </DropdownMenuSub>
          )}

          {/* Desktop non-server headers show Terminal/Browser buttons. */}
          {!isMobile && isServer && onToggleTerminal && (
            <DropdownMenuItem onClick={onToggleTerminal}>
              <Terminal className="mr-2 h-4 w-4" />
              Terminal
            </DropdownMenuItem>
          )}

          {isMobile && !isServer && onToggleBrowser && (
            <DropdownMenuItem onClick={onToggleBrowser}>
              <Globe className="mr-2 h-4 w-4" />
              Browser
            </DropdownMenuItem>
          )}

          {!isServer &&
            showPackageScripts &&
            packageScripts.length > 0 &&
            onRunPackageScript && (
              <DropdownMenuSub>
                <DropdownMenuSubTrigger>
                  <Play className="mr-2 h-4 w-4" />
                  <span className="flex-1">Scripts</span>
                  <span className="ml-3 text-2xs text-muted-foreground">
                    package.json
                  </span>
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent className="max-h-72 min-w-48 overflow-y-auto">
                  {sortedPackageScripts.map(script => (
                    <DropdownMenuItem
                      key={script.name}
                      onSelect={() => onRunPackageScript(script)}
                    >
                      <Play className="h-3.5 w-3.5" />
                      <span className="min-w-0 flex-1 truncate font-mono text-xs">
                        {script.name}
                      </span>
                      <button
                        type="button"
                        className="-my-1 -mr-1 flex h-7 w-7 shrink-0 items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        aria-label={`${favoriteScriptNames.has(script.name) ? 'Unfavorite' : 'Favorite'} ${script.name}`}
                        aria-pressed={favoriteScriptNames.has(script.name)}
                        onPointerDown={event => {
                          event.preventDefault()
                          event.stopPropagation()
                          togglePackageScriptFavorite(script.name)
                        }}
                        onClick={event => {
                          event.preventDefault()
                          event.stopPropagation()
                          if (event.detail === 0) {
                            togglePackageScriptFavorite(script.name)
                          }
                        }}
                      >
                        <Star
                          className={cn(
                            'h-3.5 w-3.5',
                            favoriteScriptNames.has(script.name) &&
                              'fill-warning text-warning'
                          )}
                        />
                      </button>
                    </DropdownMenuItem>
                  ))}
                </DropdownMenuSubContent>
              </DropdownMenuSub>
            )}

          {serverProject && (
            <DropdownMenuItem
              onClick={() =>
                useProjectsStore
                  .getState()
                  .setServerDialog({ project: serverProject })
              }
            >
              <Settings className="mr-2 h-4 w-4" />
              Server Settings
            </DropdownMenuItem>
          )}

          {!isServer && (
            <>
              <DropdownMenuItem
                onClick={() =>
                  useProjectsStore.getState().openProjectSettings(projectId)
                }
              >
                <Settings className="mr-2 h-4 w-4" />
                Project Settings
              </DropdownMenuItem>

              <DropdownMenuSeparator />

              {showGitItem && (
                <DropdownMenuItem onClick={onUncommittedDiffClick}>
                  <GitBranch className="mr-2 h-4 w-4" />
                  <span>Git</span>
                  {hasDiff && (
                    <span className="ml-auto text-xs">
                      <span className="text-success">+{uncommittedAdded}</span>{' '}
                      <span className="text-destructive">
                        -{uncommittedRemoved}
                      </span>
                    </span>
                  )}
                </DropdownMenuItem>
              )}

              {hasBranchDiff && (
                <DropdownMenuItem onClick={onBranchDiffClick}>
                  <GitBranch className="mr-2 h-4 w-4" />
                  <span>Branch diff</span>
                  <span className="ml-auto text-xs">
                    <span className="text-success">+{branchDiffAdded}</span>
                    {' / '}
                    <span className="text-destructive">
                      -{branchDiffRemoved}
                    </span>
                  </span>
                </DropdownMenuItem>
              )}

              <DropdownMenuItem onClick={handleOpenIssues}>
                <CircleDot className="mr-2 h-4 w-4 text-success" />
                {issueCount > 0 ? `${issueCount} Issues` : 'Issues'}
              </DropdownMenuItem>

              <DropdownMenuItem onClick={handleOpenPRs}>
                <GitPullRequestArrow className="mr-2 h-4 w-4 text-info" />
                {prCount > 0
                  ? `${prCount} ${forgeLabels.pullRequest}s`
                  : `${forgeLabels.pullRequest}s`}
              </DropdownMenuItem>

              {isGithub && (
                <DropdownMenuItem onClick={handleOpenWorkflowRuns}>
                  {failedWorkflowCount > 0 ? (
                    <AlertCircle className="mr-2 h-4 w-4 text-destructive" />
                  ) : (
                    <Activity className="mr-2 h-4 w-4" />
                  )}
                  {failedWorkflowCount > 0
                    ? `${failedWorkflowCount} Failed Workflows`
                    : workflowRunCount > 0
                      ? `${workflowRunCount} Workflows`
                      : 'Workflows'}
                </DropdownMenuItem>
              )}

              {isGithub && (showMobileGitHubItems || securityCount > 0) && (
                <DropdownMenuItem onClick={handleOpenSecurity}>
                  <ShieldAlert className="mr-2 h-4 w-4 text-warning" />
                  {securityCount > 0 ? `${securityCount} Security` : 'Security'}
                </DropdownMenuItem>
              )}
            </>
          )}

          {(canOpenInEditor() ||
            canOpenInTerminal() ||
            (canOpenInFinder(worktree.serverId) &&
              (!server ||
                canOpenServerInFinder(server, worktree.serverId)))) && (
            <DropdownMenuSeparator />
          )}

          {canOpenInEditor() && (
            <DropdownMenuItem
              onClick={
                server ? () => openOnServer('editor') : handleOpenInEditor
              }
            >
              <Code className="mr-2 h-4 w-4" />
              Open in {getEditorLabel(preferences?.editor)}
            </DropdownMenuItem>
          )}

          {canOpenInFinder(worktree.serverId) &&
            (!server || canOpenServerInFinder(server, worktree.serverId)) && (
              <DropdownMenuItem
                onClick={
                  server ? () => openOnServer('finder') : handleOpenInFinder
                }
              >
                <FolderOpen className="mr-2 h-4 w-4" />
                Open in Finder
              </DropdownMenuItem>
            )}

          {canOpenInTerminal() && (
            <DropdownMenuItem
              onClick={
                server ? () => openOnServer('terminal') : handleOpenInTerminal
              }
            >
              <Terminal className="mr-2 h-4 w-4" />
              Open in {getTerminalLabel(preferences?.terminal)}
            </DropdownMenuItem>
          )}

          {(onCloseSession || !isBase) && <DropdownMenuSeparator />}

          {onCloseSession && (
            <DropdownMenuItem onClick={onCloseSession}>
              <X className="mr-2 h-4 w-4" />
              Close Session
            </DropdownMenuItem>
          )}

          {!isBase && (
            <DropdownMenuItem onClick={() => setShowDeleteConfirm(true)}>
              <Trash2 className="mr-2 h-4 w-4 text-destructive" />
              Delete Worktree
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>

      <DeleteWorktreeDialog
        open={showDeleteConfirm}
        onOpenChange={setShowDeleteConfirm}
        worktree={worktree}
        onDelete={handleDelete}
      />
    </>
  )
}
