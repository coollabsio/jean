import { memo, useCallback, useState, useRef, useEffect, useMemo } from 'react'
import { StatusIndicator } from '@/components/ui/status-indicator'
import type { IndicatorStatus } from '@/components/ui/status-indicator'
import {
  ArrowDownUp,
  GitBranch,
  GitPullRequestArrow,
  MessageCircle,
} from '@/components/icons/reicon'
import { DisclosureChevron } from './DisclosureChevron'
import { MiddleTruncate } from '@/components/ui/middle-truncate'
import { cn } from '@/lib/utils'
import { isBaseSession, type Worktree } from '@/types/projects'
import { useProjectsStore } from '@/store/projects-store'
import { isGeneratingSessionName, useChatStore } from '@/store/chat-store'
import { useUIStore } from '@/store/ui-store'
import { useIsMobile } from '@/hooks/use-mobile'
import { pushNeedsRemotePicker, useRemotePicker } from '@/hooks/useRemotePicker'
import { WorktreeContextMenu } from './WorktreeContextMenu'
import { useWorktreeMenuActions } from './useWorktreeMenuActions'
import { WorktreeMenuItems } from './WorktreeMenuItems'
import { DeleteWorktreeDialog } from './DeleteWorktreeDialog'
import { RowOptionsMenu, dropdownMenuPrimitives } from './menu-primitives'
import {
  CloseWorktreeDialog,
  type CloseConfirmMode,
} from '@/components/chat/CloseWorktreeDialog'
import { LabelModal } from '@/components/chat/LabelModal'
import { SidebarSessionContextMenu } from './SidebarSessionContextMenu'
import { StatusGroupContextMenu } from './StatusGroupContextMenu'
import { visibleWorktreeIds } from './sidebar-context-menu'
import { middleClickClose } from '@/lib/middle-click'
import {
  decideSessionClose,
  finishedSubSessionIds,
  isSessionBusy,
  leadIdsOf,
  nestStatusGroups,
  openSessions,
  resolveActiveSessionId,
} from '@/components/chat/session-lifecycle'
import { useSubSessionStore } from '@/store/sub-session-store'
import { useRenameWorktree, useWorktrees } from '@/services/projects'
import {
  prefetchSession,
  prefetchWorktreeDefaultSession,
  useCloseSession,
  useCloseSessions,
  useRenameSession,
  useSessions,
} from '@/services/chat'
import { useQueryClient } from '@tanstack/react-query'
import { useHoverIntent } from '@/hooks/useHoverIntent'
import { isAskUserQuestion, isPlanToolCall, type Session } from '@/types/chat'
import {
  createSessionCardDataCache,
  groupCardsByStatus,
  statusConfig,
} from '@/components/chat/session-card-utils'
import { useCanvasStoreState } from '@/components/chat/hooks/useCanvasStoreState'
import { useGitStatus, performGitSync } from '@/services/git-status'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { useSidebarWidth } from '@/components/layout/SidebarWidthContext'
import { CollapsedCountBadge } from './CollapsedCountBadge'

interface WorktreeItemProps {
  worktree: Worktree
  projectId: string
  projectPath: string
  defaultBranch: string
}

interface WorktreeSessionListProps {
  projectId: string
  worktreeId: string
  worktreePath: string
  sessions: Session[]
  isSelected: boolean
  isNarrowSidebar: boolean
  onSessionSelect: (sessionId: string) => void
  /** Close a session, offering its finished sub-sessions too. */
  onSessionRemove: (session: Session, finishedSubSessionIds: string[]) => void
}

/**
 * Expanded session list for a sidebar worktree row. Mounted only while the row
 * is expanded, so collapsed rows never subscribe to the live chat-store maps
 * used for card status derivation.
 */
