import { create } from 'zustand'
import { devtools } from 'zustand/middleware'
import {
  isAskUserQuestion,
  type ToolCall,
  type ToolLiveEvent,
  type SubagentUsage,
  type QuestionAnswer,
  type SetupScriptResult,
  type ThinkingLevel,
  type EffortLevel,
  type PendingImage,
  type PendingFile,
  type PendingSkill,
  type PendingTextFile,
  type ContentBlock,
  type Todo,
  type QueuedMessage,
  type QueuedMessageEdit,
  type PermissionDenial,
  type CodexCommandApprovalRequest,
  type CodexPermissionRequest,
  type OpenCodePermissionRequest,
  type CodexUserInputRequest,
  type CodexMcpElicitationRequest,
  type CodexDynamicToolCallRequest,
  type ExecutionMode,
  type RunState,
  type SendMessageArgs,
  type PermissionMode,
  type LabelData,
  type ScheduledWakeup,
  type PinnedTable,
  isPlanToolCall,
} from '@/types/chat'

export type ScheduledWakeupStatus = 'pending' | 'fired' | 'cancelled'

export interface ScheduledWakeupState extends ScheduledWakeup {
  status: ScheduledWakeupStatus
}
import type { StoredReviewResults } from '@/types/projects'
import { invoke, invokeForServer } from '@/lib/transport'
import { parseServerResourceKey } from '@/lib/server-resource'
import { isLivePermissionRequest } from '@/components/chat/permission-approval-utils'
import type { ClaudeModel, CodexModel, CliBackend } from '@/types/preferences'
import type { ManualSessionStatus } from '@/components/chat/session-card-utils'
export type { ClaudeModel, CodexModel }
export type { ManualSessionStatus }

/** Default model to use when none is selected (fallback only - preferences take priority) */
export const DEFAULT_MODEL: ClaudeModel = 'claude-opus-5-5'

/** Default Codex model */
export const DEFAULT_CODEX_MODEL: CodexModel = 'gpt-6.3-astra'

/** Default OpenCode model */
export const DEFAULT_OPENCODE_MODEL = 'opencode/gpt-6.1-sol'

/** Default thinking level */
export const DEFAULT_THINKING_LEVEL: ThinkingLevel = 'off'

function hasActiveStreamingState(
  state: Pick<
    ChatUIState,
    'streamingContents' | 'streamingContentBlocks' | 'activeToolCalls'
  >,
  sessionId: string
): boolean {
  return (
    !!state.streamingContents[sessionId] ||
    (state.streamingContentBlocks[sessionId]?.length ?? 0) > 0 ||
    (state.activeToolCalls[sessionId]?.length ?? 0) > 0
  )
}

/** Backend-owned facts about one session's run, as the store consumes them. */
export interface RunStateSnapshotOptions {
  /**
   * Sessions this snapshot is authoritative for. An owned session that is
   * sending here but absent from the snapshot finished while this client was
   * not listening. Omit when the snapshot covers only requested ids.
   */
  ownsSession?: (sessionId: string) => boolean
  /**
   * When the snapshot was requested. A local send that started after that is
   * newer than the snapshot and is left alone; the backend's own
   * `chat:sending` and `chat:done` settle it.
   */
  requestedAt: number
}

type RunStateSlice = Pick<
  ChatUIState,
  | 'streamingContents'
  | 'streamingContentBlocks'
  | 'streamingReplayContentBlocks'
  | 'activeToolCalls'
  | 'sendingSessionIds'
  | 'sendStartedAt'
  | 'localSendIds'
  | 'completedDurations'
  | 'streamingPlanApprovals'
  | 'executingModes'
  | 'waitingForInputSessionIds'
  | 'runStateVersions'
  | 'monitorWaits'
  | 'compactingSessions'
>

function withMonitorWait<T extends Pick<ChatUIState, 'monitorWaits'>>(
  state: T,
  sessionId: string,
  description: string | undefined
): T {
  if ((state.monitorWaits[sessionId] ?? '') === (description ?? '')) {
    return state
  }
  const { [sessionId]: _mw, ...rest } = state.monitorWaits
  return {
    ...state,
    monitorWaits: description ? { ...rest, [sessionId]: description } : rest,
  }
}

/** The session's run is over: drop every live-turn indicator. */
function withRunEnded(state: RunStateSlice, sessionId: string): RunStateSlice {
  if (
    !(sessionId in state.sendingSessionIds) &&
    !hasActiveStreamingState(state, sessionId) &&
    !(sessionId in state.executingModes) &&
    !(sessionId in state.sendStartedAt) &&
    !(sessionId in state.compactingSessions)
  ) {
    return state
  }
  const sendStarted = state.sendStartedAt[sessionId] ?? 0
  const { [sessionId]: _sc, ...streamingContents } = state.streamingContents
  const { [sessionId]: _sb, ...streamingContentBlocks } =
    state.streamingContentBlocks
  const { [sessionId]: _srb, ...streamingReplayContentBlocks } =
    state.streamingReplayContentBlocks
  const { [sessionId]: _tc, ...activeToolCalls } = state.activeToolCalls
  const { [sessionId]: _ss, ...sendingSessionIds } = state.sendingSessionIds
  const { [sessionId]: _sp, ...streamingPlanApprovals } =
    state.streamingPlanApprovals
  const { [sessionId]: _em, ...executingModes } = state.executingModes
  const { [sessionId]: _sa, ...sendStartedAt } = state.sendStartedAt
  const { [sessionId]: _ls, ...localSendIds } = state.localSendIds
  const { [sessionId]: _co, ...compactingSessions } = state.compactingSessions
  return {
    ...state,
    streamingContents,
    streamingContentBlocks,
    streamingReplayContentBlocks,
    activeToolCalls,
    sendingSessionIds,
    streamingPlanApprovals,
    executingModes,
    sendStartedAt,
    localSendIds,
    compactingSessions,
    completedDurations:
      sendStarted > 0
        ? { ...state.completedDurations, [sessionId]: Date.now() - sendStarted }
        : state.completedDurations,
  }
}

/** The session's run is live on the backend: show it as sending. */
function withRunLive(
  state: RunStateSlice,
  sessionId: string,
  startedAtMs: number | undefined,
  executionMode: string | undefined
): RunStateSlice {
  let next = state
  if (next.localSendIds[sessionId]) {
    const { [sessionId]: _ls, ...localSendIds } = next.localSendIds
    next = { ...next, localSendIds }
  }
  if (!next.sendingSessionIds[sessionId]) {
    const { [sessionId]: _done, ...completedDurations } =
      next.completedDurations
    next = {
      ...next,
      sendingSessionIds: { ...next.sendingSessionIds, [sessionId]: true },
      sendStartedAt: {
        ...next.sendStartedAt,
        [sessionId]: startedAtMs ?? next.sendStartedAt[sessionId] ?? Date.now(),
      },
      completedDurations,
    }
  } else if (startedAtMs != null && next.sendStartedAt[sessionId] == null) {
    next = {
      ...next,
      sendStartedAt: { ...next.sendStartedAt, [sessionId]: startedAtMs },
    }
  }
  const mode = toExecutionMode(executionMode)
  if (mode && next.executingModes[sessionId] !== mode) {
    next = {
      ...next,
      executingModes: { ...next.executingModes, [sessionId]: mode },
    }
  }
  return next
}

function toExecutionMode(mode: string | undefined): ExecutionMode | undefined {
  return mode === 'plan' || mode === 'build' || mode === 'yolo'
    ? mode
    : undefined
}

function withWaitingForInput(
  state: RunStateSlice,
  sessionId: string,
  waiting: boolean
): RunStateSlice {
  if (!!state.waitingForInputSessionIds[sessionId] === waiting) return state
  if (waiting) {
    return {
      ...state,
      waitingForInputSessionIds: {
        ...state.waitingForInputSessionIds,
        [sessionId]: true,
      },
    }
  }
  const { [sessionId]: _w, ...waitingForInputSessionIds } =
    state.waitingForInputSessionIds
  return { ...state, waitingForInputSessionIds }
}

/**
 * Fold one backend run state into the slice. Returns the same object when
 * the state is older than what this client already applied.
 */
function withRunState(
  state: RunStateSlice,
  runState: RunState,
  requestedAt: number
): RunStateSlice {
  const { sessionId } = runState
  const known = state.runStateVersions[sessionId]
  if (known != null && runState.statusVersion < known) return state
  let next =
    known === runState.statusVersion
      ? state
      : {
          ...state,
          runStateVersions: {
            ...state.runStateVersions,
            [sessionId]: runState.statusVersion,
          },
        }
  if (runState.status === 'running') {
    next = withRunLive(
      next,
      sessionId,
      runState.startedAt != null ? runState.startedAt * 1000 : undefined,
      runState.executionMode
    )
  } else if (snapshotMayEndRun(next, sessionId, requestedAt)) {
    next = withRunEnded(next, sessionId)
  }
  next = withMonitorWait(next, sessionId, runState.waitingForMonitor)
  return withWaitingForInput(next, sessionId, runState.waitingForInput)
}

/**
 * How long a local send may go unacknowledged before a snapshot may end it.
 * The backend's versioned `chat:user-turn` follows the send invoke within
 * moments; this only has to outlast the per-session setup awaits that run
 * between `addSendingSession` and that invoke.
 */
const LOCAL_SEND_ACK_GRACE_MS = 10_000

/**
 * A snapshot taken before this client's send started, or for a send the
 * backend has not acknowledged yet, says nothing about that send. Streamed
 * output or a versioned event is the acknowledgement; until one arrives the
 * backend may simply not have received the prompt.
 */
function snapshotMayEndRun(
  state: RunStateSlice,
  sessionId: string,
  requestedAt: number
): boolean {
  const sendStarted = state.sendStartedAt[sessionId] ?? 0
  if (
    state.localSendIds[sessionId] &&
    !hasActiveStreamingState(state, sessionId) &&
    requestedAt - sendStarted < LOCAL_SEND_ACK_GRACE_MS
  ) {
    return false
  }
  return sendStarted <= requestedAt
}

function compactReplayBlocks(blocks: ContentBlock[]): ContentBlock[] {
  return blocks.filter(block => {
    if (block.type === 'text') return block.text.length > 0
    if (block.type === 'thinking') return block.thinking.length > 0
    if (block.type === 'user_input') return block.text.length > 0
    return block.type === 'tool_use'
  })
}

interface ChatUIState {
  // Currently active worktree for chat
  activeWorktreeId: string | null
  activeWorktreePath: string | null
  // Last active worktree (survives clearActiveWorktree, used by dashboard to restore selection)
  lastActiveWorktreeId: string | null

  // Last opened worktree+session per project (for restoring on project switch)
  lastOpenedPerProject: Record<
    string,
    { worktreeId: string; sessionId: string }
  >

  // Active session ID per worktree (for tab selection)
  activeSessionIds: Record<string, string>

  // AI review results per session (sessionId → results)
  reviewResults: Record<string, StoredReviewResults>

  // Whether the review sidebar is visible (global toggle)
  reviewSidebarVisible: boolean

  // Fixed AI review findings per session (sessionId → fixed finding keys)
  fixedReviewFindings: Record<string, Set<string>>

  // Per-table checklist state: sessionId → (tableKey → Set of checked row indices)
  // Presence of tableKey = checklist mode enabled for that table
  tableCheckedRows: Record<string, Record<string, Set<number>>>

  // Tables with tracked checked rows but checklist UI off: sessionId → tableKeys
  // (e.g. rows checked by adding a row comment while checklist mode is off)
  hiddenTableChecklists: Record<string, string[]>

  // Pinned tables per session, in pin order (persisted)
  pinnedTables: Record<string, PinnedTable[]>

  // Mapping of worktree IDs to paths (for looking up paths by ID)
  worktreePaths: Record<string, string>

  // Set of session IDs currently sending (supports multiple concurrent sessions)
  sendingSessionIds: Record<string, boolean>

  // Highest backend run-state version applied per session. Events and
  // snapshots carrying a lower version are stale and ignored.
  runStateVersions: Record<string, number>

  // Sessions whose AI-generated names are pending: the session name when
  // naming started, or null when the server did not send it
  namingSessionIds: Record<string, string | null>

  // Timestamp of last addSendingSession call per session — used to protect new sends
  // from stale completion events arriving from a previous cancelled run
  sendStartedAt: Record<string, number>

  // Sessions this client started a send for that the backend has not yet
  // reported as running. A run-state snapshot never ends these.
  localSendIds: Record<string, true>

  // Duration (ms) of the last completed run per session — set by completeSession
  completedDurations: Record<string, number>

  // Session IDs initiated by the user (e.g. Clear Context & YOLO) — auto-mark as opened on completion
  userInitiatedSessionIds: Record<string, true>

  // Set of session IDs waiting for user input (AskUserQuestion/ExitPlanMode)
  // Separate from sendingSessionIds to allow user to send messages while waiting
  waitingForInputSessionIds: Record<string, boolean>

  // Mapping of session IDs to worktree IDs (for checking all sessions in a worktree)
  sessionWorktreeMap: Record<string, string>

  // Streaming response content per session
  streamingContents: Record<string, string>

  // Tool calls being executed during streaming per session
  activeToolCalls: Record<string, ToolCall[]>

  // Streaming content blocks per session (preserves text/tool order)
  streamingContentBlocks: Record<string, ContentBlock[]>

  // Hydrated running snapshots that a recovered backend may replay.
  // Matching replayed events are consumed before they can duplicate/reorder UI.
  streamingReplayContentBlocks: Record<string, ContentBlock[]>

  // Streaming thinking content per session (extended thinking)
  streamingThinkingContent: Record<string, string>

  // Draft input per session (preserves text when switching tabs)
  inputDrafts: Record<string, string>

  // Execution policy per session (Full access for new sessions)
  executionModes: Record<string, ExecutionMode>
  permissionModes: Record<string, PermissionMode>

  // Thinking level per session (defaults to 'off')
  thinkingLevels: Record<string, ThinkingLevel>

  // Effort level per session (for Opus 4.6 adaptive thinking)
  effortLevels: Record<string, EffortLevel>

  // Selected backend per session (claude, codex, opencode, or cursor)
  selectedBackends: Record<string, CliBackend>

  // Selected model per session (for tracking what model was used)
  selectedModels: Record<string, string>

  // Selected provider per session (null = default Anthropic, or custom profile name)
  selectedProviders: Record<string, string | null>

  // Enabled MCP servers per session (server names that are active)
  enabledMcpServers: Record<string, string[]>

  // Pending/fired/cancelled ScheduleWakeup entries keyed by tool_call_id
  // so ToolCallInline can render a live countdown + status indicator.
  scheduledWakeups: Record<string, ScheduledWakeupState>
  // Session ownership for scheduled wakeups, allowing close cleanup.
  scheduledWakeupSessionIds: Record<string, string>

  // Answered questions per session (to make them read-only after answering)
  answeredQuestions: Record<string, Set<string>>

  // Submitted answers per session, keyed by toolCallId
  submittedAnswers: Record<string, Record<string, QuestionAnswer[]>>

  // Error state per session (for inline error display)
  errors: Record<string, string | null>

  // Sessions whose queue is paused after a provider rejection (usage limit,
  // auth, API error). The backend holds the queue until a turn succeeds.
  queueHeld: Record<string, boolean>

  // Last sent message per session (for restoring on error)
  lastSentMessages: Record<string, string>

  // Full send args per session (captured at send time) so a background
  // auto-continue can replay the exact send after a usage limit resets.
  lastSentArgs: Record<string, SendMessageArgs>

  // Sessions armed for auto-continue → reset epoch (ms) to wait for
  autoResume: Record<string, number>

  // Last sent attachments per session (for restoring on cancellation)
  lastSentAttachments: Record<
    string,
    {
      images: PendingImage[]
      files: PendingFile[]
      textFiles: PendingTextFile[]
      skills: PendingSkill[]
    }
  >

  // Setup script results per worktree (from jean.json) - stays at worktree level
  setupScriptResults: Record<string, SetupScriptResult>
  dismissedSetupScripts: Record<string, boolean>

  // Pending images per session (before sending)
  pendingImages: Record<string, PendingImage[]>

  // Pending files per session (from @ mentions)
  pendingFiles: Record<string, PendingFile[]>

  // Pending skills per session (from / mentions)
  pendingSkills: Record<string, PendingSkill[]>

  // Pending text files per session (large text pastes saved as files)
  pendingTextFiles: Record<string, PendingTextFile[]>

  // Active todos per session (from TodoWrite tool, latest call replaces previous)
  activeTodos: Record<string, Todo[]>

  // Streaming plan approvals per session (tracks approvals given during streaming)
  streamingPlanApprovals: Record<string, boolean>

  // Message queues per session (FIFO - messages waiting to be sent)
  messageQueues: Record<string, QueuedMessage[]>

  // Queued message currently loaded into the composer for editing (per session)
  editingQueuedMessageIds: Record<string, string>

  // Execution mode the currently-executing prompt was sent with (per session)
  executingModes: Record<string, ExecutionMode>

  // Session-scoped approved tools (tool patterns approved via permission UI)
  // These are added to allowedTools when sending messages
  // Reset when session is cleared
  approvedTools: Record<string, string[]>

  // Pending permission denials per session (waiting for user approval)
  pendingPermissionDenials: Record<string, PermissionDenial[]>
  pendingCodexCommandApprovalRequests: Record<
    string,
    CodexCommandApprovalRequest[]
  >
  pendingCodexPermissionRequests: Record<string, CodexPermissionRequest[]>
  pendingOpencodePermissionRequests: Record<string, OpenCodePermissionRequest[]>
  pendingCodexUserInputRequests: Record<string, CodexUserInputRequest[]>
  pendingCodexMcpElicitationRequests: Record<
    string,
    CodexMcpElicitationRequest[]
  >
  pendingCodexDynamicToolCallRequests: Record<
    string,
    CodexDynamicToolCallRequest[]
  >

