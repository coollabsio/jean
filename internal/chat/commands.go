package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/naming"
	"github.com/coollabsio/jean/internal/chat/queue"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// The chat-send commands, including their cache invalidations.

func init() {
	backend.SetSender(sendChatMessage)

	core.CommandRequired("send_chat_message", []string{"session_id", "worktree_id", "worktree_path", "message"},
		func(ctx context.Context, rt *core.Runtime, a sendArgs) (json.RawMessage, error) {
			if !validSessionID(a.SessionID) {
				return nil, invalidSessionID(a.SessionID)
			}
			message, err := sendChatMessage(ctx, rt, a.request())
			if err != nil {
				return nil, err
			}
			return compact(message, nil)
		})
	core.CommandRequired("cancel_chat_message", []string{"session_id", "worktree_id"},
		func(_ context.Context, rt *core.Runtime, a struct {
			SessionID  string `json:"sessionId"`
			WorktreeID string `json:"worktreeId"`
		}) (bool, error) {
			if !validSessionID(a.SessionID) {
				return false, invalidSessionID(a.SessionID)
			}
			return cancelChatMessage(rt, a.SessionID, a.WorktreeID)
		})
	core.CommandRequired("clear_session_history", []string{"worktree_id", "worktree_path", "session_id"},
		func(_ context.Context, rt *core.Runtime, a sessionArgs) (any, error) {
			if !validSessionID(a.SessionID) {
				return nil, invalidSessionID(a.SessionID)
			}
			if err := clearSessionHistory(rt, a.WorktreeID, a.SessionID); err != nil {
				return nil, err
			}
			rt.EmitCacheInvalidation("sessions")
			return nil, nil
		})
	// No cache invalidation: every caller also runs update_session_state,
	// which emits its own. Emitting here raced with it and reverted the other
	// client to plan mode.
	core.CommandRequired("mark_plan_approved", []string{"session_id", "worktree_id", "worktree_path", "message_id"},
		func(_ context.Context, rt *core.Runtime, a struct {
			sessionArgs
			MessageID string `json:"messageId"`
		}) (any, error) {
			return nil, markPlanApproved(rt, a.WorktreeID, a.SessionID, a.MessageID)
		})
	core.CommandRequired("save_cancelled_message", []string{"session_id", "worktree_id", "worktree_path", "content"},
		func(_ context.Context, rt *core.Runtime, a struct {
			sessionArgs
			Content       string               `json:"content"`
			ToolCalls     []model.ToolCall     `json:"toolCalls"`
			ContentBlocks []model.ContentBlock `json:"contentBlocks"`
		}) (any, error) {
			if !validSessionID(a.SessionID) {
				return nil, invalidSessionID(a.SessionID)
			}
			if err := saveCancelledMessage(rt, a.SessionID, a.Content, a.ToolCalls, a.ContentBlocks); err != nil {
				return nil, err
			}
			rt.EmitCacheInvalidation("sessions")
			return nil, nil
		})
	core.CommandRequired("has_running_sessions", nil, func(context.Context, *core.Runtime, struct{}) (bool, error) {
		return len(registry.RunningSessions()) > 0, nil
	})
	core.CommandRequired("resume_session", []string{"session_id", "worktree_id"},
		func(ctx context.Context, rt *core.Runtime, a struct {
			SessionID  string `json:"sessionId"`
			WorktreeID string `json:"worktreeId"`
		}) (json.RawMessage, error) {
			if !validSessionID(a.SessionID) {
				return nil, invalidSessionID(a.SessionID)
			}
			return compact(resumeSession(ctx, rt, a.SessionID, a.WorktreeID))
		})
	core.CommandRequired("check_resumable_sessions", nil, func(_ context.Context, rt *core.Runtime, _ struct{}) (json.RawMessage, error) {
		return compact(checkResumableSessions(rt))
	})
}

type sessionArgs struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
	SessionID    string `json:"sessionId"`
}

