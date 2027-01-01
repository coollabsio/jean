import type { StoredReviewResults } from '@/types/projects'

/**
 * Role of a chat message sender
 */
export type MessageRole = 'user' | 'assistant'

/**
 * Thinking level for Claude responses
 * Controls --settings alwaysThinkingEnabled and MAX_THINKING_TOKENS env var
 * - off: Thinking disabled
 * - adaptive: Omit thinking settings so the model chooses depth
 * - think: 4K tokens budget
 * - megathink: 10K tokens budget
 * - ultrathink: 32K tokens budget (default)
 */
export type ThinkingLevel =
  | 'off'
  | 'adaptive'
  | 'think'
  | 'megathink'
  | 'ultrathink'
  | (string & {})

/**
 * Effort level for Opus adaptive thinking
 * Controls --settings {"effort": "<level>"} via CLI
 * Replaces ThinkingLevel when model is Opus (latest) on CLI >= 2.1.32
 * - adaptive: Omit effort so the model chooses depth (token-efficient for simple prompts)
 * - low: Minimal thinking, skips for simple tasks
 * - medium: Moderate thinking, may skip for very simple queries
 * - high: Deep reasoning (default), almost always thinks
 * - xhigh: Extra high effort (Opus 4.8 recommended default for coding/agentic)
 * - max: No constraints on thinking depth
 * - ultra: Codex native maximum reasoning with automatic task delegation
 * - ultracode: Claude Code ultracode mode (xhigh + Dynamic Workflows)
 */
export type EffortLevel =
  | 'off'
  | 'adaptive'
  | 'minimal'
  | 'low'
  | 'medium'
  | 'high'
  | 'xhigh'
  | 'max'
  | 'ultra'
  | 'persistent'
  | 'ultracode'
  | (string & {})

/**
 * Backend for a chat session (Claude CLI, Codex CLI, OpenCode, Cursor, PI, or Command Code)
 */
export type Backend =
  | 'claude'
  | 'codex'
  | 'opencode'
  | 'cursor'
  | 'pi'
  | 'commandcode'
  | 'grok'
  | 'kimi'
  | 'devin'
  | 'antigravity'
  | 'muse'
  | 'kiro'
  | 'copilot'

/** Wire-compatible execution policies. Plan remains a read-only workflow. */
export type ExecutionMode = 'plan' | 'build' | 'yolo' | 'supervised' | 'auto'
export type PermissionMode = Exclude<ExecutionMode, 'plan'>

/**
 * Full argument bundle passed to the `send_chat_message` mutation. Captured per
 * session so a background re-send (e.g. auto-continue after a usage limit
 * resets) can replay the exact send without the active-session UI.
 */
export interface SendMessageArgs {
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
}

export function getSupportedPermissionModes(
  backend: Backend | undefined
): PermissionMode[] {
  if (backend === 'codex' || backend === 'kimi' || backend === 'grok')
    return ['supervised', 'build', 'auto', 'yolo']
  if (backend === 'claude' || backend === undefined)
    return ['supervised', 'build', 'auto', 'yolo']
  if (backend === 'opencode') return ['supervised', 'build', 'yolo']
  return ['yolo']
}

export function getSupportedExecutionModes(
  backend: Backend | undefined
): ExecutionMode[] {
  // Build is the sandboxed implement mode; Cursor maps it to `--sandbox enabled`.
  return [
    ...new Set<ExecutionMode>([
      'plan',
      'build',
      ...getSupportedPermissionModes(backend),
    ]),
  ]
}

export function isExecutionModeSupported(
  backend: Backend | undefined,
  mode: ExecutionMode
): boolean {
  return getSupportedExecutionModes(backend).includes(mode)
}

export function normalizeExecutionModeForBackend(
  backend: Backend | undefined,
  mode: ExecutionMode
): ExecutionMode {
  if (isExecutionModeSupported(backend, mode)) return mode
  // Never turn an unsupported restricted policy into unrestricted execution.
  return 'plan'
}

export function permissionModeForExecution(
  mode: ExecutionMode
): PermissionMode {
  return mode === 'plan' ? 'yolo' : mode
}

/**
 * A live event attached to a long-running tool call (Monitor notifications, etc.).
 * Events accumulate as the tool runs; the final tool_result still populates `output`.
 */
export interface ToolLiveEvent {
  /** Event classification emitted by the backend. */
  kind: 'monitor_event' | 'monitor_status' | 'monitor_done'
  /** Raw JSON payload — shape depends on `kind`. */
  payload: unknown
  /** Unix ms timestamp when the event was received. */
  ts_ms: number
}

/**
 * A tool call made by Claude during a response
 */
export interface ToolCall {
  /** Tool call ID from Claude */
  id: string
  /** Name of the tool (e.g., "Read", "Edit", "Bash") */
  name: string
  /** Input parameters as JSON value */
  input: unknown
  /** Output/result from tool execution (from tool_result messages) */
  output?: string
  /** Set when `output` is a preview: the length of the full output, which
   *  `get_tool_call_output` loads. */
  full_output_length?: number
  /** True when the tool result was an error (failed/denied). Only set on error. */
  is_error?: boolean
  /** Parent tool use ID for sub-agent tool calls (for parallel task attribution) */
  parent_tool_use_id?: string
  /** Live events streamed during long-running tools (e.g. Monitor). */
  events?: ToolLiveEvent[]
  /** Current lifecycle status for long-running tools. */
  status?: 'armed' | 'running' | 'done' | 'timeout' | 'error'
  /** Token/tool/time totals of a Claude Task/Agent subagent run */
  subagent_usage?: SubagentUsage
  /** Set on a Task/Agent call when the history load held back calls of its
   *  subagent: the number of calls it made. `get_subagent_tool_calls` loads
   *  them. */
  sub_tool_count?: number
}

/** Claude subagent totals (from task_progress events and the final result) */
export interface SubagentUsage {
  /** Context tokens of the subagent's latest API call */
  total_tokens: number
  tool_uses: number
  duration_ms: number
  /** Model the subagent runs on (e.g. `claude-opus-5-5`) */
  model?: string
}

export interface PlanStep {
  step: string
  status: 'pending' | 'in_progress' | 'completed'
}

export interface PlanToolInput {
  plan?: string
  plan_preview?: string
  explanation?: string
  steps?: PlanStep[]
  source?:
    | 'claude'
    | 'codex'
    | 'grok'
    | 'kimi'
    | 'antigravity'
    | 'muse'
    | 'devin'
}

/**
 * A content block in a message - text, tool use, or thinking
 * Used to preserve the order of content in Claude's response
 * Note: Uses snake_case to match Rust serde serialization (rename_all = "snake_case")
 */
export type ContentBlock =
  | { type: 'text'; text: string }
  | { type: 'tool_use'; tool_call_id: string }
  | { type: 'thinking'; thinking: string }
  | { type: 'user_input'; text: string }

/**
 * A single chat message
 */
