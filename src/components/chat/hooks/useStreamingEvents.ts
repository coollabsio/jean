import { useEffect } from 'react'
import { listen, useWsConnectionStatus } from '@/lib/transport'
import { invoke, invokeForServer } from '@/lib/transport'
import { isNativeApp } from '@/lib/environment'
import { connectedServerIds } from '@/services/run-states'
import { serverConnectionManager } from '@/lib/server-connections'
import { LOCAL_SERVER_ID } from '@/types/server-resource'
import { toast } from 'sonner'
import type { QueryClient } from '@tanstack/react-query'
import { useChatStore } from '@/store/chat-store'
import { registerPendingStreamFlusher } from '@/lib/hydrate-running-snapshot'
import { useUIStore } from '@/store/ui-store'
import {
  chatQueryKeys,
  hasLocalSendInFlight,
  loadSession,
} from '@/services/chat'
import { isTauri, saveWorktreePr, projectsQueryKeys } from '@/services/projects'
import type { Project, Worktree } from '@/types/projects'
import { preferencesQueryKeys } from '@/services/preferences'
import type {
  AppPreferences,
  CliBackend,
  NotificationSound,
} from '@/types/preferences'
import { triggerImmediateGitPoll } from '@/services/git-status'
import {
  getCodexUserInputRequestId,
  isAskUserQuestion,
  isPlanToolCall,
  normalizeCodexQuestions,
  upsertCodexUserInputRequest,
} from '@/types/chat'
import { playNotificationSound } from '@/lib/sounds'
import {
  markSessionOpened,
  markSessionOpenedWhenSeen,
} from '@/lib/session-read'
import {
  notifyIfBackground,
  notifySessionNeedsAttention,
} from '@/lib/session-notifications'
import { findPlanFilePath } from '@/components/chat/tool-call-utils'
import { generateId } from '@/lib/uuid'
import {
  markBackendPersisting,
  clearBackendPersisting,
} from '@/lib/backend-persist-guard'
import type {
  ChunkEvent,
  ExecutionMode,
  PermissionMode,
  ToolUseEvent,
  ToolBlockEvent,
  ToolResultEvent,
  ToolEventEvent,
  SubagentUsageEvent,
  DoneEvent,
  ErrorEvent,
  CancelledEvent,
  UserTurnEvent,
  ThinkingEvent,
  PermissionDeniedEvent,
  CodexCommandApprovalRequestEvent,
  CodexPermissionRequestEvent,
  OpenCodePermissionRequestEvent,
  OpenCodePermissionRepliedEvent,
  CodexUserInputRequestEvent,
  CodexMcpElicitationRequestEvent,
  CodexDynamicToolCallRequestEvent,
  ApiRetryEvent,
  MonitorWaitEvent,
  CompactingEvent,
  CompactedEvent,
  BackendRetryEvent,
  Session,
  WorktreeSessions,
  WakeupFiredEvent,
  WakeupScheduledEvent,
  WakeupCancelledEvent,
  PendingWakeupEntry,
  QueuedMessage,
  ContentBlock,
  ChatMessage,
} from '@/types/chat'
import {
  persistEnqueue,
  bindOwnSend,
  isVerdictForOtherSend,
  markVerdictApplied,
  recordUserTurnOutcome,
  restoreLastSentPrompt,
  saveCancelledMessage,
  upsertTurnAssistantMessage,
} from '@/services/chat'
import {
  applySessionSettingToSession,
  type SessionSettingKey,
} from '@/components/chat/hooks/session-setting-sync'
import {
  hasMeaningfulAssistantPayload,
  shouldHydrateCompletedSessionFromBackend,
} from '@/components/chat/hooks/completion-hydration'
import {
  STREAMING_FRAME_FALLBACK_MS,
  shouldThrottleStreamingFlush,
  streamingFlushDelayMs,
} from '@/lib/streaming-flush'
import {
  handleCliAuthError,
  isCliAuthError,
  isCodexBubblewrapError,
  rewriteCodexBubblewrapErrorMessage,
} from '@/lib/cli-auth'
import {
  parseServerResourceKey,
  serverResourceKey,
} from '@/lib/server-resource'
import { isLivePermissionRequest } from '@/components/chat/permission-approval-utils'
import { isWindowActive } from '@/lib/native-window'
import {
  RUN_END_REFRESH_DELAY_MS,
  patchRecentSession,
  refreshRecentWorktrees,
} from '@/lib/recent-worktree-cache'
import { clearLiveRequests } from '@/services/live-requests'

interface UseStreamingEventsParams {
  queryClient: QueryClient
}

function getTextContentFromBlocks(
  contentBlocks: Session['messages'][number]['content_blocks'] | undefined
): string {
  if (!contentBlocks?.length) return ''

  return contentBlocks
    .flatMap(block => (block.type === 'text' && block.text ? [block.text] : []))
    .join('')
}

const CLAUDE_COMPACTION_SUMMARY_PREFIX =
  'This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.'

function isClaudeCompactionSummaryText(text: string): boolean {
  return text.trimStart().startsWith(CLAUDE_COMPACTION_SUMMARY_PREFIX)
}

/**
 * Steer texts the user added to a turn that was then withdrawn (cancelled
 * before any output). They live only in the cancelled tail of the cache, so
 * they must go back to the composer with the prompt or they are lost.
 */
export function withdrawnSteerTexts(messages: ChatMessage[] | undefined) {
  const tail: ChatMessage[] = []
  for (let i = (messages?.length ?? 0) - 1; i >= 0; i--) {
    const message = messages?.[i]
    if (!message || message.role === 'user') break
    tail.unshift(message)
  }
  return tail
    .filter(m => m.cancelled)
    .flatMap(m => m.content_blocks ?? [])
    .flatMap(block =>
      block.type === 'user_input' && block.text.trim() ? [block.text] : []
    )
}

function sanitizeCancelledContentBlocks(
  contentBlocks: ContentBlock[] | undefined
): ContentBlock[] | undefined {
  if (!contentBlocks) return undefined
  return contentBlocks.filter(
    block => block.type !== 'text' || !isClaudeCompactionSummaryText(block.text)
  )
}

/**
 * Replace the cached session with the backend copy. When `accept` rejects the
 * fetched session, the cache is left untouched and no refetch is triggered.
 */
async function hydrateCompletedSessionFromBackend(
  queryClient: QueryClient,
  sessionId: string,
  worktreeId: string,
  accept?: (session: Session) => boolean
): Promise<Session | null> {
  const invalidateSession = () =>
    queryClient.invalidateQueries({
      queryKey: chatQueryKeys.session(sessionId),
    })
  const worktreePath = useChatStore.getState().worktreePaths[worktreeId]
  if (!worktreePath) {
    if (!accept) invalidateSession()
    return null
  }

  try {
    const session = await loadSession(
      queryClient,
      sessionId,
      worktreeId,
      worktreePath
    )
    if (accept && !accept(session)) return null
    queryClient.setQueryData(chatQueryKeys.session(sessionId), session)
    invalidateSession()
    return session
  } catch (error) {
    console.error(
      '[useStreamingEvents] Failed to hydrate completed session from backend:',
      error
    )
    invalidateSession()
    return null
  }
}

export const backendRetryToastId = (sessionId: string) =>
  `backend-retry-${sessionId}`

export function formatBackendRetryToast(
  event: Pick<BackendRetryEvent, 'attempt' | 'delay_ms'>,
  label: string
): string {
  const seconds = Math.max(1, Math.round(event.delay_ms / 1000))
  const wait = seconds < 60 ? `${seconds}s` : `${Math.round(seconds / 60)} min`
  const retry = `retry ${event.attempt} in ${wait}`
  return label
    ? `Provider request failed: ${label}, ${retry}`
    : `Provider request failed, ${retry}`
}

/**
 * Look up project/worktree/session names from query cache for display in toasts.
 * Returns a formatted label like "project / worktree / session" with graceful fallback.
 */
function lookupSessionLabel(
  queryClient: QueryClient,
  sessionId: string,
  worktreeId: string
): string {
  let projectName: string | undefined
  let worktreeName: string | undefined
  let sessionName: string | undefined

  // Look up session name from sessions cache
  const sessionsData = queryClient.getQueriesData<WorktreeSessions>({
    queryKey: ['chat', 'sessions'],
  })
  for (const [, data] of sessionsData) {
    const match = data?.sessions?.find(s => s.id === sessionId)
    if (match) {
      sessionName = match.name
      break
    }
  }

  // Look up worktree name and project name from worktrees cache
  const worktreesData = queryClient.getQueriesData<Worktree[]>({
    queryKey: [...projectsQueryKeys.all, 'worktrees'],
  })
  for (const [, worktrees] of worktreesData) {
    const match = worktrees?.find(w => w.id === worktreeId)
    if (match) {
      worktreeName = match.name
      // Look up project name
      const projects = queryClient.getQueryData<Project[]>(
        projectsQueryKeys.list()
      )
      projectName = projects?.find(p => p.id === match.project_id)?.name
      break
    }
  }

  const parts = [projectName, worktreeName, sessionName].filter(Boolean)
  return parts.length > 0 ? parts.join(' / ') : ''
}

/** Keeps the Inbox row of a run that ended on screen out of "unread". */
function openedNow(seen: boolean): Pick<Session, 'last_opened_at'> {
  return seen && isWindowActive()
    ? { last_opened_at: Math.floor(Date.now() / 1000) }
    : {}
}

/**
 * Hook that sets up global event listeners for streaming events from the Jean core.
 * Events include session_id for routing to the correct session.
 *
 * Handles: chat:chunk, chat:tool_use, chat:tool_block, chat:thinking,
 * chat:tool_result, chat:permission_denied, chat:done, chat:error,
 * chat:cancelled, chat:compacted
 */
