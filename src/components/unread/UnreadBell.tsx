import { useState, useMemo, useCallback, useEffect, useRef } from 'react'
import {
  BellDot,
  Loader2,
  CheckCircle2,
  AlertTriangle,
  CirclePause,
  HelpCircle,
  FileText,
} from '@/components/icons/reicon'
import {
  Popover,
  PopoverTrigger,
  PopoverContent,
} from '@/components/ui/popover'
import { Kbd } from '@/components/ui/kbd'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'
import { invoke, invokeForServer } from '@/lib/transport'
import {
  patchRecentSession,
  refreshRecentWorktrees,
} from '@/lib/recent-worktree-cache'
import { parseServerResourceKey } from '@/lib/server-resource'
import { useQueryClient } from '@tanstack/react-query'
import { chatQueryKeys, useUnreadSessions } from '@/services/chat'
import { usePreferences } from '@/services/preferences'
import { useProjectsStore } from '@/store/projects-store'
import { useChatStore } from '@/store/chat-store'
import { useUIStore } from '@/store/ui-store'
import { useUnreadCount } from './useUnreadCount'
import { formatShortcutDisplay } from '@/types/keybindings'
import type { Session } from '@/types/chat'
import { useIsMobile } from '@/hooks/use-mobile'
import { isNativeApp } from '@/lib/environment'
import { isUnreadSession } from './unread-utils'
import { isSessionCurrentlyViewed } from '@/lib/session-notifications'
import { isWindowActive, onWindowActivated } from '@/lib/native-window'

function formatRelativeTime(timestamp: number): string {
  const ms = timestamp < 1_000_000_000_000 ? timestamp * 1000 : timestamp
  const diffMs = Date.now() - ms
  if (diffMs < 0) return 'just now'
  const minuteMs = 60_000
  const hourMs = 60 * minuteMs
  const dayMs = 24 * hourMs
  if (diffMs < hourMs)
    return `${Math.max(1, Math.floor(diffMs / minuteMs))}m ago`
  if (diffMs < dayMs) return `${Math.floor(diffMs / hourMs)}h ago`
  return `${Math.floor(diffMs / dayMs)}d ago`
}

const UNREAD_LIST_QUERY_KEY = ['all-sessions', 'unread']

interface UnreadItem {
  session: Session
  projectId: string
  projectName: string
  worktreeId: string
  worktreeName: string
  worktreePath: string
  serverId?: string
  serverName?: string
}

function getSessionStatus(session: Session, isSending: boolean) {
  // Prefer specific actionable reasons over generic waiting (matches canvas)
  const hasCodexPermission =
    (session.pending_codex_permission_requests?.length ?? 0) > 0 ||
    (session.pending_opencode_permission_requests?.length ?? 0) > 0 ||
    (session.pending_permission_denials?.length ?? 0) > 0
  const hasCodexCommand =
    (session.pending_codex_command_approval_requests?.length ?? 0) > 0
  const hasCodexUserInput =
    (session.pending_codex_user_input_requests?.length ?? 0) > 0
  const hasCodexMcp =
    (session.pending_codex_mcp_elicitation_requests?.length ?? 0) > 0
  const hasCodexTool =
    (session.pending_codex_dynamic_tool_call_requests?.length ?? 0) > 0

  if (hasCodexPermission) {
    return {
      icon: AlertTriangle,
      label: 'Permission required',
      className: 'text-warning',
    }
  }
  if (hasCodexCommand) {
    return {
      icon: AlertTriangle,
      label: 'Command approval required',
      className: 'text-warning',
    }
  }
  if (hasCodexTool) {
    return {
      icon: AlertTriangle,
      label: 'Tool approval required',
      className: 'text-warning',
    }
  }
  if (hasCodexMcp) {
    return {
      icon: HelpCircle,
      label: 'MCP input required',
      className: 'text-warning',
    }
  }
  if (hasCodexUserInput) {
    return {
      icon: HelpCircle,
      label: 'Input required',
      className: 'text-warning',
    }
  }
  if (isSending) {
    return {
      icon: Loader2,
      label: 'Running',
      className: 'text-foreground animate-spin dark:text-success',
    }
  }
  if (session.waiting_for_input) {
    const isPlan = session.waiting_for_input_type === 'plan'
    return {
      icon: isPlan ? FileText : HelpCircle,
      label: isPlan ? 'Plan approval required' : 'Input required',
      className: 'text-warning',
    }
  }
  if (session.scheduled_wakeup) {
    return {
      icon: CirclePause,
      label: 'Scheduled',
      className: 'text-info',
    }
  }
  const config: Record<
    string,
    { icon: typeof CheckCircle2; label: string; className: string }
  > = {
    completed: {
      icon: CheckCircle2,
      label: 'Completed',
      className: 'text-success',
    },
    cancelled: {
      icon: CirclePause,
      label: 'Cancelled',
      className: 'text-muted-foreground',
    },
    crashed: {
      icon: AlertTriangle,
      label: 'Crashed',
      className: 'text-destructive',
    },
  }
  if (session.last_run_status && config[session.last_run_status]) {
    return config[session.last_run_status]
  }
  return null
}