export interface ChatMessage {
  id: string
  /** Session ID this message belongs to (was worktree_id in v1) */
  session_id: string
  role: MessageRole
  content: string
  timestamp: number
  /** Tool calls made during this message (only for assistant messages) */
  tool_calls: ToolCall[]
  /** Ordered content blocks preserving tool position in response (optional for backward compat) */
  content_blocks?: ContentBlock[]
  /** True if the message was cancelled mid-stream */
  cancelled?: boolean
  /** True if the plan in this message was approved by the user */
  plan_approved?: boolean
  /** Model used when this message was sent (user messages only) */
  model?: string
  /** Backend used when this message was sent (user messages only) */
  backend?: Backend
  /** Execution mode when this message was sent (user messages only) */
  execution_mode?: ExecutionMode
  /** Thinking level when this message was sent (user messages only) */
  thinking_level?: ThinkingLevel
  /** Effort level when this message was sent (user messages only, Opus 4.6) */
  effort_level?: EffortLevel
  /** Provider/custom profile used when this message was sent (user messages only) */
  custom_profile_name?: string
  /** True if this message was recovered from a crash */
  recovered?: boolean
  /** Token usage for this message (assistant messages only) */
  usage?: UsageData
}

// ============================================================================
// Session Types (for multiple tabs per worktree)
// ============================================================================

/**
 * Context for a denied message that can be re-sent after permission approval
 */
export interface DeniedMessageContext {
  /** Original message content */
  message: string
  /** Model that was selected */
  model: string
  /** Thinking level that was selected */
  thinking_level: string
}

/**
 * A chat table pinned for quick access. `key` is the checklist table key
 * ("{messageId}:{markdownOffset}"); `markdown` is the table source;
 * `title` is the heading above the table in the message, when there is one.
 */
export interface PinnedTable {
  key: string
  markdown: string
  title?: string
}

/**
 * A chat session within a worktree (supports multiple sessions per worktree)
 */
export interface Session {
  /** Unique session identifier (UUID v4) */
  id: string
  /** Client-only owner for a resource loaded from a remote Jean server. */
  serverId?: string
  /** Original server-local id when `id` is a composite client key. */
  resourceId?: string
  /** Display name ("Session 1", or user-customized name) */
  name: string
  /** Order index for tab ordering (0-indexed) */
  order: number
  /** Unix timestamp when session was created */
  created_at: number
  /** Unix timestamp of last activity (latest run end/start, or created_at) */
  updated_at: number
  /** Unix timestamp of the last actual chat message in this session, when available */
  last_message_at?: number
  /** Chat messages for this session */
  messages: ChatMessage[]
  /** Message count (populated separately for efficiency when full messages not needed) */
  message_count?: number
  /** Session-wide token totals across runs that reported usage (derived). */
  total_usage?: UsageData | null
  /** Usage of the most recent run that reported tokens (derived). */
  latest_usage?: UsageData | null
  /** Backend used for this session. */
  backend?: Backend
  /** Claude CLI session ID for resuming conversations */
  claude_session_id?: string
  /** Codex CLI thread ID for resuming conversations */
  codex_thread_id?: string
  /** Codex /goal long-horizon objective (codex backend only) */
  codex_goal?: string
  /** OpenCode session ID for resuming conversations */
  opencode_session_id?: string
  /** Cursor chat ID for resuming conversations */
  cursor_chat_id?: string
  /** PI session ID for resuming conversations */
  pi_session_id?: string
  /** Command Code uses standalone headless invocations; stores no native resume id */
  commandcode_session_id?: string
  /** Grok headless session ID for resuming conversations */
  grok_session_id?: string
  /** Kimi Code ACP session ID for resuming conversations */
  kimi_session_id?: string
  /** Devin session ID for resuming conversations */
  devin_session_id?: string
  devin_location?: 'local' | 'cloud'
  devin_config_options?: DevinConfigOption[] | null
  devin_config_overrides?: Record<string, string>
  /** Antigravity CLI conversation ID used for conversation continuity. */
  antigravity_session_id?: string
  /** Muse Code MSP session ID for resuming conversations */
  muse_session_id?: string | null
  /** GitHub Copilot CLI ACP session ID for resuming conversations */
  copilot_session_id?: string
  /** Selected model for this session */
  selected_model?: string
  /** Selected thinking level for this session */
  selected_thinking_level?: ThinkingLevel
  /** Selected effort level for this session */
  selected_effort_level?: EffortLevel
  /** Selected provider (custom CLI profile name) for this session */
  selected_provider?: string
  /** Selected workflow/permission policy for this session */
  selected_execution_mode?: ExecutionMode
  /** Build permission choice, retained while planning. */
  selected_permission_mode?: PermissionMode
  /** Whether session naming has been attempted for this session */
  session_naming_completed?: boolean
  /** Unix timestamp when the session was deleted (undefined = live). Purged after 30 days. */
  archived_at?: number

  // ========================================================================
  // Session-specific UI state (moved from ui-state.json)
  // ========================================================================

  /** Tool call IDs that have been answered (for AskUserQuestion) */
  answered_questions?: string[]
  /** Submitted answers per tool call: toolCallId -> answers (as JSON) */
  submitted_answers?: Record<string, QuestionAnswer[]>
  /** Finding keys that have been marked as fixed */
  fixed_findings?: string[]
  /** Pending permission denials awaiting user approval */
  pending_permission_denials?: PermissionDenial[]
  /** Pending Codex permission grant requests awaiting user approval */
  pending_codex_permission_requests?: CodexPermissionRequest[]
  /** Pending OpenCode permission grant requests awaiting user approval */
  pending_opencode_permission_requests?: OpenCodePermissionRequest[]
  /** Pending Codex command execution approvals awaiting user response */
  pending_codex_command_approval_requests?: CodexCommandApprovalRequest[]
  /** Pending Codex request-user-input prompts awaiting user approval */
  pending_codex_user_input_requests?: CodexUserInputRequest[]
  /** Pending Codex MCP elicitation requests awaiting user approval */
  pending_codex_mcp_elicitation_requests?: CodexMcpElicitationRequest[]
  /** Pending Codex dynamic tool call requests awaiting user approval */
  pending_codex_dynamic_tool_call_requests?: CodexDynamicToolCallRequest[]
  /** Original message context for re-send after permission approval */
  denied_message_context?: DeniedMessageContext
  /** AI code review results for this session */
  review_results?: StoredReviewResults
  /** Whether this session is marked for review (legacy; prefer status_override) */
  is_reviewing?: boolean
  /**
   * User-forced session status. Applied when the session is not in a live
   * automatic state (running, waiting for input, permissions, …).
   * Values: 'idle' | 'review' | 'completed' | 'cancelled'
   */
  status_override?: 'idle' | 'review' | 'completed' | 'cancelled' | null
  /** Whether this session is waiting for user input (AskUserQuestion, ExitPlanMode) */
  waiting_for_input?: boolean
  /** Type of waiting: 'question' for AskUserQuestion, 'plan' for ExitPlanMode */
  waiting_for_input_type?: 'question' | 'plan' | null
  /** Message IDs whose plans have been approved (for NDJSON-only storage) */
  approved_plan_message_ids?: string[]
  /** File path to the current plan (extracted from Write tool calls) */
  plan_file_path?: string
  /** Message ID of the pending plan awaiting approval (for Canvas view) */
  pending_plan_message_id?: string
  /** Per-session MCP server override (undefined = inherit from project/global) */
  enabled_mcp_servers?: string[]
  /** Per-table checklist state: tableKey -> checked row indices */
  table_checked_rows?: Record<string, number[]>
  /** Table keys with checked rows tracked while checklist mode is off */
  hidden_table_checklists?: string[]
  /** Tables pinned for quick access, in pin order */
  pinned_tables?: PinnedTable[]
  /** Unix timestamp when session was last opened/viewed by the user */
  last_opened_at?: number
  /** Primary surface for this session. Terminal sessions render as full-screen CLI sessions. */
  primary_surface?: 'chat' | 'terminal'
  /** Command used by full-screen terminal sessions. Undefined/null means default shell. */
  terminal_command?: string | null
  /** Extra command args for full-screen terminal sessions. */
  terminal_command_args?: string[]
  /** Display label for the terminal tab/session. */
  terminal_label?: string
  /** Status of the last run (for immediate status on app restart) */
  last_run_status?: RunStatus
  /** Execution mode of the last run (plan/build/yolo) */
  last_run_execution_mode?: ExecutionMode
  /** Unix timestamp when the last run started */
  last_run_started_at?: number
  /** User-assigned label with color (e.g. "Needs testing") */
  label?: LabelData
  /** Messages queued for sending (synced between native + web clients) */
  queued_messages?: QueuedMessage[]
  /** Total number of runs in this session's metadata (for "more on disk" check) */
  total_runs?: number
  /** Index (in metadata.runs) of the first run included in `messages`. 0 = oldest loaded. */
  loaded_run_start_index?: number
  /** Pending ScheduleWakeup request (one per session, last-wins) */
  scheduled_wakeup?: ScheduledWakeup
  /** Session that started this one through Jean MCP and receives its updates */
  delegated_by?: SessionDelegator
}

