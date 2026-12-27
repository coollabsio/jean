import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import {
  ArrowUpDown,
  CircleDot,
  Code,
  EyeOff,
  GitBranch,
  GitBranchPlus,
  GitMerge,
  GitPullRequest,
  GitPullRequestArrow,
  ShieldAlert,
  Tag,
  Undo2,
} from '@/components/icons/reicon'
import { WorkingWaveform } from '@/components/ui/status-indicator'
import { GitStatusBadges } from '@/components/ui/git-status-badges'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@/components/ui/context-menu'
import {
  compactRowClass,
  ROW_ACTION_BUTTON,
  RowActions,
  RowAge,
} from '@/components/worktree/compact-list'
import { ServerTag } from '@/components/projects/ServerTag'
import { canCreateWorktreeFromBranch } from '@/components/projects/useNewWorktreeFromBranch'
import {
  getStackedBaseBranch,
  resolveStackedOnPr,
} from '@/components/chat/worktree-branch-badge'
import {
  type SessionCardData,
  isActionableWaitingStatus,
} from '@/components/chat/session-card-utils'
import { getPrStatusDisplay } from '@/components/chat/toolbar/toolbar-utils'
import { getSessionActivityTimestamp } from '@/components/projects/worktree-sort-utils'
import { prefetchWorktreeDefaultSession } from '@/services/chat'
import {
  useGitStatus,
  useIsGitSyncing,
  performGitSync,
} from '@/services/git-status'
import { usePrStatus } from '@/services/pr-status'
import { useHoverIntent } from '@/hooks/useHoverIntent'
import { pushNeedsRemotePicker, useRemotePicker } from '@/hooks/useRemotePicker'
import { getLabelTextColor } from '@/lib/label-colors'
import { getWorktreeLabels } from '@/lib/worktree-labels'
import {
  openWorktreePr,
  useGitHubItemPanelStore,
  type GitHubItemRef,
} from '@/store/github-item-panel-store'
import { cn } from '@/lib/utils'
import { isBaseSession, type Project, type Worktree } from '@/types/projects'
import type { LabelData } from '@/types/chat'
import type { DiffRequest } from '@/types/git-diff'
import type { CheckStatus, PrDisplayStatus } from '@/types/pr-status'
import {
  getCheckStatusDisplay,
  isStaleActivity,
  toMilliseconds,
} from './worktree-row-status'
import { getCanvasRowAttention, type CanvasRowState } from './canvas-row-state'
import { getCanvasDiffRequest } from './canvas-diff-request'