const WorktreeSessionList = memo(function WorktreeSessionList({
  projectId,
  worktreeId,
  worktreePath,
  sessions,
  isSelected,
  isNarrowSidebar,
  onSessionSelect,
  onSessionRemove,
}: WorktreeSessionListProps) {
  // Active session for this worktree (reactive subscription)
  const activeSessionId = useChatStore(
    state => state.activeSessionIds[worktreeId]
  )
  const namingSessionIds = useChatStore(state => state.namingSessionIds)
  const storeState = useCanvasStoreState()
  // Per-session cache: a store update for one session only recomputes that
  // session's card instead of rescanning every session's messages.
  const sessionCardDataCache = useMemo(() => createSessionCardDataCache(), [])

  const cards = useMemo(
    () => sessions.map(s => sessionCardDataCache(s, storeState)),
    [sessions, sessionCardDataCache, storeState]
  )
  const collapsedLeadSessionIds = useSubSessionStore(
    state => state.collapsedLeadSessionIds
  )
  // Sub-sessions sit under their lead, inside the lead's status group.
  const sessionGroups = useMemo(
    () => nestStatusGroups(groupCardsByStatus(cards), collapsedLeadSessionIds),
    [cards, collapsedLeadSessionIds]
  )
  const removeSession = useCallback(
    (session: Session) =>
      onSessionRemove(
        session,
        finishedSubSessionIds(
          session.id,
          cards,
          card => card.session,
          card => !isSessionBusy(card.status)
        )
      ),
    [cards, onSessionRemove]
  )
  // Collapsing the lead of the open session selects the lead, so the open
  // session never hides.
  const toggleLead = useCallback(
    (leadId: string) => {
      const { collapsedLeadSessionIds, toggleLeadCollapsed } =
        useSubSessionStore.getState()
      const { activeSessionIds, setActiveSession } = useChatStore.getState()
      const activeId = activeSessionIds[worktreeId]
      if (
        !collapsedLeadSessionIds.has(leadId) &&
        activeId &&
        leadIdsOf(activeId, cards, card => card.session).includes(leadId)
      ) {
        setActiveSession(worktreeId, leadId)
      }
      toggleLeadCollapsed(leadId)
    },
    [cards, worktreeId]
  )

  const renameSession = useRenameSession()
  const { data: projectWorktrees } = useWorktrees(projectId)
  const expandedWorktreeIds = useProjectsStore(
    state => state.expandedWorktreeIds
  )
  const projectWorktreeIds = useMemo(() => {
    const ids = visibleWorktreeIds(projectWorktrees ?? [])
    return ids.length > 0 ? ids : [worktreeId]
  }, [projectWorktrees, worktreeId])
  const allWorktreesExpanded = projectWorktreeIds.every(id =>
    expandedWorktreeIds.has(id)
  )
  const toggleAllWorktrees = useCallback(() => {
    useProjectsStore
      .getState()
      .setWorktreesExpanded(projectWorktreeIds, !allWorktreesExpanded)
  }, [allWorktreesExpanded, projectWorktreeIds])
  const [renamingSessionId, setRenamingSessionId] = useState<string | null>(
    null
  )
  const [renameValue, setRenameValue] = useState('')
  // Delay so the input renders after the context menu closes (Radix restores
  // focus to the trigger on close, which would steal focus from the input).
  const handleStartRename = useCallback((session: Session) => {
    setRenameValue(session.name)
    setTimeout(() => setRenamingSessionId(session.id), 200)
  }, [])
  const handleRenameSubmit = useCallback(
    (session: Session) => {
      const newName = renameValue.trim()
      if (newName && newName !== session.name) {
        renameSession.mutate({
          worktreeId,
          worktreePath,
          sessionId: session.id,
          newName,
        })
      }
      setRenamingSessionId(null)
    },
    [renameValue, renameSession, worktreeId, worktreePath]
  )
  const renameInputRef = useCallback((node: HTMLInputElement | null) => {
    if (node) {
      node.focus()
      node.select()
    }
  }, [])
  const queryClient = useQueryClient()
  const sessionHover = useHoverIntent((sessionId: string) => {
    void prefetchSession(queryClient, sessionId, worktreeId, worktreePath)
  })

  const [labelSessionId, setLabelSessionId] = useState<string | null>(null)
  const currentLabel = useChatStore(state =>
    labelSessionId ? (state.sessionLabels[labelSessionId] ?? null) : null
  )

  if (sessionGroups.length === 0) return null

  return (
    <div
      className={cn(
        'border-l border-border/20 py-0.5',
        isNarrowSidebar ? 'ml-6' : 'ml-9'
      )}
    >
      {sessionGroups.map(group => {
        const groupConfig = statusConfig[group.indicatorStatus]
        return (
          <div key={group.key}>
            <StatusGroupContextMenu
              allExpanded={allWorktreesExpanded}
              onToggleAll={toggleAllWorktrees}
            >
              <div className="flex items-center gap-1.5 pl-3 py-0.5 text-2xs uppercase tracking-wide text-muted-foreground">
                <StatusIndicator
                  status={groupConfig.indicatorStatus}
                  shape={groupConfig.indicatorShape}
                  label={group.title}
                  className="h-1.5 w-1.5 shrink-0"
                />
                <span>{group.title}</span>
                <span className="text-muted-foreground">
                  {group.rows.filter(row => !row.hidden).length}
                </span>
              </div>
            </StatusGroupContextMenu>
            {group.rows.map(row => {
              if (row.hidden) return null
              const card = row.item
              const config = statusConfig[card.status]
              const isGeneratingName = isGeneratingSessionName(
                namingSessionIds,
                card.session
              )
              const rowClassName = cn(
                'flex w-full items-center gap-1.5 py-1 cursor-pointer text-[13px] truncate text-left',
                row.depth > 0 ? 'pl-3' : 'pl-5',
                row.collapsible && 'pr-6',
                activeSessionId === card.session.id && isSelected
                  ? 'text-foreground bg-primary/10 font-medium'
                  : activeSessionId === card.session.id
                    ? 'text-foreground/80 hover:text-foreground hover:bg-accent/50'
                    : 'text-muted-foreground hover:text-foreground hover:bg-accent/50'
              )
              const rowNode =
                renamingSessionId === card.session.id ? (
                  <div className={rowClassName}>
                    <StatusIndicator
                      status={config.indicatorStatus}
                      shape={config.indicatorShape}
                      label={config.label}
                      className="h-1.5 w-1.5 shrink-0"
                    />
                    <input
                      ref={renameInputRef}
                      type="text"
                      aria-label="Rename session"
                      value={renameValue}
                      onChange={e => setRenameValue(e.target.value)}
                      onBlur={() => handleRenameSubmit(card.session)}
                      onKeyDown={e => {
                        e.stopPropagation()
                        if (e.key === 'Enter') {
                          e.preventDefault()
                          handleRenameSubmit(card.session)
                        } else if (e.key === 'Escape') {
                          e.preventDefault()
                          setRenamingSessionId(null)
                        }
                      }}
                      onClick={e => e.stopPropagation()}
                      className="min-w-0 flex-1 bg-transparent text-base outline-none ring-1 ring-ring rounded px-1 md:text-xs"
                    />
                  </div>
                ) : (
                  <SidebarSessionContextMenu
                    session={card.session}
                    worktreeId={worktreeId}
                    worktreePath={worktreePath}
                    onRename={handleStartRename}
                    onLabel={setLabelSessionId}
                    onDelete={removeSession}
                  >
                    <button
                      type="button"
                      className={rowClassName}
                      onClick={e => {
                        e.stopPropagation()
                        onSessionSelect(card.session.id)
                      }}
                      onPointerEnter={() => sessionHover.start(card.session.id)}
                      onPointerLeave={sessionHover.cancel}
                      {...middleClickClose(() => removeSession(card.session))}
                    >
                      <StatusIndicator
                        status={config.indicatorStatus}
                        shape={config.indicatorShape}
                        label={config.label}
                        className="h-1.5 w-1.5 shrink-0"
                      />
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <span className="flex min-w-0 items-center gap-1.5 truncate text-xs">
                            <span className="truncate">
                              {isGeneratingName
                                ? 'Generating…'
                                : card.session.name || 'Untitled'}
                            </span>
                          </span>
                        </TooltipTrigger>
                        <TooltipContent className="max-w-72">
                          {`${config.label}: ${card.session.name || 'Untitled'}`}
                        </TooltipContent>
                      </Tooltip>
                    </button>
                  </SidebarSessionContextMenu>
                )
              return (
                <div
                  key={card.session.id}
                  className={cn(
                    row.depth === 1 && 'ml-6 border-l border-border/20',
                    row.depth > 1 && 'ml-10 border-l border-border/20',
                    row.collapsible && 'group/session relative'
                  )}
                >
                  {rowNode}
                  {row.collapsible && renamingSessionId !== card.session.id && (
                    <button
                      type="button"
                      aria-label={
                        row.collapsed
                          ? 'Show sub-sessions'
                          : 'Hide sub-sessions'
                      }
                      aria-expanded={!row.collapsed}
                      className={cn(
                        'absolute right-1 top-1/2 flex size-4 -translate-y-1/2 items-center justify-center rounded text-muted-foreground transition-opacity hover:!opacity-100 hover:bg-accent-foreground/10',
                        row.collapsed
                          ? 'opacity-50'
                          : 'opacity-50 sm:opacity-0 sm:group-hover/session:opacity-50'
                      )}
                      onClick={e => {
                        e.stopPropagation()
                        toggleLead(card.session.id)
                      }}
                    >
                      <DisclosureChevron
                        open={!row.collapsed}
                        className="size-3"
                      />
                    </button>
                  )}
                </div>
              )
            })}
          </div>
        )
      })}
      <LabelModal
        isOpen={!!labelSessionId}
        onClose={() => setLabelSessionId(null)}
        sessionId={labelSessionId}
        currentLabel={currentLabel}
      />
    </div>
  )
})