// sendArgs are send_chat_message's arguments.
type sendArgs struct {
	SessionID               string             `json:"sessionId"`
	WorktreeID              string             `json:"worktreeId"`
	WorktreePath            string             `json:"worktreePath"`
	Message                 string             `json:"message"`
	Model                   *string            `json:"model"`
	ThinkingLevel           *string            `json:"thinkingLevel"`
	ParallelExecutionPrompt *string            `json:"parallelExecutionPrompt"`
	ExecutionMode           *string            `json:"executionMode"`
	AILanguage              *string            `json:"aiLanguage"`
	AllowedTools            []string           `json:"allowedTools"`
	EffortLevel             *model.EffortLevel `json:"effortLevel"`
	MCPConfig               *string            `json:"mcpConfig"`
	DefaultMCPConfig        bool               `json:"defaultMcpConfig"`
	ChromeEnabled           *bool              `json:"chromeEnabled"`
	CustomProfileName       *string            `json:"customProfileName"`
	Backend                 *string            `json:"backend"`
	IncludeRecap            *bool              `json:"includeRecap"`
	Delegated               bool               `json:"delegated"`
}

// request maps the raw thinking level. Older frontends send Codex effort
// values as the thinking level: they become the effort (unless one was
// given) with thinking off. "adaptive" also means adaptive effort.
func (a sendArgs) request() backend.SendRequest {
	effort := a.EffortLevel
	var thinking *model.ThinkingLevel
	if a.ThinkingLevel != nil {
		level := model.ThinkingLevel(*a.ThinkingLevel)
		switch raw := *a.ThinkingLevel; raw {
		case "adaptive":
			if effort == nil {
				effort = core.Ptr(model.EffortAdaptive)
			}
		case "low", "minimal", "medium", "high", "xhigh", "max", "ultracode":
			if effort == nil {
				effort = core.Ptr(model.EffortLevel(raw))
			}
			level = model.ThinkingOff
		}
		thinking = &level
	}
	return backend.SendRequest{
		SessionID: a.SessionID, WorktreeID: a.WorktreeID, WorktreePath: a.WorktreePath,
		Message: a.Message, Model: a.Model, ExecutionMode: a.ExecutionMode,
		ThinkingLevel: thinking, EffortLevel: effort,
		ParallelExecutionPrompt: a.ParallelExecutionPrompt, AILanguage: a.AILanguage,
		AllowedTools: a.AllowedTools, MCPConfig: a.MCPConfig, DefaultMCPConfig: a.DefaultMCPConfig, ChromeEnabled: a.ChromeEnabled,
		CustomProfileName: a.CustomProfileName, Backend: a.Backend, IncludeRecap: a.IncludeRecap,
		Delegated: a.Delegated,
	}
}

// childStops tracks the background stops of a lead's children.
var childStops sync.WaitGroup

// cancelChatMessage stops the session's running request; false when none
// ran. With no live process, runs that metadata still shows as running
// (after a Jean crash) are finished so the session stops looking busy.
//
// Stopping a lead stops its working children too. Not when prompts are
// queued: "send now" cancels the run only to start the next prompt.
func cancelChatMessage(rt *core.Runtime, sessionID, worktreeID string) (bool, error) {
	if m, err := store.LoadMetadata(rt, sessionID); err == nil && m != nil && len(m.QueuedMessages) == 0 {
		// In the background: finding the children reads every session.
		childStops.Go(func() {
			if err := queue.CancelChildren(rt, sessionID); err != nil {
				log.Printf("[Delegation] stopping the children of %s failed: %v", sessionID, err)
			}
		})
	}
	if !registry.IsSessionActivelyManaged(sessionID) {
		log.Printf("Ignoring cancel request for idle session: %s (no active send/process)", sessionID)
		registry.CleanupSessionRegistrations(sessionID)
		finished, err := store.FinishOrphanedRuns(rt, sessionID)
		switch {
		case err != nil:
			log.Printf("Failed to finish orphaned runs for %s: %v", sessionID, err)
		case finished:
			registry.EmitCancelledEvent(rt, sessionID, worktreeID)
		}
		return false, nil
	}
	cancelled, err := registry.CancelProcess(rt, sessionID, worktreeID)
	if err != nil {
		return false, err
	}
	if cancelled {
		// Free the send slot now, so a follow-up prompt is not rejected
		// while the cancelled worker tears down (#329).
		registry.ReleaseActiveSend(sessionID)
	}
	return cancelled, nil
}

