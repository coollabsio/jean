import {
  useCallback,
  useMemo,
  useState,
  useRef,
  useEffect,
  forwardRef,
} from 'react'
import { useQueryClient } from '@tanstack/react-query'
import {
  CheckCircle2,
  XCircle,
  Clock,
  MinusCircle,
  Loader2,
  Wand2,
  RefreshCw,
  X,
  MoreHorizontal,
  RotateCw,
  Square,
} from '@/components/icons/reicon'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogTitle,
  MOBILE_FULLSCREEN_SAFE_AREA_CLASS,
} from '@/components/ui/dialog'
import {
  compactRowClass,
  ROW_ACTION_BUTTON,
  RowActions,
  RowAge,
} from '@/components/worktree/compact-list'
import { cn } from '@/lib/utils'
import { toast } from 'sonner'
import { invoke } from '@/lib/transport'
import { useUIStore } from '@/store/ui-store'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useWorkflowRuns, githubQueryKeys } from '@/services/github'
import { projectsQueryKeys, useProjects } from '@/services/projects'
import {
  useCreateSession,
  useSendMessage,
  useSetSessionBackend,
  useSetSessionModel,
  useSetSessionProvider,
  chatQueryKeys,
} from '@/services/chat'
import type { WorktreeSessions } from '@/types/chat'
import { useMagicPreferences } from '@/services/magic'
import { openExternal } from '@/lib/platform'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { ScrollArea } from '@/components/ui/scroll-area'
import { resolveBackend } from '@/lib/model-utils'
import { openMagicPromptInTerminal } from '@/lib/magic-prompt-session'
import { applyYoloInvestigationFixDirective } from '@/lib/investigation-prompt'
import {
  DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT,
  DEFAULT_PARALLEL_EXECUTION_PROMPT,
  DEFAULT_MAGIC_PROMPT_MODES,
  resolveMagicPromptProvider,
} from '@/types/preferences'
import type { WorkflowRun } from '@/types/github'
import type { Worktree } from '@/types/projects'
import {
  canRerunFailedJobs,
  getLatestFailedWorkflowRuns,
  isActiveWorkflowRun,
  isFailedWorkflowRun,
  isReusableWorkflowInvestigationSession,
  resolveOpenWorkflowWorktree,
} from './workflow-run-utils'

/** Extract the numeric run ID from a GitHub Actions URL */
function extractRunId(url: string): string {
  const match = url.match(/\/runs\/(\d+)/)
  return match?.[1] ?? ''
}

function RunStatusIcon({ run }: { run: WorkflowRun }) {
  if (isActiveWorkflowRun(run)) {
    return <Clock className="h-4 w-4 shrink-0 text-warning" />
  }
  switch (run.conclusion) {
    case 'success':
      return <CheckCircle2 className="h-4 w-4 shrink-0 text-success" />
    case 'failure':
    case 'startup_failure':
      return <XCircle className="h-4 w-4 shrink-0 text-destructive" />
    case 'cancelled':
    case 'skipped':
      return <MinusCircle className="h-4 w-4 shrink-0 text-muted-foreground" />
    default:
      return <MinusCircle className="h-4 w-4 shrink-0 text-muted-foreground" />
  }
}

type RunAction = 'cancel' | 'rerun-failed' | 'rerun-all'

const RUN_ACTION_TOASTS: Record<RunAction, { loading: string; done: string }> =
  {
    cancel: { loading: 'Stopping run...', done: 'Stop requested' },
    'rerun-failed': {
      loading: 'Rerunning failed jobs...',
      done: 'Failed jobs started again',
    },
    'rerun-all': {
      loading: 'Rerunning all jobs...',
      done: 'All jobs started again',
    },
  }

/** GitHub applies a stop or a rerun some seconds after it accepts the request. */
const RUN_ACTION_SETTLE_MS = 5000