  // The original message context that triggered the denial (for re-send)
  deniedMessageContext: Record<
    string,
    {
      message: string
      model?: string
      executionMode?: ExecutionMode
      thinkingLevel?: ThinkingLevel
    }
  >

  // Last compaction timestamp and trigger per session
  lastCompaction: Record<string, { timestamp: number; trigger: string }>

  // Sessions currently compacting context
  compactingSessions: Record<string, boolean>

  // Monitors a session waits for after its reply is complete
  monitorWaits: Record<string, string>

  // Sessions marked as "reviewing" (persisted)
  reviewingSessions: Record<string, boolean>

  // Plan file paths per session (persisted)
  planFilePaths: Record<string, string | null>

  // Pending plan message IDs per session (persisted)
  pendingPlanMessageIds: Record<string, string | null>

  // Sessions where user skipped questions (auto-skip all subsequent questions)
  skippedQuestionSessions: Record<string, boolean>

  // Sessions where the user expanded the Subagents panel (collapsed by default)
  expandedAgentWidgetSessions: Record<string, boolean>

  // Subagent ids the user dismissed from the Subagents panel, per session
  dismissedAgentWidgetIds: Record<string, string[]>

  // Sessions where the user expanded the Queued prompts panel (collapsed by default)
  expandedQueuedPromptsSessions: Record<string, boolean>

  // Worktree loading operations (commit, pr, review, merge, pull)
  worktreeLoadingOperations: Record<string, string | null>

  // User-assigned labels per session (e.g. "Needs testing")
  sessionLabels: Record<string, LabelData>

  // Codex `/goal` long-horizon objectives keyed by sessionId (codex backend only)
  codexGoals: Record<string, string>

  // Pending magic command to execute when ChatWindow mounts (from canvas navigation)
  pendingMagicCommand: {
    command: string
  } | null
  setPendingMagicCommand: (
    cmd: {
      command: string
    } | null
  ) => void

  // Actions - Session management
  setActiveSession: (
    worktreeId: string,
    sessionId: string,
    options?: { markOpened?: boolean }
  ) => void
  getActiveSession: (worktreeId: string) => string | undefined

  // Actions - AI Review results management (session-scoped)
  setReviewResults: (sessionId: string, results: StoredReviewResults) => void
  clearReviewResults: (sessionId: string) => void
  setReviewSidebarVisible: (visible: boolean) => void
  toggleReviewSidebar: () => void

  // Actions - AI Review fixed findings (session-scoped)
  markReviewFindingFixed: (sessionId: string, findingKey: string) => void
  isReviewFindingFixed: (sessionId: string, findingKey: string) => boolean
  clearFixedReviewFindings: (sessionId: string) => void

  // Actions - Table checklist state (session-scoped, persisted)
  enableTableChecklist: (sessionId: string, tableKey: string) => void
  disableTableChecklist: (sessionId: string, tableKey: string) => void
  toggleTableRowChecked: (
    sessionId: string,
    tableKey: string,
    rowIndex: number
  ) => void
  /** Check a row; when checklist mode is off, the check is kept hidden */
  checkTableRow: (sessionId: string, tableKey: string, rowIndex: number) => void
  togglePinnedTable: (sessionId: string, table: PinnedTable) => void
  /** Rename table keys of pins and checklists, e.g. when a message id changes */
  renameTableKeys: (sessionId: string, rename: (key: string) => string) => void
  // Actions - ScheduleWakeup indicator state (keyed by tool_call_id)
  setScheduledWakeup: (
    toolCallId: string,
    wakeup: ScheduledWakeupState,
    sessionId?: string
  ) => void
  markScheduledWakeupStatus: (
    toolCallId: string,
    status: ScheduledWakeupStatus
  ) => void
  removeScheduledWakeup: (toolCallId: string) => void

  // Actions - Reviewing status management (persisted)
  setSessionReviewing: (sessionId: string, reviewing: boolean) => void
  isSessionReviewing: (sessionId: string) => boolean

  // Manual status overrides (idle/review/completed/cancelled), persisted
  sessionStatusOverrides: Record<string, ManualSessionStatus>
  setSessionStatusOverride: (
    sessionId: string,
    status: ManualSessionStatus | null
  ) => void
  getSessionStatusOverride: (sessionId: string) => ManualSessionStatus | null

  // Actions - Session label management (persisted)
  setSessionLabel: (sessionId: string, label: LabelData | null) => void

  // Actions - Plan file path management (persisted)
  setPlanFilePath: (sessionId: string, path: string | null) => void
  getPlanFilePath: (sessionId: string) => string | null

  // Actions - Codex /goal objective management (persisted via session metadata)
  setCodexGoal: (sessionId: string, goal: string | null) => void
  getCodexGoal: (sessionId: string) => string | null

  // Actions - Pending plan message ID management (persisted)
  setPendingPlanMessageId: (sessionId: string, messageId: string | null) => void
  getPendingPlanMessageId: (sessionId: string) => string | null

  // Actions - Worktree management
  setActiveWorktree: (id: string | null, path: string | null) => void
  clearActiveWorktree: () => void
  setLastActiveWorktreeId: (id: string) => void
  setLastOpenedForProject: (
    projectId: string,
    worktreeId: string,
    sessionId: string
  ) => void
  registerWorktreePath: (worktreeId: string, path: string) => void
  getWorktreePath: (worktreeId: string) => string | undefined

  // Actions - Session-based sending state
  /**
   * `local` is false when the run was not started by this client (another
   * client's send, a resumed run): snapshots may then end it at once.
   */
  addSendingSession: (
    sessionId: string,
    startTime?: number,
    local?: boolean
  ) => void
  removeSendingSession: (sessionId: string) => void
  isSending: (sessionId: string) => boolean
  setSessionNaming: (
    sessionId: string,
    isNaming: boolean,
    nameAtStart?: string
  ) => void

  // Actions - User-initiated sessions (auto-mark as opened on completion)
  addUserInitiatedSession: (sessionId: string) => void
  removeUserInitiatedSession: (sessionId: string) => void

  // Actions - Session-based waiting for input state
  setWaitingForInput: (sessionId: string, isWaiting: boolean) => void
  isWaitingForInput: (sessionId: string) => boolean

  // Actions - Worktree-level state checks (checks all sessions in a worktree)
  isWorktreeRunning: (worktreeId: string) => boolean
  isWorktreeRunningNonPlan: (worktreeId: string) => boolean
  isWorktreeWaiting: (worktreeId: string) => boolean

  // Actions - Streaming content (session-based)
  appendStreamingContent: (sessionId: string, chunk: string) => void
  /**
   * Hot path: append a streamed text chunk to BOTH `streamingContents` and
   * `streamingContentBlocks` in a single atomic set(). The rAF chunk flush
   * calls this once per frame — one set() means one subscriber notification
   * sweep instead of two (appendStreamingContent + addTextBlock), and no
   * transient state where the string and blocks disagree.
   */
  appendStreamingChunk: (sessionId: string, text: string) => void
  setStreamingContent: (sessionId: string, content: string) => void
  clearStreamingContent: (sessionId: string) => void

  // Actions - Tool calls (session-based)
  addToolCall: (sessionId: string, toolCall: ToolCall) => void
  updateToolCallOutput: (
    sessionId: string,
    toolUseId: string,
    output: string,
    /** From `chat:tool-result`. Omit to keep the existing error flag. */
    isError?: boolean,
    /** Set when `output` is a preview: the full length on the server. */
    fullOutputLength?: number
  ) => void
  /** Append a live event (Monitor notification, status change) to a tool call. */
  appendToolEvent: (
    sessionId: string,
    toolUseId: string,
    event: ToolLiveEvent
  ) => void
  /** Set a Claude subagent's token/tool/time totals on its Task/Agent call. */
  setToolCallSubagentUsage: (
    sessionId: string,
    toolUseId: string,
    usage: SubagentUsage
  ) => void
  /** Set a tool call's lifecycle status (armed/running/done/timeout/error). */
  setToolCallStatus: (
    sessionId: string,
    toolUseId: string,
    status: NonNullable<ToolCall['status']>
  ) => void
  clearToolCalls: (sessionId: string) => void

  // Actions - Content blocks (session-based, for inline tool rendering)
  addTextBlock: (sessionId: string, text: string) => void
  addToolBlock: (sessionId: string, toolCallId: string) => void
  addUserInputBlock: (sessionId: string, text: string) => void
  addThinkingBlock: (sessionId: string, thinking: string) => void
  clearStreamingContentBlocks: (sessionId: string) => void
  getStreamingContentBlocks: (sessionId: string) => ContentBlock[]
  setStreamingReplayContentBlocks: (
    sessionId: string,
    blocks: ContentBlock[]
  ) => void
  consumeStreamingReplayText: (sessionId: string, text: string) => string
  consumeStreamingReplayThinking: (
    sessionId: string,
    thinking: string
  ) => string
  consumeStreamingReplayToolBlock: (
    sessionId: string,
    toolCallId: string
  ) => boolean
  consumeStreamingReplayUserInput: (sessionId: string, text: string) => boolean
  clearStreamingReplayContentBlocks: (sessionId: string) => void

  // Actions - Thinking content (session-based, for extended thinking)
  appendThinkingContent: (sessionId: string, content: string) => void
  clearThinkingContent: (sessionId: string) => void
  getThinkingContent: (sessionId: string) => string

  // Actions - Input drafts (session-based)
  setInputDraft: (sessionId: string, value: string) => void
  clearInputDraft: (sessionId: string) => void

  // Actions - Execution mode (session-based)
  cycleExecutionMode: (sessionId: string) => void
  setPermissionMode: (sessionId: string, mode: PermissionMode) => void
  setExecutionMode: (sessionId: string, mode: ExecutionMode) => void
  getExecutionMode: (sessionId: string) => ExecutionMode

  // Actions - Thinking level (session-based)
  setThinkingLevel: (sessionId: string, level: ThinkingLevel) => void
  getThinkingLevel: (sessionId: string) => ThinkingLevel
  // Actions - Effort level (session-based, for Opus 4.6 adaptive thinking)
  setEffortLevel: (sessionId: string, level: EffortLevel) => void
  getEffortLevel: (sessionId: string) => EffortLevel

  // Actions - Selected backend (session-based)
  setSelectedBackend: (sessionId: string, backend: CliBackend) => void

  // Actions - Selected model (session-based)
  setSelectedModel: (sessionId: string, model: string) => void

  // Actions - Selected provider (session-based)
  setSelectedProvider: (sessionId: string, provider: string | null) => void

  // Actions - Copy all per-session settings from one session to another
  copySessionSettings: (fromSessionId: string, toSessionId: string) => void

  // Actions - MCP servers (session-based)
  setEnabledMcpServers: (sessionId: string, servers: string[]) => void
  toggleMcpServer: (
    sessionId: string,
    serverName: string,
    currentDefaults?: string[]
  ) => void

  // Actions - Question answering (session-based)
  markQuestionAnswered: (
    sessionId: string,
    toolCallId: string,
    answers: QuestionAnswer[]
  ) => void
  clearQuestionAnswer: (sessionId: string, toolCallId: string) => void
  isQuestionAnswered: (sessionId: string, toolCallId: string) => boolean
  getSubmittedAnswers: (
    sessionId: string,
    toolCallId: string
  ) => QuestionAnswer[] | undefined

  // Actions - Question skipping (session-based, auto-skips all subsequent questions)
  setQuestionsSkipped: (sessionId: string, skipped: boolean) => void
  areQuestionsSkipped: (sessionId: string) => boolean
  setAgentWidgetExpanded: (sessionId: string, expanded: boolean) => void
  dismissAgentWidget: (sessionId: string, agentIds: string[]) => void
  setQueuedPromptsExpanded: (sessionId: string, expanded: boolean) => void

  // Actions - Error handling (session-based)
  setError: (sessionId: string, error: string | null) => void
  setQueueHeld: (sessionId: string, held: boolean) => void
  setLastSentMessage: (sessionId: string, message: string) => void
  clearLastSentMessage: (sessionId: string) => void
  setLastSentArgs: (sessionId: string, args: SendMessageArgs) => void
  armAutoResume: (sessionId: string, resumeAtMs: number) => void
  disarmAutoResume: (sessionId: string) => void
  setLastSentAttachments: (
    sessionId: string,
    attachments: {
      images: PendingImage[]
      files: PendingFile[]
      textFiles: PendingTextFile[]
      skills: PendingSkill[]
    }
  ) => void
  clearLastSentAttachments: (sessionId: string) => void
  restoreAttachments: (sessionId: string) => void

  // Actions - Setup script results (worktree-based)
  addSetupScriptResult: (worktreeId: string, result: SetupScriptResult) => void
  clearSetupScriptResult: (worktreeId: string) => void
  dismissSetupScript: (worktreeId: string) => void

  // Actions - Pending images (session-based)
  addPendingImage: (sessionId: string, image: PendingImage) => void
  updatePendingImage: (
    sessionId: string,
    imageId: string,
    updates: Partial<PendingImage>
  ) => void
  removePendingImage: (sessionId: string, imageId: string) => void
  clearPendingImages: (sessionId: string) => void
  getPendingImages: (sessionId: string) => PendingImage[]

  // Actions - Pending files (session-based, for @ mentions)
  addPendingFile: (sessionId: string, file: PendingFile) => void
  removePendingFile: (sessionId: string, fileId: string) => void
  clearPendingFiles: (sessionId: string) => void
  getPendingFiles: (sessionId: string) => PendingFile[]

  // Actions - Pending skills (session-based, for / mentions)
  addPendingSkill: (sessionId: string, skill: PendingSkill) => void
  removePendingSkill: (sessionId: string, skillId: string) => void
  clearPendingSkills: (sessionId: string) => void
  getPendingSkills: (sessionId: string) => PendingSkill[]

  // Actions - Pending text files (session-based)
  addPendingTextFile: (sessionId: string, textFile: PendingTextFile) => void
  updatePendingTextFile: (
    sessionId: string,
    textFileId: string,
    content: string,
    size: number,
    tableRows?: PendingTextFile['tableRows']
  ) => void
  removePendingTextFile: (sessionId: string, textFileId: string) => void
  clearPendingTextFiles: (sessionId: string) => void
  getPendingTextFiles: (sessionId: string) => PendingTextFile[]

  // Actions - Active todos (session-based)
  setActiveTodos: (sessionId: string, todos: Todo[]) => void
  clearActiveTodos: (sessionId: string) => void
  getActiveTodos: (sessionId: string) => Todo[]

  // Fixed review findings per session (keyed by finding identifier)
  fixedFindings: Record<string, Set<string>>

  // Actions - Fixed findings (session-based)
  markFindingFixed: (sessionId: string, findingKey: string) => void
  isFindingFixed: (sessionId: string, findingKey: string) => boolean
  clearFixedFindings: (sessionId: string) => void

  // Actions - Streaming plan approvals (session-based)
  setStreamingPlanApproved: (sessionId: string, approved: boolean) => void
  isStreamingPlanApproved: (sessionId: string) => boolean
  clearStreamingPlanApproval: (sessionId: string) => void

  // Actions - Message queue (session-based)
  enqueueMessage: (sessionId: string, message: QueuedMessage) => void
  dequeueMessage: (sessionId: string) => QueuedMessage | undefined
  removeQueuedMessage: (sessionId: string, messageId: string) => void
  updateQueuedMessage: (
    sessionId: string,
    messageId: string,
    edit: QueuedMessageEdit
  ) => void
  /** Load a queued message (text + attachments) into the composer to edit it */
  startEditingQueuedMessage: (sessionId: string, message: QueuedMessage) => void
  stopEditingQueuedMessage: (sessionId: string) => void
  moveQueuedMessageFront: (sessionId: string, messageId: string) => void
  clearQueue: (sessionId: string) => void
  getQueueLength: (sessionId: string) => number
  getQueuedMessages: (sessionId: string) => QueuedMessage[]
  forceProcessQueue: (sessionId: string) => void

  // Actions - Executing mode (tracks mode prompt was sent with)
  setExecutingMode: (sessionId: string, mode: ExecutionMode) => void
  clearExecutingMode: (sessionId: string) => void
  getExecutingMode: (sessionId: string) => ExecutionMode | undefined

  // Actions - Permission approvals (session-scoped)
  addApprovedTool: (sessionId: string, toolPattern: string) => void
  getApprovedTools: (sessionId: string) => string[]
  clearApprovedTools: (sessionId: string) => void

  // Actions - Pending permission denials
  setPendingDenials: (sessionId: string, denials: PermissionDenial[]) => void
  clearPendingDenials: (sessionId: string) => void
  getPendingDenials: (sessionId: string) => PermissionDenial[]
  setPendingCodexCommandApprovalRequests: (
    sessionId: string,
    requests: CodexCommandApprovalRequest[]
  ) => void
  clearPendingCodexCommandApprovalRequests: (sessionId: string) => void
  getPendingCodexCommandApprovalRequests: (
    sessionId: string
  ) => CodexCommandApprovalRequest[]
  setPendingCodexPermissionRequests: (
    sessionId: string,
    requests: CodexPermissionRequest[]
  ) => void
  clearPendingCodexPermissionRequests: (sessionId: string) => void
  getPendingCodexPermissionRequests: (
    sessionId: string
  ) => CodexPermissionRequest[]
  setPendingOpencodePermissionRequests: (
    sessionId: string,
    requests: OpenCodePermissionRequest[]
  ) => void
  clearPendingOpencodePermissionRequests: (sessionId: string) => void
  getPendingOpencodePermissionRequests: (
    sessionId: string
  ) => OpenCodePermissionRequest[]
  setPendingCodexUserInputRequests: (
    sessionId: string,
    requests: CodexUserInputRequest[]
  ) => void
  clearPendingCodexUserInputRequests: (sessionId: string) => void
  getPendingCodexUserInputRequests: (
    sessionId: string
  ) => CodexUserInputRequest[]
  setPendingCodexMcpElicitationRequests: (
    sessionId: string,
    requests: CodexMcpElicitationRequest[]
  ) => void
  clearPendingCodexMcpElicitationRequests: (sessionId: string) => void
  getPendingCodexMcpElicitationRequests: (
    sessionId: string
  ) => CodexMcpElicitationRequest[]
  setPendingCodexDynamicToolCallRequests: (
    sessionId: string,
    requests: CodexDynamicToolCallRequest[]
  ) => void
  clearPendingCodexDynamicToolCallRequests: (sessionId: string) => void
  getPendingCodexDynamicToolCallRequests: (
    sessionId: string
  ) => CodexDynamicToolCallRequest[]