export function UnreadBell() {
  const [open, setOpen] = useState(false)
  const [focusedIndex, setFocusedIndex] = useState(-1)
  const [snapshotItems, setSnapshotItems] = useState<UnreadItem[] | null>(null)
  const contentRef = useRef<HTMLDivElement>(null)
  const isMobile = useIsMobile()
  const showDesktopKeyboardAffordances = isNativeApp() && !isMobile
  const queryClient = useQueryClient()
  const unreadCount = useUnreadCount()
  const { data: preferences } = usePreferences()
  const animationEnabled =
    preferences?.finished_session_animation_enabled ?? true
  // Keep the unread list warm while the badge shows, so opening the popover
  // renders rows at once instead of waiting for every server to answer.
  const {
    data: allSessions,
    isLoading,
    isFetching,
  } = useUnreadSessions(open || unreadCount > 0)
  const sendingSessionIds = useChatStore(state => state.sendingSessionIds)
  // Listen for command palette event to open the popover
  useEffect(() => {
    const handler = () => setOpen(true)
    window.addEventListener('command:open-unread-sessions', handler)
    return () =>
      window.removeEventListener('command:open-unread-sessions', handler)
  }, [])

  // Refresh the count and the list each time the popover opens. Cached rows
  // show meanwhile; cancelRefetch: false keeps an in-flight fetch going.
  useEffect(() => {
    if (open) {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.unreadSessionCount(),
      })
      void queryClient.refetchQueries(
        { queryKey: UNREAD_LIST_QUERY_KEY },
        { cancelRefetch: false }
      )
      setFocusedIndex(0)
    }
  }, [open, queryClient])

  // The badge count polls every server; refresh the warm list when it changes.
  useEffect(() => {
    if (unreadCount > 0) {
      void queryClient.refetchQueries(
        { queryKey: UNREAD_LIST_QUERY_KEY },
        { cancelRefetch: false }
      )
    }
  }, [unreadCount, queryClient])

  // Invalidate when any session is opened (so the count stays fresh)
  useEffect(() => {
    const handler = () => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.unreadSessionCount(),
      })
      queryClient.invalidateQueries({ queryKey: ['all-sessions'] })
    }
    window.addEventListener('session-opened', handler)
    return () => window.removeEventListener('session-opened', handler)
  }, [queryClient])

  // Clear snapshot when popover fully closes
  useEffect(() => {
    if (!open) setSnapshotItems(null)
  }, [open])

  // Prune deleted sessions from the open snapshot. A session removed from the
  // live ['all-sessions'] data (closed/worktree deleted) is dropped,
  // while a row that merely flipped status stays present in `entries` — so this
  // does not reintroduce the mid-interaction yank the snapshot prevents.
  useEffect(() => {
    if (!open || !allSessions) return
    const liveIds = new Set(
      allSessions.entries.flatMap(e => e.sessions.map(s => s.id))
    )
    setSnapshotItems(prev =>
      prev ? prev.filter(item => liveIds.has(item.session.id)) : prev
    )
    // snapshotItems intentionally omitted to avoid a self-triggering loop.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [allSessions, open])

  const unreadItems = useMemo((): UnreadItem[] => {
    if (!allSessions) return []
    const results: UnreadItem[] = []
    for (const entry of allSessions.entries) {
      for (const session of entry.sessions) {
        if (isUnreadSession(session)) {
          results.push({
            session,
            projectId: entry.project_id,
            projectName: entry.project_name,
            worktreeId: entry.worktree_id,
            worktreeName: entry.worktree_name,
            worktreePath: entry.worktree_path,
            serverId: entry.serverId,
            serverName: entry.serverName,
          })
        }
      }
    }
    return results.sort((a, b) => b.session.updated_at - a.session.updated_at)
  }, [allSessions])

  // Freeze the list only after the open refetch is done. A snapshot of cached
  // rows can hold sessions read elsewhere; pruning them leaves an empty list.
  // A separate query supplies the badge count, so also wait until it agrees.
  useEffect(() => {
    if (
      !open ||
      !allSessions ||
      isFetching ||
      unreadItems.length === 0 ||
      unreadItems.length !== unreadCount
    )
      return
    setSnapshotItems(prev => prev ?? unreadItems)
  }, [allSessions, isFetching, open, unreadCount, unreadItems])

  // Items rendered inside the popover. While open, prefer the snapshot taken at
  // open time so a queued prompt restarting a session (status flip → unread=false)
  // does not yank items out from under the user mid-interaction.
  const displayItems = open && snapshotItems ? snapshotItems : unreadItems

  const markSessionsReadOptimistically = useCallback(
    (sessionIds: string[]) => {
      const now = Math.floor(Date.now() / 1000)
      const sessionIdSet = new Set(sessionIds)
      for (const id of sessionIds) {
        patchRecentSession(queryClient, id, { last_opened_at: now })
      }
      queryClient.setQueriesData({ queryKey: ['all-sessions'] }, old => {
        if (!old) return old
        const data = old as { entries?: { sessions?: Session[] }[] }
        if (!data.entries) return old
        return {
          ...data,
          entries: data.entries.map(entry => ({
            ...entry,
            sessions: (entry.sessions ?? []).map(session =>
              sessionIdSet.has(session.id)
                ? { ...session, last_opened_at: now }
                : session
            ),
          })),
        }
      })
    },
    [queryClient]
  )

  const markSessionsOpened = useCallback(
    async (items: UnreadItem[]) => {
      const uniqueItems = items.filter(
        (item, index) =>
          item.session.id &&
          items.findIndex(other => other.session.id === item.session.id) ===
            index
      )
      const ids = uniqueItems.map(item => item.session.id)
      if (ids.length === 0) return

      const idSet = new Set(ids)
      setSnapshotItems(prev =>
        prev ? prev.filter(item => !idSet.has(item.session.id)) : prev
      )
      markSessionsReadOptimistically(ids)

      try {
        const groups = new Map<string, UnreadItem[]>()
        for (const item of uniqueItems) {
          const serverId = item.serverId ?? ''
          groups.set(serverId, [...(groups.get(serverId) ?? []), item])
        }
        await Promise.all(
          [...groups].map(async ([serverId, serverItems]) => {
            const resourceIds = serverItems.map(item => {
              const parsed = parseServerResourceKey(item.session.id)
              return parsed?.serverId === serverId
                ? parsed.resourceId
                : item.session.id
            })
            const command =
              resourceIds.length === 1
                ? 'set_session_last_opened'
                : 'set_sessions_last_opened_bulk'
            const args =
              resourceIds.length === 1
                ? { sessionId: resourceIds[0] }
                : { sessionIds: resourceIds }
            if (serverId) {
              await invokeForServer(serverId, command, args)
            } else {
              await invoke(command, args)
            }
          })
        )
      } catch {
        // Cache invalidation below will reconcile optimistic state.
      } finally {
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.unreadSessionCount(),
        })
        queryClient.invalidateQueries({ queryKey: ['all-sessions'] })
        refreshRecentWorktrees(queryClient)
        window.dispatchEvent(
          new CustomEvent('session-opened', { detail: { sessionIds: ids } })
        )
      }
    },
    [markSessionsReadOptimistically, queryClient]
  )

  // A finished session that is open on screen is already seen. Its row can
  // still turn up when the session is saved again after the run's read mark
  // (or the run ended while the window had no focus), so mark it read here.
  useEffect(() => {
    const markViewedRead = () => {
      if (!isWindowActive()) return
      const viewed = unreadItems.filter(item =>
        isSessionCurrentlyViewed(item.session.id)
      )
      if (viewed.length > 0) void markSessionsOpened(viewed)
    }
    markViewedRead()
    return onWindowActivated(markViewedRead)
  }, [unreadItems, markSessionsOpened])

  const handleMarkAllRead = useCallback(async () => {
    await markSessionsOpened(displayItems)
  }, [displayItems, markSessionsOpened])

  const handleMarkOneRead = useCallback(
    async (item: UnreadItem) => {
      await markSessionsOpened([item])
      // Adjust focus: stay at same index or move up if at end
      setFocusedIndex(i => {
        const newTotal = displayItems.length - 1
        if (newTotal <= 0) return -1
        return Math.min(i, newTotal - 1)
      })
    },
    [displayItems.length, markSessionsOpened]
  )

  const handleSelect = useCallback(
    (item: UnreadItem) => {
      const { selectedProjectId, selectProject } = useProjectsStore.getState()
      const { setActiveSession, clearActiveWorktree, setLastOpenedForProject } =
        useChatStore.getState()

      if (selectedProjectId !== item.projectId) {
        selectProject(item.projectId)
      }

      // Navigate to ProjectCanvasView (no-op if already there)
      clearActiveWorktree()
      setActiveSession(item.worktreeId, item.session.id, {
        markOpened: false,
      })
      setLastOpenedForProject(item.projectId, item.worktreeId, item.session.id)

      // Queue auto-open via store so it survives lazy-mount + Suspense + remount.
      // ProjectCanvasView consumes pendingAutoOpenSessionIds in its own effect.
      const ui = useUIStore.getState()
      ui.markWorktreeForAutoOpenSession(item.worktreeId, item.session.id)

      // Mark read AFTER auto-open is queued so unreadCount->0 unmount can't race
      // the modal-open path. Bell popover closes via the unreadCount===0 check.
      void markSessionsOpened([item])
      setOpen(false)
    },
    [markSessionsOpened]
  )

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      const total = displayItems.length
      if (!total) return

      switch (e.key) {
        case 'ArrowDown':
          e.preventDefault()
          setFocusedIndex(i => (i < 0 ? 0 : Math.min(i + 1, total - 1)))
          break
        case 'ArrowUp':
          e.preventDefault()
          setFocusedIndex(i => (i < 0 ? 0 : Math.max(i - 1, 0)))
          break
        case 'Enter':
          e.preventDefault()
          if (focusedIndex >= 0 && displayItems[focusedIndex]) {
            handleSelect(displayItems[focusedIndex])
          }
          break
        case 'Backspace':
        case 'r':
        case 'R':
          if (!showDesktopKeyboardAffordances) break
          e.preventDefault()
          if (focusedIndex >= 0 && displayItems[focusedIndex]) {
            handleMarkOneRead(displayItems[focusedIndex])
          }
          break
      }
    },
    [
      displayItems,
      focusedIndex,
      handleSelect,
      handleMarkOneRead,
      showDesktopKeyboardAffordances,
    ]
  )

  // Scroll focused item into view
  useEffect(() => {
    if (focusedIndex < 0) return
    document
      .querySelector(`[data-unread-index="${focusedIndex}"]`)
      ?.scrollIntoView({ block: 'nearest' })
  }, [focusedIndex])

  // Keep trigger mounted while popover is open so a queued prompt restarting a
  // session mid-interaction can't yank the trigger out and detach the popover.
  if (unreadCount === 0 && !open) return null

  // Display count: prefer snapshot length while popover is open so the trigger
  // label matches what's actually shown inside the popover (and stays > 0 after
  // a status flip, until the user dismisses).
  const displayCount =
    open && snapshotItems ? snapshotItems.length : unreadCount
  const triggerLabel = `${displayCount} finished ${displayCount === 1 ? 'session' : 'sessions'}`

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <div>
          <Tooltip>
            <TooltipTrigger asChild>
              <button
                type="button"
                aria-label={triggerLabel}
                className="relative z-[1] flex items-center gap-1 truncate rounded-md bg-background px-1.5 text-sm font-medium text-warning cursor-pointer"
              >
                <BellDot
                  className={cn(
                    'h-3.5 w-3.5 shrink-0',
                    animationEnabled &&
                      'animate-[bell-ring_2s_ease-in-out_infinite]'
                  )}
                />
                {displayCount}
                {showDesktopKeyboardAffordances && (
                  <Kbd modHint className="ml-1">
                    {formatShortcutDisplay('mod+shift+f')}
                  </Kbd>
                )}
              </button>
            </TooltipTrigger>
            <TooltipContent>{triggerLabel}</TooltipContent>
          </Tooltip>
        </div>
      </PopoverTrigger>
      <PopoverContent
        ref={contentRef}
        align="end"
        sideOffset={6}
        collisionPadding={16}
        className={cn(
          'p-0',
          isMobile ? 'w-[calc(100vw-2rem)]' : 'w-[min(440px,calc(100vw-2rem))]'
        )}
        tabIndex={-1}
        onKeyDown={handleKeyDown}
        onOpenAutoFocus={e => {
          e.preventDefault()
          contentRef.current?.focus()
        }}
      >
        {/* Mark all read */}
        {displayItems.length > 0 && (
          <div className="flex items-center justify-end px-3 py-1.5 border-b">
            <button
              type="button"
              onClick={handleMarkAllRead}
              className="text-xs text-muted-foreground hover:text-foreground transition-colors cursor-pointer"
            >
              Mark all read
            </button>
          </div>
        )}

        {isLoading ||
        (isFetching && snapshotItems === null && unreadItems.length === 0) ? (
          <div className="flex items-center justify-center py-6">
            <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />
          </div>
        ) : displayItems.length === 0 ? (
          <div className="text-center py-6 text-muted-foreground text-xs">
            No unread sessions
          </div>
        ) : (
          <div className="max-h-[min(400px,60vh)] overflow-y-auto p-1">
            {displayItems.map((item, idx) => {
              const status = getSessionStatus(
                item.session,
                sendingSessionIds[item.session.id] ?? false
              )
              const StatusIcon = status?.icon ?? CheckCircle2

              return (
                <button
                  key={item.session.id}
                  type="button"
                  data-unread-index={idx}
                  onClick={() => handleSelect(item)}
                  onMouseEnter={() => setFocusedIndex(idx)}
                  className={cn(
                    'w-full text-left px-2 py-1.5 rounded-md transition-colors cursor-pointer flex items-start gap-2',
                    focusedIndex === idx && 'bg-accent'
                  )}
                >
                  <StatusIcon
                    className={cn(
                      'h-3.5 w-3.5 shrink-0 mt-0.5',
                      status?.className ?? 'text-muted-foreground'
                    )}
                  />
                  <div className="flex-1 min-w-0">
                    <div className="flex items-center gap-1.5">
                      <span className="text-2xs font-medium uppercase tracking-wider text-muted-foreground shrink-0">
                        {item.projectName}
                      </span>
                      {item.serverName && (
                        <span className="truncate text-2xs text-muted-foreground">
                          · {item.serverName}
                        </span>
                      )}
                      <span className="text-2xs text-muted-foreground shrink-0 ml-auto">
                        {formatRelativeTime(item.session.updated_at)}
                      </span>
                      {showDesktopKeyboardAffordances &&
                        focusedIndex === idx && (
                          <Kbd title="Press R to mark read" className="-my-1">
                            R
                          </Kbd>
                        )}
                    </div>
                    <span className="text-[13px] truncate block">
                      {item.session.name}
                    </span>
                  </div>
                </button>
              )
            })}
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}
