import { Kbd } from '@/components/ui/kbd'
import { useNewWorktreeFromBranch } from '@/components/projects/useNewWorktreeFromBranch'
import { createPortal } from 'react-dom'
import {
  TITLEBAR_ACTIONS_SLOT_ID,
  TITLEBAR_BREADCRUMB_SLOT_ID,
  TITLEBAR_CENTER_SLOT_ID,
  TITLEBAR_PROJECT_MENU_SLOT_ID,
  TITLEBAR_THREAD_DETAILS_SLOT_ID,
  useTitleBarSlot,
} from '@/components/titlebar/breadcrumb-slot'
import {
  draggable,
  dropTargetForElements,
  monitorForElements,
} from '@atlaskit/pragmatic-drag-and-drop/element/adapter'
import { combine } from '@atlaskit/pragmatic-drag-and-drop/combine'
import {
  attachClosestEdge,
  type Edge,
} from '@atlaskit/pragmatic-drag-and-drop-hitbox/closest-edge'
import {
  Fragment,
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  Suspense,
} from 'react'
import { useQueries, useQueryClient } from '@tanstack/react-query'
import { invoke } from '@/lib/transport'
import { requestImportExistingWorktree } from '@/lib/import-existing-worktree'
import { cn } from '@/lib/utils'
import { lazyWithPreload, preloadWhenIdle } from '@/lib/lazy-preload'
import { MODAL_TERMINAL_PRIMARY_ROW_CLASS } from '@/components/chat/modal-terminal-layout'
import {
  canOpenInEditor,
  canOpenInFinder,
  canOpenInTerminal,
} from '@/lib/environment'
import {
  Search,
  X,
  ArrowUpDown,
  Layers,
  Settings,
  Download,
  Plus,
  FileJson,
  Activity,
  AlertCircle,
  CircleDot,
  Check,
  GitPullRequestArrow,
  ShieldAlert,
  Code,
  ExternalLink,
  Category,
  Folder,
  MoreHorizontal,
  FolderOpen,
  Terminal,
  Trash2,
  GripVertical,
} from '@/components/icons/reicon'
import { Button, raisedToolbar } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { BottomSheet } from '@/components/ui/bottom-sheet'
import {
  useProjectsBootstrap,
  useProjects,
  useJeanConfig,
  isTauri,
  useCreateBaseSession,
  useOpenProjectOnGitHub,
  useOpenProjectWorktreesFolder,
  useOpenWorktreeInEditor,
  useOpenWorktreeInFinder,
  useOpenWorktreeInTerminal,
  useRemoveProject,
  useReorderWorktrees,
  projectsQueryKeys,
  CANVAS_GC_TIME,
  type PackageScript,
  useAutoFixStatus,
  useSetAutoFixIssueSkipped,
} from '@/services/projects'
import { chatQueryKeys, cancelChatMessage } from '@/services/chat'
import { CanvasLoadingView } from './CanvasLoadingView'
import {
  useDependabotAlerts,
  useGitHubIssues,
  useGitHubPRs,
  useRepositoryAdvisories,
  useWorkflowRuns,
} from '@/services/github'
import { useGhCliAuth } from '@/services/gh-cli'
import { providerLabels, useProjectGitProvider } from '@/services/git-provider'
import { fetchWorktreesStatus, useGitStatus } from '@/services/git-status'
import { useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import { useTerminalStore } from '@/store/terminal-store'
import {
  DEFAULT_WORKTREE_GROUP_MODE,
  isBaseSession,
  type Project,
  type Worktree,
  type WorktreeGroupMode,
} from '@/types/projects'
import { getEditorLabel, getTerminalLabel } from '@/types/preferences'
import type { LabelData, Session, WorktreeSessions } from '@/types/chat'
import { countUnreadFailedWorkflowRuns } from '@/components/shared/workflow-run-utils'

import { LabelModal } from '@/components/chat/LabelModal'
import {
  countWorktreesWithLabel,
  deleteLabelFromRegistry,
  getWorktreeLabels,
  getPinnedWorktreeLabelTabs,
  mergeLabelRegistry,
  mergePinnedLabels,
  removeLabelFromLabels,
  setLabelPinned,
  type PinnedWorktreeLabelTab,
  updateWorktreeLabelsByName,
} from '@/lib/worktree-labels'
import {
  type SessionCardData,
  createSessionCardDataCache,
  groupCardsByStatus,
  flattenGroups,
} from '@/components/chat/session-card-utils'
import {
  resolveActiveSessionId,
  resolvePersistedActiveSessionId,
} from '@/components/chat/session-lifecycle'
import { WorktreeSetupCard } from '@/components/chat/WorktreeSetupCard'
import { ScriptsSubmenu } from '@/components/open-in/ScriptsSubmenu'
import { useCanvasStoreState } from '@/components/chat/hooks/useCanvasStoreState'
import {
  type WorktreeSortMode,
  compareWorktreesForCanvasSort,
  getWorktreeLastActivity,
} from '@/components/projects/worktree-sort-utils'
import { usePlanApproval } from '@/components/chat/hooks/usePlanApproval'
import { useClearContextApproval } from '@/components/chat/hooks/useClearContextApproval'
import { useWorktreeApproval } from '@/components/chat/hooks/useWorktreeApproval'
import { useCanvasKeyboardNav } from '@/components/chat/hooks/useCanvasKeyboardNav'
import { useCanvasShortcutEvents } from '@/components/chat/hooks/useCanvasShortcutEvents'
import { useDeleteWorktree } from '@/services/projects'
import { usePreferences } from '@/services/preferences'
import { hasLinearAccess } from '@/services/linear'
import { hasSentryAccess } from '@/services/sentry'
import { hasPlaneAccess } from '@/services/plane'
import { hasOrbitAccess } from '@/services/orbit'
import { DEFAULT_KEYBINDINGS, formatShortcutDisplay } from '@/types/keybindings'
import { ThreadDetailsButton } from '@/components/chat/toolbar/ThreadDetailsButton'
import { SettingsTargetProvider } from '@/lib/settings-target'
import { CloseWorktreeDialog } from '@/components/chat/CloseWorktreeDialog'
import { useIsMobile } from '@/hooks/use-mobile'
import { hasBackendTransport } from '@/lib/environment'
import { consumeWebReloadState } from '@/lib/web-reload-state'
import { useLatestRef } from '@/hooks/useLatestRef'
import {
  shouldDisableWorktreeTextSelection,
  shouldShowWorktreeLabelContextMenu,
} from './worktree-label-context'
import {
  CANVAS_FILTER_TABS,
  getCanvasFilterTabCount,
  getCanvasWorktreeSearchTerms,
  isLabelFilterTab,
  matchesCanvasFilterTab,
  shouldShowCanvasWorktreeSection,
  type CanvasFilterTab,
  type CanvasPredefinedFilterTab,
  type CanvasPredefinedFilterTabItem,
} from './canvas-worktree-filters'
import { MrRobotQueue, MrRobotStatusBar } from './MrRobotPanel'
import { getRobotWorktreeState } from './mr-robot-state'
import { CanvasWorktreeRow, getSessionMetrics } from './CanvasWorktreeRow'
import { ListGroupHeader } from '@/components/worktree/compact-list'
import { CanvasServerGroupHeader } from './CanvasServerGroupHeader'
import {
  moveServerGroup,
  orderServerGroups,
  sortByServerGroup,
} from './canvas-server-groups'
import { serverTagName } from '@/components/projects/ServerTag'
import { projectServerId } from '@/components/projects/server-filter'
import {
  CANVAS_ROW_STATE_LABELS,
  getCanvasRowState,
  sortByCanvasRowState,
  type CanvasRowState,
} from './canvas-row-state'
const GitDiffModal = lazyWithPreload(() =>
  import('@/components/chat/GitDiffModal').then(mod => ({
    default: mod.GitDiffModal,
  }))
)
const LinkedProjectsModal = lazyWithPreload(() =>
  import('@/components/magic/LinkedProjectsModal').then(mod => ({
    default: mod.LinkedProjectsModal,
  }))
)
// The session modal holds the whole chat window. Loading it with the
// canvas would make the canvas wait for it.
const SessionChatModal = lazyWithPreload(() =>
  import('@/components/chat/SessionChatModal').then(mod => ({
    default: mod.SessionChatModal,
  }))
)
import type { DiffRequest } from '@/types/git-diff'
import { toast } from 'sonner'
import {
  DRAG_SCOPE_CANVAS_WORKTREE_LIST,
  isWorktreeDragData,
} from '@/lib/drag-and-drop/types'
import { reorderWithClosestEdge } from '@/lib/drag-and-drop/reorder'
import { announceDrag } from '@/lib/drag-and-drop/live-region'
import { DropIndicator } from '@/components/drag-and-drop/DropIndicator'
import {
  applyWorktreeDropSnapshot,
  emptyWorktreeDropSnapshot,
  getSnapshotFromWorktreeDropTarget,
  getSnapshotFromWorktreeElement,
  getWorktreeDropTargetForScope,
  getWorktreeElementFromEventTarget,
  getWorktreeElementFromPoint,
  type WorktreeDropSnapshot,
  type WorktreeReorderDragState,
} from '@/lib/drag-and-drop/worktree-reorder-ux'
import { openCanvasConflictResolution } from './conflict-resolution-navigation'
import { getCanvasDiffRequest } from './canvas-diff-request'
import { resolveModalWorktreeSnapshot } from './modal-worktree-snapshot'
import { useCanvasServerMembers } from './useCanvasServerMembers'

interface ProjectCanvasViewProps {
  projectId: string
  project: Project
}

const EMPTY_PINNED_LABELS: LabelData[] = []
const EMPTY_LABELS: LabelData[] = []

const WORKTREE_GROUP_OPTIONS: { value: WorktreeGroupMode; label: string }[] = [
  { value: 'state', label: 'Status' },
  { value: 'server', label: 'Jean instance' },
]

const EMPTY_SERVER_GROUP_ORDER: string[] = []

const WORKTREE_SORT_OPTIONS: { value: WorktreeSortMode; label: string }[] = [
  { value: 'created', label: 'Creation date' },
  { value: 'last_activity', label: 'Last activity' },
  { value: 'manual', label: 'Manual' },
]

interface WorktreeSection {
  worktree: Worktree
  cards: SessionCardData[]
  deletedSessionActivityAt?: number
  isPending?: boolean
}

function CanvasOptionSheet<T extends string>({
  open,
  onOpenChange,
  title,
  description,
  options,
  value,
  onSelect,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description: string
  options: { value: T; label: string }[]
  value: T
  onSelect: (value: T) => void
}) {
  return (
    <BottomSheet
      open={open}
      onOpenChange={onOpenChange}
      title={title}
      description={description}
    >
      {options.map(option => {
        const selected = option.value === value
        return (
          <button
            key={option.value}
            type="button"
            className={cn(
              'flex min-h-12 w-full items-center gap-3 rounded-lg px-3 text-left active:bg-accent',
              selected && 'bg-accent'
            )}
            aria-pressed={selected}
            onClick={() => {
              onSelect(option.value)
              onOpenChange(false)
            }}
          >
            <span className="flex-1 font-medium">{option.label}</span>
            {selected && <Check className="h-4 w-4 shrink-0" />}
          </button>
        )
      })}
    </BottomSheet>
  )
}

function canManuallyReorderWorktree(worktree: Worktree): boolean {
  return (
    !isBaseSession(worktree) &&
    (!worktree.status ||
      worktree.status === 'ready' ||
      worktree.status === 'error')
  )
}

type CanvasWorktreeDragState = WorktreeReorderDragState

function SortableCanvasWorktreeSection({
  section,
  group,
  disabled,
  isDragging,
  closestEdge,
  projectId,
  children,
}: {
  section: WorktreeSection
  /** Rows can only be dropped on rows of the same group. */
  group: string
  disabled: boolean
  isDragging: boolean
  closestEdge: Edge | null
  projectId: string
  children: React.ReactNode
}) {
  const elementRef = useRef<HTMLDivElement | null>(null)
  const dragHandleRef = useRef<HTMLButtonElement | null>(null)

  useEffect(() => {
    const element = elementRef.current
    if (!element) return

    const cleanupFns = [
      dropTargetForElements({
        element,
        canDrop: ({ source }) => {
          return (
            !disabled &&
            isWorktreeDragData(source.data) &&
            source.data.projectId === projectId &&
            source.data.scope === DRAG_SCOPE_CANVAS_WORKTREE_LIST &&
            source.data.worktreeId !== section.worktree.id &&
            source.data.group === group
          )
        },
        getData: ({ input, element }) => {
          return attachClosestEdge(
            {
              type: 'worktree-section',
              projectId,
              worktreeId: section.worktree.id,
              scope: DRAG_SCOPE_CANVAS_WORKTREE_LIST,
            },
            {
              input,
              element,
              allowedEdges: ['top', 'bottom'],
            }
          )
        },
      }),
    ]

    const dragHandle = dragHandleRef.current
    if (!disabled && dragHandle) {
      cleanupFns.push(
        draggable({
          element,
          dragHandle,
          canDrag: () => !disabled,
          getInitialData: () => ({
            type: 'worktree-section',
            projectId,
            worktreeId: section.worktree.id,
            scope: DRAG_SCOPE_CANVAS_WORKTREE_LIST,
            group,
          }),
        })
      )
    }

    return combine(...cleanupFns)
  }, [disabled, projectId, group, section.worktree.id])

  return (
    <div
      ref={elementRef}
      data-pdnd-worktree-id={section.worktree.id}
      data-pdnd-worktree-scope={DRAG_SCOPE_CANVAS_WORKTREE_LIST}
      className={cn('relative transition-opacity', isDragging && 'opacity-40')}
    >
      <DropIndicator edge={closestEdge} insetClassName="left-0 right-0" />
      {!disabled && (
        <button
          ref={dragHandleRef}
          type="button"
          className="absolute -left-4 top-1 z-10 flex h-7 w-4 cursor-grab items-center justify-center rounded text-muted-foreground/45 opacity-0 transition-opacity hover:bg-muted/70 hover:text-muted-foreground group-hover/canvas-list:opacity-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/50 active:cursor-grabbing"
          aria-label={`Reorder ${isBaseSession(section.worktree) ? 'Base Session' : section.worktree.name}`}
          onClick={event => event.stopPropagation()}
        >
          <GripVertical className="h-4 w-4" />
        </button>
      )}
      {children}
    </div>
  )
}

interface FlatCard {
  worktreeId: string
  worktreePath: string
  card: SessionCardData | null // null for pending worktrees
  globalIndex: number
  isPending?: boolean
}

interface CanvasHighlight {
  worktreeId: string
  sessionId?: string
}

export function getCanvasHighlight(
  item: Pick<FlatCard, 'worktreeId' | 'card'>
): CanvasHighlight {
  return {
    worktreeId: item.worktreeId,
    sessionId: item.card?.session.id,
  }
}

type CanvasFilterTabItem =
  | CanvasPredefinedFilterTabItem
  | PinnedWorktreeLabelTab

function isLabelFilterTabItem(
  tab: CanvasFilterTabItem
): tab is PinnedWorktreeLabelTab {
  return isLabelFilterTab(tab.value)
}

function getSectionRowState(section: WorktreeSection): CanvasRowState {
  const { waitingCount, runningCount } = getSessionMetrics(section.cards)
  return getCanvasRowState({
    waitingCount,
    runningCount,
    isPending: section.isPending,
  })
}

/**
 * Reuse the previous cards array for a worktree when every card reference is
 * unchanged, so memoized section headers skip re-rendering on store updates
 * that only affect other worktrees.
 */
function createStableSectionCardsCache(): (
  worktreeId: string,
  cards: SessionCardData[]
) => SessionCardData[] {
  const cache = new Map<string, SessionCardData[]>()
  return (worktreeId, cards) => {
    const previous = cache.get(worktreeId)
    if (
      previous &&
      previous.length === cards.length &&
      previous.every((card, index) => card === cards[index])
    ) {
      return previous
    }
    cache.set(worktreeId, cards)
    return cards
  }
}

export function ProjectCanvasView({
  projectId,
  project,
}: ProjectCanvasViewProps) {
  useEffect(
    () =>
      preloadWhenIdle([
        SessionChatModal.preload,
        GitDiffModal.preload,
        LinkedProjectsModal.preload,
      ]),
    []
  )
  const { data: preferences } = usePreferences(project.serverId)
  const linearConfigured = hasLinearAccess(project, preferences)
  const sentryConfigured = hasSentryAccess(project, preferences)
  const planeConfigured = hasPlaneAccess(project, preferences)
  const orbitConfigured = hasOrbitAccess(project, preferences)
  const worktreeSortMode = useProjectsStore(
    state =>
      state.projectCanvasSettings[projectId]?.worktreeSortMode ?? 'created'
  )
  const worktreeGroupMode = useProjectsStore(
    state =>
      state.projectCanvasSettings[projectId]?.worktreeGroupMode ??
      DEFAULT_WORKTREE_GROUP_MODE
  )
  const savedServerGroupOrder = useProjectsStore(
    state =>
      state.projectCanvasSettings[projectId]?.serverGroupOrder ??
      EMPTY_SERVER_GROUP_ORDER
  )
  const projectPinnedLabels = useProjectsStore(
    state =>
      state.projectCanvasSettings[projectId]?.pinnedLabels ??
      EMPTY_PINNED_LABELS
  )
  const projectLabels = useProjectsStore(
    state => state.projectCanvasSettings[projectId]?.labels ?? EMPTY_LABELS
  )

  // Project action mutations
  const createBaseSession = useCreateBaseSession()
  const removeProject = useRemoveProject()
  const reorderWorktrees = useReorderWorktrees()
  const openOnGitHub = useOpenProjectOnGitHub()
  const openInFinder = useOpenWorktreeInFinder()
  const openWorktreesFolder = useOpenProjectWorktreesFolder()
  const openInTerminal = useOpenWorktreeInTerminal()
  const openInEditor = useOpenWorktreeInEditor()

  const [searchQuery, setSearchQuery] = useState('')
  const activeFilterTab = useProjectsStore(
    state =>
      (state.projectCanvasActiveFilters[projectId] ?? 'all') as CanvasFilterTab
  )
  const isMobile = useIsMobile()
  const canOpenEditor = canOpenInEditor()
  const canOpenTerminal = canOpenInTerminal()
  const [isMobileSearchOpen, setIsMobileSearchOpen] = useState(false)
  const [isSortSheetOpen, setIsSortSheetOpen] = useState(false)
  const [isGroupSheetOpen, setIsGroupSheetOpen] = useState(false)
  const showWorktreeLabelContextMenu = shouldShowWorktreeLabelContextMenu({
    isMobile,
    isNative: isTauri(),
  })
  const newWorktreeFromBranch = useNewWorktreeFromBranch()
  const disableWorktreeTextSelection = shouldDisableWorktreeTextSelection({
    isMobile,
  })

  // Open PRs: used to link a worktree's base_branch to a PR number in row badges
  const { data: gitProviderInfo } = useProjectGitProvider(project?.path, {
    projectId: project?.id,
  })
  const gitProvider = gitProviderInfo?.provider ?? 'github'
  const isGithub = gitProvider === 'github'
  const forgeLabels = providerLabels(gitProvider)
  const { data: openPRs } = useGitHubPRs(project?.path ?? null, 'open', {
    ownerId: projectId ?? undefined,
  })

  // Forge counts for the project actions menu. Trigger the gh auth query
  // directly so it works on web access (App.tsx only runs it in native mode).
  const { data: ghAuth } = useGhCliAuth({ enabled: isGithub })
  const githubCountsEnabled = isGithub && !!ghAuth?.authenticated
  const FORGE_COUNT_STALE_TIME = 5 * 60 * 1000
  const { data: issueResult } = useGitHubIssues(project?.path ?? null, 'open', {
    enabled: !isGithub || githubCountsEnabled,
    staleTime: FORGE_COUNT_STALE_TIME,
    ownerId: projectId ?? undefined,
  })
  const { data: alerts } = useDependabotAlerts(
    project?.path ?? null,
    project?.id,
    'open',
    {
      enabled: githubCountsEnabled,
      staleTime: FORGE_COUNT_STALE_TIME,
    }
  )
  const { data: advisories } = useRepositoryAdvisories(
    project?.path ?? null,
    project?.id,
    undefined,
    {
      enabled: githubCountsEnabled,
      staleTime: FORGE_COUNT_STALE_TIME,
    }
  )
  const { data: workflowRuns } = useWorkflowRuns(
    project?.path ?? null,
    project?.id,
    undefined,
    {
      enabled: githubCountsEnabled,
      staleTime: FORGE_COUNT_STALE_TIME,
    }
  )
  const issueCount = issueResult?.totalCount ?? 0
  const openPRCount = openPRs?.length ?? 0
  const securityCount =
    (alerts?.length ?? 0) +
    (advisories?.filter(a => a.state === 'draft' || a.state === 'triage')
      .length ?? 0)
  const workflowRunCount = workflowRuns?.runs?.length ?? 0
  const seenFailedWorkflowRunIds = useUIStore(
    state => state.seenFailedWorkflowRunIds
  )
  const failedWorkflowCount = useMemo(
    () =>
      countUnreadFailedWorkflowRuns(
        workflowRuns?.runs ?? [],
        seenFailedWorkflowRunIds
      ),
    [workflowRuns?.runs, seenFailedWorkflowRunIds]
  )

  // Load worktrees and session lists for the selected project canvas. When
  // the repo is on several Jean servers, the canvas also lists the worktrees
  // of its copies there (title-bar server filter "All servers").
  const { memberProjectIds, showServerBadges } =
    useCanvasServerMembers(projectId)
  const isMultiProject = memberProjectIds.length > 1
  // Selected project first: its base session and manual order lead the list.
  const projectRank = useMemo(
    () => new Map(memberProjectIds.map((id, index) => [id, index])),
    [memberProjectIds]
  )
  const { data: worktrees, isLoading: worktreesLoading } =
    useProjectsBootstrap(memberProjectIds)
  // Rows of other members act on their own project, not the canvas project.
  const queryClient = useQueryClient()
  const { data: allProjects } = useProjects()
  const projectsById = useMemo(
    () => new Map((allProjects ?? []).map(p => [p.id, p])),
    [allProjects]
  )
  const worktreeById = useMemo(
    () => new Map(worktrees.map(wt => [wt.id, wt])),
    [worktrees]
  )
  const worktreeByIdRef = useLatestRef(worktreeById)
  const rowProjectId = useCallback(
    (worktreeId: string) =>
      worktreeByIdRef.current.get(worktreeId)?.project_id ?? projectId,
    [projectId, worktreeByIdRef]
  )
  const invalidateWorktreeLists = useCallback(
    (worktreesToRefresh: Pick<Worktree, 'project_id'>[]) => {
      const ids = new Set(worktreesToRefresh.map(wt => wt.project_id))
      if (ids.size === 0) ids.add(projectId)
      for (const id of ids) {
        queryClient.invalidateQueries({
          queryKey: projectsQueryKeys.worktrees(id),
        })
      }
    },
    [projectId, queryClient]
  )
  // The permanent base session does not block project removal
  const removableWorktreeCount = worktrees.filter(
    wt => wt.project_id === projectId && !isBaseSession(wt)
  ).length

  // Filter worktrees: include ready, pending, and error (exclude deleting)
  const visibleWorktrees = useMemo(() => {
    return worktrees.filter(wt => wt.status !== 'deleting')
  }, [worktrees])

  // Separate ready and pending worktrees for different handling
  const readyWorktrees = useMemo(() => {
    return visibleWorktrees.filter(
      wt => !wt.status || wt.status === 'ready' || wt.status === 'error'
    )
  }, [visibleWorktrees])

  const pendingWorktrees = useMemo(() => {
    return visibleWorktrees.filter(wt => wt.status === 'pending')
  }, [visibleWorktrees])

  const filterTabCounts = useMemo<
    Record<CanvasPredefinedFilterTab, number>
  >(() => {
    return {
      all: getCanvasFilterTabCount(visibleWorktrees, 'all'),
      manual: getCanvasFilterTabCount(visibleWorktrees, 'manual'),
      issues: getCanvasFilterTabCount(visibleWorktrees, 'issues'),
      prs: getCanvasFilterTabCount(visibleWorktrees, 'prs'),
      security: getCanvasFilterTabCount(visibleWorktrees, 'security'),
      linear: getCanvasFilterTabCount(visibleWorktrees, 'linear'),
      sentry: getCanvasFilterTabCount(visibleWorktrees, 'sentry'),
      plane: getCanvasFilterTabCount(visibleWorktrees, 'plane'),
      orbit: getCanvasFilterTabCount(visibleWorktrees, 'orbit'),
      auto_fix: getCanvasFilterTabCount(visibleWorktrees, 'auto_fix'),
    }
  }, [visibleWorktrees])

  const pinnedLabelTabs = useMemo(
    () =>
      getPinnedWorktreeLabelTabs(
        visibleWorktrees.filter(worktree => worktree.origin !== 'auto_fix'),
        projectPinnedLabels
      ),
    [visibleWorktrees, projectPinnedLabels]
  )

  // Integration tabs show when the integration is set up for the project, or
  // when a worktree still links to it.
  const hasAutoFixSettings = Boolean(project?.auto_fix_settings)
  const hiddenFilterTabs = useMemo(() => {
    const hidden = new Set<CanvasFilterTab>()
    if (!linearConfigured && filterTabCounts.linear === 0) hidden.add('linear')
    if (!sentryConfigured && filterTabCounts.sentry === 0) hidden.add('sentry')
    if (!planeConfigured && filterTabCounts.plane === 0) hidden.add('plane')
    if (!orbitConfigured && filterTabCounts.orbit === 0) hidden.add('orbit')
    // Mr. Robot works only on GitHub issues.
    if (!isGithub && !hasAutoFixSettings && filterTabCounts.auto_fix === 0)
      hidden.add('auto_fix')
    return hidden
  }, [
    linearConfigured,
    sentryConfigured,
    planeConfigured,
    orbitConfigured,
    isGithub,
    hasAutoFixSettings,
    filterTabCounts,
  ])

  const canvasFilterTabs = useMemo<CanvasFilterTabItem[]>(
    () => [
      ...CANVAS_FILTER_TABS.filter(tab => !hiddenFilterTabs.has(tab.value)),
      ...pinnedLabelTabs,
    ],
    [pinnedLabelTabs, hiddenFilterTabs]
  )

  useEffect(() => {
    // Wait for preferences: a global key is only known after they load.
    if (preferences && hiddenFilterTabs.has(activeFilterTab)) {
      useProjectsStore.getState().setProjectCanvasActiveFilter(projectId, 'all')
      return
    }
    if (!isLabelFilterTab(activeFilterTab)) return
    if (pinnedLabelTabs.some(tab => tab.value === activeFilterTab)) return
    useProjectsStore.getState().setProjectCanvasActiveFilter(projectId, 'all')
  }, [
    activeFilterTab,
    hiddenFilterTabs,
    pinnedLabelTabs,
    preferences,
    projectId,
  ])

  const assignedWorktreeLabels = useMemo(() => {
    const labels: LabelData[] = []
    for (const wt of readyWorktrees) {
      labels.push(...getWorktreeLabels(wt))
    }
    for (const wt of pendingWorktrees) {
      labels.push(...getWorktreeLabels(wt))
    }
    return labels
  }, [readyWorktrees, pendingWorktrees])

  // All worktree labels (unfiltered by search) for the label modal
  const allWorktreeLabels = useMemo(
    () =>
      mergeLabelRegistry(
        mergeLabelRegistry(projectLabels, projectPinnedLabels),
        assignedWorktreeLabels
      ),
    [projectLabels, projectPinnedLabels, assignedWorktreeLabels]
  )

  // Load sessions for all worktrees dynamically using useQueries.
  // Project bootstrap seeds these keys; staleTime
  // avoids an immediate N-way refetch waterfall over WebSocket on project open.
  const sessionQueryOptions = useMemo(
    () =>
      readyWorktrees.map(wt => ({
        queryKey: [...chatQueryKeys.sessions(wt.id), 'with-counts'],
        queryFn: async (): Promise<WorktreeSessions> => {
          if (!hasBackendTransport() || !wt.id || !wt.path) {
            throw new Error('Session list is not available yet')
          }
          return invoke<WorktreeSessions>('get_sessions', {
            worktreeId: wt.id,
            worktreePath: wt.path,
            includeMessageCounts: true,
          })
        },
        enabled: !!wt.id && !!wt.path,
        staleTime: 1000 * 60 * 5,
        gcTime: CANVAS_GC_TIME,
      })),
    [readyWorktrees]
  )
  const sessionQueries = useQueries({ queries: sessionQueryOptions })

  // Derive a stable fingerprint from query data to avoid re-computing
  // sessionsByWorktreeId when useQueries returns a new array with same data.
  const sessionsFingerprint = sessionQueries
    .map(q => `${q.data?.worktree_id}:${q.dataUpdatedAt}:${q.isLoading}`)
    .join('|')

  // Build a Map of worktree ID -> session data for stable lookups
  const sessionsByWorktreeId = useMemo(() => {
    const map = new Map<
      string,
      {
        sessions: Session[]
        activeSessionId: string | null
        deletedSessionActivityAt: number
        isLoading: boolean
      }
    >()
    for (const query of sessionQueries) {
      const worktreeId = query.data?.worktree_id
      if (worktreeId) {
        map.set(worktreeId, {
          sessions: query.data?.sessions ?? [],
          activeSessionId: query.data?.active_session_id ?? null,
          deletedSessionActivityAt:
            query.data?.deleted_session_activity_at ?? 0,
          isLoading: query.isLoading,
        })
      }
    }
    return map
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionsFingerprint])

  // Keep a ref to sessionsByWorktreeId so effects/callbacks can read the
  // latest value without re-triggering when the Map reference changes.
  const sessionsByWorktreeIdRef = useRef(sessionsByWorktreeId)
  useLayoutEffect(() => {
    sessionsByWorktreeIdRef.current = sessionsByWorktreeId
  })

  // React to explicit auto-open requests immediately. The effect below still
  // reads the latest store state imperatively, but this primitive signal makes
  // queued requests re-run it without waiting for session query refetches.
  const autoOpenSessionSignal = useUIStore(state => {
    const worktreeIds = [...state.autoOpenSessionWorktreeIds].sort().join(',')
    const sessionIds = Object.entries(state.pendingAutoOpenSessionIds)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([worktreeId, sessionId]) => `${worktreeId}:${sessionId}`)
      .join(',')
    return `${worktreeIds}|${sessionIds}`
  })

  // Use shared store state hook
  const storeState = useCanvasStoreState()
  const sessionCardDataCache = useMemo(() => createSessionCardDataCache(), [])
  const stableSectionCards = useMemo(() => createStableSectionCardsCache(), [])

  const markWorktreeLastUsed = useCallback(
    (worktreeId: string) => {
      if (!isTauri()) return

      const now = Math.floor(Date.now() / 1000)
      const worktreeProjectId = rowProjectId(worktreeId)

      queryClient.setQueryData<Worktree[]>(
        projectsQueryKeys.worktrees(worktreeProjectId),
        current =>
          current?.map(worktree =>
            worktree.id === worktreeId
              ? { ...worktree, last_opened_at: now }
              : worktree
          )
      )

      void invoke('set_worktree_last_opened', { worktreeId })
        .then(() => {
          queryClient.invalidateQueries({
            queryKey: projectsQueryKeys.worktrees(worktreeProjectId),
          })
        })
        .catch(() => {
          queryClient.invalidateQueries({
            queryKey: projectsQueryKeys.worktrees(worktreeProjectId),
          })
        })
    },
    [queryClient, rowProjectId]
  )

  const openWorktreeModal = useCallback(
    (worktreeId: string, worktreePath: string) => {
      markWorktreeLastUsed(worktreeId)
      // Sync projects store so magic dialogs (e.g. Update PR) target this worktree
      useProjectsStore.getState().selectWorktree(worktreeId)
      useChatStore.getState().registerWorktreePath(worktreeId, worktreePath)
      setSelectedWorktreeModal({ worktreeId, worktreePath })
      const sessionId = useChatStore.getState().activeSessionIds[worktreeId]
      if (sessionId) {
        useChatStore
          .getState()
          .setLastOpenedForProject(projectId, worktreeId, sessionId)
      }
    },
    [markWorktreeLastUsed, projectId]
  )

  const handlePackageScript = useCallback(
    async (script: PackageScript) => {
      let baseWorktree = worktrees.find(
        wt => wt.project_id === projectId && isBaseSession(wt)
      )
      if (!baseWorktree) {
        try {
          baseWorktree = await createBaseSession.mutateAsync(projectId)
        } catch {
          return
        }
      }

      useTerminalStore
        .getState()
        .addTerminal(baseWorktree.id, script.command, script.name, {
          commandArgs: script.args,
        })
      openWorktreeModal(baseWorktree.id, baseWorktree.path)
      useTerminalStore.getState().setModalTerminalOpen(baseWorktree.id, true)
    },
    [createBaseSession, openWorktreeModal, projectId, worktrees]
  )

  const handleCanvasResolveConflicts = useCallback(
    (worktree: Worktree) => {
      openCanvasConflictResolution(worktree, {
        setPendingMagicCommand: cmd =>
          useChatStore.getState().setPendingMagicCommand(cmd),
        openWorktreeModal,
      })
    },
    [openWorktreeModal]
  )

  // Build worktree sections with computed card data, in sort-mode order
  const orderedWorktreeSections: WorktreeSection[] = useMemo(() => {
    const result: WorktreeSection[] = []
    const latestActivityByWorktreeId = new Map<string, number>()
    const normalizedSearchQuery = searchQuery.trim().toLowerCase()
    const hasSearchQuery = normalizedSearchQuery.length > 0

    // Add pending worktrees first
    const sortedPending = [...pendingWorktrees].sort(
      (a, b) => b.created_at - a.created_at
    )
    for (const worktree of sortedPending) {
      if (!matchesCanvasFilterTab(worktree, activeFilterTab)) continue
      if (
        hasSearchQuery &&
        !getCanvasWorktreeSearchTerms(worktree).some(term =>
          term.includes(normalizedSearchQuery)
        )
      ) {
        continue
      }
      latestActivityByWorktreeId.set(worktree.id, worktree.created_at)
      // Include pending worktrees even without sessions - show setup card
      result.push({ worktree, cards: [], isPending: true })
    }

    const readySections: WorktreeSection[] = []
    for (const worktree of readyWorktrees) {
      if (!matchesCanvasFilterTab(worktree, activeFilterTab)) continue
      const sessionData = sessionsByWorktreeId.get(worktree.id)
      const sessions = sessionData?.sessions ?? []
      const worktreeMatchesSearch =
        !hasSearchQuery ||
        getCanvasWorktreeSearchTerms(worktree).some(term =>
          term.includes(normalizedSearchQuery)
        )

      // Filter sessions based on search query (includes labels). Worktree
      // metadata is normalized once per worktree, not once per session.
      const filteredSessions = hasSearchQuery
        ? sessions.filter(session => {
            return (
              worktreeMatchesSearch ||
              session.name.toLowerCase().includes(normalizedSearchQuery) ||
              (session.label?.name ?? '')
                .toLowerCase()
                .includes(normalizedSearchQuery) ||
              (storeState.sessionLabels[session.id]?.name ?? '')
                .toLowerCase()
                .includes(normalizedSearchQuery)
            )
          })
        : sessions

      // Compute card data for each session
      const cards = filteredSessions.map(session =>
        sessionCardDataCache(session, storeState)
      )

      // Sort: labeled first, grouped by label name, then unlabeled
      cards.sort((a, b) => {
        if (a.label && !b.label) return -1
        if (!a.label && b.label) return 1
        if (a.label && b.label) return a.label.name.localeCompare(b.label.name)
        return 0
      })

      // Re-order by status group so flat array matches visual group order
      const grouped = flattenGroups(groupCardsByStatus(cards))
      const deletedSessionActivityAt =
        sessionData?.deletedSessionActivityAt ?? 0
      const latestActivityAt = getWorktreeLastActivity(
        filteredSessions,
        Math.max(worktree.created_at, deletedSessionActivityAt),
        storeState.sendingSessionIds
      )

      latestActivityByWorktreeId.set(worktree.id, latestActivityAt)

      // Keep every worktree available, including those without a session yet.
      if (
        shouldShowCanvasWorktreeSection(worktree) &&
        (!hasSearchQuery || worktreeMatchesSearch || grouped.length > 0)
      ) {
        readySections.push({
          worktree,
          cards: stableSectionCards(worktree.id, grouped),
          deletedSessionActivityAt,
        })
      }
    }

    // Sort ready worktrees: base sessions first, then selected sort mode
    readySections.sort((a, b) =>
      compareWorktreesForCanvasSort(
        a.worktree,
        b.worktree,
        latestActivityByWorktreeId,
        worktreeSortMode,
        projectRank
      )
    )

    result.push(...readySections)
    return result
  }, [
    readyWorktrees,
    pendingWorktrees,
    sessionsByWorktreeId,
    sessionCardDataCache,
    stableSectionCards,
    storeState,
    searchQuery,
    worktreeSortMode,
    activeFilterTab,
    projectRank,
  ])

  // Rows are grouped by state (Needs input, Running, Idle) like a mail inbox.
  // When the canvas lists several servers and the user chose it, rows are
  // first grouped by Jean server, with the state groups inside each server.
  // The sort mode still decides the order inside each group.
  const groupByServer = showServerBadges && worktreeGroupMode === 'server'
  const sectionServerId = useCallback(
    (section: WorktreeSection) =>
      projectServerId(projectsById.get(section.worktree.project_id) ?? project),
    [projectsById, project]
  )
  const serverGroupIds = useMemo(
    () =>
      groupByServer
        ? orderServerGroups(
            orderedWorktreeSections.map(sectionServerId),
            savedServerGroupOrder
          )
        : EMPTY_SERVER_GROUP_ORDER,
    [
      groupByServer,
      orderedWorktreeSections,
      sectionServerId,
      savedServerGroupOrder,
    ]
  )
  // Summary counts are independent of canvas search and the selected tab.
  const robotRows = useMemo(
    () =>
      visibleWorktrees
        .filter(worktree => worktree.origin === 'auto_fix')
        .map(worktree => ({
          worktree,
          cards: (sessionsByWorktreeId.get(worktree.id)?.sessions ?? []).map(
            session => sessionCardDataCache(session, storeState)
          ),
        })),
    [visibleWorktrees, sessionsByWorktreeId, sessionCardDataCache, storeState]
  )

  const { data: robotStatus } = useAutoFixStatus(
    projectId,
    activeFilterTab === 'auto_fix' &&
      Boolean(project?.auto_fix_settings) &&
      !project?.offline
  )
  const heldPlans = robotStatus?.heldPlans
  const robotStateById = useMemo(
    () =>
      new Map(
        robotRows.map(({ worktree, cards }) => [
          worktree.id,
          getRobotWorktreeState(
            worktree,
            cards,
            project?.auto_fix_settings,
            heldPlans
          ),
        ])
      ),
    [robotRows, project?.auto_fix_settings, heldPlans]
  )
  // The Mr. Robot step decides the group, so a row under review by Mr. Robot is
  // not "Idle" while no session runs.
  const getRowState = useCallback(
    (section: WorktreeSection): CanvasRowState => {
      const robot = robotStateById.get(section.worktree.id)
      if (!robot) return getSectionRowState(section)
      return robot.needsAttention
        ? 'waiting'
        : robot.active
          ? 'running'
          : 'idle'
    },
    [robotStateById]
  )
  const worktreeSections = useMemo(
    () =>
      groupByServer
        ? sortByServerGroup(
            sortByCanvasRowState(orderedWorktreeSections, getRowState),
            sectionServerId,
            serverGroupIds
          )
        : sortByCanvasRowState(orderedWorktreeSections, getRowState),
    [
      groupByServer,
      orderedWorktreeSections,
      getRowState,
      sectionServerId,
      serverGroupIds,
    ]
  )
  const serverGroupCounts = useMemo(() => {
    const counts = new Map<string, number>()
    if (!groupByServer) return counts
    for (const section of worktreeSections) {
      const serverId = sectionServerId(section)
      counts.set(serverId, (counts.get(serverId) ?? 0) + 1)
    }
    return counts
  }, [groupByServer, worktreeSections, sectionServerId])
  const moveCanvasServerGroup = useCallback(
    (activeId: string, targetId: string, edge: Edge | null) => {
      useProjectsStore
        .getState()
        .setProjectCanvasServerGroupOrder(
          projectId,
          moveServerGroup(serverGroupIds, activeId, targetId, edge)
        )
    },
    [projectId, serverGroupIds]
  )

  const { mutate: setIssueSkipped } = useSetAutoFixIssueSkipped()
  const toggleIssueSkipped = useCallback(
    (issueNumber: number, skipped: boolean) =>
      setIssueSkipped({ projectId, issueNumber, skipped }),
    [setIssueSkipped, projectId]
  )

  // Manual order is per project: no reordering while rows of several
  // projects are mixed.
  const canvasReorderEnabled =
    worktreeSortMode === 'manual' &&
    !isMobile &&
    !isMultiProject &&
    activeFilterTab === 'all' &&
    searchQuery.trim().length === 0

  // Reorder against the ungrouped order: grouping is derived from live state
  // and must not leak into the persisted manual order.
  const canvasDraggableIds = useMemo(
    () =>
      orderedWorktreeSections.flatMap(section =>
        canManuallyReorderWorktree(section.worktree)
          ? [section.worktree.id]
          : []
      ),
    [orderedWorktreeSections]
  )

  const canvasRowStateById = useMemo(
    () =>
      new Map(
        worktreeSections.map(section => [
          section.worktree.id,
          getRowState(section),
        ])
      ),
    [worktreeSections, getRowState]
  )

  // State groups are per server when rows are grouped by server.
  const rowStateGroupKey = useCallback(
    (section: WorktreeSection, rowState: CanvasRowState) =>
      groupByServer ? `${sectionServerId(section)}\u0000${rowState}` : rowState,
    [groupByServer, sectionServerId]
  )

  const canvasRowGroupById = useMemo(
    () =>
      new Map(
        worktreeSections.map(section => [
          section.worktree.id,
          rowStateGroupKey(
            section,
            canvasRowStateById.get(section.worktree.id) ?? 'idle'
          ),
        ])
      ),
    [worktreeSections, canvasRowStateById, rowStateGroupKey]
  )

  const canvasRowStateCounts = useMemo(() => {
    const counts = new Map<string, number>()
    for (const key of canvasRowGroupById.values()) {
      counts.set(key, (counts.get(key) ?? 0) + 1)
    }
    return counts
  }, [canvasRowGroupById])

  const canvasDraggableIdSet = useMemo(
    () => new Set(canvasDraggableIds),
    [canvasDraggableIds]
  )
  const [canvasDragState, setCanvasDragState] =
    useState<CanvasWorktreeDragState>({
      draggingId: null,
      targetId: null,
      closestEdge: null,
    })
  const latestCanvasDropTargetRef = useRef<WorktreeDropSnapshot>(
    emptyWorktreeDropSnapshot
  )
  const canvasDragStateRef = useRef(canvasDragState)

  useEffect(() => {
    canvasDragStateRef.current = canvasDragState
  }, [canvasDragState])

  const getCanvasWorktreeDropTarget = useCallback(
    (dropTargets: { data: Record<string | symbol, unknown> }[]) =>
      getWorktreeDropTargetForScope(
        dropTargets,
        DRAG_SCOPE_CANVAS_WORKTREE_LIST
      ),
    []
  )

  const reorderCanvasFromDrop = useCallback(
    (activeId: string, overId: string, closestEdge: Edge | null) => {
      if (!canvasReorderEnabled || activeId === overId) return

      const oldIndex = canvasDraggableIds.indexOf(activeId)
      const newIndex = canvasDraggableIds.indexOf(overId)

      if (oldIndex === -1 || newIndex === -1 || oldIndex === newIndex) return
      if (canvasRowGroupById.get(activeId) !== canvasRowGroupById.get(overId)) {
        return
      }

      const reorderedDraggableIds = reorderWithClosestEdge({
        items: canvasDraggableIds,
        startIndex: oldIndex,
        indexOfTarget: newIndex,
        closestEdgeOfTarget: closestEdge,
      })
      const nextDraggableIds = [...reorderedDraggableIds]
      const fullOrderedIds = orderedWorktreeSections.map(section => {
        const worktreeId = section.worktree.id
        if (!canvasDraggableIdSet.has(worktreeId)) return worktreeId
        return nextDraggableIds.shift() ?? worktreeId
      })

      reorderWorktrees.mutate({
        projectId,
        worktreeIds: fullOrderedIds.filter(worktreeId => {
          const worktree = worktrees.find(wt => wt.id === worktreeId)
          return (
            worktree != null &&
            (isBaseSession(worktree) || canManuallyReorderWorktree(worktree))
          )
        }),
      })
      announceDrag('Worktree section reordered')
    },
    [
      canvasDraggableIdSet,
      canvasDraggableIds,
      canvasReorderEnabled,
      canvasRowGroupById,
      orderedWorktreeSections,
      projectId,
      reorderWorktrees,
      worktrees,
    ]
  )

  const nativeCanvasDropHandledRef = useRef(false)

  useEffect(() => {
    return monitorForElements({
      canMonitor: ({ source }) =>
        isWorktreeDragData(source.data) &&
        source.data.projectId === projectId &&
        source.data.scope === DRAG_SCOPE_CANVAS_WORKTREE_LIST,
      onDragStart: ({ source }) => {
        if (!isWorktreeDragData(source.data)) return
        latestCanvasDropTargetRef.current = emptyWorktreeDropSnapshot
        setCanvasDragState({
          draggingId: source.data.worktreeId,
          targetId: null,
          closestEdge: null,
        })
        announceDrag('Started dragging worktree section')
      },
      onDropTargetChange: ({ location }) => {
        const snapshot = getSnapshotFromWorktreeDropTarget(
          getCanvasWorktreeDropTarget(location.current.dropTargets)
        )
        latestCanvasDropTargetRef.current = snapshot
        setCanvasDragState(state => applyWorktreeDropSnapshot(state, snapshot))
      },
      onDrag: ({ location }) => {
        const snapshot = getSnapshotFromWorktreeDropTarget(
          getCanvasWorktreeDropTarget(location.current.dropTargets)
        )
        latestCanvasDropTargetRef.current = snapshot
        setCanvasDragState(state => applyWorktreeDropSnapshot(state, snapshot))
      },
      onDrop: ({ source, location }) => {
        if (nativeCanvasDropHandledRef.current) {
          nativeCanvasDropHandledRef.current = false
          return
        }
        setCanvasDragState({
          draggingId: null,
          targetId: null,
          closestEdge: null,
        })
        if (!isWorktreeDragData(source.data)) return
        const targetSnapshot = getSnapshotFromWorktreeDropTarget(
          getCanvasWorktreeDropTarget(location.current.dropTargets)
        )
        const fallback = latestCanvasDropTargetRef.current
        const snapshot = targetSnapshot.targetId ? targetSnapshot : fallback
        latestCanvasDropTargetRef.current = emptyWorktreeDropSnapshot
        const { targetId, closestEdge } = snapshot
        if (!targetId) {
          announceDrag('Worktree section move cancelled')
          return
        }
        reorderCanvasFromDrop(source.data.worktreeId, targetId, closestEdge)
      },
    })
  }, [getCanvasWorktreeDropTarget, projectId, reorderCanvasFromDrop])

  const handleNativeCanvasDragOver = useCallback(
    (event: React.DragEvent<HTMLDivElement>) => {
      if (!canvasDragState.draggingId) return
      const target = getWorktreeElementFromEventTarget({
        eventTarget: event.target,
        scope: DRAG_SCOPE_CANVAS_WORKTREE_LIST,
      })
      const snapshot = getSnapshotFromWorktreeElement({
        element: target,
        draggingId: canvasDragState.draggingId,
        clientY: event.clientY,
      })
      if (!snapshot.targetId) return

      event.preventDefault()
      latestCanvasDropTargetRef.current = snapshot
      setCanvasDragState(state => applyWorktreeDropSnapshot(state, snapshot))
    },
    [canvasDragState.draggingId]
  )

  const handleNativeCanvasDrop = useCallback(
    (event: React.DragEvent<HTMLDivElement>) => {
      if (!canvasDragState.draggingId) return
      event.preventDefault()
      event.stopPropagation()
      const fallback = latestCanvasDropTargetRef.current
      nativeCanvasDropHandledRef.current = true
      setCanvasDragState({
        draggingId: null,
        targetId: null,
        closestEdge: null,
      })
      latestCanvasDropTargetRef.current = emptyWorktreeDropSnapshot
      if (fallback.targetId) {
        reorderCanvasFromDrop(
          canvasDragState.draggingId,
          fallback.targetId,
          fallback.closestEdge
        )
      }
    },
    [canvasDragState.draggingId, reorderCanvasFromDrop]
  )

  const handleNativeCanvasDragEnd = useCallback(() => {
    latestCanvasDropTargetRef.current = emptyWorktreeDropSnapshot
    setCanvasDragState({ draggingId: null, targetId: null, closestEdge: null })
  }, [])

  useEffect(() => {
    const handleDocumentDragOver = (event: DragEvent) => {
      const draggingId = canvasDragStateRef.current.draggingId
      if (!draggingId) return
      const target = getWorktreeElementFromPoint({
        clientX: event.clientX,
        clientY: event.clientY,
        scope: DRAG_SCOPE_CANVAS_WORKTREE_LIST,
      })
      const snapshot = getSnapshotFromWorktreeElement({
        element: target,
        draggingId,
        clientY: event.clientY,
      })
      if (!snapshot.targetId) return

      event.preventDefault()
      latestCanvasDropTargetRef.current = snapshot
      setCanvasDragState(state => applyWorktreeDropSnapshot(state, snapshot))
    }

    const handleDocumentDrop = (event: DragEvent) => {
      const draggingId = canvasDragStateRef.current.draggingId
      if (!draggingId) return
      const fallback = latestCanvasDropTargetRef.current
      if (!fallback.targetId) return
      event.preventDefault()
      event.stopPropagation()
      nativeCanvasDropHandledRef.current = true
      setCanvasDragState({
        draggingId: null,
        targetId: null,
        closestEdge: null,
      })
      latestCanvasDropTargetRef.current = emptyWorktreeDropSnapshot
      reorderCanvasFromDrop(draggingId, fallback.targetId, fallback.closestEdge)
    }

    const handleDocumentDragEnd = () => {
      if (!canvasDragStateRef.current.draggingId) return
      latestCanvasDropTargetRef.current = emptyWorktreeDropSnapshot
      setCanvasDragState({
        draggingId: null,
        targetId: null,
        closestEdge: null,
      })
    }

    document.addEventListener('dragover', handleDocumentDragOver, true)
    document.addEventListener('drop', handleDocumentDrop, true)
    document.addEventListener('dragend', handleDocumentDragEnd, true)

    return () => {
      document.removeEventListener('dragover', handleDocumentDragOver, true)
      document.removeEventListener('drop', handleDocumentDrop, true)
      document.removeEventListener('dragend', handleDocumentDragEnd, true)
    }
  }, [reorderCanvasFromDrop])

  // Build flat array of all cards for keyboard navigation
  const flatCards: FlatCard[] = useMemo(() => {
    const result: FlatCard[] = []
    let globalIndex = 0
    for (const section of worktreeSections) {
      // One entry per worktree
      result.push({
        worktreeId: section.worktree.id,
        worktreePath: section.worktree.path,
        card: section.cards[0] ?? null,
        globalIndex,
        isPending: section.isPending,
      })
      globalIndex++
    }
    return result
  }, [worktreeSections])

  // Selection state
  const [selectedIndex, setSelectedIndex] = useState<number | null>(null)
  const [selectedWorktreeModal, setSelectedWorktreeModal] = useState<{
    worktreeId: string
    worktreePath: string
  } | null>(null)
  const zenMode = useUIStore(state => state.zenMode)
  // Desktop: the project header (name, menu, search, new worktree) lives in
  // the window title bar. The open session view uses the title bar instead.
  const titleBarEnabled = !isMobile && !zenMode && !selectedWorktreeModal
  const projectMenuSlot = useTitleBarSlot(
    TITLEBAR_PROJECT_MENU_SLOT_ID,
    titleBarEnabled
  )
  const titleBarNameSlot = useTitleBarSlot(
    TITLEBAR_BREADCRUMB_SLOT_ID,
    titleBarEnabled
  )
  const titleBarActionsSlot = useTitleBarSlot(
    TITLEBAR_ACTIONS_SLOT_ID,
    titleBarEnabled
  )
  const titleBarCenterSlot = useTitleBarSlot(
    TITLEBAR_CENTER_SLOT_ID,
    titleBarEnabled
  )
  // The open session view portals its own (full) details button here
  const threadDetailsSlot = useTitleBarSlot(
    TITLEBAR_THREAD_DETAILS_SLOT_ID,
    !zenMode && !selectedWorktreeModal
  )
  const selectedModalWorktreeSnapshotRef = useRef<Worktree | null>(null)
  const selectedModalWorktree = resolveModalWorktreeSnapshot(
    selectedWorktreeModal?.worktreeId ?? null,
    worktrees,
    selectedModalWorktreeSnapshotRef.current
  )
  useLayoutEffect(() => {
    selectedModalWorktreeSnapshotRef.current = selectedModalWorktree
  }, [selectedModalWorktree])

  useEffect(() => {
    const reloadState = consumeWebReloadState(projectId)
    if (!reloadState) return

    useChatStore
      .getState()
      .setActiveSession(
        reloadState.modalWorktreeId,
        reloadState.activeSessionId
      )
    setSelectedWorktreeModal({
      worktreeId: reloadState.modalWorktreeId,
      worktreePath: reloadState.modalWorktreePath,
    })
    // Record inline so we don't need a chained effect on selectedWorktreeModal
    useChatStore
      .getState()
      .setLastOpenedForProject(
        projectId,
        reloadState.modalWorktreeId,
        reloadState.activeSessionId
      )
  }, [projectId])
  // The canvas reopens this project's last session once its cards load.
  // Until then, show a loader so the worktree list does not flash first.
  const [awaitingSessionRestore] = useState(
    () => !!useChatStore.getState().lastOpenedPerProject[projectId]
  )
  const searchInputRef = useRef<HTMLInputElement>(null)
  // Track highlighted card to survive reordering
  const highlightedCardRef = useRef<CanvasHighlight | null>(null)
  const suppressNextRestoreAutoOpenRef = useRef(false)

  // Worktree close confirmation (CMD+W on canvas)
  const [closeWorktreeTarget, setCloseWorktreeTarget] = useState<{
    worktreeId: string
    branchName?: string
  } | null>(null)

  // Git diff modal (CMD+G on canvas)
  const [canvasDiffRequest, setCanvasDiffRequest] =
    useState<DiffRequest | null>(null)
  const canvasDiffWorktree = canvasDiffRequest
    ? worktreeSections.find(s => s.worktree.id === canvasDiffRequest.worktreeId)
        ?.worktree
    : undefined
  const { data: canvasDiffGitStatus } = useGitStatus(
    canvasDiffRequest?.worktreeId ?? null
  )

  // Sync canvas-level git diff modal open state to UI store (blocks execute_run keybinding)
  useEffect(() => {
    useUIStore.getState().setGitDiffModalOpen(!!canvasDiffRequest)
    return () => useUIStore.getState().setGitDiffModalOpen(false)
  }, [canvasDiffRequest])

  // Get current selected card's worktree info for hooks
  const selectedFlatCard =
    selectedIndex !== null ? flatCards[selectedIndex] : null

  // Use shared hooks - pass the currently selected card's worktree
  const { handlePlanApproval, handlePlanApprovalYolo } = usePlanApproval({
    worktreeId: selectedFlatCard?.worktreeId ?? '',
    worktreePath: selectedFlatCard?.worktreePath ?? '',
  })
  const { handleClearContextApproval, handleClearContextApprovalBuild } =
    useClearContextApproval({
      worktreeId: selectedFlatCard?.worktreeId ?? '',
      worktreePath: selectedFlatCard?.worktreePath ?? '',
    })
  const { handleWorktreeApproval, handleWorktreeApprovalYolo } =
    useWorktreeApproval({
      worktreeId: selectedFlatCard?.worktreeId ?? '',
      worktreePath: selectedFlatCard?.worktreePath ?? '',
      projectId:
        (selectedFlatCard &&
          worktreeById.get(selectedFlatCard.worktreeId)?.project_id) ||
        projectId,
    })

  const deleteWorktree = useDeleteWorktree()

  const closeWorktreeDirectly = useCallback(
    (worktreeId: string) => {
      const wt = visibleWorktrees.find(w => w.id === worktreeId)
      // The base session is permanent: it never closes.
      if (!wt || isBaseSession(wt)) return
      deleteWorktree.mutate({ worktreeId: wt.id, projectId: wt.project_id })
    },
    [visibleWorktrees, deleteWorktree]
  )

  // Stable callbacks for the memoized SessionChatModal. The latest modal
  // target and close handler are read through refs at call time.
  const closeWorktreeDirectlyRef = useLatestRef(closeWorktreeDirectly)
  const selectedWorktreeModalLatestRef = useLatestRef(selectedWorktreeModal)
  const handleCloseSessionModal = useCallback(() => {
    setSelectedWorktreeModal(null)
  }, [])
  const handleRequestCloseModalWorktree = useCallback(() => {
    const modal = selectedWorktreeModalLatestRef.current
    if (modal) {
      closeWorktreeDirectlyRef.current(modal.worktreeId)
    }
  }, [closeWorktreeDirectlyRef, selectedWorktreeModalLatestRef])

  const handleConfirmCloseWorktree = useCallback(() => {
    if (!closeWorktreeTarget) return
    closeWorktreeDirectly(closeWorktreeTarget.worktreeId)
    setCloseWorktreeTarget(null)
  }, [closeWorktreeTarget, closeWorktreeDirectly])

  // Listen for focus-canvas-search event
  useEffect(() => {
    let focusTimer: ReturnType<typeof setTimeout> | undefined
    const handleFocusSearch = () => {
      if (isMobile) {
        setIsMobileSearchOpen(true)
      }
      clearTimeout(focusTimer)
      focusTimer = setTimeout(() => searchInputRef.current?.focus(), 0)
    }
    window.addEventListener('focus-canvas-search', handleFocusSearch)
    return () => {
      window.removeEventListener('focus-canvas-search', handleFocusSearch)
      clearTimeout(focusTimer)
    }
  }, [isMobile])

  // Auto-focus search input when mobile search overlay opens
  useEffect(() => {
    if (isMobileSearchOpen) {
      requestAnimationFrame(() => searchInputRef.current?.focus())
    }
  }, [isMobileSearchOpen])

  // Track session modal open state for magic command keybindings
  useEffect(() => {
    useUIStore
      .getState()
      .setSessionChatModalOpen(
        !!selectedWorktreeModal,
        selectedWorktreeModal?.worktreeId ?? null
      )
    return () => {
      // Clear global modal flag on unmount (e.g. last session → project picker)
      useUIStore.getState().setSessionChatModalOpen(false)
    }
  }, [selectedWorktreeModal])

  // Close modal when worktree is deleted (e.g. PR merged)
  useEffect(() => {
    const handleCloseModal = (e: CustomEvent<{ worktreeId: string }>) => {
      if (selectedWorktreeModal?.worktreeId === e.detail.worktreeId) {
        setSelectedWorktreeModal(null)
      }
    }
    window.addEventListener(
      'close-worktree-modal',
      handleCloseModal as EventListener
    )
    return () =>
      window.removeEventListener(
        'close-worktree-modal',
        handleCloseModal as EventListener
      )
  }, [selectedWorktreeModal?.worktreeId])

  // Open modal from external triggers (e.g. base session switch)
  useEffect(() => {
    const handleOpenModal = (
      e: CustomEvent<{ worktreeId: string; worktreePath: string }>
    ) => {
      openWorktreeModal(e.detail.worktreeId, e.detail.worktreePath)
    }
    window.addEventListener(
      'open-worktree-modal',
      handleOpenModal as EventListener
    )
    return () =>
      window.removeEventListener(
        'open-worktree-modal',
        handleOpenModal as EventListener
      )
  }, [openWorktreeModal])

  // Record last opened when the active session changes while the modal is open.
  // Uses a ref for the modal so this effect is not chained off selectedWorktreeModal
  // updates from other effects (web reload / openWorktreeModal already records).
  const selectedWorktreeModalRef = useRef(selectedWorktreeModal)
  useLayoutEffect(() => {
    selectedWorktreeModalRef.current = selectedWorktreeModal
  })
  const activeSessionIdForModal = useChatStore(state =>
    selectedWorktreeModal
      ? state.activeSessionIds[selectedWorktreeModal.worktreeId]
      : undefined
  )
  const lastRecordedOpenRef = useRef<{
    worktreeId: string
    sessionId: string
  } | null>(null)
  useEffect(() => {
    const modal = selectedWorktreeModalRef.current
    if (!modal || !activeSessionIdForModal) return
    const prev = lastRecordedOpenRef.current
    if (
      prev?.worktreeId === modal.worktreeId &&
      prev.sessionId === activeSessionIdForModal
    ) {
      return
    }
    lastRecordedOpenRef.current = {
      worktreeId: modal.worktreeId,
      sessionId: activeSessionIdForModal,
    }
    useChatStore
      .getState()
      .setLastOpenedForProject(
        projectId,
        modal.worktreeId,
        activeSessionIdForModal
      )
  }, [projectId, activeSessionIdForModal])

  // Track highlighted card when selectedIndex changes (for surviving reorders)
  const handleSelectedIndexChange = useCallback(
    (index: number | null) => {
      setSelectedIndex(index)
      if (index !== null && flatCards[index]) {
        highlightedCardRef.current = getCanvasHighlight(flatCards[index])
      }
    },
    [flatCards]
  )

  // Re-sync selectedIndex when flatCards reorders (status changes, etc.)
  useEffect(() => {
    const highlighted = selectedWorktreeModal
      ? { worktreeId: selectedWorktreeModal.worktreeId }
      : highlightedCardRef.current
    if (!highlighted) return
    const cardIndex = flatCards.findIndex(
      fc => fc.worktreeId === highlighted.worktreeId
    )
    if (cardIndex !== -1 && cardIndex !== selectedIndex) {
      setSelectedIndex(cardIndex)
      return
    }
    if (cardIndex === -1 && activeFilterTab !== 'all' && flatCards.length > 0) {
      setSelectedIndex(0)
      const fallbackItem = flatCards[0]
      highlightedCardRef.current = fallbackItem?.card
        ? {
            worktreeId: fallbackItem.worktreeId,
            sessionId: fallbackItem.card.session.id,
          }
        : null
    }
  }, [selectedWorktreeModal, flatCards, selectedIndex, activeFilterTab])

  // Keep a valid selection when the selected item disappears (delete/close).
  // In list layout this prefers the previous row, matching expected canvas behavior.
  // Skip while search is active — transient empty search results should not erase selection memory.
  useEffect(() => {
    if (selectedIndex === null) return
    if (searchQuery) return
    if (flatCards.length === 0) {
      setSelectedIndex(null)
      highlightedCardRef.current = null
      return
    }

    const selectedItem = flatCards[selectedIndex]
    if (selectedItem) return

    const fallbackIndex = Math.max(
      0,
      Math.min(selectedIndex - 1, flatCards.length - 1)
    )
    const fallbackItem = flatCards[fallbackIndex]
    setSelectedIndex(fallbackIndex)

    if (fallbackItem?.card) {
      highlightedCardRef.current = {
        worktreeId: fallbackItem.worktreeId,
        sessionId: fallbackItem.card.session.id,
      }
    } else {
      highlightedCardRef.current = null
    }
  }, [flatCards, selectedIndex, searchQuery, activeFilterTab])

  // Auto-open session modal for newly created worktrees / unread-session clicks
  useEffect(() => {
    const currentSessions = sessionsByWorktreeIdRef.current
    const readyWorktreeById = new Map(readyWorktrees.map(w => [w.id, w]))
    const queuedWorktreeIds = [
      ...useUIStore.getState().autoOpenSessionWorktreeIds,
    ]
    for (const worktreeId of queuedWorktreeIds) {
      const worktree = readyWorktreeById.get(worktreeId)
      if (!worktree) continue

      const targetSessionId =
        useUIStore.getState().pendingAutoOpenSessionIds[worktreeId]

      // Explicit session opens (e.g. clicking a finished unread session) should
      // not wait for dashboard session-count queries. SessionChatModal and
      // ChatWindow fetch their own data and can render from the active ID.
      if (targetSessionId) {
        const autoOpen = useUIStore
          .getState()
          .consumeAutoOpenSession(worktreeId)
        if (!autoOpen.shouldOpen) continue

        const sessionId = autoOpen.sessionId ?? targetSessionId

        const exactCardIndex = flatCards.findIndex(
          fc =>
            fc.worktreeId === worktreeId && fc.card?.session.id === sessionId
        )
        const worktreeCardIndex =
          exactCardIndex !== -1
            ? exactCardIndex
            : flatCards.findIndex(
                fc => !fc.isPending && fc.card && fc.worktreeId === worktreeId
              )
        if (worktreeCardIndex !== -1) {
          setSelectedIndex(worktreeCardIndex)
          highlightedCardRef.current = {
            worktreeId,
            sessionId,
          }
        }

        useChatStore.getState().setActiveSession(worktreeId, sessionId)
        openWorktreeModal(worktreeId, worktree.path)
        break
      }

      const sessionData = currentSessions.get(worktreeId)
      if (!sessionData?.sessions.length) continue

      const autoOpen = useUIStore.getState().consumeAutoOpenSession(worktreeId)
      if (!autoOpen.shouldOpen) continue

      const autoOpenSessionId = resolveActiveSessionId({
        current: null,
        backendActive: sessionData.activeSessionId,
        listedIds: sessionData.sessions.map(session => session.id),
      })
      const targetSession = sessionData.sessions.find(
        session => session.id === autoOpenSessionId
      )

      if (worktree && targetSession) {
        // Find the index in flatCards for keyboard selection
        const cardIndex = flatCards.findIndex(
          fc =>
            fc.worktreeId === worktreeId &&
            fc.card?.session.id === targetSession.id
        )
        if (cardIndex !== -1) {
          setSelectedIndex(cardIndex)
          highlightedCardRef.current = {
            worktreeId,
            sessionId: targetSession.id,
          }
        }

        // Set active session so the modal opens on the right tab
        useChatStore.getState().setActiveSession(worktreeId, targetSession.id)
        openWorktreeModal(worktreeId, worktree.path)
        break // Only one per render cycle
      }
    }
    // sessionsFingerprint tracks when session data changes (stable string, not Map reference)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    autoOpenSessionSignal,
    sessionsFingerprint,
    readyWorktrees,
    flatCards,
    openWorktreeModal,
  ])

  // A server has no worktree list: always show its base session chat.
  const isServer = !!project.server
  // react-doctor-disable-next-line react-doctor/no-effect-chain -- reacts to server project data loading and the modal closing; no local event handler owns this
  useEffect(() => {
    if (!isServer || selectedWorktreeModal) return
    const base = readyWorktrees.find(isBaseSession)
    if (base) openWorktreeModal(base.id, base.path)
  }, [isServer, selectedWorktreeModal, readyWorktrees, openWorktreeModal])

  // Auto-select session when dashboard opens. Reopens the last opened session
  // of this project in the modal; otherwise only selects a card visually.
  // Prefers last opened per project, then persisted active session per worktree, falls back to first card
  useEffect(() => {
    if (selectedIndex !== null || selectedWorktreeModal) return
    if (flatCards.length === 0) return

    const { activeSessionIds, lastActiveWorktreeId, lastOpenedPerProject } =
      useChatStore.getState()
    let targetIndex = -1
    let shouldAutoOpenModal = false
    let resolvedLastOpenedSessionId: string | null = null
    let lastOpenedPickIsTemporary = false

    // First: check lastOpenedPerProject for this project
    const lastOpened = lastOpenedPerProject[projectId]
    if (lastOpened) {
      const worktreeSessions = sessionsByWorktreeIdRef.current.get(
        lastOpened.worktreeId
      )
      const listedIds =
        worktreeSessions?.sessions.map(session => session.id) ?? []
      const selection = {
        current: lastOpened.sessionId,
        currentGone: !listedIds.includes(lastOpened.sessionId),
        backendActive: worktreeSessions?.activeSessionId,
        listedIds,
      }
      resolvedLastOpenedSessionId = resolveActiveSessionId(selection)
      lastOpenedPickIsTemporary =
        resolvedLastOpenedSessionId !== null &&
        resolvePersistedActiveSessionId(selection) === null

      for (const fc of flatCards) {
        if (!fc.card || fc.isPending) continue
        if (
          fc.worktreeId === lastOpened.worktreeId &&
          fc.card.session.id === lastOpened.sessionId
        ) {
          targetIndex = fc.globalIndex
          shouldAutoOpenModal = true
          break
        }
      }

      // In list layout (or reordered cards), there may be only one card per worktree,
      // so exact session match can fail even when the worktree exists.
      if (targetIndex === -1) {
        const worktreeCard = flatCards.find(
          fc =>
            !fc.isPending &&
            fc.card !== null &&
            fc.worktreeId === lastOpened.worktreeId
        )
        if (worktreeCard) {
          targetIndex = worktreeCard.globalIndex
          shouldAutoOpenModal = true
        }
      }
    }

    // Second: check the last active worktree's session
    if (targetIndex === -1 && lastActiveWorktreeId) {
      const lastActiveSessionId = activeSessionIds[lastActiveWorktreeId]
      if (lastActiveSessionId) {
        for (const fc of flatCards) {
          if (!fc.card || fc.isPending) continue
          if (
            fc.worktreeId === lastActiveWorktreeId &&
            fc.card.session.id === lastActiveSessionId
          ) {
            targetIndex = fc.globalIndex
            break
          }
        }
      }
    }

    // Fallback: check any worktree's persisted active session
    if (targetIndex === -1) {
      for (const fc of flatCards) {
        if (!fc.card || fc.isPending) continue
        const activeId = activeSessionIds[fc.worktreeId]
        if (activeId && fc.card.session.id === activeId) {
          targetIndex = fc.globalIndex
          break
        }
      }
    }

    // Fall back to first non-pending card
    if (targetIndex === -1) {
      const firstCardIndex = flatCards.findIndex(
        fc => fc.card !== null && !fc.isPending
      )
      if (firstCardIndex === -1) return
      targetIndex = firstCardIndex
    }

    const targetCard = flatCards[targetIndex]
    const suppressRestoreAutoOpen = suppressNextRestoreAutoOpenRef.current
    if (suppressRestoreAutoOpen) {
      suppressNextRestoreAutoOpenRef.current = false
    }
    setSelectedIndex(targetIndex)
    if (targetCard?.card) {
      // Sync projects store so commands (CMD+O, open terminal, etc.) work immediately
      useProjectsStore.getState().selectWorktree(targetCard.worktreeId)
      useChatStore
        .getState()
        .registerWorktreePath(targetCard.worktreeId, targetCard.worktreePath)

      // Auto-open SessionChatModal for the last opened session
      if (shouldAutoOpenModal && !suppressRestoreAutoOpen) {
        const isLastOpenedWorktree =
          !!lastOpened && targetCard.worktreeId === lastOpened.worktreeId
        const sessionIdToOpen = isLastOpenedWorktree
          ? (resolvedLastOpenedSessionId ?? targetCard.card.session.id)
          : targetCard.card.session.id

        // The modal resolves a temporary pick itself and again after the
        // list refetch; storing it would outlive the refetch.
        if (!(isLastOpenedWorktree && lastOpenedPickIsTemporary)) {
          useChatStore
            .getState()
            .setActiveSession(targetCard.worktreeId, sessionIdToOpen)
        }
        openWorktreeModal(targetCard.worktreeId, targetCard.worktreePath)
      }
    }
  }, [
    flatCards,
    selectedIndex,
    selectedWorktreeModal,
    projectId,
    openWorktreeModal,
  ])

  // Handle clicking on a worktree row - open modal
  const handleWorktreeClick = useCallback(
    (worktreeId: string, worktreePath: string) => {
      openWorktreeModal(worktreeId, worktreePath)

      // Persist last-opened project context immediately on open so project switch
      // restore does not depend on a subsequent tab change event.
      const { activeSessionIds, setActiveSession, setLastOpenedForProject } =
        useChatStore.getState()
      const existingSessionId = activeSessionIds[worktreeId]
      const worktreeSessions = sessionsByWorktreeIdRef.current.get(worktreeId)
      const targetSessionId = resolveActiveSessionId({
        current: existingSessionId,
        backendActive: worktreeSessions?.activeSessionId,
        listedIds: worktreeSessions?.sessions.map(session => session.id) ?? [],
      })

      if (targetSessionId) {
        if (!existingSessionId) {
          setActiveSession(worktreeId, targetSessionId)
        }
        setLastOpenedForProject(projectId, worktreeId, targetSessionId)
      }
    },
    [openWorktreeModal, projectId]
  )

  // Handle selection from keyboard nav
  const handleSelect = useCallback(
    (index: number) => {
      const item = flatCards[index]
      if (item && !item.isPending) {
        handleWorktreeClick(item.worktreeId, item.worktreePath)
      }
    },
    [flatCards, handleWorktreeClick]
  )

  // Stable row-click handler for memoized section headers. Reads the latest
  // selection/open handlers through a ref so it never changes identity.
  const sectionRowClickRef = useLatestRef((rowIndex: number) => {
    handleSelectedIndexChange(rowIndex)
    handleSelect(rowIndex)
  })
  const handleSectionRowClick = useCallback(
    (_worktree: Worktree, rowIndex: number) => {
      sectionRowClickRef.current(rowIndex)
    },
    [sectionRowClickRef]
  )

  // Opens the session that waits for the user, not the last used one.
  const handleRobotRowClick = useCallback(
    (worktree: Worktree, rowIndex: number) => {
      const state = robotStateById.get(worktree.id)
      if (state?.needsAttention && state.card) {
        useChatStore
          .getState()
          .setActiveSession(worktree.id, state.card.session.id)
      }
      sectionRowClickRef.current(rowIndex)
    },
    [robotStateById, sectionRowClickRef]
  )

  const moveSelectedWorktreeByKeyboard = useCallback(
    (direction: -1 | 1) => {
      if (!canvasReorderEnabled || reorderWorktrees.isPending) return

      const selectedItem =
        selectedIndex === null ? null : (flatCards[selectedIndex] ?? null)
      const selectedWorktreeId =
        selectedItem?.worktreeId ??
        useProjectsStore.getState().selectedWorktreeId ??
        null
      if (!selectedWorktreeId || selectedItem?.isPending) return

      const activeId = selectedWorktreeId
      const oldIndex = canvasDraggableIds.indexOf(activeId)
      if (oldIndex === -1) return

      const targetId = canvasDraggableIds[oldIndex + direction]
      if (!targetId) return

      if (selectedItem?.card) {
        highlightedCardRef.current = {
          worktreeId: activeId,
          sessionId: selectedItem.card.session.id,
        }
      } else {
        highlightedCardRef.current = null
      }

      reorderCanvasFromDrop(
        activeId,
        targetId,
        direction > 0 ? 'bottom' : 'top'
      )
    },
    [
      canvasDraggableIds,
      canvasReorderEnabled,
      flatCards,
      reorderCanvasFromDrop,
      reorderWorktrees.isPending,
      selectedIndex,
    ]
  )

  // Handle selection change for tracking in store
  const syncSelectionToStore = useCallback(
    (index: number) => {
      const item = flatCards[index]
      if (item) {
        // Sync projects store so CMD+O, CMD+M (magic modal), etc. use the correct worktree
        useProjectsStore.getState().selectWorktree(item.worktreeId)
        // Register worktree path so OpenInModal can find it
        useChatStore
          .getState()
          .registerWorktreePath(item.worktreeId, item.worktreePath)
      }
    },
    [flatCards]
  )

  useEffect(() => {
    const handleMoveSelectedWorktree = (event: Event) => {
      const direction = (event as CustomEvent).detail?.direction
      if (direction === 'up') moveSelectedWorktreeByKeyboard(-1)
      if (direction === 'down') moveSelectedWorktreeByKeyboard(1)
    }

    window.addEventListener(
      'move-selected-worktree',
      handleMoveSelectedWorktree
    )
    return () =>
      window.removeEventListener(
        'move-selected-worktree',
        handleMoveSelectedWorktree
      )
  }, [moveSelectedWorktreeByKeyboard])

  const handleFilterTabChange = useCallback(
    (value: CanvasFilterTab) => {
      if (value === activeFilterTab) return
      suppressNextRestoreAutoOpenRef.current = true
      useProjectsStore.getState().setProjectCanvasActiveFilter(projectId, value)
    },
    [activeFilterTab, projectId]
  )

  const handleFilterTabKeyboardNav = useCallback(
    (delta: -1 | 1) => {
      const currentIndex = canvasFilterTabs.findIndex(
        tab => tab.value === activeFilterTab
      )
      const safeCurrentIndex = currentIndex === -1 ? 0 : currentIndex
      const nextIndex =
        (safeCurrentIndex + delta + canvasFilterTabs.length) %
        canvasFilterTabs.length
      const nextTab = canvasFilterTabs[nextIndex]

      if (nextTab) {
        handleFilterTabChange(nextTab.value)
      }
    },
    [activeFilterTab, canvasFilterTabs, handleFilterTabChange]
  )
  const handleNavigateFilterTabLeft = useCallback(() => {
    handleFilterTabKeyboardNav(-1)
  }, [handleFilterTabKeyboardNav])
  const handleNavigateFilterTabRight = useCallback(() => {
    handleFilterTabKeyboardNav(1)
  }, [handleFilterTabKeyboardNav])

  // Keep selectedWorktreeId in sync whenever selectedIndex changes (click, keyboard, or external)
  // This fixes the bug where closing a session calls selectProject() which clears selectedWorktreeId,
  // but the dashboard still has a card selected via selectedIndex
  useEffect(() => {
    if (selectedIndex !== null) {
      syncSelectionToStore(selectedIndex)
    }
  }, [selectedIndex, syncSelectionToStore])

  // CMD+1–9: open worktree by index (dispatched by centralized keybinding system)
  const onOpenWorktreeByIndex = useEffectEvent((e: Event) => {
    const index = (e as CustomEvent).detail?.index as number
    if (typeof index !== 'number') return
    // First flat-card index per worktree (O(n) once, then O(1) lookups)
    const firstFlatIndexByWorktreeId = new Map<string, number>()
    for (let i = 0; i < flatCards.length; i++) {
      const fc = flatCards[i]
      if (fc && !firstFlatIndexByWorktreeId.has(fc.worktreeId)) {
        firstFlatIndexByWorktreeId.set(fc.worktreeId, i)
      }
    }
    // Find the nth non-pending worktree section
    let count = 0
    for (const section of worktreeSections) {
      if (section.isPending) continue
      if (count === index) {
        const flatIndex = firstFlatIndexByWorktreeId.get(section.worktree.id)
        if (flatIndex !== undefined) handleSelectedIndexChange(flatIndex)
        handleWorktreeClick(section.worktree.id, section.worktree.path)
        return
      }
      count++
    }
  })

  useEffect(() => {
    const handleOpenWorktreeByIndex = (e: Event) => onOpenWorktreeByIndex(e)
    window.addEventListener('open-worktree-by-index', handleOpenWorktreeByIndex)
    return () =>
      window.removeEventListener(
        'open-worktree-by-index',
        handleOpenWorktreeByIndex
      )
  }, [])

  // Cancel running session via cancel-prompt event (dispatched by centralized keybinding system)
  useEffect(() => {
    const handleCancelPrompt = () => {
      // Skip when session modal is open — ChatWindow handles it in that case
      if (useUIStore.getState().sessionChatModalOpen) return

      if (!selectedFlatCard?.card) return
      const sessionId = selectedFlatCard.card.session.id
      const worktreeId = selectedFlatCard.worktreeId
      const isSending =
        useChatStore.getState().sendingSessionIds[sessionId] ?? false
      if (isSending) {
        cancelChatMessage(sessionId, worktreeId)
      }
    }

    window.addEventListener('cancel-prompt', handleCancelPrompt)
    return () => window.removeEventListener('cancel-prompt', handleCancelPrompt)
  }, [selectedFlatCard])

  // Get selected card for shortcut events
  const selectedCard = selectedFlatCard?.card ?? null

  // Shortcut events for plan approval
  useCanvasShortcutEvents({
    selectedCard,
    enabled: !selectedWorktreeModal && selectedIndex !== null,
    onPlanApproval: (card, updatedPlan) =>
      card.session.backend === 'cursor'
        ? handleClearContextApprovalBuild(card, updatedPlan)
        : handlePlanApproval(card, updatedPlan),
    onPlanApprovalYolo: (card, updatedPlan) =>
      card.session.backend === 'cursor'
        ? handleClearContextApproval(card, updatedPlan)
        : handlePlanApprovalYolo(card, updatedPlan),
    onClearContextApproval: (card, updatedPlan) =>
      handleClearContextApproval(card, updatedPlan),
    onClearContextApprovalBuild: (card, updatedPlan) =>
      handleClearContextApprovalBuild(card, updatedPlan),
    onWorktreeApproval: handleWorktreeApproval
      ? (card, updatedPlan) => handleWorktreeApproval(card, updatedPlan)
      : null,
    onWorktreeApprovalYolo: handleWorktreeApprovalYolo
      ? (card, updatedPlan) => handleWorktreeApprovalYolo(card, updatedPlan)
      : null,
    skipLabelHandling: true,
  })

  // Worktree label modal state
  const [worktreeLabelModalOpen, setWorktreeLabelModalOpen] = useState(false)
  const [worktreeLabelTarget, setWorktreeLabelTarget] = useState<{
    worktreeId: string
    currentLabels: LabelData[]
  } | null>(null)
  const [labelDeleteTarget, setLabelDeleteTarget] = useState<{
    label: LabelData
    assignedCount: number
  } | null>(null)

  const openWorktreeLabelModal = useCallback(
    (worktree: Worktree) => {
      setWorktreeLabelTarget({
        worktreeId: worktree.id,
        currentLabels: mergePinnedLabels(
          getWorktreeLabels(worktree),
          projectPinnedLabels
        ),
      })
      setWorktreeLabelModalOpen(true)
    },
    [projectPinnedLabels]
  )

  // Listen for toggle-session-label event — open label modal for worktree
  const onToggleSessionLabel = useEffectEvent(() => {
    if (selectedIndex === null) return
    const flatCard = flatCards[selectedIndex]
    if (!flatCard) return

    const section = worktreeSections.find(
      s => s.worktree.id === flatCard.worktreeId
    )
    if (!section) return

    openWorktreeLabelModal(section.worktree)
  })

  useEffect(() => {
    if (!!selectedWorktreeModal || selectedIndex === null) return

    const handleToggleLabel = () => onToggleSessionLabel()
    window.addEventListener('toggle-session-label', handleToggleLabel)
    return () =>
      window.removeEventListener('toggle-session-label', handleToggleLabel)
  }, [selectedWorktreeModal, selectedIndex])

  // Linked projects modal (opened by MagicModal via UI store)
  const linkedProjectsModalOpen = useUIStore(
    state => state.linkedProjectsModalOpen
  )
  const handleLinkedProjectsModalChange = useCallback((open: boolean) => {
    useUIStore.getState().setLinkedProjectsModalOpen(open)
  }, [])

  // CMD+G: Open git diff for selected worktree
  useEffect(() => {
    if (!!selectedWorktreeModal || selectedIndex === null) return

    const handleOpenGitDiff = (e: Event) => {
      const requestedType = (e as CustomEvent).detail?.type as
        | 'uncommitted'
        | 'branch'
        | undefined

      const flatCard = flatCards[selectedIndex]
      if (!flatCard) return

      const section = worktreeSections.find(
        s => s.worktree.id === flatCard.worktreeId
      )
      if (!section) return

      const isBase = isBaseSession(section.worktree)
      const defaultBranch =
        (projectsById.get(section.worktree.project_id) ?? project)
          .default_branch ?? 'main'

      setCanvasDiffRequest(prev => {
        if (requestedType) {
          return getCanvasDiffRequest(
            section.worktree,
            defaultBranch,
            requestedType
          )
        }
        if (prev) {
          return {
            ...prev,
            type: prev.type === 'uncommitted' ? 'branch' : 'uncommitted',
          }
        }
        return getCanvasDiffRequest(
          section.worktree,
          defaultBranch,
          isBase ? 'uncommitted' : 'branch'
        )
      })
    }

    window.addEventListener('open-git-diff', handleOpenGitDiff)
    return () => window.removeEventListener('open-git-diff', handleOpenGitDiff)
  }, [
    selectedWorktreeModal,
    selectedIndex,
    flatCards,
    worktreeSections,
    project,
    projectsById,
  ])

  const handleWorktreeLabelApply = useCallback(
    async (labels: LabelData[]) => {
      if (!worktreeLabelTarget) return

      try {
        await invoke('update_worktree_labels', {
          worktreeId: worktreeLabelTarget.worktreeId,
          labels,
        })
        useProjectsStore
          .getState()
          .setProjectCanvasLabels(
            projectId,
            mergeLabelRegistry(
              mergeLabelRegistry(
                projectLabels,
                worktreeLabelTarget.currentLabels
              ),
              labels
            )
          )
        setWorktreeLabelTarget(target =>
          target ? { ...target, currentLabels: labels } : target
        )
        queryClient.invalidateQueries({
          queryKey: projectsQueryKeys.worktrees(
            rowProjectId(worktreeLabelTarget.worktreeId)
          ),
        })
      } catch (error) {
        toast.error(`Failed to update labels: ${error}`)
      }
    },
    [worktreeLabelTarget, queryClient, projectId, projectLabels, rowProjectId]
  )

  const handleLabelPinnedChange = useCallback(
    async (label: LabelData, pinned: boolean) => {
      const nextPinnedLabels = setLabelPinned(
        projectPinnedLabels,
        label,
        pinned
      )

      useProjectsStore
        .getState()
        .setProjectCanvasPinnedLabels(projectId, nextPinnedLabels)
      useProjectsStore
        .getState()
        .setProjectCanvasLabels(
          projectId,
          mergeLabelRegistry(projectLabels, [{ ...label, pinned }])
        )

      const worktreesToUpdate = worktreeSections.flatMap(s => {
        const wt = s.worktree
        return getWorktreeLabels(wt).some(
          existing => existing.name.toLowerCase() === label.name.toLowerCase()
        )
          ? [wt]
          : []
      })

      if (worktreesToUpdate.length > 0) {
        const results = await Promise.allSettled(
          worktreesToUpdate.map(wt =>
            invoke('update_worktree_labels', {
              worktreeId: wt.id,
              labels: getWorktreeLabels(wt).map(existing =>
                existing.name.toLowerCase() === label.name.toLowerCase()
                  ? { ...existing, pinned }
                  : existing
              ),
            })
          )
        )

        const failures = results.filter(r => r.status === 'rejected')
        if (failures.length > 0) {
          toast.error(
            `Failed to update pinned state for ${failures.length} worktree(s)`
          )
        }

        invalidateWorktreeLists(worktreesToUpdate)
      }

      setWorktreeLabelTarget(target =>
        target
          ? {
              ...target,
              currentLabels: mergePinnedLabels(
                target.currentLabels.map(existing =>
                  existing.name.toLowerCase() === label.name.toLowerCase()
                    ? { ...existing, pinned }
                    : existing
                ),
                nextPinnedLabels
              ),
            }
          : target
      )
    },
    [
      invalidateWorktreeLists,
      projectId,
      projectLabels,
      projectPinnedLabels,
      worktreeSections,
    ]
  )

  const handleLabelColorChange = useCallback(
    async (labelName: string, newColor: string) => {
      useProjectsStore
        .getState()
        .setProjectCanvasLabels(
          projectId,
          updateWorktreeLabelsByName(projectLabels, labelName, newColor)
        )

      if (
        projectPinnedLabels.some(
          label => label.name.toLowerCase() === labelName.toLowerCase()
        )
      ) {
        useProjectsStore.getState().setProjectCanvasPinnedLabels(
          projectId,
          projectPinnedLabels.map(label =>
            label.name.toLowerCase() === labelName.toLowerCase()
              ? { ...label, color: newColor }
              : label
          )
        )
      }

      const worktreesToUpdate = worktreeSections.flatMap(s => {
        const wt = s.worktree
        return getWorktreeLabels(wt).some(
          label => label.name.toLowerCase() === labelName.toLowerCase()
        )
          ? [wt]
          : []
      })

      if (worktreesToUpdate.length === 0) return

      const results = await Promise.allSettled(
        worktreesToUpdate.map(wt =>
          invoke('update_worktree_labels', {
            worktreeId: wt.id,
            labels: updateWorktreeLabelsByName(
              getWorktreeLabels(wt),
              labelName,
              newColor
            ),
          })
        )
      )

      const failures = results.filter(r => r.status === 'rejected')
      if (failures.length > 0) {
        toast.error(`Failed to update color for ${failures.length} worktree(s)`)
      }

      invalidateWorktreeLists(worktreesToUpdate)
    },
    [
      invalidateWorktreeLists,
      projectId,
      projectLabels,
      projectPinnedLabels,
      worktreeSections,
    ]
  )

  const handleDeleteLabelRequest = useCallback(
    (label: LabelData) => {
      const allWorktrees = [...readyWorktrees, ...pendingWorktrees]
      setLabelDeleteTarget({
        label,
        assignedCount: countWorktreesWithLabel(allWorktrees, label.name),
      })
    },
    [readyWorktrees, pendingWorktrees]
  )

  const handleConfirmDeleteLabel = useCallback(async () => {
    if (!labelDeleteTarget) return

    const labelName = labelDeleteTarget.label.name
    const allWorktrees = [...readyWorktrees, ...pendingWorktrees]
    const worktreesToUpdate = allWorktrees.filter(wt =>
      getWorktreeLabels(wt).some(
        label => label.name.toLowerCase() === labelName.toLowerCase()
      )
    )

    useProjectsStore
      .getState()
      .setProjectCanvasLabels(
        projectId,
        deleteLabelFromRegistry(projectLabels, labelName)
      )
    useProjectsStore
      .getState()
      .setProjectCanvasPinnedLabels(
        projectId,
        deleteLabelFromRegistry(projectPinnedLabels, labelName)
      )

    if (worktreesToUpdate.length > 0) {
      const results = await Promise.allSettled(
        worktreesToUpdate.map(wt =>
          invoke('update_worktree_labels', {
            worktreeId: wt.id,
            labels: removeLabelFromLabels(getWorktreeLabels(wt), labelName),
          })
        )
      )

      const failures = results.filter(r => r.status === 'rejected')
      if (failures.length > 0) {
        toast.error(
          `Failed to delete label from ${failures.length} worktree(s)`
        )
      } else {
        toast.success(`Deleted label "${labelName}"`)
      }

      invalidateWorktreeLists(worktreesToUpdate)
    } else {
      toast.success(`Deleted label "${labelName}"`)
    }

    setWorktreeLabelTarget(target =>
      target
        ? {
            ...target,
            currentLabels: removeLabelFromLabels(
              target.currentLabels,
              labelName
            ),
          }
        : target
    )
    setLabelDeleteTarget(null)
  }, [
    invalidateWorktreeLists,
    labelDeleteTarget,
    pendingWorktrees,
    projectId,
    projectLabels,
    projectPinnedLabels,
    readyWorktrees,
  ])

  // Keyboard navigation - disable when any modal/dialog is open
  const isModalOpen =
    !!selectedWorktreeModal || worktreeLabelModalOpen || !!labelDeleteTarget
  const { cardRefs } = useCanvasKeyboardNav({
    cards: flatCards,
    selectedIndex,
    onSelectedIndexChange: handleSelectedIndexChange,
    onSelect: handleSelect,
    onNavigateLeft: handleNavigateFilterTabLeft,
    onNavigateRight: handleNavigateFilterTabRight,
    onMoveUp: () => moveSelectedWorktreeByKeyboard(-1),
    onMoveDown: () => moveSelectedWorktreeByKeyboard(1),
    enabled: !isModalOpen,
    onSelectionChange: syncSelectionToStore,
  })

  // Listen for close-session-or-worktree event to handle CMD+W
  useEffect(() => {
    const handleCloseSessionOrWorktree = (e: Event) => {
      // If modal is open, SessionChatModal intercepts CMD+W — let it handle
      if (selectedWorktreeModal) return

      // Consume the event to prevent the legacy useCloseSessionOrWorktreeKeybinding fallback
      e.stopImmediatePropagation()

      // No modal open — close the worktree of the selected card
      if (selectedIndex !== null && flatCards[selectedIndex]) {
        const item = flatCards[selectedIndex]
        if (!item.card) return // pending worktree, skip

        const section = worktreeSections.find(
          s => s.worktree.id === item.worktreeId
        )
        if (section && isBaseSession(section.worktree)) return
        setCloseWorktreeTarget({
          worktreeId: item.worktreeId,
          branchName: section?.worktree.branch,
        })
      }
    }

    window.addEventListener(
      'close-session-or-worktree',
      handleCloseSessionOrWorktree,
      {
        capture: true,
      }
    )
    return () =>
      window.removeEventListener(
        'close-session-or-worktree',
        handleCloseSessionOrWorktree,
        { capture: true }
      )
  }, [selectedWorktreeModal, selectedIndex, flatCards, worktreeSections])

  // Listen for create-new-session event to handle CMD+T / picker shortcut
  useEffect(() => {
    const handleCreateNewSession = (e: Event) => {
      // Don't create if modal is already open
      if (selectedWorktreeModal) return

      // Use selected card, or fallback to first card
      const item =
        selectedIndex !== null ? flatCards[selectedIndex] : flatCards[0]
      if (!item) return

      e.stopImmediatePropagation()
      const intent =
        (e as CustomEvent<{ intent?: 'default' | 'picker' }>).detail?.intent ??
        'picker'

      useUIStore.getState().openNewSessionModeModal({
        worktreeId: item.worktreeId,
        worktreePath: item.worktreePath,
        origin: 'canvas',
        intent,
      })
    }

    window.addEventListener('create-new-session', handleCreateNewSession, {
      capture: true,
    })
    return () =>
      window.removeEventListener('create-new-session', handleCreateNewSession, {
        capture: true,
      })
  }, [selectedWorktreeModal, selectedIndex, flatCards])

  // Listen for open-session-modal event (fired by ChatWindow when creating new session inside modal,
  // or by UnreadBell to open a session on the project canvas)
  const onOpenWorktreeModal = useEffectEvent(
    (worktreeId: string, worktreePath: string) => {
      openWorktreeModal(worktreeId, worktreePath)
    }
  )

  useEffect(() => {
    const handleOpenSessionModal = (
      e: CustomEvent<{
        sessionId: string
        worktreeId?: string
        worktreePath?: string
      }>
    ) => {
      const { sessionId, worktreeId, worktreePath } = e.detail

      // If worktreeId/worktreePath provided, open the modal for that worktree
      // (e.g. from UnreadBell navigating to a session on the project canvas)
      if (worktreeId && worktreePath) {
        if (sessionId) {
          highlightedCardRef.current = { worktreeId, sessionId }
          useChatStore.getState().setActiveSession(worktreeId, sessionId)
        }
        onOpenWorktreeModal(worktreeId, worktreePath)
        return
      }

      // Otherwise, the modal is already open — just switch tab
      if (selectedWorktreeModal) {
        useChatStore
          .getState()
          .setActiveSession(
            selectedWorktreeModal.worktreeId,
            e.detail.sessionId
          )
      }
    }

    window.addEventListener(
      'open-session-modal',
      handleOpenSessionModal as EventListener
    )
    return () =>
      window.removeEventListener(
        'open-session-modal',
        handleOpenSessionModal as EventListener
      )
  }, [selectedWorktreeModal])

  // Periodically refresh git status for all worktrees while on the dashboard
  // (once per minute; the active worktree is polled faster by the backend)
  useEffect(() => {
    if (!isTauri() || readyWorktrees.length === 0) return

    const interval = setInterval(() => {
      if (document.hasFocus()) {
        for (const id of memberProjectIds) fetchWorktreesStatus(id)
      }
    }, 60_000)

    return () => clearInterval(interval)
  }, [memberProjectIds, readyWorktrees.length])

  // Refresh git status when session modal closes (user returns to canvas)
  const prevModalRef = useRef(selectedWorktreeModal)
  useEffect(() => {
    const wasOpen = !!prevModalRef.current
    const isOpen = !!selectedWorktreeModal
    prevModalRef.current = selectedWorktreeModal

    if (wasOpen && !isOpen && isTauri()) {
      for (const id of memberProjectIds) fetchWorktreesStatus(id)
    }
  }, [selectedWorktreeModal, memberProjectIds])

  // Check if loading
  const isLoading =
    worktreesLoading ||
    (readyWorktrees.length > 0 &&
      readyWorktrees.some(wt => !sessionsByWorktreeId.has(wt.id)))

  const sessionModalOpen =
    !!selectedWorktreeModal && !!selectedModalWorktree && !!project
  // Mount the session modal on its first open, then keep it mounted.
  const [sessionModalMounted, setSessionModalMounted] = useState(false)
  if (sessionModalOpen && !sessionModalMounted) setSessionModalMounted(true)

  const restoringSession =
    awaitingSessionRestore &&
    !selectedWorktreeModal &&
    selectedIndex === null &&
    (isLoading || flatCards.some(fc => !fc.isPending && fc.card))

  if (restoringSession) {
    // Keep the canvas empty until the session opens, so the worktree list
    // does not flash first.
    return (
      <CanvasLoadingView
        projectName={project?.name ?? ''}
        titleBarNameSlot={titleBarNameSlot}
        skeleton={false}
      />
    )
  }
  if (isLoading && worktreeSections.length === 0) {
    return (
      <CanvasLoadingView
        projectName={project?.name ?? ''}
        titleBarNameSlot={titleBarNameSlot}
      />
    )
  }

  if (!project) {
    return (
      <div className="flex h-full items-center justify-center text-muted-foreground">
        No project selected
      </div>
    )
  }

  const activeFilterLabel =
    canvasFilterTabs.find(tab => tab.value === activeFilterTab)?.label ?? 'All'
  const hasAnyVisibleWorktrees = filterTabCounts.all > 0

  // Track global card index for refs
  let cardIndex = 0

  const projectMenu = (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size={projectMenuSlot ? 'icon-xs' : 'icon-sm'}
          className={cn(
            'relative',
            projectMenuSlot
              ? 'rounded-none text-foreground/70 hover:text-foreground'
              : 'text-muted-foreground'
          )}
          aria-label="Project actions"
        >
          {projectMenuSlot ? (
            <Category className="size-3.5" />
          ) : (
            <MoreHorizontal className="h-4 w-4" />
          )}
          {failedWorkflowCount > 0 && (
            <span
              aria-hidden
              className="absolute top-1 right-1 size-1.5 rounded-full bg-destructive"
            />
          )}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-64">
        <DropdownMenuItem
          onSelect={() => {
            useProjectsStore.getState().selectProject(projectId)
            useUIStore.getState().setNewWorktreeModalOpen(true)
          }}
        >
          <Plus className="h-4 w-4" />
          New Worktree
        </DropdownMenuItem>

        <DropdownMenuItem
          onSelect={() => requestImportExistingWorktree(projectId)}
        >
          <Download className="h-4 w-4" />
          Import Existing Worktree
        </DropdownMenuItem>

        <DropdownMenuItem
          onSelect={() =>
            useProjectsStore.getState().openProjectSettings(projectId)
          }
        >
          <Settings className="h-4 w-4" />
          Project Settings
        </DropdownMenuItem>

        <DropdownMenuSeparator />
        <DropdownMenuItem
          onSelect={() => {
            useProjectsStore.getState().selectProject(projectId)
            const { setNewWorktreeModalDefaultTab, setNewWorktreeModalOpen } =
              useUIStore.getState()
            setNewWorktreeModalDefaultTab('issues')
            setNewWorktreeModalOpen(true)
          }}
        >
          <CircleDot className="h-4 w-4 text-success" />
          {issueCount > 0 ? `${issueCount} Issues` : 'Issues'}
        </DropdownMenuItem>
        <DropdownMenuItem
          onSelect={() => {
            useProjectsStore.getState().selectProject(projectId)
            const { setNewWorktreeModalDefaultTab, setNewWorktreeModalOpen } =
              useUIStore.getState()
            setNewWorktreeModalDefaultTab('prs')
            setNewWorktreeModalOpen(true)
          }}
        >
          <GitPullRequestArrow className="h-4 w-4 text-info" />
          {openPRCount > 0
            ? `${openPRCount} ${forgeLabels.pullRequestsShort}`
            : forgeLabels.pullRequestsShort}
        </DropdownMenuItem>
        {isGithub && (
          <DropdownMenuItem
            onSelect={() =>
              useUIStore.getState().setWorkflowRunsModalOpen(true, {
                projectId: project.id,
                projectPath: project.path,
              })
            }
          >
            {failedWorkflowCount > 0 ? (
              <AlertCircle className="h-4 w-4 text-destructive" />
            ) : (
              <Activity className="h-4 w-4" />
            )}
            {failedWorkflowCount > 0
              ? `${failedWorkflowCount} Failed Workflows`
              : workflowRunCount > 0
                ? `${workflowRunCount} Workflows`
                : 'Workflows'}
          </DropdownMenuItem>
        )}
        {isGithub && (
          <DropdownMenuItem
            onSelect={() => {
              useProjectsStore.getState().selectProject(projectId)
              const { setNewWorktreeModalDefaultTab, setNewWorktreeModalOpen } =
                useUIStore.getState()
              setNewWorktreeModalDefaultTab('security')
              setNewWorktreeModalOpen(true)
            }}
          >
            <ShieldAlert className="h-4 w-4 text-warning" />
            {securityCount > 0 ? `${securityCount} Security` : 'Security'}
          </DropdownMenuItem>
        )}

        {(canOpenEditor ||
          canOpenTerminal ||
          canOpenInFinder(project.serverId)) && (
          <>
            <DropdownMenuSeparator />

            {canOpenEditor && (
              <DropdownMenuItem
                onSelect={() =>
                  openInEditor.mutate({
                    worktreePath: project.path,
                    projectId: project.id,
                    editor: preferences?.editor,
                  })
                }
              >
                <Code className="h-4 w-4" />
                Open in {getEditorLabel(preferences?.editor)}
              </DropdownMenuItem>
            )}

            {canOpenInFinder(project.serverId) && (
              <DropdownMenuItem
                onSelect={() =>
                  openInFinder.mutate({
                    worktreePath: project.path,
                    projectId: project.id,
                  })
                }
              >
                <FolderOpen className="h-4 w-4" />
                Open in Finder
              </DropdownMenuItem>
            )}

            {canOpenTerminal && (
              <DropdownMenuItem
                onSelect={() =>
                  openInTerminal.mutate({
                    worktreePath: project.path,
                    projectId: project.id,
                    terminal: preferences?.terminal,
                  })
                }
              >
                <Terminal className="h-4 w-4" />
                Open in {getTerminalLabel(preferences?.terminal)}
              </DropdownMenuItem>
            )}

            {canOpenInFinder(project.serverId) && (
              <>
                <DropdownMenuSeparator />

                <DropdownMenuItem
                  onSelect={() => openWorktreesFolder.mutate(projectId)}
                >
                  <Folder className="h-4 w-4" />
                  Open Worktrees Folder
                </DropdownMenuItem>
              </>
            )}
          </>
        )}

        {!canOpenEditor &&
          !canOpenTerminal &&
          !canOpenInFinder(project.serverId) && <DropdownMenuSeparator />}

        {!isMobile && (
          <ScriptsSubmenu
            projectId={project.id}
            owner={{ projectId: project.id }}
            worktreePath={project.path}
            onRun={handlePackageScript}
          />
        )}

        <DropdownMenuItem onSelect={() => openOnGitHub.mutate(projectId)}>
          <ExternalLink className="h-4 w-4" />
          Open on {forgeLabels.name}
        </DropdownMenuItem>

        {isMobile ? (
          <DropdownMenuItem onSelect={() => setIsSortSheetOpen(true)}>
            <ArrowUpDown className="h-4 w-4 text-muted-foreground" />
            Sort worktrees
          </DropdownMenuItem>
        ) : (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger className="gap-2">
              <ArrowUpDown className="h-4 w-4 text-muted-foreground" />
              Sort worktrees
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-44">
              <DropdownMenuRadioGroup
                value={worktreeSortMode}
                onValueChange={value =>
                  useProjectsStore
                    .getState()
                    .setProjectCanvasWorktreeSortMode(
                      projectId,
                      value as WorktreeSortMode
                    )
                }
              >
                {WORKTREE_SORT_OPTIONS.map(option => (
                  <DropdownMenuRadioItem
                    key={option.value}
                    value={option.value}
                  >
                    {option.label}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}

        {/* Server groups exist only when the canvas lists several servers
            (native app, including the phone app); web access lists one. */}
        {showServerBadges && isMobile && (
          <DropdownMenuItem onSelect={() => setIsGroupSheetOpen(true)}>
            <Layers className="h-4 w-4 text-muted-foreground" />
            Group worktrees
          </DropdownMenuItem>
        )}
        {showServerBadges && !isMobile && (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger className="gap-2">
              <Layers className="h-4 w-4 text-muted-foreground" />
              Group worktrees
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent className="w-44">
              <DropdownMenuRadioGroup
                value={worktreeGroupMode}
                onValueChange={value =>
                  useProjectsStore
                    .getState()
                    .setProjectCanvasWorktreeGroupMode(
                      projectId,
                      value as WorktreeGroupMode
                    )
                }
              >
                {WORKTREE_GROUP_OPTIONS.map(option => (
                  <DropdownMenuRadioItem
                    key={option.value}
                    value={option.value}
                  >
                    {option.label}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}

        <DropdownMenuSeparator />

        <DropdownMenuItem
          variant="destructive"
          onSelect={() => removeProject.mutate(projectId)}
          disabled={removableWorktreeCount > 0}
          className="whitespace-nowrap"
        >
          <Trash2 className="h-4 w-4 shrink-0" />
          Remove Project
          {removableWorktreeCount > 0 && (
            <span className="ml-auto text-xs opacity-60 shrink-0">
              ({removableWorktreeCount} worktrees)
            </span>
          )}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )

  return (
    <div className="relative flex h-full flex-col">
      {threadDetailsSlot &&
        createPortal(
          // Usage comes from the project's server: the phone app has no local CLIs
          <SettingsTargetProvider serverId={projectServerId(project)}>
            <ThreadDetailsButton worktreeId={null} />
          </SettingsTargetProvider>,
          threadDetailsSlot
        )}
      <div className="flex-1 flex flex-col overflow-auto">
        {/* Header and filters - sticky together over content */}
        <div className="sticky top-0 z-10 bg-background/60 backdrop-blur-md">
          {projectMenuSlot &&
          titleBarNameSlot &&
          titleBarActionsSlot &&
          titleBarCenterSlot ? (
            <>
              {createPortal(
                <h2 className="truncate text-sm font-medium">
                  {project.name}
                </h2>,
                titleBarNameSlot
              )}
              {createPortal(projectMenu, projectMenuSlot)}
              {createPortal(
                <>
                  {(worktreeSections.length > 0 || searchQuery) && (
                    <div className="relative w-64">
                      <Search className="pointer-events-none absolute left-2 top-1/2 size-3 -translate-y-1/2 text-muted-foreground" />
                      <Input
                        ref={searchInputRef}
                        placeholder="Search worktrees and sessions..."
                        value={searchQuery}
                        onChange={e => setSearchQuery(e.target.value)}
                        aria-label="Search worktrees and sessions"
                        name="worktree-search"
                        className="h-6 border-0 bg-transparent pl-6 text-xs shadow-none dark:bg-transparent"
                      />
                    </div>
                  )}
                </>,
                titleBarCenterSlot
              )}
              {createPortal(
                <>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label="New worktree"
                        className="rounded-none text-foreground/70 hover:text-foreground"
                        onClick={() => {
                          useProjectsStore.getState().selectProject(projectId)
                          useUIStore.getState().setNewWorktreeModalOpen(true)
                        }}
                      >
                        <Plus className="size-3.5" />
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent>New worktree</TooltipContent>
                  </Tooltip>
                </>,
                titleBarActionsSlot
              )}
            </>
          ) : (
            <div
              className={cn(
                // Same height as the session header so the project title lines up
                'relative grid grid-cols-[auto_1fr_auto] items-center gap-4 px-4 border-b border-border/20',
                MODAL_TERMINAL_PRIMARY_ROW_CLASS
              )}
            >
              <div className="flex flex-col shrink-0">
                <div className="flex items-center gap-2">
                  <h2 className="truncate text-sm font-normal text-muted-foreground">
                    {project.name}
                  </h2>
                  {projectMenu}
                  {isMobile && (
                    <>
                      <CanvasOptionSheet
                        open={isSortSheetOpen}
                        onOpenChange={setIsSortSheetOpen}
                        title="Sort worktrees"
                        description="Choose how worktrees are ordered in this project."
                        options={WORKTREE_SORT_OPTIONS}
                        value={worktreeSortMode}
                        onSelect={value =>
                          useProjectsStore
                            .getState()
                            .setProjectCanvasWorktreeSortMode(projectId, value)
                        }
                      />
                      {showServerBadges && (
                        <CanvasOptionSheet
                          open={isGroupSheetOpen}
                          onOpenChange={setIsGroupSheetOpen}
                          title="Group worktrees"
                          description="Choose how worktrees are grouped in this project."
                          options={WORKTREE_GROUP_OPTIONS}
                          value={worktreeGroupMode}
                          onSelect={value =>
                            useProjectsStore
                              .getState()
                              .setProjectCanvasWorktreeGroupMode(
                                projectId,
                                value
                              )
                          }
                        />
                      )}
                    </>
                  )}
                  {/* Mobile: magnifier icon inline with badges */}
                  {isMobile &&
                    (worktreeSections.length > 0 || searchQuery) &&
                    !isMobileSearchOpen && (
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        className="relative text-muted-foreground"
                        onClick={() => setIsMobileSearchOpen(true)}
                        aria-label="Open search"
                      >
                        <Search className="h-4 w-4" />
                        {searchQuery && (
                          <span className="absolute top-0.5 right-0.5 h-2 w-2 rounded-full bg-primary" />
                        )}
                      </Button>
                    )}
                </div>
              </div>
              {(worktreeSections.length > 0 || searchQuery) && (
                <>
                  {/* Desktop: inline search bar */}
                  {!isMobile && (
                    <div className="flex justify-center">
                      <div className="relative w-full max-w-xs">
                        <Search className="pointer-events-none absolute left-2 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
                        <Input
                          ref={searchInputRef}
                          placeholder="Search worktrees and sessions..."
                          value={searchQuery}
                          onChange={e => setSearchQuery(e.target.value)}
                          aria-label="Search worktrees and sessions"
                          name="worktree-search"
                          className="h-8 border-0 bg-transparent pl-7 text-xs shadow-none dark:bg-transparent"
                        />
                      </div>
                    </div>
                  )}

                  {/* Mobile: full-width search overlay */}
                  {isMobile && isMobileSearchOpen && (
                    <div className="absolute inset-0 z-20 flex items-center gap-2 bg-background/95 backdrop-blur-md px-4">
                      <div className="relative flex-1">
                        <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                        <Input
                          ref={searchInputRef}
                          placeholder="Search worktrees and sessions..."
                          value={searchQuery}
                          onChange={e => setSearchQuery(e.target.value)}
                          onKeyDown={e => {
                            if (e.key === 'Escape') {
                              setIsMobileSearchOpen(false)
                            }
                          }}
                          aria-label="Search worktrees and sessions"
                          name="worktree-search"
                          className="pl-9 bg-transparent border-border/30"
                        />
                      </div>
                      {searchQuery && (
                        <Button
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 shrink-0 text-muted-foreground"
                          onClick={() => setSearchQuery('')}
                          aria-label="Clear search"
                        >
                          <X className="h-4 w-4" />
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        size="sm"
                        className="shrink-0 text-muted-foreground text-sm"
                        onClick={() => setIsMobileSearchOpen(false)}
                        aria-label="Close search"
                      >
                        Cancel
                      </Button>
                    </div>
                  )}
                </>
              )}
              <div className="flex items-center gap-2 shrink-0 justify-end col-start-3">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className={raisedToolbar}
                  onClick={() => {
                    useProjectsStore.getState().selectProject(projectId)
                    useUIStore.getState().setNewWorktreeModalOpen(true)
                  }}
                >
                  <Plus className="h-3.5 w-3.5" />
                  New worktree
                </Button>
              </div>
            </div>
          )}

          {/* Same height as the chat session tabs and the right panel header
              so their bottom borders line up */}
          <div className="flex h-10 items-center border-b border-border/20 bg-background/80 px-2 md:px-4">
            <div
              role="tablist"
              aria-label="Worktree filters"
              className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto scrollbar-hide"
            >
              {canvasFilterTabs.map(tab => {
                const isActive = activeFilterTab === tab.value
                const settingsPane =
                  'settingsPane' in tab ? tab.settingsPane : undefined
                const badge = 'badge' in tab ? tab.badge : undefined
                return (
                  <div
                    key={tab.value}
                    className="inline-flex shrink-0 items-center gap-0.5"
                  >
                    <button
                      type="button"
                      role="tab"
                      aria-selected={isActive}
                      className={cn(
                        'inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs transition-colors',
                        isActive
                          ? 'bg-muted text-foreground'
                          : 'text-muted-foreground hover:bg-accent hover:text-foreground'
                      )}
                      onClick={() => handleFilterTabChange(tab.value)}
                    >
                      {isLabelFilterTabItem(tab) ? (
                        <span
                          className="size-2 shrink-0 rounded-full"
                          style={{ backgroundColor: tab.color }}
                        />
                      ) : (
                        <tab.icon className="size-3.5" />
                      )}
                      <span>{tab.label}</span>
                      {badge && (
                        <span className="rounded border border-border px-1 text-2xs uppercase leading-4 tracking-wide text-muted-foreground">
                          {badge}
                        </span>
                      )}
                      <span className="tabular-nums text-muted-foreground">
                        {isLabelFilterTabItem(tab)
                          ? tab.count
                          : filterTabCounts[tab.value]}
                      </span>
                    </button>
                    {settingsPane && (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <button
                            type="button"
                            aria-label={`Configure ${tab.label}`}
                            className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                            onClick={() =>
                              useProjectsStore
                                .getState()
                                .openProjectSettings(projectId, settingsPane)
                            }
                          >
                            <Settings className="size-3.5" />
                          </button>
                        </TooltipTrigger>
                        <TooltipContent>{`Configure ${tab.label}`}</TooltipContent>
                      </Tooltip>
                    )}
                  </div>
                )
              })}
            </div>
          </div>
        </div>

        {activeFilterTab === 'auto_fix' && (
          <MrRobotStatusBar
            key={project.id}
            project={project}
            rows={robotRows}
          />
        )}

        {/* Canvas View */}
        <div
          className={`flex-1 pb-16 ${worktreeSections.length === 0 && !searchQuery && activeFilterTab !== 'auto_fix' ? '' : 'px-2 pt-2 md:px-4'}`}
        >
          {worktreeSections.length === 0 ? (
            activeFilterTab === 'auto_fix' ? null : searchQuery ? (
              <div className="flex h-full items-center justify-center text-muted-foreground">
                No {activeFilterLabel.toLowerCase()} worktrees or sessions match
                your search
              </div>
            ) : activeFilterTab === 'all' && !hasAnyVisibleWorktrees ? (
              <EmptyDashboardTabs
                projectId={projectId}
                projectPath={project?.path ?? null}
              />
            ) : (
              <div className="flex h-full items-center justify-center text-muted-foreground">
                No {activeFilterLabel.toLowerCase()} worktrees
              </div>
            )
          ) : (
            <div
              className={cn(
                'group/canvas-list flex flex-col',
                // Keep row columns aligned, but drop a column when no row uses it.
                '[&:not(:has([data-row-slot=git]:not(:empty)))_[data-row-slot=git]]:hidden',
                '[&:not(:has([data-row-slot=age]:not(:empty)))_[data-row-slot=age]]:hidden'
              )}
              onDragOver={handleNativeCanvasDragOver}
              onDrop={handleNativeCanvasDrop}
              onDragEnd={handleNativeCanvasDragEnd}
            >
              {(() => {
                let previousServerId: string | null = null
                let previousStateGroup: string | null = null
                return worktreeSections.map(section => {
                  const currentIndex = cardIndex++
                  const rowState =
                    canvasRowStateById.get(section.worktree.id) ?? 'idle'
                  const serverId = groupByServer
                    ? sectionServerId(section)
                    : null
                  const stateGroup = rowStateGroupKey(section, rowState)
                  const serverHeader =
                    serverId && serverId !== previousServerId ? (
                      <CanvasServerGroupHeader
                        key={`server-group-${serverId}`}
                        serverId={serverId}
                        label={serverTagName(
                          projectsById.get(section.worktree.project_id) ??
                            project
                        )}
                        count={serverGroupCounts.get(serverId) ?? 0}
                        previousServerId={
                          serverGroupIds[
                            serverGroupIds.indexOf(serverId) - 1
                          ] ?? null
                        }
                        nextServerId={
                          serverGroupIds[
                            serverGroupIds.indexOf(serverId) + 1
                          ] ?? null
                        }
                        showMoveButtons={serverGroupIds.length > 1}
                        onMove={moveCanvasServerGroup}
                      />
                    ) : null
                  const groupHeader =
                    stateGroup !== previousStateGroup ? (
                      <>
                        {serverHeader}
                        <ListGroupHeader
                          key={`group-${stateGroup}`}
                          label={CANVAS_ROW_STATE_LABELS[rowState]}
                          count={canvasRowStateCounts.get(stateGroup) ?? 0}
                        />
                      </>
                    ) : null
                  previousServerId = serverId
                  previousStateGroup = stateGroup
                  const robotState =
                    activeFilterTab === 'auto_fix'
                      ? robotStateById.get(section.worktree.id)
                      : undefined
                  const issueSkipped = Boolean(
                    section.worktree.issue_number &&
                    project.auto_fix_skipped_issues?.includes(
                      section.worktree.issue_number
                    )
                  )
                  const isReorderDisabled =
                    !canvasReorderEnabled ||
                    reorderWorktrees.isPending ||
                    !canManuallyReorderWorktree(section.worktree)

                  if (section.isPending) {
                    return (
                      <Fragment key={section.worktree.id}>
                        {groupHeader}
                        <SortableCanvasWorktreeSection
                          section={section}
                          group={stateGroup}
                          disabled={true}
                          isDragging={
                            canvasDragState.draggingId === section.worktree.id
                          }
                          closestEdge={
                            canvasDragState.targetId === section.worktree.id
                              ? canvasDragState.closestEdge
                              : null
                          }
                          projectId={projectId}
                        >
                          <WorktreeSetupCard
                            ref={el => {
                              cardRefs.current[currentIndex] = el
                            }}
                            worktree={section.worktree}
                            layout="list"
                            isSelected={selectedIndex === currentIndex}
                            onSelect={() =>
                              handleSelectedIndexChange(currentIndex)
                            }
                          />
                        </SortableCanvasWorktreeSection>
                      </Fragment>
                    )
                  }
                  return (
                    <Fragment key={section.worktree.id}>
                      {groupHeader}
                      <SortableCanvasWorktreeSection
                        section={section}
                        group={stateGroup}
                        disabled={isReorderDisabled}
                        isDragging={
                          canvasDragState.draggingId === section.worktree.id
                        }
                        closestEdge={
                          canvasDragState.targetId === section.worktree.id
                            ? canvasDragState.closestEdge
                            : null
                        }
                        projectId={projectId}
                      >
                        <div
                          ref={el => {
                            cardRefs.current[currentIndex] = el
                          }}
                        >
                          <CanvasWorktreeRow
                            worktree={section.worktree}
                            projectId={section.worktree.project_id}
                            defaultBranch={
                              (
                                projectsById.get(section.worktree.project_id) ??
                                project
                              ).default_branch
                            }
                            serverProject={
                              showServerBadges && !groupByServer
                                ? projectsById.get(section.worktree.project_id)
                                : undefined
                            }
                            openPRs={openPRs}
                            cards={section.cards}
                            deletedSessionActivityAt={
                              section.deletedSessionActivityAt
                            }
                            compact={isMobile}
                            isSelected={selectedIndex === currentIndex}
                            rowIndex={currentIndex}
                            onRowClick={
                              robotState
                                ? handleRobotRowClick
                                : handleSectionRowClick
                            }
                            statusText={
                              robotState &&
                              [
                                // The group header already says "Idle".
                                robotState.label !== 'Idle' && robotState.label,
                                issueSkipped && 'Skipped',
                              ]
                                .filter(Boolean)
                                .join(' · ')
                            }
                            statusState={robotState && rowState}
                            issueSkipped={issueSkipped}
                            onToggleIssueSkipped={
                              robotState ? toggleIssueSkipped : undefined
                            }
                            onSelect={handleSelectedIndexChange}
                            onDiffClick={setCanvasDiffRequest}
                            onSetLabels={
                              showWorktreeLabelContextMenu
                                ? openWorktreeLabelModal
                                : undefined
                            }
                            onNewWorktreeFromBranch={
                              showWorktreeLabelContextMenu
                                ? newWorktreeFromBranch
                                : undefined
                            }
                            onResolveConflicts={handleCanvasResolveConflicts}
                            disableTextSelection={disableWorktreeTextSelection}
                          />
                        </div>
                      </SortableCanvasWorktreeSection>
                    </Fragment>
                  )
                })
              })()}
            </div>
          )}
          {activeFilterTab === 'auto_fix' && (
            <MrRobotQueue
              key={project.id}
              project={project}
              searchQuery={searchQuery}
            />
          )}
        </div>
      </div>

      {/* Worktree Label Modal */}
      <LabelModal
        key={worktreeLabelTarget?.worktreeId ?? 'wt-label'}
        isOpen={worktreeLabelModalOpen}
        onClose={() => {
          setWorktreeLabelModalOpen(false)
          setWorktreeLabelTarget(null)
        }}
        sessionId={null}
        currentLabel={null}
        currentLabels={worktreeLabelTarget?.currentLabels ?? []}
        mode="multi"
        onApplyLabels={handleWorktreeLabelApply}
        onColorChange={handleLabelColorChange}
        onPinnedChange={handleLabelPinnedChange}
        onDeleteLabel={handleDeleteLabelRequest}
        extraLabels={allWorktreeLabels}
      />

      <AlertDialog
        open={!!labelDeleteTarget}
        onOpenChange={open => {
          if (!open) setLabelDeleteTarget(null)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete label?</AlertDialogTitle>
            <AlertDialogDescription>
              Deleting <strong>{labelDeleteTarget?.label.name}</strong> will
              remove it from the label list
              {labelDeleteTarget?.assignedCount
                ? ` and from ${labelDeleteTarget.assignedCount} worktree${
                    labelDeleteTarget.assignedCount === 1 ? '' : 's'
                  }`
                : ''}
              . This cannot be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={handleConfirmDeleteLabel}
            >
              Delete label
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Session Chat Modal */}
      {sessionModalMounted && (
        <Suspense fallback={null}>
          <SessionChatModal
            worktreeId={selectedWorktreeModal?.worktreeId ?? ''}
            worktreePath={selectedWorktreeModal?.worktreePath ?? ''}
            worktree={selectedModalWorktree}
            project={
              (selectedModalWorktree &&
                projectsById.get(selectedModalWorktree.project_id)) ??
              project
            }
            isOpen={sessionModalOpen}
            onClose={handleCloseSessionModal}
            onRequestCloseWorktree={handleRequestCloseModalWorktree}
          />
        </Suspense>
      )}

      {/* Git Diff Modal (CMD+G on canvas) */}
      <Suspense fallback={null}>
        <GitDiffModal
          diffRequest={canvasDiffRequest}
          onClose={() => setCanvasDiffRequest(null)}
          uncommittedStats={{
            added:
              canvasDiffGitStatus?.uncommitted_added ??
              canvasDiffWorktree?.cached_uncommitted_added ??
              0,
            removed:
              canvasDiffGitStatus?.uncommitted_removed ??
              canvasDiffWorktree?.cached_uncommitted_removed ??
              0,
          }}
          branchStats={{
            added:
              canvasDiffGitStatus?.branch_diff_added ??
              canvasDiffWorktree?.cached_branch_diff_added ??
              0,
            removed:
              canvasDiffGitStatus?.branch_diff_removed ??
              canvasDiffWorktree?.cached_branch_diff_removed ??
              0,
          }}
        />
      </Suspense>

      <CloseWorktreeDialog
        open={!!closeWorktreeTarget}
        onOpenChange={open => {
          if (!open) setCloseWorktreeTarget(null)
        }}
        onConfirm={handleConfirmCloseWorktree}
        branchName={closeWorktreeTarget?.branchName}
        worktree={visibleWorktrees.find(
          w => w.id === closeWorktreeTarget?.worktreeId
        )}
      />

      {/* Linked Projects modal (triggered from MagicModal on canvas) */}
      <Suspense fallback={null}>
        <LinkedProjectsModal
          open={linkedProjectsModalOpen}
          onOpenChange={handleLinkedProjectsModalChange}
          projectId={projectId}
        />
      </Suspense>
    </div>
  )
}

function EmptyDashboardTabs({
  projectId,
  projectPath,
}: {
  projectId: string
  projectPath: string | null
}) {
  const shortcut = formatShortcutDisplay(DEFAULT_KEYBINDINGS.new_worktree)
  const { data: jeanConfig } = useJeanConfig(projectPath, projectId)
  const { openProjectSettings } = useProjectsStore.getState()

  return (
    <div className="flex h-full items-center justify-center">
      <div className="flex flex-col items-center gap-3">
        <p className="text-sm text-muted-foreground">
          Your imagination is the only limit
        </p>
        <Button
          variant="outline"
          size="lg"
          className="gap-2"
          onClick={() =>
            window.dispatchEvent(new CustomEvent('create-new-worktree'))
          }
        >
          <Plus className="h-4 w-4" />
          Start Building
          <Kbd modHint className="ml-1">
            {shortcut}
          </Kbd>
        </Button>
        {!jeanConfig && (
          <button
            type="button"
            className="flex items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground transition-colors cursor-pointer"
            onClick={() => openProjectSettings(projectId, 'jean-json')}
          >
            <FileJson className="h-3 w-3" />
            Add a jean.json to automate setup &amp; dev server
          </button>
        )}
      </div>
    </div>
  )
}
