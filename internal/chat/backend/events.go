package backend

import (
	"log"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Chat events shared by the backends and the orchestrator. Names and payloads
// match what earlier Jean versions sent byte for byte, so clients decode them
// unchanged (see testdata/events.golden).
// Events used by one backend only (Claude's chat:tool_event, chat:compacted,
// chat:api-retry, chat:subagent_usage; OpenCode's
// chat:backend_retry and permission events; ACP and Devin permission events)
// stay in that backend's package.
const (
	EventChunk      = "chat:chunk"
	EventToolUse    = "chat:tool_use"
	EventToolBlock  = "chat:tool_block"
	EventToolResult = "chat:tool_result"
	EventThinking   = "chat:thinking"
	EventDone       = "chat:done"
	EventError      = "chat:error"
	EventCancelled  = "chat:cancelled"
	EventUserTurn   = "chat:user-turn"
	EventSteered    = "chat:steered"
	EventCompacting = "chat:compacting"
	EventCodexGoal  = "chat:codex_goal"
	// EventPermissionDenied carries model.PermissionDeniedEvent (Claude
	// denials and live permission requests).
	EventPermissionDenied = "chat:permission_denied"
)

// ChunkEvent is chat:chunk, streamed assistant text (every backend; Grok's
// has no run_id).
type ChunkEvent struct {
	SessionID  string  `json:"session_id"`
	WorktreeID string  `json:"worktree_id"`
	Content    string  `json:"content"`
	RunID      *string `json:"run_id,omitempty"`
}

// ToolUseEvent is chat:tool_use.
type ToolUseEvent struct {
	SessionID  string      `json:"session_id"`
	WorktreeID string      `json:"worktree_id"`
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Input      model.Value `json:"input"`
	// ParentToolUseID attributes sub-agent tool calls.
	ParentToolUseID *string `json:"parent_tool_use_id,omitempty"`
}

// ToolBlockEvent is chat:tool_block: where a tool call sits in the content
// stream.
type ToolBlockEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	ToolCallID string `json:"tool_call_id"`
}

// ThinkingEvent is chat:thinking.
type ThinkingEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	Content    string `json:"content"`
}

// ToolResultEvent is chat:tool_result (only Claude sets is_error).
type ToolResultEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	ToolUseID  string `json:"tool_use_id"`
	Output     string `json:"output"`
	IsError    *bool  `json:"is_error,omitempty"`
	// FullOutputLength is set when Output is a preview; the client loads
	// the rest with get_tool_call_output.
	FullOutputLength *int `json:"full_output_length,omitempty"`
}

// ErrorEvent is chat:error.
type ErrorEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	Error      string `json:"error"`
}

// DoneEvent is the chat:done a backend emits when its turn ends. Some
// senders write the same three keys in sorted order; clients parse the
// JSON, so the key order is not observable.
type DoneEvent struct {
	SessionID      string `json:"session_id"`
	WorktreeID     string `json:"worktree_id"`
	WaitingForPlan bool   `json:"waiting_for_plan"`
}

// RunDoneEvent is the chat:done send_chat_message emits for Claude, Codex,
// and Devin after the run log and session state are final. The keys are in
// sorted order; status_version is null when the metadata could not be read.
type RunDoneEvent struct {
	RunID          string  `json:"run_id"`
	SessionID      string  `json:"session_id"`
	StatusVersion  *uint64 `json:"status_version"`
	WaitingForPlan bool    `json:"waiting_for_plan"`
	WorktreeID     string  `json:"worktree_id"`
}

// CancelledEvent is chat:cancelled, sent as soon as a turn is stopped and
// before the run log is final.
type CancelledEvent struct {
	SessionID   string  `json:"session_id"`
	WorktreeID  string  `json:"worktree_id"`
	EmittedAtMs uint64  `json:"emitted_at_ms"`
	RunID       *string `json:"run_id,omitempty"`
	// StatusVersion is the session run-state version when known.
	StatusVersion *uint64 `json:"status_version,omitempty"`
}

// UserTurnEvent is chat:user-turn, the final word on a finished send:
// whether the prompt stayed in history.
type UserTurnEvent struct {
	SessionID     string                `json:"session_id"`
	WorktreeID    string                `json:"worktree_id"`
	RunID         string                `json:"run_id"`
	UserMessageID string                `json:"user_message_id"`
	UserTurn      model.UserTurnOutcome `json:"user_turn"`
	RestoreDraft  bool                  `json:"restore_draft"`
	Failed        bool                  `json:"failed"`
	EmittedAtMs   uint64                `json:"emitted_at_ms"`
	StatusVersion uint64                `json:"status_version"`
}

// SteeredEvent is chat:steered: text the live turn accepted. The keys are in
// sorted order.
type SteeredEvent struct {
	SessionID  string `json:"session_id"`
	Text       string `json:"text"`
	WorktreeID string `json:"worktree_id"`
}

// CompactingEvent is chat:compacting: the backend started (Active) or ended
// the compaction of its context.
type CompactingEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	Active     bool   `json:"active"`
}

// CodexGoalEvent is chat:codex_goal: the session's goal banner changed
// (nil goal: cleared).
type CodexGoalEvent struct {
	SessionID  string  `json:"session_id"`
	WorktreeID string  `json:"worktree_id"`
	Goal       *string `json:"goal"`
}