/** Origin of a delegated session. Ids are scoped like `Session.id`. */
export interface SessionDelegator {
  origin_session_id: string
  origin_worktree_id: string
  origin_name?: string | null
  /** End of the last run the origin started, once that run ended */
  outcome?: DelegationOutcome | null
}

export type DelegationStatus =
  | 'done'
  | 'failed'
  | 'cancelled'
  | 'waiting_plan'
  | 'question'

export interface DelegationOutcome {
  status: DelegationStatus
  /** Error line and the session's last reply, truncated */
  body: string
  ended_at: number
  /** When the origin received this outcome; unset while one is owed */
  reported_at?: number | null
}

/**
 * ScheduleWakeup request originating from the Claude CLI tool.
 * Serialized with snake_case (persisted data — Pattern A).
 */
export interface ScheduledWakeup {
  fire_at_unix: number
  scheduled_at_unix: number
  delay_seconds: number
  prompt: string
  reason: string
  tool_call_id: string
}

/** Returned by `list_pending_wakeups` — hydrates the UI store on mount. */
export interface PendingWakeupEntry {
  session_id: string
  worktree_id: string
  wakeup: ScheduledWakeup
}

/** Emitted by Rust when a ScheduleWakeup timer fires. */
export interface WakeupFiredEvent {
  session_id: string
  worktree_id: string
  worktree_path: string
  prompt: string
  tool_call_id: string
  /** Set when the turn must not use the session's own mode */
  execution_mode?: ExecutionMode
}

/** Emitted by Rust when a ScheduleWakeup is newly scheduled (UI countdown). */
export interface WakeupScheduledEvent {
  session_id: string
  worktree_id: string
  wakeup: ScheduledWakeup
}

/** Emitted by Rust when a ScheduleWakeup is cancelled. */
export interface WakeupCancelledEvent {
  session_id: string
  worktree_id: string
  tool_call_id: string | null
}

/**
 * All sessions for a worktree (stored in app data directory, NOT in the worktree)
 * Location: ~/Library/Application Support/<app>/sessions/<worktree_id>.json
 */
export interface WorktreeSessions {
  /** Worktree ID for reference */
  worktree_id: string
  /** All sessions in this worktree */
  sessions: Session[]
  /** ID of the active/displayed session tab */
  active_session_id: string | null
  /** Default model for new sessions in this worktree */
  default_model?: string
  /** Storage format version for migrations */
  version: number
  /** Whether branch naming has been attempted for this worktree */
  branch_naming_completed?: boolean
  /** Latest activity of deleted sessions, so deleting one keeps the worktree's last activity */
  deleted_session_activity_at?: number
}

/**
 * Chat history for a worktree (legacy format - kept for backward compatibility)
 * @deprecated Use Session and WorktreeSessions instead
 */
export interface ChatHistory {
  worktree_id: string
  messages: ChatMessage[]
  /** Selected model for this worktree (sonnet, opus, haiku) */
  selected_model?: string
  /** Selected thinking level for this worktree */
  selected_thinking_level?: ThinkingLevel
}

// ============================================================================
// Usage Types
// ============================================================================

/**
 * Token usage data from Claude CLI response
 */
export interface UsageData {
  /** Input tokens (context sent to Claude) */
  input_tokens: number
  /** Output tokens (generated by Claude) */
  output_tokens: number
  /** Cache read tokens (reused from previous requests, cost reduction) */
  cache_read_input_tokens?: number
  /** Cache creation tokens (cached for future requests) */
  cache_creation_input_tokens?: number
  /** Cost in USD as reported by the CLI (Claude, OpenCode); absent otherwise */
  cost_usd?: number
  /** Claude session cost up to the end of this run, earlier runs included */
  session_cost_usd?: number
  /** Tokens in the context window at the latest API call (Claude, Grok) */
  context_tokens?: number
  /** Size of that context window */
  context_window?: number
}

// ============================================================================
// Compaction Types
// ============================================================================

/**
 * Metadata from a compaction event
 */
export interface CompactMetadata {
  /** How compaction was triggered: "manual" or "auto" */
  trigger: string
  /** Token count before compaction */
  pre_tokens: number
}

// ============================================================================
// Event Types (updated for sessions)
// ============================================================================

/**
 * Event payload for streaming text chunks from Rust
 */
export interface ChunkEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  content: string
  run_id?: string
}

/**
 * Event payload for tool use from Rust
 */
export interface ToolUseEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  id: string
  name: string
  input: unknown
  /** Parent tool use ID for sub-agent tool calls (for parallel task attribution) */
  parent_tool_use_id?: string
}

/**
 * Event payload for completion from Rust
 */
export interface DoneEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  /** True when a Codex/Opencode plan-mode run completed with content */
  waiting_for_plan?: boolean
  /** Run this event closes, when the emitter knows it. */
  run_id?: string
  /**
   * Session run-state version after the run log was persisted. Absent from
   * backend modules that emit before Jean's metadata is final.
   */
  status_version?: number | null
  /**
   * Authoritative final assistant text from the backend (e.g. Grok).
   * When present, prefer this over streamed chunk accumulation so
   * leading-space word fragments cannot leave a glued optimistic message.
   */
  content?: string | null
}

/**
 * Event payload when a backend starts or ends a context compaction
 */
export interface CompactingEvent {
  session_id: string
  worktree_id: string
  active: boolean
}

/**
 * Event payload when the Claude CLI retries a failed API request
 */
export interface MonitorWaitEvent {
  session_id: string
  worktree_id: string
  /** Monitors a complete reply still waits for. Empty when the wait ends. */
  description: string
}

export interface ApiRetryEvent {
  session_id: string
  worktree_id: string
  attempt: number
  max_retries: number
  retry_delay_ms: number
  error: string | null
}

/**
 * Event payload for context compaction complete from Rust
 */
export interface CompactedEvent {
  session_id: string
  worktree_id: string
  metadata: CompactMetadata
}

/**
 * Event payload for chat:backend_retry: the backend waits `delay_ms` before it
 * retries a failed provider request (rate limit, overload).
 */
export interface BackendRetryEvent {
  session_id: string
  worktree_id: string
  backend: string
  /** 1-based retry number */
  attempt: number
  delay_ms: number
  reason: string
}

/**
 * Event payload for errors from Rust
 */
export interface ErrorEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  error: string
}

