import { useCallback, useEffect, useMemo } from 'react'
import {
  useQueries,
  useQuery,
  useMutation,
  useQueryClient,
  type QueryClient,
} from '@tanstack/react-query'
import { invoke, invokeForServer } from '@/lib/transport'
import { toast } from 'sonner'
import { logger } from '@/lib/logger'
import { generateId } from '@/lib/uuid'
import { disposeTerminal } from '@/lib/terminal-instances'
import {
  beginSessionStateHydration,
  endSessionStateHydration,
} from '@/lib/session-state-hydration'
import type {
  AllSessionsResponse,
  SessionSearchResponse,
  ChatMessage,
  ChatHistory,
  Session,
  WorktreeSessions,
  Question,
  QuestionAnswer,
  ThinkingLevel,
  ExecutionMode,
  PermissionMode,
  EffortLevel,
  LabelData,
  QueuedMessage,
  QueuedMessageEdit,
  Backend,
  PinnedTable,
  UserTurnOutcome,
} from '@/types/chat'
import { isTauri, projectsQueryKeys } from '@/services/projects'
import { hasBackendTransport, isNativeApp } from '@/lib/environment'
import { useChatStore } from '@/store/chat-store'
import { useUIStore } from '@/store/ui-store'
import { useTerminalStore } from '@/store/terminal-store'
import { clearSessionScrollState } from '@/components/chat/session-scroll-state'
import { isNativeTerminalBackend } from '@/lib/native-cli-session'
import { getResumeArgs } from '@/components/chat/session-card-utils'
import {
  openSessions,
  resolveActiveAfterCloseSuccess,
  resolveActiveSessionId,
} from '@/components/chat/session-lifecycle'
import {
  bareCommandForBackend,
  isBareCliCommand,
  preferResolvedCliCommand,
  resolveBackendCliPath,
} from '@/services/cli-binary'
import type {
  RecentWorktreeItem,
  StoredReviewResults,
  Worktree,
} from '@/types/projects'
import { preserveQueryCacheOnError } from '@/lib/query-error'
import { refreshRecentWorktrees } from '@/lib/recent-worktree-cache'
import { renameTableKeyMessage } from '@/lib/pinned-table-reveal'
import { mergeSessionTail } from '@/services/session-tail'
import {
  useConsolidatedAllSessions,
  useConsolidatedUnreadSessions,
  useSessionServerSources,
  searchSessionMessagesOnServers,
} from './multi-server-sessions'

/** Move a continued session to its new position in every cached Recent page. */
export function touchRecentSessionCaches(
  queryClient: QueryClient,
  sessionId: string,
  timestamp: number
): void {
  queryClient.setQueriesData<{ items: RecentWorktreeItem[] }>(
    { queryKey: ['recent-worktrees'] },
    old => {
      if (!old?.items.some(item => item.session.id === sessionId)) return old
      const items = old.items
        .map(item =>
          item.session.id === sessionId
            ? {
                ...item,
                lastActivityAt: timestamp,
                session: {
                  ...item.session,
                  last_message_at: timestamp,
                  updated_at: timestamp,
                  // The new time with the old run status reads as unread and
                  // flashes the row in "Needs you" before "Working".
                  last_run_status: 'running' as const,
                  waiting_for_input: false,
                  is_reviewing: false,
                },
              }
            : item
        )
        .sort((left, right) => right.lastActivityAt - left.lastActivityAt)
      return { ...old, items }
    }
  )
}

/** Check if an error is from a WebSocket disconnect (no toast: the app resyncs on reconnect). */
function isWsDisconnectError(error: unknown): boolean {
  const msg = error instanceof Error ? error.message : String(error)
  return msg.includes('WebSocket disconnected')
}

export function cleanupSessionTerminalForRemovedSession(
  worktreeId: string,
  sessionId: string
): string | undefined {
  const terminalId = useUIStore
    .getState()
    .clearSessionTerminalSurface(sessionId)
  if (!terminalId) return undefined

  invoke('stop_terminal', { terminalId }).catch(() => {
    // Terminal may already be stopped.
  })
  disposeTerminal(terminalId)
  useTerminalStore.getState().removeTerminal(worktreeId, terminalId)

  return terminalId
}

/**
 * Optimistically drop a session from the ['all-sessions'] cache so the
 * finished-session bell (UnreadBell / useUnreadCount) updates instantly when a
 * session is closed. Invalidation still runs afterwards to
 * reconcile with the backend.
 */
export function removeSessionFromAllSessionsCache(
  queryClient: QueryClient,
  sessionId: string
): void {
  queryClient.setQueriesData({ queryKey: ['all-sessions'] }, old => {
    const data = old as { entries?: { sessions?: Session[] }[] } | undefined
    if (!data?.entries) return old
    return {
      ...data,
      entries: data.entries.map(entry => ({
        ...entry,
        sessions: (entry.sessions ?? []).filter(s => s.id !== sessionId),
      })),
    }
  })
}

/**
 * Refresh one worktree's session list and mirror it into the cross-project
 * ['all-sessions'] cache. This keeps the finished-session bell in sync when a
 * background operation (like review) completes outside normal session polling.
 */
export async function refreshWorktreeSessionsCaches(
  queryClient: QueryClient,
  worktreeId: string,
  worktreePath: string
): Promise<WorktreeSessions | null> {
  try {
    const sessions = await invoke<WorktreeSessions>('get_sessions', {
      worktreeId,
      worktreePath,
    })
    queryClient.setQueryData(chatQueryKeys.sessions(worktreeId), sessions)
    queryClient.setQueriesData<AllSessionsResponse>(
      { queryKey: ['all-sessions'] },
      old => {
        if (!old?.entries) return old
        return {
          ...old,
          entries: old.entries.map(entry =>
            entry.worktree_id === worktreeId
              ? { ...entry, sessions: sessions.sessions }
              : entry
          ),
        }
      }
    )
    return sessions
  } catch (error) {
    logger.warn('Failed to refresh worktree sessions caches', {
      error,
      worktreeId,
    })
    return null
  }
}

/**
 * Whether a session can be reconnected — i.e. it's a native CLI terminal
 * session with a known way to relaunch (a backend resume id, or its persisted
 * terminal command). Used to gate the "Reconnect" menu item.
 */
export function canReconnectSession(session: Session): boolean {
  if (session.primary_surface !== 'terminal') return false
  if (getResumeArgs(session)) return true
  return !isNativeTerminalBackend(session.backend) && !!session.terminal_command
}

/**
 * Relaunch a native CLI session's terminal. Used by the session header
 * "Reconnect" action when the live terminal connection is lost (e.g. dropped
 * websocket over web access).
 *
 * Prefers the backend resume args (`claude --resume <id>`, `codex resume <id>`,
 * …) when a resume id was captured; otherwise falls back to the session's
 * persisted terminal command + args (how it was originally launched, which for
 * sessions opened from native history already includes the resume flags).
 *
 * Kills/disposes the old terminal (if any) then spawns a fresh one and reveals
 * the terminal surface.
 *
 * `options.openModal` pops the floating terminal drawer (default true — what the
 * manual "Reconnect" action wants). The startup auto-restore passes false
 * because the full-screen `FullScreenTerminalSurface` renders inline.
 * `options.showToast` controls the "Reconnecting…" toast (default true); the
 * auto-restore silences it to avoid noise on every relaunch.
 * `options.markOpened` controls whether reconnecting refreshes the session's
 * last-opened timestamp (default true for manual reconnect; false for silent
 * startup restore).
 */
export async function reconnectNativeCliSession(
  session: Session,
  worktreeId: string,
  options?: { openModal?: boolean; showToast?: boolean; markOpened?: boolean }
): Promise<void> {
  const {
    openModal = true,
    showToast = true,
    markOpened = true,
  } = options ?? {}
  // When terminal_command is a bare name (e.g. jean-managed grok not on PATH),
  // resolve to the absolute path from check_*_cli_installed.
  const resolvedCommand = await resolveBackendCliPath(session.backend)
  const resume = getResumeArgs(session, { resolvedCommand })
  let launch =
    resume ??
    (!isNativeTerminalBackend(session.backend)
      ? {
          command: preferResolvedCliCommand(
            session.terminal_command,
            bareCommandForBackend(session.backend),
            resolvedCommand
          ),
          args: session.terminal_command_args ?? [],
        }
      : null)
  if (launch && resolvedCommand && isBareCliCommand(launch.command)) {
    launch = { ...launch, command: resolvedCommand }
  }
  if (!launch?.command) {
    if (showToast) toast.error('No command available to reconnect this session')
    return
  }

  const terminalStore = useTerminalStore.getState()
  const uiStore = useUIStore.getState()

  const oldTerminalId = uiStore.sessionTerminalIds[session.id]
  if (oldTerminalId) {
    await invoke('stop_terminal', { terminalId: oldTerminalId }).catch(() => {
      // Terminal may already be stopped.
    })
    await disposeTerminal(oldTerminalId).catch(() => {
      // Terminal UI may already be disposed.
    })
    terminalStore.removeTerminal(worktreeId, oldTerminalId)
  }

  const newTerminalId = terminalStore.addTerminal(
    worktreeId,
    launch.command,
    session.terminal_label ?? session.name,
    {
      kind: 'session',
      commandArgs: launch.args,
      activate: false,
      openPanel: false,
      sessionId: session.id,
    }
  )

  uiStore.setSessionPrimarySurface(session.id, 'terminal')
  uiStore.setSessionTerminalId(session.id, newTerminalId)
  if (openModal) terminalStore.setModalTerminalOpen(worktreeId, true)
  useChatStore.getState().setActiveSession(worktreeId, session.id, {
    markOpened,
  })

  if (showToast) toast.success('Reconnecting session…')
}

// Query keys for chat
export const SEND_MESSAGE_MUTATION_KEY = ['chat', 'send-message'] as const

/**
 * True while this client's useSendMessage call for the session is in flight.
 * Its onSuccess then replaces the chat:done message with the backend one.
 * Turns started elsewhere (MCP, schedules, other clients) have
 * no such call.
 */
export function hasLocalSendInFlight(
  queryClient: QueryClient,
  sessionId: string
): boolean {
  return (
    queryClient.isMutating({
      mutationKey: SEND_MESSAGE_MUTATION_KEY,
      predicate: mutation =>
        (mutation.state.variables as { sessionId?: string } | undefined)
          ?.sessionId === sessionId,
    }) > 0
  )
}

export const chatQueryKeys = {
  all: ['chat'] as const,
  // Legacy: worktree-based history
  history: (worktreeId: string) =>
    [...chatQueryKeys.all, 'history', worktreeId] as const,
  // New: session-based queries
  sessions: (worktreeId: string) =>
    [...chatQueryKeys.all, 'sessions', worktreeId] as const,
  session: (sessionId: string) =>
    [...chatQueryKeys.all, 'session', sessionId] as const,
  nativeCliSessions: (
    worktreeId: string,
    worktreePath: string,
    backend: string,
    searchQuery: string,
    resultLimit: number
  ) =>
    [
      ...chatQueryKeys.all,
      'native-cli-sessions',
      backend,
      worktreeId,
      worktreePath,
      searchQuery,
      resultLimit,
    ] as const,
  unreadSessionCount: () => ['unread-session-count'] as const,
}