function RunActionsMenu({
  run,
  onAction,
}: {
  run: WorkflowRun
  onAction: (run: WorkflowRun, action: RunAction) => void
}) {
  // Keys must not reach the modal's list navigation (React events bubble
  // through the menu portal).
  const stopKeys = (e: React.KeyboardEvent) => e.stopPropagation()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label="Run actions"
          onKeyDown={stopKeys}
          className={ROW_ACTION_BUTTON}
        >
          <MoreHorizontal className="size-3.5" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" onKeyDown={stopKeys}>
        {isActiveWorkflowRun(run) ? (
          <DropdownMenuItem
            variant="destructive"
            onSelect={() => onAction(run, 'cancel')}
          >
            <Square className="size-4" />
            Stop run
          </DropdownMenuItem>
        ) : (
          <>
            {canRerunFailedJobs(run) && (
              <DropdownMenuItem onSelect={() => onAction(run, 'rerun-failed')}>
                <RotateCw className="size-4" />
                Rerun failed jobs
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onSelect={() => onAction(run, 'rerun-all')}>
              <RefreshCw className="size-4" />
              Rerun all jobs
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

const HEADER_ICON_BUTTON =
  'inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50'

interface WorkflowGroup {
  workflowName: string
  totalCount: number
  failedCount: number
  latestStatus: 'success' | 'failure' | 'pending'
}

const SidebarItem = forwardRef<
  HTMLButtonElement,
  {
    label: string
    count: number
    latestStatus: 'success' | 'failure' | 'pending'
    isSelected: boolean
    isFocused: boolean
    onClick: () => void
  }
>(({ label, count, latestStatus, isSelected, isFocused, onClick }, ref) => {
  const countColor =
    latestStatus === 'success'
      ? 'text-success'
      : latestStatus === 'failure'
        ? 'text-destructive'
        : 'text-muted-foreground'

  return (
    <button
      type="button"
      ref={ref}
      onClick={onClick}
      className={cn(
        'flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-left text-sm transition-colors hover:bg-accent/60 sm:h-8 sm:w-full',
        (isSelected || isFocused) && 'bg-accent'
      )}
    >
      <span className="truncate sm:flex-1">{label}</span>
      <span className={cn('shrink-0 text-xs tabular-nums', countColor)}>
        {count}
      </span>
    </button>
  )
})
SidebarItem.displayName = 'SidebarItem'

export function WorkflowRunsModal() {
  const queryClient = useQueryClient()
  const createSession = useCreateSession()
  const sendMessage = useSendMessage()
  const setSessionBackend = useSetSessionBackend()
  const setSessionModel = useSetSessionModel()
  const setSessionProvider = useSetSessionProvider()

  const workflowRunsModalOpen = useUIStore(state => state.workflowRunsModalOpen)
  const workflowRunsModalProjectId = useUIStore(
    state => state.workflowRunsModalProjectId
  )
  const workflowRunsModalProjectPath = useUIStore(
    state => state.workflowRunsModalProjectPath
  )
  const workflowRunsModalBranch = useUIStore(
    state => state.workflowRunsModalBranch
  )
  const { data: projects } = useProjects()
  const targetServerId = projects?.find(
    project => project.id === workflowRunsModalProjectId
  )?.serverId
  const preferences = useMagicPreferences(
    { projectId: workflowRunsModalProjectId },
    targetServerId
  )
  const setWorkflowRunsModalOpen = useUIStore(
    state => state.setWorkflowRunsModalOpen
  )
  const markFailedWorkflowRunsSeen = useUIStore(
    state => state.markFailedWorkflowRunsSeen
  )

  const {
    data: result,
    isLoading,
    isFetching,
  } = useWorkflowRuns(
    workflowRunsModalOpen ? workflowRunsModalProjectPath : null,
    workflowRunsModalProjectId,
    workflowRunsModalBranch ?? undefined
  )

  const handleRefresh = useCallback(() => {
    if (workflowRunsModalProjectPath) {
      queryClient.invalidateQueries({
        queryKey: githubQueryKeys.workflowRuns(
          workflowRunsModalProjectPath,
          workflowRunsModalBranch ?? undefined
        ),
      })
    }
  }, [queryClient, workflowRunsModalProjectPath, workflowRunsModalBranch])

  const handleRunAction = useCallback(
    async (run: WorkflowRun, action: RunAction) => {
      const text = RUN_ACTION_TOASTS[action]
      const toastId = toast.loading(text.loading)
      const target = {
        projectPath: workflowRunsModalProjectPath,
        projectId: workflowRunsModalProjectId,
        runId: run.databaseId,
      }
      try {
        if (action === 'cancel') {
          await invoke('cancel_workflow_run', target)
        } else {
          await invoke('rerun_workflow_run', {
            ...target,
            failedOnly: action === 'rerun-failed',
          })
        }
        toast.success(`${text.done}: ${run.workflowName}`, { id: toastId })
        setTimeout(handleRefresh, RUN_ACTION_SETTLE_MS)
      } catch (error) {
        toast.error(`Failed: ${error}`, { id: toastId })
      }
      handleRefresh()
    },
    [workflowRunsModalProjectPath, workflowRunsModalProjectId, handleRefresh]
  )

  const runs = useMemo(() => result?.runs ?? [], [result?.runs])
  /** Unread failed run IDs for the current modal open (for "New" indicators). */
  const [unreadOnOpen, setUnreadOnOpen] = useState<Set<number>>(() => new Set())
  const [selectedWorkflow, setSelectedWorkflow] = useState<string | null>(null)
  const [focusedIndex, setFocusedIndex] = useState(0)
  const [focusedPane, setFocusedPane] = useState<'sidebar' | 'list'>('sidebar')
  const [sidebarFocusedIndex, setSidebarFocusedIndex] = useState(0)
  const sidebarRef = useRef<HTMLDivElement>(null)
  const itemRefs = useRef<(HTMLDivElement | null)[]>([])
  const sidebarItemRefs = useRef<(HTMLButtonElement | null)[]>([])

  // When the user opens workflow runs, mark current latest failures as seen so
  // badges clear across sidebar / header / worktree menus. Keep a session
  // snapshot of which IDs were unread so the list can still show "New".
  useEffect(() => {
    if (!workflowRunsModalOpen) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setUnreadOnOpen(new Set())
      return
    }
    if (runs.length === 0) return

    const seenSet = new Set(useUIStore.getState().seenFailedWorkflowRunIds)
    const latestFailed = getLatestFailedWorkflowRuns(runs)
    const unreadRunIds = latestFailed.flatMap(r =>
      seenSet.has(r.databaseId) ? [] : [r.databaseId]
    )
    if (unreadRunIds.length === 0) return

    // eslint-disable-next-line react-hooks/set-state-in-effect
    setUnreadOnOpen(prev => {
      let changed = false
      const next = new Set(prev)
      for (const id of unreadRunIds) {
        if (!next.has(id)) {
          next.add(id)
          changed = true
        }
      }
      return changed ? next : prev
    })
    markFailedWorkflowRunsSeen(unreadRunIds)
  }, [workflowRunsModalOpen, runs, markFailedWorkflowRunsSeen])

  const groups = useMemo(() => {
    const groupMap = new Map<string, WorkflowGroup>()
    for (const run of runs) {
      const existing = groupMap.get(run.workflowName)
      if (existing) {
        existing.totalCount++
        if (isFailedWorkflowRun(run)) existing.failedCount++
      } else {
        // First occurrence per workflow = latest (runs are sorted by date)
        const status: WorkflowGroup['latestStatus'] = isActiveWorkflowRun(run)
          ? 'pending'
          : isFailedWorkflowRun(run)
            ? 'failure'
            : run.conclusion === 'success'
              ? 'success'
              : 'pending'
        groupMap.set(run.workflowName, {
          workflowName: run.workflowName,
          totalCount: 1,
          failedCount: isFailedWorkflowRun(run) ? 1 : 0,
          latestStatus: status,
        })
      }
    }
    return Array.from(groupMap.values()).sort((a, b) =>
      a.workflowName.localeCompare(b.workflowName)
    )
  }, [runs])

  const displayedRuns = useMemo(() => {
    if (!selectedWorkflow) return runs
    return runs.filter(run => run.workflowName === selectedWorkflow)
  }, [runs, selectedWorkflow])

  const scrollFocusedItemIntoView = useCallback((index: number) => {
    requestAnimationFrame(() => {
      itemRefs.current[index]?.scrollIntoView({ block: 'nearest' })
    })
  }, [])

  const scrollSidebarItemIntoView = useCallback((index: number) => {
    requestAnimationFrame(() => {
      sidebarItemRefs.current[index]?.scrollIntoView({ block: 'nearest' })
    })
  }, [])

  // Reset focus when modal opens or runs change (scroll in the same turn)
  useEffect(() => {
    if (workflowRunsModalOpen) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setSelectedWorkflow(null)

      setFocusedIndex(0)

      setFocusedPane('sidebar')

      setSidebarFocusedIndex(0)
      requestAnimationFrame(() => sidebarRef.current?.focus())
      scrollFocusedItemIntoView(0)
      scrollSidebarItemIntoView(0)
    }
  }, [
    workflowRunsModalOpen,
    runs.length,
    scrollFocusedItemIntoView,
    scrollSidebarItemIntoView,
  ])

  const handleOpenChange = useCallback(
    (open: boolean) => {
      setWorkflowRunsModalOpen(open)
    },
    [setWorkflowRunsModalOpen]
  )

  const handleRunClick = useCallback((url: string) => {
    openExternal(url)
  }, [])

  const handleInvestigate = useCallback(
    async (run: WorkflowRun) => {
      const projectId = workflowRunsModalProjectId

      // Close modal immediately
      setWorkflowRunsModalOpen(false)

      // Build the investigate prompt
      const customPrompt = preferences?.magic_prompts?.investigate_workflow_run
      const template =
        customPrompt && customPrompt.trim()
          ? customPrompt
          : DEFAULT_INVESTIGATE_WORKFLOW_RUN_PROMPT

      const runId = extractRunId(run.url)

      // Fall back to the user's currently-selected model (like useInvestigateHandlers does)
      const storeState = useChatStore.getState()
      const currentActiveSessionId =
        storeState.activeSessionIds[storeState.activeWorktreeId ?? ''] ?? ''
      const currentModel =
        storeState.selectedModels[currentActiveSessionId] ?? 'sonnet'
      const investigateModel =
        preferences?.magic_prompt_models?.investigate_workflow_run_model ??
        currentModel
      const investigateMode =
        preferences?.magic_prompt_modes?.investigate_workflow_run_mode ??
        DEFAULT_MAGIC_PROMPT_MODES.investigate_workflow_run_mode
      const prompt = applyYoloInvestigationFixDirective(
        template
          .replace(/\{workflowName\}/g, run.workflowName)
          .replace(/\{runUrl\}/g, run.url)
          .replace(/\{runId\}/g, runId)
          .replace(/\{branch\}/g, run.headBranch)
          .replace(/\{displayTitle\}/g, run.displayTitle),
        investigateMode
      )
      const investigateProvider = resolveMagicPromptProvider(
        preferences?.magic_prompt_providers,
        'investigate_workflow_run_provider',
        preferences?.default_provider
      )
      const investigateBackend = resolveBackend(investigateModel)
      // Prefer the Magic Prompt effort override (e.g. Medium for Grok). Never hardcode
      // Claude thinking levels like "think" — that ignores the configured effort and
      // shows the wrong badge for effort-based backends (Grok/Codex/Pi/OpenCode).
      const investigateEffort =
        preferences?.magic_prompt_efforts?.investigate_workflow_run_effort ??
        undefined
      const investigateCustomProfile =
        investigateProvider && investigateProvider !== '__anthropic__'
          ? preferences?.custom_cli_profiles?.find(
              p => p.name === investigateProvider
            )?.name
          : undefined

      // --- Find/create the target worktree ---
      let targetWorktreeId: string | null = null
      let targetWorktreePath: string | null = null

      if (projectId) {
        // The merged list holds remote projects under scoped ids.
        const project = projects?.find(p => p.id === projectId)

        if (project) {
          let worktrees: Worktree[] = []
          try {
            worktrees = await queryClient.fetchQuery({
              queryKey: projectsQueryKeys.worktrees(project.id),
              queryFn: () =>
                invoke<Worktree[]>('list_worktrees', {
                  projectId: project.id,
                }),
              staleTime: 1000 * 60,
            })
          } catch (err) {
            console.error('[WF-MODAL] Failed to fetch worktrees:', err)
          }

          const isUsable = (w: Worktree) => !w.status || w.status === 'ready'

          if (worktrees.length > 0) {
            const matching = worktrees.find(
              w => w.branch === run.headBranch && isUsable(w)
            )
            if (matching) {
              targetWorktreeId = matching.id
              targetWorktreePath = matching.path
            } else {
              const base = worktrees.find(w => isUsable(w))
              if (base) {
                targetWorktreeId = base.id
                targetWorktreePath = base.path
              }
            }
          }

          // No usable worktrees — create the base session
          if (!targetWorktreeId) {
            try {
              const baseSession = await invoke<Worktree>(
                'create_base_session',
                { projectId: project.id }
              )
              queryClient.invalidateQueries({
                queryKey: projectsQueryKeys.worktrees(project.id),
              })
              targetWorktreeId = baseSession.id
              targetWorktreePath = baseSession.path
            } catch (error) {
              console.error('[WF-MODAL] Failed to create base session:', error)
              toast.error(`Failed to open base session: ${error}`)
              return
            }
          }

          // Expand project in sidebar
          useProjectsStore.getState().expandProject(project.id)
        }
      }

      // Final fallback: use active worktree
      if (!targetWorktreeId || !targetWorktreePath) {
        const chatState = useChatStore.getState()
        const modalWorktreeId = useUIStore.getState().sessionChatModalWorktreeId
        const cachedWorktreeLists = queryClient
          .getQueriesData<Worktree[]>({
            queryKey: projectsQueryKeys.all,
          })
          .flatMap(([queryKey, data]) =>
            queryKey[1] === 'worktrees' && Array.isArray(data) ? [data] : []
          )
        const openWorktree = resolveOpenWorkflowWorktree(
          chatState.activeWorktreeId,
          chatState.activeWorktreePath,
          modalWorktreeId,
          cachedWorktreeLists
        )
        targetWorktreeId = openWorktree?.id ?? null
        targetWorktreePath = openWorktree?.path ?? null
      }

      if (!targetWorktreeId || !targetWorktreePath) {
        toast.error('No worktree found for this branch')
        return
      }

      const worktreeId = targetWorktreeId
      const worktreePath = targetWorktreePath

      // Check if we're currently on the project canvas (no active worktree path)
      const { activeWorktreePath, setActiveWorktree, setActiveSession } =
        useChatStore.getState()
      const { selectWorktree } = useProjectsStore.getState()
      const isOnProjectCanvas = !activeWorktreePath

      if (isOnProjectCanvas) {
        // Stay on project canvas — just select worktree in sidebar
        selectWorktree(worktreeId)
      } else {
        // Already inside a worktree — navigate to target worktree
        setActiveWorktree(worktreeId, worktreePath)
        selectWorktree(worktreeId)
      }

      const openSessionModal = (sessionId: string) => {
        if (isOnProjectCanvas) {
          // On project canvas — let ProjectCanvasView auto-open the session modal overlay
          useUIStore
            .getState()
            .markWorktreeForAutoOpenSession(worktreeId, sessionId)
        } else {
          // Inside a worktree — dispatch event for ProjectCanvasView to handle
          window.dispatchEvent(
            new CustomEvent('open-session-modal', {
              detail: { sessionId },
            })
          )
        }
      }

      const sendInvestigateToSession = (sessionId: string) => {
        setActiveSession(worktreeId, sessionId)

        const {
          addSendingSession,
          setLastSentMessage,
          setError,
          setSelectedModel,
          setSelectedProvider,
          setSelectedBackend,
          setExecutionMode,
          setExecutingMode,
          setEffortLevel,
        } = useChatStore.getState()

        setLastSentMessage(sessionId, prompt)
        setError(sessionId, null)
        addSendingSession(sessionId)
        setSelectedModel(sessionId, investigateModel)
        setSelectedProvider(sessionId, investigateProvider)
        setSelectedBackend(sessionId, investigateBackend)
        setExecutionMode(sessionId, investigateMode)
        setExecutingMode(sessionId, investigateMode)
        if (investigateEffort) {
          setEffortLevel(sessionId, investigateEffort)
        }

        // Persist model/backend/provider to session on disk
        setSessionBackend.mutate({
          sessionId,
          worktreeId,
          worktreePath,
          backend: investigateBackend,
        })
        setSessionModel.mutate({
          sessionId,
          worktreeId,
          worktreePath,
          model: investigateModel,
        })
        setSessionProvider.mutate({
          sessionId,
          worktreeId,
          worktreePath,
          provider: investigateProvider,
        })

        sendMessage.mutate({
          sessionId,
          worktreeId,
          worktreePath,
          message: prompt,
          model: investigateModel,
          executionMode: investigateMode,
          effortLevel: investigateEffort ?? undefined,
          backend: investigateBackend,
          customProfileName: investigateCustomProfile,
          parallelExecutionPrompt:
            preferences?.magic_prompts?.parallel_execution ??
            DEFAULT_PARALLEL_EXECUTION_PROMPT,
          chromeEnabled: preferences?.chrome_enabled ?? false,
          aiLanguage: preferences?.ai_language,
        })

        openSessionModal(sessionId)
      }

      try {
        const terminalSession = await openMagicPromptInTerminal({
          newSessionKind: preferences?.default_new_session_kind,
          worktreeId,
          worktreePath,
          name: `Investigate: ${run.workflowName}`,
          prompt,
          promptBackend: investigateBackend,
          executionMode: investigateMode,
        })
        if (terminalSession) {
          openSessionModal(terminalSession.id)
          return
        }
      } catch (error) {
        console.error('[WF-MODAL] Failed to open terminal session:', error)
        toast.error(`Failed to create session: ${error}`)
        return
      }

      // Check if worktree already has an empty session we can reuse
      let existingSessions: WorktreeSessions | null = null
      try {
        existingSessions = await queryClient.fetchQuery({
          queryKey: chatQueryKeys.sessions(worktreeId),
          queryFn: () =>
            invoke<WorktreeSessions>('get_sessions', {
              worktreeId,
              worktreePath,
            }),
          staleTime: 1000 * 5,
        })
      } catch {
        // Ignore — we'll create a new session below
      }

      const emptySession = existingSessions?.sessions?.find(
        isReusableWorkflowInvestigationSession
      )

      if (emptySession) {
        sendInvestigateToSession(emptySession.id)
      } else {
        createSession.mutate(
          { worktreeId, worktreePath },
          {
            onSuccess: session => {
              sendInvestigateToSession(session.id)
            },
            onError: error => {
              console.error('[WF-MODAL] Failed to create session:', error)
              toast.error(`Failed to create session: ${error}`)
            },
          }
        )
      }
    },
    [
      workflowRunsModalProjectId,
      projects,
      setWorkflowRunsModalOpen,
      queryClient,
      createSession,
      sendMessage,
      setSessionBackend,
      setSessionModel,
      setSessionProvider,
      preferences,
    ]
  )

  // Sidebar items: "All" + each group
  const sidebarItems = useMemo(() => {
    return [null, ...groups.map(g => g.workflowName)] as (string | null)[]
  }, [groups])

  const handleSidebarSelect = useCallback(
    (index: number) => {
      setSelectedWorkflow(sidebarItems[index] ?? null)
      setSidebarFocusedIndex(index)
      scrollSidebarItemIntoView(index)
      // Reset list focus with the filter change (no chained effect)
      setFocusedIndex(0)
      scrollFocusedItemIntoView(0)
    },
    [sidebarItems, scrollFocusedItemIntoView, scrollSidebarItemIntoView]
  )

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === 'r') {
        e.preventDefault()
        handleRefresh()
        return
      }
      if (focusedPane === 'sidebar') {
        switch (e.key) {
          case 'ArrowDown':
          case 'j': {
            e.preventDefault()
            const next = Math.min(
              sidebarFocusedIndex + 1,
              sidebarItems.length - 1
            )
            handleSidebarSelect(next)
            break
          }
          case 'ArrowUp':
          case 'k': {
            e.preventDefault()
            const prev = Math.max(sidebarFocusedIndex - 1, 0)
            handleSidebarSelect(prev)
            break
          }
          case 'ArrowRight':
          case 'l':
            e.preventDefault()
            setFocusedPane('list')
            setFocusedIndex(0)
            scrollFocusedItemIntoView(0)
            break
        }
      } else {
        switch (e.key) {
          case 'ArrowDown':
          case 'j': {
            e.preventDefault()
            const next = Math.min(focusedIndex + 1, displayedRuns.length - 1)
            setFocusedIndex(next)
            scrollFocusedItemIntoView(next)
            break
          }
          case 'ArrowUp':
          case 'k': {
            e.preventDefault()
            const next = Math.max(focusedIndex - 1, 0)
            setFocusedIndex(next)
            scrollFocusedItemIntoView(next)
            break
          }
          case 'ArrowLeft':
          case 'h':
            e.preventDefault()
            setFocusedPane('sidebar')
            break
          case 'Enter': {
            e.preventDefault()
            const run = displayedRuns[focusedIndex]
            if (run) handleRunClick(run.url)
            break
          }
          case 'm': {
            e.preventDefault()
            const run = displayedRuns[focusedIndex]
            if (run && isFailedWorkflowRun(run)) handleInvestigate(run)
            break
          }
        }
      }
    },
    [
      focusedPane,
      sidebarItems,
      sidebarFocusedIndex,
      handleSidebarSelect,
      displayedRuns,
      focusedIndex,
      handleRunClick,
      handleInvestigate,
      handleRefresh,
      scrollFocusedItemIntoView,
    ]
  )

  return (
    <Dialog open={workflowRunsModalOpen} onOpenChange={handleOpenChange}>
      <DialogContent
        showCloseButton={false}
        className={`!w-screen !h-dvh !max-w-screen !max-h-none !rounded-none gap-0 p-0 sm:!w-[calc(100vw-4rem)] sm:!max-w-[calc(100vw-4rem)] sm:!h-[85vh] sm:!rounded-lg flex flex-col overflow-hidden ${MOBILE_FULLSCREEN_SAFE_AREA_CLASS}`}
      >
        <div className="flex h-10 shrink-0 items-center gap-2 border-b border-border px-3">
          <DialogTitle className="min-w-0 flex-1 truncate text-sm font-medium">
            Workflow runs
            {workflowRunsModalBranch && (
              <span className="text-muted-foreground">
                {' '}
                · {workflowRunsModalBranch}
              </span>
            )}
          </DialogTitle>
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                onClick={handleRefresh}
                disabled={isFetching}
                aria-label="Refresh workflow runs"
                className={HEADER_ICON_BUTTON}
              >
                <RefreshCw
                  className={cn('size-3.5', isFetching && 'animate-spin')}
                />
              </button>
            </TooltipTrigger>
            <TooltipContent>Refresh</TooltipContent>
          </Tooltip>
          <DialogClose aria-label="Close" className={HEADER_ICON_BUTTON}>
            <X className="size-3.5" />
          </DialogClose>
        </div>

        {isLoading ? (
          <div className="flex items-center justify-center py-8">
            <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
          </div>
        ) : runs.length === 0 ? (
          <div className="py-8 text-center text-sm text-muted-foreground">
            No workflow runs found
          </div>
        ) : (
          <div
            ref={sidebarRef}
            role="group"
            aria-label="Workflow runs"
            tabIndex={0}
            onKeyDown={handleKeyDown}
            className="flex min-h-0 flex-1 flex-col outline-none sm:flex-row"
          >
            {/* Workflow filter: chip row on mobile, side column on desktop */}
            <div className="flex shrink-0 gap-1 overflow-x-auto border-b border-border px-2 py-1.5 sm:w-64 sm:flex-col sm:gap-0 sm:overflow-x-hidden sm:overflow-y-auto sm:border-r sm:border-b-0 sm:py-1">
              {sidebarItems.map((workflowName, idx) => {
                const group = workflowName
                  ? groups.find(g => g.workflowName === workflowName)
                  : null
                return (
                  <SidebarItem
                    key={workflowName ?? '__all__'}
                    ref={el => {
                      sidebarItemRefs.current[idx] = el
                    }}
                    label={workflowName ?? 'All'}
                    count={group ? group.totalCount : runs.length}
                    latestStatus={
                      group
                        ? group.latestStatus
                        : (result?.failedCount ?? 0) > 0
                          ? 'failure'
                          : runs.length > 0
                            ? 'success'
                            : 'pending'
                    }
                    isSelected={selectedWorkflow === workflowName}
                    isFocused={
                      focusedPane === 'sidebar' && sidebarFocusedIndex === idx
                    }
                    onClick={() => {
                      setSelectedWorkflow(workflowName)
                      setSidebarFocusedIndex(idx)
                      scrollSidebarItemIntoView(idx)
                      setFocusedIndex(0)
                      scrollFocusedItemIntoView(0)
                    }}
                  />
                )
              })}
            </div>

            {/* Run list */}
            <ScrollArea className="min-h-0 min-w-0 flex-1">
              <div className="px-2 py-1">
                {displayedRuns.map((run, index) => {
                  const isSelected =
                    focusedPane === 'list' && index === focusedIndex
                  return (
                    // react-doctor-disable-next-line react-doctor/no-static-element-interactions, react-doctor/click-events-have-key-events -- pointer mirror of the modal's arrow/Enter keyboard navigation over focusedIndex
                    <div
                      key={run.databaseId}
                      ref={el => {
                        itemRefs.current[index] = el
                      }}
                      className={compactRowClass(isSelected, false, false)}
                      onClick={() => handleRunClick(run.url)}
                      onMouseEnter={() => {
                        setFocusedIndex(index)
                        setFocusedPane('list')
                      }}
                    >
                      <RunStatusIcon run={run} />
                      <span className="min-w-0 max-w-[40%] shrink-0 truncate font-medium">
                        {run.workflowName}
                      </span>
                      <span className="min-w-0 flex-1 truncate text-muted-foreground">
                        {run.displayTitle}
                      </span>
                      <span className="max-w-32 shrink-0 truncate rounded bg-muted px-1 py-0.5 text-2xs text-muted-foreground max-sm:hidden">
                        {run.headBranch}
                      </span>
                      {unreadOnOpen.has(run.databaseId) && (
                        <span className="shrink-0 rounded bg-info/15 px-1 py-0.5 text-2xs font-medium text-info">
                          New
                        </span>
                      )}
                      {isFailedWorkflowRun(run) ? (
                        <Tooltip>
                          <TooltipTrigger asChild>
                            <button
                              type="button"
                              aria-label="Investigate this failure"
                              onClick={e => {
                                e.stopPropagation()
                                handleInvestigate(run)
                              }}
                              className={ROW_ACTION_BUTTON}
                            >
                              <Wand2 className="size-3.5" />
                            </button>
                          </TooltipTrigger>
                          <TooltipContent>
                            Investigate this failure (M)
                          </TooltipContent>
                        </Tooltip>
                      ) : (
                        <span aria-hidden className="size-6 shrink-0" />
                      )}
                      <RowActions shown={isSelected}>
                        <RunActionsMenu run={run} onAction={handleRunAction} />
                      </RowActions>
                      <RowAge date={run.createdAt} />
                    </div>
                  )
                })}
              </div>
            </ScrollArea>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}

export default WorkflowRunsModal
