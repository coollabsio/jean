import {
  memo,
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
  type RefObject,
} from 'react'
import { createPortal } from 'react-dom'
import {
  TITLEBAR_BREADCRUMB_SLOT_ID,
  TITLEBAR_ACTIONS_SLOT_ID,
  TITLEBAR_MOBILE_GIT_SLOT_ID,
  TITLEBAR_PROJECT_MENU_SLOT_ID,
  useTitleBarSlot,
} from '@/components/titlebar/breadcrumb-slot'
import {
  ChevronDown,
  GitBranchPlus,
  GitPullRequestArrow,
  Plus,
  X,
} from '@/components/icons/reicon'
import { ModalCloseButton } from '@/components/ui/modal-close-button'
import { cn } from '@/lib/utils'
import { Button, raisedToolbar } from '@/components/ui/button'
import {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
} from '@/components/ui/tooltip'
import { DismissButton } from '@/components/ui/dismiss-button'
import { StatusIndicator } from '@/components/ui/status-indicator'
import { GitStatusBadges } from '@/components/ui/git-status-badges'
import { ScrollArea, ScrollBar } from '@/components/ui/scroll-area'
import {
  CloseWorktreeDialog,
  type CloseConfirmMode,
} from './CloseWorktreeDialog'
import { useChatStore } from '@/store/chat-store'
import { useTerminalStore } from '@/store/terminal-store'
import { useBrowserStore } from '@/store/browser-store'
import { useUIStore } from '@/store/ui-store'
import { useProjectsStore } from '@/store/projects-store'
import {
  prefetchSession,
  useSessions,
  useSession,
  useClearSessionHistory,
  useRenameSession,
  reconnectNativeCliSession,
  useCloseSession,
  useCloseSessions,
} from '@/services/chat'
import { useQueryClient } from '@tanstack/react-query'
import { useHoverIntent } from '@/hooks/useHoverIntent'
import { preloadWhenIdle } from '@/lib/lazy-preload'
import { usePackageScripts, type PackageScript } from '@/services/projects'
import { useGitHubPRs } from '@/services/github'
import { usePrStatus } from '@/services/pr-status'
import type { PrDisplayStatus } from '@/types/pr-status'
import { openWorktreePr } from '@/store/github-item-panel-store'
import { getPrStatusDisplay } from './toolbar/toolbar-utils'
import {
  useGitStatus,
  useIsGitSyncing,
  performGitSync,
} from '@/services/git-status'
import { isBaseSession, type Project, type Worktree } from '@/types/projects'
import type { Session } from '@/types/chat'
import { canShowBrowserPane, isNativeApp } from '@/lib/environment'
import { isImeComposingEvent } from '@/lib/ime-composition'
import { toast } from 'sonner'
import { ChatWindow } from './ChatWindow'
import { DevToolsDropdown } from './DevToolsDropdown'
import { TerminalMagicButton } from './TerminalMagicButton'
import { DEFAULT_KEYBINDINGS, formatShortcutDisplay } from '@/types/keybindings'
import { Kbd } from '@/components/ui/kbd'
import { usePreferences } from '@/services/preferences'
import { primeKeyboardForChatInput } from '@/lib/mobile-keyboard'
import {
  createSessionCardDataCache,
  getResumeCommand,
  isActionableWaitingStatus,
  statusConfig,
  type SessionCardData,
} from './session-card-utils'
import {
  decideSessionClose,
  finishedSubSessionIds,
  isActiveSessionGone,
  groupRunningTabs,
  isSessionBusy,
  leadIdsOf,
  nestUnderLeads,
  openSessions,
  resolveActiveSessionId,
  selectNeighborAfterClose,
  sessionsForTabBar,
  sortSessionCardsForTabs,
  type SessionCloseDecision,
} from './session-lifecycle'
import { useSubSessionStore } from '@/store/sub-session-store'
import { DisclosureChevron } from '@/components/projects/DisclosureChevron'
import { RunningSessionsTab } from './RunningSessionsTab'
import { MobileSessionSwitcherSheet } from './MobileSessionSwitcherSheet'
import { useCanvasStoreState } from './hooks/useCanvasStoreState'
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuTrigger,
} from '@/components/ui/context-menu'
import { WorktreeDropdownMenu } from '@/components/projects/WorktreeDropdownMenu'
import { SessionContextMenuItems } from './SessionContextMenuItems'
import { LabelModal } from './LabelModal'
import { useOpenInNativeClient } from './hooks/useOpenInNativeClient'
import { useIsMobile } from '@/hooks/use-mobile'
import {
  isModOnlyHeld,
  useModifierHintsVisible,
} from '@/hooks/useModifierHintsVisible'
import { pushNeedsRemotePicker, useRemotePicker } from '@/hooks/useRemotePicker'
import { useIsTouchDevice } from '@/hooks/use-touch-device'
import { useSwipeBack } from '@/hooks/useSwipeBack'
import {
  MODAL_TERMINAL_PRIMARY_ROW_CLASS,
  MODAL_TERMINAL_SECONDARY_ROW_CLASS,
} from './modal-terminal-layout'
import {
  getStackedBaseBranch,
  resolveStackedOnPr,
} from './worktree-branch-badge'
import { isUnreadSession } from '@/components/unread/unread-utils'

/** Touch devices preload all open sessions of a worktree up to this count. */
const MAX_PRELOADED_SESSIONS = 10

/** Track whether any waiting tabs are off-screen to the left or right */
function useOffScreenWaiting(
  sortedCards: SessionCardData[],
  viewportRef: RefObject<HTMLDivElement | null>
) {
  const [hasLeft, setHasLeft] = useState(false)
  const [hasRight, setHasRight] = useState(false)

  useEffect(() => {
    const viewport = viewportRef.current
    if (!viewport) return

    const waitingIds = sortedCards.flatMap(c =>
      isActionableWaitingStatus(c.status) ? [c.session.id] : []
    )

    if (waitingIds.length === 0) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setHasLeft(false)
      setHasRight(false)
      return
    }

    const check = () => {
      const { scrollLeft, clientWidth } = viewport
      let left = false
      let right = false
      for (const id of waitingIds) {
        const el = viewport.querySelector(
          `[data-session-id="${id}"]`
        ) as HTMLElement | null
        if (!el) continue
        if (el.offsetLeft + el.offsetWidth <= scrollLeft) left = true
        else if (el.offsetLeft >= scrollLeft + clientWidth) right = true
      }
      setHasLeft(left)
      setHasRight(right)
    }

    check()
    viewport.addEventListener('scroll', check, { passive: true })
    const ro = new ResizeObserver(check)
    ro.observe(viewport)
    return () => {
      viewport.removeEventListener('scroll', check)
      ro.disconnect()
    }
  }, [sortedCards, viewportRef])

  return { hasLeft, hasRight }
}

function HeaderPrLink({ worktree }: { worktree: Worktree }) {
  const { data: prStatus } = usePrStatus(worktree.id)
  if (!worktree.pr_url || !worktree.pr_number) return null
  const status =
    prStatus?.display_status ??
    (worktree.cached_pr_status as PrDisplayStatus | undefined)
  const display = status ? getPrStatusDisplay(status) : null

  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button
          type="button"
          onClick={() => openWorktreePr(worktree)}
          className={cn(
            'inline-flex shrink-0 cursor-pointer items-center text-xs font-medium leading-none transition-opacity hover:opacity-70',
            display?.className ?? 'text-muted-foreground'
          )}
        >
          #{worktree.pr_number}
        </button>
      </TooltipTrigger>
      <TooltipContent>
        {display
          ? `${display.label} · PR #${worktree.pr_number}`
          : `PR #${worktree.pr_number}`}
      </TooltipContent>
    </Tooltip>
  )
}