/**
 * Event payload for cancellation from Rust (user pressed Escape).
 * Fires as soon as the process or turn is stopped, before the backend has
 * decided what to do with the prompt. Stop rendering the live turn; the
 * prompt's fate arrives in `chat:user-turn`.
 */
export interface CancelledEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  emitted_at_ms: number
  run_id?: string
  /** Run-state version at cancel time, before the run log is final. */
  status_version?: number
}

/**
 * What the backend did with the user's prompt once a send finished.
 * `not_accepted` is never sent as an event: a rejected `send_chat_message`
 * invoke means the backend never recorded the prompt.
 */
export type UserTurnOutcome = 'not_accepted' | 'withdrawn' | 'persisted'

/**
 * Event payload for `chat:user-turn`, the backend's final word on a send.
 * Emitted once per accepted send after the run log is final. `restore_draft`
 * is true when the prompt is not in history and belongs back in the composer.
 */
export interface UserTurnEvent {
  session_id: string
  worktree_id: string
  run_id: string
  /** Id of the user message the verdict is about; `chat:sending` carries the same id. */
  user_message_id?: string
  user_turn: Exclude<UserTurnOutcome, 'not_accepted'>
  restore_draft: boolean
  /** The prompt stays in history but got no answer; the sender gets it back in the composer. */
  failed?: boolean
  emitted_at_ms: number
  /** Run-state version of the final metadata this verdict was read from. */
  status_version?: number
}

/** Lifecycle of a session's latest run as the owning backend sees it. */
export type RunStateStatus =
  | 'running'
  | 'resumable'
  | 'cancelled'
  | 'error'
  | 'idle'

/**
 * Versioned run-state snapshot from `get_run_states`, `/api/init`
 * (`runStates`) and `bootstrap_project`. `statusVersion` is per session and
 * monotonic across backend restarts; a client drops anything older than the
 * version it already applied.
 */
export interface RunState {
  sessionId: string
  worktreeId: string
  status: RunStateStatus
  statusVersion: number
  activelyManaged: boolean
  runId?: string
  /** Unix seconds; present only while the run is live. */
  startedAt?: number
  executionMode?: string
  waitingForInput: boolean
  waitingForInputType?: string | null
  /** Monitors a complete reply still waits for. Absent for none. */
  waitingForMonitor?: string
}

/**
 * Event payload for tool block position from Rust
 * Signals where a tool_use block appears in the content stream
 */
export interface ToolBlockEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  tool_call_id: string
}

/**
 * Event payload for thinking content from Rust (extended thinking)
 */
export interface ThinkingEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  content: string
}

/**
 * Event payload for tool result from Rust
 * Contains the output from a tool execution
 */
export interface ToolResultEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  tool_use_id: string
  output: string
  /** True when the tool result was an error (omitted otherwise) */
  is_error?: boolean
  /** Set when `output` is a preview; `get_tool_call_output` loads the rest. */
  full_output_length?: number
}

/**
 * Event payload for live tool events (e.g. Monitor notifications).
 * Unlike tool_result (atomic), tool_event arrives incrementally while a
 * long-running tool is armed.
 */
/** Event payload for chat:subagent_usage (Claude Task/Agent totals) */
export interface SubagentUsageEvent {
  session_id: string
  worktree_id: string
  tool_use_id: string
  usage: SubagentUsage
}

export interface ToolEventEvent {
  session_id: string
  worktree_id: string
  tool_use_id: string
  kind: 'monitor_event' | 'monitor_status' | 'monitor_done'
  payload: unknown
  ts_ms: number
}

// ============================================================================
// Permission Denial Types
// ============================================================================

/**
 * A permission denial from Claude CLI when a tool requires approval
 */
export interface PermissionDenial {
  /** Name of the denied tool (e.g., "Bash") */
  tool_name: string
  /** Tool use ID */
  tool_use_id: string
  /** Input parameters that were denied */
  tool_input: unknown
  /** JSON-RPC request ID (Codex only — used to respond to approval requests) */
  rpc_id?: number
}

/**
 * Event payload for permission denied from Rust
 * Sent when Claude CLI returns permission_denials (tools that require approval)
 */
export interface PermissionDeniedEvent {
  session_id: string
  worktree_id: string // Kept for backward compatibility
  denials: PermissionDenial[]
}

export interface CodexRequestedFileSystemPermissions {
  entries?:
    | {
        access: 'read' | 'write' | 'none'
        path:
          | { type: 'path'; path: string }
          | { type: 'globPattern'; pattern: string }
          | { type: 'special'; value: unknown }
      }[]
    | null
  globScanMaxDepth?: number | null
  read?: string[] | null
  write?: string[] | null
}

export interface CodexRequestedNetworkPermissions {
  enabled?: boolean | null
}

export interface CodexPermissionRequest {
  rpc_id: number
  item_id: string
  permissions: {
    fileSystem?: CodexRequestedFileSystemPermissions | null
    network?: CodexRequestedNetworkPermissions | null
  }
  cwd?: string | null
  reason?: string | null
}

export interface CodexPermissionRequestEvent {
  session_id: string
  worktree_id: string
  request: CodexPermissionRequest
}

/**
 * OpenCode permission request (external_directory, bash, edit, …).
 * Surfaces `permission.asked` / `permission.v2.asked` SSE events so Jean can
 * reply via the OpenCode Permission API instead of freezing the session.
 */
export interface OpenCodePermissionRequest {
  request_id: string
  opencode_session_id: string
  /** Permission kind / action, e.g. "external_directory" */
  permission: string
  /** Patterns/resources the request covers */
  patterns: string[]
  /** Patterns "always" would approve for the rest of the OpenCode session */
  always: string[]
  metadata?: unknown
  tool_call_id?: string | null
  working_dir?: string | null
  /** "v1" (default) or "v2" */
  api_version?: string
}

export interface OpenCodePermissionRequestEvent {
  session_id: string
  worktree_id: string
  request: OpenCodePermissionRequest
}

export interface OpenCodePermissionRepliedEvent {
  session_id: string
  worktree_id: string
  request_id: string
  reply: string
}

export interface CodexCommandAction {
  command: string
  type: 'read' | 'listFiles' | 'search' | 'unknown'
  name?: string
  path?: string | null
  query?: string | null
}

export interface CodexNetworkApprovalContext {
  host: string
  protocol: 'http' | 'https' | 'socks5Tcp' | 'socks5Udp'
}

export interface CodexNetworkPolicyAmendment {
  action: 'allow' | 'deny'
  host: string
}

export interface CodexCommandApprovalRequest {
  rpc_id: number
  item_id: string
  thread_id: string
  turn_id: string
  approval_id?: string | null
  command?: string | null
  command_actions?: CodexCommandAction[] | null
  cwd?: string | null
  reason?: string | null
  network_approval_context?: CodexNetworkApprovalContext | null
  additional_permissions?: unknown
  available_decisions?: unknown[] | null
  proposed_execpolicy_amendment?: string[] | null
  proposed_network_policy_amendments?: CodexNetworkPolicyAmendment[] | null
}

export interface CodexCommandApprovalRequestEvent {
  session_id: string
  worktree_id: string
  request: CodexCommandApprovalRequest
}

export interface CodexUserInputOption {
  label: string
  description?: string
}

export interface CodexUserInputQuestion {
  header?: string
  id?: string
  question: string
  options?: CodexUserInputOption[] | null
  isOther?: boolean
  isSecret?: boolean
}