// clearSessionHistory deletes the session's runs and starts a fresh
// conversation on every backend, keeping the selected model, levels and
// provider. A fresh context gets the default name back, so auto-naming runs
// again on the next first message.
func clearSessionHistory(rt *core.Runtime, worktreeID, sessionID string) error {
	if registry.IsSessionActivelyManaged(sessionID) {
		return fmt.Errorf("Cannot clear context while the session is running")
	}
	if err := store.ClearSessionHistory(rt, sessionID); err != nil {
		log.Printf("Failed to delete session data: %v", err)
	}
	store.CleanupCombinedContextFiles(rt, sessionID)

	var renamed *naming.SessionNameResult
	err := store.WithSessionsMut(rt, worktreeID, func(w *model.WorktreeSessions) error {
		position := -1
		for i := range w.Sessions {
			if w.Sessions[i].ID == sessionID {
				position = i
				break
			}
		}
		if position < 0 {
			return fmt.Errorf("Session not found: %s", sessionID)
		}
		s := &w.Sessions[position]
		s.Messages = []model.ChatMessage{}
		for _, b := range model.Backends {
			clearResumeID(s, b)
		}
		s.MessageCount = core.Ptr(uint32(0))
		s.SessionNamingCompleted = false
		if name := fmt.Sprintf("Session %d", position+1); name != s.Name {
			renamed = &naming.SessionNameResult{SessionID: sessionID, WorktreeID: worktreeID, OldName: s.Name, NewName: name}
			s.Name = name
		}
		return nil
	})
	if err != nil {
		return err
	}
	if renamed != nil {
		emit(rt, "session-renamed", renamed)
	}
	return nil
}

func clearResumeID(s *model.Session, b model.Backend) {
	switch b {
	case model.BackendClaude:
		s.ClaudeSessionID = nil
	case model.BackendCodex:
		s.CodexThreadID = nil
	case model.BackendOpencode:
		s.OpencodeSessionID = nil
	case model.BackendCursor:
		s.CursorChatID = nil
	case model.BackendPi:
		s.PiSessionID = nil
	case model.BackendCommandcode:
		s.CommandcodeSessionID = nil
	case model.BackendGrok:
		s.GrokSessionID = nil
	case model.BackendKimi:
		s.KimiSessionID = nil
	case model.BackendDevin:
		s.DevinSessionID = nil
	case model.BackendAntigravity:
		s.AntigravitySessionID = nil
	case model.BackendMuse:
		s.MuseSessionID = nil
	case model.BackendKiro:
		s.KiroSessionID = nil
	case model.BackendCopilot:
		s.CopilotSessionID = nil
	}
}

// markPlanApproved records the plan message as approved (history loading
// sets plan_approved from this list) and clears the waiting state.
func markPlanApproved(rt *core.Runtime, worktreeID, sessionID, messageID string) error {
	return store.WithSessionsMut(rt, worktreeID, func(w *model.WorktreeSessions) error {
		s := w.FindSession(sessionID)
		if s == nil {
			return fmt.Errorf("Session not found: %s", sessionID)
		}
		approved := false
		for _, id := range s.ApprovedPlanMessageIDs {
			approved = approved || id == messageID
		}
		if !approved {
			s.ApprovedPlanMessageIDs = append(s.ApprovedPlanMessageIDs, messageID)
		}
		s.WaitingForInput = false
		s.PendingPlanMessageID = nil
		s.WaitingForInputType = nil
		return nil
	})
}

// saveCancelledMessage persists the partial content of a cancelled reply,
// so it survives a reload before the send has finished writing.
func saveCancelledMessage(rt *core.Runtime, sessionID, content string, toolCalls []model.ToolCall, blocks []model.ContentBlock) error {
	if content == "" && len(toolCalls) == 0 && len(blocks) == 0 {
		return nil
	}
	return store.PersistPartialCancelledContent(rt, sessionID, content, toolCalls, blocks)
}

// compact encodes a result as JSON without HTML escaping.
func compact[T any](v T, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	data, err := model.MarshalCompact(v)
	if err != nil {
		return nil, fmt.Errorf("Serialization error: %w", err)
	}
	return data, nil
}

// validSessionID: the id is joined into sessions/data/<id>, so an id such
// as "../x" would reach (and clear_session_history would delete)
// directories outside the data dir.
func validSessionID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00")
}

func invalidSessionID(id string) error {
	return fmt.Errorf("Invalid session id: %s", id)
}