export interface NativeCliHistorySession {
  backend: NonNullable<Session['backend']>
  id: string
  title: string
  cwd: string
  updatedAt: number
  resumeArgs: string[]
  sourcePath: string
}

// ============================================================================
// Chat Queries
// ============================================================================

/**
 * Hook to get chat history for a worktree
 */
export function useChatHistory(
  worktreeId: string | null,
  worktreePath: string | null
) {
  return useQuery({
    queryKey: chatQueryKeys.history(worktreeId ?? ''),
    queryFn: async (): Promise<ChatHistory> => {
      if (!isTauri() || !worktreeId || !worktreePath) {
        return { worktree_id: '', messages: [] }
      }

      try {
        logger.debug('Loading chat history', { worktreeId })
        const history = await invoke<ChatHistory>('get_chat_history', {
          worktreeId,
          worktreePath,
        })
        logger.info('Chat history loaded', { count: history.messages.length })
        return history
      } catch (error) {
        logger.error('Failed to load chat history', { error, worktreeId })
        return { worktree_id: worktreeId, messages: [] }
      }
    },
    enabled: !!worktreeId && !!worktreePath,
    staleTime: 0, // Always refetch after mutations
    gcTime: 1000 * 60 * 5, // 5 minutes
  })
}

// ============================================================================
// Session Queries (new multi-tab support)
// ============================================================================

const SESSIONS_STALE_TIME = 1000 * 60 * 5 // enables instant tab bar rendering from cache
const SESSIONS_GC_TIME = 1000 * 60 * 10
const SESSION_STALE_TIME = 1000 * 60 * 5 // enables instant session switching from cache
const SESSION_GC_TIME = 1000 * 60 * 5

async function fetchWorktreeSessions(
  worktreeId: string | null,
  worktreePath: string | null,
  includeMessageCounts: boolean
): Promise<WorktreeSessions> {
  if (!hasBackendTransport() || !worktreeId || !worktreePath) {
    // An empty success is cached for the stale time and hides every tab.
    throw new Error('Session list is not available yet')
  }

  try {
    logger.debug('Loading sessions', { worktreeId, includeMessageCounts })
    const sessions = await invoke<WorktreeSessions>('get_sessions', {
      worktreeId,
      worktreePath,
      includeMessageCounts,
    })
    logger.info('Sessions loaded', { count: sessions.sessions.length })
    return sessions
  } catch (error) {
    logger.error('Failed to load sessions', { error, worktreeId })
    return preserveQueryCacheOnError(error)
  }
}

/**
 * Not under `chatQueryKeys.all`: the backend scans every session for it, and
 * only the `sub-sessions` invalidation can change the answer.
 */
export const subSessionWorktreesKey = ['sub-session-worktrees'] as const

export interface RemoteSubSession {
  session: Session
  worktree: Worktree
}

/**
 * Sessions the lead started in worktrees other than its own. They come from
 * the session lists of those worktrees, so they update like any session.
 */
export function useRemoteSubSessions(
  leadId: string,
  leadWorktreeId: string
): RemoteSubSession[] {
  const { data } = useQuery({
    queryKey: [...subSessionWorktreesKey, leadId],
    queryFn: () =>
      invoke<Worktree[]>('list_sub_session_worktrees', { sessionId: leadId }),
    enabled: hasBackendTransport(),
    staleTime: SESSIONS_STALE_TIME,
  })
  const worktrees = useMemo(
    () => (data ?? []).filter(worktree => worktree.id !== leadWorktreeId),
    [data, leadWorktreeId]
  )
  const combine = useCallback(
    (results: { data?: WorktreeSessions }[]) =>
      worktrees.flatMap((worktree, index) =>
        directSubSessions(results[index]?.data?.sessions ?? [], leadId).map(
          session => ({ session, worktree })
        )
      ),
    [worktrees, leadId]
  )
  return useQueries({
    queries: worktrees.map(worktree => ({
      queryKey: chatQueryKeys.sessions(worktree.id),
      queryFn: () => fetchWorktreeSessions(worktree.id, worktree.path, false),
      staleTime: SESSIONS_STALE_TIME,
      gcTime: SESSIONS_GC_TIME,
    })),
    combine,
  })
}

/** The lead's own children in one worktree's session list, archived ones out. */
export function directSubSessions(
  sessions: readonly Session[],
  leadId: string
): Session[] {
  return sessions.filter(
    session =>
      session.id !== leadId &&
      session.delegated_by?.origin_session_id === leadId &&
      !session.archived_at
  )
}

/**
 * Hook to get all sessions for a worktree (for tab bar display)
 */
export function useSessions(
  worktreeId: string | null,
  worktreePath: string | null,
  options?: { includeMessageCounts?: boolean; refetchOnMount?: 'always' }
) {
  const includeMessageCounts = options?.includeMessageCounts ?? false

  return useQuery({
    queryKey: includeMessageCounts
      ? [...chatQueryKeys.sessions(worktreeId ?? ''), 'with-counts']
      : chatQueryKeys.sessions(worktreeId ?? ''),
    queryFn: () =>
      fetchWorktreeSessions(worktreeId, worktreePath, includeMessageCounts),
    enabled: !!worktreeId && !!worktreePath,
    staleTime: SESSIONS_STALE_TIME,
    gcTime: SESSIONS_GC_TIME,
    refetchOnMount: options?.refetchOnMount ?? true, // Modal openings must also refresh cached empty lists
  })
}

export function useNativeCliSessions(
  worktreeId: string | null,
  worktreePath: string | null,
  backend: NonNullable<Session['backend']> | null,
  options?: { enabled?: boolean; searchQuery?: string; resultLimit?: number }
) {
  const searchQuery = options?.searchQuery?.trim() ?? ''
  const resultLimit = options?.resultLimit ?? (searchQuery ? 100 : 5)

  return useQuery({
    queryKey: chatQueryKeys.nativeCliSessions(
      worktreeId ?? '',
      worktreePath ?? '',
      backend ?? '',
      searchQuery,
      resultLimit
    ),
    queryFn: async (): Promise<NativeCliHistorySession[]> => {
      if (!isTauri() || !worktreePath || !backend) return []
      try {
        return await invoke<NativeCliHistorySession[]>(
          'list_native_cli_sessions',
          {
            worktreeId: worktreeId ?? undefined,
            worktreePath,
            backend,
            searchQuery,
            resultLimit,
          }
        )
      } catch (error) {
        logger.warn('Failed to load native CLI sessions', {
          backend,
          worktreePath,
          searchQuery,
          error,
        })
        return []
      }
    },
    enabled: (options?.enabled ?? true) && !!worktreePath && !!backend,
    staleTime: 1000 * 30,
    gcTime: 1000 * 60 * 5,
  })
}

/**
 * Prefetch sessions for a worktree (for startup loading).
 * This populates the query cache so indicators show immediately.
 * Also restores reviewingSessions and waitingForInputSessionIds state.
 */
