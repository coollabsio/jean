package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// The Codex approval and goal commands.

func init() {
	core.CommandRequired("approve_codex_command", []string{"session_id", "rpc_id", "decision"}, approveCodexCommand)
	core.CommandRequired("respond_codex_command_approval", []string{"session_id", "rpc_id", "response"}, respondCodexCommandApproval)
	core.CommandRequired("respond_codex_file_change_approval", []string{"session_id", "rpc_id", "decision"}, respondCodexFileChangeApproval)
	core.CommandRequired("respond_codex_permissions_request", []string{"session_id", "rpc_id", "permissions"}, respondCodexPermissionsRequest)
	core.CommandRequired("respond_codex_user_input_request", []string{"session_id", "rpc_id", "answers"}, respondCodexUserInputRequest)
	core.CommandRequired("respond_codex_mcp_elicitation", []string{"session_id", "rpc_id", "action"}, respondCodexMCPElicitation)
	core.CommandRequired("respond_codex_dynamic_tool_call", []string{"session_id", "rpc_id", "success", "content_items"}, respondCodexDynamicToolCall)
	core.CommandRequired("codex_goal_set", []string{"worktree_id", "worktree_path", "session_id", "objective"}, codexGoalSet)
	core.CommandRequired("codex_goal_get", []string{"worktree_id", "worktree_path", "session_id"}, codexGoalGet)
	core.CommandRequired("codex_goal_clear", []string{"worktree_id", "worktree_path", "session_id"}, codexGoalClear)
}

type rpcArgs struct {
	SessionID string `json:"sessionId"`
	RPCID     uint64 `json:"rpcId"`
}

// rawJSON decodes an argument for SendResponse so it is re-encoded with
// sorted keys and exact numbers (jv.Marshal).
func rawJSON(raw json.RawMessage) any {
	v, err := jv.Decode(raw)
	if err != nil {
		return nil
	}
	return v
}

// answer sends the response to a saved live request of the session and
// removes it. A request that is not saved (answered elsewhere, or from an
// ended run or an earlier app-server) is not sent: its id can belong to
// another session's request now.
func answer(rt *core.Runtime, a rpcArgs, result any) error {
	var found bool
	err := store.WithExistingMetadataMut(rt, a.SessionID, func(m *model.SessionMetadata) {
		if found = m.HasCodexRequest(a.RPCID); found {
			m.RemoveCodexRequest(a.RPCID)
		}
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("Codex request %d is no longer waiting", a.RPCID)
	}
	return server.SendResponse(a.RPCID, result)
}

type decisionArgs struct {
	rpcArgs
	Decision string `json:"decision"`
}

// approveCodexCommand is the legacy wrapper of respond_codex_command_approval.
func approveCodexCommand(_ context.Context, rt *core.Runtime, a decisionArgs) (any, error) {
	if a.Decision == "acceptForSession" {
		registry.SetCodexYoloAutoApprove(a.SessionID, true)
	}
	return nil, answer(rt, a.rpcArgs, map[string]any{"decision": a.Decision})
}

type commandApprovalArgs struct {
	rpcArgs
	Response json.RawMessage `json:"response"`
}

// respondCodexCommandApproval offers the response to Devin first (its
// permission prompts reuse the Codex approval card), then sends it to Codex.
func respondCodexCommandApproval(_ context.Context, rt *core.Runtime, a commandApprovalArgs) (any, error) {
	if devin, err := backend.Capability[backend.CodexApprovalResponder](model.BackendDevin); err == nil {
		handled, err := devin.RespondCodexApproval(rt, a.SessionID, a.RPCID, a.Response)
		if handled {
			return nil, err
		}
	}
	response, promote := backend.PrepareCodexCommandApprovalResponse(a.Response)
	if promote {
		registry.SetCodexYoloAutoApprove(a.SessionID, true)
	}
	return nil, answer(rt, a.rpcArgs, rawJSON(response))
}

func respondCodexFileChangeApproval(_ context.Context, _ *core.Runtime, a decisionArgs) (any, error) {
	return nil, server.SendResponse(a.RPCID, map[string]any{"decision": a.Decision})
}

type permissionsArgs struct {
	rpcArgs
	Permissions json.RawMessage `json:"permissions"`
	Scope       *string         `json:"scope"`
}

func respondCodexPermissionsRequest(_ context.Context, rt *core.Runtime, a permissionsArgs) (any, error) {
	payload := map[string]any{"permissions": rawJSON(a.Permissions)}
	if a.Scope != nil {
		payload["scope"] = *a.Scope
	}
	return nil, answer(rt, a.rpcArgs, payload)
}

type userInputArgs struct {
	rpcArgs
	Answers map[string]json.RawMessage `json:"answers"`
}

func respondCodexUserInputRequest(_ context.Context, rt *core.Runtime, a userInputArgs) (any, error) {
	answers := make(map[string]any, len(a.Answers))
	for key, value := range a.Answers {
		answers[key] = rawJSON(value)
	}
	return nil, answer(rt, a.rpcArgs, map[string]any{"answers": answers})
}

type elicitationArgs struct {
	rpcArgs
	Action  string          `json:"action"`
	Content json.RawMessage `json:"content"`
	Meta    json.RawMessage `json:"meta"`
}

func respondCodexMCPElicitation(_ context.Context, _ *core.Runtime, a elicitationArgs) (any, error) {
	payload := map[string]any{"action": a.Action}
	// Absent and null both mean no content.
	if len(a.Content) > 0 && string(a.Content) != "null" {
		payload["content"] = rawJSON(a.Content)
	}
	if len(a.Meta) > 0 && string(a.Meta) != "null" {
		payload["_meta"] = rawJSON(a.Meta)
	}
	return nil, server.SendResponse(a.RPCID, payload)
}

type dynamicToolCallArgs struct {
	rpcArgs
	Success      bool              `json:"success"`
	ContentItems []json.RawMessage `json:"contentItems"`
}

func respondCodexDynamicToolCall(_ context.Context, rt *core.Runtime, a dynamicToolCallArgs) (any, error) {
	items := make([]any, len(a.ContentItems))
	for i, item := range a.ContentItems {
		items[i] = rawJSON(item)
	}
	return nil, answer(rt, a.rpcArgs, map[string]any{"success": a.Success, "contentItems": items})
}

// --- Goals ------------------------------------------------------------------

type goalArgs struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
	SessionID    string `json:"sessionId"`
	Objective    string `json:"objective"`
}