// Events emits the shared chat events of one session.
type Events struct {
	rt         *core.Runtime
	sessionID  string
	worktreeID string
}

// NewEvents returns the emitter for a session.
func NewEvents(rt *core.Runtime, sessionID, worktreeID string) Events {
	return Events{rt: rt, sessionID: sessionID, worktreeID: worktreeID}
}

// Chunk emits chat:chunk. runID "" omits run_id.
func (e Events) Chunk(content, runID string) {
	store.RecordLiveText(e.sessionID, runID, content)
	e.emit(EventChunk, ChunkEvent{SessionID: e.sessionID, WorktreeID: e.worktreeID, Content: content, RunID: core.OptionalString(runID)})
}

// ToolUse emits chat:tool_use. parentToolUseID "" omits the field.
func (e Events) ToolUse(id, name string, input model.Value, parentToolUseID string) {
	store.RecordLiveToolUse(e.sessionID, model.ToolCall{ID: id, Name: name, Input: input, ParentToolUseID: core.OptionalString(parentToolUseID)})
	e.emit(EventToolUse, ToolUseEvent{
		SessionID: e.sessionID, WorktreeID: e.worktreeID,
		ID: id, Name: name, Input: input, ParentToolUseID: core.OptionalString(parentToolUseID),
	})
}

// ToolBlock emits chat:tool_block.
func (e Events) ToolBlock(toolCallID string) {
	store.RecordLiveToolBlock(e.sessionID, toolCallID)
	e.emit(EventToolBlock, ToolBlockEvent{SessionID: e.sessionID, WorktreeID: e.worktreeID, ToolCallID: toolCallID})
}

// ToolResult emits chat:tool_result. isError nil omits the field. A long
// output is capped (model.CapToolOutput), as on history load. The event
// carries only a preview of a long text output (model.PreviewToolOutput):
// the client loads the rest when the user opens the call, so a run with
// many shell commands streams little data. The live reply keeps the capped
// output for that load.
func (e Events) ToolResult(toolUseID, output string, isError *bool) {
	output = model.CapToolOutput(output)
	store.RecordLiveToolResult(e.sessionID, toolUseID, output, isError)
	var name string
	if call, ok := store.LiveToolCall(e.sessionID, toolUseID); ok {
		name = call.Name
	}
	preview, full := model.PreviewToolOutput(name, output)
	e.emit(EventToolResult, ToolResultEvent{
		SessionID: e.sessionID, WorktreeID: e.worktreeID,
		ToolUseID: toolUseID, Output: preview, IsError: isError,
		FullOutputLength: full,
	})
}

// Thinking emits chat:thinking.
func (e Events) Thinking(content string) {
	store.RecordLiveThinking(e.sessionID, content)
	e.emit(EventThinking, ThinkingEvent{SessionID: e.sessionID, WorktreeID: e.worktreeID, Content: content})
}

// Done emits a backend's chat:done. The plan-mode answer of a read-only child
// is its result and waits for nobody.
func (e Events) Done(waitingForPlan bool) {
	waitingForPlan = waitingForPlan && !store.IsReadOnlyChild(e.rt, e.sessionID)
	e.emit(EventDone, DoneEvent{SessionID: e.sessionID, WorktreeID: e.worktreeID, WaitingForPlan: waitingForPlan})
}

// Error emits chat:error.
func (e Events) Error(message string) {
	e.emit(EventError, ErrorEvent{SessionID: e.sessionID, WorktreeID: e.worktreeID, Error: message})
}

// Cancelled emits chat:cancelled stamped with the current time.
func (e Events) Cancelled(runID *string, statusVersion *uint64) {
	e.emit(EventCancelled, CancelledEvent{
		SessionID: e.sessionID, WorktreeID: e.worktreeID,
		EmittedAtMs: uint64(time.Now().UnixMilli()), RunID: runID, StatusVersion: statusVersion,
	})
}

// Steered emits chat:steered.
func (e Events) Steered(text string) {
	e.emit(EventSteered, SteeredEvent{SessionID: e.sessionID, Text: text, WorktreeID: e.worktreeID})
}

// Compacting emits chat:compacting.
func (e Events) Compacting(active bool) {
	e.emit(EventCompacting, CompactingEvent{SessionID: e.sessionID, WorktreeID: e.worktreeID, Active: active})
}

func (e Events) emit(event string, payload any) {
	if err := e.rt.Emit(event, payload); err != nil {
		log.Printf("Failed to emit %s event: %v", event, err)
	}
}

// PersistCodexGoal stores the session's goal banner (nil clears it) and
// emits chat:codex_goal. The Codex backend calls it on thread/goal/updated
// and /cleared; the orchestrator clears it after a Claude /goal run.
func PersistCodexGoal(rt *core.Runtime, worktreeID, sessionID string, goal *string) error {
	err := store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		if session := sessions.FindSession(sessionID); session != nil {
			session.CodexGoal = goal
		}
		return nil
	})
	if err != nil {
		return err
	}
	NewEvents(rt, sessionID, worktreeID).emit(EventCodexGoal, CodexGoalEvent{SessionID: sessionID, WorktreeID: worktreeID, Goal: goal})
	return nil
}