export async function prefetchSessions(
  queryClient: ReturnType<typeof useQueryClient>,
  worktreeId: string,
  worktreePath: string
): Promise<void> {
  if (!isTauri()) return

  try {
    const sessions = await invoke<WorktreeSessions>('get_sessions', {
      worktreeId,
      worktreePath,
    })
    queryClient.setQueryData(chatQueryKeys.sessions(worktreeId), sessions)

    // Restore reviewingSessions, status overrides, waitingForInputSessionIds,
    // sessionLabels, reviewResults, fixedFindings, and selected execution modes.
    const reviewingUpdates: Record<string, boolean> = {}
    const statusOverrideUpdates: Record<
      string,
      'idle' | 'review' | 'completed' | 'cancelled'
    > = {}
    const waitingUpdates: Record<string, boolean> = {}
    const executionModeUpdates: Record<string, ExecutionMode> = {}
    const permissionModeUpdates: Record<string, PermissionMode> = {}
    const primarySurfaceUpdates: Record<string, 'chat' | 'terminal'> = {}
    const labelUpdates: Record<string, LabelData> = {}
    const reviewResultsUpdates: Record<string, StoredReviewResults> = {}
    const answeredQuestionsUpdates: Record<string, Set<string>> = {}
    const submittedAnswersUpdates: Record<
      string,
      Record<string, QuestionAnswer[]>
    > = {}
    const fixedFindingsUpdates: Record<string, Set<string>> = {}
    for (const session of sessions.sessions) {
      const override = session.status_override
      if (
        override === 'idle' ||
        override === 'review' ||
        override === 'completed' ||
        override === 'cancelled'
      ) {
        statusOverrideUpdates[session.id] = override
        if (override === 'review') {
          reviewingUpdates[session.id] = true
        }
      } else if (session.is_reviewing) {
        reviewingUpdates[session.id] = true
        statusOverrideUpdates[session.id] = 'review'
      }
      // Only restore waiting state if the session's last run is actually active,
      // OR if it's a completed run parked for user input (plan approval, or an
      // AskUserQuestion that ends the run with waiting_for_input_type === 'question')
      const canBeWaiting =
        !session.last_run_status ||
        session.last_run_status === 'running' ||
        session.last_run_status === 'resumable' ||
        (session.last_run_status === 'completed' &&
          (session.waiting_for_input_type === 'plan' ||
            session.waiting_for_input_type === 'question'))
      if (session.waiting_for_input && canBeWaiting) {
        waitingUpdates[session.id] = true
      }
      if (session.selected_execution_mode) {
        executionModeUpdates[session.id] = session.selected_execution_mode
      }
      if (session.selected_permission_mode)
        permissionModeUpdates[session.id] = session.selected_permission_mode
      if (session.primary_surface) {
        primarySurfaceUpdates[session.id] = session.primary_surface
      }
      if (session.label) {
        labelUpdates[session.id] = session.label
      }
      if (session.review_results) {
        reviewResultsUpdates[session.id] = session.review_results
      }
      if (session.answered_questions && session.answered_questions.length > 0) {
        answeredQuestionsUpdates[session.id] = new Set(
          session.answered_questions
        )
      }
      if (
        session.submitted_answers &&
        Object.keys(session.submitted_answers).length > 0
      ) {
        submittedAnswersUpdates[session.id] = session.submitted_answers
      }
      if (session.fixed_findings && session.fixed_findings.length > 0) {
        fixedFindingsUpdates[session.id] = new Set(session.fixed_findings)
      }
    }

    // Register all sessions in sessionWorktreeMap for immediate persistence
    // This ensures useImmediateSessionStateSave can find the worktreeId for any session
    const sessionMappings: Record<string, string> = {}
    for (const session of sessions.sessions) {
      sessionMappings[session.id] = worktreeId
    }

    const currentState = useChatStore.getState()
    const storeUpdates: Partial<ReturnType<typeof useChatStore.getState>> = {}

    // Always register session mappings and worktree path
    if (Object.keys(sessionMappings).length > 0) {
      storeUpdates.sessionWorktreeMap = {
        ...currentState.sessionWorktreeMap,
        ...sessionMappings,
      }
      storeUpdates.worktreePaths = {
        ...currentState.worktreePaths,
        [worktreeId]: worktreePath,
      }
    }

    if (Object.keys(reviewingUpdates).length > 0) {
      storeUpdates.reviewingSessions = {
        ...currentState.reviewingSessions,
        ...reviewingUpdates,
      }
    }
    if (Object.keys(statusOverrideUpdates).length > 0) {
      storeUpdates.sessionStatusOverrides = {
        ...currentState.sessionStatusOverrides,
        ...statusOverrideUpdates,
      }
    }
    if (Object.keys(waitingUpdates).length > 0) {
      storeUpdates.waitingForInputSessionIds = {
        ...currentState.waitingForInputSessionIds,
        ...waitingUpdates,
      }
    }
    if (Object.keys(executionModeUpdates).length > 0) {
      storeUpdates.executionModes = {
        ...currentState.executionModes,
        ...executionModeUpdates,
      }
    }
    if (Object.keys(permissionModeUpdates).length > 0) {
      storeUpdates.permissionModes = {
        ...currentState.permissionModes,
        ...permissionModeUpdates,
      }
    }
    if (Object.keys(primarySurfaceUpdates).length > 0) {
      useUIStore.setState(state => ({
        sessionPrimarySurface: {
          ...state.sessionPrimarySurface,
          ...primarySurfaceUpdates,
        },
      }))
    }
    if (Object.keys(labelUpdates).length > 0) {
      storeUpdates.sessionLabels = {
        ...currentState.sessionLabels,
        ...labelUpdates,
      }
    }
    if (Object.keys(reviewResultsUpdates).length > 0) {
      storeUpdates.reviewResults = {
        ...currentState.reviewResults,
        ...reviewResultsUpdates,
      }
    }
    // Merge with in-memory answers: disk can lag behind, and replacing would
    // re-open questions answered since the last save (#779).
    if (Object.keys(answeredQuestionsUpdates).length > 0) {
      const merged: Record<string, Set<string>> = {}
      for (const [id, fromDisk] of Object.entries(answeredQuestionsUpdates)) {
        const inMemory = currentState.answeredQuestions[id]
        merged[id] = inMemory ? new Set([...fromDisk, ...inMemory]) : fromDisk
      }
      storeUpdates.answeredQuestions = {
        ...currentState.answeredQuestions,
        ...merged,
      }
    }
    if (Object.keys(submittedAnswersUpdates).length > 0) {
      const merged: typeof submittedAnswersUpdates = {}
      for (const [id, fromDisk] of Object.entries(submittedAnswersUpdates)) {
        merged[id] = { ...fromDisk, ...currentState.submittedAnswers[id] }
      }
      storeUpdates.submittedAnswers = {
        ...currentState.submittedAnswers,
        ...merged,
      }
    }
    if (Object.keys(fixedFindingsUpdates).length > 0) {
      storeUpdates.fixedReviewFindings = {
        ...currentState.fixedReviewFindings,
        ...fixedFindingsUpdates,
      }
    }
    if (Object.keys(storeUpdates).length > 0) {
      beginSessionStateHydration()
      try {
        useChatStore.setState(storeUpdates)
      } finally {
        endSessionStateHydration()
      }
    }

    logger.debug('Prefetched sessions', {
      worktreeId,
      count: sessions.sessions.length,
    })
  } catch (error) {
    logger.warn('Failed to prefetch sessions', { error, worktreeId })
  }
}

/**
 * Hook to get all sessions across all worktrees and projects
 * Used by Load Context modal to show sessions from anywhere
 */
export function useAllSessions(enabled = true) {
  return useConsolidatedAllSessions(enabled)
}

/** Unread sessions only (finished-session popover); much lighter than all. */
export function useUnreadSessions(enabled = true) {
  return useConsolidatedUnreadSessions(enabled)
}

export const MIN_SESSION_SEARCH_LEN = 3

/** Search message bodies, which are stored in backend run logs. */
export function useSessionMessageSearch(query: string, enabled = true) {
  const trimmed = query.trim()
  // The native app searches every online Jean server; web access only its own.
  const native = isNativeApp()
  const sources = useSessionServerSources()
  const sourceKey = sources
    .map(source => `${source.serverId}:${source.online}`)
    .join('|')

  return useQuery({
    queryKey: ['session-message-search', trimmed, sourceKey],
    queryFn: () =>
      native
        ? searchSessionMessagesOnServers(sources, serverId =>
            invokeForServer<SessionSearchResponse>(
              serverId,
              'search_session_messages',
              { query: trimmed }
            )
          )
        : invoke<SessionSearchResponse>('search_session_messages', {
            query: trimmed,
          }),
    enabled: enabled && trimmed.length >= MIN_SESSION_SEARCH_LEN,
    staleTime: 30_000,
    gcTime: 60_000,
  })
}

/**
 * Load only the unread-session count for the title-bar badge.
 * Full cross-project session data remains an explicit unread-popover query.
 */
export function fetchUnreadSessionCount(): Promise<number> {
  // Let TanStack Query handle failures. Returning zero here would replace a
  // valid cached count during a temporary transport or backend failure.
  return invoke<number>('get_unread_session_count')
}

export function useUnreadSessionCount() {
  return useQuery({
    queryKey: chatQueryKeys.unreadSessionCount(),
    queryFn: fetchUnreadSessionCount,
    staleTime: 1000 * 60,
    gcTime: 1000 * 60 * 2,
  })
}

/**
 * Hook to get a single session with full message history
 */
export function useSession(
  sessionId: string | null,
  worktreeId: string | null,
  worktreePath: string | null
) {
  const queryClient = useQueryClient()

  return useQuery({
    queryKey: chatQueryKeys.session(sessionId ?? ''),
    queryFn: () =>
      fetchSession(queryClient, sessionId, worktreeId, worktreePath),
    enabled: !!sessionId && !!worktreeId && !!worktreePath,
    staleTime: SESSION_STALE_TIME,
    gcTime: SESSION_GC_TIME,
    // Respects staleTime; cross-client sync handled by cache:invalidate broadcast
    // from Rust after send_chat_message completes (JSONL fully written).
    refetchOnMount: true,
  })
}

/** Runs loaded on a cold session open. One run = user + assistant message. */
const INITIAL_SESSION_RUN_LIMIT = 1

interface LoadedMessages {
  messages: ChatMessage[]
  total_runs: number
  loaded_run_start_index: number
}

/** Runs that one scroll to the top of a session loads. */
const OLDER_RUN_PAGE = 10

const olderRunLoads = new Map<string, Promise<void>>()

/**
 * Prepend the page of runs before the oldest cached run, when the user
 * scrolls to the top. A session opens with its latest run only; a long
 * session holds many MB of history that most opens never show. One load runs
 * at a time per session.
 */
export function loadOlderSessionRuns(
  queryClient: QueryClient,
  sessionId: string
): Promise<void> {
  const inFlight = olderRunLoads.get(sessionId)
  if (inFlight) return inFlight
  const beforeRunIndex =
    queryClient.getQueryData<Session>(chatQueryKeys.session(sessionId))
      ?.loaded_run_start_index ?? 0
  if (beforeRunIndex <= 0) return Promise.resolve()
  const load = loadOlderPage(queryClient, sessionId, beforeRunIndex).finally(
    () => olderRunLoads.delete(sessionId)
  )
  olderRunLoads.set(sessionId, load)
  return load
}

async function loadOlderPage(
  queryClient: QueryClient,
  sessionId: string,
  beforeRunIndex: number
): Promise<void> {
  try {
    const older = await invoke<LoadedMessages>('load_older_session_messages', {
      sessionId,
      beforeRunIndex,
      limit: OLDER_RUN_PAGE,
      previewToolOutputs: true,
      holdBackSubagentCalls: true,
    })
    queryClient.setQueryData<Session | null>(
      chatQueryKeys.session(sessionId),
      prev => {
        // A full refetch already replaced the window; nothing to merge.
        if (!prev || prev.loaded_run_start_index !== beforeRunIndex) return prev
        const loadedIds = new Set(prev.messages.map(message => message.id))
        return {
          ...prev,
          messages: [
            ...older.messages.filter(message => !loadedIds.has(message.id)),
            ...prev.messages,
          ],
          loaded_run_start_index: older.loaded_run_start_index,
        }
      }
    )
  } catch (error) {
    // The next scroll to the top tries again.
    logger.warn('[useSession] FAILED to load older history', {
      error,
      sessionId,
    })
  }
}

/** Tail sizes for a warm refetch: the newest run covers the usual change
 *  (one run since the cache); a longer tail covers a gap with more runs. */
const WARM_REFETCH_RUN_LIMITS = [1, 10]

/**
 * Load a session from its server. Cold load: only the latest run, so the
 * chat renders fast; older runs load page by page as the user scrolls up. Warm load: the
 * newest runs, merged into the cached transcript, so a refetch of a long
 * session does not send its whole history again. The full history is loaded
 * only when the cache misses more runs than the longest tail.
 *
 * Long text tool outputs come as previews (`full_output_length`); the
 * tool call row loads the rest when the user asks for it.
 */
export async function loadSession(
  queryClient: QueryClient,
  sessionId: string,
  worktreeId: string,
  worktreePath: string
): Promise<Session> {
  const load = (limit?: number) =>
    invoke<Session>('get_session', {
      worktreeId,
      worktreePath,
      sessionId,
      previewToolOutputs: true,
      holdBackSubagentCalls: true,
      ...(limit ? { limit } : {}),
    })
  const cached = queryClient.getQueryData<Session>(
    chatQueryKeys.session(sessionId)
  )
  if (!cached || cached.messages.length === 0) {
    logger.debug('[useSession] cold load', { sessionId })
    // Older runs load when the user scrolls up (loadOlderSessionRuns).
    return load(INITIAL_SESSION_RUN_LIMIT)
  }
  for (const limit of WARM_REFETCH_RUN_LIMITS) {
    const tail = await load(limit)
    // The cache may have changed while the tail loaded.
    const latest =
      queryClient.getQueryData<Session>(chatQueryKeys.session(sessionId)) ??
      cached
    const merged = mergeSessionTail(latest, tail)
    if (merged) return merged
    if ((tail.loaded_run_start_index ?? 0) === 0) return tail
  }
  return load()
}