export default function useStreamingEvents({
  queryClient,
}: UseStreamingEventsParams): void {
  // Re-run effect when WS connects so listeners are registered in web mode
  const wsConnected = useWsConnectionStatus()

  useEffect(() => {
    if (!isTauri()) return

    const {
      appendStreamingChunk,
      addToolCall,
      updateToolCallOutput,
      appendToolEvent,
      addToolBlock,
      addThinkingBlock,
      addUserInputBlock,
      addSendingSession,
    } = useChatStore.getState()
    const cancelledRunIds = new Map<string, Set<string>>()
    const cancelledUntaggedSessionIds = new Set<string>()

    // Fire a native OS banner for a session lifecycle event, gated by the
    // desktop_notifications_enabled preference. Body = session name.
    // Waiting-for-input uses notifySessionNeedsAttention so approvals still
    // notify when Jean is focused on a different session (issue #626).
    const notifySession = (
      sessionId: string,
      title: string,
      kind: 'waiting' | 'lifecycle' = 'lifecycle'
    ): void => {
      const prefs = queryClient.getQueryData<AppPreferences>(
        preferencesQueryKeys.preferences()
      )
      if (prefs?.desktop_notifications_enabled === false) return
      const name =
        queryClient
          .getQueryData<Session>(chatQueryKeys.session(sessionId))
          ?.name?.trim() || `Session ${sessionId.slice(0, 8)}`
      if (kind === 'waiting') {
        notifySessionNeedsAttention(sessionId, title, name)
      } else {
        notifyIfBackground(title, name)
      }
    }

    // Play the configured waiting sound (settings preview + chat:done share this).
    // Used for mid-run Codex approvals so the user hears they need to act.
    const playWaitingSound = (): void => {
      const prefs = queryClient.getQueryData<AppPreferences>(
        preferencesQueryKeys.preferences()
      )
      const waitingSound = (prefs?.waiting_sound ?? 'none') as NotificationSound
      playNotificationSound(waitingSound, {
        webAccessSoundsEnabled: prefs?.web_access_sounds_enabled ?? true,
      })
    }

    // Hydrate ScheduleWakeup indicator store from backend so reloads do not
    // show historical tool_use blocks stuck in the "pending" spinner state.
    // Native asks each connected server and scopes remote session ids.
    const hydrateWakeups = (
      entries: PendingWakeupEntry[],
      serverId?: string
    ) => {
      const store = useChatStore.getState()
      for (const entry of entries) {
        store.setScheduledWakeup(
          entry.wakeup.tool_call_id,
          {
            ...entry.wakeup,
            status: 'pending',
          },
          serverId && serverId !== LOCAL_SERVER_ID
            ? serverResourceKey({ serverId, resourceId: entry.session_id })
            : entry.session_id
        )
      }
    }
    const logWakeupError = (err: unknown) => {
      console.error('[useStreamingEvents] list_pending_wakeups failed:', err)
    }
    // A server is asked each time it comes online: on the phone the machines
    // connect after this hook mounts, and a reconnect can miss wakeup events.
    let unsubscribeWakeupServers: (() => void) | undefined
    if (isNativeApp()) {
      const hydratedServers = new Set<string>()
      const hydrateOnlineServers = () => {
        const online = new Set<string>(connectedServerIds())
        for (const serverId of hydratedServers) {
          if (!online.has(serverId)) hydratedServers.delete(serverId)
        }
        for (const serverId of online) {
          if (hydratedServers.has(serverId)) continue
          hydratedServers.add(serverId)
          invokeForServer<PendingWakeupEntry[]>(
            serverId,
            'list_pending_wakeups'
          )
            .then(entries => hydrateWakeups(entries, serverId))
            .catch(logWakeupError)
        }
      }
      hydrateOnlineServers()
      unsubscribeWakeupServers =
        serverConnectionManager.subscribe(hydrateOnlineServers)
    } else {
      invoke<PendingWakeupEntry[]>('list_pending_wakeups')
        .then(entries => hydrateWakeups(entries))
        .catch(logWakeupError)
    }

    // Sync sending state across clients (web <-> native)
    const unlistenSending = listen<{
      session_id: string
      worktree_id: string
      user_message: string
      user_message_id?: string
      execution_mode?: 'plan' | 'build' | 'yolo'
    }>('chat:sending', event => {
      const {
        session_id,
        worktree_id: wtId,
        user_message,
        user_message_id,
        execution_mode,
      } = event.payload
      cancelledUntaggedSessionIds.delete(session_id)
      if (user_message_id) bindOwnSend(session_id, user_message_id)
      // Check if THIS client initiated the send (sender calls addSendingSession
      // before sendMessage.mutate, so it's already in sendingSessionIds).
      const isSender = !!useChatStore.getState().sendingSessionIds[session_id]
      // A new turn supersedes the previous turn's waiting state and denials.
      // It also drops tool calls/blocks that pauseSession kept for a question or
      // plan: otherwise non-sender clients (web access, queue, MCP) re-show the
      // old question and bake it into the next chat:done message (#779).
      // chat:sending is emitted before the new run starts, so no new-run tool
      // events can be lost here.
      useChatStore.setState(state => {
        if (
          !state.waitingForInputSessionIds[session_id] &&
          !state.reviewingSessions[session_id] &&
          !state.pendingPermissionDenials[session_id] &&
          !state.deniedMessageContext[session_id] &&
          !state.activeToolCalls[session_id] &&
          !state.streamingContentBlocks[session_id]
        ) {
          return state
        }
        const { [session_id]: _toolCalls, ...activeToolCalls } =
          state.activeToolCalls
        const { [session_id]: _blocks, ...streamingContentBlocks } =
          state.streamingContentBlocks
        const { [session_id]: _waiting, ...waitingForInputSessionIds } =
          state.waitingForInputSessionIds
        const { [session_id]: _reviewing, ...reviewingSessions } =
          state.reviewingSessions
        const { [session_id]: _denials, ...pendingPermissionDenials } =
          state.pendingPermissionDenials
        const { [session_id]: _context, ...deniedMessageContext } =
          state.deniedMessageContext
        return {
          waitingForInputSessionIds,
          reviewingSessions,
          pendingPermissionDenials,
          deniedMessageContext,
          activeToolCalls,
          streamingContentBlocks,
        }
      })
      // The sender marked itself before invoking; this covers other clients.
      addSendingSession(session_id, undefined, false)
      if (execution_mode) {
        useChatStore.getState().setExecutingMode(session_id, execution_mode)
      }
      queryClient.setQueryData<Session>(
        chatQueryKeys.session(session_id),
        old =>
          old
            ? {
                ...old,
                waiting_for_input: false,
                waiting_for_input_type: null,
                is_reviewing: false,
                pending_permission_denials: [],
                denied_message_context: undefined,
                last_run_status: 'running',
                last_run_execution_mode:
                  execution_mode ?? old.last_run_execution_mode,
              }
            : old
      )
      // The backend invalidates the Inbox list once the run is on disk.
      patchRecentSession(queryClient, session_id, {
        last_run_status: 'running',
        waiting_for_input: false,
        is_reviewing: false,
      })
      // Only invalidate for non-sender clients. The sender already has correct
      // optimistic state; refetching can overwrite it with stale disk data
      // (especially on WebSocket where dispatch is concurrent).
      if (!isSender) {
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(wtId),
        })
      }
      // Add the user message to the session cache so cross-client viewers
      // see it immediately. Skip if this client already has the message
      // (the sender added it via onMutate optimistic update).
      if (user_message) {
        queryClient.setQueryData<Session>(
          chatQueryKeys.session(session_id),
          old => {
            if (!old) return old
            const lastMsg = old.messages.at(-1)
            // Skip if the last message already matches (sender's optimistic update)
            if (lastMsg?.role === 'user' && lastMsg.content === user_message) {
              return old
            }
            return {
              ...old,
              messages: [
                ...old.messages,
                {
                  id: `sending-${session_id}-${Date.now()}`,
                  session_id,
                  role: 'user' as const,
                  content: user_message,
                  timestamp: Math.floor(Date.now() / 1000),
                  tool_calls: [],
                },
              ],
            }
          }
        )
      }
    })

    // Buffer chunks and flush on animation frames to avoid per-chunk re-renders.
    // Codex app-server sends very frequent deltas; without batching, each delta
    // triggers 2 store mutations + full StreamingMessage re-render.
    // Once a session's streamed text is long, cap flushes (~30Hz) so WebKitGTK
    // does not re-parse markdown + repaint at full token rate (issue #129).
    let chunkBuffer: Record<string, string> = {}
    let chunkRafId: number | null = null
    let chunkTimeoutId: ReturnType<typeof setTimeout> | null = null
    let lastChunkFlushAt = 0

    function clearChunkFlushSchedule() {
      if (chunkRafId !== null) {
        cancelAnimationFrame(chunkRafId)
        chunkRafId = null
      }
      if (chunkTimeoutId !== null) {
        clearTimeout(chunkTimeoutId)
        chunkTimeoutId = null
      }
    }

    function flushChunkBuffer() {
      clearChunkFlushSchedule()
      lastChunkFlushAt = performance.now()
      for (const [sid, buffered] of Object.entries(chunkBuffer)) {
        // Single atomic set() updates both streamingContents (string fallback,
        // load-bearing for resume/dedupe/error paths) and streamingContentBlocks
        // — one subscriber sweep per frame instead of two.
        appendStreamingChunk(sid, buffered)
      }
      chunkBuffer = {}
    }

    function scheduleChunkFlush() {
      if (chunkRafId !== null || chunkTimeoutId !== null) return

      const store = useChatStore.getState()
      const needsThrottle = Object.entries(chunkBuffer).some(
        ([sid, buffered]) =>
          shouldThrottleStreamingFlush(
            store.streamingContents[sid]?.length ?? 0,
            buffered.length
          )
      )

      if (needsThrottle) {
        const delay = streamingFlushDelayMs(lastChunkFlushAt, performance.now())
        if (delay > 0) {
          chunkTimeoutId = setTimeout(() => {
            chunkTimeoutId = null
            flushChunkBuffer()
          }, delay)
          return
        }
      }

      // Some webviews can stop animation frames while the process continues to
      // receive backend events. Keep a timer fallback so live output cannot stay
      // buffered until the user changes sessions.
      chunkTimeoutId = setTimeout(() => {
        chunkTimeoutId = null
        flushChunkBuffer()
      }, STREAMING_FRAME_FALLBACK_MS)
      chunkRafId = requestAnimationFrame(flushChunkBuffer)
    }

    const unlistenChunk = listen<ChunkEvent>('chat:chunk', event => {
      const { session_id, content, run_id: eventRunId } = event.payload
      // Guard: drop stale chunks for sessions already cancelled/completed.
      // Without this, late events re-add the session to sendingSessionIds
      // after cancelSession() cleared it, causing the response to "still arrive".
      const currentState = useChatStore.getState()
      const cancelledRunsForSession = cancelledRunIds.get(session_id)
      if (eventRunId && cancelledRunsForSession?.has(eventRunId)) {
        return
      }
      if (!eventRunId && cancelledUntaggedSessionIds.has(session_id)) {
        return
      }
      if (
        currentState.reviewingSessions[session_id] &&
        !currentState.sendingSessionIds[session_id]
      ) {
        return
      }
      const replayFilteredContent =
        useChatStore
          .getState()
          .consumeStreamingReplayText(session_id, content) ?? ''
      if (!replayFilteredContent) return
      // Output means the provider accepted the turn: the held queue can run.
      if (currentState.queueHeld[session_id]) {
        currentState.setQueueHeld(session_id, false)
      }
      // Ensure session is marked as sending (recovers state after refresh)
      addSendingSession(session_id, undefined, false)
      // Accumulate into buffer
      chunkBuffer[session_id] =
        (chunkBuffer[session_id] ?? '') + replayFilteredContent
      // Schedule flush (rAF for short streams; capped interval when long)
      scheduleChunkFlush()
    })

    const unlistenToolUse = listen<ToolUseEvent>('chat:tool_use', event => {
      const { session_id, id, name, input, parent_tool_use_id } = event.payload
      const toolCall = { id, name, input, parent_tool_use_id }
      addToolCall(session_id, toolCall)

      // Auto-switch Jean's mode when Claude enters plan mode
      if (name === 'EnterPlanMode') {
        useChatStore.getState().setExecutionMode(session_id, 'plan')
      }

      // Note: Do NOT pauseSession here for question tools.
      // For OpenCode, the HTTP POST is still in-flight (blocking until answered).
      // Pausing here would clear sendingSessionIds, unmounting StreamingMessage
      // before any persisted message exists — leaving the question UI with nowhere
      // to render. Instead, let StreamingMessage render the question inline via
      // buildTimeline(). When the user answers, the POST unblocks, chat:done fires,
      // and the normal completion flow handles pause/complete.
    })

    const unlistenToolBlock = listen<ToolBlockEvent>(
      'chat:tool_block',
      event => {
        const { session_id, tool_call_id } = event.payload
        if (
          useChatStore
            .getState()
            .consumeStreamingReplayToolBlock(session_id, tool_call_id)
        ) {
          return
        }
        // Buffered text/thinking arrived before this tool; commit it first so
        // the tool block lands after it (not above it) while streaming.
        flushPendingStreamFor(session_id)
        addToolBlock(session_id, tool_call_id)
      }
    )

    // Buffer thinking deltas and flush on animation frames (same pattern as chunks).
    // OpenCode/Codex stream thinking as frequent small deltas; without batching,
    // each delta triggers a store mutation + re-render. Long thinking streams
    // use the same ~30Hz cap as text chunks (issue #129).
    let thinkingBuffer: Record<string, string> = {}
    let thinkingRafId: number | null = null
    let thinkingTimeoutId: ReturnType<typeof setTimeout> | null = null
    let lastThinkingFlushAt = 0

    function clearThinkingFlushSchedule() {
      if (thinkingRafId !== null) {
        cancelAnimationFrame(thinkingRafId)
        thinkingRafId = null
      }
      if (thinkingTimeoutId !== null) {
        clearTimeout(thinkingTimeoutId)
        thinkingTimeoutId = null
      }
    }

    function flushThinkingBuffer() {
      clearThinkingFlushSchedule()
      lastThinkingFlushAt = performance.now()
      for (const [sid, buffered] of Object.entries(thinkingBuffer)) {
        addThinkingBlock(sid, buffered)
      }
      thinkingBuffer = {}
    }

    /**
     * Commit one session's buffered thinking + text immediately. Call before
     * adding ordered content blocks (tool/user-input) so they land after the
     * text that preceded them. Pending timers stay armed for other sessions.
     */
    function flushPendingStreamFor(sessionId: string) {
      const thinking = thinkingBuffer[sessionId]
      if (thinking) {
        const { [sessionId]: _thinking, ...restThinking } = thinkingBuffer
        thinkingBuffer = restThinking
        addThinkingBlock(sessionId, thinking)
      }
      const text = chunkBuffer[sessionId]
      if (text) {
        const { [sessionId]: _text, ...restChunks } = chunkBuffer
        chunkBuffer = restChunks
        appendStreamingChunk(sessionId, text)
      }
    }

    const unregisterStreamFlusher = registerPendingStreamFlusher(
      flushPendingStreamFor
    )

    function scheduleThinkingFlush() {
      if (thinkingRafId !== null || thinkingTimeoutId !== null) return

      const store = useChatStore.getState()
      const needsThrottle = Object.entries(thinkingBuffer).some(
        ([sid, buffered]) => {
          const existing = (store.streamingContentBlocks[sid] ?? [])
            .filter(
              (block): block is { type: 'thinking'; thinking: string } =>
                block.type === 'thinking'
            )
            .reduce((sum, block) => sum + block.thinking.length, 0)
          return shouldThrottleStreamingFlush(existing, buffered.length)
        }
      )

      if (needsThrottle) {
        const delay = streamingFlushDelayMs(
          lastThinkingFlushAt,
          performance.now()
        )
        if (delay > 0) {
          thinkingTimeoutId = setTimeout(() => {
            thinkingTimeoutId = null
            flushThinkingBuffer()
          }, delay)
          return
        }
      }

      thinkingTimeoutId = setTimeout(() => {
        thinkingTimeoutId = null
        flushThinkingBuffer()
      }, STREAMING_FRAME_FALLBACK_MS)
      thinkingRafId = requestAnimationFrame(flushThinkingBuffer)
    }

    const unlistenThinking = listen<ThinkingEvent>('chat:thinking', event => {
      const { session_id, content } = event.payload
      const replayFilteredContent =
        useChatStore
          .getState()
          .consumeStreamingReplayThinking(session_id, content) ?? ''
      if (!replayFilteredContent) return
      thinkingBuffer[session_id] =
        (thinkingBuffer[session_id] ?? '') + replayFilteredContent
      scheduleThinkingFlush()
    })

    // User text injected into a running turn (Codex turn/steer) — render
    // inline in the streaming message as a user-style bubble.
    const unlistenSteered = listen<{
      session_id: string
      worktree_id: string
      text: string
    }>('chat:steered', event => {
      const { session_id, text } = event.payload
      if (
        useChatStore
          .getState()
          .consumeStreamingReplayUserInput(session_id, text)
      ) {
        return
      }
      flushPendingStreamFor(session_id)
      addUserInputBlock(session_id, text)
    })

    // Handle tool result events (tool execution output)
    const unlistenToolResult = listen<ToolResultEvent>(
      'chat:tool_result',
      event => {
        const {
          session_id,
          tool_use_id,
          output,
          is_error,
          full_output_length,
        } = event.payload

        // Check if this tool was in pending denials - if so, it ran anyway
        // (e.g., yolo mode, or tool was pre-approved via allowedTools)
        const { pendingPermissionDenials, setPendingDenials, activeToolCalls } =
          useChatStore.getState()
        const denials = pendingPermissionDenials[session_id]
        if (denials?.some(d => d.tool_use_id === tool_use_id)) {
          // Remove this tool from pending denials since it already ran
          const remainingDenials = denials.filter(
            d => d.tool_use_id !== tool_use_id
          )
          setPendingDenials(session_id, remainingDenials)
        }

        // Look up the tool call to get its name
        const toolCalls = activeToolCalls[session_id] ?? []
        const toolCall = toolCalls.find(tc => tc.id === tool_use_id)

        // For question tools, don't overwrite — we store JSON-encoded answer data
        // in the output at answer time (see useMessageHandlers handleQuestionAnswer)
        if (toolCall?.name === 'question' && toolCall?.output) return

        // For Monitor, notifications stream through chat:tool_event into
        // `events`. Writing .output here would render the same text again
        // in both the "Final output" block and the outer raw-output panel.
        if (toolCall?.name === 'Monitor') return

        // For Read tools, store empty placeholder instead of full content (can be large).
        // Read output is never rendered (see shouldRenderRawOutput), so live and
        // reloaded history look the same.
        updateToolCallOutput(
          session_id,
          tool_use_id,
          toolCall?.name === 'Read' ? '' : output,
          is_error,
          toolCall?.name === 'Read' ? undefined : full_output_length
        )
      }
    )

    // Handle live tool events (Monitor notifications, status changes, etc.)
    const unlistenToolEvent = listen<ToolEventEvent>(
      'chat:tool_event',
      event => {
        const { session_id, tool_use_id, kind, payload, ts_ms } = event.payload
        appendToolEvent(session_id, tool_use_id, {
          kind,
          payload,
          ts_ms,
        })
      }
    )

    // Claude subagent (Task/Agent) token/tool/time totals
    const unlistenSubagentUsage = listen<SubagentUsageEvent>(
      'chat:subagent_usage',
      event => {
        const { session_id, tool_use_id, usage } = event.payload
        useChatStore
          .getState()
          .setToolCallSubagentUsage(session_id, tool_use_id, usage)
      }
    )

    // Handle permission denied events (tools that require approval)
    const unlistenPermissionDenied = listen<PermissionDeniedEvent>(
      'chat:permission_denied',
      event => {
        const { session_id, worktree_id, denials } = event.payload
        const {
          setPendingDenials,
          pendingPermissionDenials,
          lastSentMessages,
          setDeniedMessageContext,
          executionModes,
          thinkingLevels,
          selectedModels,
          worktreePaths,
        } = useChatStore.getState()

        // Live Claude request (Supervised): the run waits for the answer.
        // Add it to the card; do not persist it, its rpc_id dies with the run.
        if (denials.some(isLivePermissionRequest)) {
          const current = pendingPermissionDenials[session_id] ?? []
          setPendingDenials(session_id, [
            ...current.filter(
              d => !denials.some(denial => denial.rpc_id === d.rpc_id)
            ),
            ...denials,
          ])
          playWaitingSound()
          notifySession(session_id, 'Needs your input', 'waiting')
          return
        }

        // Store the denials for the approval UI
        setPendingDenials(session_id, denials)

        // Store the message context for re-send
        const originalMessage = lastSentMessages[session_id]
        if (originalMessage) {
          setDeniedMessageContext(session_id, {
            message: originalMessage,
            model: selectedModels[session_id],
            executionMode: executionModes[session_id] ?? 'build',
            thinkingLevel: thinkingLevels[session_id] ?? 'off',
          })
        }

        const worktreePath = worktreePaths[worktree_id]
        if (worktreePath) {
          invoke('update_session_state', {
            worktreeId: worktree_id,
            worktreePath,
            sessionId: session_id,
            waitingForInput: true,
            pendingPermissionDenials: denials,
          }).catch(err => {
            console.error(
              '[useStreamingEvents] Failed to persist Claude permission denial:',
              err
            )
          })
        }
      }
    )

    const persistCodexPendingState = (
      sessionId: string,
      worktreeId: string,
      updates: Record<string, unknown>
    ) => {
      const worktreePath = useChatStore.getState().worktreePaths[worktreeId]
      if (!worktreePath) return
      invoke('update_session_state', {
        worktreeId,
        worktreePath,
        sessionId,
        waitingForInput: true,
        ...updates,
      }).catch(err => {
        console.error(
          '[useStreamingEvents] Failed to persist Codex pending request:',
          err
        )
      })
    }

    const enqueueCodexMcpElicitation = (
      sessionId: string,
      worktreeId: string,
      request: CodexMcpElicitationRequestEvent['request']
    ) => {
      const { setPendingCodexMcpElicitationRequests, setWaitingForInput } =
        useChatStore.getState()
      const current =
        useChatStore.getState().pendingCodexMcpElicitationRequests[sessionId] ??
        []
      const next = [...current, request]
      setPendingCodexMcpElicitationRequests(sessionId, next)
      setWaitingForInput(sessionId, true)
      playWaitingSound()
      notifySession(sessionId, 'Needs your input', 'waiting')
      persistCodexPendingState(sessionId, worktreeId, {
        pendingCodexMcpElicitationRequests: next,
      })
    }

    const unlistenCodexPermissionRequest = listen<CodexPermissionRequestEvent>(
      'chat:codex_permission_request',
      event => {
        const { session_id, worktree_id, request } = event.payload
        const { setPendingCodexPermissionRequests, setWaitingForInput } =
          useChatStore.getState()
        const current =
          useChatStore.getState().pendingCodexPermissionRequests[session_id] ??
          []
        // Replayed events (reload, reconnect) must not add the card twice
        if (current.some(r => r.rpc_id === request.rpc_id)) return
        const next = [...current, request]
        setPendingCodexPermissionRequests(session_id, next)
        setWaitingForInput(session_id, true)
        playWaitingSound()
        notifySession(session_id, 'Needs your input', 'waiting')
        persistCodexPendingState(session_id, worktree_id, {
          pendingCodexPermissionRequests: next,
        })
      }
    )

    const unlistenOpencodePermissionRequest =
      listen<OpenCodePermissionRequestEvent>(
        'chat:opencode_permission_request',
        event => {
          const { session_id, worktree_id, request } = event.payload
          const { setPendingOpencodePermissionRequests, setWaitingForInput } =
            useChatStore.getState()
          const current =
            useChatStore.getState().pendingOpencodePermissionRequests[
              session_id
            ] ?? []
          // Deduplicate by request_id (SSE reconnects can redeliver)
          if (current.some(r => r.request_id === request.request_id)) {
            return
          }
          const next = [...current, request]
          setPendingOpencodePermissionRequests(session_id, next)
          setWaitingForInput(session_id, true)
          playWaitingSound()
          notifySession(session_id, 'Needs your input')
          persistCodexPendingState(session_id, worktree_id, {
            pendingOpencodePermissionRequests: next,
          })
        }
      )

    const unlistenOpencodePermissionReplied =
      listen<OpenCodePermissionRepliedEvent>(
        'chat:opencode_permission_replied',
        event => {
          const { session_id, worktree_id, request_id } = event.payload
          const { setPendingOpencodePermissionRequests, setWaitingForInput } =
            useChatStore.getState()
          const current =
            useChatStore.getState().pendingOpencodePermissionRequests[
              session_id
            ] ?? []
          if (current.length === 0) return
          const next = current.filter(r => r.request_id !== request_id)
          if (next.length === current.length) return
          setPendingOpencodePermissionRequests(session_id, next)
          if (next.length === 0) {
            setWaitingForInput(session_id, false)
          }
          persistCodexPendingState(session_id, worktree_id, {
            pendingOpencodePermissionRequests: next,
          })
        }
      )

    const unlistenCodexCommandApprovalRequest =
      listen<CodexCommandApprovalRequestEvent>(
        'chat:codex_command_approval_request',
        event => {
          const { session_id, worktree_id, request } = event.payload
          const { setPendingCodexCommandApprovalRequests, setWaitingForInput } =
            useChatStore.getState()
          const current =
            useChatStore.getState().pendingCodexCommandApprovalRequests[
              session_id
            ] ?? []
          // Replayed events (reload, reconnect) must not add the card twice
          if (current.some(r => r.rpc_id === request.rpc_id)) return
          const next = [...current, request]
          setPendingCodexCommandApprovalRequests(session_id, next)
          setWaitingForInput(session_id, true)
          playWaitingSound()
          notifySession(session_id, 'Needs your input', 'waiting')
          persistCodexPendingState(session_id, worktree_id, {
            pendingCodexCommandApprovalRequests: next,
          })
        }
      )

    const unlistenDevinPermissionResolved = listen<{
      session_id: string
      worktree_id: string
      rpc_id: number
    }>('chat:devin_permission_resolved', event => {
      const { session_id, worktree_id, rpc_id } = event.payload
      const store = useChatStore.getState()
      const current = store.getPendingCodexCommandApprovalRequests(session_id)
      const next = current.filter(request => request.rpc_id !== rpc_id)
      // A late response from a cancelled turn must not clear a newer request.
      if (next.length === current.length) return
      store.setPendingCodexCommandApprovalRequests(session_id, next)
      const waiting = next.length > 0
      store.setWaitingForInput(session_id, waiting)
      persistCodexPendingState(session_id, worktree_id, {
        pendingCodexCommandApprovalRequests: next,
        waitingForInput: waiting,
      })
    })

    const unlistenCodexUserInputRequest = listen<CodexUserInputRequestEvent>(
      'chat:codex_user_input_request',
      event => {
        const { session_id, worktree_id, request } = event.payload
        const {
          setPendingCodexUserInputRequests,
          setWaitingForInput,
          addToolCall,
          addToolBlock,
        } = useChatStore.getState()
        const current =
          useChatStore.getState().pendingCodexUserInputRequests[session_id] ??
          []
        const next = upsertCodexUserInputRequest(current, request)
        setPendingCodexUserInputRequests(session_id, next)
        setWaitingForInput(session_id, true)

        const questions = normalizeCodexQuestions(request.questions)

        const toolCall = {
          id: getCodexUserInputRequestId(request),
          name: 'AskUserQuestion',
          input: { questions },
        }
        addToolCall(session_id, toolCall)
        flushPendingStreamFor(session_id)
        addToolBlock(session_id, toolCall.id)

        if (next === current) return

        playWaitingSound()
        notifySession(session_id, 'Needs your input', 'waiting')
        persistCodexPendingState(session_id, worktree_id, {
          pendingCodexUserInputRequests: next,
        })
      }
    )

    const unlistenCodexMcpElicitation = listen<CodexMcpElicitationRequestEvent>(
      'chat:codex_mcp_elicitation_request',
      event => {
        const { session_id, worktree_id, request } = event.payload
        const enabledMcpServers =
          useChatStore.getState().enabledMcpServers[session_id] ?? []

        if (enabledMcpServers.includes(request.server_name)) {
          invoke('respond_codex_mcp_elicitation', {
            sessionId: session_id,
            rpcId: request.rpc_id,
            action: 'accept',
          }).catch(err => {
            console.error(
              '[useStreamingEvents] Failed to auto-accept Codex MCP elicitation:',
              err
            )
            enqueueCodexMcpElicitation(session_id, worktree_id, request)
          })
          return
        }

        enqueueCodexMcpElicitation(session_id, worktree_id, request)
      }
    )

    const unlistenCodexDynamicToolCall =
      listen<CodexDynamicToolCallRequestEvent>(
        'chat:codex_dynamic_tool_call_request',
        event => {
          const { session_id, worktree_id, request } = event.payload
          const { setPendingCodexDynamicToolCallRequests, setWaitingForInput } =
            useChatStore.getState()
          const current =
            useChatStore.getState().pendingCodexDynamicToolCallRequests[
              session_id
            ] ?? []
          // Replayed events (reload, reconnect) must not add the card twice
          if (current.some(r => r.rpc_id === request.rpc_id)) return
          const next = [...current, request]
          setPendingCodexDynamicToolCallRequests(session_id, next)
          setWaitingForInput(session_id, true)
          playWaitingSound()
          notifySession(session_id, 'Needs your input', 'waiting')
          persistCodexPendingState(session_id, worktree_id, {
            pendingCodexDynamicToolCallRequests: next,
          })
        }
      )

    const unlistenCodexGoal = listen<{
      session_id: string
      worktree_id: string
      goal: string | null
    }>('chat:codex_goal', event => {
      const { session_id, goal } = event.payload
      useChatStore.getState().setCodexGoal(session_id, goal ?? null)
    })

    const unlistenDone = listen<DoneEvent>('chat:done', event => {
      const sessionId = event.payload.session_id
      const worktreeId = event.payload.worktree_id
      if (
        !useChatStore
          .getState()
          .acceptRunStateVersion(sessionId, event.payload.status_version)
      ) {
        return
      }
      clearLiveRequests(sessionId)
      toast.dismiss(backendRetryToastId(sessionId))

      // Flush any buffered chunks/thinking so streaming state is up to date
      if (
        chunkRafId !== null ||
        chunkTimeoutId !== null ||
        Object.keys(chunkBuffer).length > 0
      ) {
        flushChunkBuffer()
      }
      if (
        thinkingRafId !== null ||
        thinkingTimeoutId !== null ||
        Object.keys(thinkingBuffer).length > 0
      ) {
        flushThinkingBuffer()
      }

      console.log(`[Done] chat:done received session=${sessionId}`, {
        currentSending: Object.keys(useChatStore.getState().sendingSessionIds),
      })

      const {
        streamingContents,
        activeToolCalls,
        streamingContentBlocks,
        setError,
        clearLastSentMessage,
        isQuestionAnswered,
        completeSession,
        pauseSession,
        activeWorktreeId,
        activeSessionIds,
      } = useChatStore.getState()

      // Check if this session is currently being viewed
      const isActiveWorktree = worktreeId === activeWorktreeId
      const isActiveSession = activeSessionIds[worktreeId] === sessionId
      const isViewingInFullView = isActiveWorktree && isActiveSession

      // Also check if viewing in modal (modal doesn't change activeWorktreeId)
      const { sessionChatModalOpen, sessionChatModalWorktreeId } =
        useUIStore.getState()
      const isViewingInModal =
        sessionChatModalOpen &&
        sessionChatModalWorktreeId === worktreeId &&
        isActiveSession

      const isCurrentlyViewing = isViewingInFullView || isViewingInModal

      // If user is viewing this session (window focused), bump last_opened_at so it
      // doesn't appear as "unread" (updated_at will be newer after the run ends).
      // Also auto-mark user-initiated sessions (e.g. Clear Context & YOLO) as opened.
      const { userInitiatedSessionIds, removeUserInitiatedSession } =
        useChatStore.getState()
      const isUserInitiated = !!userInitiatedSessionIds[sessionId]
      if (isUserInitiated) {
        removeUserInitiatedSession(sessionId)
        markSessionOpened(sessionId)
      } else if (isCurrentlyViewing) {
        markSessionOpenedWhenSeen(sessionId)
      }

      const preferences = queryClient.getQueryData<AppPreferences>(
        preferencesQueryKeys.preferences()
      )

      // Capture streaming state to local variables BEFORE clearing
      // This ensures we have the data for the optimistic message.
      // Prefer backend-authoritative final text when present (Grok sends this
      // so leading-space word fragments cannot stick as a glued message).
      const authoritativeContent =
        typeof event.payload.content === 'string' &&
        event.payload.content.length > 0
          ? event.payload.content
          : null
      const streamedContent = streamingContents[sessionId]
      const toolCalls = activeToolCalls[sessionId]
      const streamedBlocks = streamingContentBlocks[sessionId]
      const rawContent = authoritativeContent ?? streamedContent
      // Keep structural blocks (tools, thinking, mid-turn steers). Replacing with
      // a single authoritative text block would drop steered `user_input` bubbles
      // after the turn finishes (Grok/Codex steer).
      const hasNonTextBlocks = (streamedBlocks ?? []).some(
        b =>
          b.type === 'tool_use' ||
          b.type === 'thinking' ||
          b.type === 'user_input'
      )
      // Text-only turns: replace blocks with authoritative string (spaces intact).
      // Tool/thinking/steer turns: keep streamed block order; Grok hydration repairs text.
      const contentBlocks =
        authoritativeContent != null && !hasNonTextBlocks
          ? [{ type: 'text' as const, text: authoritativeContent }]
          : streamedBlocks
      const content = rawContent || getTextContentFromBlocks(contentBlocks)
      const hasMeaningfulPayload = hasMeaningfulAssistantPayload(
        content ?? '',
        contentBlocks ?? [],
        toolCalls ?? []
      )
      const sessionBackend = queryClient.getQueryData<Session>(
        chatQueryKeys.session(sessionId)
      )?.backend
      // Without a local send, nothing replaces the optimistic message with
      // the persisted one, and live blocks can miss text parts (reconnects).
      // Load the persisted message instead.
      const needsBackendHydration = shouldHydrateCompletedSessionFromBackend(
        content ?? '',
        contentBlocks ?? [],
        toolCalls ?? [],
        {
          backend: sessionBackend,
          force: !hasLocalSendInFlight(queryClient, sessionId),
        }
      )

      if (needsBackendHydration && !hasMeaningfulPayload) {
        console.warn(
          `[chat:done] No streaming content for session=${sessionId}. ` +
            `Skipping empty optimistic assistant; hydrating from backend.`
        )
      }

      const effectiveToolCalls = toolCalls
      const effectiveContentBlocks = contentBlocks

      // Check for unanswered blocking tools BEFORE clearing state
      // This determines whether to show "waiting" status in the UI
      const hasUnansweredBlockingTool = effectiveToolCalls?.some(
        tc =>
          (isAskUserQuestion(tc) ||
            isPlanToolCall(tc) ||
            tc.name === 'question') &&
          !isQuestionAnswered(sessionId, tc.id)
      )
      const hasPendingPermissionDenials =
        (useChatStore.getState().pendingPermissionDenials[sessionId]?.length ??
          0) > 0

      // Clear compacting state (safety net in case chat:compacted was missed)
      useChatStore.getState().setCompacting(sessionId, false)

      // CRITICAL: Clear streaming/sending state BEFORE adding optimistic message
      // This prevents double-render where both StreamingMessage and persisted message show
      // React Query's setQueryData triggers subscribers immediately, so isSending must be
      // false before the new message appears in the cache
      setError(sessionId, null)
      clearLastSentMessage(sessionId)
      useChatStore.getState().clearLastSentAttachments(sessionId)

      // Completion state is now persisted by the backend (single authoritative write).
      // Frontend only updates in-memory state (Zustand + TanStack Query caches).
      // Guard: prevent useImmediateSessionStateSave from racing with backend write.
      markBackendPersisting(sessionId)
      setTimeout(() => clearBackendPersisting(sessionId), 2000)

      if (hasUnansweredBlockingTool) {
        // Check if there are queued messages AND only plan approval is blocking (not AskUserQuestion)
        const { messageQueues } = useChatStore.getState()
        const hasQueuedMessages = (messageQueues[sessionId]?.length ?? 0) > 0
        const isOnlyPlanApproval =
          effectiveToolCalls?.every(
            tc =>
              (!isAskUserQuestion(tc) && tc.name !== 'question') ||
              isQuestionAnswered(sessionId, tc.id)
          ) &&
          effectiveToolCalls?.some(
            tc => isPlanToolCall(tc) && !isQuestionAnswered(sessionId, tc.id)
          )

        // Add optimistic assistant message BEFORE clearing streaming state.
        // This ensures the plan/question is visible in MessageList
        // before StreamingMessage unmounts (isSending becomes false).
        if (hasMeaningfulPayload) {
          const pendingIdKey = `__pendingMessageId_${sessionId}`
          const preGeneratedId = (window as unknown as Record<string, string>)[
            pendingIdKey
          ]
          const messageId = preGeneratedId ?? generateId()
          if (preGeneratedId) {
            // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
            delete (window as unknown as Record<string, string>)[pendingIdKey]
          }
          // Store the ID for downstream use (plan message persistence)
          ;(window as unknown as Record<string, string>)[pendingIdKey] =
            messageId

          queryClient.setQueryData<Session>(
            chatQueryKeys.session(sessionId),
            old => {
              if (!old) return old
              return {
                ...old,
                messages: upsertTurnAssistantMessage(old.messages, {
                  id: messageId,
                  session_id: sessionId,
                  role: 'assistant' as const,
                  content: content ?? '',
                  timestamp: Math.floor(Date.now() / 1000),
                  tool_calls: effectiveToolCalls ?? [],
                  content_blocks: effectiveContentBlocks ?? [],
                }),
              }
            }
          )
        }

        if (hasQueuedMessages && isOnlyPlanApproval) {
          // Queued message takes priority over plan approval
          // Clear tool calls so approval UI doesn't show, let queue processor handle the queued message
          // Don't set waitingForInput(true) - this allows queue processor to send the queued message
          // Use completeSession to batch-clear (reviewing=true is fine, queue processor will override)
          completeSession(sessionId)
        } else {
          // Always stop on blocking tools, including in yolo mode.
          // Preserve question/plan UI and wait for explicit user action.
          pauseSession(sessionId)

          if (needsBackendHydration) {
            void hydrateCompletedSessionFromBackend(
              queryClient,
              sessionId,
              worktreeId
            )
          }

          // Persist plan file path and pending message ID for plan approval tools
          if (effectiveToolCalls) {
            const planPath = findPlanFilePath(effectiveToolCalls)
            if (planPath) {
              useChatStore.getState().setPlanFilePath(sessionId, planPath)
            }

            // Check if there's a plan tool call - if so, use the message ID
            // from the optimistic message (already added above) and persist it
            const hasPlanToolCall = effectiveToolCalls.some(tc =>
              isPlanToolCall(tc)
            )
            if (hasPlanToolCall) {
              const pendingIdKey = `__pendingMessageId_${sessionId}`
              const pendingMessageId =
                (window as unknown as Record<string, string>)[pendingIdKey] ??
                generateId()
              useChatStore
                .getState()
                .setPendingPlanMessageId(sessionId, pendingMessageId)

              // Persist plan file path + pending message ID (non-state metadata).
              // Completion state (waitingForInput) is persisted by the backend.
              const { worktreePaths } = useChatStore.getState()
              const wtPath = worktreePaths[worktreeId]
              if (wtPath) {
                invoke('update_session_state', {
                  worktreeId,
                  worktreePath: wtPath,
                  sessionId,
                  planFilePath: planPath ?? undefined,
                  pendingPlanMessageId: pendingMessageId,
                }).catch(err => {
                  console.error(
                    '[useStreamingEvents] Failed to persist pending plan state:',
                    err
                  )
                })
              }
            }
            // Question waiting state is persisted by the backend — no frontend persist needed.
          }

          // Play waiting sound
          playWaitingSound()
          notifySession(sessionId, 'Needs your input', 'waiting')
        }
      } else if (event.payload.waiting_for_plan) {
        // Codex/Opencode plan-mode run completed with content — enter plan-waiting state.
        // The backend signals this via the waiting_for_plan field in chat:done.

        // 1. Add optimistic assistant message to cache
        let planMessageId: string | undefined
        if (hasMeaningfulPayload) {
          const pendingIdKey = `__pendingMessageId_${sessionId}`
          const preGeneratedId = (window as unknown as Record<string, string>)[
            pendingIdKey
          ]
          planMessageId = preGeneratedId ?? generateId()
          if (preGeneratedId) {
            // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
            delete (window as unknown as Record<string, string>)[pendingIdKey]
          }

          queryClient.setQueryData<Session>(
            chatQueryKeys.session(sessionId),
            old => {
              if (!old) return old
              return {
                ...old,
                messages: upsertTurnAssistantMessage(old.messages, {
                  id: planMessageId as string,
                  session_id: sessionId,
                  role: 'assistant' as const,
                  content: content ?? '',
                  timestamp: Math.floor(Date.now() / 1000),
                  tool_calls: effectiveToolCalls ?? [],
                  content_blocks: effectiveContentBlocks ?? [],
                }),
              }
            }
          )
        }

        const hasQueuedMessages =
          (useChatStore.getState().messageQueues[sessionId]?.length ?? 0) > 0
        if (hasQueuedMessages) {
          // A queued prompt means the user already chose to continue past this
          // plain plan-mode response. Do not park the session on approval; clear
          // sending/waiting so the queue processor can immediately send it.
          queryClient.setQueryData<Session>(
            chatQueryKeys.session(sessionId),
            old =>
              old
                ? {
                    ...old,
                    last_run_status: 'completed',
                    waiting_for_input: false,
                    waiting_for_input_type: undefined,
                    is_reviewing: false,
                  }
                : old
          )
          queryClient.setQueriesData<WorktreeSessions>(
            { queryKey: chatQueryKeys.sessions(worktreeId) },
            old => {
              if (!old) return old
              return {
                ...old,
                sessions: old.sessions.map(s =>
                  s.id === sessionId
                    ? {
                        ...s,
                        last_run_status: 'completed' as const,
                        waiting_for_input: false,
                        waiting_for_input_type: undefined,
                        is_reviewing: false,
                      }
                    : s
                ),
              }
            }
          )
          completeSession(sessionId)
          if (needsBackendHydration) {
            void hydrateCompletedSessionFromBackend(
              queryClient,
              sessionId,
              worktreeId
            )
          }
          return
        }

        // 2. Update caches with plan-waiting state
        queryClient.setQueryData<Session>(
          chatQueryKeys.session(sessionId),
          old =>
            old
              ? {
                  ...old,
                  last_run_status: 'completed',
                  waiting_for_input: true,
                  waiting_for_input_type: 'plan' as const,
                  is_reviewing: false,
                  pending_plan_message_id: planMessageId,
                }
              : old
        )
        queryClient.setQueriesData<WorktreeSessions>(
          { queryKey: chatQueryKeys.sessions(worktreeId) },
          old => {
            if (!old) return old
            return {
              ...old,
              sessions: old.sessions.map(s =>
                s.id === sessionId
                  ? {
                      ...s,
                      last_run_status: 'completed' as const,
                      waiting_for_input: true,
                      waiting_for_input_type: 'plan' as const,
                      is_reviewing: false,
                      pending_plan_message_id: planMessageId,
                    }
                  : s
              ),
            }
          }
        )

        // 3. Transition to waiting state in Zustand
        pauseSession(sessionId)
        if (needsBackendHydration) {
          void hydrateCompletedSessionFromBackend(
            queryClient,
            sessionId,
            worktreeId
          )
        }
        if (planMessageId) {
          useChatStore
            .getState()
            .setPendingPlanMessageId(sessionId, planMessageId)
        }

        // Plan-waiting state is persisted by the backend.
        // Persist plan metadata (pendingPlanMessageId) only.
        if (planMessageId) {
          const { worktreePaths: wtPaths2 } = useChatStore.getState()
          const wtPath2 = wtPaths2[worktreeId]
          if (wtPath2) {
            invoke('update_session_state', {
              worktreeId,
              worktreePath: wtPath2,
              sessionId,
              pendingPlanMessageId: planMessageId,
            }).catch(err =>
              console.error(
                '[useStreamingEvents] Failed to persist plan metadata:',
                err
              )
            )
          }
        }

        // Play waiting sound
        playWaitingSound()
        notifySession(sessionId, 'Needs your input', 'waiting')
      } else {
        // No blocking tools — add optimistic message FIRST, then batch-clear state.
        // This eliminates the flicker gap where neither streaming nor persisted content is visible.
        // The optimistic message lands in TanStack Query cache BEFORE isSending flips to false,
        // so MessageList already has the message when StreamingMessage unmounts.

        // 1. Add optimistic assistant message to cache
        if (hasMeaningfulPayload) {
          const pendingIdKey = `__pendingMessageId_${sessionId}`
          const preGeneratedId = (window as unknown as Record<string, string>)[
            pendingIdKey
          ]
          const messageId = preGeneratedId ?? generateId()
          if (preGeneratedId) {
            // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
            delete (window as unknown as Record<string, string>)[pendingIdKey]
          }

          queryClient.setQueryData<Session>(
            chatQueryKeys.session(sessionId),
            old => {
              if (!old) {
                console.warn(
                  `[chat:done] Session ${sessionId} not in cache — optimistic assistant message skipped. Will recover from JSONL on next fetch.`
                )
                return old
              }
              return {
                ...old,
                messages: upsertTurnAssistantMessage(old.messages, {
                  id: messageId,
                  session_id: sessionId,
                  role: 'assistant' as const,
                  content: content ?? '',
                  timestamp: Math.floor(Date.now() / 1000),
                  tool_calls: effectiveToolCalls ?? [],
                  content_blocks: effectiveContentBlocks ?? [],
                }),
              }
            }
          )
        }

        if (hasPendingPermissionDenials) {
          // Claude reports command/tool permission denials as a completed turn,
          // not as a backend-attached live approval request. Keep the session in
          // a waiting state so the permission approval card remains visible.
          queryClient.setQueryData<Session>(
            chatQueryKeys.session(sessionId),
            old =>
              old
                ? {
                    ...old,
                    last_run_status: 'completed',
                    waiting_for_input: true,
                    is_reviewing: false,
                  }
                : old
          )
          queryClient.setQueriesData<WorktreeSessions>(
            { queryKey: chatQueryKeys.sessions(worktreeId) },
            old => {
              if (!old) return old
              return {
                ...old,
                sessions: old.sessions.map(s =>
                  s.id === sessionId
                    ? {
                        ...s,
                        last_run_status: 'completed' as const,
                        waiting_for_input: true,
                        is_reviewing: false,
                      }
                    : s
                ),
              }
            }
          )

          completeSession(sessionId)
          const store = useChatStore.getState()
          store.setSessionReviewing(sessionId, false)
          store.setWaitingForInput(sessionId, true)

          if (needsBackendHydration) {
            void hydrateCompletedSessionFromBackend(
              queryClient,
              sessionId,
              worktreeId
            )
          }

          playWaitingSound()
          notifySession(sessionId, 'Needs your input', 'waiting')
        } else {
          // 2. Update last_run_status + session state in caches so UI reflects immediately.
          // CRITICAL: Include waiting_for_input/is_reviewing so
          // useSessionStatePersistence's load effect doesn't overwrite Zustand
          // with stale cache values. A normal completed chat turn is not a code
          // review; only the backend-created review session should carry
          // is_reviewing=true while its review job is running.
          queryClient.setQueryData<Session>(
            chatQueryKeys.session(sessionId),
            old =>
              old
                ? {
                    ...old,
                    last_run_status: 'completed',
                    waiting_for_input: false,
                    is_reviewing: false,
                  }
                : old
          )
          queryClient.setQueriesData<WorktreeSessions>(
            { queryKey: chatQueryKeys.sessions(worktreeId) },
            old => {
              if (!old) return old
              return {
                ...old,
                sessions: old.sessions.map(s =>
                  s.id === sessionId
                    ? {
                        ...s,
                        last_run_status: 'completed' as const,
                        waiting_for_input: false,
                        is_reviewing: false,
                      }
                    : s
                ),
              }
            }
          )

          // 3. Batch-clear all streaming state in a single Zustand set() — one notification to subscribers
          console.log(`[Done] about to completeSession session=${sessionId}`, {
            currentSending: Object.keys(
              useChatStore.getState().sendingSessionIds
            ),
          })
          completeSession(sessionId)

          if (needsBackendHydration) {
            void hydrateCompletedSessionFromBackend(
              queryClient,
              sessionId,
              worktreeId
            )
          }

          // Reviewing state is persisted by the backend — no frontend persist needed.

          // Play review sound
          const reviewSound = (preferences?.review_sound ??
            'none') as NotificationSound
          playNotificationSound(reviewSound, {
            webAccessSoundsEnabled:
              preferences?.web_access_sounds_enabled ?? true,
          })
          notifySession(sessionId, 'Session finished')
        }
      }

      // Update last_run_status + waiting state for sessions with blocking tools.
      // CRITICAL: Include waiting_for_input so useSessionStatePersistence's load effect
      // doesn't overwrite Zustand with stale cache values when setQueryData triggers re-render.
      if (hasUnansweredBlockingTool) {
        queryClient.setQueryData<Session>(
          chatQueryKeys.session(sessionId),
          old =>
            old
              ? {
                  ...old,
                  last_run_status: 'resumable',
                  waiting_for_input: true,
                }
              : old
        )
        queryClient.setQueriesData<WorktreeSessions>(
          { queryKey: chatQueryKeys.sessions(worktreeId) },
          old => {
            if (!old) return old
            return {
              ...old,
              sessions: old.sessions.map(s =>
                s.id === sessionId
                  ? {
                      ...s,
                      last_run_status: 'resumable' as const,
                      waiting_for_input: true,
                    }
                  : s
              ),
            }
          }
        )
      }

      // Detect PR_CREATED marker and save PR info (async, after main flow)
      // Format: PR_CREATED: #<number> <url>
      if (content) {
        const prMatch = content.match(
          /PR_CREATED:\s*#(\d+)\s+(https?:\/\/\S+)/i
        )
        const prNumberStr = prMatch?.[1]
        const prUrl = prMatch?.[2]
        if (prNumberStr && prUrl) {
          const prNumber = parseInt(prNumberStr, 10)
          // Save PR info to worktree (async, fire and forget)
          saveWorktreePr(worktreeId, prNumber, prUrl)
            .then(() => {
              // Invalidate worktree query to refresh PR link in UI
              queryClient.invalidateQueries({
                queryKey: [...projectsQueryKeys.all, 'worktree', worktreeId],
              })
            })
            .catch(err => {
              console.error('[ChatWindow] Failed to save PR info:', err)
            })
        }
      }

      // Trigger git status poll after prompt completes (Claude may have made changes)
      triggerImmediateGitPoll(worktreeId).catch(err =>
        console.error('[ChatWindow] Failed to trigger git poll:', err)
      )

      // Invalidate sessions list to update metadata.
      // Backend persists completion state and emits cache:invalidate, but we also
      // invalidate here for optimistic cache consistency on the local client.
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.sessions(worktreeId),
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.unreadSessionCount(),
      })
      queryClient.invalidateQueries({ queryKey: ['all-sessions'] })
      // The sidebar Inbox reads status from its own cached session snapshot.
      patchRecentSession(queryClient, sessionId, {
        last_run_status: 'completed',
        waiting_for_input:
          !!useChatStore.getState().waitingForInputSessionIds[sessionId],
        is_reviewing: false,
        ...openedNow(isUserInitiated || isCurrentlyViewing),
      })
      refreshRecentWorktrees(queryClient, RUN_END_REFRESH_DELAY_MS)
      // Invalidate individual session so cross-client viewers get the
      // complete conversation (user message + assistant response).
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(sessionId),
      })
    })

    // Handle errors from any CLI backend (Claude, Codex, OpenCode, Cursor)
    const unlistenError = listen<ErrorEvent>('chat:error', event => {
      const { session_id, error } = event.payload
      clearLiveRequests(session_id)
      toast.dismiss(backendRetryToastId(session_id))

      // Store error for inline display. The prompt's fate is not decided
      // here: a rejected invoke restores it, chat:user-turn keeps or
      // withdraws it.
      const { setError, activeWorktreeId, activeSessionIds } =
        useChatStore.getState()

      // Check if this session is currently being viewed
      // Look up the worktree from sessionWorktreeMap since ErrorEvent may not have it
      const sessionWorktreeId =
        useChatStore.getState().sessionWorktreeMap[session_id]
      const isActiveWorktree = sessionWorktreeId === activeWorktreeId
      const isActiveSession = sessionWorktreeId
        ? activeSessionIds[sessionWorktreeId] === session_id
        : false
      const isViewingInFullView = isActiveWorktree && isActiveSession

      // Also check if viewing in modal (modal doesn't change activeWorktreeId)
      const { sessionChatModalOpen, sessionChatModalWorktreeId } =
        useUIStore.getState()
      const isViewingInModal =
        sessionChatModalOpen &&
        sessionChatModalWorktreeId === sessionWorktreeId &&
        isActiveSession

      const isCurrentlyViewing = isViewingInFullView || isViewingInModal

      // If user is viewing this session (window focused), bump last_opened_at so it
      // doesn't appear as "unread" (updated_at will be newer after the run ends).
      // Also auto-mark user-initiated sessions (e.g. Clear Context & YOLO) as opened.
      const {
        userInitiatedSessionIds: uisErr,
        removeUserInitiatedSession: rusErr,
      } = useChatStore.getState()
      const isUserInitiatedErr = !!uisErr[session_id]
      if (isUserInitiatedErr) {
        rusErr(session_id)
        markSessionOpened(session_id)
      } else if (isCurrentlyViewing) {
        markSessionOpenedWhenSeen(session_id)
      }

      // Auth failures from headless CLIs (e.g. Claude "Please run /login")
      // are not actionable inside chat — rewrite and offer Jean's Login modal.
      let displayError = error
      if (isCliAuthError(error)) {
        const session = queryClient.getQueryData<Session>(
          chatQueryKeys.session(session_id)
        )
        const backend = (session?.backend as CliBackend | undefined) ?? 'claude'
        displayError = handleCliAuthError(
          error,
          backend,
          parseServerResourceKey(session_id)?.serverId
        )
      } else if (isCodexBubblewrapError(error)) {
        // Linux sandbox dep: suggest apt install bubblewrap
        displayError = rewriteCodexBubblewrapErrorMessage(error)
      }

      // Set error state for inline display
      setError(session_id, displayError)

      // Optimistically update last_run_status BEFORE clearing state (same pattern as chat:done)
      queryClient.setQueryData<Session>(
        chatQueryKeys.session(session_id),
        old => (old ? { ...old, last_run_status: 'crashed' as const } : old)
      )
      if (sessionWorktreeId) {
        queryClient.setQueriesData<WorktreeSessions>(
          { queryKey: chatQueryKeys.sessions(sessionWorktreeId) },
          old => {
            if (!old) return old
            return {
              ...old,
              sessions: old.sessions.map(s =>
                s.id === session_id
                  ? { ...s, last_run_status: 'crashed' as const }
                  : s
              ),
            }
          }
        )
      }

      patchRecentSession(queryClient, session_id, {
        last_run_status: 'crashed',
        waiting_for_input: false,
        ...openedNow(isUserInitiatedErr || isCurrentlyViewing),
      })

      // Batch-clear all streaming state in a single Zustand set()
      useChatStore.getState().failSession(session_id)

      notifySession(session_id, 'Session failed')

      // Invalidate sessions list to update last_run_status in tab bar
      if (sessionWorktreeId) {
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(sessionWorktreeId),
        })
      }
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.unreadSessionCount(),
      })
      queryClient.invalidateQueries({ queryKey: ['all-sessions'] })
      refreshRecentWorktrees(queryClient, RUN_END_REFRESH_DELAY_MS)
    })

    // Handle cancellation (stop button / shortcut). This fires as soon as the
    // process or turn is stopped, before the backend has finished the run log:
    // end the live turn and keep whatever already streamed. Whether the prompt
    // stays in history or comes back to the composer arrives in chat:user-turn.
    const unlistenCancelled = listen<CancelledEvent>(
      'chat:cancelled',
      event => {
        const {
          session_id,
          worktree_id: eventWorktreeId,
          emitted_at_ms,
          run_id: eventRunId,
          status_version: eventStatusVersion,
        } = event.payload
        if (
          !useChatStore
            .getState()
            .acceptRunStateVersion(session_id, eventStatusVersion)
        ) {
          return
        }
        clearLiveRequests(session_id)
        toast.dismiss(backendRetryToastId(session_id))

        // Flush any buffered chunks/thinking so streaming state is up to date
        if (
          chunkRafId !== null ||
          chunkTimeoutId !== null ||
          Object.keys(chunkBuffer).length > 0
        ) {
          flushChunkBuffer()
        }
        if (
          thinkingRafId !== null ||
          thinkingTimeoutId !== null ||
          Object.keys(thinkingBuffer).length > 0
        ) {
          flushThinkingBuffer()
        }

        console.log(
          `[Cancelled] chat:cancelled received session=${session_id}`,
          {
            currentSending: Object.keys(
              useChatStore.getState().sendingSessionIds
            ),
          }
        )

        // Capture streaming state BEFORE clearing (like chat:done does)
        const {
          sendStartedAt,
          streamingContents,
          streamingThinkingContent,
          activeToolCalls,
          streamingContentBlocks,
          activeWorktreeId,
          activeSessionIds,
        } = useChatStore.getState()
        const sendStarted = sendStartedAt[session_id] ?? 0
        if (sendStarted > emitted_at_ms) {
          console.warn(
            `[Cancelled] Ignoring stale cancel event for session=${session_id} emitted_at_ms=${emitted_at_ms} send_started_at=${sendStarted}`
          )
          return
        }
        const content = streamingContents[session_id]
        const toolCalls = activeToolCalls[session_id]
        const contentBlocks = streamingContentBlocks[session_id]
        const sanitizedContentBlocks =
          sanitizeCancelledContentBlocks(contentBlocks)
        const sanitizedContent =
          sanitizedContentBlocks && sanitizedContentBlocks.length > 0
            ? getTextContentFromBlocks(sanitizedContentBlocks)
            : content && isClaudeCompactionSummaryText(content)
              ? ''
              : (content ?? '')

        // Check if this session is currently being viewed
        const sessionWorktreeId =
          useChatStore.getState().sessionWorktreeMap[session_id]
        const isActiveWorktree = sessionWorktreeId === activeWorktreeId
        const isActiveSession = sessionWorktreeId
          ? activeSessionIds[sessionWorktreeId] === session_id
          : false
        const isViewingInFullView = isActiveWorktree && isActiveSession

        // Also check if viewing in modal (modal doesn't change activeWorktreeId)
        const { sessionChatModalOpen, sessionChatModalWorktreeId } =
          useUIStore.getState()
        const isViewingInModal =
          sessionChatModalOpen &&
          sessionChatModalWorktreeId === sessionWorktreeId &&
          isActiveSession

        const isCurrentlyViewing = isViewingInFullView || isViewingInModal

        // If user is viewing this session (window focused), bump last_opened_at so it
        // doesn't appear as "unread" (updated_at will be newer after the run ends).
        // Also auto-mark user-initiated sessions (e.g. Clear Context & YOLO) as opened.
        const {
          userInitiatedSessionIds: uisCan,
          removeUserInitiatedSession: rusCan,
        } = useChatStore.getState()
        const isUserInitiatedCan = !!uisCan[session_id]
        if (isUserInitiatedCan) {
          rusCan(session_id)
          markSessionOpened(session_id)
        } else if (isCurrentlyViewing) {
          markSessionOpenedWhenSeen(session_id)
        }

        // Clear compacting state (safety net)
        useChatStore.getState().setCompacting(session_id, false)

        // Optimistically update last_run_status so "restored session" indicator hides
        queryClient.setQueryData<Session>(
          chatQueryKeys.session(session_id),
          old => (old ? { ...old, last_run_status: 'cancelled' } : old)
        )
        if (sessionWorktreeId) {
          queryClient.setQueriesData<WorktreeSessions>(
            { queryKey: chatQueryKeys.sessions(sessionWorktreeId) },
            old => {
              if (!old) return old
              return {
                ...old,
                sessions: old.sessions.map(s =>
                  s.id === session_id
                    ? { ...s, last_run_status: 'cancelled' as const }
                    : s
                ),
              }
            }
          )
        }

        patchRecentSession(queryClient, session_id, {
          last_run_status: 'cancelled',
          waiting_for_input: false,
          is_reviewing: false,
          ...openedNow(isUserInitiatedCan || isCurrentlyViewing),
        })

        // Keep the partial assistant output (text + tool calls) visible in
        // history, marked cancelled. Append it to the cache before the
        // streaming state is cleared so StreamingMessage unmount does not
        // flicker, and persist it to the run JSONL for in-process backends
        // whose partial output the backend does not write on cancel.
        const hasToolCalls = !!toolCalls && toolCalls.length > 0
        const hasText = sanitizedContent.trim().length > 0
        const hasThinking = !!streamingThinkingContent[session_id]
        const hasContentBlocks =
          !!sanitizedContentBlocks && sanitizedContentBlocks.length > 0
        if (hasToolCalls || hasText || hasThinking || hasContentBlocks) {
          const cancelledAssistant: ChatMessage = {
            id: `cancelled-${session_id}-${emitted_at_ms}`,
            session_id,
            role: 'assistant',
            content: sanitizedContent,
            timestamp: emitted_at_ms,
            tool_calls: toolCalls ?? [],
            content_blocks: sanitizedContentBlocks ?? [],
            cancelled: true,
          }
          queryClient.setQueryData<Session>(
            chatQueryKeys.session(session_id),
            old => {
              if (!old) return old
              // Avoid duplicate appends if the event fires twice.
              if (old.messages.some(m => m.id === cancelledAssistant.id)) {
                return old
              }
              return { ...old, messages: [...old.messages, cancelledAssistant] }
            }
          )

          const persistWorktreeId = sessionWorktreeId || eventWorktreeId
          const persistPath = persistWorktreeId
            ? useChatStore.getState().worktreePaths[persistWorktreeId]
            : undefined
          if (persistWorktreeId && persistPath) {
            void saveCancelledMessage(
              persistWorktreeId,
              persistPath,
              session_id,
              sanitizedContent,
              (toolCalls ?? []).map(tc => ({
                id: tc.id,
                name: tc.name,
                input: tc.input,
              })),
              (sanitizedContentBlocks ?? []) as Parameters<
                typeof saveCancelledMessage
              >[5]
            )
          }
        }

        // NOW batch-clear all streaming state in a single Zustand set()
        useChatStore.getState().cancelSession(session_id)
        if (eventRunId) {
          const runIds = cancelledRunIds.get(session_id) ?? new Set<string>()
          runIds.add(eventRunId)
          cancelledRunIds.set(session_id, runIds)
        }
        // Some backends (including Grok ACP) do not tag chunks with run_id.
        // Block their delayed output too; chat:sending clears this guard when a
        // legitimate next run starts for the session.
        cancelledUntaggedSessionIds.add(session_id)

        // A cancelled run is not a review: clear the flag so status views show
        // the cancelled run instead of "Review".
        useChatStore.getState().setSessionReviewing(session_id, false)

        // Persist cancel state to disk BEFORE invalidating queries
        // This prevents a race where invalidation refetches stale waiting_for_input: true from disk
        const resolvedWorktreeId = sessionWorktreeId || eventWorktreeId
        const { worktreePaths } = useChatStore.getState()
        const wtPath = resolvedWorktreeId
          ? worktreePaths[resolvedWorktreeId]
          : null

        const invalidateSessions = () => {
          if (resolvedWorktreeId) {
            queryClient.invalidateQueries({
              queryKey: chatQueryKeys.sessions(resolvedWorktreeId),
            })
          }
          queryClient.invalidateQueries({
            queryKey: chatQueryKeys.unreadSessionCount(),
          })
          queryClient.invalidateQueries({ queryKey: ['all-sessions'] })
          refreshRecentWorktrees(queryClient, RUN_END_REFRESH_DELAY_MS)
        }

        if (resolvedWorktreeId && wtPath) {
          invoke('update_session_state', {
            worktreeId: resolvedWorktreeId,
            worktreePath: wtPath,
            sessionId: session_id,
            waitingForInput: false,
            waitingForInputType: null,
            isReviewing: false,
          })
            .catch(err =>
              console.debug(
                '[useStreamingEvents] Failed to persist cancel state:',
                err
              )
            )
            .finally(invalidateSessions)
        } else {
          invalidateSessions()
        }
      }
    )

    // The backend's final word on the prompt of a finished send. Emitted once
    // per accepted send after the run log is final. Only this event decides
    // whether the typed prompt returns to the composer.
    const unlistenUserTurn = listen<UserTurnEvent>('chat:user-turn', event => {
      const {
        session_id,
        worktree_id: eventWorktreeId,
        run_id,
        user_message_id,
        user_turn,
        restore_draft,
        failed,
        emitted_at_ms,
        status_version,
      } = event.payload
      const store = useChatStore.getState()
      if (!store.acceptRunStateVersion(session_id, status_version)) return
      if (isVerdictForOtherSend(session_id, user_message_id)) {
        // This client's own send is a different one; its verdict comes later.
        console.warn(
          `[UserTurn] Ignoring outcome of another send for session=${session_id} run=${run_id}`
        )
        return
      }
      const sendStarted = store.sendStartedAt[session_id] ?? 0
      if (sendStarted > emitted_at_ms) {
        // A newer send owns the composer and the cache tail.
        console.warn(
          `[UserTurn] Ignoring stale outcome for session=${session_id} emitted_at_ms=${emitted_at_ms} send_started_at=${sendStarted}`
        )
        return
      }
      if (!markVerdictApplied(session_id, run_id)) {
        console.log(
          `[UserTurn] Outcome already applied for session=${session_id} run=${run_id}`
        )
        return
      }
      console.log(
        `[UserTurn] session=${session_id} outcome=${user_turn} restore_draft=${restore_draft} failed=${failed === true}`
      )
      recordUserTurnOutcome(session_id, user_turn)

      const restoreOwnPrompt = (withSteers = false) => {
        const draftBefore = store.inputDrafts[session_id]
        const restored = restoreLastSentPrompt(session_id)
        const steers = withSteers
          ? withdrawnSteerTexts(
              queryClient.getQueryData<Session>(
                chatQueryKeys.session(session_id)
              )?.messages
            )
          : []
        if (restored && steers.length > 0) {
          const draft = useChatStore.getState().inputDrafts[session_id]?.trim()
          useChatStore
            .getState()
            .setInputDraft(
              session_id,
              [draft, ...steers].filter(Boolean).join('\n\n')
            )
        }
        const draftAfter = useChatStore.getState().inputDrafts[session_id]
        if (draftAfter && draftAfter !== draftBefore) {
          toast.info('Message restored to input')
        }
      }

      if (restore_draft) {
        restoreOwnPrompt(true)
        // The prompt is not in history: drop the optimistic user turn, then
        // refetch so an in-flight fetch from chat:cancelled cannot bring it back.
        queryClient.setQueryData<Session>(
          chatQueryKeys.session(session_id),
          old => {
            if (!old) return old
            // Also drop the cancelled tail (e.g. a steer-only partial reply).
            let end = old.messages.length
            while (end > 0 && old.messages[end - 1]?.cancelled) end--
            if (old.messages[end - 1]?.role !== 'user') return old
            return { ...old, messages: old.messages.slice(0, end - 1) }
          }
        )
      } else if (failed) {
        // The prompt stays in history as the failed attempt; the sender still
        // gets it back so a retry is one keystroke away.
        restoreOwnPrompt()
      } else {
        store.clearLastSentMessage(session_id)
        store.clearLastSentAttachments(session_id)
      }

      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.session(session_id),
      })
      const worktreeId = store.sessionWorktreeMap[session_id] || eventWorktreeId
      if (worktreeId) {
        queryClient.invalidateQueries({
          queryKey: chatQueryKeys.sessions(worktreeId),
        })
      }
    })

    // Handle context compaction events
    const unlistenCompacting = listen<CompactingEvent>(
      'chat:compacting',
      event => {
        const { session_id, worktree_id } = event.payload
        const { setCompacting } = useChatStore.getState()
        setCompacting(session_id, true)
        const label = lookupSessionLabel(queryClient, session_id, worktree_id)
        toast.info(
          label ? `Compacting context: ${label}...` : 'Compacting context...',
          { id: `compact-${session_id}` }
        )
      }
    )

    // The reply is complete, but Claude still waits for a Monitor.
    const unlistenMonitorWait = listen<MonitorWaitEvent>(
      'chat:monitor_wait',
      event => {
        const { session_id, description } = event.payload
        useChatStore.getState().setMonitorWait(session_id, description)
      }
    )

    // Claude CLI retries failed API requests silently (can take minutes).
    // Surface each attempt; the toast expires after the retry delay.
    const unlistenApiRetry = listen<ApiRetryEvent>('chat:api-retry', event => {
      const { session_id, attempt, max_retries, retry_delay_ms } = event.payload
      toast.warning(
        `Connection problem, retrying (${attempt}/${max_retries})…`,
        {
          id: `api-retry-${session_id}`,
          duration: retry_delay_ms + 3000,
        }
      )
    })

    const unlistenCompacted = listen<CompactedEvent>(
      'chat:compacted',
      event => {
        const { session_id, worktree_id, metadata } = event.payload
        const { setLastCompaction, setCompacting } = useChatStore.getState()
        setCompacting(session_id, false)
        setLastCompaction(session_id, metadata.trigger)

        const label = lookupSessionLabel(queryClient, session_id, worktree_id)
        const prefix = `Context ${metadata.trigger === 'auto' ? 'auto-' : ''}compacted`
        // Same id replaces the "Compacting context..." toast.
        toast.info(label ? `${prefix}: ${label}` : prefix, {
          id: `compact-${session_id}`,
        })
      }
    )

    // Handle ScheduleWakeup lifecycle events (pending/fired/cancelled) so the
    // ToolCallInline indicator can render a live countdown + status change.
    const unlistenWakeupScheduled = listen<WakeupScheduledEvent>(
      'chat:wakeup_scheduled',
      event => {
        const { session_id, wakeup } = event.payload
        useChatStore.getState().setScheduledWakeup(
          wakeup.tool_call_id,
          {
            ...wakeup,
            status: 'pending',
          },
          session_id
        )
      }
    )

    const unlistenWakeupCancelled = listen<WakeupCancelledEvent>(
      'chat:wakeup_cancelled',
      event => {
        const { tool_call_id } = event.payload
        if (!tool_call_id) return
        useChatStore
          .getState()
          .markScheduledWakeupStatus(tool_call_id, 'cancelled')
      }
    )

    // Handle ScheduleWakeup fires — the Rust scheduler emits this when a
    // persisted wakeup's fire_at_unix <= now. Enqueue the stored prompt so
    // the existing queue processor drives it through send_chat_message with
    // the session's current model/backend/execution-mode settings.
    const unlistenWakeupFired = listen<WakeupFiredEvent>(
      'chat:wakeup_fired',
      event => {
        const { session_id, worktree_id, worktree_path, prompt, tool_call_id } =
          event.payload
        const store = useChatStore.getState()
        store.markScheduledWakeupStatus(tool_call_id, 'fired')
        // The store knows only sessions opened here. Unknown settings stay
        // unset, so the backend uses the ones saved with the session.
        const model = store.selectedModels[session_id]
        const executionMode =
          event.payload.execution_mode ?? store.executionModes[session_id]
        const thinkingLevel = store.thinkingLevels[session_id]
        const backend = store.selectedBackends[session_id]
        const provider = store.selectedProviders?.[session_id] ?? null
        const queuedMessage: QueuedMessage = {
          id: generateId(),
          message: prompt,
          pendingImages: [],
          pendingFiles: [],
          pendingSkills: [],
          pendingTextFiles: [],
          model,
          provider,
          executionMode,
          thinkingLevel,
          backend,
          queuedAt: Date.now(),
        }
        // Ensure the queue processor can resolve worktree → path and
        // session → worktree when firing this message.
        if (worktree_id && worktree_path) {
          store.registerWorktreePath(worktree_id, worktree_path)
        }
        useChatStore.setState(s => ({
          sessionWorktreeMap: {
            ...s.sessionWorktreeMap,
            [session_id]: worktree_id,
          },
        }))
        store.enqueueMessage(session_id, queuedMessage)
        persistEnqueue(worktree_id, worktree_path, session_id, queuedMessage)
      }
    )

    // Handle session setting changes (backend, model, provider, thinking, execution mode)
    // Broadcast by other clients via broadcast_session_setting command
    const unlistenSettingChanged = listen<{
      session_id: string
      key: string
      value: string
    }>('session:setting-changed', event => {
      const { session_id, key, value } = event.payload
      const store = useChatStore.getState()
      switch (key as SessionSettingKey) {
        case 'backend':
          store.setSelectedBackend(
            session_id,
            value as
              | 'claude'
              | 'codex'
              | 'opencode'
              | 'cursor'
              | 'pi'
              | 'commandcode'
          )
          store.setSelectedBackend(session_id, value as CliBackend)
          break
        case 'model':
          store.setSelectedModel(session_id, value)
          break
        case 'thinkingLevel':
          store.setThinkingLevel(
            session_id,
            value as 'off' | 'adaptive' | 'think' | 'megathink' | 'ultrathink'
          )
          break
        case 'effortLevel':
          store.setEffortLevel(
            session_id,
            value as
              | 'off'
              | 'adaptive'
              | 'low'
              | 'medium'
              | 'high'
              | 'xhigh'
              | 'max'
              | 'ultra'
              | 'persistent'
              | 'ultracode'
          )
          break
        case 'executionMode':
          store.setExecutionMode(session_id, value as ExecutionMode)
          break
        case 'permissionMode':
          store.setPermissionMode(session_id, value as PermissionMode)
          break
        case 'provider':
          store.setSelectedProvider(
            session_id,
            value === '' ||
              value === '__anthropic__' ||
              value === '__default__' ||
              value === 'default'
              ? null
              : value
          )
          break
        case 'waitingForInput':
          if (value === 'false') {
            store.setWaitingForInput(session_id, false)
            store.setPendingPlanMessageId(session_id, null)
          }
          break
      }

      queryClient.setQueryData<Session>(
        chatQueryKeys.session(session_id),
        old =>
          old
            ? applySessionSettingToSession(old, key as SessionSettingKey, value)
            : old
      )
      queryClient.invalidateQueries({
        queryKey: [...chatQueryKeys.all, 'sessions'],
      })
      queryClient.invalidateQueries({
        queryKey: ['all-sessions'],
      })
      queryClient.invalidateQueries({
        queryKey: chatQueryKeys.unreadSessionCount(),
      })
      refreshRecentWorktrees(queryClient)
    })

    // A provider backoff (rate limit, overload) can last minutes with no
    // output; without this the run looks hung. One toast id per session so each retry replaces the last.
    // It stays for the whole backoff and closes when the run ends.
    const unlistenBackendRetry = listen<BackendRetryEvent>(
      'chat:backend_retry',
      event => {
        const { session_id, worktree_id, delay_ms } = event.payload
        const label = lookupSessionLabel(queryClient, session_id, worktree_id)
        toast.info(formatBackendRetryToast(event.payload, label), {
          id: backendRetryToastId(session_id),
          description: event.payload.reason,
          duration: Math.max(4_000, delay_ms + 1_000),
        })
      }
    )

    return () => {
      unregisterStreamFlusher()
      // Flush any buffered chunks/thinking before tearing down
      if (
        chunkRafId !== null ||
        chunkTimeoutId !== null ||
        Object.keys(chunkBuffer).length > 0
      ) {
        flushChunkBuffer()
      }
      if (
        thinkingRafId !== null ||
        thinkingTimeoutId !== null ||
        Object.keys(thinkingBuffer).length > 0
      ) {
        flushThinkingBuffer()
      }
      unlistenSending.then(f => f())
      unsubscribeWakeupServers?.()
      unlistenChunk.then(f => f())
      unlistenToolUse.then(f => f())
      unlistenToolBlock.then(f => f())
      unlistenThinking.then(f => f())
      unlistenSteered.then(f => f())
      unlistenToolResult.then(f => f())
      unlistenToolEvent.then(f => f())
      unlistenSubagentUsage.then(f => f())
      unlistenPermissionDenied.then(f => f())
      unlistenCodexPermissionRequest.then(f => f())
      unlistenOpencodePermissionRequest.then(f => f())
      unlistenOpencodePermissionReplied.then(f => f())
      unlistenCodexCommandApprovalRequest.then(f => f())
      unlistenDevinPermissionResolved.then(f => f())
      unlistenCodexUserInputRequest.then(f => f())
      unlistenCodexMcpElicitation.then(f => f())
      unlistenCodexDynamicToolCall.then(f => f())
      unlistenCodexGoal.then(f => f())
      unlistenDone.then(f => f())
      unlistenError.then(f => f())
      unlistenCancelled.then(f => f())
      unlistenUserTurn.then(f => f())
      unlistenCompacting.then(f => f())
      unlistenApiRetry.then(f => f())
      unlistenMonitorWait.then(f => f())
      unlistenCompacted.then(f => f())
      unlistenBackendRetry.then(f => f())
      unlistenWakeupScheduled.then(f => f())
      unlistenWakeupCancelled.then(f => f())
      unlistenWakeupFired.then(f => f())
      unlistenSettingChanged.then(f => f())
    }
  }, [queryClient, wsConnected])
}
