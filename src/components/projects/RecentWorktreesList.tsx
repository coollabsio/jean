import {
  useCallback,
  useEffect,
  useEffectEvent,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import {
  keepPreviousData,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  AlertTriangle,
  BellDot,
  ChevronRight,
  Plus,
  Server,
} from '@/components/icons/reicon'
import { useIsMobile } from '@/hooks/use-mobile'
import {
  isModOnlyHeld,
  useModifierHintsVisible,
} from '@/hooks/useModifierHintsVisible'
import { Kbd } from '@/components/ui/kbd'
import { WorkingWaveform } from '@/components/ui/status-indicator'
import { cn } from '@/lib/utils'
import { isNativeApp } from '@/lib/environment'
import { formatShortcutDisplay } from '@/types/keybindings'
import {
  SNOOZE_AFTER_SECONDS,
  formatRecentActivity,
  isSnoozedSession,
} from './recent-activity'
import {
  decideSessionClose,
  finishedSubSessionIds,
  leadIdsOf,
  mergeSessionIntoWorktreeSessions,
  nestUnderLeads,
} from '@/components/chat/session-lifecycle'
import { isGeneratingSessionName, useChatStore } from '@/store/chat-store'
import { useProjectsStore } from '@/store/projects-store'
import { useUIStore } from '@/store/ui-store'
import {
  chatQueryKeys,
  prefetchSession,
  useCloseSession,
  useCloseSessions,
  useRenameSession,
} from '@/services/chat'
import { useHoverIntent } from '@/hooks/useHoverIntent'
import { fetchRecentWorktrees, useDeleteWorktree } from '@/services/projects'
import { invoke } from '@/lib/transport'
import { SwipeActionRow } from '@/components/ui/swipe-action-row'
import { CloseWorktreeDialog } from '@/components/chat/CloseWorktreeDialog'
import { useRecentSessionPins } from '@/services/recent-session-pins'
import { LabelModal } from '@/components/chat/LabelModal'
import { RecentSessionOptionsMenu } from './RecentSessionOptionsMenu'
import type { WorktreeSessions } from '@/types/chat'
import {
  isBaseSession,
  type Project,
  type RecentWorktreeItem,
} from '@/types/projects'
import { isUnreadSession } from '@/components/unread/unread-utils'
import { ProjectAvatar } from './ProjectAvatar'
import { ServerTag, serverTagName } from './ServerTag'
import { spansMultipleServers } from './server-filter'
import {
  getRecentSessionStatus,
  type RecentSessionStatus,
} from './recent-session-status'

const INITIAL_RECENT_LIMIT = 10
const RECENT_PAGE_SIZE = 25

interface RecentWorktreesListProps {
  projects: Project[]
  /** The Projects section, between the Inbox sections and the Snoozed shelf. */
  children?: ReactNode
}

export function getAdjacentRecentRow(
  rows: RecentWorktreeItem[],
  selectedSessionId: string | null,
  direction: 1 | -1
): RecentWorktreeItem | undefined {
  if (rows.length === 0) return undefined

  const current = rows.findIndex(row => row.session.id === selectedSessionId)
  const nextIndex =
    current < 0
      ? direction > 0
        ? 0
        : rows.length - 1
      : Math.min(rows.length - 1, Math.max(0, current + direction))
  return rows[nextIndex]
}

const MAX_RECENT_SHORTCUTS = 9
const EMPTY_RECENT_ROWS: RecentWorktreeItem[] = []

export interface InboxRowStatus {
  tone: RecentSessionStatus['tone']
  hasPendingPlan: boolean
  isUnread: boolean
}

export type InboxBucket =
  | 'pinned'
  | 'needsYou'
  | 'working'
  | 'recent'
  | 'snoozed'

/** A hand snooze lasts until the session has new activity. */
export function isSnoozedByHand(
  row: RecentWorktreeItem,
  snoozedAt: Readonly<Record<string, number>>
): boolean {
  const at = snoozedAt[row.session.id]
  return at !== undefined && at >= row.lastActivityAt
}

function inboxBucketOf(
  row: RecentWorktreeItem,
  pinned: ReadonlySet<string>,
  status: InboxRowStatus,
  hasWorkingSubSession: boolean,
  now: number,
  snoozedAt: Readonly<Record<string, number>>
): InboxBucket {
  const isWorking = status.tone === 'working' || hasWorkingSubSession
  if (pinned.has(row.session.id)) return 'pinned'
  if (!isWorking && isSnoozedByHand(row, snoozedAt)) return 'snoozed'
  if (
    status.tone === 'waiting' ||
    status.tone === 'failed' ||
    status.hasPendingPlan ||
    status.isUnread
  )
    return 'needsYou'
  if (isWorking) return 'working'
  if (isSnoozedSession(row.lastActivityAt, now)) return 'snoozed'
  return 'recent'
}

/**
 * Split rows into the Inbox sections. Each row lands in the first bucket it
 * matches. A lead counts as working while a sub-session below it works.
 * Inside a bucket a sub-session follows its lead when both are there;
 * `depthById` holds the indent of each nested row.
 */
export function groupInboxRows(
  rows: RecentWorktreeItem[],
  pinned: ReadonlySet<string>,
  statusOf: (row: RecentWorktreeItem) => InboxRowStatus,
  now = Date.now(),
  snoozedAt: Readonly<Record<string, number>> = {}
): Record<InboxBucket, RecentWorktreeItem[]> & {
  depthById: Map<string, number>
} {
  const buckets: Record<InboxBucket, RecentWorktreeItem[]> = {
    pinned: [],
    needsYou: [],
    working: [],
    recent: [],
    snoozed: [],
  }
  const entries = rows.map(row => ({ row, status: statusOf(row) }))
  const workingLeadIds = new Set(
    entries.flatMap(({ row, status }) =>
      status.tone === 'working'
        ? leadIdsOf(row.session.id, rows, item => item.session)
        : []
    )
  )
  for (const { row, status } of entries) {
    const bucket = inboxBucketOf(
      row,
      pinned,
      status,
      workingLeadIds.has(row.session.id),
      now,
      snoozedAt
    )
    buckets[bucket].push(row)
  }
  const depthById = new Map<string, number>()
  const nest = (part: RecentWorktreeItem[]) =>
    nestUnderLeads(part, row => row.session).map(({ item, depth }) => {
      if (depth > 0) depthById.set(item.session.id, depth)
      return item
    })
  return {
    pinned: nest(buckets.pinned),
    needsYou: nest(buckets.needsYou),
    working: nest(buckets.working),
    recent: nest(buckets.recent),
    snoozed: nest(buckets.snoozed),
    depthById,
  }
}

export function RecentWorktreesList({
  projects,
  children,
}: RecentWorktreesListProps) {
  const isMobile = useIsMobile()
  const queryClient = useQueryClient()
  const selectProject = useProjectsStore(state => state.selectProject)
  const selectWorktree = useProjectsStore(state => state.selectWorktree)
  const selectedWorktreeId = useProjectsStore(state => state.selectedWorktreeId)
  const selectedSessionId = useChatStore(state =>
    selectedWorktreeId
      ? (state.activeSessionIds[selectedWorktreeId] ?? null)
      : null
  )
  const sendingSessionIds = useChatStore(state => state.sendingSessionIds)
  const waitingForInputSessionIds = useChatStore(
    state => state.waitingForInputSessionIds
  )
  const namingSessionIds = useChatStore(state => state.namingSessionIds)
  const pinnedSessionIds = useRecentSessionPins(projects)
  const snoozedAt = useProjectsStore(state => state.snoozedRecentSessions)
  const isCompact = useProjectsStore(
    state => state.sidebarDensity === 'compact'
  )
  const {
    showPinned,
    showNeedsYou,
    showRecent,
    showWorking,
    showSnoozed,
    showStatusText,
  } = useProjectsStore(state => state.recentViewOptions)
  const [limit, setLimit] = useState(INITIAL_RECENT_LIMIT)
  // Snoozed starts collapsed
  const snoozedExpanded = useProjectsStore(
    state => state.sidebarSectionCollapsed.snoozed === false
  )
  const shortcutsEnabled = isNativeApp() && !isMobile
  const showShortcutHints = useModifierHintsVisible(
    isModOnlyHeld,
    shortcutsEnabled
  )
  const rowRefs = useRef(new Map<string, HTMLButtonElement>())
  const projectKey = useMemo(
    () =>
      projects
        .map(project => project.id)
        .sort()
        .join('\0'),
    [projects]
  )

  // Reset paging when the project set changes (adjusted during render so the
  // stale limit never reaches the query)
  const [prevProjectKey, setPrevProjectKey] = useState(projectKey)
  if (prevProjectKey !== projectKey) {
    setPrevProjectKey(projectKey)
    setLimit(INITIAL_RECENT_LIMIT)
  }

  const query = useQuery({
    // Selection only changes the highlighted row. Keep it out of the query so
    // switching sessions cannot swap between cached list variants with
    // different ordering.
    queryKey: ['recent-worktrees', projectKey, limit, pinnedSessionIds],
    // Every non-snoozed session loads at once; only snoozed ones page.
    queryFn: () =>
      fetchRecentWorktrees(
        projects,
        limit,
        pinnedSessionIds,
        Math.floor(Date.now() / 1000) - SNOOZE_AFTER_SECONDS
      ),
    enabled: projects.length > 0,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
  })
  const rows = query.data?.items ?? EMPTY_RECENT_ROWS
  const pageSize = query.data?.pageSize ?? limit
  const pinned = useMemo(() => new Set(pinnedSessionIds), [pinnedSessionIds])
  const groupedRows = useMemo(
    () =>
      groupInboxRows(
        rows,
        pinned,
        row => ({
          tone: getRecentSessionStatus(row.session, {
            sending: sendingSessionIds[row.session.id] ?? false,
            waiting: waitingForInputSessionIds[row.session.id] ?? false,
          }).tone,
          hasPendingPlan: !!row.session.pending_plan_message_id,
          isUnread: isUnreadSession(row.session),
        }),
        undefined,
        snoozedAt
      ),
    [pinned, rows, sendingSessionIds, snoozedAt, waitingForInputSessionIds]
  )
  // Hidden sections lose their rows here, so shortcuts skip them too.
  const inbox = useMemo(
    () => ({
      ...groupedRows,
      pinned: showPinned ? groupedRows.pinned : EMPTY_RECENT_ROWS,
      needsYou: showNeedsYou ? groupedRows.needsYou : EMPTY_RECENT_ROWS,
      recent: showRecent ? groupedRows.recent : EMPTY_RECENT_ROWS,
      working: showWorking ? groupedRows.working : EMPTY_RECENT_ROWS,
    }),
    [groupedRows, showPinned, showNeedsYou, showRecent, showWorking]
  )
  const { depthById } = inbox
  const snoozedRows = inbox.snoozed
  const visibleSnoozedRows =
    showSnoozed && snoozedExpanded ? snoozedRows : EMPTY_RECENT_ROWS
  // Visual order, used by Cmd+Arrow navigation and Cmd+1-9 shortcuts.
  const displayedRows = useMemo(
    () => [
      ...inbox.pinned,
      ...inbox.needsYou,
      ...inbox.recent,
      ...inbox.working,
      ...visibleSnoozedRows,
    ],
    [inbox, visibleSnoozedRows]
  )
  const hasKeyboardRows = displayedRows.length > 0
  useEffect(() => {
    useProjectsStore.getState().setInboxHasRows(hasKeyboardRows)
  }, [hasKeyboardRows])
  useEffect(() => () => useProjectsStore.getState().setInboxHasRows(false), [])
  const projectsById = useMemo(
    () => new Map(projects.map(project => [project.id, project])),
    [projects]
  )
  // Tag rows with their server only when the list mixes servers.
  const showServer = useMemo(() => spansMultipleServers(projects), [projects])
  const handleOpen = useCallback(
    (row: RecentWorktreeItem) => {
      const worktreeId = row.worktree.id
      const sessionId = row.session.id
      for (const queryKey of [
        chatQueryKeys.sessions(worktreeId),
        [...chatQueryKeys.sessions(worktreeId), 'with-counts'],
      ]) {
        queryClient.setQueryData<WorktreeSessions | undefined>(
          queryKey,
          current =>
            mergeSessionIntoWorktreeSessions(current, worktreeId, row.session)
        )
      }
      void queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })

      selectProject(row.projectId)
      selectWorktree(worktreeId)
      const chat = useChatStore.getState()
      chat.registerWorktreePath(worktreeId, row.worktree.path)
      chat.clearActiveWorktree()
      chat.setActiveSession(worktreeId, sessionId)
      chat.setLastOpenedForProject(row.projectId, worktreeId, sessionId)
      // The project canvas remounts when the repo changes. A timed window
      // event is lost during that remount, so queue the open until the new
      // canvas is ready. Also dispatch now for a canvas that is already open.
      useUIStore
        .getState()
        .markWorktreeForAutoOpenSession(worktreeId, sessionId)
      window.dispatchEvent(
        new CustomEvent('open-session-modal', {
          detail: {
            sessionId,
            worktreeId,
            worktreePath: row.worktree.path,
          },
        })
      )
      const ui = useUIStore.getState()
      if (isMobile) ui.setLeftSidebarVisible(false)
    },
    [isMobile, queryClient, selectProject, selectWorktree]
  )
  const rowHover = useHoverIntent((row: RecentWorktreeItem) => {
    void prefetchSession(
      queryClient,
      row.session.id,
      row.worktree.id,
      row.worktree.path
    )
  })

  // Mobile swipe close follows the CMD+W session row rules
  const { mutate: closeSession } = useCloseSession()
  const closeSessions = useCloseSessions()
  const deleteWorktree = useDeleteWorktree()
  const [closeTarget, setCloseTarget] = useState<{
    row: RecentWorktreeItem
    mode: 'session' | 'worktree'
    finishedSubSessionIds: string[]
  } | null>(null)
  const refreshRecent = useCallback(
    () =>
      void queryClient.invalidateQueries({ queryKey: ['recent-worktrees'] }),
    [queryClient]
  )
  const closeRow = useCallback(
    (
      row: RecentWorktreeItem,
      mode: 'session' | 'worktree',
      subSessionIds: string[] = []
    ) => {
      if (mode === 'session' && subSessionIds.length > 0) {
        void closeSessions(
          row.worktree.id,
          row.worktree.path,
          row.session.id,
          subSessionIds
        ).then(refreshRecent)
        return
      }
      if (mode === 'session') {
        closeSession(
          {
            worktreeId: row.worktree.id,
            worktreePath: row.worktree.path,
            sessionId: row.session.id,
          },
          { onSuccess: refreshRecent }
        )
        return
      }
      // The base session is permanent: it never closes.
      if (isBaseSession(row.worktree)) return
      deleteWorktree.mutate(
        { worktreeId: row.worktree.id, projectId: row.projectId },
        { onSuccess: refreshRecent }
      )
    },
    [closeSession, closeSessions, deleteWorktree, refreshRecent]
  )
  const requestCloseRow = useCallback(
    async (row: RecentWorktreeItem) => {
      const { sessions } = await invoke<WorktreeSessions>('get_sessions', {
        worktreeId: row.worktree.id,
        worktreePath: row.worktree.path,
        includeMessageCounts: false,
      })
      const chat = useChatStore.getState()
      const subSessionIds = finishedSubSessionIds(
        row.session.id,
        sessions,
        session => session,
        session => {
          const tone = getRecentSessionStatus(session, {
            sending: chat.sendingSessionIds[session.id] ?? false,
            waiting: chat.waitingForInputSessionIds[session.id] ?? false,
          }).tone
          return (
            tone !== 'working' &&
            tone !== 'waiting' &&
            !session.scheduled_wakeup
          )
        }
      )
      const decision = decideSessionClose({
        target: row.session,
        sessions,
        inputDrafts: chat.inputDrafts,
        onLastSession: 'confirm-worktree',
        keepWorktree: isBaseSession(row.worktree),
        finishedSubSessionCount: subSessionIds.length,
      })
      if (decision === 'noop') return
      if (decision === 'close-session') closeRow(row, 'session')
      else
        setCloseTarget({
          row,
          mode: decision === 'confirm-session' ? 'session' : 'worktree',
          finishedSubSessionIds: subSessionIds,
        })
    },
    [closeRow]
  )

  const renameSession = useRenameSession()
  const [renaming, setRenaming] = useState<{
    sessionId: string
    value: string
  } | null>(null)
  const submitRename = (row: RecentWorktreeItem) => {
    const newName = renaming?.value.trim()
    setRenaming(null)
    if (!newName || newName === row.session.name) return
    renameSession.mutate(
      {
        worktreeId: row.worktree.id,
        worktreePath: row.worktree.path,
        sessionId: row.session.id,
        newName,
      },
      { onSuccess: refreshRecent }
    )
  }
  const [labelSessionId, setLabelSessionId] = useState<string | null>(null)
  const currentLabel = useChatStore(state =>
    labelSessionId ? (state.sessionLabels[labelSessionId] ?? null) : null
  )

  // next/previous_recent_session are matched in useMainWindowEventListeners,
  // which dispatches this event only while the Inbox shows rows.
  // Effect Event: reads the latest rows/selection without re-subscribing the
  // window listener every time the list or session status changes.
  const onOpenAdjacent = useEffectEvent((event: Event) => {
    const direction = (event as CustomEvent<{ direction: 1 | -1 }>).detail
      ?.direction
    if (!direction) return
    const row = getAdjacentRecentRow(
      displayedRows,
      selectedSessionId,
      direction
    )
    if (!row) return
    handleOpen(row)
    const element = rowRefs.current.get(row.session.id)
    element?.focus({ preventScroll: true })
    element?.closest('li')?.scrollIntoView({ block: 'nearest' })
  })

  useEffect(() => {
    const listener = (event: Event) => onOpenAdjacent(event)
    window.addEventListener('open-adjacent-recent-session', listener)
    return () =>
      window.removeEventListener('open-adjacent-recent-session', listener)
  }, [])

  // Cmd/Ctrl+1-9 is matched in useMainWindowEventListeners, which dispatches
  // this event only while the Inbox shows rows.
  const onOpenByIndex = useEffectEvent((event: Event) => {
    const index = (event as CustomEvent<{ index: number }>).detail?.index
    const row = index === undefined ? undefined : displayedRows[index]
    if (!row) return
    handleOpen(row)
    rowRefs.current
      .get(row.session.id)
      ?.closest('li')
      ?.scrollIntoView({ block: 'nearest' })
  })

  useEffect(() => {
    const listener = (event: Event) => onOpenByIndex(event)
    window.addEventListener('open-recent-session-by-index', listener)
    return () =>
      window.removeEventListener('open-recent-session-by-index', listener)
  }, [])

  const failedCount =
    (query.data?.failedServerIds.length ?? 0) +
    (query.data?.failedWorktreeIds.length ?? 0)
  const hiddenCount = Math.max(0, (query.data?.total ?? rows.length) - pageSize)
  // The page can be larger than the limit, so grow from the loaded size.
  const loadMore = () => setLimit(pageSize + RECENT_PAGE_SIZE)
  // Unloaded rows are all snoozed: the page holds every active session.
  const snoozedCount = showSnoozed ? snoozedRows.length + hiddenCount : 0
  // Older snoozed pages load only while the Snoozed shelf is open.
  const showLoadMore = showSnoozed && snoozedExpanded && hiddenCount > 0
  const renderRow = (row: RecentWorktreeItem, index: number) => {
    const depth = depthById.get(row.session.id) ?? 0
    const isCurrent = row.session.id === selectedSessionId
    const activity = formatRecentActivity(row.lastActivityAt)
    const activityLabel =
      activity === 'now' ? 'active now' : `active ${activity} ago`
    const status = getRecentSessionStatus(row.session, {
      sending: sendingSessionIds[row.session.id] ?? false,
      waiting: waitingForInputSessionIds[row.session.id] ?? false,
    })
    const statusClassName =
      status.tone === 'waiting'
        ? 'text-warning'
        : status.tone === 'failed'
          ? 'text-destructive'
          : 'text-muted-foreground'
    const isWorking = status.tone === 'working'
    const isUnread = isUnreadSession(row.session)
    const isPinned = pinned.has(row.session.id)
    const project = projectsById.get(row.projectId)
    const isServer = !!project?.server
    const title = isGeneratingSessionName(namingSessionIds, row.session)
      ? 'Generating…'
      : row.session.name
    const activityHint =
      showShortcutHints && index < MAX_RECENT_SHORTCUTS ? (
        <Kbd>{formatShortcutDisplay(`mod+${index + 1}`)}</Kbd>
      ) : (
        <time dateTime={new Date(row.lastActivityAt * 1000).toISOString()}>
          {activity}
        </time>
      )
    // Desktop swaps the status cluster for the options trigger while the
    // row is hovered, keyboard-focused, or its menu is open. Touch has no
    // hover, so mobile shows both.
    const statusClusterClassName = isMobile
      ? ''
      : 'group-hover:hidden group-has-[:focus-visible]:hidden group-has-[[data-row-menu][data-state=open]]:hidden'
    const titleLineClassName = isMobile
      ? 'pr-7'
      : 'group-hover:pr-7 group-has-[:focus-visible]:pr-7 group-has-[[data-row-menu][data-state=open]]:pr-7'
    const optionsMenu = (
      <RecentSessionOptionsMenu
        row={row}
        isPinned={isPinned}
        isWorking={isWorking}
        isSnoozedByHand={isSnoozedByHand(row, snoozedAt)}
        triggerClassName={cn(
          'absolute z-10 flex size-6 items-center justify-center rounded-md text-muted-foreground transition-opacity hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring data-[state=open]:bg-accent data-[state=open]:text-foreground data-[state=open]:opacity-100',
          isCompact ? 'right-1 top-1' : 'right-1.5 top-2',
          isMobile
            ? 'opacity-60'
            : 'opacity-0 focus-visible:opacity-100 group-hover:opacity-100 group-has-[:focus-visible]:opacity-100'
        )}
        onRename={() =>
          setRenaming({ sessionId: row.session.id, value: row.session.name })
        }
        onLabel={() => setLabelSessionId(row.session.id)}
        onClose={() => void requestCloseRow(row)}
      />
    )
    const compactStatus = isWorking ? (
      <WorkingWaveform />
    ) : (
      (status.tone === 'waiting' || status.tone === 'failed') && (
        <span
          className={cn(
            'size-1.5 shrink-0 rounded-full',
            status.tone === 'waiting' ? 'bg-warning' : 'bg-destructive'
          )}
        >
          <span className="sr-only">{status.label}</span>
        </span>
      )
    )
    const rowContent = isCompact ? (
      <>
        {project && <ProjectAvatar project={project} />}
        {/* No room for a server tag: the server shows on hover. */}
        <span
          title={
            showServer && project
              ? `${title} · ${serverTagName(project)}`
              : undefined
          }
          className={cn(
            'min-w-0 flex-1 truncate text-[13px]',
            (isCurrent || isUnread) && 'font-medium text-foreground'
          )}
        >
          {title}
        </span>
        <span
          className={cn(
            'flex shrink-0 items-center justify-end gap-1.5 text-2xs tabular-nums',
            statusClusterClassName
          )}
        >
          {isUnread && (
            <BellDot
              aria-label="Unread session"
              className="size-3 shrink-0 text-warning"
            />
          )}
          {compactStatus}
          {activityHint}
        </span>
      </>
    ) : (
      <>
        <span className={cn('flex items-center gap-2', titleLineClassName)}>
          {project && <ProjectAvatar project={project} />}
          <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-foreground">
            {title}
          </span>
          <span
            className={cn(
              'flex shrink-0 items-center justify-end gap-1.5 text-2xs empty:hidden',
              statusClusterClassName
            )}
          >
            {isUnread && (
              <BellDot
                aria-label="Unread session"
                className="size-3.5 shrink-0 text-warning"
              />
            )}
            {isWorking || !showStatusText
              ? compactStatus
              : status.tone !== 'completed' && (
                  <span className={`font-medium ${statusClassName}`}>
                    {status.label}
                  </span>
                )}
          </span>
        </span>
        <span className="flex items-center gap-2">
          <span className="flex min-w-0 flex-1 items-center gap-1.5 text-2xs">
            {isServer && (
              <span
                aria-hidden="true"
                className="flex shrink-0 items-center gap-0.5 rounded bg-muted px-1 py-px text-2xs font-medium text-muted-foreground"
              >
                <Server className="size-2.5" />
                Server
              </span>
            )}
            {showServer && project && <ServerTag project={project} />}
            <span className="min-w-0 truncate">
              {`${row.projectName} · ${row.worktree.name}`}
            </span>
          </span>
          <span className="flex shrink-0 items-center justify-end text-2xs tabular-nums">
            {activityHint}
          </span>
        </span>
      </>
    )
    if (renaming?.sessionId === row.session.id) {
      return (
        <li key={row.session.id} className="px-0.5">
          <input
            // react-doctor-disable-next-line jsx-a11y/no-autofocus -- the user just chose Rename
            autoFocus
            aria-label="Rename session"
            value={renaming.value}
            onChange={event =>
              setRenaming({
                sessionId: row.session.id,
                value: event.target.value,
              })
            }
            onFocus={event => event.currentTarget.select()}
            onBlur={() => submitRename(row)}
            onKeyDown={event => {
              if (event.key === 'Enter') event.currentTarget.blur()
              if (event.key === 'Escape') setRenaming(null)
            }}
            className="h-8 w-full rounded-md border border-ring bg-background px-2.5 text-[13px] text-foreground outline-none"
          />
        </li>
      )
    }
    return (
      <li
        key={row.session.id}
        className={cn(
          'group',
          // The negative margin carries the indent line through the list gap.
          depth > 0 && 'border-l border-border/20 pl-1',
          depth > 0 && (isCompact ? '-mt-px pt-px' : '-mt-2 pt-2'),
          depth === 1 && 'ml-4',
          depth > 1 && 'ml-8'
        )}
      >
        <SwipeActionRow
          enabled={isMobile}
          actionLabel="Close"
          onAction={() => void requestCloseRow(row)}
        >
          {/* react-doctor-disable-next-line react-doctor/no-static-element-interactions -- enlarges the hit area; the nested labelled row <button> bubbles its keyboard click here */}
          <div
            className={cn(
              'relative flex w-full cursor-pointer text-left transition-[background-color,box-shadow,color] hover:bg-muted/30 hover:text-foreground has-[:focus-visible]:ring-1 has-[:focus-visible]:ring-ring',
              isCompact
                ? 'h-8 items-center rounded-md pl-2.5 pr-1'
                : 'flex-col gap-y-1 rounded-lg py-2.5 pl-3 pr-3',
              isCurrent
                ? 'bg-muted/50 text-foreground shadow'
                : 'bg-transparent text-muted-foreground'
            )}
            onClick={() => handleOpen(row)}
            onPointerEnter={() => rowHover.start(row)}
            onPointerLeave={rowHover.cancel}
          >
            <button
              ref={element => {
                if (element) rowRefs.current.set(row.session.id, element)
                else rowRefs.current.delete(row.session.id)
              }}
              type="button"
              aria-current={isCurrent ? 'page' : undefined}
              aria-label={`${row.session.name}, ${isServer ? 'server ' : ''}${row.projectName}, ${row.worktree.name}, ${status.label}${isUnread ? ', unread' : ''}, ${activityLabel}`}
              className={cn(
                'flex w-full text-left focus-visible:outline-none',
                isCompact
                  ? cn('min-w-0 items-center gap-2', titleLineClassName)
                  : 'flex-col gap-y-1'
              )}
            >
              {rowContent}
            </button>
            {optionsMenu}
          </div>
        </SwipeActionRow>
      </li>
    )
  }
  const listClassName = cn(
    '@container flex flex-col px-2',
    isCompact ? 'gap-px' : 'gap-2'
  )
  // Shelf headers match the row box (list px-2) and row content (card px-3).
  const shelfHeaderClassName =
    'mx-2 flex h-8 w-[calc(100%-1rem)] items-center gap-1 rounded-md px-3'
  const staticHeaderClassName = `${shelfHeaderClassName} text-2xs font-medium text-muted-foreground`
  const sections: {
    rows: RecentWorktreeItem[]
    label: string
    title: string
  }[] = [
    {
      rows: inbox.pinned,
      label: 'Pinned sessions',
      title: 'Pinned',
    },
    {
      rows: inbox.needsYou,
      label: 'Sessions that need you',
      title: 'Needs you',
    },
    {
      rows: inbox.recent,
      label: 'Recent sessions',
      title: 'Recent',
    },
    { rows: inbox.working, label: 'Working sessions', title: 'Working' },
  ]
  // Shortcut index of the first row in each section.
  let sectionOffset = 0

  return (
    <div
      className="flex h-full min-h-0 flex-1 flex-col overflow-hidden"
      data-testid="recent-worktrees-list"
    >
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto overflow-x-hidden [scrollbar-gutter:stable]">
        {query.isError && rows.length === 0 && (
          <div
            role="alert"
            className="flex items-center justify-center gap-1 px-3 py-2 text-2xs text-muted-foreground"
          >
            <AlertTriangle className="size-3 text-destructive" />
            Unable to load sessions.{' '}
            <button
              type="button"
              className="text-primary hover:underline"
              onClick={() => void query.refetch()}
            >
              Retry
            </button>
          </div>
        )}
        {sections.map(section => {
          const offset = sectionOffset
          sectionOffset += section.rows.length
          if (section.rows.length === 0) return null
          return (
            <section key={section.label} className="pt-1 pb-2">
              <div className={staticHeaderClassName}>{section.title}</div>
              <ul aria-label={section.label} className={listClassName}>
                {section.rows.map((row, index) =>
                  renderRow(row, offset + index)
                )}
              </ul>
            </section>
          )
        })}
        {children}
        {/* The Snoozed shelf and paging actions sit at the bottom of a short
            list and scroll with a long one. */}
        <div className="mt-auto pt-2">
          {snoozedCount > 0 && (
            <section aria-label="Snoozed sessions" className="pb-2">
              <button
                type="button"
                aria-expanded={snoozedExpanded}
                title="Inactive for 24 hours"
                className={`${shelfHeaderClassName} text-2xs font-medium text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring`}
                onClick={() => {
                  if (!snoozedExpanded && snoozedRows.length === 0) loadMore()
                  useProjectsStore
                    .getState()
                    .setSidebarSectionCollapsed('snoozed', snoozedExpanded)
                }}
              >
                <ChevronRight
                  className={`size-3 transition-transform ${snoozedExpanded ? 'rotate-90' : ''}`}
                />
                Snoozed
                <span className="ml-auto font-normal tabular-nums">
                  {snoozedCount}
                </span>
              </button>
              <ul className={listClassName}>
                {visibleSnoozedRows.map((row, index) =>
                  renderRow(row, sectionOffset + index)
                )}
              </ul>
            </section>
          )}
          {showLoadMore && (
            <div className="flex justify-center px-2 pb-2">
              <button
                type="button"
                className="flex h-5 items-center justify-center gap-1 rounded-md px-2 text-xs text-muted-foreground hover:bg-muted/50 hover:text-foreground"
                onClick={loadMore}
              >
                <Plus className="size-3.5" /> Show{' '}
                {Math.min(hiddenCount, RECENT_PAGE_SIZE)} more
              </button>
            </div>
          )}
        </div>
      </div>
      <LabelModal
        isOpen={!!labelSessionId}
        onClose={() => setLabelSessionId(null)}
        sessionId={labelSessionId}
        currentLabel={currentLabel}
      />
      <CloseWorktreeDialog
        open={!!closeTarget}
        onOpenChange={open => {
          if (!open) setCloseTarget(null)
        }}
        onConfirm={({ closeSubSessions }) => {
          if (closeTarget) {
            closeRow(
              closeTarget.row,
              closeTarget.mode,
              closeSubSessions ? closeTarget.finishedSubSessionIds : []
            )
          }
          setCloseTarget(null)
        }}
        mode={closeTarget?.mode}
        finishedSubSessionCount={closeTarget?.finishedSubSessionIds.length}
        branchName={closeTarget?.row.worktree.branch}
        worktree={
          closeTarget?.mode === 'worktree'
            ? closeTarget.row.worktree
            : undefined
        }
      />
      {failedCount > 0 && (
        <div className="shrink-0 border-t border-border/20 p-2">
          <div
            role="status"
            className="flex items-center justify-center gap-1 text-2xs text-warning"
          >
            <AlertTriangle className="size-3" /> Some recent sessions could not
            load.{' '}
            <button
              type="button"
              className="underline"
              onClick={() => void query.refetch()}
            >
              Retry
            </button>
          </div>
        </div>
      )}
    </div>
  )
}