async function fetchSession(
  queryClient: QueryClient,
  sessionId: string | null,
  worktreeId: string | null,
  worktreePath: string | null
): Promise<Session | null> {
  if (!hasBackendTransport() || !sessionId || !worktreeId || !worktreePath) {
    return null
  }

  try {
    const session = await loadSession(
      queryClient,
      sessionId,
      worktreeId,
      worktreePath
    )
    logger.info('[useSession] loaded', {
      sessionId,
      messageCount: session.messages.length,
      totalRuns: session.total_runs,
      loadedFromRun: session.loaded_run_start_index,
      backend: session.backend,
    })

    // Preserve optimistic messages from sendMessage.onMutate that the
    // backend hasn't persisted yet (race: refetchOnMount fires before
    // the send_chat_message invoke writes the user message to disk).
    const cached = queryClient.getQueryData<Session>(
      chatQueryKeys.session(sessionId)
    )
    const cachedIncludesCancelledAssistant = cached?.messages.some(
      message => message.role === 'assistant' && message.cancelled
    )
    const shouldPreserveCachedMessages =
      cached &&
      cached.messages.length > session.messages.length &&
      !cachedIncludesCancelledAssistant &&
      useChatStore.getState().sendingSessionIds[sessionId]

    if (cached && shouldPreserveCachedMessages) {
      logger.warn('[useSession] preserving cached messages over fresh fetch', {
        sessionId,
        cachedCount: cached.messages.length,
        diskCount: session.messages.length,
      })
      return { ...session, messages: cached.messages }
    }

    return session
  } catch (error) {
    logger.warn('[useSession] FAILED to load session', { error, sessionId })
    return preserveQueryCacheOnError(error)
  }
}

/** Warm the session cache (e.g. on hover) so opening the session is instant. */
export function prefetchSession(
  queryClient: QueryClient,
  sessionId: string,
  worktreeId: string,
  worktreePath: string,
  gcTime = SESSION_GC_TIME
): Promise<void> {
  return queryClient.prefetchQuery({
    queryKey: chatQueryKeys.session(sessionId),
    queryFn: () =>
      fetchSession(queryClient, sessionId, worktreeId, worktreePath),
    staleTime: SESSION_STALE_TIME,
    gcTime,
  })
}

/**
 * Warm the session list and the session a worktree opens by default, using
 * the same choice as the open path (store active id → backend active → first).
 */
export async function prefetchWorktreeDefaultSession(
  queryClient: QueryClient,
  worktreeId: string,
  worktreePath: string
): Promise<void> {
  let sessions: WorktreeSessions
  try {
    sessions = await queryClient.ensureQueryData({
      queryKey: chatQueryKeys.sessions(worktreeId),
      queryFn: () => fetchWorktreeSessions(worktreeId, worktreePath, false),
      staleTime: SESSIONS_STALE_TIME,
      gcTime: SESSIONS_GC_TIME,
    })
  } catch {
    return
  }
  const sessionId = resolveActiveSessionId({
    current: useChatStore.getState().activeSessionIds[worktreeId],
    backendActive: sessions.active_session_id,
    listedIds: openSessions(sessions.sessions).map(session => session.id),
  })
  if (sessionId) {
    await prefetchSession(queryClient, sessionId, worktreeId, worktreePath)
  }
}

// ============================================================================
// Session Mutations
// ============================================================================

/**
 * Hook to create a new session tab
 */
export function useCreateSession() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      name,
      backend,
      primarySurface,
      terminalCommand,
      terminalCommandArgs,
      terminalLabel,
      nativeSessionId,
    }: {
      worktreeId: string
      worktreePath: string
      name?: string
      backend?: NonNullable<Session['backend']>
      primarySurface?: Session['primary_surface']
      terminalCommand?: string | null
      terminalCommandArgs?: string[]
      terminalLabel?: string
      nativeSessionId?: string
    }): Promise<Session> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Creating session', { worktreeId, name })
      const session = await invoke<Session>('create_session', {
        worktreeId,
        worktreePath,
        name,
        backend,
        primarySurface,
        terminalCommand,
        terminalCommandArgs,
        terminalLabel,
        nativeSessionId,
      })
      logger.info('Session created', { sessionId: session.id })
      return session
    },
    onSuccess: (newSession, { worktreeId }) => {
      // Pre-populate individual session cache to prevent loading flash for empty sessions
      queryClient.setQueryData(chatQueryKeys.session(newSession.id), newSession)
      // Optimistically update sessions list cache with new session at end (matches backend order)
      queryClient.setQueryData<WorktreeSessions>(
        chatQueryKeys.sessions(worktreeId),
        old => (old ? { ...old, sessions: [...old.sessions, newSession] } : old)
      )
      // Then invalidate for consistency
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to create session', { error })
      toast.error('Failed to create session', { description: message })
    },
  })
}

/**
 * Hook to rename a session tab
 */
export function useRenameSession() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
      newName,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
      newName: string
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Renaming session', { sessionId, newName })
      await invoke('rename_session', {
        worktreeId,
        worktreePath,
        sessionId,
        newName,
      })
      logger.info('Session renamed')
    },
    onSuccess: (_, { worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to rename session', { error })
      toast.error('Failed to rename session', { description: message })
    },
  })
}

/**
 * Hook to update session-specific UI state
 * Persists answered questions, fixed findings, permission denials, etc. to the session file
 */
export function useUpdateSessionState() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
      answeredQuestions,
      submittedAnswers,
      fixedFindings,
      pendingPermissionDenials,
      pendingCodexCommandApprovalRequests,
      pendingCodexPermissionRequests,
      pendingOpencodePermissionRequests,
      pendingCodexUserInputRequests,
      pendingCodexMcpElicitationRequests,
      pendingCodexDynamicToolCallRequests,
      deniedMessageContext,
      isReviewing,
      waitingForInput,
      waitingForInputType,
      planFilePath,
      pendingPlanMessageId,
      enabledMcpServers,
      selectedExecutionMode,
      selectedPermissionMode,
      tableCheckedRows,
      hiddenTableChecklists,
      pinnedTables,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
      answeredQuestions?: string[]
      submittedAnswers?: Record<string, unknown>
      fixedFindings?: string[]
      pendingPermissionDenials?: {
        tool_name: string
        tool_use_id: string
        tool_input: unknown
        rpc_id?: number
      }[]
      pendingCodexCommandApprovalRequests?: {
        rpc_id: number
        item_id: string
        thread_id: string
        turn_id: string
        approval_id?: string | null
        command?: string | null
        command_actions?: unknown
        cwd?: string | null
        reason?: string | null
        network_approval_context?: unknown
        proposed_execpolicy_amendment?: string[] | null
        proposed_network_policy_amendments?: unknown
      }[]
      pendingCodexPermissionRequests?: {
        rpc_id: number
        item_id: string
        permissions: unknown
        reason?: string | null
      }[]
      pendingOpencodePermissionRequests?: {
        request_id: string
        opencode_session_id: string
        permission: string
        patterns: string[]
        always: string[]
        metadata?: unknown
        tool_call_id?: string | null
        working_dir?: string | null
        api_version?: string
      }[]
      pendingCodexUserInputRequests?: {
        rpc_id: number
        item_id: string
        questions: unknown
      }[]
      pendingCodexMcpElicitationRequests?: {
        rpc_id: number
        server_name: string
        message: string
        mode: string
        requested_schema?: unknown
        url?: string
        elicitation_id?: string | null
        meta?: unknown
      }[]
      pendingCodexDynamicToolCallRequests?: {
        rpc_id: number
        call_id: string
        tool: string
        arguments: unknown
      }[]
      deniedMessageContext?: {
        message: string
        model: string
        thinking_level: string
      } | null
      isReviewing?: boolean
      waitingForInput?: boolean
      waitingForInputType?: 'question' | 'plan' | null
      planFilePath?: string | null
      pendingPlanMessageId?: string | null
      enabledMcpServers?: string[] | null
      selectedExecutionMode?: ExecutionMode | null
      selectedPermissionMode?: PermissionMode
      tableCheckedRows?: Record<string, number[]>
      hiddenTableChecklists?: string[]
      pinnedTables?: PinnedTable[]
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      await invoke('update_session_state', {
        worktreeId,
        worktreePath,
        sessionId,
        answeredQuestions,
        submittedAnswers,
        fixedFindings,
        pendingPermissionDenials,
        pendingCodexCommandApprovalRequests,
        pendingCodexPermissionRequests,
        pendingOpencodePermissionRequests,
        pendingCodexUserInputRequests,
        pendingCodexMcpElicitationRequests,
        pendingCodexDynamicToolCallRequests,
        deniedMessageContext,
        isReviewing,
        waitingForInput,
        waitingForInputType,
        planFilePath,
        pendingPlanMessageId,
        enabledMcpServers,
        selectedExecutionMode,
        selectedPermissionMode,
        tableCheckedRows,
        hiddenTableChecklists,
        pinnedTables,
      })
      logger.debug('Session state updated')
    },
    onSuccess: (_, { worktreeId, sessionId }) => {
      // Invalidate session queries to reflect updated state
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
    },
    onError: error => {
      logger.error('Failed to update session state', { error })
      // Don't toast - this is a background operation
    },
  })
}

/**
 * Hook to close/delete a session tab
 * Returns the new active session ID (if any)
 */
export function useCloseSession() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
    }): Promise<string | null> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Closing session', { sessionId })
      const newActiveId = await invoke<string | null>('close_session', {
        worktreeId,
        worktreePath,
        sessionId,
      })
      logger.info('Session closed', { newActiveId })
      return newActiveId
    },
    // Remove the tab at once; the backend round trip and refetch come later.
    onMutate: async ({ worktreeId, sessionId }) => {
      const queryKey = chatQueryKeys.sessions(worktreeId)
      await queryClient.cancelQueries({ queryKey })
      const previous = queryClient.getQueriesData<WorktreeSessions>({
        queryKey,
      })
      queryClient.setQueriesData<WorktreeSessions>({ queryKey }, old =>
        old?.sessions
          ? { ...old, sessions: old.sessions.filter(s => s.id !== sessionId) }
          : old
      )
      return { previous }
    },
    onSuccess: (newActiveId, { worktreeId, sessionId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
      // Remove the closed session from cache
      queryClient.removeQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })

      // Drop from the finished-session bell (reads from ['all-sessions']).
      removeSessionFromAllSessionsCache(queryClient, sessionId)
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.unreadSessionCount(),
      })
      queryClient.invalidateQueries({ queryKey: ['all-sessions'] })

      // Clear all session-scoped state
      useChatStore
        .getState()
        .clearSessionState(sessionId, { removeReferences: true })
      clearSessionScrollState(sessionId)
      cleanupSessionTerminalForRemovedSession(worktreeId, sessionId)

      // Switch to the new active session, unless the caller already picked a
      // neighbor (SessionChatModal selects one from the visual tab order).
      const next = resolveActiveAfterCloseSuccess(
        useChatStore.getState().activeSessionIds[worktreeId],
        sessionId,
        newActiveId
      )
      if (next.kind === 'select') {
        useChatStore.getState().setActiveSession(worktreeId, next.sessionId)
      } else if (next.kind === 'clear') {
        // Keep the worktree modal open and let it render its empty state.
        useChatStore.setState(state => {
          if (!(worktreeId in state.activeSessionIds)) return state
          const { [worktreeId]: _removed, ...rest } = state.activeSessionIds
          return { activeSessionIds: rest }
        })
      }
    },
    onError: (error, _vars, context) => {
      for (const [key, data] of context?.previous ?? []) {
        queryClient.setQueryData(key, data)
      }
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to close session', { error })
      toast.error('Failed to close session', { description: message })
    },
  })
}