export interface CodexUserInputRequest {
  rpc_id: number
  item_id: string
  questions: CodexUserInputQuestion[]
  thread_id?: string
  turn_id?: string
}

export interface CodexUserInputRequestEvent {
  session_id: string
  worktree_id: string
  request: CodexUserInputRequest
}

export function getCodexUserInputRequestId(
  request: Pick<CodexUserInputRequest, 'item_id' | 'rpc_id'>
): string {
  return request.item_id || `codex-user-input-${request.rpc_id}`
}

export function findCodexUserInputRequest(
  requests: CodexUserInputRequest[],
  toolCallId: string
): CodexUserInputRequest | undefined {
  return requests.find(
    request => getCodexUserInputRequestId(request) === toolCallId
  )
}

export function upsertCodexUserInputRequest(
  requests: CodexUserInputRequest[],
  request: CodexUserInputRequest
): CodexUserInputRequest[] {
  const existingIndex = requests.findIndex(existing =>
    request.item_id && existing.item_id
      ? existing.item_id === request.item_id
      : existing.rpc_id === request.rpc_id
  )

  if (existingIndex === -1) return [...requests, request]
  if (JSON.stringify(requests[existingIndex]) === JSON.stringify(request)) {
    return requests
  }

  const next = [...requests]
  next[existingIndex] = request
  return next
}

export interface CodexMcpElicitationRequest {
  rpc_id: number
  server_name: string
  message: string
  mode: 'form' | 'url'
  requested_schema?: unknown
  url?: string
  elicitation_id?: string | null
  meta?: unknown
}

export interface CodexMcpElicitationRequestEvent {
  session_id: string
  worktree_id: string
  request: CodexMcpElicitationRequest
}

export interface CodexDynamicToolCallRequest {
  rpc_id: number
  call_id: string
  namespace?: string | null
  tool: string
  arguments: unknown
}

export interface CodexDynamicToolCallRequestEvent {
  session_id: string
  worktree_id: string
  request: CodexDynamicToolCallRequest
}

export interface CodexDynamicToolCallOutputContentItem {
  type: 'inputText' | 'inputImage'
  text?: string
  imageUrl?: string
}

// ============================================================================
// AskUserQuestion Types
// ============================================================================

/**
 * Question option in AskUserQuestion tool
 */
export interface QuestionOption {
  label: string
  description?: string
}

/**
 * Single question in AskUserQuestion tool
 */
export interface Question {
  question: string
  header?: string
  multiSelect: boolean
  options: QuestionOption[]
  isOther?: boolean
  isSecret?: boolean
}

export function normalizeCodexQuestions(questions: unknown): Question[] {
  if (!Array.isArray(questions)) return []

  return questions.map(question => {
    const record =
      typeof question === 'object' && question !== null
        ? (question as Record<string, unknown>)
        : {}
    const rawOptions = Array.isArray(record.options) ? record.options : []

    return {
      header: String(record.header ?? ''),
      question: String(record.question ?? ''),
      multiSelect: false,
      isOther: record.isOther === true,
      isSecret: record.isSecret === true,
      options: rawOptions.map(option => {
        const optionRecord =
          typeof option === 'object' && option !== null
            ? (option as Record<string, unknown>)
            : {}

        return {
          label: String(optionRecord.label ?? ''),
          description:
            typeof optionRecord.description === 'string'
              ? optionRecord.description
              : undefined,
        }
      }),
    }
  })
}

export type CodexUserInputAnswerMap = Record<string, { answers: string[] }>

export function buildCodexUserInputAnswerMap(
  rawQuestions: unknown[],
  answers: QuestionAnswer[]
): CodexUserInputAnswerMap {
  return Object.fromEntries(
    rawQuestions.map((rawQuestion, index) => {
      const question =
        typeof rawQuestion === 'object' && rawQuestion !== null
          ? (rawQuestion as Record<string, unknown>)
          : {}
      const rawOptions = Array.isArray(question.options) ? question.options : []
      const answer = answers.find(item => item.questionIndex === index)
      const selected = answer?.customText?.trim()
        ? [answer.customText.trim()]
        : (answer?.selectedOptions ?? [])
            .map(optionIndex => {
              const rawOption = rawOptions[optionIndex]
              const option =
                typeof rawOption === 'object' && rawOption !== null
                  ? (rawOption as Record<string, unknown>)
                  : {}
              return typeof option.label === 'string' ? option.label : undefined
            })
            .filter((label): label is string => !!label)
      const questionId =
        typeof question.id === 'string' && question.id.length > 0
          ? question.id
          : String(index)
      return [questionId, { answers: selected }]
    })
  )
}

export function getAskUserQuestions(input: unknown): Question[] | null {
  if (typeof input !== 'object' || input === null || !('questions' in input)) {
    return null
  }

  const rawQuestions = (input as { questions?: unknown }).questions
  if (Array.isArray(rawQuestions)) return rawQuestions as Question[]

  if (typeof rawQuestions === 'string') {
    try {
      const parsed = JSON.parse(rawQuestions)
      return Array.isArray(parsed) ? (parsed as Question[]) : null
    } catch {
      return null
    }
  }

  return null
}

export function normalizeQuestionMultipleField(
  questions: (Question & { multiple?: boolean })[]
): Question[] {
  return questions.map(q => ({
    ...q,
    multiSelect: q.multiSelect ?? q.multiple === true,
  }))
}

/**
 * Input structure for AskUserQuestion tool
 */
export interface AskUserQuestionInput {
  questions: Question[]
}

/**
 * Type guard to check if a tool call is AskUserQuestion (Claude) or question (OpenCode).
 * Both tools have the same input structure: { questions: Question[] }
 */
export function isAskUserQuestion(
  toolCall: ToolCall
): toolCall is ToolCall & { input: AskUserQuestionInput } {
  return (
    (toolCall.name === 'AskUserQuestion' ||
      toolCall.name === 'question' ||
      toolCall.name === 'request_user_input') &&
    getAskUserQuestions(toolCall.input) !== null
  )
}

/**
 * True only when persisted question tool output represents a real answer.
 * Blocking-tool errors can also produce output and must not collapse the UI.
 */
export function hasQuestionAnswerOutput(
  output: string | null | undefined
): boolean {
  if (!output) return false

  const trimmed = output.trim()
  if (!trimmed) return false

  if (
    trimmed === 'Answer questions?' ||
    trimmed.startsWith('Error:') ||
    trimmed.startsWith('<tool_use_error>') ||
    // Newer Claude CLI denies the blocking tool in headless runs
    /^Permission to use \S+ was not granted\.?$/.test(trimmed)
  ) {
    return false
  }

  try {
    const parsed = JSON.parse(trimmed)
    if (
      Array.isArray(parsed) &&
      parsed.every(
        answer =>
          typeof answer === 'object' &&
          answer !== null &&
          'questionIndex' in answer &&
          'selectedOptions' in answer
      )
    ) {
      return true
    }
  } catch {
    // Non-JSON outputs can still be valid answer payloads for other backends.
  }

  return true
}

/**
 * Type guard to check if a tool call is ExitPlanMode
 */
export function isExitPlanMode(toolCall: ToolCall): boolean {
  return toolCall.name === 'ExitPlanMode'
}

/**
 * Type guard for native Codex planning surfaced through the tool-call model.
 */
export function isCodexPlanTool(
  toolCall: ToolCall
): toolCall is ToolCall & { input: PlanToolInput } {
  return toolCall.name === 'CodexPlan'
}