  // Actions - Denied message context (for re-send)
  setDeniedMessageContext: (
    sessionId: string,
    context: {
      message: string
      model?: string
      executionMode?: ExecutionMode
      thinkingLevel?: ThinkingLevel
    }
  ) => void
  clearDeniedMessageContext: (sessionId: string) => void
  getDeniedMessageContext: (sessionId: string) =>
    | {
        message: string
        model?: string
        executionMode?: ExecutionMode
        thinkingLevel?: ThinkingLevel
      }
    | undefined

  // Actions - Backend run state (the backend is the source of truth)
  /**
   * Record a versioned run-state event. Returns false when the event is older
   * than the version already applied, so the caller drops it. Unversioned
   * events (no `version`) are always accepted.
   */
  acceptRunStateVersion: (
    sessionId: string,
    version: number | null | undefined
  ) => boolean
  /**
   * Reconcile sending/streaming/waiting indicators from a backend snapshot.
   * Returns the sessions whose run it ended while streamed output was still
   * on screen; the caller refetches those so the persisted reply replaces it.
   */
  applyRunStateSnapshot: (
    states: RunState[],
    options: RunStateSnapshotOptions
  ) => string[]

  // Actions - Batch state transitions (single set() to avoid render cascades)
  /** Atomically clear all streaming state and mark session as reviewing */
  completeSession: (sessionId: string) => void
  /** Atomically clear all streaming state for a user cancellation */
  cancelSession: (sessionId: string) => void
  /** Atomically clear streaming state and mark session as waiting for input */
  pauseSession: (sessionId: string) => void
  /** Atomically clear streaming state after an error, mark as reviewing */
  failSession: (sessionId: string) => void

  // Actions - Unified session state cleanup (for close)
  clearSessionState: (
    sessionId: string,
    options?: { removeReferences?: boolean }
  ) => void
  /** Remove all session and worktree keyed state after a worktree is gone. */
  clearWorktreeState: (worktreeId: string) => string[]

  // Actions - Compaction tracking
  setCompacting: (sessionId: string, compacting: boolean) => void
  /** An empty description ends the wait. */
  setMonitorWait: (sessionId: string, description: string) => void
  setLastCompaction: (sessionId: string, trigger: string) => void
  getLastCompaction: (
    sessionId: string
  ) => { timestamp: number; trigger: string } | undefined
  clearLastCompaction: (sessionId: string) => void

  // Actions - Worktree loading operations (commit, pr, review, merge, pull)
  setWorktreeLoading: (worktreeId: string, operation: string) => void
  clearWorktreeLoading: (worktreeId: string) => void
  getWorktreeLoadingOperation: (worktreeId: string) => string | null

  // Actions - Canvas-selected session (for magic menu targeting)
  // Legacy actions (deprecated - for backward compatibility)
  /** @deprecated Use addSendingSession instead */
  addSendingWorktree: (worktreeId: string) => void
  /** @deprecated Use removeSendingSession instead */
  removeSendingWorktree: (worktreeId: string) => void
}

function withoutHiddenTable(
  hidden: Record<string, string[]>,
  sessionId: string,
  tableKey: string
): Record<string, string[]> {
  const keys = hidden[sessionId]
  if (!keys?.includes(tableKey)) return hidden
  const nextKeys = keys.filter(k => k !== tableKey)
  if (nextKeys.length > 0) return { ...hidden, [sessionId]: nextKeys }
  const { [sessionId]: _removed, ...rest } = hidden
  return rest
}

const SESSION_SCOPED_RECORD_KEYS = [
  'reviewResults',
  'fixedReviewFindings',
  'fixedFindings',
  'tableCheckedRows',
  'hiddenTableChecklists',
  'pinnedTables',
  'sendingSessionIds',
  'runStateVersions',
  'sendStartedAt',
  'localSendIds',
  'completedDurations',
  'userInitiatedSessionIds',
  'waitingForInputSessionIds',
  'streamingContents',
  'activeToolCalls',
  'streamingContentBlocks',
  'streamingReplayContentBlocks',
  'streamingThinkingContent',
  'inputDrafts',
  'executionModes',
  'permissionModes',
  'thinkingLevels',
  'effortLevels',
  'selectedBackends',
  'selectedModels',
  'selectedProviders',
  'enabledMcpServers',
  'answeredQuestions',
  'submittedAnswers',
  'errors',
  'lastSentMessages',
  'lastSentAttachments',
  'pendingImages',
  'pendingFiles',
  'pendingSkills',
  'pendingTextFiles',
  'activeTodos',
  'streamingPlanApprovals',
  'messageQueues',
  'editingQueuedMessageIds',
  'executingModes',
  'approvedTools',
  'pendingPermissionDenials',
  'pendingCodexCommandApprovalRequests',
  'pendingCodexPermissionRequests',
  'pendingOpencodePermissionRequests',
  'pendingCodexUserInputRequests',
  'pendingCodexMcpElicitationRequests',
  'pendingCodexDynamicToolCallRequests',
  'deniedMessageContext',
  'lastCompaction',
  'compactingSessions',
  'monitorWaits',
  'reviewingSessions',
  'sessionStatusOverrides',
  'planFilePaths',
  'pendingPlanMessageIds',
  'skippedQuestionSessions',
  'expandedAgentWidgetSessions',
  'dismissedAgentWidgetIds',
  'expandedQueuedPromptsSessions',
  'sessionLabels',
  'codexGoals',
] as const

function omitRecordEntries<T extends object>(
  record: T,
  shouldRemove: (key: string, value: unknown) => boolean
): T {
  let changed = false
  const nextEntries: [string, unknown][] = []

  for (const [key, value] of Object.entries(record)) {
    if (shouldRemove(key, value)) {
      changed = true
    } else {
      nextEntries.push([key, value])
    }
  }

  return changed ? (Object.fromEntries(nextEntries) as T) : record
}

function omitRecordKeys<T extends object>(
  record: T,
  keys: ReadonlySet<string>
): T {
  return omitRecordEntries(record, key => keys.has(key))
}

function collectSessionIdsForWorktree(
  state: ChatUIState,
  worktreeId: string
): Set<string> {
  const sessionIds = new Set<string>()

  for (const [sessionId, mappedWorktreeId] of Object.entries(
    state.sessionWorktreeMap
  )) {
    if (mappedWorktreeId === worktreeId) sessionIds.add(sessionId)
  }

  for (const [mappedWorktreeId, sessionId] of Object.entries(
    state.activeSessionIds
  )) {
    if (mappedWorktreeId === worktreeId) sessionIds.add(sessionId)
  }

  for (const { worktreeId: mappedWorktreeId, sessionId } of Object.values(
    state.lastOpenedPerProject
  )) {
    if (mappedWorktreeId === worktreeId) sessionIds.add(sessionId)
  }

  return sessionIds
}

function clearSessionScopedState(
  state: ChatUIState,
  sessionIds: ReadonlySet<string>
): Partial<ChatUIState> {
  if (sessionIds.size === 0) return {}

  const updates: Partial<ChatUIState> = {}
  for (const key of SESSION_SCOPED_RECORD_KEYS) {
    const next = omitRecordKeys(state[key], sessionIds)
    if (next !== state[key]) {
      Object.assign(updates, { [key]: next })
    }
  }

  const scheduledWakeupIds = new Set(
    Object.entries(state.scheduledWakeupSessionIds)
      .filter(([, sessionId]) => sessionIds.has(sessionId))
      .map(([toolCallId]) => toolCallId)
  )
  const scheduledWakeups = omitRecordKeys(
    state.scheduledWakeups,
    scheduledWakeupIds
  )
  const scheduledWakeupSessionIds = omitRecordKeys(
    state.scheduledWakeupSessionIds,
    scheduledWakeupIds
  )
  if (scheduledWakeups !== state.scheduledWakeups) {
    updates.scheduledWakeups = scheduledWakeups
  }
  if (scheduledWakeupSessionIds !== state.scheduledWakeupSessionIds) {
    updates.scheduledWakeupSessionIds = scheduledWakeupSessionIds
  }

  return updates
}

/**
 * True while a session's AI name is pending. A client that missed the
 * session-renamed event (e.g. a phone app in the background) stops showing
 * "Generating…" once it loads a session name that differs from the name
 * when naming started.
 */
export function isGeneratingSessionName(
  namingSessionIds: Record<string, string | null>,
  session: { id: string; name: string }
): boolean {
  const nameAtStart = namingSessionIds[session.id]
  if (nameAtStart === undefined) return false
  return nameAtStart === null || nameAtStart === session.name
}

