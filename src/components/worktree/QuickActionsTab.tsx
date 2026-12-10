import { useMemo, useState } from 'react'
import {
  Check,
  ChevronsUpDown,
  GitBranch,
  GitFork,
  Layers,
  Loader2,
  Plus,
  Settings,
  Star,
} from '@/components/icons/reicon'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { cn } from '@/lib/utils'
import { Kbd } from '@/components/ui/kbd'
import { useUIStore } from '@/store/ui-store'
import { isDesktopWindow } from '@/lib/environment'
import { useProjectsStore } from '@/store/projects-store'
import { usePatchPreferences, usePreferences } from '@/services/preferences'
import {
  normalizeRunScripts,
  useProjectRemotes,
  type JeanConfig,
  type ProjectRemote,
} from '@/services/projects'
import { NewWorktreeDraftView } from '@/components/chat/NewWorktreeDraftView'
import { MultiModelPromptDialog } from './MultiModelPromptDialog'

export interface QuickActionsTabProps {
  hasBaseSession: boolean
  onCreateWorktree: (customName?: string, baseBranch?: string) => void
  onBaseSession: () => void
  isCreating: boolean
  projectId: string | null
  /** Project the modal was opened from (the draft composer's source). */
  sourceProjectId?: string | null
  /** Changes the modal's "Run on" target from the draft composer. */
  onTargetChange?: (projectId: string) => void
  jeanConfig: JeanConfig | null | undefined
  /**
   * Fallback remotes (usually for the default branch). When `projectPath` is
   * set, remotes are re-queried for the *selected* base branch so multi-remote
   * cards only offer remotes that actually have that branch.
   */
  remotes?: ProjectRemote[]
  /** Absolute path of the project repo (for remotes-with-branch lookup). */
  projectPath?: string | null
  /** Project default branch, used as the base branch on every remote. */
  defaultBranch?: string
  /** Remote (or local fallback) branches available as base for new worktrees. */
  branches?: string[]
  /** True while remote branches are being fetched. */
  isLoadingBranches?: boolean
}