func codexGoalSet(_ context.Context, rt *core.Runtime, a goalArgs) (any, error) {
	trimmed := strings.TrimSpace(a.Objective)
	if trimmed == "" {
		return nil, errors.New("Goal objective cannot be empty")
	}
	threadID, err := codexThreadIDForSession(rt, a.WorktreeID, a.SessionID)
	if err != nil {
		return nil, err
	}
	if threadID != "" {
		if err := server.EnsureRunning(rt); err != nil {
			return nil, err
		}
		_, err := server.SendRequest("thread/goal/set", codexGoalSetParams(threadID, trimmed))
		server.ReleaseUsage()
		if err != nil {
			return nil, err
		}
	}
	return nil, backend.PersistCodexGoal(rt, a.WorktreeID, a.SessionID, &trimmed)
}

func codexGoalGet(_ context.Context, rt *core.Runtime, a goalArgs) (*string, error) {
	threadID, err := codexThreadIDForSession(rt, a.WorktreeID, a.SessionID)
	if err != nil {
		return nil, err
	}
	var goal *string
	if threadID != "" {
		if err := server.EnsureRunning(rt); err != nil {
			return nil, err
		}
		response, err := server.SendRequest("thread/goal/get", map[string]any{"threadId": threadID})
		server.ReleaseUsage()
		if err != nil {
			return nil, err
		}
		goal = extractCodexGoalObjective(response)
	} else {
		sessions, err := store.LoadSessions(rt, a.WorktreeID)
		if err != nil {
			return nil, err
		}
		if session := sessions.FindSession(a.SessionID); session != nil && session.CodexGoal != nil {
			value := *session.CodexGoal
			goal = &value
		}
	}
	if err := backend.PersistCodexGoal(rt, a.WorktreeID, a.SessionID, goal); err != nil {
		return nil, err
	}
	return goal, nil
}

func codexGoalClear(_ context.Context, rt *core.Runtime, a goalArgs) (any, error) {
	threadID, err := codexThreadIDForSession(rt, a.WorktreeID, a.SessionID)
	if err != nil {
		return nil, err
	}
	if threadID != "" {
		if err := server.EnsureRunning(rt); err != nil {
			return nil, err
		}
		_, err := server.SendRequest("thread/goal/clear", map[string]any{"threadId": threadID})
		server.ReleaseUsage()
		if err != nil {
			return nil, err
		}
	}
	return nil, backend.PersistCodexGoal(rt, a.WorktreeID, a.SessionID, nil)
}

// codexThreadIDForSession returns the session's Codex thread id, or "" when
// no thread started yet or the session is a Claude session (Claude owns its
// goal; Jean only keeps the banner).
func codexThreadIDForSession(rt *core.Runtime, worktreeID, sessionID string) (string, error) {
	var threadID string
	err := store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		session := sessions.FindSession(sessionID)
		if session == nil {
			return fmt.Errorf("Session not found: %s", sessionID)
		}
		switch session.Backend {
		case model.BackendCodex:
			if session.CodexThreadID != nil {
				threadID = *session.CodexThreadID
			}
			return nil
		case model.BackendClaude:
			return nil
		default:
			return errors.New("/goal is only available on Codex and Claude sessions")
		}
	})
	return threadID, err
}

// flushPendingCodexGoal sends a goal the user set before the thread existed
// to the app-server once the thread starts.
func flushPendingCodexGoal(rt *core.Runtime, sessionID, threadID string) {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil || metadata.CodexGoal == nil {
		return
	}
	if _, err := server.SendRequest("thread/goal/set", codexGoalSetParams(threadID, *metadata.CodexGoal)); err != nil {
		log.Printf("Failed to flush buffered codex goal: %v", err)
	}
}

// codexGoalSetParams keeps the app-server goal paused: an active native
// goal runs autonomous turns Jean cannot track or cancel, so Jean sends the
// goal as a normal managed turn instead.
func codexGoalSetParams(threadID, objective string) map[string]any {
	return map[string]any{"threadId": threadID, "objective": objective, "status": "paused"}
}

// extractCodexGoalObjective reads goal.objective from a thread/goal/get
// response.
func extractCodexGoalObjective(response any) *string {
	if objective, ok := jv.AsStr(jv.Path(response, "goal", "objective")); ok {
		return &objective
	}
	return nil
}