export const WorktreeItem = memo(function WorktreeItem({
  worktree,
  projectId,
  defaultBranch,
}: WorktreeItemProps) {
  const isMobile = useIsMobile()
  const selectedWorktreeId = useProjectsStore(state => state.selectedWorktreeId)
  const selectWorktree = useProjectsStore(state => state.selectWorktree)
  const selectProject = useProjectsStore(state => state.selectProject)
  const isExpanded = useProjectsStore(state =>
    state.expandedWorktreeIds.has(worktree.id)
  )
  const toggleWorktreeExpanded = useProjectsStore(
    state => state.toggleWorktreeExpanded
  )
  const isDetailed = useProjectsStore(
    state => state.sidebarDensity === 'detailed'
  )
  // Check if any session in this worktree is running (chat)
  const isChatRunning = useChatStore(state =>
    state.isWorktreeRunning(worktree.id)
  )
  // Subscribe to the answered-questions data (not the isQuestionAnswered
  // getter) so persisted-question badges update when a question is answered.
  const answeredQuestions = useChatStore(state => state.answeredQuestions)
  // Check if worktree has a loading operation (commit, pr, review, merge, pull)
  const loadingOperation = useChatStore(
    state => state.worktreeLoadingOperations[worktree.id] ?? null
  )
  const isSelected = selectedWorktreeId === worktree.id
  const isBase = isBaseSession(worktree)

  // Get git status for this worktree from event-driven cache
  // Note: useGitStatus reads from TanStack Query cache, no network requests
  // Data is populated via git:status-update events from the backend
  const { data: gitStatus } = useGitStatus(worktree.id)
  const behindCount =
    gitStatus?.behind_count ?? worktree.cached_behind_count ?? 0
  const unpushedCount =
    gitStatus?.unpushed_count ?? worktree.cached_unpushed_count ?? 0
  const pushCount = unpushedCount
  const pickRemoteOrRun = useRemotePicker(worktree.path, {
    worktreeId: worktree.id,
  })

  // Uncommitted changes (working directory)
  const uncommittedAdded =
    gitStatus?.uncommitted_added ?? worktree.cached_uncommitted_added ?? 0
  const uncommittedRemoved =
    gitStatus?.uncommitted_removed ?? worktree.cached_uncommitted_removed ?? 0
  const hasUncommitted = uncommittedAdded > 0 || uncommittedRemoved > 0

  // Fetch sessions to check for persisted unanswered questions
  const { data: sessionsData } = useSessions(worktree.id, worktree.path)
  const sessionList = sessionsData?.sessions
  const queryClient = useQueryClient()
  const worktreeHover = useHoverIntent(() => {
    void prefetchWorktreeDefaultSession(queryClient, worktree.id, worktree.path)
  })

  // Key of this worktree's currently-sending sessions, used to recompute the
  // persisted pending-question/plan memos below. Only scans this worktree's
  // sessions (no whole-map scan, no sort/join per store update).
  const sendingSessionKey = useChatStore(state => {
    if (!sessionList) return ''
    let key = ''
    for (const session of sessionList) {
      if (state.sendingSessionIds[session.id]) key += `${session.id}|`
    }
    return key
  })

  // Canonical worktree actions, computed once here and shared by the
  // right-click and "⋯" menus. The middle-click close reuses `handleClose`.
  const menuActions = useWorktreeMenuActions({ worktree, projectId })
  const { handleClose } = menuActions

  const { mutate: closeSession } = useCloseSession()
  const closeSessions = useCloseSessions()
  const handleDeleteSession = useCallback(
    (sessionId: string) =>
      closeSession({
        worktreeId: worktree.id,
        worktreePath: worktree.path,
        sessionId,
      }),
    [closeSession, worktree.id, worktree.path]
  )

  // Confirmation dialog shared by middle-click close of a worktree or a
  // conversation — mirrors the canvas/session-tab "validation" flow. Stores the
  // intent (not a callback) so the action is derived in onConfirm.
  const [closeConfirm, setCloseConfirm] = useState<{
    mode: CloseConfirmMode
    sessionId?: string
    finishedSubSessionIds?: string[]
  } | null>(null)

  // Check if any session has streaming AskUserQuestion waiting (blinks).
  // Return primitive booleans from the store selector so each sidebar row avoids
  // subscribing to the full activeToolCalls/sessionWorktreeMap objects.
  const isStreamingWaitingQuestion = useChatStore(state => {
    for (const [sessionId, toolCalls] of Object.entries(
      state.activeToolCalls
    )) {
      if (state.sessionWorktreeMap[sessionId] !== worktree.id) continue
      if (
        toolCalls.some(
          tc =>
            isAskUserQuestion(tc) && !state.isQuestionAnswered(sessionId, tc.id)
        )
      ) {
        return true
      }
    }
    return false
  })

  // Check if any session has streaming ExitPlanMode waiting (solid)
  const isStreamingWaitingPlan = useChatStore(state => {
    for (const [sessionId, toolCalls] of Object.entries(
      state.activeToolCalls
    )) {
      if (state.sessionWorktreeMap[sessionId] !== worktree.id) continue
      if (
        !(state.sendingSessionIds[sessionId] ?? false) &&
        toolCalls.some(
          tc =>
            isPlanToolCall(tc) && !state.isQuestionAnswered(sessionId, tc.id)
        )
      ) {
        return true
      }
    }
    return false
  })

  // Check if any session has unanswered AskUserQuestion in persisted messages (blinks)
  const hasPendingQuestion = useMemo(() => {
    const sessions = sessionsData?.sessions ?? []
    for (const session of sessions) {
      // Skip sessions that are currently streaming (handled by isStreamingWaitingQuestion)
      if (useChatStore.getState().sendingSessionIds[session.id]) continue

      // Find last assistant message by iterating from end (avoids array copy from .reverse()).
      // A later user message means its questions were answered (matches MessageItem).
      let lastAssistantMsg = null
      for (let i = session.messages.length - 1; i >= 0; i--) {
        const role = session.messages[i]?.role
        if (role === 'user') break
        if (role === 'assistant') {
          lastAssistantMsg = session.messages[i]
          break
        }
      }
      if (
        lastAssistantMsg?.tool_calls?.some(
          tc =>
            isAskUserQuestion(tc) && !answeredQuestions[session.id]?.has(tc.id)
        )
      ) {
        return true
      }
    }
    return false
  }, [sessionsData?.sessions, sendingSessionKey, answeredQuestions])

  // Check if any session has unanswered ExitPlanMode in persisted messages (solid)
  // Uses plan_approved / approved_plan_message_ids (matching session-card-utils.tsx)
  const hasPendingPlan = useMemo(() => {
    const sessions = sessionsData?.sessions ?? []
    for (const session of sessions) {
      // Skip sessions that are currently streaming (handled by isStreamingWaitingPlan)
      if (useChatStore.getState().sendingSessionIds[session.id]) continue

      const approvedPlanIds = new Set(session.approved_plan_message_ids ?? [])

      // Find last assistant message by iterating from end (avoids array copy from .reverse())
      for (let i = session.messages.length - 1; i >= 0; i--) {
        const msg = session.messages[i]
        if (msg?.role === 'assistant') {
          if (
            msg.tool_calls?.some(isPlanToolCall) &&
            !msg.plan_approved &&
            !approvedPlanIds.has(msg.id)
          ) {
            return true
          }
          break
        }
      }
    }
    return false
  }, [sessionsData?.sessions, sendingSessionKey])

  // Check if any session is explicitly waiting for user input
  const isExplicitlyWaiting = useChatStore(state => {
    for (const [sessionId, isWaiting] of Object.entries(
      state.waitingForInputSessionIds
    )) {
      if (isWaiting && state.sessionWorktreeMap[sessionId] === worktree.id) {
        return true
      }
    }
    return false
  })

  // Check for persisted waiting state from session metadata (fallback when messages not loaded)
  const hasPersistedWaitingQuestion = useMemo(() => {
    const sessions = sessionsData?.sessions ?? []
    return sessions.some(
      s => s.waiting_for_input && s.waiting_for_input_type === 'question'
    )
  }, [sessionsData?.sessions])

  const hasPersistedWaitingPlan = useMemo(() => {
    const sessions = sessionsData?.sessions ?? []
    return sessions.some(
      s => s.waiting_for_input && s.waiting_for_input_type === 'plan'
    )
  }, [sessionsData?.sessions])

  // Question waiting (blinks) vs plan waiting (solid)
  const isWaitingQuestion =
    isStreamingWaitingQuestion ||
    hasPendingQuestion ||
    isExplicitlyWaiting ||
    hasPersistedWaitingQuestion
  const isWaitingPlan =
    isStreamingWaitingPlan || hasPendingPlan || hasPersistedWaitingPlan

  // Check if any session in this worktree is in review state (done, needs user review)
  const isReviewing = useChatStore(state => {
    const sessions = sessionsData?.sessions ?? []
    for (const session of sessions) {
      if (state.reviewingSessions[session.id]) return true
    }
    return false
  })

  // Determine indicator status for StatusIndicator component
  const indicatorStatus = useMemo((): IndicatorStatus => {
    if (isWaitingQuestion || isWaitingPlan) return 'waiting'
    if (isChatRunning || loadingOperation) return 'running'
    if (isReviewing) return 'review'
    return 'idle'
  }, [
    isWaitingQuestion,
    isWaitingPlan,
    isChatRunning,
    loadingOperation,
    isReviewing,
  ])

  const handleChevronClick = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()
      toggleWorktreeExpanded(worktree.id)
    },
    [worktree.id, toggleWorktreeExpanded]
  )

  const handleSessionSelect = useCallback(
    (sessionId: string) => {
      selectProject(projectId)
      selectWorktree(worktree.id)
      // Clear active worktree so MainWindowContent renders ProjectCanvasView
      // (which hosts SessionChatModal with topbar + session tabs)
      useChatStore.getState().clearActiveWorktree()
      useChatStore.getState().setActiveSession(worktree.id, sessionId)
      // Open session modal in ProjectCanvasView
      setTimeout(() => {
        window.dispatchEvent(
          new CustomEvent('open-session-modal', {
            detail: {
              sessionId,
              worktreeId: worktree.id,
              worktreePath: worktree.path,
            },
          })
        )
      }, 50)
    },
    [projectId, worktree.id, worktree.path, selectProject, selectWorktree]
  )

  // Responsive padding based on sidebar width
  const sidebarWidth = useSidebarWidth()
  const isNarrowSidebar = sidebarWidth < 200
  const showStatusBadges = sidebarWidth >= 320

  // Inline editing state
  const [isEditing, setIsEditing] = useState(false)
  const [editValue, setEditValue] = useState(worktree.name)
  const inputRef = useRef<HTMLInputElement>(null)
  const renameWorktree = useRenameWorktree()

  // Focus input when entering edit mode
  useEffect(() => {
    if (isEditing && inputRef.current) {
      inputRef.current.focus()
      inputRef.current.select()
    }
  }, [isEditing])

  // Listen for command:rename-worktree event from command palette
  useEffect(() => {
    const handleRenameWorktreeCommand = (
      e: CustomEvent<{ worktreeId: string }>
    ) => {
      if (e.detail.worktreeId === worktree.id) {
        setEditValue(worktree.name)
        setIsEditing(true)
      }
    }

    window.addEventListener(
      'command:rename-worktree',
      handleRenameWorktreeCommand as EventListener
    )
    return () =>
      window.removeEventListener(
        'command:rename-worktree',
        handleRenameWorktreeCommand as EventListener
      )
  }, [worktree.id, worktree.name])

  const handleClick = useCallback(() => {
    selectProject(projectId)
    selectWorktree(worktree.id)
    // Clear active worktree so MainWindowContent renders ProjectCanvasView
    // (which hosts SessionChatModal with topbar + session tabs)
    useChatStore.getState().clearActiveWorktree()

    // Open session modal with the first active session
    const targetSessionId =
      resolveActiveSessionId({
        current: useChatStore.getState().activeSessionIds[worktree.id],
        backendActive: sessionsData?.active_session_id,
        listedIds: openSessions(sessionsData?.sessions ?? []).map(s => s.id),
      }) ?? undefined
    if (targetSessionId) {
      useChatStore.getState().setActiveSession(worktree.id, targetSessionId)
    }
    // Always open modal — SessionChatModal fetches sessions independently
    // and falls back to first available session when no activeSessionId is set
    setTimeout(() => {
      window.dispatchEvent(
        new CustomEvent('open-session-modal', {
          detail: {
            sessionId: targetSessionId ?? '',
            worktreeId: worktree.id,
            worktreePath: worktree.path,
          },
        })
      )
    }, 50)

    // Close sidebar on mobile after navigation
    if (isMobile) {
      useUIStore.getState().setLeftSidebarVisible(false)
    }
  }, [
    isMobile,
    projectId,
    worktree.id,
    worktree.path,
    sessionsData?.sessions,
    sessionsData?.active_session_id,
    selectProject,
    selectWorktree,
  ])

  // Middle-click closes the worktree, mirroring the canvas/session-tab close,
  // always behind the confirmation dialog.
  const handleWorktreeMiddleClose = useCallback(() => {
    if (isBase) return
    setCloseConfirm({ mode: 'worktree' })
  }, [isBase])

  // Middle-click or "Delete Session" on a conversation row, mirroring the
  // session tab: non-empty sessions confirm first, empty ones close at once.
  const handleSessionRemove = useCallback(
    (session: Session, finishedSubSessionIds: string[]) => {
      const decision = decideSessionClose({
        target: session,
        sessions: sessionList ?? [session],
        inputDrafts: useChatStore.getState().inputDrafts,
        onLastSession: 'close-session',
        finishedSubSessionCount: finishedSubSessionIds.length,
      })
      if (decision === 'close-session') handleDeleteSession(session.id)
      else if (decision === 'confirm-session') {
        setCloseConfirm({
          mode: 'session',
          sessionId: session.id,
          finishedSubSessionIds,
        })
      }
    },
    [handleDeleteSession, sessionList]
  )

  const handleDoubleClick = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()
      setEditValue(worktree.name)
      setIsEditing(true)
    },
    [worktree.name]
  )

  const handleSubmit = useCallback(() => {
    const trimmedValue = editValue.trim()
    if (trimmedValue && trimmedValue !== worktree.name) {
      renameWorktree.mutate({
        worktreeId: worktree.id,
        projectId,
        newName: trimmedValue,
      })
    }
    setIsEditing(false)
  }, [editValue, worktree.id, worktree.name, projectId, renameWorktree])

  const handleCancel = useCallback(() => {
    setEditValue(worktree.name)
    setIsEditing(false)
  }, [worktree.name])

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === 'Enter') {
        e.preventDefault()
        e.stopPropagation()
        handleSubmit()
      } else if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        handleCancel()
      } else if (
        e.key === ' ' ||
        ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(e.key)
      ) {
        // Prevent space/arrows from triggering parent handlers or canvas navigation
        e.stopPropagation()
      }
    },
    [handleSubmit, handleCancel]
  )

  const handleBlur = useCallback(() => {
    handleSubmit()
  }, [handleSubmit])

  const handleSync = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()

      const runSync = async (remote?: string) => {
        await performGitSync({
          needsPull: behindCount > 0,
          needsPush: pushCount > 0,
          pull: {
            worktreeId: worktree.id,
            worktreePath: worktree.path,
            baseBranch: worktree.base_branch ?? defaultBranch,
            projectId,
            remote: worktree.base_remote,
            onMergeConflict: () => {
              selectWorktree(worktree.id)
              setTimeout(() => {
                window.dispatchEvent(
                  new CustomEvent('magic-command', {
                    detail: { command: 'resolve-conflicts' },
                  })
                )
              }, 100)
            },
          },
          prNumber: worktree.pr_number,
          pushRemote: remote,
        })
      }

      if (pushCount > 0 && pushNeedsRemotePicker(worktree.pr_number)) {
        pickRemoteOrRun(runSync)
      } else {
        void runSync()
      }
    },
    [
      behindCount,
      pushCount,
      worktree.id,
      worktree.path,
      worktree.base_branch,
      worktree.base_remote,
      worktree.pr_number,
      defaultBranch,
      projectId,
      selectWorktree,
      pickRemoteOrRun,
    ]
  )

  return (
    <div>
      <WorktreeContextMenu actions={menuActions} serverId={worktree.serverId}>
        <div
          role="button"
          tabIndex={0}
          className={cn(
            'group relative flex cursor-pointer items-center gap-1.5 py-1.5 pr-2 overflow-hidden transition-colors duration-150',
            isNarrowSidebar ? 'pl-4' : 'pl-7',
            // A fixed slot for ⋯ so badges never move or hide (#912)
            'pr-8',
            isDetailed && 'flex-wrap gap-y-0.5',
            isSelected
              ? 'bg-primary/10 text-foreground before:absolute before:left-0 before:top-0 before:h-full before:w-[3px] before:bg-primary'
              : 'text-muted-foreground hover:text-foreground hover:bg-accent/50'
          )}
          onClick={handleClick}
          onPointerEnter={() => worktreeHover.start(undefined)}
          onPointerLeave={worktreeHover.cancel}
          onKeyDown={e => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault()
              handleClick()
            }
          }}
          {...middleClickClose(handleWorktreeMiddleClose)}
          onDoubleClick={handleDoubleClick}
        >
          {/* Chat status indicator (spinner/dot) */}
          <StatusIndicator status={indicatorStatus} className="h-2 w-2" />

          {/* Workspace name - editable on double-click */}
          {isEditing ? (
            <input
              ref={inputRef}
              type="text"
              aria-label="Worktree name"
              value={editValue}
              onChange={e => setEditValue(e.target.value)}
              onKeyDown={handleKeyDown}
              onBlur={handleBlur}
              onClick={e => e.stopPropagation()}
              className="flex-1 bg-transparent text-base outline-none ring-1 ring-ring rounded px-1 md:text-[13px]"
            />
          ) : (
            <span
              className={cn(
                'flex flex-1 items-center gap-0.5 truncate text-[13px]',
                isBase && 'font-medium'
              )}
            >
              <MiddleTruncate text={worktree.name} />
              {/* Chevron for expand/collapse sessions */}
              <button
                type="button"
                aria-label={
                  isExpanded ? 'Collapse sessions' : 'Expand sessions'
                }
                className="flex size-4 shrink-0 items-center justify-center rounded opacity-0 transition-opacity group-hover:opacity-50 hover:!opacity-100 hover:bg-accent-foreground/10"
                onClick={handleChevronClick}
              >
                <DisclosureChevron open={isExpanded} className="size-3" />
              </button>
              {/* Left of the sync/diff badges so it does not move them on hover (#912) */}
              {showStatusBadges && (
                <CollapsedCountBadge
                  count={sessionsData?.sessions.length ?? 0}
                  label="sessions"
                  isExpanded={isExpanded}
                />
              )}
            </span>
          )}

          {/* Sync / Pull / Push badges */}
          {showStatusBadges && (behindCount > 0 || pushCount > 0) && (
            <Tooltip>
              <TooltipTrigger asChild>
                <button
                  type="button"
                  onClick={handleSync}
                  className="shrink-0 rounded bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                >
                  <span className="flex items-center gap-0.5">
                    <ArrowDownUp className="h-3 w-3" />
                    {behindCount > 0 && pushCount > 0
                      ? `${behindCount}/${pushCount}`
                      : behindCount > 0
                        ? behindCount
                        : pushCount}
                  </span>
                </button>
              </TooltipTrigger>
              <TooltipContent>
                {(() => {
                  const parts: string[] = []
                  if (behindCount > 0) {
                    parts.push(
                      `pull ${behindCount} commit${behindCount > 1 ? 's' : ''}`
                    )
                  }
                  if (pushCount > 0) {
                    parts.push(
                      `push ${pushCount} commit${pushCount > 1 ? 's' : ''}`
                    )
                  }
                  return `Sync: ${parts.join(', ')}`
                })()}
              </TooltipContent>
            </Tooltip>
          )}

          {/* Uncommitted changes */}
          {showStatusBadges && hasUncommitted && (
            <Tooltip>
              <TooltipTrigger asChild>
                <span className="inline-flex shrink-0 items-center gap-0.5 text-2xs font-medium">
                  <span className="text-success">+{uncommittedAdded}</span>
                  <span className="text-muted-foreground">/</span>
                  <span className="text-destructive">
                    -{uncommittedRemoved}
                  </span>
                </span>
              </TooltipTrigger>
              <TooltipContent>{`Uncommitted: +${uncommittedAdded}/-${uncommittedRemoved} lines`}</TooltipContent>
            </Tooltip>
          )}

          {/* Detailed view: indented past the status dot to align with the name */}
          {isDetailed && (
            <span className="flex min-w-0 basis-full items-center gap-2 pl-3.5 text-2xs text-muted-foreground">
              {/* Most worktrees are named after their branch; repeating it is noise */}
              {worktree.branch !== worktree.name && (
                <span className="flex min-w-0 items-center gap-1">
                  <GitBranch className="size-3 shrink-0" />
                  <span className="min-w-0 truncate">{worktree.branch}</span>
                </span>
              )}
              {worktree.pr_number != null && (
                <span className="flex shrink-0 items-center gap-0.5">
                  <GitPullRequestArrow className="size-3" />#
                  {worktree.pr_number}
                </span>
              )}
              {sessionsData && (
                <span
                  className="flex shrink-0 items-center gap-0.5 tabular-nums"
                  aria-label={`${sessionsData.sessions.length} sessions`}
                >
                  <MessageCircle className="size-3" />
                  {sessionsData.sessions.length}
                </span>
              )}
            </span>
          )}

          {menuActions.hasMenuItems && (
            <RowOptionsMenu
              label="Worktree options"
              isMobile={isMobile}
              contentClassName="w-64"
            >
              <WorktreeMenuItems
                ui={dropdownMenuPrimitives}
                actions={menuActions}
                serverId={worktree.serverId}
              />
            </RowOptionsMenu>
          )}
        </div>
      </WorktreeContextMenu>

      <DeleteWorktreeDialog
        open={menuActions.showDeleteConfirm}
        onOpenChange={menuActions.setShowDeleteConfirm}
        worktree={worktree}
        onDelete={menuActions.handleDelete}
      />

      {/* Expandable session list grouped by status. Only mounted while
          expanded so collapsed rows skip the live card-status subscriptions. */}
      {isExpanded && sessionList && (
        <WorktreeSessionList
          projectId={projectId}
          worktreeId={worktree.id}
          worktreePath={worktree.path}
          sessions={sessionList}
          isSelected={isSelected}
          isNarrowSidebar={isNarrowSidebar}
          onSessionSelect={handleSessionSelect}
          onSessionRemove={handleSessionRemove}
        />
      )}

      <CloseWorktreeDialog
        open={!!closeConfirm}
        onOpenChange={open => {
          if (!open) setCloseConfirm(null)
        }}
        onConfirm={({ closeSubSessions }) => {
          const intent = closeConfirm
          setCloseConfirm(null)
          if (!intent) return
          const subSessionIds = closeSubSessions
            ? (intent.finishedSubSessionIds ?? [])
            : []
          if (intent.mode === 'session' && intent.sessionId) {
            if (subSessionIds.length > 0) {
              void closeSessions(
                worktree.id,
                worktree.path,
                intent.sessionId,
                subSessionIds
              )
            } else {
              handleDeleteSession(intent.sessionId)
            }
          } else {
            handleClose()
          }
        }}
        branchName={worktree.branch}
        mode={closeConfirm?.mode ?? 'worktree'}
        worktree={worktree}
        finishedSubSessionCount={closeConfirm?.finishedSubSessionIds?.length}
      />
    </div>
  )
})