/**
 * Type guard for any plan-approval tool representation.
 * Includes legacy Claude ExitPlanMode and native Codex plans.
 */
export function isPlanToolCall(
  toolCall: ToolCall
): toolCall is ToolCall & { input: PlanToolInput } {
  return isExitPlanMode(toolCall) || isCodexPlanTool(toolCall)
}

// ============================================================================
// TodoWrite Types
// ============================================================================

/**
 * A single todo item from TodoWrite tool
 */
export interface Todo {
  /** Optional id (Grok TodoWrite / ACP plan entries) for merge patches */
  id?: string
  /** The todo content (what needs to be done) */
  content: string
  /** Present continuous form shown during execution */
  activeForm: string
  /** Current status of the todo */
  status: 'pending' | 'in_progress' | 'completed' | 'cancelled'
}

/**
 * Input structure for TodoWrite tool
 */
export interface TodoWriteInput {
  todos: Todo[]
  /**
   * Grok TodoWrite merge flag. When true, `todos` is a partial patch (often
   * status-only with null content). Jean merges by id onto the prior list.
   */
  merge?: boolean
}

const TODO_WRITE_TOOL_NAMES = new Set([
  'TodoWrite',
  'todo_write',
  'todowrite',
  'Todo',
  'Todos',
])

function isTodoStatus(value: unknown): value is Todo['status'] {
  return (
    value === 'pending' ||
    value === 'in_progress' ||
    value === 'completed' ||
    value === 'cancelled'
  )
}

/**
 * Normalize a single todo item from Claude / Grok / Codex-shaped payloads.
 * Grok items often omit `activeForm` and may use alternate status strings.
 *
 * Status-only merge patches (`{ id, content: null, status }`) keep an empty
 * content string so callers can merge onto a prior snapshot by id.
 */
export function normalizeTodoItem(raw: unknown): Todo | null {
  if (typeof raw !== 'object' || raw === null) return null
  const item = raw as Record<string, unknown>
  const id =
    typeof item.id === 'string' && item.id.trim()
      ? item.id.trim()
      : typeof item.id === 'number'
        ? String(item.id)
        : undefined
  const content =
    (typeof item.content === 'string' && item.content.trim()) ||
    (typeof item.text === 'string' && item.text.trim()) ||
    (typeof item.title === 'string' && item.title.trim()) ||
    ''
  // Require content OR id (status-only Grok merge patches).
  if (!content && !id) return null

  const activeForm =
    (typeof item.activeForm === 'string' && item.activeForm.trim()) ||
    (typeof item.active_form === 'string' && item.active_form.trim()) ||
    content

  let status: Todo['status'] = 'pending'
  if (typeof item.status === 'string') {
    const s = item.status.toLowerCase().replace(/-/g, '_')
    if (
      s === 'completed' ||
      s === 'complete' ||
      s === 'done' ||
      s === 'finished'
    ) {
      status = 'completed'
    } else if (
      s === 'in_progress' ||
      s === 'inprogress' ||
      s === 'running' ||
      s === 'active'
    ) {
      status = 'in_progress'
    } else if (s === 'cancelled' || s === 'canceled' || s === 'skipped') {
      status = 'cancelled'
    } else if (isTodoStatus(item.status)) {
      status = item.status
    }
  }

  const todo: Todo = { content, activeForm, status }
  if (id) todo.id = id
  return todo
}

/**
 * Fold a sequence of TodoWrite tool calls into the latest full todo list.
 *
 * Grok emits `merge: true` patches that only carry changed ids/statuses (often
 * with null content). Walk chronologically and merge by id so the UI does not
 * stick on the first snapshot or collapse to a single status-only item.
 */
export function foldTodoWriteToolCalls(toolCalls: ToolCall[]): Todo[] {
  let snapshot: Todo[] = []

  for (const toolCall of toolCalls) {
    if (!isTodoWrite(toolCall)) continue
    const input = toolCall.input as TodoWriteInput & {
      todos: unknown[]
    }
    const merge = input.merge === true
    const incoming = (input.todos ?? [])
      .map(normalizeTodoItem)
      .filter((todo): todo is Todo => todo !== null)

    if (!merge || snapshot.length === 0) {
      // Full replace — drop empty-content stubs with nothing to label.
      snapshot = incoming.filter(t => t.content.length > 0)
      continue
    }

    const next = [...snapshot]
    for (const item of incoming) {
      if (item.id) {
        const idx = next.findIndex(t => t.id === item.id)
        const prev = idx >= 0 ? next[idx] : undefined
        if (prev) {
          next[idx] = {
            ...prev,
            status: item.status,
            content: item.content || prev.content,
            activeForm: item.content
              ? item.activeForm || item.content
              : prev.activeForm,
            id: item.id,
          }
        } else if (item.content) {
          next.push(item)
        }
      } else if (item.content) {
        next.push(item)
      }
    }
    snapshot = next
  }

  return snapshot
}

/**
 * Type guard to check if a tool call is TodoWrite.
 * Accepts Claude `TodoWrite`, Grok `todo_write` / `TodoWrite` variant titles,
 * and any tool whose input carries a todos array in the TodoWrite shape.
 */
export function isTodoWrite(
  toolCall: ToolCall
): toolCall is ToolCall & { input: TodoWriteInput } {
  if (typeof toolCall.input !== 'object' || toolCall.input === null) {
    return false
  }
  const input = toolCall.input as Record<string, unknown>
  const todos = input.todos
  if (!Array.isArray(todos)) return false

  if (TODO_WRITE_TOOL_NAMES.has(toolCall.name)) return true

  // Grok ACP titles like "Updating plan" still carry variant TodoWrite in input
  // (or after backend normalization only the todos array remains).
  const variant = input.variant
  if (typeof variant === 'string' && TODO_WRITE_TOOL_NAMES.has(variant)) {
    return true
  }

  // Structural fallback: array of objects with content/status looks like todos
  return (
    todos.length > 0 &&
    todos.every(
      item =>
        typeof item === 'object' &&
        item !== null &&
        ('content' in item || 'text' in item || 'title' in item)
    )
  )
}

/**
 * Extract normalized todos from a TodoWrite-shaped tool call.
 * Drops status-only stubs with empty content (need foldTodoWriteToolCalls for merge).
 */
export function getTodoWriteTodos(toolCall: ToolCall): Todo[] {
  if (!isTodoWrite(toolCall)) return []
  const todos = (toolCall.input as TodoWriteInput).todos
  return todos
    .map(normalizeTodoItem)
    .filter((todo): todo is Todo => todo !== null && todo.content.length > 0)
}

/**
 * A subagent entry shown in the Subagents panel above the chat input.
 * Extracted from Codex collab_tool_call events or Claude Task/Agent tool calls.
 */
export interface SubAgent {
  /** Codex thread ID or Claude Task/Agent tool call ID */
  id: string
  /** The prompt or description given to the agent (truncated for display) */
  prompt: string
  /** Agent lifecycle status */
  status: 'in_progress' | 'completed' | 'errored' | 'interrupted'
  /** Completion message from agents_states */
  message?: string
  /** Bold label before the prompt (e.g. Claude subagent model or Codex codename) */
  label?: string
  /** Model the agent runs on, when the backend reports one */
  model?: string
  /** Number of tool calls the agent made (Claude only) */
  toolCount?: number
  /** Context tokens of the agent's latest API call (Claude only) */
  tokens?: number
  /** Run time reported by the CLI (Claude only) */
  durationMs?: number
  /** Full prompt, for the expanded detail view */
  fullPrompt?: string
  /** Final report the agent returned (Claude Task/Agent output) */
  report?: string
  /** Tool calls shown in the expanded detail view */
  toolCalls?: ToolCall[]
  /** `sub_tool_count` of the Task/Agent tool call */
  subToolCount?: number
  /** All turn tool calls, to resolve nested Claude Task/Agent sub-tools */
  allToolCalls?: ToolCall[]
}

