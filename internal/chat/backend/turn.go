package backend

import (
	"encoding/json"

	"github.com/coollabsio/jean/internal/chat/model"
)

// TurnRequest is one chat turn, as send_chat_message prepared it. The
// orchestrator resolves everything that needs sessions, preferences,
// projects, or Jean MCP; the backend maps the result to its CLI or API
// (effort names, flags, add-dirs, provider profiles).
//
// A "" string means Rust's None unless a field says otherwise.
type TurnRequest struct {
	SessionID  string
	WorktreeID string
	// WorkingDir is the checkout the agent runs in (Rust context.worktree_path).
	WorkingDir string
	RunID      string
	// InputFile holds the prompt as a stream-json user line
	// (store.WriteInputFile). Only Claude reads it: its detached CLI takes
	// stdin from the file.
	InputFile string
	// OutputFile is the run log JSONL (store.RunLogPath). The backend's CLI
	// or the backend itself appends provider output to it.
	OutputFile string
	// ResumeID is the backend's native conversation id from the session
	// (claude_session_id, codex_thread_id, opencode_session_id,
	// cursor_chat_id, pi/grok/kimi/devin/antigravity/muse session ids,
	// commandcode_session_id). "" starts a new conversation.
	ResumeID string
	// Message is the prompt the backend sends (message_for_backend: the
	// user's text with attachment markers, any hidden handoff prepended).
	// Backends that send images or text files read the markers with
	// store.ExtractImagePaths and store.ExtractTextFilePaths.
	Message string
	Model   string
	// ExecutionMode is "plan", "build", "yolo", "supervised", or "" (build).
	ExecutionMode string
	ThinkingLevel *model.ThinkingLevel
	// Effort is the session's effort level. Each backend maps it to its own
	// scale (Rust did this in the commands.rs arms: codex_reasoning_effort,
	// the OpenCode and Grok tables, pi_thinking_level, ...).
	Effort *model.EffortLevel
	// SystemPrompt is the complete system prompt for this backend, loaded
	// context included where the backend embeds it, "" for none. The
	// orchestrator assembles it per backend (language, sub-agent policy,
	// global and project prompts, linked projects, gh and embedded CLI
	// hints, recap, execution-mode instruction, loaded context). Claude
	// writes it to combined-contexts/<session>-combined.md for
	// --append-system-prompt-file; Codex sends it as developerInstructions;
	// the others pass it to their system-prompt option.
	SystemPrompt string
	// CustomProfileName is the Claude CLI profile, or the Codex custom
	// provider profile (preferences custom_codex_providers) by name.
	CustomProfileName string
	// MCPConfig is the MCP config JSON with Jean MCP merged in
	// (jean_mcp::merge_into_mcp_config). Set for Claude, Grok, Cursor, and
	// local Devin; the other backends get the frontend's config unchanged.
	MCPConfig string
	// JeanMCPEntry is the Jean MCP server entry (jean_mcp::build_jean_mcp_entry).
	// Muse passes it in session/start config.mcpServers. nil for the others.
	JeanMCPEntry json.RawMessage
	// AllowedTools is the frontend's allowed-tools list (Claude only). The
	// Claude backend adds WebFetch and WebSearch in plan mode itself.
	AllowedTools  []string
	ChromeEnabled bool // Claude only: --chrome
	Devin         DevinOptions
	// OnPID persists the pid of the spawned process on the run entry right
	// after spawn, before tailing, so crash recovery finds it (Rust
	// pid_callback). Backends with a process call it once; nil is allowed.
	OnPID func(pid int)
}

// DevinOptions are the session settings only Devin reads.
type DevinOptions struct {
	Location model.DevinLocation
	// ConfigOverrides are the session's Devin config values by config id
	// (set_session_devin_config).
	ConfigOverrides map[string]string
}

// TurnResult is what a finished turn hands back to send_chat_message (Rust
// UnifiedResponse). The backend fills every field it knows; the orchestrator
// persists it, finishes the run log, and emits chat:done for Claude, Codex,
// and Devin.
type TurnResult struct {
	Content string
	// ResumeID is the native conversation id to store for the next turn
	// ("" when the backend has none yet).
	ResumeID      string
	ToolCalls     []model.ToolCall
	ContentBlocks []model.ContentBlock
	Cancelled     bool
	// WaitingForPlan is true when the turn ended with a plan that waits for
	// approval. Each backend applies its own rule (Rust computed it in the
	// arms: Claude plan mode with content and no pending plan tool call,
	// OpenCode plan mode with content, Codex and Command Code from the
	// provider).
	WaitingForPlan bool
	// ErrorEmitted is true when the backend already emitted chat:error for
	// this turn.
	ErrorEmitted bool
	Usage        *model.UsageData
	// PID of the process the turn ran in, 0 when none (app-server and HTTP
	// backends). The orchestrator passes it to
	// registry.CleanupOwnedSessionRegistrations.
	PID int
}

// SteerRequest is text to inject into the live turn of a session.
type SteerRequest struct {
	WorktreeID string
	// WorktreePath is the worktree checkout. OpenCode needs it to find its
	// server; "" when the caller does not know it.
	WorktreePath string
	SessionID    string
	// Text is what the user typed, shown in chat:steered.
	Text string
	// Queued is the queued message being steered, nil for a direct steer.
	// Codex sends its attachments as turn input items
	// (codex_steer_input_from_queued_message).
	Queued json.RawMessage
}

// ResumeRequest is one resumable run found by resume_session. The
// orchestrator has taken the resume guard, checked that the session is not
// actively managed, and picked the backend: OpenCode when Run.OpencodeTurn
// is set, Codex when Run.CodexThreadID is set, else Run.Backend (Claude when
// unset).
type ResumeRequest struct {
	SessionID  string
	WorktreeID string
	Run        model.RunEntry
	// OutputFile is the run log JSONL (<session dir>/<run id>.jsonl).
	OutputFile string
	// Done must be called exactly once when the resumed run ends, on every
	// exit (Rust delegation::ReportRunEnd guard). Never nil.
	Done func()
}

// ResumeOutcome tells resume_session what happened to one run.
type ResumeOutcome int

const (
	// ResumeStarted: the backend marked the run Running and tails it in the
	// background. It calls Done when the run ends.
	ResumeStarted ResumeOutcome = iota
	// ResumeSkipped: the run cannot be resumed (no pid, process gone). The
	// backend did not change it and will not call Done; resume_session goes
	// on with the next run.
	ResumeSkipped
	// ResumeRefused: registering the run failed because another send owns
	// the session. resume_session stops and answers resumed=false. Done is
	// not called.
	ResumeRefused
)