/**
 * Hook to restore a session that `close_session` soft-deleted.
 * The restored session becomes the active tab.
 */
export function useRestoreSession() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
    }): Promise<void> => {
      await invoke('restore_session', { worktreeId, worktreePath, sessionId })
    },
    onSuccess: (_result, { worktreeId, sessionId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
      queryClient.invalidateQueries({ queryKey: ['all-sessions'] })
      useChatStore.getState().setActiveSession(worktreeId, sessionId)
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message = error instanceof Error ? error.message : String(error)
      logger.error('Failed to restore session', { error })
      toast.error('Failed to restore session', { description: message })
    },
  })
}

/**
 * Close sessions of one worktree one after another, stopping at the first
 * failure (`useCloseSession` reports it). Used to close a lead session with
 * its finished sub-sessions.
 */
/**
 * Close a lead session, then the sub-sessions the user chose with it. The
 * sub-sessions were picked when the dialog opened; one that started working
 * since then is kept, so a running or waiting session is never closed.
 */
export function useCloseSessions() {
  const { mutateAsync } = useCloseSession()
  return useCallback(
    async (
      worktreeId: string,
      worktreePath: string,
      leadSessionId: string,
      subSessionIds: string[]
    ) => {
      try {
        await mutateAsync({
          worktreeId,
          worktreePath,
          sessionId: leadSessionId,
        })
      } catch {
        return
      }
      for (const sessionId of subSessionIds) {
        const chat = useChatStore.getState()
        if (
          chat.sendingSessionIds[sessionId] ||
          chat.waitingForInputSessionIds[sessionId]
        ) {
          continue
        }
        try {
          await mutateAsync({ worktreeId, worktreePath, sessionId })
        } catch {
          return
        }
      }
    },
    [mutateAsync]
  )
}

/**
 * Hook to handle the CMD+W keybinding for closing session or worktree.
 *
 * Listens for 'close-session-or-worktree' custom event and either:
 * - Deletes the current session (the backend purges it after 30 days)
 * - When closing the last session, navigates to canvas instead of deleting the worktree
 */
export function useCloseSessionOrWorktreeKeybinding(
  onConfirmRequired?: (
    branchName?: string,
    mode?: 'worktree' | 'session'
  ) => void
) {
  const closeSession = useCloseSession()
  const queryClient = useQueryClient()

  const executeClose = useCallback(() => {
    const { activeWorktreeId, activeWorktreePath, getActiveSession } =
      useChatStore.getState()

    if (!activeWorktreeId || !activeWorktreePath) {
      logger.warn('Cannot close session: no active worktree')
      return
    }

    const activeSessionId = getActiveSession(activeWorktreeId)

    if (!activeSessionId) {
      logger.warn('Cannot close session: no active session')
      return
    }

    // Get sessions for this worktree from cache
    const sessionsData = queryClient.getQueryData<WorktreeSessions>(
      chatQueryKeys.sessions(activeWorktreeId)
    )

    if (!sessionsData) {
      logger.warn('Cannot close session: no sessions data in cache')
      return
    }

    const sessionCount = openSessions(sessionsData.sessions).length

    logger.debug('Deleting session', {
      sessionId: activeSessionId,
      sessionCount,
    })
    closeSession.mutate({
      worktreeId: activeWorktreeId,
      worktreePath: activeWorktreePath,
      sessionId: activeSessionId,
    })
  }, [closeSession, queryClient])

  useEffect(() => {
    const handleCloseSessionOrWorktree = () => {
      // Skip when session modal is open — SessionChatModal handles CMD+W in that case
      if (useUIStore.getState().sessionChatModalOpen) return

      if (onConfirmRequired) {
        // Find branch name and session count for the dialog
        const { activeWorktreeId } = useChatStore.getState()
        if (activeWorktreeId) {
          const worktreeQueries = queryClient
            .getQueryCache()
            .findAll({ queryKey: [...projectsQueryKeys.all, 'worktrees'] })
          for (const query of worktreeQueries) {
            const worktrees = query.state.data as Worktree[] | undefined
            const found = worktrees?.find(w => w.id === activeWorktreeId)
            if (found) {
              onConfirmRequired(found.branch, 'session')
              return
            }
          }
        }
        onConfirmRequired()
        return
      }

      executeClose()
    }

    window.addEventListener(
      'close-session-or-worktree',
      handleCloseSessionOrWorktree
    )
    return () =>
      window.removeEventListener(
        'close-session-or-worktree',
        handleCloseSessionOrWorktree
      )
  }, [queryClient, onConfirmRequired, executeClose])

  return { executeClose }
}

/**
 * Hook to reorder session tabs
 */
export function useReorderSessions() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionIds,
    }: {
      worktreeId: string
      worktreePath: string
      sessionIds: string[]
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Reordering sessions', { sessionIds })
      await invoke('reorder_sessions', {
        worktreeId,
        worktreePath,
        sessionIds,
      })
      logger.info('Sessions reordered')
    },
    onMutate: async ({ worktreeId, sessionIds }) => {
      // Cancel outgoing refetches to avoid overwriting optimistic update
      await queryClient.cancelQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })

      // Snapshot previous value
      const previousSessions = queryClient.getQueryData<WorktreeSessions>(
        chatQueryKeys.sessions(worktreeId)
      )

      // Optimistically update the cache with new order
      if (previousSessions) {
        const reorderedSessions = sessionIds
          .map((id, index) => {
            const session = previousSessions.sessions.find(s => s.id === id)
            return session ? { ...session, order: index } : null
          })
          .filter((s): s is Session => s !== null)

        queryClient.setQueryData<WorktreeSessions>(
          chatQueryKeys.sessions(worktreeId),
          {
            ...previousSessions,
            sessions: reorderedSessions,
          }
        )
      }

      return { previousSessions }
    },
    onError: (error, { worktreeId }, context) => {
      // Rollback on error
      if (context?.previousSessions) {
        queryClient.setQueryData(
          chatQueryKeys.sessions(worktreeId),
          context.previousSessions
        )
      }
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to reorder sessions', { error })
      toast.error('Failed to reorder sessions', { description: message })
    },
    onSettled: (_, __, { worktreeId }) => {
      // Refetch to ensure sync with backend
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
  })
}

/**
 * Hook to set the active session tab
 */
export function useSetActiveSession() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting active session', { sessionId })
      await invoke('set_active_session', {
        worktreeId,
        worktreePath,
        sessionId,
      })
      logger.info('Active session set')
    },
    onSuccess: (_, { worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to set active session', { error })
      toast.error('Failed to set active session', { description: message })
    },
  })
}

// ============================================================================
// Chat Mutations
// ============================================================================

/**
 * Put an assistant reply into the current turn: replace the assistant message
 * that follows the last user message, or append one. Never replace a reply
 * from an earlier turn — chat:done and the invoke response can each arrive
 * first, and either can be missing.
 */
/** Index of the first assistant message after the last user message, or -1 */
function findTurnReplyIndex(messages: ChatMessage[]): number {
  let lastUserIdx = -1
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i]?.role === 'user') {
      lastUserIdx = i
      break
    }
  }
  return messages.findIndex(
    (message, index) => index > lastUserIdx && message.role === 'assistant'
  )
}

export function upsertTurnAssistantMessage(
  messages: ChatMessage[],
  reply: ChatMessage
): ChatMessage[] {
  const turnReplyIdx = findTurnReplyIndex(messages)
  if (turnReplyIdx < 0) return [...messages, reply]
  const updated = [...messages]
  updated[turnReplyIdx] = reply
  return updated
}

/**
 * Put a send the backend rejected back into the composer, unless the user
 * already typed something newer. A submit with attachments restores the typed
 * text and the attachment chips; the wire message would instead inline them
 * as `[Image attached: ...]` refs.
 */
export function restoreRejectedSend(sessionId: string, sentMessage: string) {
  const store = useChatStore.getState()
  const typed = store.lastSentMessages[sessionId]
  const hasAttachments = !!store.lastSentAttachments[sessionId]
  if (store.inputDrafts[sessionId]?.trim()) {
    store.clearLastSentAttachments(sessionId)
  } else if (
    hasAttachments &&
    typed !== undefined &&
    sentMessage.startsWith(typed)
  ) {
    store.setInputDraft(sessionId, typed)
    store.restoreAttachments(sessionId)
  } else {
    store.setInputDraft(sessionId, sentMessage)
    store.clearLastSentAttachments(sessionId)
  }
  store.clearLastSentMessage(sessionId)
}

/**
 * Put this client's last send back into the composer. Returns false when this
 * client has no unfinished send for the session (another client or the
 * backend queue sent it). `lastSentArgs` outlives its send, so it is only
 * trusted while `lastSentMessages` marks the send as unfinished.
 */
export function restoreLastSentPrompt(sessionId: string): boolean {
  const store = useChatStore.getState()
  const typed = store.lastSentMessages[sessionId]
  if (typed === undefined) return false
  restoreRejectedSend(
    sessionId,
    store.lastSentArgs[sessionId]?.message ?? typed
  )
  return true
}

/** Ids of returned queued prompts this client already put back. */
const returnedQueuedMessageIds = new Set<string>()

/**
 * Put a queued prompt the backend could not run back into the composer, once
 * per client. A newer draft is kept and the prompt is appended below it. The
 * prompt's attachment chips come back only when the composer has none, so
 * they never merge into a draft the user is still building. Returns whether
 * anything was restored.
 */