/** Names of collab tool calls that should be shown in the AgentWidget, not the timeline */
const COLLAB_TOOL_NAMES = new Set([
  'SpawnAgent',
  'ResumeAgent',
  'WaitForAgents',
  'CloseAgent',
  'SendInput',
])

/**
 * Check if a tool call is a Codex collab tool (multi-agent)
 */
export function isCollabToolCall(toolCall: ToolCall): boolean {
  return COLLAB_TOOL_NAMES.has(toolCall.name)
}

/**
 * Answer to a single question
 */
export interface QuestionAnswer {
  questionIndex: number
  selectedOptions: number[]
  customText?: string
}

// ============================================================================
// Image Types (for pasted images in chat)
// ============================================================================

/**
 * Represents a pending image attachment before sending
 * The image has already been saved to disk, we just store the path reference
 */
export interface PendingImage {
  /** Unique ID for this pending image */
  id: string
  /** Full file path to the saved image */
  path: string
  /** Filename (e.g., "image-1704067200-abc123.png") */
  filename: string
  /** Whether the image is still being processed (resized/compressed) */
  loading?: boolean
}

/**
 * Response from the save_pasted_image command
 */
export interface SaveImageResponse {
  /** Unique ID for this image */
  id: string
  /** Filename (e.g., "image-1704067200-abc123.png") */
  filename: string
  /** Full path to the saved image */
  path: string
}

/** Raw image data read from the local native clipboard. */
export interface ClipboardImageData {
  /** Base64-encoded image bytes without a data URL prefix. */
  data: string
  /** MIME type for the encoded image. */
  mimeType: string
}

// ============================================================================
// Text Paste Types (for large text pastes in chat)
// ============================================================================

/**
 * Represents a pending text file attachment before sending
 * Large text pastes (500+ chars) are saved as files instead of being inlined
 */
export interface PendingTextFile {
  /** Unique ID for this pending text file */
  id: string
  /** Full file path to the saved text file */
  path: string
  /** Filename (e.g., "paste-1704067200-abc123.txt") */
  filename: string
  /** Size in bytes */
  size: number
  /** Full content for preview */
  content: string
  /**
   * Set when this chip holds rows picked from a chat table. `rows` are body
   * row indices in table order; `notes` maps a row index to the user's note
   * for that row. Persisted with UI state so the chip and table stay linked
   * after a restart.
   */
  tableRows?: {
    tableKey: string
    rows: number[]
    notes?: Record<number, string>
  }
  /**
   * Set when this chip holds the user's note about one image already in the
   * chat (`src/lib/image-note-prompt.ts`). `label` names the image in the
   * chip, e.g. "17:29" or "17:31 · agent".
   */
  imageNote?: {
    imagePath: string
    label: string
  }
}

/**
 * Response from the save_pasted_text command
 */
export interface SaveTextResponse {
  /** Unique ID for this text file */
  id: string
  /** Filename (e.g., "paste-1704067200-abc123.txt") */
  filename: string
  /** Full path to the saved text file */
  path: string
  /** Size in bytes */
  size: number
}

/** Response from saving an arbitrary uploaded file. */
export interface SaveFileResponse {
  id: string
  filename: string
  path: string
  size: number
}

/**
 * Response from the read_pasted_text command
 */
export interface ReadTextResponse {
  /** Content of the text file */
  content: string
  /** Size in bytes */
  size: number
}

// ============================================================================
// File Mention Types (for @ mentions in chat)
// ============================================================================

/**
 * Represents a file from the worktree file list
 * Matches the Rust WorktreeFile struct
 */
export interface WorktreeFile {
  /** Relative path from worktree root (e.g., "src/components/Button.tsx") */
  relative_path: string
  /** File extension (e.g., "tsx", "rs") or empty for no extension */
  extension: string
  /** Whether this entry is a directory */
  is_dir: boolean
}

/**
 * Represents a pending file or directory attachment before sending
 */
export interface PendingFile {
  /** Unique ID for this pending file */
  id: string
  /** Relative path from worktree root */
  relativePath: string
  /** Absolute root path that relativePath is scoped to (linked project path or active worktree path) */
  sourceRootPath?: string
  /** Project ID when the file came from a linked/current project scope */
  sourceProjectId?: string
  /** Project display name when the file came from a linked/current project scope */
  sourceProjectName?: string
  /** File extension */
  extension: string
  /** Whether this is a directory mention */
  isDirectory: boolean
  /** Uploaded attachment, not an @mention, so input edits do not remove it */
  attached?: boolean
}

// ============================================================================
// Slash Commands & Skills Types (for / mentions in chat)
// ============================================================================

/**
 * A Claude CLI skill from ~/.claude/skills/
 * Skills can be attached anywhere in a prompt as context
 */
export interface ClaudeSkill {
  /** Skill name (filename without .md extension) */
  name: string
  /** Full path to the skill file */
  path: string
  /** Optional description from file header */
  description?: string
}

/**
 * A Claude CLI custom command from ~/.claude/commands/
 * Commands can only be executed at the start of an empty prompt
 */
export interface ClaudeCommand {
  /** Command name (filename without .md extension) */
  name: string
  /** Full path to the command file */
  path: string
  /** Optional description from file header */
  description?: string
}

/**
 * A group of skills from an installed Claude plugin
 * Returned by the list_plugin_skills command
 */
export interface PluginSkillGroup {
  /** Plugin display name (e.g., "Superpowers", "Frontend Design") */
  pluginName: string
  /** Skills found in this plugin's skills/ directory */
  skills: ClaudeSkill[]
}

/**
 * A resolved Claude command with interpolations expanded
 */
export interface ResolvedCommand {
  /** Final message content after frontmatter stripping and interpolation resolution */
  content: string
  /** Additional allowed tools requested by the command frontmatter */
  allowed_tools: string[]
  /** Optional description from command frontmatter */
  description?: string
}

/**
 * Represents a pending skill attachment before sending
 */
export interface PendingSkill {
  /** Unique ID for this pending skill */
  id: string
  /** Skill name */
  name: string
  /** Full path to skill file */
  path: string
}

// ============================================================================
// Setup Script Types
// ============================================================================

/**
 * Result of running a setup script from jean.json
 */
export interface SetupScriptResult {
  /** Name of the worktree that was created */
  worktreeName: string
  /** Path to the worktree where the script was executed */
  worktreePath: string
  /** The script that was executed */
  script: string
  /** Output from the setup script */
  output: string
  /** Whether the script succeeded */
  success: boolean
}

// ============================================================================
// Review Finding Types
// ============================================================================

/**
 * Severity level for a code review finding
 */
export type FindingSeverity = 'error' | 'warning' | 'info'

/**
 * A suggested fix option for a review finding
 */
export interface SuggestionOption {
  /** Label describing this option */
  label: string
  /** The actual fix/code suggestion */
  code: string
}

/**
 * A parsed code review finding from Claude's response
 */