interface SessionChatModalProps {
  worktreeId: string
  worktreePath: string
  worktree: Worktree | null
  project: Project | null
  isOpen: boolean
  onClose: () => void
  onRequestCloseWorktree: () => void
}

export const SessionChatModal = memo(function SessionChatModal({
  worktreeId,
  worktreePath,
  worktree,
  project,
  isOpen,
  onClose,
  onRequestCloseWorktree,
}: SessionChatModalProps) {
  const isMobile = useIsMobile()
  const isTouch = useIsTouchDevice()
  const isServer = !!project?.server
  const zenMode = useUIStore(state => state.zenMode)
  const leftSidebarVisible = useUIStore(state => state.leftSidebarVisible)
  // While the Inbox shows rows, Cmd/Ctrl+1-9 opens them, so the session tab
  // number hints are hidden.
  const inboxHasRows = useProjectsStore(state => state.inboxHasRows)
  const recentShortcutsActive = leftSidebarVisible && inboxHasRows
  const showTabShortcutHints = useModifierHintsVisible(
    isModOnlyHeld,
    isOpen && isNativeApp() && !isMobile && !recentShortcutsActive
  )
  // Left-edge swipe right: on mobile, go back to the worktree list. Elsewhere
  // (tablets, or servers that have no worktree list), open the sidebar
  // without leaving the worktree.
  const swipeGoesBack = isMobile && !isServer
  const swipeOpenSidebar = useCallback(() => {
    useUIStore.getState().setLeftSidebarVisible(true)
  }, [])
  const swipe = useSwipeBack({
    onSwipeBack: swipeGoesBack ? onClose : swipeOpenSidebar,
    enabled: isTouch && isOpen && !leftSidebarVisible,
    animateToEnd: false,
    visualFeedback: true,
  })
  useEffect(() => {
    // Only drag the sidebar in when the swipe opens it.
    if (swipeGoesBack) return
    useUIStore.getState().setLeftSidebarSwipe({
      isDragging: swipe.isSwiping,
      dragOffset: swipe.translateX,
      dragTransition: swipe.transitionStyle,
    })
  }, [swipeGoesBack, swipe.isSwiping, swipe.translateX, swipe.transitionStyle])
  useEffect(() => {
    return () => {
      useUIStore.getState().setLeftSidebarSwipe({
        isDragging: false,
        dragOffset: 0,
        dragTransition: '',
      })
    }
  }, [])
  const { data: sessionsData } = useSessions(
    worktreeId || null,
    worktreePath || null,
    { refetchOnMount: 'always' }
  )
  const sessions = useMemo(
    () => sessionsData?.sessions ?? [],
    [sessionsData?.sessions]
  )
  // Active session from store. The chat can render from this id before the
  // worktree session list arrives. Keep that session in the tab row.
  const activeSessionId = useChatStore(
    state => state.activeSessionIds[worktreeId]
  )
  const activeSessionIsListed =
    !!activeSessionId &&
    sessions.some(session => session.id === activeSessionId)
  const { data: missingActiveSession, isError: missingActiveSessionFailed } =
    useSession(
      activeSessionIsListed ? null : (activeSessionId ?? null),
      worktreeId || null,
      worktreePath || null
    )
  // A deleted session keeps its id in the store (persisted UI state, other
  // clients). Once the list has loaded and the direct lookup fails or returns
  // an archived session, fall back to a listed session.
  const activeSessionGone = isActiveSessionGone(
    !!sessionsData,
    missingActiveSessionFailed,
    missingActiveSession
  )
  const currentSessionId = resolveActiveSessionId({
    current: activeSessionId,
    currentGone: activeSessionGone,
    backendActive: sessionsData?.active_session_id,
    listedIds: sessions.map(session => session.id),
  })
  const tabSessions = useMemo(
    () =>
      sessionsForTabBar(
        sessions,
        activeSessionGone ? null : (missingActiveSession ?? null)
      ),
    [activeSessionGone, missingActiveSession, sessions]
  )
  const showSessionTabs = tabSessions.length > 0 || !!currentSessionId
  const { data: packageScripts = [] } = usePackageScripts(worktreePath, {
    worktreeId,
  })
  const titleBarSlot = useTitleBarSlot(TITLEBAR_BREADCRUMB_SLOT_ID, !isMobile)
  // Desktop: the worktree menu sits next to Settings and the actions on the
  // right side of the window title bar, so the session header row goes away
  const titleBarMenuSlot = useTitleBarSlot(
    TITLEBAR_PROJECT_MENU_SLOT_ID,
    !isMobile && !zenMode
  )
  const titleBarActionsSlot = useTitleBarSlot(
    TITLEBAR_ACTIONS_SLOT_ID,
    !isMobile && !zenMode
  )
  const headerInTitleBar =
    !!titleBarSlot && !!titleBarMenuSlot && !!titleBarActionsSlot
  const mobileGitSlot = useTitleBarSlot(
    TITLEBAR_MOBILE_GIT_SLOT_ID,
    isMobile && !zenMode
  )
  // Horizontal scroll on session tabs
  const modalTabScrollRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const viewport = modalTabScrollRef.current
    if (!viewport) return

    const handleWheel = (e: WheelEvent) => {
      if (e.deltaY !== 0) {
        e.preventDefault()
        viewport.scrollLeft += e.deltaY
      }
    }

    viewport.addEventListener('wheel', handleWheel, { passive: false })
    return () => viewport.removeEventListener('wheel', handleWheel)
  }, [showSessionTabs, zenMode])

  const currentSession =
    tabSessions.find(session => session.id === currentSessionId) ?? null
  // Canonical store state shared with canvas for consistent status derivation.
  const storeState = useCanvasStoreState()
  // Per-session card cache: a store update for one session only recomputes
  // that session's card instead of rescanning every tab's messages.
  const sessionCardDataCache = useMemo(() => createSessionCardDataCache(), [])
  // Compute card data once per session — same derivation as ProjectCanvasView,
  // so canvas badges and modal tab badges stay in sync.
  const cards = useMemo(
    () => tabSessions.map(s => sessionCardDataCache(s, storeState)),
    [sessionCardDataCache, storeState, tabSessions]
  )

  const cardForSession = useCallback(
    (id: string | null | undefined) =>
      id ? (cards.find(c => c.session.id === id) ?? null) : null,
    [cards]
  )

  // Track focused session's status so scroll fires when it changes position
  const currentSessionStatus =
    cardForSession(currentSession?.id)?.status ?? null

  // Auto-scroll active tab into view, including when modal opens or status changes
  useEffect(() => {
    if (!isOpen) return
    if (!currentSessionId) return
    const scrollId = requestAnimationFrame(() => {
      const viewport = modalTabScrollRef.current
      if (!viewport) return
      const activeTab = viewport.querySelector(
        `[data-session-id="${currentSessionId}"]`
      )
      if (activeTab) {
        activeTab.scrollIntoView({
          behavior: 'smooth',
          block: 'nearest',
          inline: 'nearest',
        })
      }
    })
    return () => cancelAnimationFrame(scrollId)
  }, [isOpen, currentSessionId, tabSessions.length, currentSessionStatus])

  // The canvas already loaded the complete worktree and project records. Use
  // that snapshot for the first modal paint instead of issuing another query,
  // which briefly rendered an incomplete header on remote servers.
  const stackedBaseBranch = getStackedBaseBranch(
    worktree?.base_branch,
    worktree?.branch,
    project?.default_branch,
    worktree?.base_remote
  )
  const { data: openPRs } = useGitHubPRs(project?.path ?? null, 'open', {
    ownerId: project?.id,
  })
  const stackedOnPR = resolveStackedOnPr(
    stackedBaseBranch,
    openPRs,
    project?.default_branch
  )
  const isBase = worktree ? isBaseSession(worktree) : false
  const { data: gitStatus } = useGitStatus(worktreeId)
  const isGitSyncing = useIsGitSyncing(worktreeId)
  const behindCount =
    gitStatus?.behind_count ?? worktree?.cached_behind_count ?? 0
  const unpushedCount =
    gitStatus?.unpushed_count ?? worktree?.cached_unpushed_count ?? 0
  const uncommittedAdded =
    gitStatus?.uncommitted_added ?? worktree?.cached_uncommitted_added ?? 0
  const uncommittedRemoved =
    gitStatus?.uncommitted_removed ?? worktree?.cached_uncommitted_removed ?? 0
  const branchDiffAdded =
    gitStatus?.branch_diff_added ?? worktree?.cached_branch_diff_added ?? 0
  const branchDiffRemoved =
    gitStatus?.branch_diff_removed ?? worktree?.cached_branch_diff_removed ?? 0
  const defaultBranch = project?.default_branch ?? 'main'

  const hasSetActiveRef = useRef<string | null>(null)

  // Set active session synchronously before paint
  useLayoutEffect(() => {
    if (
      isOpen &&
      currentSessionId &&
      hasSetActiveRef.current !== currentSessionId
    ) {
      const { setActiveSession } = useChatStore.getState()
      setActiveSession(worktreeId, currentSessionId)
      hasSetActiveRef.current = currentSessionId
    }
  }, [isOpen, currentSessionId, worktreeId])

  // Reset refs when modal closes
  useEffect(() => {
    if (!isOpen) {
      hasSetActiveRef.current = null
    }
  }, [isOpen])

  // Label modal state
  const [labelModalOpen, setLabelModalOpen] = useState(false)
  const [sessionSwitcherOpen, setSessionSwitcherOpen] = useState(false)
  const [labelTargetSessionId, setLabelTargetSessionId] = useState<
    string | null
  >(null)
  const labelSessionId = labelTargetSessionId ?? currentSessionId
  const currentLabel = useChatStore(state =>
    labelSessionId ? (state.sessionLabels[labelSessionId] ?? null) : null
  )
  const namingSessionIds = useChatStore(state => state.namingSessionIds)

  // Rename session state
  const renameSession = useRenameSession()
  const clearSessionHistory = useClearSessionHistory()
  const [renamingSessionId, setRenamingSessionId] = useState<string | null>(
    null
  )
  const [renameValue, setRenameValue] = useState('')
  // Start rename immediately (for double-click)
  const handleStartRenameImmediate = useCallback(
    (sessionId: string, currentName: string) => {
      setRenameValue(currentName)
      setRenamingSessionId(sessionId)
    },
    []
  )
  // Delay rename start so the input renders after the context menu fully closes
  // (Radix restores focus to the trigger on close, which would steal focus from the input)
  const handleStartRename = useCallback(
    (sessionId: string, currentName: string) => {
      setRenameValue(currentName)
      setTimeout(() => setRenamingSessionId(sessionId), 200)
    },
    []
  )

  const handleRenameSubmit = useCallback(
    (sessionId: string) => {
      const newName = renameValue.trim()
      if (
        newName &&
        newName !== tabSessions.find(session => session.id === sessionId)?.name
      ) {
        renameSession.mutate({ worktreeId, worktreePath, sessionId, newName })
      }
      setRenamingSessionId(null)
    },
    [renameValue, worktreeId, worktreePath, renameSession, tabSessions]
  )

  const handleRenameKeyDown = useCallback(
    (e: React.KeyboardEvent, sessionId: string) => {
      if (e.key === 'Enter') {
        e.preventDefault()
        handleRenameSubmit(sessionId)
      } else if (e.key === 'Escape') {
        setRenamingSessionId(null)
      }
    },
    [handleRenameSubmit]
  )

  useEffect(() => {
    if (!isOpen) return

    const handleRenameSessionCommand = (
      e: CustomEvent<{ sessionId?: string }>
    ) => {
      const sessionId = e.detail?.sessionId
      if (!sessionId) return
      const session = tabSessions.find(s => s.id === sessionId)
      if (!session || session.archived_at) return

      setRenameValue(session.name)
      setRenamingSessionId(session.id)
    }

    window.addEventListener(
      'command:rename-session',
      handleRenameSessionCommand as EventListener
    )
    return () =>
      window.removeEventListener(
        'command:rename-session',
        handleRenameSessionCommand as EventListener
      )
  }, [isOpen, tabSessions])

  const renameInputRef = useCallback((node: HTMLInputElement | null) => {
    if (node) {
      node.focus()
      node.select()
    }
  }, [])

  const { mutate: closeSession } = useCloseSession()
  const closeSessions = useCloseSessions()
  const handleDeleteSession = useCallback(
    (sessionId: string) =>
      closeSession({ worktreeId, worktreePath, sessionId }),
    [closeSession, worktreeId, worktreePath]
  )
  const finishedSubSessionsOf = useCallback(
    (sessionId: string) =>
      finishedSubSessionIds(
        sessionId,
        cards,
        card => card.session,
        card => !isSessionBusy(card.status)
      ),
    [cards]
  )

  // Select the visually adjacent session after closing a tab.
  // Uses the sorted tab order (what the user sees) rather than backend storage order.
  // Ref is updated after sortedSessions is computed (below).
  const sortedSessionsRef = useRef<Session[]>([])

  // CMD+W: close the active session tab, or close modal if last tab
  const [closeConfirmOpen, setCloseConfirmOpen] = useState(false)
  const [closeConfirmMode, setCloseConfirmMode] =
    useState<CloseConfirmMode>('session')
  const [closeSubSessionCount, setCloseSubSessionCount] = useState(0)
  const pendingCloseAction = useRef<
    ((options: { closeSubSessions: boolean }) => void) | null
  >(null)

  const executeCloseAction = useCallback(
    (options: { closeSubSessions: boolean }) => {
      pendingCloseAction.current?.(options)
      pendingCloseAction.current = null
      setCloseConfirmOpen(false)
    },
    []
  )

  // Run a close decision. The neighbor is picked when the close runs, after
  // any confirmation, from the tab order at that moment. When the last
  // session closes, the mutation selects the backend-created empty session.
  const applyCloseDecision = useCallback(
    (
      decision: SessionCloseDecision,
      sessionId: string | null,
      subSessionIds: string[] = []
    ) => {
      if (decision === 'noop') return
      if (decision === 'confirm-worktree') {
        setCloseConfirmMode('worktree')
        setCloseSubSessionCount(0)
        pendingCloseAction.current = () => {
          onRequestCloseWorktree()
          onClose()
        }
        setCloseConfirmOpen(true)
        return
      }
      if (!sessionId) return
      const closeTab = ({ closeSubSessions = false } = {}) => {
        const closing = closeSubSessions ? subSessionIds : []
        const { activeSessionIds, setActiveSession } = useChatStore.getState()
        const activeId = activeSessionIds[worktreeId]
        // A sub-session closing with its lead moves the selection like the lead.
        const nextId = selectNeighborAfterClose(
          openSessions(sortedSessionsRef.current)
            .map(s => s.id)
            .filter(id => !closing.includes(id)),
          sessionId,
          activeId && closing.includes(activeId) ? sessionId : activeId
        )
        if (nextId) setActiveSession(worktreeId, nextId)
        if (closing.length > 0) {
          void closeSessions(worktreeId, worktreePath, sessionId, closing)
        } else {
          handleDeleteSession(sessionId)
        }
      }
      if (decision === 'confirm-session') {
        setCloseConfirmMode('session')
        setCloseSubSessionCount(subSessionIds.length)
        pendingCloseAction.current = closeTab
        setCloseConfirmOpen(true)
      } else {
        closeTab()
      }
    },
    [
      closeSessions,
      handleDeleteSession,
      onClose,
      onRequestCloseWorktree,
      worktreeId,
      worktreePath,
    ]
  )

  // Delete a session tab, asking for confirmation first when it has content.
  const removeSessionTab = useCallback(
    (session: Session) => {
      const subSessionIds = finishedSubSessionsOf(session.id)
      const decision = decideSessionClose({
        target: session,
        sessions: tabSessions,
        inputDrafts: useChatStore.getState().inputDrafts,
        onLastSession: 'close-session',
        keepWorktree: isServer || isBase,
        finishedSubSessionCount: subSessionIds.length,
      })
      applyCloseDecision(decision, session.id, subSessionIds)
    },
    [tabSessions, isServer, isBase, applyCloseDecision, finishedSubSessionsOf]
  )

  const handleTabAuxClick = useCallback(
    (e: MouseEvent<HTMLDivElement>, session: Session) => {
      if (e.button !== 1) return
      e.preventDefault()
      e.stopPropagation()
      removeSessionTab(session)
    },
    [removeSessionTab]
  )

  useEffect(() => {
    if (!isOpen) return
    const handler = (e: Event) => {
      e.stopImmediatePropagation()
      const target = currentSessionId
        ? (tabSessions.find(s => s.id === currentSessionId) ?? {
            id: currentSessionId,
          })
        : null
      const subSessionIds = currentSessionId
        ? finishedSubSessionsOf(currentSessionId)
        : []
      const decision = decideSessionClose({
        target,
        sessions: tabSessions,
        inputDrafts: useChatStore.getState().inputDrafts,
        onLastSession: 'close-session',
        keepWorktree: isServer || isBase,
        finishedSubSessionCount: subSessionIds.length,
      })
      applyCloseDecision(decision, currentSessionId, subSessionIds)
    }
    window.addEventListener('close-session-or-worktree', handler, {
      capture: true,
    })
    return () =>
      window.removeEventListener('close-session-or-worktree', handler, {
        capture: true,
      })
  }, [
    isOpen,
    tabSessions,
    currentSessionId,
    applyCloseDecision,
    isServer,
    isBase,
    finishedSubSessionsOf,
  ])

  // Listen for toggle-session-label event (CMD+S)
  useEffect(() => {
    if (!isOpen) return
    const handler = () => {
      setLabelTargetSessionId(null)
      setLabelModalOpen(true)
    }
    window.addEventListener('toggle-session-label', handler)
    return () => window.removeEventListener('toggle-session-label', handler)
  }, [isOpen])

  const handleClose = useCallback(() => {
    // A server has no worktree list to go back to: it stays open until the
    // user picks another project or server.
    if (isServer) return
    onClose()
  }, [isServer, onClose])

  const { data: preferences } = usePreferences()
  const newWorktreeShortcut =
    preferences?.keybindings?.new_worktree ?? DEFAULT_KEYBINDINGS.new_worktree
  const newWorktreeProjectId = project?.id
  const handleNewWorktree = useCallback(() => {
    if (!newWorktreeProjectId) return
    useProjectsStore.getState().selectProject(newWorktreeProjectId)
    useUIStore.getState().setNewWorktreeModalOpen(true)
  }, [newWorktreeProjectId])

  const queryClient = useQueryClient()
  const tabHover = useHoverIntent((sessionId: string) => {
    if (worktreeId && worktreePath) {
      void prefetchSession(queryClient, sessionId, worktreeId, worktreePath)
    }
  })

  // Touch devices (iOS) have no hover intent. Load the other open sessions of
  // the worktree when idle, so a session switch shows no loader. Skip large
  // worktrees, because messages can be large.
  const preloadSessionIds = useMemo(() => {
    if (!isTouch || !isOpen) return ''
    const open = openSessions(sessions)
    if (open.length > MAX_PRELOADED_SESSIONS) return ''
    return open
      .map(session => session.id)
      .filter(id => id !== currentSessionId)
      .join(',')
  }, [currentSessionId, isOpen, isTouch, sessions])
  useEffect(() => {
    if (!preloadSessionIds || !worktreeId || !worktreePath) return
    return preloadWhenIdle(
      preloadSessionIds
        .split(',')
        .map(
          id => () => prefetchSession(queryClient, id, worktreeId, worktreePath)
        )
    )
  }, [preloadSessionIds, queryClient, worktreeId, worktreePath])

  const handleTabClick = useCallback(
    (sessionId: string) => {
      if (renamingSessionId === sessionId) return
      const { setActiveSession } = useChatStore.getState()
      setActiveSession(worktreeId, sessionId)
    },
    [renamingSessionId, worktreeId]
  )

  const handleCreateSession = useCallback(() => {
    useUIStore.getState().openNewSessionModeModal({
      worktreeId,
      worktreePath,
      origin: 'modal',
      intent: 'picker',
    })
  }, [worktreeId, worktreePath])

  /** Mobile header: create a session with the default backend, no picker. */
  const handleCreateDefaultSession = useCallback(() => {
    // In the tap, so iOS opens the keyboard for the new session's input.
    if ((preferences?.default_new_session_kind ?? 'chat') === 'chat') {
      primeKeyboardForChatInput()
    }
    useUIStore.getState().openNewSessionModeModal({
      worktreeId,
      worktreePath,
      origin: 'modal',
      intent: 'default',
    })
  }, [preferences?.default_new_session_kind, worktreeId, worktreePath])

  const handleClearContext = useCallback(() => {
    if (!currentSessionId || clearSessionHistory.isPending) return
    if (useChatStore.getState().isSending(currentSessionId)) {
      toast.info(
        'Wait for the current session to finish before clearing context.'
      )
      return
    }
    clearSessionHistory.mutate(
      {
        worktreeId,
        worktreePath,
        sessionId: currentSessionId,
      },
      {
        onSuccess: () =>
          window.dispatchEvent(new CustomEvent('focus-chat-input')),
      }
    )
  }, [clearSessionHistory, currentSessionId, worktreeId, worktreePath])

  useEffect(() => {
    if (!isOpen) return
    window.addEventListener('clear-session-context', handleClearContext)
    return () =>
      window.removeEventListener('clear-session-context', handleClearContext)
  }, [handleClearContext, isOpen])

  const {
    openInNativeClient: handleOpenInNativeClient,
    isPending: isOpeningInNativeClient,
  } = useOpenInNativeClient(worktreeId, worktreePath)

  useEffect(() => {
    if (!isOpen) return
    const handler = (e: Event) => {
      e.stopImmediatePropagation()
      const intent =
        (e as CustomEvent<{ intent?: 'default' | 'picker' }>).detail?.intent ??
        'picker'
      useUIStore.getState().openNewSessionModeModal({
        worktreeId,
        worktreePath,
        origin: 'modal',
        intent,
      })
    }
    window.addEventListener('create-new-session', handler, { capture: true })
    return () =>
      window.removeEventListener('create-new-session', handler, {
        capture: true,
      })
  }, [isOpen, worktreeId, worktreePath])

  // Keep Code Review first, then most recently updated, with running sessions
  // last. Sub-sessions follow their lead; collapsed ones are not tabs at all,
  // so shortcuts and close neighbors skip them.
  const collapsedLeadSessionIds = useSubSessionStore(
    state => state.collapsedLeadSessionIds
  )
  const visibleTabs = useMemo(
    () =>
      nestUnderLeads(sortSessionCardsForTabs(cards), card => card.session, {
        collapsedLeadIds: collapsedLeadSessionIds,
        isBusy: card => isSessionBusy(card.status),
      }).filter(tab => !tab.hidden),
    [cards, collapsedLeadSessionIds]
  )
  const sortedCards = useMemo(
    () => visibleTabs.map(tab => tab.item),
    [visibleTabs]
  )
  // Running sessions other than the active one share a single last tab.
  const tabRow = useMemo(
    () => groupRunningTabs(visibleTabs, currentSessionId),
    [visibleTabs, currentSessionId]
  )

  // Opening a hidden sub-session (sidebar, Recent, notification) shows it.
  useEffect(() => {
    if (!currentSessionId) return
    if (sortedCards.some(card => card.session.id === currentSessionId)) return
    useSubSessionStore
      .getState()
      .expandLeads(leadIdsOf(currentSessionId, cards, card => card.session))
  }, [cards, currentSessionId, sortedCards])

  const handleToggleLead = useCallback(
    (leadId: string) => {
      const { collapsedLeadSessionIds, toggleLeadCollapsed } =
        useSubSessionStore.getState()
      const hidesActive =
        !collapsedLeadSessionIds.has(leadId) &&
        !!currentSessionId &&
        leadIdsOf(currentSessionId, cards, card => card.session).includes(
          leadId
        )
      if (hidesActive)
        useChatStore.getState().setActiveSession(worktreeId, leadId)
      toggleLeadCollapsed(leadId)
    },
    [cards, currentSessionId, worktreeId]
  )

  const sortedSessions = useMemo(
    () => sortedCards.map(c => c.session),
    [sortedCards]
  )

  // Keep ref in sync for applyCloseDecision (declared above sortedSessions)
  useEffect(() => {
    sortedSessionsRef.current = sortedSessions
  }, [sortedSessions])

  // Off-screen waiting tab indicators
  const { hasLeft: hasWaitingLeft, hasRight: hasWaitingRight } =
    useOffScreenWaiting(sortedCards, modalTabScrollRef)

  const scrollToFirstWaiting = useCallback(
    (direction: 'left' | 'right') => {
      const viewport = modalTabScrollRef.current
      if (!viewport) return
      const { scrollLeft, clientWidth } = viewport
      for (const card of sortedCards) {
        if (!isActionableWaitingStatus(card.status)) continue
        const el = viewport.querySelector(
          `[data-session-id="${card.session.id}"]`
        ) as HTMLElement | null
        if (!el) continue
        const isLeft = el.offsetLeft + el.offsetWidth <= scrollLeft
        const isRight = el.offsetLeft >= scrollLeft + clientWidth
        if (
          (direction === 'left' && isLeft) ||
          (direction === 'right' && isRight)
        ) {
          el.scrollIntoView({
            behavior: 'smooth',
            block: 'nearest',
            inline: 'nearest',
          })
          handleTabClick(card.session.id)
          return
        }
      }
    },
    [sortedCards, handleTabClick]
  )

  // Listen for switch-session events from the global keybinding system (OPT+CMD+LEFT/RIGHT)
  useEffect(() => {
    if (!isOpen || sortedSessions.length <= 1) return

    const handleSwitchSession = (e: Event) => {
      const detail = (e as CustomEvent).detail
      let newIndex: number

      if (detail?.index !== undefined) {
        // CMD+1–9: switch by index directly
        if (detail.index >= sortedSessions.length) return
        newIndex = detail.index
      } else {
        const direction = detail?.direction as 'next' | 'previous'
        if (!direction) return
        const currentIndex = sortedSessions.findIndex(
          s => s.id === currentSessionId
        )
        if (currentIndex === -1) return
        newIndex =
          direction === 'next'
            ? (currentIndex + 1) % sortedSessions.length
            : (currentIndex - 1 + sortedSessions.length) % sortedSessions.length
      }

      const target = sortedSessions[newIndex]
      if (!target) return
      const { setActiveSession } = useChatStore.getState()
      setActiveSession(worktreeId, target.id)
    }

    window.addEventListener('switch-session', handleSwitchSession)
    return () =>
      window.removeEventListener('switch-session', handleSwitchSession)
  }, [isOpen, sortedSessions, currentSessionId, worktreeId])

  const pickRemoteOrRun = useRemotePicker(worktreePath, { worktreeId })

  const handleSync = useCallback(
    (e: React.MouseEvent) => {
      e.stopPropagation()

      const runSync = async (remote?: string) => {
        await performGitSync({
          needsPull: behindCount > 0,
          needsPush: unpushedCount > 0,
          pull: {
            worktreeId,
            worktreePath,
            baseBranch: worktree?.base_branch ?? defaultBranch,
            projectId: project?.id,
            remote: worktree?.base_remote,
          },
          prNumber: worktree?.pr_number,
          pushRemote: remote,
        })
      }

      if (unpushedCount > 0 && pushNeedsRemotePicker(worktree?.pr_number)) {
        pickRemoteOrRun(runSync)
      } else {
        void runSync()
      }
    },
    [
      behindCount,
      unpushedCount,
      worktreeId,
      worktreePath,
      worktree?.base_branch,
      worktree?.base_remote,
      worktree?.pr_number,
      defaultBranch,
      project?.id,
      pickRemoteOrRun,
    ]
  )

  const handleUncommittedDiffClick = useCallback(() => {
    window.dispatchEvent(
      new CustomEvent('open-git-diff', { detail: { type: 'uncommitted' } })
    )
  }, [])

  const handleBranchDiffClick = useCallback(() => {
    window.dispatchEvent(
      new CustomEvent('open-git-diff', { detail: { type: 'branch' } })
    )
  }, [])

  const handlePackageScript = useCallback(
    (script: PackageScript) => {
      useTerminalStore
        .getState()
        .addTerminal(worktreeId, script.command, script.name, {
          commandArgs: script.args,
        })
      useTerminalStore.getState().setModalTerminalOpen(worktreeId, true)
    },
    [worktreeId]
  )

  const handleToggleModalTerminal = useCallback(() => {
    useTerminalStore.getState().toggleModalTerminal(worktreeId)
  }, [worktreeId])

  const handleToggleModalBrowser = useCallback(() => {
    useBrowserStore.getState().toggleModal(worktreeId)
  }, [worktreeId])

  // Close on Escape key
  const onEscapeClose = useEffectEvent((e: KeyboardEvent) => {
    if (e.key !== 'Escape') return
    // CJK IME: Escape cancels the active composition — must not close the
    // modal. keyCode 229 covers Safari/WKWebView (see issue #584 for Enter).
    if (isImeComposingEvent(e)) return
    const target = e.target as HTMLElement
    // Match content slots: Radix Dialog.Portal drops data-slot, so the
    // portal wrappers never carry it in the DOM.
    const portalAncestor = target?.closest?.(
      '[data-slot="dialog-content"], [data-slot="alert-dialog-content"], [data-slot="sheet-content"]'
    )
    const terminalAncestor = target?.closest?.('[data-terminal-root="true"]')
    const { planDialogOpen, gitDiffModalOpen, contextViewerOpen } =
      useUIStore.getState()

    // Don't close if PlanDialog is open — let it handle ESC
    if (planDialogOpen) return
    // Don't close if GitDiffModal is open — let it handle ESC
    if (gitDiffModalOpen) return
    // Don't close if ContextViewerDialog is open — let it handle ESC
    if (contextViewerOpen) return
    // Don't close if CloseWorktreeDialog is open — let it handle ESC
    if (closeConfirmOpen) return
    // Don't close if ESC originated inside a child dialog/sheet portal
    if (portalAncestor) return
    // Don't close if ESC originated inside the pinned terminal
    if (terminalAncestor) return

    // Mark the key as handled: on macOS, WebKit sends an Escape the page
    // did not prevent up the native responder chain, which beeps.
    e.preventDefault()
    handleClose()
  })

  useEffect(() => {
    if (!isOpen) return
    const handleKeyDown = (e: KeyboardEvent) => onEscapeClose(e)
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [isOpen])

  if (!isOpen || !worktreeId) return null

  const titleText = isServer
    ? (project?.name ?? '')
    : isBase
      ? 'Base Session'
      : (worktree?.name ?? 'Worktree')
  const currentTabIndex = Math.max(
    0,
    sortedCards.findIndex(card => card.session.id === currentSessionId)
  )

  // Desktop: the title sits in the window title bar, next to Settings.
  // Mobile: tapping the title opens the session switcher sheet.
  const sessionTitle = (
    <h2
      className={cn(
        'text-sm font-medium min-w-0 truncate',
        !isMobile && !headerInTitleBar && 'flex-1'
      )}
    >
      {project && !isMobile && !isServer && (
        <span className="text-muted-foreground font-normal">
          <button
            type="button"
            className="hover:text-foreground transition-colors cursor-pointer"
            onClick={handleClose}
          >
            {project.name}
          </button>
          <span className="mx-1.5 text-muted-foreground/40">/</span>
        </span>
      )}
      {isMobile ? (
        <button
          type="button"
          className="flex max-w-full min-w-0 items-center gap-1.5 rounded-md py-0.5 active:bg-muted"
          onClick={() => setSessionSwitcherOpen(true)}
          aria-haspopup="dialog"
          data-testid="mobile-session-switcher-trigger"
        >
          <span className="min-w-0 truncate">{titleText}</span>
          {sortedCards.length > 0 && (
            <span className="shrink-0 rounded-full bg-muted px-1.5 text-2xs text-muted-foreground tabular-nums">
              {currentTabIndex + 1}/{sortedCards.length}
            </span>
          )}
          <ChevronDown className="size-3.5 shrink-0 text-muted-foreground" />
        </button>
      ) : (
        titleText
      )}
    </h2>
  )

  const worktreeMenu = !zenMode && worktree && project && (
    <WorktreeDropdownMenu
      worktree={worktree}
      projectId={project.id}
      projectPath={project.path}
      uncommittedAdded={uncommittedAdded}
      uncommittedRemoved={uncommittedRemoved}
      branchDiffAdded={isBase ? 0 : branchDiffAdded}
      branchDiffRemoved={isBase ? 0 : branchDiffRemoved}
      onUncommittedDiffClick={handleUncommittedDiffClick}
      onBranchDiffClick={handleBranchDiffClick}
      onToggleTerminal={handleToggleModalTerminal}
      onToggleBrowser={
        canShowBrowserPane() ? handleToggleModalBrowser : undefined
      }
      packageScripts={packageScripts}
      onRunPackageScript={handlePackageScript}
      serverProject={project.server ? project : null}
      inTitleBar={headerInTitleBar}
      onCloseSession={
        currentSessionId && !isServer
          ? () =>
              // Same flow as CMD+W: confirms non-empty sessions.
              window.dispatchEvent(new Event('close-session-or-worktree'))
          : undefined
      }
    />
  )

  const gitBadges = (
    <>
      {!zenMode && stackedBaseBranch && (
        <span
          className={cn(
            'inline-flex min-w-0 items-center gap-1 rounded border border-border/50 px-1.5 py-0.5 text-2xs font-normal text-muted-foreground',
            isMobile ? 'shrink-0' : 'shrink'
          )}
        >
          <GitBranchPlus className="h-2.5 w-2.5" />
          <span className="max-w-16 sm:max-w-40 truncate">
            {stackedBaseBranch}
          </span>
          {stackedOnPR && (
            <>
              <span className="text-border">·</span>
              <GitPullRequestArrow className="h-2.5 w-2.5" />#
              {stackedOnPR.number}
            </>
          )}
        </span>
      )}
      {!zenMode && worktree && <HeaderPrLink worktree={worktree} />}
      {!zenMode && !mobileGitSlot && (
        <GitStatusBadges
          behindCount={behindCount}
          unpushedCount={unpushedCount}
          // Header shows only uncommitted changes; the branch diff is in the
          // worktree menu. Mobile shows diff counts in the title bar instead
          diffAdded={isMobile ? 0 : uncommittedAdded}
          diffRemoved={isMobile ? 0 : uncommittedRemoved}
          isSyncing={isGitSyncing}
          onSync={handleSync}
          onDiffClick={handleUncommittedDiffClick}
        />
      )}
    </>
  )

  const renderRenameInput = (sessionId: string, className?: string) => (
    <input
      ref={renameInputRef}
      type="text"
      value={renameValue}
      onChange={e => setRenameValue(e.target.value)}
      onBlur={() => handleRenameSubmit(sessionId)}
      onKeyDown={e => handleRenameKeyDown(e, sessionId)}
      onPointerDown={e => e.stopPropagation()}
      onClick={e => e.stopPropagation()}
      aria-label="Rename session"
      className={cn(
        'w-full min-w-0 bg-transparent text-base outline-none',
        className
      )}
    />
  )

  const renderSessionMenuItems = (session: Session) => (
    <SessionContextMenuItems
      session={session}
      hasLabel={!!useChatStore.getState().sessionLabels[session.id]}
      resumeCommand={getResumeCommand(session)}
      nativeClientPending={isOpeningInNativeClient}
      onRename={() => handleStartRename(session.id, session.name)}
      onToggleLabel={() => {
        setLabelTargetSessionId(session.id)
        setLabelModalOpen(true)
      }}
      onOpenInNativeClient={() => handleOpenInNativeClient(session)}
      onReconnect={() => void reconnectNativeCliSession(session, worktreeId)}
      onDelete={() => removeSessionTab(session)}
    />
  )

  return (
    <>
      <div
        key={worktreeId}
        ref={isTouch ? swipe.containerRef : undefined}
        className={cn(
          'absolute inset-0 z-10 flex min-w-0 overflow-hidden bg-background',
          !isMobile && 'pb-2'
        )}
        data-testid="session-chat-modal-swipe"
      >
        {isMobile && swipe.isSwiping && (
          <div
            className="pointer-events-none absolute top-1/2 z-[60] flex -translate-y-1/2 items-center justify-center"
            style={{ left: swipe.translateX - 8 }}
            data-testid="mobile-sidebar-swipe-indicator"
          >
            <div
              className="rounded-full bg-muted-foreground/30 transition-transform"
              style={{
                width: 8 + swipe.progress * 24,
                height: 8 + swipe.progress * 24,
                opacity: 0.3 + swipe.progress * 0.7,
              }}
            />
          </div>
        )}
        <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
          {mobileGitSlot &&
            createPortal(
              <GitStatusBadges
                behindCount={behindCount}
                unpushedCount={unpushedCount}
                diffAdded={0}
                diffRemoved={0}
                isSyncing={isGitSyncing}
                onSync={handleSync}
                onDiffClick={handleUncommittedDiffClick}
              />,
              mobileGitSlot
            )}
          {!zenMode &&
            headerInTitleBar &&
            titleBarSlot &&
            titleBarMenuSlot &&
            titleBarActionsSlot && (
              <>
                {createPortal(
                  <div className="flex min-w-0 items-center gap-2">
                    {sessionTitle}
                    {gitBadges}
                  </div>,
                  titleBarSlot
                )}
                {createPortal(worktreeMenu, titleBarMenuSlot)}
                {createPortal(
                  <>
                    {isNativeApp() && project && !isServer && (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label="New worktree"
                            className="rounded-none text-foreground/70 hover:text-foreground"
                            onClick={handleNewWorktree}
                          >
                            <Plus className="size-3.5" />
                          </Button>
                        </TooltipTrigger>
                        <TooltipContent>
                          New worktree{' '}
                          {newWorktreeShortcut && (
                            <Kbd className="ml-1">
                              {formatShortcutDisplay(newWorktreeShortcut)}
                            </Kbd>
                          )}
                        </TooltipContent>
                      </Tooltip>
                    )}
                    {currentSessionId && !project?.server && (
                      <TerminalMagicButton sessionId={currentSessionId} />
                    )}
                    {currentSessionId && (
                      <DevToolsDropdown
                        sessionId={currentSessionId}
                        worktreeId={worktreeId}
                        worktreePath={worktreePath}
                        session={currentSession}
                      />
                    )}
                    {!isServer && (
                      <Tooltip>
                        <TooltipTrigger asChild>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label="Close"
                            className="rounded-none text-foreground/70 hover:text-foreground"
                            onClick={handleClose}
                          >
                            <X className="size-3.5" />
                          </Button>
                        </TooltipTrigger>
                        <TooltipContent>Close</TooltipContent>
                      </Tooltip>
                    )}
                  </>,
                  titleBarActionsSlot
                )}
              </>
            )}
          {!zenMode && !headerInTitleBar && (
            <div className="shrink-0 sm:text-left">
              <div
                className={cn(
                  // Container queries: the modal is narrower than the window
                  // when side panels are open, so buttons hide by header width.
                  '@container/header flex items-center justify-between gap-2 px-4 py-2',
                  MODAL_TERMINAL_PRIMARY_ROW_CLASS
                )}
              >
                <div
                  className={cn(
                    'flex items-center gap-2 min-w-0',
                    isMobile && 'flex-1'
                  )}
                >
                  {/* Menu sits right after the title; git badges follow it. On mobile the title keeps priority and git badges hide when they do not fit */}
                  <div
                    className={cn(
                      isMobile ? 'flex min-w-0 items-center gap-2' : 'contents'
                    )}
                  >
                    {sessionTitle}
                    {worktreeMenu}
                  </div>
                  {isMobile ? (
                    // Mobile: badges wrap onto a clipped second line when they
                    // do not fit, so they hide instead of squeezing the title.
                    // The zero-width spacer keeps the first line occupied.
                    <div className="flex h-6 min-w-0 flex-1 flex-wrap content-start items-center gap-2 overflow-hidden">
                      <span aria-hidden className="h-6 w-0 -mr-2" />
                      {gitBadges}
                    </div>
                  ) : (
                    <div className="hidden shrink-0 items-center gap-2 @xl/header:flex">
                      {gitBadges}
                    </div>
                  )}
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  {isMobile && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className={raisedToolbar}
                      onClick={handleCreateDefaultSession}
                      data-testid="mobile-new-session"
                    >
                      <Plus className="h-3.5 w-3.5" />
                      New session
                    </Button>
                  )}
                  {!zenMode && (
                    <>
                      {currentSessionId && !project?.server && (
                        <TerminalMagicButton sessionId={currentSessionId} />
                      )}
                      {/* Desktop: secondary tools that are not in the menu */}
                      <div className="hidden items-center gap-1 @3xl/header:flex">
                        {currentSessionId && (
                          <DevToolsDropdown
                            sessionId={currentSessionId}
                            worktreeId={worktreeId}
                            worktreePath={worktreePath}
                            session={currentSession}
                          />
                        )}
                      </div>
                      {!isServer && (
                        <ModalCloseButton
                          onClick={handleClose}
                          className={cn(
                            isMobile &&
                              'text-muted-foreground hover:text-foreground'
                          )}
                        />
                      )}
                    </>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* Session tabs — hidden in zen mode for an immersive chat surface */}
          {!zenMode && showSessionTabs && (
            <div
              className={cn(
                'relative flex shrink-0 items-start gap-0.5 border-b border-border/20 pr-4',
                MODAL_TERMINAL_SECONDARY_ROW_CLASS
              )}
            >
              {hasWaitingLeft && (
                <button
                  type="button"
                  onClick={() => scrollToFirstWaiting('left')}
                  className="absolute left-0 top-0 bottom-0 w-1 bg-warning animate-blink rounded-r z-10 cursor-pointer"
                  aria-label="Scroll to waiting session"
                />
              )}
              {hasWaitingRight && (
                <button
                  type="button"
                  onClick={() => scrollToFirstWaiting('right')}
                  className="absolute right-0 top-0 bottom-0 w-1 bg-warning animate-blink rounded-l z-10 cursor-pointer"
                  aria-label="Scroll to waiting session"
                />
              )}
              <ScrollArea
                className="min-w-0 flex-1 sm:flex-initial"
                viewportClassName="overflow-x-auto overflow-y-hidden overscroll-x-contain overscroll-y-none touch-pan-x scrollbar-hide [-webkit-overflow-scrolling:touch]"
                viewportRef={modalTabScrollRef}
              >
                <div
                  role="tablist"
                  aria-label="Sessions"
                  className="flex min-w-max items-center gap-0 py-0 px-0"
                >
                  {tabRow.tabs.map(tab => {
                    // Shortcut hints follow mod+N, which counts every tab.
                    const idx = visibleTabs.indexOf(tab)
                    const card = tab.item
                    const session = card.session
                    const isActive = session.id === currentSessionId
                    const status = card.status
                    const config = statusConfig[status]
                    const isGeneratingName =
                      namingSessionIds[session.id] ?? false
                    return (
                      <ContextMenu key={session.id}>
                        <ContextMenuTrigger asChild>
                          {/* Mouse handlers catch events from the tab button
                              and the empty space around it. */}
                          <div
                            data-session-id={session.id}
                            role="presentation"
                            onClick={() => handleTabClick(session.id)}
                            onPointerEnter={() => tabHover.start(session.id)}
                            onPointerLeave={tabHover.cancel}
                            onAuxClick={e => handleTabAuxClick(e, session)}
                            onDoubleClick={() =>
                              handleStartRenameImmediate(
                                session.id,
                                session.name
                              )
                            }
                            className={cn(
                              'group/tab relative flex shrink-0 items-center gap-1.5 border-r border-border/20 px-3 py-1.5 text-xs transition-colors whitespace-nowrap cursor-pointer',
                              isActive
                                ? 'bg-muted text-foreground after:absolute after:inset-x-0 after:bottom-0 after:h-0.5 after:bg-primary'
                                : 'text-muted-foreground hover:text-foreground hover:bg-muted/50',
                              !isActive &&
                                !isActionableWaitingStatus(status) &&
                                isUnreadSession(session) &&
                                'bg-muted/60 text-foreground/90 hover:bg-muted/80',
                              isActionableWaitingStatus(status) &&
                                'bg-warning/10 text-warning border-warning hover:bg-warning/20 hover:text-warning'
                            )}
                          >
                            {tab.depth > 0 && (
                              <span
                                aria-hidden="true"
                                className={cn(
                                  'h-3 shrink-0 border-l border-border',
                                  tab.depth > 1 && 'ml-1.5'
                                )}
                              />
                            )}
                            <StatusIndicator
                              status={config.indicatorStatus}
                              shape={config.indicatorShape}
                              label={config.label}
                              className="h-1.5 w-1.5"
                            />
                            {/* Portaled hint below the tab, so the tab
                                layout does not shift while mod is held. */}
                            {idx < 9 && (
                              <Tooltip open={showTabShortcutHints}>
                                <TooltipTrigger asChild>
                                  <span
                                    aria-hidden="true"
                                    className="pointer-events-none absolute inset-0"
                                  />
                                </TooltipTrigger>
                                <TooltipContent
                                  side="bottom"
                                  hideWhenDetached
                                  className="px-1.5 py-0.5 text-2xs font-medium tabular-nums"
                                >
                                  {formatShortcutDisplay(`mod+${idx + 1}`)}
                                </TooltipContent>
                              </Tooltip>
                            )}
                            {renamingSessionId === session.id ? (
                              renderRenameInput(session.id, 'md:text-xs')
                            ) : (
                              <Tooltip>
                                <TooltipTrigger asChild>
                                  <button
                                    type="button"
                                    role="tab"
                                    aria-selected={isActive}
                                    className="flex max-w-48 items-center gap-1.5 truncate rounded-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                                  >
                                    <span className="truncate">
                                      {isGeneratingName
                                        ? 'Generating…'
                                        : session.name}
                                    </span>
                                  </button>
                                </TooltipTrigger>
                                <TooltipContent side="bottom">
                                  {isGeneratingName
                                    ? 'Generating session name…'
                                    : session.name}
                                </TooltipContent>
                              </Tooltip>
                            )}
                            {tab.collapsible &&
                              renamingSessionId !== session.id && (
                                <button
                                  type="button"
                                  aria-label={
                                    tab.collapsed
                                      ? 'Show sub-sessions'
                                      : 'Hide sub-sessions'
                                  }
                                  aria-expanded={!tab.collapsed}
                                  className={cn(
                                    'flex size-4 shrink-0 items-center justify-center rounded transition-opacity hover:!opacity-100 hover:bg-accent-foreground/10',
                                    tab.collapsed
                                      ? 'opacity-60'
                                      : 'opacity-60 sm:opacity-0 sm:group-hover/tab:opacity-50'
                                  )}
                                  onClick={e => {
                                    e.stopPropagation()
                                    handleToggleLead(session.id)
                                  }}
                                  onDoubleClick={e => e.stopPropagation()}
                                >
                                  <DisclosureChevron
                                    open={!tab.collapsed}
                                    className="size-3"
                                  />
                                </button>
                              )}
                            {renamingSessionId !== session.id && (
                              <DismissButton
                                tooltip={'Remove session'}
                                onClick={e => {
                                  e.stopPropagation()
                                  removeSessionTab(session)
                                }}
                                className="ml-0.5 opacity-60 sm:opacity-0 sm:group-hover/tab:opacity-60 hover:!opacity-100"
                                size="xs"
                              />
                            )}
                          </div>
                        </ContextMenuTrigger>
                        <ContextMenuContent className="w-64">
                          {renderSessionMenuItems(session)}
                        </ContextMenuContent>
                      </ContextMenu>
                    )
                  })}
                  {tabRow.running.length > 0 && (
                    <RunningSessionsTab
                      cards={tabRow.running.map(tab => tab.item)}
                      onSelect={handleTabClick}
                    />
                  )}
                </div>
                <ScrollBar orientation="horizontal" className="h-1" />
              </ScrollArea>
              <Tooltip>
                <TooltipTrigger asChild>
                  <Button
                    variant="ghost"
                    size="sm"
                    className={cn(
                      'shrink-0 p-0',
                      isMobile
                        ? 'h-7 w-7 text-muted-foreground hover:text-foreground'
                        : 'h-6 w-6'
                    )}
                    onClick={handleCreateSession}
                    aria-label="New session"
                  >
                    <Plus className={isMobile ? 'size-4' : 'h-3 w-3'} />
                  </Button>
                </TooltipTrigger>
                <TooltipContent>New session</TooltipContent>
              </Tooltip>
            </div>
          )}

          <div className="relative min-h-0 flex-1 overflow-hidden">
            {currentSessionId ? (
              <div className="absolute inset-0 z-20 min-h-0 min-w-0">
                <ChatWindow
                  key={currentSessionId}
                  isModal
                  worktreeId={worktreeId}
                  worktreePath={worktreePath}
                />
              </div>
            ) : (
              <div className="flex h-full flex-col items-center justify-center gap-3 px-6 text-center">
                <p className="text-sm text-muted-foreground">
                  {sessionsData
                    ? 'No sessions yet. Create one to start chatting.'
                    : 'Loading sessions…'}
                </p>
                {sessionsData && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className={raisedToolbar}
                    onClick={handleCreateSession}
                  >
                    <Plus className="h-3.5 w-3.5" />
                    New session
                  </Button>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
      {isMobile && (
        <MobileSessionSwitcherSheet
          open={sessionSwitcherOpen}
          onOpenChange={setSessionSwitcherOpen}
          title={titleText}
          cards={sortedCards}
          currentSessionId={currentSessionId ?? null}
          onSelect={handleTabClick}
          onCreate={handleCreateDefaultSession}
        />
      )}
      <LabelModal
        isOpen={labelModalOpen}
        onClose={() => {
          setLabelModalOpen(false)
          setLabelTargetSessionId(null)
        }}
        sessionId={labelSessionId}
        currentLabel={currentLabel}
      />

      <CloseWorktreeDialog
        open={closeConfirmOpen}
        onOpenChange={setCloseConfirmOpen}
        onConfirm={executeCloseAction}
        branchName={worktree?.branch}
        mode={closeConfirmMode}
        worktree={worktree ?? undefined}
        finishedSubSessionCount={
          closeConfirmMode === 'session' ? closeSubSessionCount : 0
        }
      />
    </>
  )
})