function useCanvasRowVisibility() {
  const elementRef = useRef<HTMLDivElement | null>(null)
  const [isVisible, setIsVisible] = useState(true)

  useEffect(() => {
    const element = elementRef.current
    if (!element || typeof IntersectionObserver === 'undefined') return

    const observer = new IntersectionObserver(
      ([entry]) => {
        const nextIsVisible = entry?.isIntersecting ?? true
        setIsVisible(previous =>
          previous === nextIsVisible ? previous : nextIsVisible
        )
      },
      // Keep nearby rows warm so keyboard navigation and short scrolls do not
      // churn their subscriptions at the viewport edge.
      { rootMargin: '600px 0px' }
    )

    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  return { elementRef, isVisible }
}

export function getSessionMetrics(cards: SessionCardData[]) {
  let waitingCount = 0
  let runningCount = 0
  let latestActivityAt = 0
  let latestCard: SessionCardData | null = null
  for (const card of cards) {
    if (isActionableWaitingStatus(card.status)) waitingCount++
    if (
      card.status === 'planning' ||
      card.status === 'vibing' ||
      card.status === 'yoloing'
    ) {
      runningCount++
    }
    const activityAt = getSessionActivityTimestamp(card.session)
    if (!latestCard || activityAt > latestActivityAt) {
      latestActivityAt = activityAt
      latestCard = card
    }
  }
  return { waitingCount, runningCount, latestActivityAt, latestCard }
}

const CHIP_CLASS =
  'inline-flex h-5 max-w-40 shrink-0 items-center gap-1 rounded-full border border-border bg-muted/40 px-2 text-2xs tabular-nums text-muted-foreground'

function Chip({
  title,
  onClick,
  children,
}: {
  title?: string
  /** Makes the chip a button that does not open the row */
  onClick?: () => void
  children: React.ReactNode
}) {
  if (onClick)
    return (
      <button
        type="button"
        title={title}
        className={cn(CHIP_CLASS, 'hover:bg-muted hover:text-foreground')}
        onClick={e => {
          e.stopPropagation()
          onClick()
        }}
        onKeyDown={e => e.stopPropagation()}
      >
        {children}
      </button>
    )
  return (
    <span title={title} className={CHIP_CLASS}>
      {children}
    </span>
  )
}

function openWorktreeGitHubItem(
  worktree: Worktree,
  item: Pick<GitHubItemRef, 'type' | 'number' | 'ghsaId'>
) {
  useGitHubItemPanelStore.getState().openItem(worktree.id, {
    projectPath: worktree.path,
    projectId: worktree.project_id,
    ...item,
  })
}

export const CanvasWorktreeRow = memo(function CanvasWorktreeRow({
  worktree,
  projectId,
  defaultBranch,
  serverProject,
  openPRs,
  cards,
  deletedSessionActivityAt = 0,
  compact = false,
  isSelected,
  rowIndex = 0,
  onRowClick,
  onSelect,
  onDiffClick,
  onSetLabels,
  onNewWorktreeFromBranch,
  onResolveConflicts,
  disableTextSelection = false,
  statusText,
  statusState,
  issueSkipped = false,
  onToggleIssueSkipped,
}: {
  worktree: Worktree
  projectId: string
  defaultBranch: string
  /** Shows a server badge for this project, when the list mixes servers */
  serverProject?: Project
  openPRs?: { number: number; headRefName: string }[]
  cards?: SessionCardData[]
  /** Latest activity of deleted sessions; keeps the row age after a delete */
  deletedSessionActivityAt?: number
  /** Mobile layout: taller rows, label dots, no branch or chips. */
  compact?: boolean
  isSelected?: boolean
  rowIndex?: number
  onRowClick?: (worktree: Worktree, rowIndex: number) => void
  /** Selects the row, so the right panel shows this worktree */
  onSelect?: (rowIndex: number) => void
  onDiffClick?: (request: DiffRequest) => void
  onSetLabels?: (worktree: Worktree) => void
  /** Creates a worktree stacked on this worktree's branch */
  onNewWorktreeFromBranch?: (worktree: Worktree) => void
  onResolveConflicts?: (worktree: Worktree) => void
  disableTextSelection?: boolean
  /** Replaces the branch, for example the Mr. Robot step */
  statusText?: string
  /** State of that step; it applies also while no session runs */
  statusState?: CanvasRowState
  issueSkipped?: boolean
  /** Shows a button that makes Mr. Robot skip or allow the issue */
  onToggleIssueSkipped?: (issueNumber: number, skipped: boolean) => void
}) {
  const { elementRef: rowVisibilityRef, isVisible } = useCanvasRowVisibility()
  // The right panel's GitHub tab follows the selected row
  const openGitHubItem = (
    item?: Pick<GitHubItemRef, 'type' | 'number' | 'ghsaId'>
  ) => {
    onSelect?.(rowIndex)
    if (item) openWorktreeGitHubItem(worktree, item)
    else openWorktreePr(worktree)
  }
  const stackedBaseBranch = getStackedBaseBranch(
    worktree.base_branch,
    worktree.branch,
    defaultBranch,
    worktree.base_remote
  )
  const stackedOnPR = resolveStackedOnPr(
    stackedBaseBranch,
    openPRs,
    defaultBranch
  )
  const isBase = isBaseSession(worktree)
  const rowTitle = isBase ? 'Base Session' : worktree.name
  const { data: gitStatus } = useGitStatus(isVisible ? worktree.id : null)
  const isGitSyncing = useIsGitSyncing(worktree.id)

  const behindCount =
    gitStatus?.behind_count ?? worktree.cached_behind_count ?? 0
  const unpushedCount =
    gitStatus?.unpushed_count ?? worktree.cached_unpushed_count ?? 0

  // Diff stats: only uncommitted changes (committed branch diff is hidden)
  const diffAdded =
    gitStatus?.uncommitted_added ?? worktree.cached_uncommitted_added ?? 0
  const diffRemoved =
    gitStatus?.uncommitted_removed ?? worktree.cached_uncommitted_removed ?? 0

  const pickRemoteOrRun = useRemotePicker(worktree.path, {
    worktreeId: worktree.id,
  })

  const runGitSync = useCallback(() => {
    const runSync = async (remote?: string) => {
      await performGitSync({
        needsPull: behindCount > 0,
        needsPush: unpushedCount > 0,
        pull: {
          worktreeId: worktree.id,
          worktreePath: worktree.path,
          baseBranch: worktree.base_branch ?? defaultBranch,
          projectId,
          remote: worktree.base_remote,
          onMergeConflict: () => onResolveConflicts?.(worktree),
        },
        prNumber: worktree.pr_number,
        pushRemote: remote,
      })
    }

    if (unpushedCount > 0 && pushNeedsRemotePicker(worktree.pr_number)) {
      pickRemoteOrRun(runSync)
    } else {
      void runSync()
    }
  }, [
    behindCount,
    unpushedCount,
    worktree,
    defaultBranch,
    projectId,
    onResolveConflicts,
    pickRemoteOrRun,
  ])

  const handleSync = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()
      runGitSync()
    },
    [runGitSync]
  )

  const handleRowClick = useCallback(() => {
    onRowClick?.(worktree, rowIndex)
  }, [onRowClick, worktree, rowIndex])
  const queryClient = useQueryClient()
  const rowHover = useHoverIntent(() => {
    void prefetchWorktreeDefaultSession(queryClient, worktree.id, worktree.path)
  })

  const handleSetLabels = useCallback(() => {
    onSetLabels?.(worktree)
  }, [onSetLabels, worktree])

  const openDiff = useCallback(() => {
    onDiffClick?.(getCanvasDiffRequest(worktree, defaultBranch, 'uncommitted'))
  }, [onDiffClick, worktree, defaultBranch])

  const handleDiffClick = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()
      openDiff()
    },
    [openDiff]
  )

  const sessionMetrics = useMemo(
    () => (cards && cards.length > 0 ? getSessionMetrics(cards) : null),
    [cards]
  )

  const uniqueSessionLabels = useMemo(() => {
    if (!cards) return []
    const seen = new Set<string>()
    const result: LabelData[] = []
    for (const card of cards) {
      if (card.label && !seen.has(card.label.name)) {
        seen.add(card.label.name)
        result.push(card.label)
      }
    }
    return result
  }, [cards])

  const latestActivityAt = Math.max(
    sessionMetrics?.latestActivityAt ?? 0,
    deletedSessionActivityAt
  )
  const lastActivityDate =
    latestActivityAt > 0
      ? new Date(toMilliseconds(latestActivityAt)).toISOString()
      : null
  const displayBranch = gitStatus?.current_branch ?? worktree.branch
  const branchText = [
    displayBranch &&
    displayBranch !== rowTitle &&
    displayBranch !== defaultBranch &&
    !isBase
      ? displayBranch
      : null,
    stackedBaseBranch
      ? `→ ${stackedBaseBranch}${stackedOnPR ? ` #${stackedOnPR.number}` : ''}`
      : null,
  ]
    .filter(Boolean)
    .join(' ')
  const labels = [...getWorktreeLabels(worktree), ...uniqueSessionLabels].sort(
    (a, b) => a.name.localeCompare(b.name)
  )
  const waitingCount =
    sessionMetrics?.waitingCount || (statusState === 'waiting' ? 1 : 0)
  const runningCount =
    sessionMetrics?.runningCount || (statusState === 'running' ? 1 : 0)
  const isStale =
    !isBase &&
    runningCount === 0 &&
    waitingCount === 0 &&
    isStaleActivity([
      sessionMetrics?.latestActivityAt,
      worktree.last_opened_at,
      worktree.created_at,
    ])

  const { data: prStatus } = usePrStatus(
    isVisible && worktree.pr_number ? worktree.id : null
  )
  const prDisplayStatus =
    prStatus?.display_status ??
    (worktree.cached_pr_status as PrDisplayStatus | undefined)
  const prCheckStatus =
    prStatus?.check_status ??
    (worktree.cached_check_status as CheckStatus | undefined)
  const prDisplay = prDisplayStatus ? getPrStatusDisplay(prDisplayStatus) : null
  const prChecks = prCheckStatus ? getCheckStatusDisplay(prCheckStatus) : null
  const hasConflicts =
    !!worktree.pr_number &&
    getCanvasRowAttention({ mergeable: prStatus?.mergeable }) === 'conflicts'
  const prSummary = [
    `PR #${worktree.pr_number}`,
    prDisplay?.label,
    prChecks?.label,
    hasConflicts ? 'Conflicts' : null,
  ]
    .filter(Boolean)
    .join(' · ')
  const PrIcon = prDisplayStatus === 'merged' ? GitMerge : GitPullRequest

  const row = (
    <div
      ref={rowVisibilityRef}
      className={cn(
        compactRowClass(!!isSelected, false, false),
        compact ? 'h-11' : 'md:h-9',
        'focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/50',
        !onRowClick && 'cursor-default',
        isStale &&
          !isSelected &&
          'opacity-55 hover:opacity-100 focus-within:opacity-100',
        disableTextSelection && 'select-none'
      )}
      style={disableTextSelection ? { WebkitTouchCallout: 'none' } : undefined}
      onClick={onRowClick ? handleRowClick : undefined}
      onPointerEnter={onRowClick ? () => rowHover.start(undefined) : undefined}
      onPointerLeave={onRowClick ? rowHover.cancel : undefined}
      onKeyDown={e => {
        if (!onRowClick) return
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault()
          handleRowClick()
        }
      }}
      role={onRowClick ? 'button' : undefined}
      tabIndex={onRowClick ? 0 : undefined}
      aria-label={onRowClick ? `Open ${rowTitle}` : undefined}
    >
      <span className="flex size-3.5 shrink-0 items-center justify-center">
        {waitingCount > 0 ? (
          <span
            role="img"
            aria-label={`${waitingCount} waiting`}
            className="size-2 rounded-full bg-warning"
          />
        ) : runningCount > 0 ? (
          <WorkingWaveform label={`${runningCount} running`} />
        ) : (
          <GitBranch className="size-3.5 text-muted-foreground" />
        )}
      </span>
      <span
        className={cn(
          'min-w-0 truncate',
          waitingCount > 0 || runningCount > 0 ? 'font-medium' : 'font-normal'
        )}
      >
        {rowTitle}
      </span>
      {statusText && (
        <span
          title={statusText}
          className={cn(
            'min-w-0 truncate text-xs',
            statusState === 'waiting' ? 'text-warning' : 'text-muted-foreground'
          )}
        >
          {statusText}
        </span>
      )}
      {!compact && branchText && !statusText && (
        <span
          title={branchText}
          className="hidden min-w-0 max-w-52 truncate text-xs text-muted-foreground/70 md:inline"
        >
          {branchText}
        </span>
      )}
      {labels.length > 0 &&
        (compact ? (
          <span
            className="flex shrink-0 items-center gap-1"
            role="img"
            aria-label={`Labels: ${labels.map(l => l.name).join(', ')}`}
          >
            {labels.map(label => (
              <span
                key={label.name}
                className="size-2 rounded-full"
                style={{ backgroundColor: label.color }}
              />
            ))}
          </span>
        ) : (
          <span className="hidden shrink-0 items-center gap-1 sm:flex">
            {labels.slice(0, 3).map(label => (
              <span
                key={label.name}
                className="rounded-full px-1.5 text-2xs font-medium leading-4"
                style={{
                  backgroundColor: label.color,
                  color: getLabelTextColor(label.color),
                }}
              >
                {label.name}
              </span>
            ))}
            {labels.length > 3 && (
              <span
                title={labels
                  .slice(3)
                  .map(l => l.name)
                  .join(', ')}
                className="rounded-full bg-muted px-1.5 text-2xs font-medium leading-4 text-muted-foreground"
              >
                +{labels.length - 3}
              </span>
            )}
          </span>
        ))}
      <span className="flex-1" />
      {onToggleIssueSkipped && worktree.issue_number && (
        <RowActions shown={issueSkipped}>
          <button
            type="button"
            title={issueSkipped ? 'Allow issue' : 'Skip issue'}
            aria-label={issueSkipped ? 'Allow issue' : 'Skip issue'}
            className={ROW_ACTION_BUTTON}
            onKeyDown={e => e.stopPropagation()}
            onClick={() =>
              onToggleIssueSkipped(worktree.issue_number ?? 0, !issueSkipped)
            }
          >
            {issueSkipped ? (
              <Undo2 className="size-3.5" />
            ) : (
              <EyeOff className="size-3.5" />
            )}
          </button>
        </RowActions>
      )}
      {/* With several servers listed, each row names its server. */}
      {serverProject && (
        // Fixed width so the badges line up; long names truncate.
        <span
          className={cn(
            CHIP_CLASS,
            'justify-center text-foreground/80',
            compact ? 'w-20' : 'w-24'
          )}
        >
          <ServerTag
            project={serverProject}
            className="min-w-0 shrink text-inherit"
          />
        </span>
      )}
      {compact ? (
        (diffAdded > 0 || diffRemoved > 0) && (
          <span className="shrink-0 text-xs tabular-nums">
            <span className="text-success">+{diffAdded}</span>{' '}
            <span className="text-destructive">-{diffRemoved}</span>
          </span>
        )
      ) : (
        <>
          {worktree.pr_number ? (
            <Chip title={prSummary} onClick={() => openGitHubItem()}>
              <PrIcon
                className={cn(
                  'size-3 shrink-0',
                  hasConflicts ? 'text-destructive' : prChecks?.className
                )}
              />
              #{worktree.pr_number}
            </Chip>
          ) : (
            worktree.issue_number && (
              <Chip
                title={`Issue #${worktree.issue_number}`}
                onClick={() =>
                  openGitHubItem({
                    type: 'issue',
                    number: worktree.issue_number ?? 0,
                  })
                }
              >
                <CircleDot className="size-3 shrink-0 text-success" />#
                {worktree.issue_number}
              </Chip>
            )
          )}
          {worktree.security_alert_number && (
            <Chip
              title={`Security alert #${worktree.security_alert_number}`}
              onClick={() =>
                openGitHubItem({
                  type: 'security',
                  number: worktree.security_alert_number ?? 0,
                })
              }
            >
              <ShieldAlert className="size-3 shrink-0 text-warning" />#
              {worktree.security_alert_number}
            </Chip>
          )}
          {worktree.advisory_ghsa_id && (
            <Chip
              title={worktree.advisory_ghsa_id}
              onClick={() =>
                openGitHubItem({
                  type: 'advisory',
                  number: 0,
                  ghsaId: worktree.advisory_ghsa_id,
                })
              }
            >
              <ShieldAlert className="size-3 shrink-0 text-warning" />
              <span className="truncate">{worktree.advisory_ghsa_id}</span>
            </Chip>
          )}
          {/* react-doctor-disable-next-line react-doctor/no-static-element-interactions -- keeps diff/sync clicks from opening the row */}
          <span
            data-row-slot="git"
            className="flex min-w-28 shrink-0 justify-end text-xs"
            onClick={e => e.stopPropagation()}
          >
            <GitStatusBadges
              behindCount={behindCount}
              unpushedCount={unpushedCount}
              diffAdded={diffAdded}
              diffRemoved={diffRemoved}
              isSyncing={isGitSyncing}
              onSync={handleSync}
              onDiffClick={handleDiffClick}
            />
          </span>
        </>
      )}
      <span data-row-slot="age" className="flex w-8 shrink-0 justify-end">
        {lastActivityDate && <RowAge date={lastActivityDate} />}
      </span>
    </div>
  )

  // Compact rows move PR, diff and sync details into the long-press menu.
  const showPrDetails = compact && !!worktree.pr_number
  const showDiffDetails =
    compact && !!onDiffClick && (diffAdded > 0 || diffRemoved > 0)
  const showSyncDetails = compact && (behindCount > 0 || unpushedCount > 0)
  const hasCompactDetails = showPrDetails || showDiffDetails || showSyncDetails

  const showNewWorktreeFromBranch =
    !!onNewWorktreeFromBranch && canCreateWorktreeFromBranch(worktree)

  if (!onSetLabels && !hasCompactDetails && !showNewWorktreeFromBranch)
    return row

  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>{row}</ContextMenuTrigger>
      <ContextMenuContent className={hasCompactDetails ? 'w-60' : 'w-44'}>
        {showPrDetails && (
          <ContextMenuItem
            disabled={!worktree.pr_url}
            onSelect={() => openGitHubItem()}
          >
            <GitPullRequestArrow className="mr-2 h-4 w-4" />
            <span className="truncate">{prSummary}</span>
          </ContextMenuItem>
        )}
        {showDiffDetails && (
          <ContextMenuItem onSelect={openDiff}>
            <Code className="mr-2 h-4 w-4" />
            View changes
            <span className="ml-auto pl-2 text-xs tabular-nums">
              <span className="text-success">+{diffAdded}</span>{' '}
              <span className="text-destructive">-{diffRemoved}</span>
            </span>
          </ContextMenuItem>
        )}
        {showSyncDetails && (
          <ContextMenuItem onSelect={runGitSync}>
            <ArrowUpDown className="mr-2 h-4 w-4" />
            Sync
            <span className="ml-auto pl-2 text-xs tabular-nums text-muted-foreground">
              {behindCount > 0 && `↓${behindCount}`}
              {behindCount > 0 && unpushedCount > 0 && ' '}
              {unpushedCount > 0 && `↑${unpushedCount}`}
            </span>
          </ContextMenuItem>
        )}
        {(onSetLabels || showNewWorktreeFromBranch) && hasCompactDetails && (
          <ContextMenuSeparator />
        )}
        {showNewWorktreeFromBranch && (
          <ContextMenuItem onSelect={() => onNewWorktreeFromBranch(worktree)}>
            <GitBranchPlus className="mr-2 h-4 w-4" />
            New worktree from branch
          </ContextMenuItem>
        )}
        {onSetLabels && (
          <ContextMenuItem onSelect={handleSetLabels}>
            <Tag className="mr-2 h-4 w-4" />
            Set labels
          </ContextMenuItem>
        )}
      </ContextMenuContent>
    </ContextMenu>
  )
})