export function restoreReturnedQueuedMessage(
  sessionId: string,
  message: QueuedMessage
): boolean {
  if (returnedQueuedMessageIds.has(message.id)) return false
  returnedQueuedMessageIds.add(message.id)
  const images = message.pendingImages ?? []
  const files = message.pendingFiles ?? []
  const skills = message.pendingSkills ?? []
  const textFiles = message.pendingTextFiles ?? []
  const hasAttachments =
    images.length + files.length + skills.length + textFiles.length > 0
  if (!message.message.trim() && !hasAttachments) return false
  const store = useChatStore.getState()
  if (message.message.trim()) {
    const draft = store.inputDrafts[sessionId]?.trim()
    store.setInputDraft(
      sessionId,
      draft ? `${draft}\n\n${message.message}` : message.message
    )
  }
  const composerHasChips =
    store.getPendingImages(sessionId).length > 0 ||
    store.getPendingFiles(sessionId).length > 0 ||
    store.getPendingSkills(sessionId).length > 0 ||
    store.getPendingTextFiles(sessionId).length > 0
  if (hasAttachments && !composerHasChips) {
    useChatStore.setState(state => ({
      pendingImages: { ...state.pendingImages, [sessionId]: images },
      pendingFiles: { ...state.pendingFiles, [sessionId]: files },
      pendingSkills: { ...state.pendingSkills, [sessionId]: skills },
      pendingTextFiles: { ...state.pendingTextFiles, [sessionId]: textFiles },
    }))
  }
  return true
}

/**
 * The send this client has in flight, keyed by session. The entry is `null`
 * until `chat:sending` names the send's user message id. A `chat:user-turn`
 * verdict belongs to this client only when that id matches; a verdict for an
 * older run that lands after a new send started must not touch the new
 * prompt. Without an entry (no send in flight, or after a reload) the verdict
 * is judged by time alone.
 */
const ownSends = new Map<string, string | null>()

export function beginOwnSend(sessionId: string) {
  ownSends.set(sessionId, null)
}

export function bindOwnSend(sessionId: string, userMessageId: string) {
  if (ownSends.get(sessionId) === null) ownSends.set(sessionId, userMessageId)
}

export function endOwnSend(sessionId: string) {
  ownSends.delete(sessionId)
}

/** Whether the verdict is about another send while this client's own is unfinished. */
export function isVerdictForOtherSend(
  sessionId: string,
  userMessageId: string | undefined
): boolean {
  if (!userMessageId) return false
  const own = ownSends.get(sessionId)
  return own !== undefined && own !== userMessageId
}

/**
 * Run ids whose verdict this client already applied, keyed by session. The
 * backend can state a verdict twice for one run (a pending cancel answers at
 * once, the send's teardown answers again); the second is a no-op.
 */
const appliedVerdictRuns = new Map<string, string>()

export function markVerdictApplied(sessionId: string, runId: string): boolean {
  if (appliedVerdictRuns.get(sessionId) === runId) return false
  appliedVerdictRuns.set(sessionId, runId)
  return true
}

/** Forget per-client send tracking. Tests call this between cases. */
export function resetSendTracking() {
  ownSends.clear()
  appliedVerdictRuns.clear()
  returnedQueuedMessageIds.clear()
  userTurnOutcomes.clear()
  for (const waiter of userTurnWaiters.values()) waiter('not_accepted')
  userTurnWaiters.clear()
}

/**
 * The backend's verdict on the prompt of the send in flight, keyed by session.
 * `chat:user-turn` records it; `useSendMessage.onError` reads it so a rejected
 * invoke after an accepted run does not restore a prompt that is already in
 * history. Absent means the invoke was rejected before acceptance.
 */
const userTurnOutcomes = new Map<string, UserTurnOutcome>()

/** `onError` calls that wait for a verdict, keyed by session. */
const userTurnWaiters = new Map<string, (outcome: UserTurnOutcome) => void>()

/**
 * How long a rejected send waits for its `chat:user-turn` verdict. The event
 * and the invoke rejection travel on different channels, so the rejection can
 * arrive first (#927). Only rejections before acceptance, which get no
 * verdict, wait the full time.
 */
export const USER_TURN_VERDICT_GRACE_MS = 1_500

export function recordUserTurnOutcome(
  sessionId: string,
  outcome: UserTurnOutcome
) {
  const waiter = userTurnWaiters.get(sessionId)
  if (waiter) {
    userTurnWaiters.delete(sessionId)
    waiter(outcome)
    return
  }
  userTurnOutcomes.set(sessionId, outcome)
}

/** Forget a verdict or a wait left over from an earlier send. */
export function clearUserTurnOutcome(sessionId: string) {
  userTurnOutcomes.delete(sessionId)
  userTurnWaiters.get(sessionId)?.('not_accepted')
  userTurnWaiters.delete(sessionId)
}

/**
 * The verdict on the send that just failed. Resolves at once when it is
 * already recorded, else when it arrives, else `not_accepted` after
 * `timeoutMs`.
 */
export function awaitUserTurnOutcome(
  sessionId: string,
  timeoutMs = USER_TURN_VERDICT_GRACE_MS
): Promise<UserTurnOutcome> {
  const recorded = userTurnOutcomes.get(sessionId)
  if (recorded) {
    userTurnOutcomes.delete(sessionId)
    return Promise.resolve(recorded)
  }
  clearUserTurnOutcome(sessionId)
  return new Promise(resolve => {
    const timer = setTimeout(() => {
      if (userTurnWaiters.get(sessionId) === finish) {
        userTurnWaiters.delete(sessionId)
      }
      resolve('not_accepted')
    }, timeoutMs)
    const finish = (outcome: UserTurnOutcome) => {
      clearTimeout(timer)
      resolve(outcome)
    }
    userTurnWaiters.set(sessionId, finish)
  })
}

/**
 * Hook to send a message to Claude (session-based)
 */
