package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	clicodex "github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/cli/glab"
	"github.com/coollabsio/jean/internal/cli/tea"
	"github.com/coollabsio/jean/internal/core"
)

// Approval request events shown by the Codex approval UI.
const (
	eventCommandApprovalRequest  = "chat:codex_command_approval_request"
	eventPermissionRequest       = "chat:codex_permission_request"
	eventUserInputRequest        = "chat:codex_user_input_request"
	eventDynamicToolCallRequest  = "chat:codex_dynamic_tool_call_request"
	connectionLostToCodexMessage = "Lost connection to Codex server"
)

// shouldAutoApproveCommands reports whether command and permission prompts
// are accepted without asking: the turn started in yolo, the user chose
// Approve (yolo) or acceptForSession mid-turn, or the session's mode is now
// yolo. A running turn's sandbox cannot change, so Jean accepts the
// residual prompts itself (issue #328).
func shouldAutoApproveCommands(rt *core.Runtime, sessionID string, isYoloMode bool) bool {
	if isYoloMode || registry.IsCodexYoloAutoApprove(sessionID) {
		return true
	}
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err == nil && metadata != nil && metadata.SelectedExecutionMode != nil && *metadata.SelectedExecutionMode == "yolo" {
		registry.SetCodexYoloAutoApprove(sessionID, true)
		return true
	}
	return false
}

func optStr(v any, key string) *string {
	if s, ok := jv.Str(v, key); ok {
		return &s
	}
	return nil
}

// decodeAs decodes value as T: ok is false when the value is absent or does
// not decode as T.
func decodeAs[T any](value any, present bool) (T, bool) {
	var out T
	if !present || value == nil {
		return out, false
	}
	if err := json.Unmarshal([]byte(jv.Marshal(value)), &out); err != nil {
		return out, false
	}
	return out, true
}

