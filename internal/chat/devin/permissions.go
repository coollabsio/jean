package devin

import (
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/chat/acpwire"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// ACP permission requests use the Codex command-approval UI. Protocol:
// https://agentclientprotocol.com/protocol/v1/tool-calls

// Approval ids live apart from Codex ids and inside JavaScript's safe
// integer range. Each process starts at a random point of the lower half, so
// a stale persisted card cannot match an id handed out after a restart.
const (
	firstPermissionID uint64 = 1 << 52
	lastPermissionID  uint64 = 1<<53 - 1
)

const permissionTimeout = 600 * time.Second

type pendingKey struct {
	sessionID string
	rpcID     uint64
}

var (
	nextPermissionID atomic.Uint64
	pendingMu        sync.Mutex
	// Each channel has room for one answer; respond removes the entry before
	// it sends, so a send never blocks.
	pending = map[pendingKey]chan json.RawMessage{}
)

func init() {
	nextPermissionID.Store(firstPermissionID + rand.Uint64N(1<<51))
}

var cancelDecision = json.RawMessage(`{"decision":"cancel"}`)

func cancelledOutcome() map[string]any {
	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
}

// selectedOutcome selects the request's option of kind. It never substitutes
// a persistent option (allow_always) for a one-time one: with no such option
// the request is cancelled.
func selectedOutcome(request any, kind string) map[string]any {
	options, _ := acpwire.AsArray(acpwire.Pointer(request, "params", "options"))
	for _, option := range options {
		if !acpwire.IsString(acpwire.Get(option, "kind"), kind) {
			continue
		}
		if id, ok := acpwire.AsString(acpwire.Get(option, "optionId")); ok {
			return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": id}}
		}
		break
	}
	return cancelledOutcome()
}

func isSelected(outcome map[string]any) bool {
	return acpwire.IsString(acpwire.Get(outcome["outcome"], "outcome"), "selected")
}

// respond delivers the user's answer to a waiting permission request.
// handled is false for ids outside the Devin range; a Devin id that is not
// pending (answered, timed out, or another session's) is an error, so it
// never reaches the Codex server.
func respond(sessionID string, rpcID uint64, response json.RawMessage) (bool, error) {
	if rpcID < firstPermissionID || rpcID > lastPermissionID {
		return false, nil
	}
	key := pendingKey{sessionID, rpcID}
	pendingMu.Lock()
	answer, ok := pending[key]
	delete(pending, key)
	pendingMu.Unlock()
	if !ok {
		return true, errors.New("Devin permission request has expired")
	}
	answer <- response
	return true, nil
}

// waitForDecision waits for the user's answer. Cancellation wins over an
// answer that is already queued; the timeout cancels.
func waitForDecision(answer <-chan json.RawMessage, cancelled *registry.CancelFlag, timeout time.Duration) json.RawMessage {
	if cancelled.Cancelled() || timeout <= 0 {
		return cancelDecision
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case response := <-answer:
		if cancelled.Cancelled() {
			return cancelDecision
		}
		return response
	case <-cancelled.Context().Done():
	case <-timer.C:
	}
	return cancelDecision
}

// decisionOutcome maps the approval UI's decision to the ACP outcome. A
// cancel (or anything unknown) cancels the whole turn; decline rejects this
// one call. An explicit promotion to yolo auto-approves the rest of this
// turn only.
func decisionOutcome(request any, decision json.RawMessage, cancelled *registry.CancelFlag, autoApprove *atomic.Bool) map[string]any {
	if cancelled.Cancelled() {
		return cancelledOutcome()
	}
	stripped, promote := backend.PrepareCodexCommandApprovalResponse(decision)
	parsed, _ := acpwire.ParseJSON(string(stripped))
	switch value, _ := acpwire.AsString(acpwire.Get(parsed, "decision")); value {
	case "accept", "acceptForSession":
		if promote {
			autoApprove.Store(true)
		}
		return selectedOutcome(request, "allow_once")
	case "decline":
		return selectedOutcome(request, "reject_once")
	}
	cancelled.Cancel()
	return cancelledOutcome()
}

// requestPermission answers a session/request_permission request: plan mode
// rejects, yolo (or a turn promoted to it) allows, anything else asks the
// user through chat:codex_command_approval_request and waits up to ten
// minutes. An empty execution mode asks, as build does.
func requestPermission(rt *core.Runtime, sessionID, worktreeID string, request any, executionMode string, cancelled *registry.CancelFlag, autoApprove *atomic.Bool) (map[string]any, error) {
	if cancelled.Cancelled() {
		return cancelledOutcome(), nil
	}
	if executionMode == "plan" {
		return selectedOutcome(request, "reject_once"), nil
	}
	if executionMode == "yolo" || autoApprove.Load() {
		return selectedOutcome(request, "allow_once"), nil
	}
	rpcID := nextPermissionID.Add(1) - 1
	if rpcID > lastPermissionID {
		return nil, errors.New("Devin permission ID range exhausted")
	}
	key := pendingKey{sessionID, rpcID}
	answer := make(chan json.RawMessage, 1)
	pendingMu.Lock()
	pending[key] = answer
	pendingMu.Unlock()

	tool := acpwire.Pointer(request, "params", "toolCall")
	decisions := []any{"cancel"}
	if isSelected(selectedOutcome(request, "allow_once")) {
		decisions = append(decisions, "accept")
	}
	if isSelected(selectedOutcome(request, "reject_once")) {
		decisions = append(decisions, "decline")
	}
	itemID, ok := acpwire.AsString(acpwire.Get(tool, "toolCallId"))
	if !ok {
		itemID = "devin-tool"
	}
	command, ok := acpwire.AsString(acpwire.Get(tool, "title"))
	if !ok {
		command = "Devin tool"
	}
	threadID, _ := acpwire.AsString(acpwire.Pointer(request, "params", "sessionId"))
	card := map[string]any{
		"rpc_id":                 rpcID,
		"item_id":                itemID,
		"thread_id":              threadID,
		"turn_id":                "",
		"command":                command,
		"additional_permissions": acpwire.Get(tool, "rawInput"),
		"available_decisions":    decisions,
	}
	saveRequest(rt, sessionID, card)
	defer store.UpdatePendingRequests(rt, sessionID, func(m *model.SessionMetadata) { m.RemoveCodexRequest(rpcID) })
	err := rt.Emit("chat:codex_command_approval_request", map[string]any{
		"session_id":  sessionID,
		"worktree_id": worktreeID,
		"request":     card,
	})
	decision := cancelDecision
	if err == nil {
		decision = waitForDecision(answer, cancelled, permissionTimeout)
	} else {
		log.Printf("Failed to emit chat:codex_command_approval_request event: %v", err)
	}
	pendingMu.Lock()
	delete(pending, key)
	pendingMu.Unlock()
	if err := rt.Emit("chat:devin_permission_resolved", map[string]any{
		"session_id": sessionID, "worktree_id": worktreeID, "rpc_id": rpcID,
	}); err != nil {
		log.Printf("Failed to emit chat:devin_permission_resolved event: %v", err)
	}
	return decisionOutcome(request, decision, cancelled, autoApprove), nil
}

// saveRequest saves the card in the session, so a client that missed the
// event still shows it.
func saveRequest(rt *core.Runtime, sessionID string, card map[string]any) {
	data, err := json.Marshal(card)
	var request model.CodexCommandApprovalRequest
	if err == nil {
		err = json.Unmarshal(data, &request)
	}
	if err != nil {
		log.Printf("Failed to save Devin permission request: %v", err)
		return
	}
	store.UpdatePendingRequests(rt, sessionID, func(m *model.SessionMetadata) {
		m.PendingCodexCommandApprovalRequests = model.Upsert(m.PendingCodexCommandApprovalRequests, request, func(r model.CodexCommandApprovalRequest) uint64 { return r.RPCID })
	})
}