export function useSendMessage() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationKey: SEND_MESSAGE_MUTATION_KEY,
    // Disable automatic retries - user can manually retry if needed
    // This prevents re-sending after cancellation
    retry: false,
    mutationFn: async ({
      sessionId,
      worktreeId,
      worktreePath,
      message,
      model,
      executionMode,
      thinkingLevel,
      effortLevel,
      parallelExecutionPrompt,
      aiLanguage,
      allowedTools,
      mcpConfig,
      chromeEnabled,
      customProfileName,
      backend,
      includeRecap,
    }: {
      sessionId: string
      worktreeId: string
      worktreePath: string
      message: string
      model?: string
      executionMode?: ExecutionMode
      thinkingLevel?: ThinkingLevel
      effortLevel?: EffortLevel
      parallelExecutionPrompt?: string
      aiLanguage?: string
      allowedTools?: string[]
      mcpConfig?: string
      chromeEnabled?: boolean
      customProfileName?: string
      backend?: string
      /** When false, skip the end-of-turn recap instruction. */
      includeRecap?: boolean
    }): Promise<ChatMessage> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      // Snapshot the exact send args so a background auto-continue (after a
      // usage limit resets) can replay this send without the active-session UI.
      // Any new send supersedes an armed auto-continue for the session.
      const { setLastSentArgs, disarmAutoResume } = useChatStore.getState()
      disarmAutoResume(sessionId)
      setLastSentArgs(sessionId, {
        sessionId,
        worktreeId,
        worktreePath,
        message,
        model,
        executionMode,
        thinkingLevel,
        effortLevel,
        parallelExecutionPrompt,
        aiLanguage,
        allowedTools,
        mcpConfig,
        chromeEnabled,
        customProfileName,
        backend,
        includeRecap,
      })

      console.log(
        `[SendMutation] mutationFn CALLED sessionId=${sessionId} worktreeId=${worktreeId}`
      )
      logger.debug('Sending chat message', {
        sessionId,
        worktreeId,
        model,
        backend: backend as Backend | undefined,
        executionMode,
        thinkingLevel,
        effortLevel,
        parallelExecutionPrompt,
        aiLanguage,
        allowedTools,
        mcpConfig: mcpConfig ? '(set)' : undefined,
        chromeEnabled,
      })
      const response = await invoke<ChatMessage>('send_chat_message', {
        sessionId,
        worktreeId,
        worktreePath,
        message,
        model,
        executionMode,
        thinkingLevel,
        effortLevel,
        parallelExecutionPrompt,
        aiLanguage,
        allowedTools,
        mcpConfig,
        chromeEnabled,
        customProfileName,
        backend,
        includeRecap,
      })
      logger.info('Chat message sent', { responseId: response.id })
      return response
    },
    onMutate: async ({
      sessionId,
      worktreeId,
      message,
      model,
      executionMode,
      thinkingLevel,
      effortLevel,
      backend,
    }) => {
      console.log(`[SendMutation] onMutate sessionId=${sessionId}`)
      clearUserTurnOutcome(sessionId)
      beginOwnSend(sessionId)
      // Cancel in-flight queries to avoid overwriting optimistic update
      await queryClient.cancelQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })

      // Snapshot previous data for rollback
      const previous = queryClient.getQueryData<Session>(
        chatQueryKeys.session(sessionId)
      )

      // Optimistically add user message immediately (skip if last message is same content)
      const optimisticUserMessage: ChatMessage = {
        id: generateId(),
        session_id: sessionId,
        role: 'user' as const,
        content: message,
        timestamp: Math.floor(Date.now() / 1000),
        tool_calls: [],
        model,
        // Keep the optimistic row on the explicitly selected backend. Model
        // catalogs can expose new IDs before this client knows how to infer
        // them, especially when using Jean from another app instance.
        backend: backend as Backend | undefined,
        execution_mode: executionMode,
        thinking_level:
          backend === 'cursor' || backend === 'grok'
            ? undefined
            : effortLevel
              ? undefined
              : thinkingLevel,
        effort_level: backend === 'cursor' ? undefined : effortLevel,
      }

      // Batch the optimistic user message AND sending state together so React
      // renders both in a single pass (no two-phase scroll: message then placeholder).
      useChatStore.getState().addSendingSession(sessionId)
      touchRecentSessionCaches(
        queryClient,
        sessionId,
        optimisticUserMessage.timestamp
      )

      queryClient.setQueryData<Session>(
        chatQueryKeys.session(sessionId),
        old => {
          if (!old) {
            // Seed cache for new/unfetched sessions so the user message
            // appears immediately (e.g., automated prompts from workflow runs)
            const now = Math.floor(Date.now() / 1000)
            return {
              id: sessionId,
              name: '',
              order: 0,
              created_at: now,
              updated_at: now,
              messages: [optimisticUserMessage],
            }
          }

          const lastMessage = old.messages?.at(-1)
          const isDuplicate =
            lastMessage?.role === 'user' && lastMessage?.content === message

          // Skip adding duplicate consecutive user messages
          if (isDuplicate) {
            return old
          }

          return {
            ...old,
            messages: [...old.messages, optimisticUserMessage],
          }
        }
      )

      return {
        previous,
        worktreeId,
        sendStartedAt: useChatStore.getState().sendStartedAt[sessionId],
      }
    },
    onSuccess: (response, variables, context) => {
      const { sessionId, worktreeId } = variables
      endOwnSend(sessionId)
      console.log(
        `[SendMutation] onSuccess sessionId=${sessionId} cancelled=${response.cancelled}`,
        {
          currentSending: Object.keys(
            useChatStore.getState().sendingSessionIds
          ),
        }
      )
      // chat:cancelled and chat:user-turn own cancelled turns: the partial
      // reply stays, or the prompt goes back to the composer. Letting
      // onSuccess proceed would replace an assistant message of an earlier
      // turn. A turn the backend withdrew before any output (for example the
      // CLI is not logged in) also resolves here as cancelled, so if the
      // verdict could not restore the prompt, restore it here (#701).
      if (response.cancelled) {
        void (async () => {
          const userTurn = await awaitUserTurnOutcome(sessionId)
          const store = useChatStore.getState()
          const isSameSend =
            store.sendStartedAt[sessionId] === context?.sendStartedAt
          if (userTurn === 'persisted') return
          if (store.sendingSessionIds[sessionId] && !isSameSend) return
          if (store.sendingSessionIds[sessionId]) {
            store.removeSendingSession(sessionId)
            store.clearExecutingMode(sessionId)
          }
          restoreRejectedSend(sessionId, variables.message)
          if (context?.previous) {
            queryClient.setQueryData(
              chatQueryKeys.session(sessionId),
              context.previous
            )
          }
          queryClient.invalidateQueries({
            queryKey: chatQueryKeys.sessions(worktreeId),
          })
        })()
        return
      }

      // A queued prompt can start before this invoke resolves. Then the cache
      // tail and the running state belong to the new turn — only refetch.
      const store = useChatStore.getState()
      const isSameSend =
        store.sendStartedAt[sessionId] === context?.sendStartedAt
      if (store.sendingSessionIds[sessionId] && !isSameSend) {
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.session(sessionId),
        })
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(worktreeId),
        })
        return
      }

      // Replace this turn's optimistic assistant message (from chat:done) with
      // the complete one from the backend, which has all content_blocks.
      // Tables pinned or checked on the optimistic message follow the new id.
      const cachedMessages = queryClient.getQueryData<Session>(
        chatQueryKeys.session(sessionId)
      )?.messages
      const optimisticId =
        cachedMessages?.[findTurnReplyIndex(cachedMessages)]?.id
      if (optimisticId && optimisticId !== response.id) {
        store.renameTableKeys(sessionId, key =>
          renameTableKeyMessage(key, optimisticId, response.id)
        )
      }
      queryClient.setQueryData<Session>(
        chatQueryKeys.session(sessionId),
        old =>
          old
            ? {
                ...old,
                messages: upsertTurnAssistantMessage(old.messages, response),
              }
            : old
      )

      // The invoke response is terminal too. If chat:done was lost (e.g. a
      // dropped event), finish the turn here so it does not stay running.
      if (store.sendingSessionIds[sessionId]) {
        store.completeSession(sessionId)
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.session(sessionId),
        })
      }

      // Invalidate sessions list to update any metadata
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: async (error, variables, context) => {
      const { sessionId, worktreeId } = variables
      endOwnSend(sessionId)
      // Check for cancellation - invoke errors may not be Error instances
      // so we check both the stringified error and the message property
      const errorStr = String(error)
      // invoke errors are strings, not Error instances — extract from both
      const errorMessage =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : errorStr
      const isCancellation =
        errorStr.includes('cancelled') || errorMessage.includes('cancelled')

      console.log(
        `[SendMutation] onError sessionId=${sessionId} isCancellation=${isCancellation} error=${errorMessage}`,
        {
          currentSending: Object.keys(
            useChatStore.getState().sendingSessionIds
          ),
        }
      )
      // chat:sending marked the Inbox row as running; a send that never
      // started a run gets no chat:error to correct it.
      refreshRecentWorktrees(queryClient)

      if (isCancellation) {
        logger.debug('Message cancelled', { sessionId })
        // Don't rollback - the chat:cancelled event handler preserves the partial response
        return
      }

      // Benign race: the backend queue drain started a run first. Restore a
      // direct submit to the draft so typed text is not lost.
      //
      // After cancel, a brief residual race can still produce this error while
      // the cancelled worker tears down (#329). Do NOT leave sending sticky —
      // that makes the session look unrecoverable until the user cancels again.
      if (isDuplicateSendError(error)) {
        logger.warn('Duplicate send rejected — another run is active', {
          sessionId,
        })
        const { removeSendingSession, clearExecutingMode } =
          useChatStore.getState()
        restoreRejectedSend(sessionId, variables.message)
        removeSendingSession(sessionId)
        clearExecutingMode(sessionId)
        // Drop the optimistic user message by refetching authoritative state
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.session(sessionId),
        })
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(worktreeId),
        })
        return
      }

      // Clean up sending state so session doesn't stay stuck in active status
      const { removeSendingSession, clearExecutingMode, setError } =
        useChatStore.getState()
      removeSendingSession(sessionId)
      clearExecutingMode(sessionId)

      // Disconnect or timeout — the CLI likely ran fine, we just lost the
      // RPC response. Don't rollback (it destroys streamed content the user
      // already saw). Refetch authoritative state from backend disk.
      // Error strings match those thrown in src/lib/transport.ts WsTransport.
      const isDisconnect =
        errorStr.includes('WebSocket disconnected') ||
        errorMessage.includes('WebSocket disconnected')
      const isTimeout =
        errorStr.includes('timed out') || errorMessage.includes('timed out')

      if (isDisconnect || isTimeout) {
        logger.warn('Lost command response, refetching session', {
          sessionId,
          reason: isDisconnect ? 'disconnect' : 'timeout',
        })
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.session(sessionId),
        })
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(worktreeId),
        })
        return
      }

      // The verdict can arrive after the rejection. Keep the optimistic
      // prompt on screen until it does (#927).
      const userTurn = await awaitUserTurnOutcome(sessionId)

      // Sending was cleared above, so a newer send owns the session now.
      if (useChatStore.getState().sendingSessionIds[sessionId]) {
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.session(sessionId),
        })
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(worktreeId),
        })
        return
      }

      // The backend recorded the prompt before it failed (crashed run or a
      // provider rejection). History owns it; refetch instead of rolling back.
      if (userTurn === 'persisted') {
        logger.warn('Error after the prompt was recorded, refetching', {
          sessionId,
          error: errorMessage,
        })
        setError(sessionId, errorMessage || 'Unknown error occurred')
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.session(sessionId),
        })
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(worktreeId),
        })
        toast.error('An error occurred, but your conversation was preserved.', {
          description: errorMessage,
        })
        return
      }

      // Rejected before acceptance (or withdrawn): the prompt is not in
      // history, so put it back and roll the cache back to the pre-send state.
      setError(sessionId, errorMessage || 'Unknown error occurred')

      // The composer is cleared before the async mutation starts.
      restoreRejectedSend(sessionId, variables.message)

      if (context?.previous) {
        queryClient.setQueryData(
          chatQueryKeys.session(sessionId),
          context.previous
        )
      }

      // Invalidate sessions to reflect current run status from backend
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })

      const message = errorMessage || 'Unknown error occurred'
      logger.error('Failed to send message', { error })
      toast.error('Failed to send message', { description: message })
    },
  })
}

/**
 * Hook to clear chat history for a session
 */
export function useClearSessionHistory() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Clearing session history', { sessionId })
      await invoke('clear_session_history', {
        worktreeId,
        worktreePath,
        sessionId,
      })
      logger.info('Session history cleared')
    },
    onSuccess: (_, { sessionId, worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })

      // Clear all session-scoped state
      useChatStore.getState().clearSessionState(sessionId)
      clearSessionScrollState(sessionId)

      toast.success('Chat history cleared')
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to clear session history', { error })
      toast.error('Failed to clear chat history', { description: message })
    },
  })
}

/**
 * Hook to clear chat history for a worktree (legacy)
 * @deprecated Use useClearSessionHistory instead
 */
export function useClearChatHistory() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
    }: {
      worktreeId: string
      worktreePath: string
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Clearing chat history', { worktreeId })
      await invoke('clear_chat_history', { worktreeId, worktreePath })
      logger.info('Chat history cleared')
    },
    onSuccess: (_, { worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.history(worktreeId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
      toast.success('Chat history cleared')
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to clear chat history', { error })
      toast.error('Failed to clear chat history', { description: message })
    },
  })
}

/**
 * Hook to set the selected model for a session
 */
export function useSetSessionModel() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
      model,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
      model: string
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting session model', { sessionId, model })
      await invoke('set_session_model', {
        worktreeId,
        worktreePath,
        sessionId,
        model,
      })
      logger.info('Session model saved')
    },
    onMutate: async ({ sessionId, model }) => {
      await queryClient.cancelQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
      const prev = queryClient.getQueryData(chatQueryKeys.session(sessionId))
      queryClient.setQueryData(
        chatQueryKeys.session(sessionId),
        (old: Record<string, unknown> | undefined) =>
          old ? { ...old, selected_model: model } : old
      )
      return { prev, sessionId }
    },
    onSuccess: (_, { sessionId, worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: (error, _vars, context) => {
      if (context?.prev) {
        queryClient.setQueryData(
          chatQueryKeys.session(context.sessionId),
          context.prev
        )
      }
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to save model selection', { error })
      toast.error('Failed to save model', { description: message })
    },
  })
}

/**
 * Hook to set the backend for a session
 */
export function useSetSessionBackend() {
  // react-doctor-disable-next-line react-doctor/query-mutation-missing-invalidation -- caller chains setSessionModel, which invalidates
  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
      backend,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
      backend: string
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting session backend', { sessionId, backend })
      await invoke('set_session_backend', {
        worktreeId,
        worktreePath,
        sessionId,
        backend,
      })
      logger.info('Session backend saved')
    },
    // No query invalidation here — callers chain setSessionModel after,
    // which handles invalidation (avoids race where refetch overwrites optimistic update)
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to save backend selection', { error })
      toast.error('Failed to save backend', { description: message })
    },
  })
}

/**
 * Hook to set the selected provider (custom CLI profile) for a session
 */
export function useSetSessionProvider() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
      provider,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
      provider: string | null
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting session provider', { sessionId, provider })
      await invoke('set_session_provider', {
        worktreeId,
        worktreePath,
        sessionId,
        provider,
      })
      logger.info('Session provider saved')
    },
    onSuccess: (_, { sessionId, worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to save provider selection', { error })
      toast.error('Failed to save provider', { description: message })
    },
  })
}

/**
 * Hook to set the selected thinking level for a session
 */
export function useSetSessionThinkingLevel() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
      thinkingLevel,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
      thinkingLevel: ThinkingLevel
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting session thinking level', {
        sessionId,
        thinkingLevel,
      })
      await invoke('set_session_thinking_level', {
        worktreeId,
        worktreePath,
        sessionId,
        thinkingLevel,
      })
      logger.info('Session thinking level saved')
    },
    onSuccess: (_, { sessionId, worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to save thinking level selection', { error })
      toast.error('Failed to save thinking level', { description: message })
    },
  })
}

/**
 * Hook to set the selected effort level for a session
 */