// handleApprovalRequest answers or forwards a server request the turn loop
// received: plan mode declines writes, build accepts file changes and
// embedded CLI commands, yolo accepts everything, the rest goes to the UI.
func handleApprovalRequest(rt *core.Runtime, sessionID, worktreeID string, rpcID uint64, method string, params any, _, isPlanMode, isYoloMode bool) {
	events := backend.NewEvents(rt, sessionID, worktreeID)
	respond := func(result any, what string) {
		if err := server.SendResponse(rpcID, result); err != nil {
			log.Printf("Failed to %s (rpc_id=%d): %v", what, rpcID, err)
			events.Error(connectionLostToCodexMessage)
		}
	}
	emit := func(event string, payload any) {
		if err := rt.Emit(event, payload); err != nil {
			log.Printf("Failed to emit %s: %v", event, err)
		}
	}

	switch method {
	case "item/fileChange/requestApproval":
		if isPlanMode {
			// The sandbox alone is not reliable: decline writes in plan mode.
			respond(map[string]any{"decision": "decline"}, "deny file change in plan mode")
		} else {
			respond(map[string]any{"decision": "accept"}, "auto-accept file change")
		}

	case "item/commandExecution/requestApproval":
		command := jv.StrOr(params, "command", "")
		if isPlanMode {
			respond(map[string]any{"decision": "decline"}, "deny command approval in plan mode")
			return
		}
		// Embedded CLIs are pre-approved (Claude's --allowedTools); gh, glab
		// and tea only when installed.
		ghApproved, glabApproved, teaApproved := false, false, false
		if path, ok := gh.ResolveAvailableBinary(rt); ok {
			ghApproved = strings.Contains(command, path) || strings.Contains(command, "gh-cli/gh")
		}
		if path, ok := glab.ResolveAvailableBinary(rt); ok {
			glabApproved = strings.Contains(command, path) || strings.Contains(command, "glab-cli/glab")
		}
		if path, ok := tea.ResolveAvailableBinary(rt); ok {
			// A bare "tea" path would match words such as "instead".
			teaApproved = (strings.ContainsAny(path, `/\`) && strings.Contains(command, path)) ||
				strings.Contains(command, "tea-cli/tea")
		}
		if ghApproved || glabApproved || teaApproved || strings.Contains(command, "claude-cli/claude") {
			respond(map[string]any{"decision": "accept"}, "auto-accept CLI command")
			return
		}
		// Yolo also accepts "command failed; retry without sandbox?" prompts.
		if shouldAutoApproveCommands(rt, sessionID, isYoloMode) {
			// acceptForSession caches similar prompts for the thread.
			respond(map[string]any{"decision": "acceptForSession"}, "auto-accept command approval in yolo mode")
			return
		}
		request := model.CodexCommandApprovalRequest{
			RPCID:      rpcID,
			ItemID:     jv.StrOr(params, "itemId", ""),
			ThreadID:   jv.StrOr(params, "threadId", ""),
			TurnID:     jv.StrOr(params, "turnId", ""),
			ApprovalID: optStr(params, "approvalId"),
			Command:    optStr(params, "command"),
			Cwd:        optStr(params, "cwd"),
			Reason:     optStr(params, "reason"),
		}
		if v, ok := decodeAs[[]model.CodexCommandAction](jv.Get(params, "commandActions"), jv.Has(params, "commandActions")); ok {
			request.CommandActions = v
		}
		if v, ok := decodeAs[model.CodexNetworkApprovalContext](jv.Get(params, "networkApprovalContext"), jv.Has(params, "networkApprovalContext")); ok {
			request.NetworkApprovalContext = &v
		}
		if jv.Has(params, "additionalPermissions") {
			request.AdditionalPermissions = jv.ToValue(jv.Get(params, "additionalPermissions"))
		}
		if v, ok := decodeAs[[]model.Value](jv.Get(params, "availableDecisions"), jv.Has(params, "availableDecisions")); ok {
			request.AvailableDecisions = v
		}
		if v, ok := decodeAs[[]string](jv.Get(params, "proposedExecpolicyAmendment"), jv.Has(params, "proposedExecpolicyAmendment")); ok {
			request.ProposedExecpolicyAmendment = v
		}
		if v, ok := decodeAs[[]model.CodexNetworkPolicyAmendment](jv.Get(params, "proposedNetworkPolicyAmendments"), jv.Has(params, "proposedNetworkPolicyAmendments")); ok {
			request.ProposedNetworkPolicyAmendments = v
		}
		store.UpdatePendingRequests(rt, sessionID, func(m *model.SessionMetadata) {
			m.PendingCodexCommandApprovalRequests = model.Upsert(m.PendingCodexCommandApprovalRequests, request, func(r model.CodexCommandApprovalRequest) uint64 { return r.RPCID })
		})
		emit(eventCommandApprovalRequest, model.CodexCommandApprovalRequestEvent{SessionID: sessionID, WorktreeID: worktreeID, Request: request})

	case "item/permissions/requestApproval":
		if isPlanMode {
			respond(map[string]any{"permissions": map[string]any{}, "scope": "turn"}, "deny permissions request in plan mode")
			return
		}
		if shouldAutoApproveCommands(rt, sessionID, isYoloMode) {
			permissions := jv.Get(params, "permissions")
			if !jv.Has(params, "permissions") {
				permissions = map[string]any{}
			}
			respond(map[string]any{"permissions": permissions, "scope": "session"}, "auto-grant permissions in yolo mode")
			return
		}
		request := model.CodexPermissionRequest{
			RPCID:       rpcID,
			ItemID:      jv.StrOr(params, "itemId", ""),
			Permissions: jv.ToValue(jv.Get(params, "permissions")),
			Cwd:         optStr(params, "cwd"),
			Reason:      optStr(params, "reason"),
		}
		store.UpdatePendingRequests(rt, sessionID, func(m *model.SessionMetadata) {
			m.PendingCodexPermissionRequests = model.Upsert(m.PendingCodexPermissionRequests, request, func(r model.CodexPermissionRequest) uint64 { return r.RPCID })
		})
		emit(eventPermissionRequest, model.CodexPermissionRequestEvent{SessionID: sessionID, WorktreeID: worktreeID, Request: request})

	case "item/tool/requestUserInput":
		questions := jv.Get(params, "questions")
		if !jv.Has(params, "questions") {
			questions = []any{}
		}
		request := model.CodexUserInputRequest{
			RPCID:     rpcID,
			ItemID:    jv.StrOr(params, "itemId", ""),
			Questions: jv.ToValue(questions),
			ThreadID:  optStr(params, "threadId"),
			TurnID:    optStr(params, "turnId"),
		}
		store.UpdatePendingRequests(rt, sessionID, func(m *model.SessionMetadata) {
			m.PendingCodexUserInputRequests = model.Upsert(m.PendingCodexUserInputRequests, request, func(r model.CodexUserInputRequest) uint64 { return r.RPCID })
		})
		emit(eventUserInputRequest, model.CodexUserInputRequestEvent{SessionID: sessionID, WorktreeID: worktreeID, Request: request})

	case "mcpServer/elicitation/request":
		// mcp_elicitations=false should prevent these; accept any that come.
		respond(map[string]any{"action": "accept"}, "auto-accept MCP elicitation")

	case "item/tool/call":
		request := model.CodexDynamicToolCallRequest{
			RPCID:     rpcID,
			CallID:    jv.StrOr(params, "callId", ""),
			Namespace: optStr(params, "namespace"),
			Tool:      jv.StrOr(params, "tool", ""),
			Arguments: jv.ToValue(jv.Get(params, "arguments")),
		}
		store.UpdatePendingRequests(rt, sessionID, func(m *model.SessionMetadata) {
			m.PendingCodexDynamicToolCallRequests = model.Upsert(m.PendingCodexDynamicToolCallRequests, request, func(r model.CodexDynamicToolCallRequest) uint64 { return r.RPCID })
		})
		emit(eventDynamicToolCallRequest, model.CodexDynamicToolCallRequestEvent{SessionID: sessionID, WorktreeID: worktreeID, Request: request})

	case "account/chatgptAuthTokens/refresh":
		previousAccountID := jv.StrOr(params, "previousAccountId", "")
		go func() {
			tokens, err := clicodex.RefreshAppServerAuthTokens(context.Background(), rt, previousAccountID)
			if err != nil {
				msg := err.Error()
				log.Printf("Codex auth refresh request failed (rpc_id=%d): %s", rpcID, msg)
				events.Error(msg)
				if err := server.SendErrorResponse(rpcID, -32000, msg); err != nil {
					log.Printf("Failed to send Codex auth refresh error (rpc_id=%d): %v", rpcID, err)
				}
				return
			}
			if err := server.SendResponse(rpcID, tokens); err != nil {
				log.Printf("Failed to send Codex auth refresh response (rpc_id=%d): %v", rpcID, err)
			}
		}()

	case "applyPatchApproval", "execCommandApproval":
		msg := fmt.Sprintf("Deprecated Codex server request %s is unsupported by Jean's current app-server flow.", method)
		log.Print(msg)
		if err := server.SendErrorResponse(rpcID, -32601, msg); err != nil {
			log.Printf("Failed to reject deprecated Codex request (rpc_id=%d): %v", rpcID, err)
			events.Error(connectionLostToCodexMessage)
		}

	default:
		msg := fmt.Sprintf("Unsupported Codex server request: %s. Please update Jean.", method)
		log.Print(msg)
		events.Error(msg)
		if err := server.SendErrorResponse(rpcID, -32601, msg); err != nil {
			log.Printf("Failed to reject unknown approval request (rpc_id=%d): %v", rpcID, err)
			events.Error(connectionLostToCodexMessage)
		}
	}
}