export interface ReviewFinding {
  /** Severity level of the finding */
  severity: FindingSeverity
  /** File path relative to worktree */
  file: string
  /** Line number or range (e.g., "42" or "42-45") */
  line: string
  /** Short title of the issue */
  title: string
  /** Detailed description of the issue */
  description: string
  /** The problematic code snippet */
  code: string
  /** Suggested fix options (multiple alternatives) */
  suggestions: SuggestionOption[]
}

// ============================================================================
// Message Queue Types
// ============================================================================

/**
 * A message waiting in the queue to be sent
 * Captures all settings at the time of queueing so they're preserved
 */
export interface QueuedMessage {
  /** Unique ID for this queued message (for reordering/removal) */
  id: string
  /** The message text (already formatted with file/image references) */
  message: string
  /** Snapshot of pending images at time of queue */
  pendingImages: PendingImage[]
  /** Snapshot of pending files at time of queue */
  pendingFiles: PendingFile[]
  /** Snapshot of pending skills at time of queue */
  pendingSkills: PendingSkill[]
  /** Snapshot of pending text files at time of queue */
  pendingTextFiles: PendingTextFile[]
  /**
   * Model to use for this message (snapshot at queue time). When unset, the
   * backend uses the session's saved model; same for mode and thinking level.
   */
  model?: string
  /** Provider profile name to use (snapshot at queue time, null = default) */
  provider: string | null
  /** Execution mode setting (snapshot at queue time) */
  executionMode?: ExecutionMode
  /** Thinking level setting (snapshot at queue time) */
  thinkingLevel?: ThinkingLevel
  /** Effort level for Opus 4.6 adaptive thinking (snapshot at queue time) */
  effortLevel?: EffortLevel
  /** MCP config JSON to pass to CLI (snapshot at queue time) */
  mcpConfig?: string
  /** Additional allowed tools from resolved slash command frontmatter */
  commandAllowedTools?: string[]
  /** Backend to use for this message (snapshot at queue time) */
  backend?: Backend
  /** Never auto-steer into a running turn; wait for the run to finish */
  noSteer?: boolean
  /** Timestamp when queued (for display ordering) */
  queuedAt: number
}

/** Editable part of a queued message: text plus every attachment kind */
export type QueuedMessageEdit = Pick<
  QueuedMessage,
  | 'message'
  | 'pendingImages'
  | 'pendingFiles'
  | 'pendingSkills'
  | 'pendingTextFiles'
>

// ============================================================================
// MCP Server Types
// ============================================================================

/** Information about a configured MCP server */
export interface McpServerInfo {
  /** Server name (key in mcpServers config) */
  name: string
  /** Full server config object (type, command, args, env, url, etc.) */
  config: unknown
  /** Configuration scope: user (global config), local (per-project in global config), project (project root) */
  scope: 'user' | 'local' | 'project'
  /** Whether the server has "disabled": true in its config */
  disabled: boolean
  /** Which backend this server belongs to: "claude", "codex", or "opencode" */
  backend: string
}

/** Health status of an MCP server as reported by `claude mcp list` */
export type McpHealthStatus =
  | 'connected'
  | 'authenticated'
  | 'needsAuthentication'
  | 'couldNotConnect'
  | 'disabled'
  | 'unknown'

/** Result of a health check across all MCP servers */
export interface McpHealthResult {
  statuses: Record<string, McpHealthStatus>
}

// ============================================================================
// Saved Context Types (for Save/Load Context magic commands)
// ============================================================================

/**
 * Metadata for a saved context file
 * Stored in ~/Library/Application Support/<app>/session-context/
 */
export interface SavedContext {
  /** Unique ID (UUID) */
  id: string
  /** Filename (e.g., "jean-v1-1704067200-implement-magic-commands.md") */
  filename: string
  /** Full path to the saved context file */
  path: string
  /** Project name this context was saved from */
  project_name: string
  /** AI-generated slug from the summary */
  slug: string
  /** File size in bytes */
  size: number
  /** Unix timestamp when context was created */
  created_at: number
  /** Optional custom display name (from metadata file) */
  name?: string
  /** Source session ID that generated this context */
  source_session_id?: string
}

/**
 * Response from list_saved_contexts command
 */
export interface SavedContextsResponse {
  contexts: SavedContext[]
}

/**
 * Response from save_context_file command
 */
export interface SaveContextResponse {
  /** Unique ID for this context */
  id: string
  /** Filename (e.g., "jean-v1-1704067200-implement-magic-commands.md") */
  filename: string
  /** Full path to the saved context file */
  path: string
  /** File size in bytes */
  size: number
  /** Whether this was an update to an existing context vs a new save */
  updated: boolean
}

// ============================================================================
// All Sessions Types (for loading sessions across all worktrees)
// ============================================================================

/**
 * Entry containing sessions for a single worktree with project/worktree context
 * Used by Load Context modal to show sessions from all projects
 */
export interface AllSessionsEntry {
  project_id: string
  project_name: string
  worktree_id: string
  worktree_name: string
  worktree_path: string
  sessions: Session[]
  /** Owning Jean instance. Present on native multi-server results. */
  serverId?: string
  /** Display name of the owning Jean instance. */
  serverName?: string
}

/**
 * Response from list_all_sessions command
 */
export interface AllSessionsResponse {
  entries: AllSessionsEntry[]
}

export interface SessionSearchHit {
  session_id: string
  session_name: string
  project_id: string
  project_name: string
  worktree_id: string
  worktree_name: string
  worktree_path: string
  snippet: string
  message_id?: string
  match_count: number
  updated_at: number
}

export interface SessionSearchResponse {
  hits: SessionSearchHit[]
  truncated: boolean
}

// ============================================================================
// Debug Info Types (for SessionDebugPanel)
// ============================================================================

/**
 * Status of a Claude CLI run
 */
export type RunStatus =
  | 'running'
  | 'completed'
  | 'cancelled'
  | 'crashed'
  | 'resumable'

/**
 * Information about a single JSONL run log file
 */
export interface RunLogFileInfo {
  /** Run ID (filename without extension) */
  run_id: string
  /** Full path to the JSONL file */
  path: string
  /** Status of the run */
  status: RunStatus
  /** Preview of the user message that triggered this run */
  user_message_preview: string
  /** Token usage for this run (if completed) */
  usage?: UsageData
}

/**
 * Debug information about a session's storage
 */
export interface SessionDebugInfo {
  /** App data directory path */
  app_data_dir: string
  /** Path to the sessions JSON file for this worktree */
  sessions_file: string
  /** Path to the runs directory (contains all session run directories) */
  runs_dir: string
  /** Path to this session's manifest file (if exists) */
  manifest_file?: string
  /** Claude CLI session ID (if any) */
  claude_session_id?: string
  /** Path to Claude CLI's JSONL file (in ~/.claude/projects/) */
  claude_jsonl_file?: string
  /** List of JSONL run log files for this session */
  run_log_files: RunLogFileInfo[]
  /** Total token usage across all runs in this session */
  total_usage: UsageData
}

/** User-assigned label with color for session cards */
export interface LabelData {
  /** Label name (e.g. "Needs testing") */
  name: string
  /** Background color hex value (e.g. "#eab308") */
  color: string
  /** Show this worktree label as a project-view filter tab when used in the current project */
  pinned?: boolean
}

/** ACP-advertised controls; Jean must not invent supported values. */
export interface DevinConfigOption {
  id: string
  name: string
  category?: string
  type: string
  currentValue: string
  options: (
    | { value: string; name: string }
    | { name: string; options: { value: string; name: string }[] }
  )[]
}