export function useSetSessionEffortLevel() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      sessionId,
      effortLevel,
    }: {
      worktreeId: string
      worktreePath: string
      sessionId: string
      effortLevel: EffortLevel
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting session effort level', {
        sessionId,
        effortLevel,
      })
      await invoke('set_session_effort_level', {
        worktreeId,
        worktreePath,
        sessionId,
        effortLevel,
      })
      logger.info('Session effort level saved')
    },
    onSuccess: (_, { sessionId, worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to save effort level selection', { error })
      toast.error('Failed to save effort level', { description: message })
    },
  })
}

/**
 * Hook to set the selected model for a worktree (legacy)
 * @deprecated Use useSetSessionModel instead
 */
export function useSetWorktreeModel() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      model,
    }: {
      worktreeId: string
      worktreePath: string
      model: string
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting worktree model', { worktreeId, model })
      await invoke('set_worktree_model', { worktreeId, worktreePath, model })
      logger.info('Worktree model saved')
    },
    onSuccess: (_, { worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.history(worktreeId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to save model selection', { error })
      toast.error('Failed to save model', { description: message })
    },
  })
}

/**
 * Hook to set the selected thinking level for a worktree (legacy)
 * @deprecated Use useSetSessionThinkingLevel instead
 */
export function useSetWorktreeThinkingLevel() {
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async ({
      worktreeId,
      worktreePath,
      thinkingLevel,
    }: {
      worktreeId: string
      worktreePath: string
      thinkingLevel: ThinkingLevel
    }): Promise<void> => {
      if (!isTauri()) {
        throw new Error('No backend connection')
      }

      logger.debug('Setting worktree thinking level', {
        worktreeId,
        thinkingLevel,
      })
      await invoke('set_worktree_thinking_level', {
        worktreeId,
        worktreePath,
        thinkingLevel,
      })
      logger.info('Worktree thinking level saved')
    },
    onSuccess: (_, { worktreeId }) => {
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.history(worktreeId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
    },
    onError: error => {
      if (isWsDisconnectError(error)) return
      const message =
        error instanceof Error
          ? error.message
          : typeof error === 'string'
            ? error
            : 'Unknown error occurred'
      logger.error('Failed to save thinking level selection', { error })
      toast.error('Failed to save thinking level', { description: message })
    },
  })
}

// ============================================================================
// Chat Cancellation
// ============================================================================

/**
 * Cancel a running Claude chat request for a session
 * Returns true if a process was found and cancelled, false if no process was running
 */
export async function cancelChatMessage(
  sessionId: string,
  worktreeId: string
): Promise<boolean> {
  if (!isTauri()) {
    return false
  }

  try {
    logger.debug('Cancelling chat message', { sessionId, worktreeId })
    const cancelled = await invoke<boolean>('cancel_chat_message', {
      sessionId,
      worktreeId,
    })
    if (cancelled) {
      logger.info('Chat message cancelled', { sessionId })
    }
    return cancelled
  } catch (error) {
    logger.error('Failed to cancel chat message', { error, sessionId })
    return false
  }
}

/**
 * Save a cancelled message to disk
 * Called when a streaming response is cancelled mid-stream
 */
export async function saveCancelledMessage(
  worktreeId: string,
  worktreePath: string,
  sessionId: string,
  content: string,
  toolCalls: { id: string; name: string; input: unknown }[],
  contentBlocks: (
    | { type: 'text'; text: string }
    | { type: 'tool_use'; tool_call_id: string }
  )[]
): Promise<void> {
  if (!isTauri()) {
    return
  }

  try {
    logger.debug('Saving cancelled message', { sessionId })
    await invoke('save_cancelled_message', {
      worktreeId,
      worktreePath,
      sessionId,
      content,
      toolCalls,
      contentBlocks,
    })
    logger.info('Cancelled message saved', { sessionId })
  } catch (error) {
    logger.error('Failed to save cancelled message', { error, sessionId })
  }
}

// ============================================================================
// AskUserQuestion Utilities
// ============================================================================

/**
 * Format question answers into natural language for Claude
 *
 * Example output:
 * "For 'What aspect of Coolify would you like to focus on?', I selected:
 * - v5 development
 * - API improvements
 *
 * Additionally: I'm interested in the new plugin system"
 */
export function formatAnswersAsNaturalLanguage(
  questions: Question[],
  answers: QuestionAnswer[]
): string {
  const parts: string[] = []

  for (const answer of answers) {
    const question = questions[answer.questionIndex]
    if (!question) continue

    const selectedLabels = answer.selectedOptions.flatMap(idx => {
      const label = question.options[idx]?.label
      return label ? [label] : []
    })

    if (selectedLabels.length > 0 || answer.customText) {
      let text = `For "${question.question}"`

      if (selectedLabels.length > 0) {
        text += `, I selected:\n${selectedLabels.map(l => `- ${l}`).join('\n')}`
      }

      if (answer.customText) {
        text +=
          selectedLabels.length > 0
            ? `\n\nAdditionally: ${answer.customText}`
            : `: ${answer.customText}`
      }

      parts.push(text)
    }
  }

  return parts.length > 0
    ? parts.join('\n\n')
    : 'No specific preferences selected.'
}

// ============================================================================
// Plan File Reading
// ============================================================================

/**
 * Read a plan file from disk
 * Used by the frontend to display plan file content in the approval UI
 */
export async function readPlanFile(
  path: string,
  sessionId: string
): Promise<string> {
  if (!isTauri()) {
    throw new Error('No backend connection')
  }

  return invoke<string>('read_plan_file', { path, sessionId })
}

// ============================================================================
// Plan Approval
// ============================================================================

/**
 * Mark a message's plan as approved and persist to disk
 */
export async function markPlanApproved(
  worktreeId: string,
  worktreePath: string,
  sessionId: string,
  messageId: string
): Promise<void> {
  if (!isTauri()) {
    return
  }

  try {
    logger.debug('Marking plan approved', { messageId })
    await invoke('mark_plan_approved', {
      worktreeId,
      worktreePath,
      sessionId,
      messageId,
    })
    logger.info('Plan marked as approved', { messageId })
  } catch (error) {
    logger.error('Failed to mark plan approved', { error, messageId })
    throw error
  }
}

// ============================================================================
// Queue Persistence (cross-client sync)
// ============================================================================

/**
 * Persist an enqueued message to the backend for cross-client sync.
 * Fire-and-forget — Zustand is the optimistic source of truth.
 */
export function persistEnqueue(
  worktreeId: string,
  worktreePath: string,
  sessionId: string,
  message: QueuedMessage
): void {
  invoke('enqueue_message', {
    worktreeId,
    worktreePath,
    sessionId,
    message,
  }).catch(err => {
    logger.error('Failed to persist enqueue', { err, sessionId })
  })
}

/**
 * Persist removal of a specific queued message.
 */
export function persistRemoveQueued(
  worktreeId: string,
  worktreePath: string,
  sessionId: string,
  messageId: string
): void {
  invoke('remove_queued_message', {
    worktreeId,
    worktreePath,
    sessionId,
    messageId,
  }).catch(err => {
    logger.error('Failed to persist remove queued', { err, sessionId })
  })
}

/**
 * Persist a queued message edit (text and attachments).
 * Returns false when the message is no longer queued.
 */
export async function persistUpdateQueued(
  worktreeId: string,
  worktreePath: string,
  sessionId: string,
  messageId: string,
  edit: QueuedMessageEdit
): Promise<boolean> {
  return invoke<boolean>('update_queued_message', {
    worktreeId,
    worktreePath,
    sessionId,
    messageId,
    edit,
  })
}

/**
 * Atomically move a specific queued message to the front of the persisted queue.
 * Returns false when the message is no longer queued (another client dequeued
 * or removed it) — callers must abort their send-now flow in that case.
 */
export async function persistMoveQueuedFront(
  worktreeId: string,
  worktreePath: string,
  sessionId: string,
  messageId: string
): Promise<boolean> {
  return invoke<boolean>('move_queued_message_front', {
    worktreeId,
    worktreePath,
    sessionId,
    messageId,
  })
}

/**
 * Inject a user message into a running Codex turn via app-server `turn/steer`.
 * Throws when the turn already ended or steering is unavailable — callers
 * fall back to cancel+send.
 */
export async function steerCodexTurn(
  worktreeId: string,
  sessionId: string,
  message: string,
  queuedMessage?: QueuedMessage
): Promise<void> {
  await invoke('steer_codex_turn', {
    worktreeId,
    sessionId,
    message,
    queuedMessage,
  })
}

/**
 * Inject a text-only user message into a running OpenCode session via
 * OpenCode's `prompt_async` endpoint. Throws when the OpenCode session is not
 * available or the async prompt request fails — callers fall back to queue or
 * cancel+send.
 */
export async function steerOpencodeTurn(
  worktreeId: string,
  worktreePath: string,
  sessionId: string,
  message: string
): Promise<void> {
  await invoke('steer_opencode_turn', {
    worktreeId,
    worktreePath,
    sessionId,
    message,
  })
}

/**
 * Inject a user message into a running Claude turn through the detached
 * Claude host. Rejects when the run is not host-backed or already finished;
 * callers fall back to the queue.
 */
export async function steerClaudeTurn(
  worktreeId: string,
  sessionId: string,
  message: string
): Promise<void> {
  await invoke('steer_claude_turn', { worktreeId, sessionId, message })
}

/**
 * Inject a user message into a running Pi RPC turn via Jean's detached Pi host.
 * Throws when the host is gone or steering is unavailable — callers fall back
 * to cancel+send.
 */
export async function steerPiTurn(
  worktreeId: string,
  sessionId: string,
  message: string
): Promise<void> {
  await invoke('steer_pi_turn', { worktreeId, sessionId, message })
}

/**
 * Inject a text-only user message into a running Grok ACP turn via
 * `_x.ai/interject`. Throws when no active Grok turn/connection is available —
 * callers fall back to queue/cancel+send.
 */
export async function steerGrokTurn(
  worktreeId: string,
  sessionId: string,
  message: string
): Promise<void> {
  await invoke('steer_grok_turn', { worktreeId, sessionId, message })
}

/**
 * True when send_chat_message rejected because another consumer (backend
 * queue drain, another client, or a concurrent local send) already started
 * a run for the session. Benign race — the message should be requeued.
 */
export function isDuplicateSendError(error: unknown): boolean {
  const message = error instanceof Error ? error.message : String(error ?? '')
  return (
    message.includes('already has an active request') ||
    message.includes('already has a Running run')
  )
}

/**
 * Persist clearing the entire queue for a session.
 */
export function persistClearQueue(
  worktreeId: string,
  worktreePath: string,
  sessionId: string
): void {
  invoke('clear_message_queue', { worktreeId, worktreePath, sessionId }).catch(
    err => {
      logger.error('Failed to persist clear queue', { err, sessionId })
    }
  )
}