const INVALID_BRANCH_CHAR = /[\s:?*~^[\\]/
/** Stable default so omit/undefined doesn't allocate a new [] each render. */
const EMPTY_BRANCHES: string[] = []
const EMPTY_FAVORITE_KEYS: string[] = []
const EMPTY_REMOTES: ProjectRemote[] = []

function isInvalidBranchName(trimmed: string): boolean {
  if (trimmed.length === 0) return false
  return (
    INVALID_BRANCH_CHAR.test(trimmed) ||
    trimmed.startsWith('/') ||
    trimmed.endsWith('/') ||
    trimmed.startsWith('.') ||
    trimmed.endsWith('.') ||
    trimmed.includes('..') ||
    trimmed.endsWith('.lock')
  )
}

export function QuickActionsTab({
  hasBaseSession,
  onCreateWorktree,
  onBaseSession,
  isCreating,
  projectId,
  sourceProjectId,
  onTargetChange,
  jeanConfig,
  remotes,
  projectPath,
  defaultBranch,
  branches = EMPTY_BRANCHES,
  isLoadingBranches = false,
}: QuickActionsTabProps) {
  const [customBranchName, setCustomBranchName] = useState('')
  const [selectedBaseBranch, setSelectedBaseBranch] = useState(
    defaultBranch ?? ''
  )
  const [baseBranchOpen, setBaseBranchOpen] = useState(false)
  const [multiModelOpen, setMultiModelOpen] = useState(false)
  const setupScript = jeanConfig?.scripts.setup
  const runScripts = normalizeRunScripts(jeanConfig?.scripts.run)

  const { data: preferences } = usePreferences()
  const patchPreferences = usePatchPreferences()
  const favoriteKeys =
    preferences?.favorite_base_branches ?? EMPTY_FAVORITE_KEYS
  const favoritePrefix = projectId ? `${projectId}:` : null
  const starredBranches = useMemo(
    () =>
      new Set(
        favoritePrefix
          ? favoriteKeys.flatMap(key =>
              key.startsWith(favoritePrefix)
                ? [key.slice(favoritePrefix.length)]
                : []
            )
          : []
      ),
    [favoriteKeys, favoritePrefix]
  )

  const trimmedBranchName = customBranchName.trim()
  const isInvalid = isInvalidBranchName(trimmedBranchName)

  // Keep selection in sync when the project default arrives/changes, and when
  // the fetched branch list no longer includes the current selection.
  // Adjusted during render; the resolution is idempotent so it converges.
  const resolvedBaseBranch = (() => {
    const prev = selectedBaseBranch
    if (defaultBranch && (!prev || prev === defaultBranch)) {
      return defaultBranch
    }
    if (prev && branches.length > 0 && !branches.includes(prev)) {
      return defaultBranch && branches.includes(defaultBranch)
        ? defaultBranch
        : (branches[0] ?? prev)
    }
    if (!prev && defaultBranch) return defaultBranch
    if (!prev && branches.length > 0) return branches[0] ?? ''
    return prev
  })()
  if (resolvedBaseBranch !== selectedBaseBranch) {
    setSelectedBaseBranch(resolvedBaseBranch)
  }

  const effectiveBaseBranch = selectedBaseBranch || defaultBranch || undefined

  // Remotes that actually have the *selected* base branch fetched. Parent may
  // pass default-branch remotes as a fallback while this query loads.
  const { data: remotesForSelectedBase } = useProjectRemotes(
    projectPath,
    projectId,
    effectiveBaseBranch
  )
  const activeRemotes =
    remotesForSelectedBase && remotesForSelectedBase.length > 0
      ? remotesForSelectedBase
      : (remotes ?? [])

  // With several remotes (e.g. upstream + fork) the single "New Worktree"
  // action is ambiguous, so offer one explicit start point per remote instead.
  const remoteOptions =
    effectiveBaseBranch && activeRemotes.length > 1
      ? activeRemotes
      : EMPTY_REMOTES
  const hasRemoteOptions = remoteOptions.length > 0
  const remoteNameSet = useMemo(
    () => new Set(remoteOptions.map(r => r.name)),
    [remoteOptions]
  )

  // Options for the combobox: ensure default is present even if fetch lags.
  // Multi-remote cards prefix the remote themselves, so only short names go
  // in the picker there (skip "fork/feature" style entries).
  // Starred branches sort to the top, then alphabetical.
  const branchOptions = useMemo(() => {
    const set = new Set(branches)
    if (defaultBranch) set.add(defaultBranch)
    if (selectedBaseBranch) set.add(selectedBaseBranch)
    let options = Array.from(set)
    if (hasRemoteOptions) {
      options = options.filter(b => {
        const slash = b.indexOf('/')
        if (slash === -1) return true
        return !remoteNameSet.has(b.slice(0, slash))
      })
    }
    return options.sort((a, b) => {
      const aStar = starredBranches.has(a) ? 0 : 1
      const bStar = starredBranches.has(b) ? 0 : 1
      if (aStar !== bStar) return aStar - bStar
      return a.localeCompare(b)
    })
  }, [
    branches,
    defaultBranch,
    selectedBaseBranch,
    hasRemoteOptions,
    remoteNameSet,
    starredBranches,
  ])

  const toggleStarredBranch = (branch: string) => {
    if (!projectId) return
    const key = `${projectId}:${branch}`
    patchPreferences.mutate({
      favorite_base_branches: favoriteKeys.includes(key)
        ? favoriteKeys.filter(favorite => favorite !== key)
        : [...favoriteKeys, key],
    })
  }

  const handleRunClick = () => {
    if (!projectId) return
    if (runScripts.length === 0) {
      useUIStore.getState().setNewWorktreeModalOpen(false)
      useProjectsStore.getState().openProjectSettings(projectId, 'jean-json')
    }
  }

  const handleCreateClick = (baseBranch?: string) => {
    if (isInvalid) return
    onCreateWorktree(
      trimmedBranchName || undefined,
      baseBranch ?? effectiveBaseBranch
    )
    setCustomBranchName('')
  }

  // Enter in the branch name field creates from the first remote, matching the
  // "N" shortcut so both keyboard paths pick the same start point.
  const primaryRemote = remoteOptions[0]
  const primaryBaseBranch = primaryRemote
    ? `${primaryRemote.name}/${effectiveBaseBranch ?? defaultBranch}`
    : effectiveBaseBranch

  const baseBranchPicker = (
    <div className="mt-1 w-full max-w-[280px] flex flex-col items-center gap-0.5">
      <span className="text-2xs uppercase tracking-wide text-muted-foreground">
        Base branch
      </span>
      <Popover open={baseBranchOpen} onOpenChange={setBaseBranchOpen}>
        <PopoverTrigger asChild>
          <button
            type="button"
            role="combobox"
            aria-expanded={baseBranchOpen}
            aria-controls="quick-actions-base-branch-list"
            aria-label="Base branch"
            title={effectiveBaseBranch}
            disabled={isCreating}
            className={cn(
              'w-full flex items-center gap-1.5 px-2 py-1 text-xs rounded border border-border bg-background',
              'hover:bg-accent focus:outline-none focus:ring-1 focus:ring-ring',
              'disabled:opacity-50'
            )}
          >
            <GitBranch className="h-3 w-3 shrink-0 text-muted-foreground" />
            <span className="truncate flex-1 text-left font-mono">
              {isLoadingBranches && !effectiveBaseBranch
                ? 'Loading…'
                : (effectiveBaseBranch ?? 'Select branch')}
            </span>
            <ChevronsUpDown className="h-3 w-3 shrink-0 opacity-50" />
          </button>
        </PopoverTrigger>
        <PopoverContent
          id="quick-actions-base-branch-list"
          className="p-0 w-auto min-w-[240px] max-w-[min(36rem,var(--radix-popover-content-available-width))]"
          align="center"
          collisionPadding={8}
          onWheel={e => e.stopPropagation()}
        >
          <Command>
            <CommandInput placeholder="Search branches..." />
            <CommandList onWheel={e => e.stopPropagation()}>
              <CommandEmpty>
                {isLoadingBranches ? 'Loading branches…' : 'No branches found.'}
              </CommandEmpty>
              <CommandGroup>
                {branchOptions.map(branch => {
                  const isStarred = starredBranches.has(branch)
                  return (
                    <CommandItem
                      key={branch}
                      value={branch}
                      onSelect={() => {
                        // Use the closed-over name: cmdk lowercases the onSelect arg.
                        setSelectedBaseBranch(branch)
                        setBaseBranchOpen(false)
                      }}
                      className="pr-1"
                    >
                      <Check
                        className={cn(
                          'mr-2 h-3.5 w-3.5 shrink-0',
                          effectiveBaseBranch === branch
                            ? 'opacity-100'
                            : 'opacity-0'
                        )}
                      />
                      <span className="font-mono text-xs [overflow-wrap:anywhere] flex-1 min-w-0">
                        {branch}
                      </span>
                      {projectId && (
                        <button
                          type="button"
                          className={cn(
                            '-my-0.5 -mr-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded',
                            'text-muted-foreground transition-colors',
                            'hover:bg-muted hover:text-foreground',
                            'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring'
                          )}
                          aria-label={
                            isStarred ? `Unstar ${branch}` : `Star ${branch}`
                          }
                          aria-pressed={isStarred}
                          onClick={event => {
                            event.preventDefault()
                            event.stopPropagation()
                            toggleStarredBranch(branch)
                          }}
                          onPointerDown={event => {
                            // Prevent cmdk from selecting the item on press.
                            event.preventDefault()
                            event.stopPropagation()
                          }}
                        >
                          <Star
                            className={cn(
                              'h-3.5 w-3.5',
                              isStarred && 'fill-warning text-warning'
                            )}
                          />
                        </button>
                      )}
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            </CommandList>
          </Command>
        </PopoverContent>
      </Popover>
    </div>
  )

  const branchNameInput = (
    <>
      <input
        type="text"
        value={customBranchName}
        onChange={e => setCustomBranchName(e.target.value)}
        onKeyDown={e => {
          if (e.key === 'Enter' && !isCreating && !isInvalid)
            handleCreateClick(primaryBaseBranch)
        }}
        placeholder="Branch name (optional)"
        disabled={isCreating}
        aria-invalid={isInvalid}
        aria-label="Branch name"
        className={cn(
          'mt-1 w-full max-w-[280px] px-2 py-1 text-xs text-center rounded border bg-background focus:outline-none focus:ring-1 focus:ring-ring disabled:opacity-50',
          isInvalid ? 'border-destructive' : 'border-border'
        )}
      />
      {isInvalid && (
        <span className="text-xs text-destructive">Invalid branch name</span>
      )}
    </>
  )

  // The desktop app starts new worktrees from the draft composer: a prompt,
  // the model, and the base branch. The header's "Run on" picks the server.
  const showComposer = isDesktopWindow() && !!projectId && !!sourceProjectId

  return (
    <div className="flex flex-col flex-1 min-h-0 overflow-y-auto">
      {/* m-auto centers when content fits and keeps the top reachable when it overflows */}
      <div className="m-auto flex flex-col items-center w-full p-4 sm:p-10">
        {showComposer && projectId && sourceProjectId ? (
          <NewWorktreeDraftView
            sourceProjectId={sourceProjectId}
            embedded={{
              targetProjectId: projectId,
              onTargetChange: onTargetChange ?? (() => undefined),
              onDone: () =>
                useUIStore.getState().setNewWorktreeModalOpen(false),
            }}
          />
        ) : (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 sm:gap-6 w-full max-w-xl">
            {hasRemoteOptions ? (
              remoteOptions.map((remote, index) => {
                const baseBranch = `${remote.name}/${effectiveBaseBranch ?? defaultBranch}`
                const RemoteIcon = index === 0 ? Plus : GitFork
                return (
                  <button
                    type="button"
                    key={remote.name}
                    onClick={() => handleCreateClick(baseBranch)}
                    disabled={isCreating || isInvalid || !effectiveBaseBranch}
                    className={cn(
                      'relative flex flex-col items-center justify-center gap-3 sm:gap-4 p-4 sm:p-8 sm:h-full rounded-xl text-sm transition-colors',
                      'hover:bg-accent focus:outline-none focus:ring-2 focus:ring-ring',
                      'border border-border bg-card disabled:opacity-50'
                    )}
                  >
                    {isCreating ? (
                      <Loader2 className="h-10 w-10 shrink-0 text-muted-foreground animate-spin" />
                    ) : (
                      <RemoteIcon className="h-10 w-10 shrink-0 text-muted-foreground" />
                    )}
                    <div className="flex flex-col items-center gap-1.5">
                      <span className="font-medium text-base font-mono">
                        {baseBranch}
                      </span>
                      <span className="text-xs text-muted-foreground text-center">
                        {remote.repo
                          ? `New worktree from ${remote.repo}`
                          : `New worktree from the "${remote.name}" remote`}
                      </span>
                      {setupScript && (
                        <span className="text-xs text-muted-foreground/70 font-mono truncate max-w-[200px]">
                          Setup: {setupScript}
                        </span>
                      )}
                    </div>
                    {index === 0 && (
                      <Kbd className="absolute top-3 right-3">N</Kbd>
                    )}
                  </button>
                )
              })
            ) : (
              <>
                {/* Base Session button */}
                <button
                  type="button"
                  onClick={onBaseSession}
                  disabled={isCreating}
                  className={cn(
                    'relative flex flex-col items-center justify-center gap-4 p-4 sm:p-8 sm:h-full rounded-xl text-sm transition-colors',
                    'hover:bg-accent focus:outline-none focus:ring-2 focus:ring-ring',
                    'border border-border bg-card'
                  )}
                >
                  <GitBranch className="h-10 w-10 shrink-0 text-muted-foreground" />
                  <div className="flex flex-col items-center gap-1.5">
                    <span className="font-medium text-base">
                      {hasBaseSession
                        ? 'Switch to Base Session'
                        : 'New Base Session'}
                    </span>
                    <span className="text-xs text-muted-foreground text-center">
                      Work directly on the project folder
                    </span>
                  </div>
                  <Kbd className="absolute top-3 right-3">M</Kbd>
                </button>

                {/* New Worktree button */}
                <div
                  className={cn(
                    'relative flex flex-col items-center justify-center gap-3 sm:gap-4 sm:h-full p-4 sm:p-8 rounded-xl text-sm transition-colors',
                    'border border-border bg-card'
                  )}
                >
                  {isCreating ? (
                    <Loader2 className="h-10 w-10 shrink-0 text-muted-foreground animate-spin" />
                  ) : (
                    <Plus className="h-10 w-10 shrink-0 text-muted-foreground" />
                  )}
                  <div className="flex flex-col items-center gap-1.5">
                    <span className="font-medium text-base">New Worktree</span>
                    <span className="text-xs text-muted-foreground text-center">
                      Create an isolated branch for your task
                    </span>
                    {setupScript && (
                      <span className="text-xs text-muted-foreground/70 font-mono truncate max-w-[200px]">
                        Setup: {setupScript}
                      </span>
                    )}
                  </div>
                  {baseBranchPicker}
                  {branchNameInput}
                  <button
                    type="button"
                    onClick={() => handleCreateClick()}
                    disabled={isCreating || isInvalid}
                    className={cn(
                      'px-3 py-1 rounded text-xs transition-colors',
                      'bg-primary text-primary-foreground hover:bg-primary/90',
                      'focus:outline-none focus:ring-2 focus:ring-ring',
                      'disabled:opacity-50'
                    )}
                  >
                    Create
                  </button>
                  <Kbd className="absolute top-3 right-3">N</Kbd>
                </div>
              </>
            )}
          </div>
        )}

        {/* Shared base branch + branch name for the per-remote actions */}
        {hasRemoteOptions && !showComposer && (
          <div className="flex flex-col items-center gap-2 mt-6">
            {baseBranchPicker}
            {branchNameInput}
          </div>
        )}

        <div
          className={cn(
            'flex-wrap justify-center items-center gap-1 mt-6',
            hasRemoteOptions || projectId ? 'flex' : 'hidden'
          )}
        >
          {/* Base session stays available, just not as a headline action */}
          {(hasRemoteOptions || showComposer) && (
            <button
              type="button"
              onClick={onBaseSession}
              disabled={isCreating}
              className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground hover:bg-accent cursor-pointer transition-colors disabled:opacity-50"
            >
              <GitBranch className="h-4 w-4" />
              <span>
                {hasBaseSession ? 'Switch to Base Session' : 'New Base Session'}
              </span>
            </button>
          )}

          {showComposer && (
            <button
              type="button"
              onClick={() => handleCreateClick(primaryBaseBranch)}
              disabled={isCreating}
              className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground hover:bg-accent cursor-pointer transition-colors disabled:opacity-50"
            >
              {isCreating ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Plus className="h-4 w-4" />
              )}
              <span>Empty worktree</span>
            </button>
          )}

          {projectId && (
            <button
              type="button"
              onClick={() => setMultiModelOpen(true)}
              disabled={isCreating}
              className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground hover:bg-accent cursor-pointer transition-colors disabled:opacity-50"
            >
              <Layers className="h-4 w-4" />
              <span>Prompt multiple models</span>
            </button>
          )}

          {/* Configure jean.json - only show when not configured */}
          {runScripts.length === 0 && projectId && (
            <Tooltip>
              <TooltipTrigger asChild>
                <button
                  type="button"
                  onClick={handleRunClick}
                  className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground hover:bg-accent cursor-pointer transition-colors"
                >
                  <Settings className="h-4 w-4" />
                  <span>Configure jean.json</span>
                </button>
              </TooltipTrigger>
              <TooltipContent side="bottom">Configure jean.json</TooltipContent>
            </Tooltip>
          )}
        </div>
      </div>
      {/* Mounted only while open so its model queries stay idle. */}
      {projectId && multiModelOpen && (
        <MultiModelPromptDialog
          open
          onOpenChange={setMultiModelOpen}
          projectId={projectId}
        />
      )}
    </div>
  )
}