export const useChatStore = create<ChatUIState>()(
  devtools(
    (set, get) => ({
      // Initial state
      activeWorktreeId: null,
      activeWorktreePath: null,
      lastActiveWorktreeId: null,
      lastOpenedPerProject: {},
      activeSessionIds: {},
      reviewResults: {},
      reviewSidebarVisible: false,
      fixedReviewFindings: {},
      tableCheckedRows: {},
      hiddenTableChecklists: {},
      pinnedTables: {},
      worktreePaths: {},
      sendingSessionIds: {},
      runStateVersions: {},
      namingSessionIds: {},
      sendStartedAt: {},
      localSendIds: {},
      completedDurations: {},
      userInitiatedSessionIds: {},
      waitingForInputSessionIds: {},
      sessionWorktreeMap: {},
      streamingContents: {},
      activeToolCalls: {},
      streamingContentBlocks: {},
      streamingReplayContentBlocks: {},
      streamingThinkingContent: {},
      inputDrafts: {},
      executionModes: {},
      permissionModes: {},
      thinkingLevels: {},
      effortLevels: {},
      selectedBackends: {},
      selectedModels: {},
      selectedProviders: {},
      enabledMcpServers: {},
      scheduledWakeups: {},
      scheduledWakeupSessionIds: {},
      answeredQuestions: {},
      submittedAnswers: {},
      errors: {},
      queueHeld: {},
      lastSentMessages: {},
      lastSentArgs: {},
      autoResume: {},
      lastSentAttachments: {},
      setupScriptResults: {},
      dismissedSetupScripts: {},
      pendingImages: {},
      pendingFiles: {},
      pendingSkills: {},
      pendingTextFiles: {},
      activeTodos: {},
      fixedFindings: {},
      streamingPlanApprovals: {},
      messageQueues: {},
      editingQueuedMessageIds: {},
      executingModes: {},
      approvedTools: {},
      pendingPermissionDenials: {},
      pendingCodexCommandApprovalRequests: {},
      pendingCodexPermissionRequests: {},
      pendingOpencodePermissionRequests: {},
      pendingCodexUserInputRequests: {},
      pendingCodexMcpElicitationRequests: {},
      pendingCodexDynamicToolCallRequests: {},
      deniedMessageContext: {},
      lastCompaction: {},
      compactingSessions: {},
      monitorWaits: {},
      reviewingSessions: {},
      sessionStatusOverrides: {},
      planFilePaths: {},
      pendingPlanMessageIds: {},
      skippedQuestionSessions: {},
      expandedAgentWidgetSessions: {},
      dismissedAgentWidgetIds: {},
      expandedQueuedPromptsSessions: {},
      worktreeLoadingOperations: {},
      sessionLabels: {},
      codexGoals: {},
      pendingMagicCommand: null,

      // Session management
      setActiveSession: (worktreeId, sessionId, options) => {
        set(
          state => {
            const activeUnchanged =
              state.activeSessionIds[worktreeId] === sessionId
            const mapUnchanged =
              state.sessionWorktreeMap[sessionId] === worktreeId
            if (activeUnchanged && mapUnchanged) return state
            return {
              activeSessionIds: activeUnchanged
                ? state.activeSessionIds
                : {
                    ...state.activeSessionIds,
                    [worktreeId]: sessionId,
                  },
              // Also track which worktree this session belongs to
              sessionWorktreeMap: mapUnchanged
                ? state.sessionWorktreeMap
                : {
                    ...state.sessionWorktreeMap,
                    [sessionId]: worktreeId,
                  },
            }
          },
          undefined,
          'setActiveSession'
        )

        if (options?.markOpened !== false) {
          const resource = parseServerResourceKey(sessionId)
          const markOpened = resource
            ? invokeForServer(resource.serverId, 'set_session_last_opened', {
                sessionId: resource.resourceId,
              })
            : invoke('set_session_last_opened', { sessionId })
          markOpened
            .then(() => {
              window.dispatchEvent(
                new CustomEvent('session-opened', {
                  detail: { sessionIds: [sessionId] },
                })
              )
            })
            .catch(() => undefined)
        }
      },

      getActiveSession: worktreeId => get().activeSessionIds[worktreeId],

      // AI Review results management (session-scoped)
      setReviewResults: (sessionId, results) =>
        set(
          state => ({
            reviewResults: { ...state.reviewResults, [sessionId]: results },
            reviewSidebarVisible: true,
          }),
          undefined,
          'setReviewResults'
        ),

      clearReviewResults: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...restResults } = state.reviewResults
            const { [sessionId]: __, ...restFixed } = state.fixedReviewFindings
            return {
              reviewResults: restResults,
              fixedReviewFindings: restFixed,
            }
          },
          undefined,
          'clearReviewResults'
        ),

      setReviewSidebarVisible: visible =>
        set(
          { reviewSidebarVisible: visible },
          undefined,
          'setReviewSidebarVisible'
        ),

      toggleReviewSidebar: () =>
        set(
          state => ({ reviewSidebarVisible: !state.reviewSidebarVisible }),
          undefined,
          'toggleReviewSidebar'
        ),

      // AI Review fixed findings (session-scoped)
      markReviewFindingFixed: (sessionId, findingKey) =>
        set(
          state => {
            const existing = state.fixedReviewFindings[sessionId] ?? new Set()
            const updated = new Set(existing)
            updated.add(findingKey)
            return {
              fixedReviewFindings: {
                ...state.fixedReviewFindings,
                [sessionId]: updated,
              },
            }
          },
          undefined,
          'markReviewFindingFixed'
        ),

      isReviewFindingFixed: (sessionId, findingKey) =>
        get().fixedReviewFindings[sessionId]?.has(findingKey) ?? false,

      clearFixedReviewFindings: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.fixedReviewFindings
            return { fixedReviewFindings: rest }
          },
          undefined,
          'clearFixedReviewFindings'
        ),

      // Table checklist (session-scoped, persisted)
      enableTableChecklist: (sessionId, tableKey) =>
        set(
          state => {
            const sessionTables = state.tableCheckedRows[sessionId] ?? {}
            const hidden = state.hiddenTableChecklists[sessionId]
            if (hidden?.includes(tableKey)) {
              // Show the rows that were checked while checklist mode was off
              return {
                hiddenTableChecklists: withoutHiddenTable(
                  state.hiddenTableChecklists,
                  sessionId,
                  tableKey
                ),
              }
            }
            if (tableKey in sessionTables) return state
            return {
              tableCheckedRows: {
                ...state.tableCheckedRows,
                [sessionId]: {
                  ...sessionTables,
                  [tableKey]: new Set<number>(),
                },
              },
            }
          },
          undefined,
          'enableTableChecklist'
        ),

      disableTableChecklist: (sessionId, tableKey) =>
        set(
          state => {
            const sessionTables = state.tableCheckedRows[sessionId]
            if (!sessionTables || !(tableKey in sessionTables)) return state
            const { [tableKey]: _removed, ...restTables } = sessionTables
            const nextSession = restTables
            const hiddenTableChecklists = withoutHiddenTable(
              state.hiddenTableChecklists,
              sessionId,
              tableKey
            )
            if (Object.keys(nextSession).length === 0) {
              const { [sessionId]: __, ...restSessions } =
                state.tableCheckedRows
              return { tableCheckedRows: restSessions, hiddenTableChecklists }
            }
            return {
              tableCheckedRows: {
                ...state.tableCheckedRows,
                [sessionId]: nextSession,
              },
              hiddenTableChecklists,
            }
          },
          undefined,
          'disableTableChecklist'
        ),

      toggleTableRowChecked: (sessionId, tableKey, rowIndex) =>
        set(
          state => {
            const sessionTables = state.tableCheckedRows[sessionId]
            if (!sessionTables) return state
            const existing = sessionTables[tableKey]
            if (!existing) return state
            const updated = new Set(existing)
            if (updated.has(rowIndex)) {
              updated.delete(rowIndex)
            } else {
              updated.add(rowIndex)
            }
            return {
              tableCheckedRows: {
                ...state.tableCheckedRows,
                [sessionId]: { ...sessionTables, [tableKey]: updated },
              },
            }
          },
          undefined,
          'toggleTableRowChecked'
        ),

      checkTableRow: (sessionId, tableKey, rowIndex) =>
        set(
          state => {
            const sessionTables = state.tableCheckedRows[sessionId] ?? {}
            const existing = sessionTables[tableKey]
            if (existing?.has(rowIndex)) return state
            const next: Partial<ChatUIState> = {
              tableCheckedRows: {
                ...state.tableCheckedRows,
                [sessionId]: {
                  ...sessionTables,
                  [tableKey]: new Set(existing).add(rowIndex),
                },
              },
            }
            if (!existing) {
              // Checklist mode is off: track the check without showing it
              next.hiddenTableChecklists = {
                ...state.hiddenTableChecklists,
                [sessionId]: [
                  ...(state.hiddenTableChecklists[sessionId] ?? []),
                  tableKey,
                ],
              }
            }
            return next
          },
          undefined,
          'checkTableRow'
        ),

      togglePinnedTable: (sessionId, table) =>
        set(
          state => {
            const pins = state.pinnedTables[sessionId] ?? []
            const next = pins.some(p => p.key === table.key)
              ? pins.filter(p => p.key !== table.key)
              : [...pins, table]
            if (next.length === 0) {
              const { [sessionId]: _removed, ...rest } = state.pinnedTables
              return { pinnedTables: rest }
            }
            return {
              pinnedTables: { ...state.pinnedTables, [sessionId]: next },
            }
          },
          undefined,
          'togglePinnedTable'
        ),

      renameTableKeys: (sessionId, rename) =>
        set(
          state => {
            const pins = state.pinnedTables[sessionId]
            const checked = state.tableCheckedRows[sessionId]
            const hidden = state.hiddenTableChecklists[sessionId]
            const pinsChanged = pins?.some(p => rename(p.key) !== p.key)
            const checkedChanged =
              checked && Object.keys(checked).some(k => rename(k) !== k)
            const hiddenChanged = hidden?.some(k => rename(k) !== k)
            if (!pinsChanged && !checkedChanged && !hiddenChanged) return state
            const next: Partial<ChatUIState> = {}
            if (pins && pinsChanged) {
              next.pinnedTables = {
                ...state.pinnedTables,
                [sessionId]: pins.map(p => ({ ...p, key: rename(p.key) })),
              }
            }
            if (checked && checkedChanged) {
              next.tableCheckedRows = {
                ...state.tableCheckedRows,
                [sessionId]: Object.fromEntries(
                  Object.entries(checked).map(([k, rows]) => [rename(k), rows])
                ),
              }
            }
            if (hidden && hiddenChanged) {
              next.hiddenTableChecklists = {
                ...state.hiddenTableChecklists,
                [sessionId]: hidden.map(rename),
              }
            }
            return next
          },
          undefined,
          'renameTableKeys'
        ),

      // ScheduleWakeup indicator state
      setScheduledWakeup: (toolCallId, wakeup, sessionId) =>
        set(
          state => {
            const wakeupUnchanged =
              state.scheduledWakeups[toolCallId] === wakeup
            const mappedSessionId =
              sessionId ?? state.scheduledWakeupSessionIds[toolCallId]
            const sessionMappingUnchanged =
              mappedSessionId === state.scheduledWakeupSessionIds[toolCallId]

            if (wakeupUnchanged && sessionMappingUnchanged) return state

            return {
              scheduledWakeups: wakeupUnchanged
                ? state.scheduledWakeups
                : {
                    ...state.scheduledWakeups,
                    [toolCallId]: wakeup,
                  },
              scheduledWakeupSessionIds:
                mappedSessionId && !sessionMappingUnchanged
                  ? {
                      ...state.scheduledWakeupSessionIds,
                      [toolCallId]: mappedSessionId,
                    }
                  : state.scheduledWakeupSessionIds,
            }
          },
          undefined,
          'setScheduledWakeup'
        ),
      markScheduledWakeupStatus: (toolCallId, status) =>
        set(
          state => {
            const existing = state.scheduledWakeups[toolCallId]
            if (!existing || existing.status === status) return state
            return {
              scheduledWakeups: {
                ...state.scheduledWakeups,
                [toolCallId]: { ...existing, status },
              },
            }
          },
          undefined,
          'markScheduledWakeupStatus'
        ),
      removeScheduledWakeup: toolCallId =>
        set(
          state => {
            if (
              !(toolCallId in state.scheduledWakeups) &&
              !(toolCallId in state.scheduledWakeupSessionIds)
            ) {
              return state
            }
            const scheduledWakeups = omitRecordKeys(
              state.scheduledWakeups,
              new Set([toolCallId])
            )
            const scheduledWakeupSessionIds = omitRecordKeys(
              state.scheduledWakeupSessionIds,
              new Set([toolCallId])
            )
            return { scheduledWakeups, scheduledWakeupSessionIds }
          },
          undefined,
          'removeScheduledWakeup'
        ),

      // Reviewing status management (persisted) — thin wrapper over status override
      setSessionReviewing: (sessionId, reviewing) => {
        get().setSessionStatusOverride(sessionId, reviewing ? 'review' : null)
      },

      isSessionReviewing: sessionId =>
        get().sessionStatusOverrides[sessionId] === 'review' ||
        (get().reviewingSessions[sessionId] ?? false),

      setSessionStatusOverride: (sessionId, status) =>
        set(
          state => {
            const current = state.sessionStatusOverrides[sessionId] ?? null
            if (current === status) {
              // Still ensure reviewingSessions stays in sync
              if (status === 'review' && !state.reviewingSessions[sessionId]) {
                return {
                  reviewingSessions: {
                    ...state.reviewingSessions,
                    [sessionId]: true,
                  },
                }
              }
              if (status !== 'review' && sessionId in state.reviewingSessions) {
                const { [sessionId]: _, ...rest } = state.reviewingSessions
                return { reviewingSessions: rest }
              }
              return state
            }

            let nextOverrides = { ...state.sessionStatusOverrides }
            let reviewingSessions = state.reviewingSessions
            let waitingForInputSessionIds = state.waitingForInputSessionIds
            let pendingPlanMessageIds = state.pendingPlanMessageIds

            if (status === null) {
              const { [sessionId]: _removed, ...restOverrides } = nextOverrides
              nextOverrides = restOverrides
            } else {
              nextOverrides[sessionId] = status
            }

            if (status === 'review') {
              if (!reviewingSessions[sessionId]) {
                reviewingSessions = {
                  ...reviewingSessions,
                  [sessionId]: true,
                }
              }
              // Clear waiting so review takes visual priority (legacy behavior)
              if (sessionId in waitingForInputSessionIds) {
                const { [sessionId]: _w, ...restW } = waitingForInputSessionIds
                waitingForInputSessionIds = restW
              }
              if (sessionId in pendingPlanMessageIds) {
                const { [sessionId]: _p, ...restP } = pendingPlanMessageIds
                pendingPlanMessageIds = restP
              }
            } else if (sessionId in reviewingSessions) {
              const { [sessionId]: _, ...rest } = reviewingSessions
              reviewingSessions = rest
            }

            return {
              sessionStatusOverrides: nextOverrides,
              reviewingSessions,
              waitingForInputSessionIds,
              pendingPlanMessageIds,
            }
          },
          undefined,
          'setSessionStatusOverride'
        ),

      getSessionStatusOverride: sessionId =>
        get().sessionStatusOverrides[sessionId] ?? null,

      // Session label management (persisted)
      setSessionLabel: (sessionId, label) =>
        set(
          state => {
            const current = state.sessionLabels[sessionId]
            if (label) {
              if (
                current?.name === label.name &&
                current?.color === label.color &&
                current?.pinned === label.pinned
              ) {
                return state
              }
              return {
                sessionLabels: {
                  ...state.sessionLabels,
                  [sessionId]: label,
                },
              }
            } else {
              if (!current) return state
              const { [sessionId]: _, ...rest } = state.sessionLabels
              return { sessionLabels: rest }
            }
          },
          undefined,
          'setSessionLabel'
        ),

      // Plan file path management
      setPlanFilePath: (sessionId, path) =>
        set(
          state => {
            if (path) {
              return {
                planFilePaths: {
                  ...state.planFilePaths,
                  [sessionId]: path,
                },
              }
            } else {
              const { [sessionId]: _, ...rest } = state.planFilePaths
              return { planFilePaths: rest }
            }
          },
          undefined,
          'setPlanFilePath'
        ),

      getPlanFilePath: sessionId => get().planFilePaths[sessionId] ?? null,

      // Codex /goal objective management (server is source of truth; we mirror
      // the latest value in the store so the banner can re-render without a
      // round-trip after every notification).
      setCodexGoal: (sessionId, goal) =>
        set(
          state => {
            if (goal) {
              if (state.codexGoals[sessionId] === goal) return state
              return {
                codexGoals: { ...state.codexGoals, [sessionId]: goal },
              }
            }
            if (!(sessionId in state.codexGoals)) return state
            const { [sessionId]: _, ...rest } = state.codexGoals
            return { codexGoals: rest }
          },
          undefined,
          'setCodexGoal'
        ),

      getCodexGoal: sessionId => get().codexGoals[sessionId] ?? null,

      // Pending plan message ID management
      setPendingPlanMessageId: (sessionId, messageId) =>
        set(
          state => {
            if (messageId) {
              return {
                pendingPlanMessageIds: {
                  ...state.pendingPlanMessageIds,
                  [sessionId]: messageId,
                },
              }
            } else {
              const { [sessionId]: _, ...rest } = state.pendingPlanMessageIds
              return { pendingPlanMessageIds: rest }
            }
          },
          undefined,
          'setPendingPlanMessageId'
        ),

      getPendingPlanMessageId: sessionId =>
        get().pendingPlanMessageIds[sessionId] ?? null,

      // Worktree management
      setActiveWorktree: (id, path) => {
        set(
          state => ({
            activeWorktreeId: id,
            activeWorktreePath: path,
            // Remember last active worktree for dashboard restoration
            lastActiveWorktreeId: id ?? state.lastActiveWorktreeId,
            // Also register the path mapping when setting active worktree
            worktreePaths:
              id && path
                ? { ...state.worktreePaths, [id]: path }
                : state.worktreePaths,
          }),
          undefined,
          'setActiveWorktree'
        )

        // Fire-and-forget: update last_opened_at on the backend
        if (id) {
          invoke('set_worktree_last_opened', { worktreeId: id }).catch(
            () => undefined
          )
        }
      },

      clearActiveWorktree: () =>
        set(
          { activeWorktreeId: null, activeWorktreePath: null },
          undefined,
          'clearActiveWorktree'
        ),

      setLastActiveWorktreeId: id =>
        set({ lastActiveWorktreeId: id }, undefined, 'setLastActiveWorktreeId'),

      setLastOpenedForProject: (projectId, worktreeId, sessionId) =>
        set(
          state => {
            const existing = state.lastOpenedPerProject[projectId]
            if (
              existing?.worktreeId === worktreeId &&
              existing?.sessionId === sessionId
            )
              return state
            return {
              lastOpenedPerProject: {
                ...state.lastOpenedPerProject,
                [projectId]: { worktreeId, sessionId },
              },
            }
          },
          undefined,
          'setLastOpenedForProject'
        ),

      registerWorktreePath: (worktreeId, path) =>
        set(
          state =>
            state.worktreePaths[worktreeId] === path
              ? state
              : {
                  worktreePaths: { ...state.worktreePaths, [worktreeId]: path },
                },
          undefined,
          'registerWorktreePath'
        ),

      getWorktreePath: worktreeId => get().worktreePaths[worktreeId],

      // Sending state (session-based)
      addSendingSession: (sessionId, startTime, local = true) =>
        set(
          state => {
            // Guard: skip no-op updates to avoid re-renders on every streaming chunk
            if (state.sendingSessionIds[sessionId]) {
              if (startTime == null || state.sendStartedAt[sessionId] != null) {
                return state
              }
              return {
                sendStartedAt: {
                  ...state.sendStartedAt,
                  [sessionId]: startTime,
                },
              }
            }
            const now = startTime ?? Date.now()
            const { [sessionId]: _, ...restDurations } =
              state.completedDurations
            return {
              sendingSessionIds: {
                ...state.sendingSessionIds,
                [sessionId]: true,
              },
              sendStartedAt: { ...state.sendStartedAt, [sessionId]: now },
              ...(local
                ? { localSendIds: { ...state.localSendIds, [sessionId]: true } }
                : {}),
              completedDurations: restDurations,
            }
          },
          undefined,
          'addSendingSession'
        ),

      removeSendingSession: sessionId =>
        set(
          state => {
            if (!(sessionId in state.sendingSessionIds)) return state
            console.log(`[Store] removeSendingSession id=${sessionId}`, {
              wasSending: true,
              currentSending: Object.keys(state.sendingSessionIds),
            })
            const { [sessionId]: _, ...rest } = state.sendingSessionIds
            const { [sessionId]: _ls, ...localSendIds } = state.localSendIds
            return { sendingSessionIds: rest, localSendIds }
          },
          undefined,
          'removeSendingSession'
        ),

      isSending: sessionId => get().sendingSessionIds[sessionId] ?? false,

      setSessionNaming: (sessionId, isNaming, nameAtStart) =>
        set(
          state => {
            if (isNaming) {
              const value = nameAtStart ?? null
              if (state.namingSessionIds[sessionId] === value) return state
              return {
                namingSessionIds: {
                  ...state.namingSessionIds,
                  [sessionId]: value,
                },
              }
            }
            if (!(sessionId in state.namingSessionIds)) return state
            const { [sessionId]: _, ...rest } = state.namingSessionIds
            return { namingSessionIds: rest }
          },
          undefined,
          'setSessionNaming'
        ),

      // User-initiated sessions (auto-mark as opened on completion)
      addUserInitiatedSession: sessionId =>
        set(
          state => {
            if (state.userInitiatedSessionIds[sessionId]) return state
            return {
              userInitiatedSessionIds: {
                ...state.userInitiatedSessionIds,
                [sessionId]: true as const,
              },
            }
          },
          undefined,
          'addUserInitiatedSession'
        ),

      removeUserInitiatedSession: sessionId =>
        set(
          state => {
            if (!(sessionId in state.userInitiatedSessionIds)) return state
            const { [sessionId]: _, ...rest } = state.userInitiatedSessionIds
            return { userInitiatedSessionIds: rest }
          },
          undefined,
          'removeUserInitiatedSession'
        ),

      // Waiting for input state (session-based)
      setWaitingForInput: (sessionId, isWaiting) =>
        set(
          state => {
            if (isWaiting) {
              if (state.waitingForInputSessionIds[sessionId]) return state
              return {
                waitingForInputSessionIds: {
                  ...state.waitingForInputSessionIds,
                  [sessionId]: true,
                },
              }
            } else {
              if (!(sessionId in state.waitingForInputSessionIds)) return state
              const { [sessionId]: _, ...rest } =
                state.waitingForInputSessionIds
              return { waitingForInputSessionIds: rest }
            }
          },
          undefined,
          'setWaitingForInput'
        ),

      isWaitingForInput: sessionId =>
        get().waitingForInputSessionIds[sessionId] ?? false,

      // Worktree-level state checks (checks all sessions in a worktree)
      isWorktreeRunning: worktreeId => {
        const state = get()
        for (const [sessionId, isSending] of Object.entries(
          state.sendingSessionIds
        )) {
          if (isSending && state.sessionWorktreeMap[sessionId] === worktreeId) {
            return true
          }
        }
        return false
      },

      isWorktreeRunningNonPlan: worktreeId => {
        const state = get()
        for (const [sessionId, isSending] of Object.entries(
          state.sendingSessionIds
        )) {
          if (isSending && state.sessionWorktreeMap[sessionId] === worktreeId) {
            const mode = state.executingModes[sessionId]
            if (mode && mode !== 'plan') {
              return true
            }
          }
        }
        return false
      },

      isWorktreeWaiting: worktreeId => {
        const state = get()
        for (const [sessionId, toolCalls] of Object.entries(
          state.activeToolCalls
        )) {
          if (
            state.sessionWorktreeMap[sessionId] === worktreeId &&
            toolCalls.some(tc => isAskUserQuestion(tc) || isPlanToolCall(tc))
          ) {
            return true
          }
        }
        return false
      },

      // Streaming content (session-based)
      appendStreamingContent: (sessionId, chunk) =>
        set(
          state => ({
            streamingContents: {
              ...state.streamingContents,
              [sessionId]: (state.streamingContents[sessionId] ?? '') + chunk,
            },
          }),
          undefined,
          'appendStreamingContent'
        ),

      appendStreamingChunk: (sessionId, text) =>
        set(
          state => {
            if (!text) return state
            const blocks = state.streamingContentBlocks[sessionId] ?? []
            const lastBlock = blocks[blocks.length - 1]
            // Mirror addTextBlock: merge into a trailing text block, otherwise
            // start a new one (e.g. after a tool_use/thinking block).
            let newBlocks: ContentBlock[]
            if (lastBlock && lastBlock.type === 'text') {
              newBlocks = [...blocks]
              newBlocks[newBlocks.length - 1] = {
                type: 'text',
                text: lastBlock.text + text,
              }
            } else {
              newBlocks = [...blocks, { type: 'text', text }]
            }
            return {
              streamingContents: {
                ...state.streamingContents,
                [sessionId]: (state.streamingContents[sessionId] ?? '') + text,
              },
              streamingContentBlocks: {
                ...state.streamingContentBlocks,
                [sessionId]: newBlocks,
              },
            }
          },
          undefined,
          'appendStreamingChunk'
        ),

      setStreamingContent: (sessionId, content) =>
        set(
          state => {
            if (state.streamingContents[sessionId] === content) return state
            return {
              streamingContents: {
                ...state.streamingContents,
                [sessionId]: content,
              },
            }
          },
          undefined,
          'setStreamingContent'
        ),

      clearStreamingContent: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.streamingContents
            return { streamingContents: rest }
          },
          undefined,
          'clearStreamingContent'
        ),

      // Tool calls (session-based)
      addToolCall: (sessionId, toolCall) =>
        set(
          state => {
            const existing = state.activeToolCalls[sessionId] ?? []
            const existingIndex = existing.findIndex(
              tc => tc.id === toolCall.id
            )
            if (existingIndex !== -1) {
              // Already exists — update name/input if the new one has richer or newer data
              // (e.g., enriched question data, streaming Codex plan deltas, or a real
              // tool_use arriving after an early tool_result stub — see updateToolCallOutput).
              const old = existing[existingIndex]
              if (!old) return state
              const oldEmpty =
                old.input == null ||
                (typeof old.input === 'object' &&
                  Object.keys(old.input as object).length === 0)
              const newHasData =
                toolCall.input != null &&
                typeof toolCall.input === 'object' &&
                Object.keys(toolCall.input as object).length > 0
              const inputChanged =
                JSON.stringify(old.input ?? null) !==
                JSON.stringify(toolCall.input ?? null)
              const nameChanged =
                Boolean(toolCall.name) &&
                toolCall.name !== old.name &&
                // Prefer real tool names over the generic stub created for early results
                (old.name === 'Tool' || old.name === 'Unknown' || !old.name)
              if (
                (oldEmpty && newHasData) ||
                (newHasData && inputChanged) ||
                nameChanged
              ) {
                const output =
                  nameChanged && toolCall.name === 'Read'
                    ? ''
                    : nameChanged && toolCall.name === 'Monitor'
                      ? undefined
                      : old.output
                const updated = [...existing]
                updated[existingIndex] = {
                  ...old,
                  // Reconcile early results once the real tool name is known.
                  // Read contents can be large, while Monitor output duplicates
                  // its streamed events. Other tools (including Bash and
                  // questions) keep the result until normal handling replaces it.
                  name: nameChanged ? toolCall.name : old.name,
                  input:
                    (oldEmpty && newHasData) || (newHasData && inputChanged)
                      ? toolCall.input
                      : old.input,
                  output,
                }
                return {
                  activeToolCalls: {
                    ...state.activeToolCalls,
                    [sessionId]: updated,
                  },
                }
              }
              return state
            }
            return {
              activeToolCalls: {
                ...state.activeToolCalls,
                [sessionId]: [...existing, toolCall],
              },
            }
          },
          undefined,
          'addToolCall'
        ),

      updateToolCallOutput: (
        sessionId,
        toolUseId,
        output,
        isError,
        fullOutputLength
      ) =>
        set(
          state => {
            const toolCalls = state.activeToolCalls[sessionId] ?? []
            const existing = toolCalls.find(tc => tc.id === toolUseId)
            // Store `is_error` only when true (matches Rust's skip-if-false).
            const nextIsError = (isError ?? existing?.is_error) === true
            const full =
              fullOutputLength != null
                ? { full_output_length: fullOutputLength }
                : {}
            if (existing) {
              if (
                existing.output === output &&
                existing.full_output_length === fullOutputLength &&
                (existing.is_error === true) === nextIsError
              ) {
                return state
              }
              const updatedToolCalls = toolCalls.map(tc => {
                if (tc.id !== toolUseId) return tc
                const {
                  is_error: _prevIsError,
                  full_output_length: _prevFull,
                  ...rest
                } = tc
                return nextIsError
                  ? { ...rest, output, ...full, is_error: true }
                  : { ...rest, output, ...full }
              })
              return {
                activeToolCalls: {
                  ...state.activeToolCalls,
                  [sessionId]: updatedToolCalls,
                },
              }
            }
            // tool_result can arrive before tool_use (out-of-order events / race).
            // Keep the output on a stub so chat:done and the optimistic message
            // still surface bash/shell stdout instead of only the command.
            return {
              activeToolCalls: {
                ...state.activeToolCalls,
                [sessionId]: [
                  ...toolCalls,
                  {
                    id: toolUseId,
                    name: 'Tool',
                    input: {},
                    output,
                    ...full,
                    ...(nextIsError ? { is_error: true } : {}),
                  },
                ],
              },
            }
          },
          undefined,
          'updateToolCallOutput'
        ),

      appendToolEvent: (sessionId, toolUseId, event) =>
        set(
          state => {
            const toolCalls = state.activeToolCalls[sessionId] ?? []
            const existing = toolCalls.find(tc => tc.id === toolUseId)
            if (!existing) return state
            const prevEvents = existing.events ?? []
            // Derive status transitions from status events.
            let nextStatus = existing.status
            if (event.kind === 'monitor_status') {
              const p = event.payload as { status?: ToolCall['status'] } | null
              if (p?.status) nextStatus = p.status
            } else if (event.kind === 'monitor_done') {
              nextStatus = 'done'
            } else if (event.kind === 'monitor_event') {
              if (!nextStatus || nextStatus === 'armed') nextStatus = 'running'
            }
            const nextEvents = [...prevEvents, event]
            return {
              activeToolCalls: {
                ...state.activeToolCalls,
                [sessionId]: toolCalls.map(tc =>
                  tc.id === toolUseId
                    ? { ...tc, events: nextEvents, status: nextStatus }
                    : tc
                ),
              },
            }
          },
          undefined,
          'appendToolEvent'
        ),

      setToolCallSubagentUsage: (sessionId, toolUseId, usage) =>
        set(
          state => {
            const toolCalls = state.activeToolCalls[sessionId] ?? []
            const existing = toolCalls.find(tc => tc.id === toolUseId)
            const prev = existing?.subagent_usage
            if (
              !existing ||
              (prev?.total_tokens === usage.total_tokens &&
                prev.tool_uses === usage.tool_uses &&
                prev.duration_ms === usage.duration_ms &&
                prev.model === usage.model)
            ) {
              return state
            }
            return {
              activeToolCalls: {
                ...state.activeToolCalls,
                [sessionId]: toolCalls.map(tc =>
                  tc.id === toolUseId ? { ...tc, subagent_usage: usage } : tc
                ),
              },
            }
          },
          undefined,
          'setToolCallSubagentUsage'
        ),

      setToolCallStatus: (sessionId, toolUseId, status) =>
        set(
          state => {
            const toolCalls = state.activeToolCalls[sessionId] ?? []
            const existing = toolCalls.find(tc => tc.id === toolUseId)
            if (!existing || existing.status === status) return state
            return {
              activeToolCalls: {
                ...state.activeToolCalls,
                [sessionId]: toolCalls.map(tc =>
                  tc.id === toolUseId ? { ...tc, status } : tc
                ),
              },
            }
          },
          undefined,
          'setToolCallStatus'
        ),

      clearToolCalls: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.activeToolCalls
            return { activeToolCalls: rest }
          },
          undefined,
          'clearToolCalls'
        ),

      // Content blocks (session-based, for inline tool rendering)
      addTextBlock: (sessionId, text) =>
        set(
          state => {
            const blocks = state.streamingContentBlocks[sessionId] ?? []
            const lastBlock = blocks[blocks.length - 1]

            // If last block is text, append to it; otherwise create new text block
            if (lastBlock && lastBlock.type === 'text') {
              const newBlocks = [...blocks]
              newBlocks[newBlocks.length - 1] = {
                type: 'text',
                text: lastBlock.text + text,
              }
              return {
                streamingContentBlocks: {
                  ...state.streamingContentBlocks,
                  [sessionId]: newBlocks,
                },
              }
            } else {
              return {
                streamingContentBlocks: {
                  ...state.streamingContentBlocks,
                  [sessionId]: [...blocks, { type: 'text', text }],
                },
              }
            }
          },
          undefined,
          'addTextBlock'
        ),

      addToolBlock: (sessionId, toolCallId) =>
        set(
          state => {
            const blocks = state.streamingContentBlocks[sessionId] ?? []
            const existingIndex = blocks.findIndex(
              block =>
                block.type === 'tool_use' && block.tool_call_id === toolCallId
            )

            // Older stable chronology: once a tool owns a timeline slot, keep it.
            // Later assistant/user text is inserted *between* tools instead of
            // tools jumping past that text on every tool_call_update.
            // Plan tools are the exception — re-append to the end so the plan
            // tool call always trails research with the richest body.
            if (existingIndex !== -1) {
              const tool = (state.activeToolCalls[sessionId] ?? []).find(
                tc => tc.id === toolCallId
              )
              const isPlan = tool ? isPlanToolCall(tool) : false
              if (!isPlan) {
                return state
              }
              // Already last — no-op (also prevents unnecessary subscribers)
              if (existingIndex === blocks.length - 1) {
                return state
              }
              const nextBlocks = [
                ...blocks.filter(
                  block =>
                    !(
                      block.type === 'tool_use' &&
                      block.tool_call_id === toolCallId
                    )
                ),
                { type: 'tool_use' as const, tool_call_id: toolCallId },
              ]
              return {
                streamingContentBlocks: {
                  ...state.streamingContentBlocks,
                  [sessionId]: nextBlocks,
                },
              }
            }

            return {
              streamingContentBlocks: {
                ...state.streamingContentBlocks,
                [sessionId]: [
                  ...blocks,
                  { type: 'tool_use' as const, tool_call_id: toolCallId },
                ],
              },
            }
          },
          undefined,
          'addToolBlock'
        ),

      // User text injected into a running turn (Codex turn/steer)
      addUserInputBlock: (sessionId, text) =>
        set(
          state => ({
            streamingContentBlocks: {
              ...state.streamingContentBlocks,
              [sessionId]: [
                ...(state.streamingContentBlocks[sessionId] ?? []),
                { type: 'user_input', text },
              ],
            },
          }),
          undefined,
          'addUserInputBlock'
        ),

      addThinkingBlock: (sessionId, thinking) =>
        set(
          state => {
            const blocks = state.streamingContentBlocks[sessionId] ?? []
            const lastBlock = blocks[blocks.length - 1]

            // If last block is thinking, append to it; otherwise create new
            if (lastBlock && lastBlock.type === 'thinking') {
              const newBlocks = [...blocks]
              newBlocks[newBlocks.length - 1] = {
                type: 'thinking',
                thinking: lastBlock.thinking + thinking,
              }
              return {
                streamingContentBlocks: {
                  ...state.streamingContentBlocks,
                  [sessionId]: newBlocks,
                },
              }
            } else {
              return {
                streamingContentBlocks: {
                  ...state.streamingContentBlocks,
                  [sessionId]: [...blocks, { type: 'thinking', thinking }],
                },
              }
            }
          },
          undefined,
          'addThinkingBlock'
        ),

      clearStreamingContentBlocks: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.streamingContentBlocks
            return { streamingContentBlocks: rest }
          },
          undefined,
          'clearStreamingContentBlocks'
        ),

      getStreamingContentBlocks: sessionId =>
        get().streamingContentBlocks[sessionId] ?? [],

      setStreamingReplayContentBlocks: (sessionId, blocks) =>
        set(
          state => {
            const normalized = compactReplayBlocks(blocks)
            if (normalized.length === 0) {
              if (!(sessionId in state.streamingReplayContentBlocks)) {
                return state
              }
              const { [sessionId]: _, ...rest } =
                state.streamingReplayContentBlocks
              return { streamingReplayContentBlocks: rest }
            }
            return {
              streamingReplayContentBlocks: {
                ...state.streamingReplayContentBlocks,
                [sessionId]: normalized,
              },
            }
          },
          undefined,
          'setStreamingReplayContentBlocks'
        ),

      consumeStreamingReplayText: (sessionId, text) => {
        if (!text) return text
        let blocks = get().streamingReplayContentBlocks[sessionId]
        let first = blocks?.[0]
        if (!blocks?.length || !first) return text

        // Bootstrap replay is capped and may begin after the snapshot prefix.
        // Find the retained text inside a later snapshot block before deciding
        // that this is genuinely new live output.
        if (first.type !== 'text') {
          const matchingIndex = blocks.findIndex(
            block => block.type === 'text' && block.text.includes(text)
          )
          if (matchingIndex < 0) {
            get().clearStreamingReplayContentBlocks(sessionId)
            return text
          }
          blocks = blocks.slice(matchingIndex)
          first = blocks[0]
        } else if (
          !first.text.startsWith(text) &&
          !text.startsWith(first.text)
        ) {
          const matchingIndex = blocks.findIndex(
            block => block.type === 'text' && block.text.includes(text)
          )
          if (matchingIndex < 0) {
            get().clearStreamingReplayContentBlocks(sessionId)
            return text
          }
          blocks = blocks.slice(matchingIndex)
          first = blocks[0]
        }

        if (!first || first.type !== 'text') return text

        const matchOffset = first.text.indexOf(text)
        if (matchOffset > 0) {
          const remaining = first.text.slice(matchOffset + text.length)
          get().setStreamingReplayContentBlocks(
            sessionId,
            remaining
              ? [{ type: 'text', text: remaining }, ...blocks.slice(1)]
              : blocks.slice(1)
          )
          return ''
        }

        if (first.text.startsWith(text)) {
          const remaining = first.text.slice(text.length)
          const nextBlocks = remaining
            ? [{ type: 'text' as const, text: remaining }, ...blocks.slice(1)]
            : blocks.slice(1)
          get().setStreamingReplayContentBlocks(sessionId, nextBlocks)
          return ''
        }

        if (text.startsWith(first.text)) {
          get().setStreamingReplayContentBlocks(sessionId, blocks.slice(1))
          return text.slice(first.text.length)
        }

        get().clearStreamingReplayContentBlocks(sessionId)
        return text
      },

      consumeStreamingReplayThinking: (sessionId, thinking) => {
        if (!thinking) return thinking
        const blocks = get().streamingReplayContentBlocks[sessionId]
        const first = blocks?.[0]
        if (!blocks?.length || !first) return thinking

        if (first.type !== 'thinking') {
          // Codex persists completed agent/tool items in running snapshots but
          // not its transient reasoning deltas. Those deltas still exist in the
          // WebSocket replay buffer and can arrive before the first persisted
          // text block. Drop them without abandoning the remaining snapshot
          // dedupe, otherwise every following text/tool event renders twice.
          return ''
        }

        if (first.thinking.startsWith(thinking)) {
          const remaining = first.thinking.slice(thinking.length)
          const nextBlocks = remaining
            ? [
                { type: 'thinking' as const, thinking: remaining },
                ...blocks.slice(1),
              ]
            : blocks.slice(1)
          get().setStreamingReplayContentBlocks(sessionId, nextBlocks)
          return ''
        }

        if (thinking.startsWith(first.thinking)) {
          get().setStreamingReplayContentBlocks(sessionId, blocks.slice(1))
          return thinking.slice(first.thinking.length)
        }

        get().clearStreamingReplayContentBlocks(sessionId)
        return thinking
      },

      consumeStreamingReplayToolBlock: (sessionId, toolCallId) => {
        const blocks = get().streamingReplayContentBlocks[sessionId]
        const first = blocks?.[0]
        if (!blocks?.length || !first) return false

        if (first.type === 'tool_use' && first.tool_call_id === toolCallId) {
          get().setStreamingReplayContentBlocks(sessionId, blocks.slice(1))
          return true
        }

        // HTTP bootstrap caps replay events, so the first retained event can
        // start in the middle of the running snapshot. Resynchronize at the
        // matching tool instead of abandoning dedupe and replaying the suffix.
        const matchingIndex = blocks.findIndex(
          block =>
            block.type === 'tool_use' && block.tool_call_id === toolCallId
        )
        if (matchingIndex >= 0) {
          get().setStreamingReplayContentBlocks(
            sessionId,
            blocks.slice(matchingIndex + 1)
          )
          return true
        }

        // Grok (and similar ACP backends) re-emit tool_use/tool_block on every
        // tool_call_update for the same id. After the first emission advances
        // past that tool in the snapshot cursor, a second emission used to
        // clear remaining replay blocks — which then re-applied every later
        // text/tool from the WS buffer and duplicated the in-flight response
        // on web reconnect. If the tool is already in the hydrated timeline,
        // treat the re-emit as a no-op and keep deduping the rest.
        const liveBlocks = get().streamingContentBlocks[sessionId] ?? []
        const alreadyHydrated = liveBlocks.some(
          block =>
            block.type === 'tool_use' && block.tool_call_id === toolCallId
        )
        if (alreadyHydrated) {
          return true
        }

        // The snapshot can hold back subagent calls (`sub_tool_count`). The
        // timeline finds such a call by its parent, so it needs no block, and
        // the replay is still inside the snapshot.
        const toolCalls = get().activeToolCalls[sessionId] ?? []
        const parentId = toolCalls.find(
          tool => tool.id === toolCallId
        )?.parent_tool_use_id
        if (
          parentId &&
          toolCalls.some(tool => tool.id === parentId && tool.sub_tool_count)
        ) {
          return true
        }

        get().clearStreamingReplayContentBlocks(sessionId)
        return false
      },

      consumeStreamingReplayUserInput: (sessionId, text) => {
        const blocks = get().streamingReplayContentBlocks[sessionId]
        if (!blocks?.length) return false

        const matchingIndex = blocks.findIndex(
          block => block.type === 'user_input' && block.text === text
        )
        if (matchingIndex < 0) {
          get().clearStreamingReplayContentBlocks(sessionId)
          return false
        }

        get().setStreamingReplayContentBlocks(
          sessionId,
          blocks.slice(matchingIndex + 1)
        )
        return true
      },

      clearStreamingReplayContentBlocks: sessionId =>
        set(
          state => {
            if (!(sessionId in state.streamingReplayContentBlocks)) return state
            const { [sessionId]: _, ...rest } =
              state.streamingReplayContentBlocks
            return { streamingReplayContentBlocks: rest }
          },
          undefined,
          'clearStreamingReplayContentBlocks'
        ),

      // Thinking content (session-based, for extended thinking)
      appendThinkingContent: (sessionId, content) =>
        set(
          state => ({
            streamingThinkingContent: {
              ...state.streamingThinkingContent,
              [sessionId]:
                (state.streamingThinkingContent[sessionId] ?? '') + content,
            },
          }),
          undefined,
          'appendThinkingContent'
        ),

      clearThinkingContent: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.streamingThinkingContent
            return { streamingThinkingContent: rest }
          },
          undefined,
          'clearThinkingContent'
        ),

      getThinkingContent: sessionId =>
        get().streamingThinkingContent[sessionId] ?? '',

      // Input drafts (session-based)
      setInputDraft: (sessionId, value) =>
        set(
          state =>
            state.inputDrafts[sessionId] === value
              ? state
              : {
                  inputDrafts: { ...state.inputDrafts, [sessionId]: value },
                },
          undefined,
          'setInputDraft'
        ),

      clearInputDraft: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.inputDrafts
            return { inputDrafts: rest }
          },
          undefined,
          'clearInputDraft'
        ),

      // Execution mode (session-based)
      cycleExecutionMode: sessionId => {
        const state = get()
        state.setExecutionMode(
          sessionId,
          state.executionModes[sessionId] === 'plan'
            ? (state.permissionModes[sessionId] ?? 'yolo')
            : 'plan'
        )
      },

      setPermissionMode: (sessionId, mode) =>
        set(state =>
          state.permissionModes[sessionId] === mode
            ? state
            : {
                permissionModes: {
                  ...state.permissionModes,
                  [sessionId]: mode,
                },
              }
        ),

      setExecutionMode: (sessionId, mode) =>
        set(
          state => {
            const modeUnchanged = state.executionModes[sessionId] === mode
            const hasClassicDenials =
              (state.pendingPermissionDenials[sessionId]?.length ?? 0) > 0
            const hasCodexApprovals =
              (state.pendingCodexCommandApprovalRequests[sessionId]?.length ??
                0) > 0 ||
              (state.pendingCodexPermissionRequests[sessionId]?.length ?? 0) >
                0 ||
              (state.pendingCodexUserInputRequests[sessionId]?.length ?? 0) >
                0 ||
              (state.pendingCodexMcpElicitationRequests[sessionId]?.length ??
                0) > 0 ||
              (state.pendingCodexDynamicToolCallRequests[sessionId]?.length ??
                0) > 0
            const hasOpencodePermissions =
              (state.pendingOpencodePermissionRequests[sessionId]?.length ??
                0) > 0
            if (
              modeUnchanged &&
              (mode !== 'yolo' ||
                (!hasClassicDenials &&
                  !hasCodexApprovals &&
                  !hasOpencodePermissions))
            ) {
              return state
            }

            const permissionUpdate =
              mode === 'plan'
                ? state.executionModes[sessionId] &&
                  state.executionModes[sessionId] !== 'plan'
                  ? {
                      permissionModes: {
                        ...state.permissionModes,
                        [sessionId]: state.executionModes[
                          sessionId
                        ] as PermissionMode,
                      },
                    }
                  : {}
                : {
                    permissionModes: {
                      ...state.permissionModes,
                      [sessionId]: mode,
                    },
                  }
            const newState: Partial<ChatUIState> = modeUnchanged
              ? {}
              : {
                  ...permissionUpdate,
                  executionModes: {
                    ...state.executionModes,
                    [sessionId]: mode,
                  },
                }
            // Clear pending denials when switching to yolo mode (no approvals needed)
            if (mode === 'yolo' && hasClassicDenials) {
              const { [sessionId]: _, ...restDenials } =
                state.pendingPermissionDenials
              newState.pendingPermissionDenials = restDenials
              const { [sessionId]: __, ...restContext } =
                state.deniedMessageContext
              newState.deniedMessageContext = restContext
              // A run waits on each live request: a card that is only hidden
              // leaves it waiting.
              for (const denial of state.pendingPermissionDenials[sessionId] ??
                []) {
                if (!isLivePermissionRequest(denial)) continue
                void invoke('respond_claude_permission', {
                  sessionId,
                  rpcId: denial.rpc_id,
                  approved: true,
                  promoteToYolo: true,
                }).catch(err => {
                  console.error(
                    '[chat-store] Failed to approve permission on yolo switch:',
                    err
                  )
                })
              }
            }
            if (mode === 'yolo' && hasCodexApprovals) {
              // Accept the waiting approvals, as yolo would have: a card that
              // is only hidden leaves the run waiting. Questions and tool
              // calls need an answer, so their cards stay.
              const commands =
                state.pendingCodexCommandApprovalRequests[sessionId] ?? []
              const permissions =
                state.pendingCodexPermissionRequests[sessionId] ?? []
              // Empty lists, not removed keys: an empty list means answered,
              // so the status ignores the older cached session.
              newState.pendingCodexCommandApprovalRequests = {
                ...state.pendingCodexCommandApprovalRequests,
                [sessionId]: [],
              }
              newState.pendingCodexPermissionRequests = {
                ...state.pendingCodexPermissionRequests,
                [sessionId]: [],
              }
              const logFailure = (err: unknown) =>
                console.error(
                  '[chat-store] Failed to accept Codex request on yolo switch:',
                  err
                )
              for (const req of commands) {
                void invoke('respond_codex_command_approval', {
                  sessionId,
                  rpcId: req.rpc_id,
                  response: { decision: 'accept', promoteToYolo: true },
                }).catch(logFailure)
              }
              for (const req of permissions) {
                void invoke('respond_codex_permissions_request', {
                  sessionId,
                  rpcId: req.rpc_id,
                  permissions: req.permissions ?? {},
                  scope: 'session',
                }).catch(logFailure)
              }
            }
            if (mode === 'yolo' && hasOpencodePermissions) {
              const pending =
                state.pendingOpencodePermissionRequests[sessionId] ?? []
              newState.pendingOpencodePermissionRequests = {
                ...state.pendingOpencodePermissionRequests,
                [sessionId]: [],
              }
              // Auto-approve in-flight OpenCode permission prompts so switching
              // to YOLO mid-turn unblocks the session (issue #625).
              for (const req of pending) {
                const replyDir = req.working_dir?.trim()
                if (!replyDir) continue
                void invoke('respond_opencode_permission', {
                  sessionId,
                  worktreePath: replyDir,
                  requestId: req.request_id,
                  reply: 'always',
                  opencodeSessionId: req.opencode_session_id,
                  apiVersion: req.api_version ?? 'v1',
                }).catch(err => {
                  console.error(
                    '[chat-store] Failed to auto-approve OpenCode permission on yolo switch:',
                    err
                  )
                })
              }
            }
            return newState
          },
          undefined,
          'setExecutionMode'
        ),

      getExecutionMode: sessionId => get().executionModes[sessionId] ?? 'yolo',

      // Thinking level (session-based)
      setThinkingLevel: (sessionId, level) =>
        set(
          state =>
            state.thinkingLevels[sessionId] === level
              ? state
              : {
                  thinkingLevels: {
                    ...state.thinkingLevels,
                    [sessionId]: level,
                  },
                },
          undefined,
          'setThinkingLevel'
        ),

      getThinkingLevel: sessionId => get().thinkingLevels[sessionId] ?? 'off',

      // Effort level (session-based, for Opus 4.6 adaptive thinking)
      setEffortLevel: (sessionId, level) =>
        set(
          state =>
            state.effortLevels[sessionId] === level
              ? state
              : {
                  effortLevels: {
                    ...state.effortLevels,
                    [sessionId]: level,
                  },
                },
          undefined,
          'setEffortLevel'
        ),

      getEffortLevel: sessionId => get().effortLevels[sessionId] ?? 'high',

      // Selected backend (session-based)
      setSelectedBackend: (sessionId, backend) =>
        set(
          state =>
            state.selectedBackends[sessionId] === backend
              ? state
              : {
                  selectedBackends: {
                    ...state.selectedBackends,
                    [sessionId]: backend,
                  },
                },
          undefined,
          'setSelectedBackend'
        ),

      // Selected model (session-based)
      setSelectedModel: (sessionId, model) =>
        set(
          state =>
            state.selectedModels[sessionId] === model
              ? state
              : {
                  selectedModels: {
                    ...state.selectedModels,
                    [sessionId]: model,
                  },
                },
          undefined,
          'setSelectedModel'
        ),

      // Selected provider (session-based)
      setSelectedProvider: (sessionId: string, provider: string | null) =>
        set(
          state => {
            if (provider === undefined) {
              if (!(sessionId in state.selectedProviders)) return state
              const { [sessionId]: _, ...rest } = state.selectedProviders
              return { selectedProviders: rest }
            }
            if (state.selectedProviders[sessionId] === provider) return state
            return {
              selectedProviders: {
                ...state.selectedProviders,
                [sessionId]: provider,
              },
            }
          },
          undefined,
          'setSelectedProvider'
        ),

      // Copy all per-session settings from one session to another
      copySessionSettings: (fromId, toId) =>
        set(
          state => {
            const updates: Partial<ChatUIState> = {}
            const permission = state.permissionModes[fromId]
            if (permission)
              updates.permissionModes = {
                ...state.permissionModes,
                [toId]: permission,
              }
            const em = state.executionModes[fromId]
            if (em !== undefined) {
              updates.executionModes = { ...state.executionModes, [toId]: em }
            }
            const sm = state.selectedModels[fromId]
            if (sm !== undefined) {
              updates.selectedModels = { ...state.selectedModels, [toId]: sm }
            }
            const tl = state.thinkingLevels[fromId]
            if (tl !== undefined) {
              updates.thinkingLevels = { ...state.thinkingLevels, [toId]: tl }
            }
            const el = state.effortLevels[fromId]
            if (el !== undefined) {
              updates.effortLevels = { ...state.effortLevels, [toId]: el }
            }
            const sb = state.selectedBackends[fromId]
            if (sb !== undefined) {
              updates.selectedBackends = {
                ...state.selectedBackends,
                [toId]: sb,
              }
            }
            const sp = state.selectedProviders[fromId]
            if (sp !== undefined) {
              updates.selectedProviders = {
                ...state.selectedProviders,
                [toId]: sp,
              }
            }
            const ms = state.enabledMcpServers[fromId]
            if (ms !== undefined) {
              updates.enabledMcpServers = {
                ...state.enabledMcpServers,
                [toId]: ms,
              }
            }
            if (Object.keys(updates).length === 0) return state
            return updates
          },
          undefined,
          'copySessionSettings'
        ),

      // MCP servers (session-based)
      setEnabledMcpServers: (sessionId, servers) =>
        set(
          state => {
            const current = state.enabledMcpServers[sessionId]
            if (
              current &&
              current.length === servers.length &&
              current.every((server, index) => server === servers[index])
            ) {
              return state
            }
            return {
              enabledMcpServers: {
                ...state.enabledMcpServers,
                [sessionId]: servers,
              },
            }
          },
          undefined,
          'setEnabledMcpServers'
        ),

      toggleMcpServer: (sessionId, serverName, currentDefaults) =>
        set(
          state => {
            const current =
              state.enabledMcpServers[sessionId] ?? currentDefaults ?? []
            const updated = current.includes(serverName)
              ? current.filter(n => n !== serverName)
              : [...current, serverName]
            return {
              enabledMcpServers: {
                ...state.enabledMcpServers,
                [sessionId]: updated,
              },
            }
          },
          undefined,
          'toggleMcpServer'
        ),

      // Question answering (session-based)
      markQuestionAnswered: (sessionId, toolCallId, answers) =>
        set(
          state => {
            const existingAnswered =
              state.answeredQuestions[sessionId] ?? new Set()
            if (existingAnswered.has(toolCallId)) return state
            const existingSubmitted = state.submittedAnswers[sessionId] ?? {}
            return {
              answeredQuestions: {
                ...state.answeredQuestions,
                [sessionId]: new Set([...existingAnswered, toolCallId]),
              },
              submittedAnswers: {
                ...state.submittedAnswers,
                [sessionId]: {
                  ...existingSubmitted,
                  [toolCallId]: answers,
                },
              },
            }
          },
          undefined,
          'markQuestionAnswered'
        ),

      clearQuestionAnswer: (sessionId, toolCallId) =>
        set(
          state => {
            const existingAnswered = state.answeredQuestions[sessionId]
            const existingSubmitted = state.submittedAnswers[sessionId]
            if (
              !existingAnswered?.has(toolCallId) &&
              !existingSubmitted?.[toolCallId]
            ) {
              return state
            }

            const nextAnswered = new Set(existingAnswered ?? [])
            nextAnswered.delete(toolCallId)
            const { [toolCallId]: _, ...nextSubmitted } =
              existingSubmitted ?? {}

            return {
              answeredQuestions: {
                ...state.answeredQuestions,
                [sessionId]: nextAnswered,
              },
              submittedAnswers: {
                ...state.submittedAnswers,
                [sessionId]: nextSubmitted,
              },
            }
          },
          undefined,
          'clearQuestionAnswer'
        ),

      isQuestionAnswered: (sessionId, toolCallId) => {
        const answered = get().answeredQuestions[sessionId]
        return answered ? answered.has(toolCallId) : false
      },

      getSubmittedAnswers: (sessionId, toolCallId) => {
        return get().submittedAnswers[sessionId]?.[toolCallId]
      },

      // Question skipping (session-based, auto-skips all subsequent questions)
      setQuestionsSkipped: (sessionId, skipped) =>
        set(
          state => {
            if (skipped) {
              return {
                skippedQuestionSessions: {
                  ...state.skippedQuestionSessions,
                  [sessionId]: true,
                },
              }
            } else {
              const { [sessionId]: _, ...rest } = state.skippedQuestionSessions
              return { skippedQuestionSessions: rest }
            }
          },
          undefined,
          'setQuestionsSkipped'
        ),

      areQuestionsSkipped: sessionId =>
        get().skippedQuestionSessions[sessionId] ?? false,

      // Subagents panel expanded state (session-based, collapsed by default)
      setAgentWidgetExpanded: (sessionId, expanded) =>
        set(
          state => {
            if (!!state.expandedAgentWidgetSessions[sessionId] === expanded) {
              return state
            }
            if (expanded) {
              return {
                expandedAgentWidgetSessions: {
                  ...state.expandedAgentWidgetSessions,
                  [sessionId]: true,
                },
              }
            }
            const { [sessionId]: _, ...rest } =
              state.expandedAgentWidgetSessions
            return { expandedAgentWidgetSessions: rest }
          },
          undefined,
          'setAgentWidgetExpanded'
        ),

      // Subagents panel dismissal: hide these agents until a new one appears
      dismissAgentWidget: (sessionId, agentIds) =>
        set(
          state => {
            const existing = state.dismissedAgentWidgetIds[sessionId] ?? []
            // react-doctor-disable-next-line react-doctor/js-set-map-lookups -- per-session subagent list is small
            const added = agentIds.filter(id => !existing.includes(id))
            if (added.length === 0) return state
            return {
              dismissedAgentWidgetIds: {
                ...state.dismissedAgentWidgetIds,
                [sessionId]: [...existing, ...added],
              },
            }
          },
          undefined,
          'dismissAgentWidget'
        ),

      // Queued prompts panel expanded state (session-based, collapsed by default)
      setQueuedPromptsExpanded: (sessionId, expanded) =>
        set(
          state => {
            if (!!state.expandedQueuedPromptsSessions[sessionId] === expanded) {
              return state
            }
            if (expanded) {
              return {
                expandedQueuedPromptsSessions: {
                  ...state.expandedQueuedPromptsSessions,
                  [sessionId]: true,
                },
              }
            }
            const { [sessionId]: _, ...rest } =
              state.expandedQueuedPromptsSessions
            return { expandedQueuedPromptsSessions: rest }
          },
          undefined,
          'setQueuedPromptsExpanded'
        ),

      // Error handling (session-based)
      setError: (sessionId, error) =>
        set(
          state => ({
            errors: { ...state.errors, [sessionId]: error },
          }),
          undefined,
          'setError'
        ),

      setQueueHeld: (sessionId, held) =>
        set(
          state => {
            // queue:released fires on every drain start; skip no-op updates.
            if ((state.queueHeld[sessionId] ?? false) === held) return state
            return { queueHeld: { ...state.queueHeld, [sessionId]: held } }
          },
          undefined,
          'setQueueHeld'
        ),

      setLastSentMessage: (sessionId, message) =>
        set(
          state => ({
            lastSentMessages: {
              ...state.lastSentMessages,
              [sessionId]: message,
            },
          }),
          undefined,
          'setLastSentMessage'
        ),

      clearLastSentMessage: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.lastSentMessages
            return { lastSentMessages: rest }
          },
          undefined,
          'clearLastSentMessage'
        ),

      setLastSentArgs: (sessionId, args) =>
        set(
          state => ({
            lastSentArgs: { ...state.lastSentArgs, [sessionId]: args },
          }),
          undefined,
          'setLastSentArgs'
        ),

      armAutoResume: (sessionId, resumeAtMs) =>
        set(
          state => {
            if (state.autoResume[sessionId] === resumeAtMs) return state
            return {
              autoResume: { ...state.autoResume, [sessionId]: resumeAtMs },
            }
          },
          undefined,
          'armAutoResume'
        ),

      disarmAutoResume: sessionId =>
        set(
          state => {
            if (!(sessionId in state.autoResume)) return state
            const { [sessionId]: _, ...rest } = state.autoResume
            return { autoResume: rest }
          },
          undefined,
          'disarmAutoResume'
        ),

      setLastSentAttachments: (sessionId, attachments) =>
        set(
          state => ({
            lastSentAttachments: {
              ...state.lastSentAttachments,
              [sessionId]: attachments,
            },
          }),
          undefined,
          'setLastSentAttachments'
        ),

      clearLastSentAttachments: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.lastSentAttachments
            return { lastSentAttachments: rest }
          },
          undefined,
          'clearLastSentAttachments'
        ),

      restoreAttachments: sessionId =>
        set(
          state => {
            const saved = state.lastSentAttachments[sessionId]
            if (!saved) return state
            const { [sessionId]: _, ...restAttachments } =
              state.lastSentAttachments
            return {
              pendingImages: {
                ...state.pendingImages,
                [sessionId]: [
                  ...(state.pendingImages[sessionId] ?? []),
                  ...saved.images,
                ],
              },
              pendingFiles: {
                ...state.pendingFiles,
                [sessionId]: [
                  ...(state.pendingFiles[sessionId] ?? []),
                  ...saved.files,
                ],
              },
              pendingTextFiles: {
                ...state.pendingTextFiles,
                [sessionId]: [
                  ...(state.pendingTextFiles[sessionId] ?? []),
                  ...saved.textFiles,
                ],
              },
              pendingSkills: {
                ...state.pendingSkills,
                [sessionId]: [
                  ...(state.pendingSkills[sessionId] ?? []),
                  ...saved.skills,
                ],
              },
              lastSentAttachments: restAttachments,
            }
          },
          undefined,
          'restoreAttachments'
        ),

      // Setup script results (worktree-based)
      addSetupScriptResult: (worktreeId, result) =>
        set(
          state => ({
            setupScriptResults: {
              ...state.setupScriptResults,
              [worktreeId]: result,
            },
          }),
          undefined,
          'addSetupScriptResult'
        ),

      clearSetupScriptResult: worktreeId =>
        set(
          state => {
            const { [worktreeId]: _, ...rest } = state.setupScriptResults
            return { setupScriptResults: rest }
          },
          undefined,
          'clearSetupScriptResult'
        ),

      dismissSetupScript: worktreeId =>
        set(
          state => {
            if (state.dismissedSetupScripts[worktreeId]) return state
            return {
              dismissedSetupScripts: {
                ...state.dismissedSetupScripts,
                [worktreeId]: true,
              },
            }
          },
          undefined,
          'dismissSetupScript'
        ),

      // Pending images (session-based)
      addPendingImage: (sessionId, image) =>
        set(
          state => ({
            pendingImages: {
              ...state.pendingImages,
              [sessionId]: [...(state.pendingImages[sessionId] ?? []), image],
            },
          }),
          undefined,
          'addPendingImage'
        ),

      updatePendingImage: (sessionId, imageId, updates) =>
        set(
          state => ({
            pendingImages: {
              ...state.pendingImages,
              [sessionId]: (state.pendingImages[sessionId] ?? []).map(img =>
                img.id === imageId ? { ...img, ...updates } : img
              ),
            },
          }),
          undefined,
          'updatePendingImage'
        ),

      removePendingImage: (sessionId, imageId) =>
        set(
          state => ({
            pendingImages: {
              ...state.pendingImages,
              [sessionId]: (state.pendingImages[sessionId] ?? []).filter(
                img => img.id !== imageId
              ),
            },
          }),
          undefined,
          'removePendingImage'
        ),

      clearPendingImages: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.pendingImages
            return { pendingImages: rest }
          },
          undefined,
          'clearPendingImages'
        ),

      getPendingImages: sessionId => get().pendingImages[sessionId] ?? [],

      // Pending files (session-based, for @ mentions)
      addPendingFile: (sessionId, file) =>
        set(
          state => {
            const existing = state.pendingFiles[sessionId] ?? []
            // Deduplicate by source scope + relativePath - linked projects can share paths
            const fileSource = file.sourceRootPath ?? file.sourceProjectId ?? ''
            if (
              existing.some(f => {
                const existingSource =
                  f.sourceRootPath ?? f.sourceProjectId ?? ''
                return (
                  existingSource === fileSource &&
                  f.relativePath === file.relativePath
                )
              })
            ) {
              return state
            }
            return {
              pendingFiles: {
                ...state.pendingFiles,
                [sessionId]: [...existing, file],
              },
            }
          },
          undefined,
          'addPendingFile'
        ),

      removePendingFile: (sessionId, fileId) =>
        set(
          state => ({
            pendingFiles: {
              ...state.pendingFiles,
              [sessionId]: (state.pendingFiles[sessionId] ?? []).filter(
                f => f.id !== fileId
              ),
            },
          }),
          undefined,
          'removePendingFile'
        ),

      clearPendingFiles: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.pendingFiles
            return { pendingFiles: rest }
          },
          undefined,
          'clearPendingFiles'
        ),

      getPendingFiles: sessionId => get().pendingFiles[sessionId] ?? [],

      // Pending skills (session-based, for / mentions)
      addPendingSkill: (sessionId, skill) =>
        set(
          state => ({
            pendingSkills: {
              ...state.pendingSkills,
              [sessionId]: [...(state.pendingSkills[sessionId] ?? []), skill],
            },
          }),
          undefined,
          'addPendingSkill'
        ),

      removePendingSkill: (sessionId, skillId) =>
        set(
          state => ({
            pendingSkills: {
              ...state.pendingSkills,
              [sessionId]: (state.pendingSkills[sessionId] ?? []).filter(
                s => s.id !== skillId
              ),
            },
          }),
          undefined,
          'removePendingSkill'
        ),

      clearPendingSkills: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.pendingSkills
            return { pendingSkills: rest }
          },
          undefined,
          'clearPendingSkills'
        ),

      getPendingSkills: sessionId => get().pendingSkills[sessionId] ?? [],

      // Pending text files (session-based)
      addPendingTextFile: (sessionId, textFile) =>
        set(
          state => ({
            pendingTextFiles: {
              ...state.pendingTextFiles,
              [sessionId]: [
                ...(state.pendingTextFiles[sessionId] ?? []),
                textFile,
              ],
            },
          }),
          undefined,
          'addPendingTextFile'
        ),

      updatePendingTextFile: (
        sessionId,
        textFileId,
        content,
        size,
        tableRows
      ) =>
        set(
          state => ({
            pendingTextFiles: {
              ...state.pendingTextFiles,
              [sessionId]: (state.pendingTextFiles[sessionId] ?? []).map(tf =>
                tf.id === textFileId
                  ? { ...tf, content, size, ...(tableRows && { tableRows }) }
                  : tf
              ),
            },
          }),
          undefined,
          'updatePendingTextFile'
        ),

      removePendingTextFile: (sessionId, textFileId) =>
        set(
          state => ({
            pendingTextFiles: {
              ...state.pendingTextFiles,
              [sessionId]: (state.pendingTextFiles[sessionId] ?? []).filter(
                tf => tf.id !== textFileId
              ),
            },
          }),
          undefined,
          'removePendingTextFile'
        ),

      clearPendingTextFiles: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.pendingTextFiles
            return { pendingTextFiles: rest }
          },
          undefined,
          'clearPendingTextFiles'
        ),

      getPendingTextFiles: sessionId => get().pendingTextFiles[sessionId] ?? [],

      // Active todos (session-based)
      setActiveTodos: (sessionId, todos) =>
        set(
          state => ({
            activeTodos: {
              ...state.activeTodos,
              [sessionId]: todos,
            },
          }),
          undefined,
          'setActiveTodos'
        ),

      clearActiveTodos: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.activeTodos
            return { activeTodos: rest }
          },
          undefined,
          'clearActiveTodos'
        ),

      getActiveTodos: sessionId => get().activeTodos[sessionId] ?? [],

      // Fixed findings (session-based)
      markFindingFixed: (sessionId, findingKey) =>
        set(
          state => {
            const existing = state.fixedFindings[sessionId] ?? new Set()
            const updated = new Set(existing)
            updated.add(findingKey)
            return {
              fixedFindings: {
                ...state.fixedFindings,
                [sessionId]: updated,
              },
            }
          },
          undefined,
          'markFindingFixed'
        ),

      isFindingFixed: (sessionId, findingKey) =>
        get().fixedFindings[sessionId]?.has(findingKey) ?? false,

      clearFixedFindings: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.fixedFindings
            return { fixedFindings: rest }
          },
          undefined,
          'clearFixedFindings'
        ),

      // Streaming plan approvals (session-based)
      setStreamingPlanApproved: (sessionId, approved) =>
        set(
          state => ({
            streamingPlanApprovals: {
              ...state.streamingPlanApprovals,
              [sessionId]: approved,
            },
          }),
          undefined,
          'setStreamingPlanApproved'
        ),

      isStreamingPlanApproved: sessionId =>
        get().streamingPlanApprovals[sessionId] ?? false,

      clearStreamingPlanApproval: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.streamingPlanApprovals
            return { streamingPlanApprovals: rest }
          },
          undefined,
          'clearStreamingPlanApproval'
        ),

      // Message queue (session-based)
      enqueueMessage: (sessionId, message) =>
        set(
          state => ({
            messageQueues: {
              ...state.messageQueues,
              [sessionId]: [...(state.messageQueues[sessionId] ?? []), message],
            },
          }),
          undefined,
          'enqueueMessage'
        ),

      dequeueMessage: sessionId => {
        const queue = get().messageQueues[sessionId] ?? []
        if (queue.length === 0) return undefined

        const [first, ...rest] = queue
        set(
          state => ({
            messageQueues: {
              ...state.messageQueues,
              [sessionId]: rest,
            },
          }),
          undefined,
          'dequeueMessage'
        )
        return first
      },

      removeQueuedMessage: (sessionId, messageId) =>
        set(
          state => ({
            messageQueues: {
              ...state.messageQueues,
              [sessionId]: (state.messageQueues[sessionId] ?? []).filter(
                m => m.id !== messageId
              ),
            },
          }),
          undefined,
          'removeQueuedMessage'
        ),

      updateQueuedMessage: (sessionId, messageId, edit) =>
        set(
          state => {
            const queue = state.messageQueues[sessionId] ?? []
            if (!queue.some(m => m.id === messageId)) return state
            return {
              messageQueues: {
                ...state.messageQueues,
                [sessionId]: queue.map(m =>
                  m.id === messageId ? { ...m, ...edit } : m
                ),
              },
            }
          },
          undefined,
          'updateQueuedMessage'
        ),

      startEditingQueuedMessage: (sessionId, message) =>
        set(
          state => ({
            editingQueuedMessageIds: {
              ...state.editingQueuedMessageIds,
              [sessionId]: message.id,
            },
            inputDrafts: { ...state.inputDrafts, [sessionId]: message.message },
            pendingImages: {
              ...state.pendingImages,
              [sessionId]: message.pendingImages,
            },
            pendingFiles: {
              ...state.pendingFiles,
              [sessionId]: message.pendingFiles,
            },
            pendingSkills: {
              ...state.pendingSkills,
              [sessionId]: message.pendingSkills,
            },
            pendingTextFiles: {
              ...state.pendingTextFiles,
              [sessionId]: message.pendingTextFiles,
            },
          }),
          undefined,
          'startEditingQueuedMessage'
        ),

      stopEditingQueuedMessage: sessionId =>
        set(
          state => {
            if (!(sessionId in state.editingQueuedMessageIds)) return state
            const { [sessionId]: _, ...rest } = state.editingQueuedMessageIds
            return { editingQueuedMessageIds: rest }
          },
          undefined,
          'stopEditingQueuedMessage'
        ),

      moveQueuedMessageFront: (sessionId, messageId) =>
        set(
          state => {
            const queue = state.messageQueues[sessionId] ?? []
            const idx = queue.findIndex(m => m.id === messageId)
            if (idx <= 0) return state // Not found or already first — no-op
            const msg = queue[idx]
            if (!msg) return state
            const reordered = [
              msg,
              ...queue.slice(0, idx),
              ...queue.slice(idx + 1),
            ]
            return {
              messageQueues: {
                ...state.messageQueues,
                [sessionId]: reordered,
              },
            }
          },
          undefined,
          'moveQueuedMessageFront'
        ),

      clearQueue: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.messageQueues
            return { messageQueues: rest }
          },
          undefined,
          'clearQueue'
        ),

      getQueueLength: sessionId =>
        (get().messageQueues[sessionId] ?? []).length,

      getQueuedMessages: sessionId => get().messageQueues[sessionId] ?? [],

      forceProcessQueue: sessionId =>
        set(
          state => {
            // Clear stale sending/waiting flags so queue processor picks up the message
            const { [sessionId]: _s, ...restSending } = state.sendingSessionIds
            const { [sessionId]: _w, ...restWaiting } =
              state.waitingForInputSessionIds
            return {
              sendingSessionIds: restSending,
              waitingForInputSessionIds: restWaiting,
            }
          },
          undefined,
          'forceProcessQueue'
        ),

      // Executing mode actions (tracks mode prompt was sent with)
      setExecutingMode: (sessionId, mode) =>
        set(
          state => {
            if (state.executingModes[sessionId] === mode) return state
            return {
              executingModes: {
                ...state.executingModes,
                [sessionId]: mode,
              },
            }
          },
          undefined,
          'setExecutingMode'
        ),

      clearExecutingMode: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.executingModes
            return { executingModes: rest }
          },
          undefined,
          'clearExecutingMode'
        ),

      getExecutingMode: sessionId => get().executingModes[sessionId],

      // Permission approvals (session-scoped)
      addApprovedTool: (sessionId, toolPattern) =>
        set(
          state => ({
            approvedTools: {
              ...state.approvedTools,
              [sessionId]: [
                ...(state.approvedTools[sessionId] ?? []),
                toolPattern,
              ],
            },
          }),
          undefined,
          'addApprovedTool'
        ),

      getApprovedTools: sessionId => get().approvedTools[sessionId] ?? [],

      clearApprovedTools: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.approvedTools
            return { approvedTools: rest }
          },
          undefined,
          'clearApprovedTools'
        ),

      // Pending permission denials
      setPendingDenials: (sessionId, denials) => {
        return set(
          state => {
            const current = state.pendingPermissionDenials[sessionId]
            if (!current && denials.length === 0) return state
            return {
              pendingPermissionDenials: {
                ...state.pendingPermissionDenials,
                [sessionId]: denials,
              },
            }
          },
          undefined,
          'setPendingDenials'
        )
      },

      clearPendingDenials: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.pendingPermissionDenials
            return { pendingPermissionDenials: rest }
          },
          undefined,
          'clearPendingDenials'
        ),

      getPendingDenials: sessionId =>
        get().pendingPermissionDenials[sessionId] ?? [],

      setPendingCodexCommandApprovalRequests: (sessionId, requests) =>
        set(
          state => {
            const current = state.pendingCodexCommandApprovalRequests[sessionId]
            if (!current && requests.length === 0) return state
            return {
              pendingCodexCommandApprovalRequests: {
                ...state.pendingCodexCommandApprovalRequests,
                [sessionId]: requests,
              },
            }
          },
          undefined,
          'setPendingCodexCommandApprovalRequests'
        ),

      clearPendingCodexCommandApprovalRequests: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } =
              state.pendingCodexCommandApprovalRequests
            return { pendingCodexCommandApprovalRequests: rest }
          },
          undefined,
          'clearPendingCodexCommandApprovalRequests'
        ),

      getPendingCodexCommandApprovalRequests: sessionId =>
        get().pendingCodexCommandApprovalRequests[sessionId] ?? [],

      setPendingCodexPermissionRequests: (sessionId, requests) =>
        set(
          state => {
            const current = state.pendingCodexPermissionRequests[sessionId]
            if (!current && requests.length === 0) return state
            return {
              pendingCodexPermissionRequests: {
                ...state.pendingCodexPermissionRequests,
                [sessionId]: requests,
              },
            }
          },
          undefined,
          'setPendingCodexPermissionRequests'
        ),

      clearPendingCodexPermissionRequests: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } =
              state.pendingCodexPermissionRequests
            return { pendingCodexPermissionRequests: rest }
          },
          undefined,
          'clearPendingCodexPermissionRequests'
        ),

      getPendingCodexPermissionRequests: sessionId =>
        get().pendingCodexPermissionRequests[sessionId] ?? [],

      setPendingOpencodePermissionRequests: (sessionId, requests) =>
        set(
          state => {
            const current = state.pendingOpencodePermissionRequests[sessionId]
            if (!current && requests.length === 0) return state
            return {
              pendingOpencodePermissionRequests: {
                ...state.pendingOpencodePermissionRequests,
                [sessionId]: requests,
              },
            }
          },
          undefined,
          'setPendingOpencodePermissionRequests'
        ),

      clearPendingOpencodePermissionRequests: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } =
              state.pendingOpencodePermissionRequests
            return { pendingOpencodePermissionRequests: rest }
          },
          undefined,
          'clearPendingOpencodePermissionRequests'
        ),

      getPendingOpencodePermissionRequests: sessionId =>
        get().pendingOpencodePermissionRequests[sessionId] ?? [],

      setPendingCodexUserInputRequests: (sessionId, requests) =>
        set(
          state => {
            const current = state.pendingCodexUserInputRequests[sessionId]
            if (!current && requests.length === 0) return state
            if (current === requests) return state
            return {
              pendingCodexUserInputRequests: {
                ...state.pendingCodexUserInputRequests,
                [sessionId]: requests,
              },
            }
          },
          undefined,
          'setPendingCodexUserInputRequests'
        ),

      clearPendingCodexUserInputRequests: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } =
              state.pendingCodexUserInputRequests
            return { pendingCodexUserInputRequests: rest }
          },
          undefined,
          'clearPendingCodexUserInputRequests'
        ),

      getPendingCodexUserInputRequests: sessionId =>
        get().pendingCodexUserInputRequests[sessionId] ?? [],

      setPendingCodexMcpElicitationRequests: (sessionId, requests) =>
        set(
          state => {
            const current = state.pendingCodexMcpElicitationRequests[sessionId]
            if (!current && requests.length === 0) return state
            return {
              pendingCodexMcpElicitationRequests: {
                ...state.pendingCodexMcpElicitationRequests,
                [sessionId]: requests,
              },
            }
          },
          undefined,
          'setPendingCodexMcpElicitationRequests'
        ),

      clearPendingCodexMcpElicitationRequests: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } =
              state.pendingCodexMcpElicitationRequests
            return { pendingCodexMcpElicitationRequests: rest }
          },
          undefined,
          'clearPendingCodexMcpElicitationRequests'
        ),

      getPendingCodexMcpElicitationRequests: sessionId =>
        get().pendingCodexMcpElicitationRequests[sessionId] ?? [],

      setPendingCodexDynamicToolCallRequests: (sessionId, requests) =>
        set(
          state => {
            const current = state.pendingCodexDynamicToolCallRequests[sessionId]
            if (!current && requests.length === 0) return state
            return {
              pendingCodexDynamicToolCallRequests: {
                ...state.pendingCodexDynamicToolCallRequests,
                [sessionId]: requests,
              },
            }
          },
          undefined,
          'setPendingCodexDynamicToolCallRequests'
        ),

      clearPendingCodexDynamicToolCallRequests: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } =
              state.pendingCodexDynamicToolCallRequests
            return { pendingCodexDynamicToolCallRequests: rest }
          },
          undefined,
          'clearPendingCodexDynamicToolCallRequests'
        ),

      getPendingCodexDynamicToolCallRequests: sessionId =>
        get().pendingCodexDynamicToolCallRequests[sessionId] ?? [],

      // Denied message context (for re-send)
      setDeniedMessageContext: (sessionId, context) =>
        set(
          state => ({
            deniedMessageContext: {
              ...state.deniedMessageContext,
              [sessionId]: context,
            },
          }),
          undefined,
          'setDeniedMessageContext'
        ),

      clearDeniedMessageContext: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.deniedMessageContext
            return { deniedMessageContext: rest }
          },
          undefined,
          'clearDeniedMessageContext'
        ),

      getDeniedMessageContext: sessionId =>
        get().deniedMessageContext[sessionId],

      acceptRunStateVersion: (sessionId, version) => {
        if (version == null) return true
        const known = get().runStateVersions[sessionId]
        if (known != null && version < known) {
          console.warn(
            `[Store] stale run state ignored session=${sessionId} version=${version} known=${known}`
          )
          return false
        }
        // A versioned event is the backend's acknowledgement of this session's
        // run, so a later snapshot may end it.
        if (known !== version || get().localSendIds[sessionId]) {
          set(
            state => {
              const { [sessionId]: _ls, ...localSendIds } = state.localSendIds
              return {
                runStateVersions: {
                  ...state.runStateVersions,
                  [sessionId]: version,
                },
                localSendIds,
              }
            },
            undefined,
            'acceptRunStateVersion'
          )
        }
        return true
      },

      applyRunStateSnapshot: (states, { ownsSession, requestedAt }) => {
        const before = get()
        const wasSending = Object.keys(before.sendingSessionIds).filter(
          sessionId => hasActiveStreamingState(before, sessionId)
        )
        set(
          state => {
            let next: RunStateSlice = state
            const listed = new Set(states.map(runState => runState.sessionId))
            if (ownsSession) {
              for (const sessionId of Object.keys(next.sendingSessionIds)) {
                if (listed.has(sessionId) || !ownsSession(sessionId)) continue
                if (!snapshotMayEndRun(next, sessionId, requestedAt)) continue
                next = withRunEnded(next, sessionId)
                next = withMonitorWait(next, sessionId, undefined)
              }
            }
            for (const runState of states) {
              next = withRunState(next, runState, requestedAt)
            }
            return next === state ? state : next
          },
          undefined,
          'applyRunStateSnapshot'
        )
        const after = get().sendingSessionIds
        return wasSending.filter(sessionId => !after[sessionId])
      },

      // Batch state transitions — single set() to avoid render cascades
      // Used by useStreamingEvents to atomically transition session state
      completeSession: sessionId =>
        set(
          state => {
            // Protection window: if this session just started sending (within 500ms)
            // and the NEW run has not emitted any streaming state yet, this is
            // likely a stale completion from a previous cancelled run. Skip it.
            const sendStarted = state.sendStartedAt[sessionId] ?? 0
            const elapsed = Date.now() - sendStarted
            const hasStreamingState = hasActiveStreamingState(state, sessionId)
            if (sendStarted > 0 && elapsed < 500 && !hasStreamingState) {
              console.warn(
                `[Store] completeSession BLOCKED for session=${sessionId} — send started ${elapsed}ms ago with no current streaming state (stale event from previous run)`
              )
              return state
            }
            console.log(`[Store] completeSession id=${sessionId}`, {
              wasSending: !!state.sendingSessionIds[sessionId],
              elapsed: sendStarted > 0 ? elapsed : 'n/a',
              hasStreamingState,
            })
            const { [sessionId]: _sc, ...streamingContents } =
              state.streamingContents
            const { [sessionId]: _sb, ...streamingContentBlocks } =
              state.streamingContentBlocks
            const { [sessionId]: _srb, ...streamingReplayContentBlocks } =
              state.streamingReplayContentBlocks
            const { [sessionId]: _tc, ...activeToolCalls } =
              state.activeToolCalls
            const { [sessionId]: _ss, ...sendingSessionIds } =
              state.sendingSessionIds
            const { [sessionId]: _wi, ...waitingForInputSessionIds } =
              state.waitingForInputSessionIds
            const { [sessionId]: _reviewing, ...reviewingSessions } =
              state.reviewingSessions
            let nextStatusOverrides = { ...state.sessionStatusOverrides }
            if (nextStatusOverrides[sessionId] === 'review') {
              const { [sessionId]: _status, ...restStatusOverrides } =
                nextStatusOverrides
              nextStatusOverrides = restStatusOverrides
            }
            const { [sessionId]: _sp, ...streamingPlanApprovals } =
              state.streamingPlanApprovals
            const { [sessionId]: _em, ...executingModes } = state.executingModes
            const { [sessionId]: _sa, ...sendStartedAtRest } =
              state.sendStartedAt
            const { [sessionId]: _ls, ...localSendIds } = state.localSendIds
            return {
              localSendIds,
              streamingContents,
              streamingContentBlocks,
              streamingReplayContentBlocks,
              activeToolCalls,
              sendingSessionIds,
              waitingForInputSessionIds,
              streamingPlanApprovals,
              executingModes,
              sendStartedAt: sendStartedAtRest,
              completedDurations:
                sendStarted > 0
                  ? { ...state.completedDurations, [sessionId]: elapsed }
                  : state.completedDurations,
              reviewingSessions,
              sessionStatusOverrides: nextStatusOverrides,
            }
          },
          undefined,
          'completeSession'
        ),

      cancelSession: sessionId =>
        set(
          state => {
            const sendStarted = state.sendStartedAt[sessionId] ?? 0
            const elapsed = Date.now() - sendStarted
            const { [sessionId]: _sc, ...streamingContents } =
              state.streamingContents
            const { [sessionId]: _sb, ...streamingContentBlocks } =
              state.streamingContentBlocks
            const { [sessionId]: _srb, ...streamingReplayContentBlocks } =
              state.streamingReplayContentBlocks
            const { [sessionId]: _tc, ...activeToolCalls } =
              state.activeToolCalls
            const { [sessionId]: _ss, ...sendingSessionIds } =
              state.sendingSessionIds
            const { [sessionId]: _wi, ...waitingForInputSessionIds } =
              state.waitingForInputSessionIds
            const { [sessionId]: _sp, ...streamingPlanApprovals } =
              state.streamingPlanApprovals
            const { [sessionId]: _em, ...executingModes } = state.executingModes
            const { [sessionId]: _pd, ...pendingPermissionDenials } =
              state.pendingPermissionDenials
            const {
              [sessionId]: _ccar,
              ...pendingCodexCommandApprovalRequests
            } = state.pendingCodexCommandApprovalRequests
            const { [sessionId]: _cpr, ...pendingCodexPermissionRequests } =
              state.pendingCodexPermissionRequests
            const { [sessionId]: _opr, ...pendingOpencodePermissionRequests } =
              state.pendingOpencodePermissionRequests
            const { [sessionId]: _cui, ...pendingCodexUserInputRequests } =
              state.pendingCodexUserInputRequests
            const {
              [sessionId]: _cmcp,
              ...pendingCodexMcpElicitationRequests
            } = state.pendingCodexMcpElicitationRequests
            const {
              [sessionId]: _cdtc,
              ...pendingCodexDynamicToolCallRequests
            } = state.pendingCodexDynamicToolCallRequests
            const { [sessionId]: _dc, ...deniedMessageContext } =
              state.deniedMessageContext
            const { [sessionId]: _sa, ...sendStartedAtRest } =
              state.sendStartedAt
            const { [sessionId]: _ls, ...localSendIds } = state.localSendIds
            return {
              localSendIds,
              streamingContents,
              streamingContentBlocks,
              streamingReplayContentBlocks,
              activeToolCalls,
              sendingSessionIds,
              waitingForInputSessionIds,
              streamingPlanApprovals,
              executingModes,
              pendingPermissionDenials,
              pendingCodexCommandApprovalRequests,
              pendingCodexPermissionRequests,
              pendingOpencodePermissionRequests,
              pendingCodexUserInputRequests,
              pendingCodexMcpElicitationRequests,
              pendingCodexDynamicToolCallRequests,
              deniedMessageContext,
              sendStartedAt: sendStartedAtRest,
              completedDurations:
                sendStarted > 0
                  ? { ...state.completedDurations, [sessionId]: elapsed }
                  : state.completedDurations,
              reviewingSessions: {
                ...state.reviewingSessions,
                [sessionId]: true,
              },
              sessionStatusOverrides: {
                ...state.sessionStatusOverrides,
                [sessionId]: 'review',
              },
            }
          },
          undefined,
          'cancelSession'
        ),

      pauseSession: sessionId =>
        set(
          state => {
            // Same stale-event protection as completeSession: only block if the
            // new run has not emitted any streaming state yet.
            const sendStarted = state.sendStartedAt[sessionId] ?? 0
            const elapsed = Date.now() - sendStarted
            const hasStreamingState = hasActiveStreamingState(state, sessionId)
            if (sendStarted > 0 && elapsed < 500 && !hasStreamingState) {
              console.warn(
                `[Store] pauseSession BLOCKED for session=${sessionId} — send started ${elapsed}ms ago with no current streaming state`
              )
              return state
            }
            const { [sessionId]: _sc, ...streamingContents } =
              state.streamingContents
            const { [sessionId]: _srb, ...streamingReplayContentBlocks } =
              state.streamingReplayContentBlocks
            const { [sessionId]: _ss, ...sendingSessionIds } =
              state.sendingSessionIds
            const { [sessionId]: _em, ...executingModes } = state.executingModes
            const { [sessionId]: _sa, ...sendStartedAtRest } =
              state.sendStartedAt
            const { [sessionId]: _ls, ...localSendIds } = state.localSendIds
            return {
              localSendIds,
              streamingContents,
              streamingReplayContentBlocks,
              sendingSessionIds,
              executingModes,
              sendStartedAt: sendStartedAtRest,
              waitingForInputSessionIds: {
                ...state.waitingForInputSessionIds,
                [sessionId]: true,
              },
            }
          },
          undefined,
          'pauseSession'
        ),

      failSession: sessionId =>
        set(
          state => {
            const sendStarted = state.sendStartedAt[sessionId] ?? 0
            const elapsed = Date.now() - sendStarted
            if (sendStarted > 0 && elapsed < 500) {
              console.warn(
                `[Store] failSession BLOCKED for session=${sessionId} — send started ${elapsed}ms ago (stale event from previous run)`
              )
              return state
            }
            const { [sessionId]: _sc, ...streamingContents } =
              state.streamingContents
            const { [sessionId]: _sb, ...streamingContentBlocks } =
              state.streamingContentBlocks
            const { [sessionId]: _srb, ...streamingReplayContentBlocks } =
              state.streamingReplayContentBlocks
            const { [sessionId]: _tc, ...activeToolCalls } =
              state.activeToolCalls
            const { [sessionId]: _ss, ...sendingSessionIds } =
              state.sendingSessionIds
            const { [sessionId]: _wi, ...waitingForInputSessionIds } =
              state.waitingForInputSessionIds
            const { [sessionId]: _sa, ...sendStartedAtRest } =
              state.sendStartedAt
            const { [sessionId]: _ls, ...localSendIds } = state.localSendIds
            const { [sessionId]: _co, ...compactingSessions } =
              state.compactingSessions
            return {
              localSendIds,
              compactingSessions,
              streamingContents,
              streamingContentBlocks,
              streamingReplayContentBlocks,
              activeToolCalls,
              sendingSessionIds,
              waitingForInputSessionIds,
              sendStartedAt: sendStartedAtRest,
              completedDurations:
                sendStarted > 0
                  ? { ...state.completedDurations, [sessionId]: elapsed }
                  : state.completedDurations,
              reviewingSessions: {
                ...state.reviewingSessions,
                [sessionId]: true,
              },
              sessionStatusOverrides: {
                ...state.sessionStatusOverrides,
                [sessionId]: 'review',
              },
            }
          },
          undefined,
          'failSession'
        ),

      // Unified session state cleanup (for close)
      clearSessionState: (sessionId, options) =>
        set(
          state => {
            const sessionIds = new Set([sessionId])
            const updates = clearSessionScopedState(state, sessionIds)

            if (options?.removeReferences) {
              const activeSessionIds = omitRecordEntries(
                state.activeSessionIds,
                (_, activeSessionId) => activeSessionId === sessionId
              )
              const sessionWorktreeMap = omitRecordKeys(
                state.sessionWorktreeMap,
                sessionIds
              )
              const lastOpenedPerProject = omitRecordEntries(
                state.lastOpenedPerProject,
                (_, value) =>
                  (value as { sessionId: string }).sessionId === sessionId
              )

              if (activeSessionIds !== state.activeSessionIds) {
                updates.activeSessionIds = activeSessionIds
              }
              if (sessionWorktreeMap !== state.sessionWorktreeMap) {
                updates.sessionWorktreeMap = sessionWorktreeMap
              }
              if (lastOpenedPerProject !== state.lastOpenedPerProject) {
                updates.lastOpenedPerProject = lastOpenedPerProject
              }
            }

            return Object.keys(updates).length > 0 ? updates : state
          },
          undefined,
          'clearSessionState'
        ),

      clearWorktreeState: worktreeId => {
        const sessionIds = collectSessionIdsForWorktree(get(), worktreeId)

        set(
          state => {
            const currentSessionIds = collectSessionIdsForWorktree(
              state,
              worktreeId
            )
            const updates = clearSessionScopedState(state, currentSessionIds)
            const allSessionIds = new Set([...sessionIds, ...currentSessionIds])
            const activeSessionIds = omitRecordEntries(
              state.activeSessionIds,
              (mappedWorktreeId, sessionId) =>
                mappedWorktreeId === worktreeId ||
                allSessionIds.has(sessionId as string)
            )
            const sessionWorktreeMap = omitRecordEntries(
              state.sessionWorktreeMap,
              (sessionId, mappedWorktreeId) =>
                mappedWorktreeId === worktreeId || allSessionIds.has(sessionId)
            )
            const lastOpenedPerProject = omitRecordEntries(
              state.lastOpenedPerProject,
              (_, value) =>
                (value as { worktreeId: string; sessionId: string })
                  .worktreeId === worktreeId ||
                allSessionIds.has(
                  (value as { worktreeId: string; sessionId: string }).sessionId
                )
            )
            const worktreePaths = omitRecordKeys(
              state.worktreePaths,
              new Set([worktreeId])
            )
            const setupScriptResults = omitRecordKeys(
              state.setupScriptResults,
              new Set([worktreeId])
            )
            const worktreeLoadingOperations = omitRecordKeys(
              state.worktreeLoadingOperations,
              new Set([worktreeId])
            )

            if (activeSessionIds !== state.activeSessionIds) {
              updates.activeSessionIds = activeSessionIds
            }
            if (sessionWorktreeMap !== state.sessionWorktreeMap) {
              updates.sessionWorktreeMap = sessionWorktreeMap
            }
            if (lastOpenedPerProject !== state.lastOpenedPerProject) {
              updates.lastOpenedPerProject = lastOpenedPerProject
            }
            if (worktreePaths !== state.worktreePaths) {
              updates.worktreePaths = worktreePaths
            }
            if (setupScriptResults !== state.setupScriptResults) {
              updates.setupScriptResults = setupScriptResults
            }
            if (worktreeLoadingOperations !== state.worktreeLoadingOperations) {
              updates.worktreeLoadingOperations = worktreeLoadingOperations
            }
            if (state.activeWorktreeId === worktreeId) {
              updates.activeWorktreeId = null
              updates.activeWorktreePath = null
            }
            if (state.lastActiveWorktreeId === worktreeId) {
              updates.lastActiveWorktreeId = null
            }

            return Object.keys(updates).length > 0 ? updates : state
          },
          undefined,
          'clearWorktreeState'
        )

        return [...sessionIds]
      },

      // Compaction tracking
      setCompacting: (sessionId, compacting) =>
        set(
          state => {
            if (!!state.compactingSessions[sessionId] === compacting) {
              return state
            }
            const { [sessionId]: _, ...rest } = state.compactingSessions
            return {
              compactingSessions: compacting
                ? { ...rest, [sessionId]: true }
                : rest,
            }
          },
          undefined,
          'setCompacting'
        ),

      setMonitorWait: (sessionId, description) =>
        set(
          state => withMonitorWait(state, sessionId, description),
          undefined,
          'setMonitorWait'
        ),

      setLastCompaction: (sessionId, trigger) =>
        set(
          state => ({
            lastCompaction: {
              ...state.lastCompaction,
              [sessionId]: {
                timestamp: Date.now(),
                trigger,
              },
            },
          }),
          undefined,
          'setLastCompaction'
        ),

      getLastCompaction: sessionId => get().lastCompaction[sessionId],

      clearLastCompaction: sessionId =>
        set(
          state => {
            const { [sessionId]: _, ...rest } = state.lastCompaction
            return { lastCompaction: rest }
          },
          undefined,
          'clearLastCompaction'
        ),

      // Worktree loading operations (commit, pr, review, merge, pull)
      setWorktreeLoading: (worktreeId, operation) =>
        set(
          state => ({
            worktreeLoadingOperations: {
              ...state.worktreeLoadingOperations,
              [worktreeId]: operation,
            },
          }),
          undefined,
          'setWorktreeLoading'
        ),

      clearWorktreeLoading: worktreeId =>
        set(
          state => {
            const { [worktreeId]: _, ...rest } = state.worktreeLoadingOperations
            return { worktreeLoadingOperations: rest }
          },
          undefined,
          'clearWorktreeLoading'
        ),

      getWorktreeLoadingOperation: worktreeId =>
        get().worktreeLoadingOperations[worktreeId] ?? null,

      // Pending magic command (set when navigating from canvas, consumed by ChatWindow on mount)
      setPendingMagicCommand: cmd =>
        set({ pendingMagicCommand: cmd }, undefined, 'setPendingMagicCommand'),

      // Legacy actions (deprecated - for backward compatibility)
      addSendingWorktree: worktreeId => {
        // Legacy: use worktreeId as sessionId for backward compatibility
        get().addSendingSession(worktreeId)
      },

      removeSendingWorktree: worktreeId => {
        // Legacy: use worktreeId as sessionId for backward compatibility
        get().removeSendingSession(worktreeId)
      },
    }),
    {
      name: 'chat-store',
    }
  )
)
