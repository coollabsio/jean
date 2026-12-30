package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Live permission prompts for Claude CLI Supervised runs.
//
// Headless `claude -p` denies every permission ask unless a
// --permission-prompt-tool answers it. Supervised runs route that tool to
// Jean MCP, which holds the MCP call open until the user answers the
// approval card. Requests reuse chat:permission_denied with rpc_id set; the
// frontend answers through respond_claude_permission. While a request waits,
// it is also in the session's pending_permission_denials, so a client that
// missed the event (reload, socket drop) still shows the card.

type pendingPermission struct {
	sessionID string
	answer    chan bool
}

var (
	permMu  sync.Mutex
	pending = map[uint64]pendingPermission{}
	// deniedLive holds the tool uses the user denied live. The CLI still
	// lists them in the final permission_denials; they are skipped there so
	// the card does not show twice.
	deniedLive = map[string]bool{}
	// nextRPCID starts at the start time, so a request saved by an earlier
	// Jean process never has the id of a new one.
	nextRPCID = func() *atomic.Uint64 {
		var id atomic.Uint64
		id.Store(uint64(time.Now().UnixMilli()))
		return &id
	}()
)

// runCheckInterval is how often a waiting request checks that its run is
// still active and did not get Full access.
var runCheckInterval = 2 * time.Second

// activeRun returns the execution mode ("" for none) and worktree of the
// session's running or resumable run.
func activeRun(rt *core.Runtime, sessionID string) (mode, worktreeID string, ok bool) {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return "", "", false
	}
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := metadata.Runs[i]
		if run.Status == model.RunRunning || run.Status == model.RunResumable {
			if run.ExecutionMode != nil {
				mode = *run.ExecutionMode
			}
			return mode, metadata.WorktreeID, true
		}
	}
	return "", "", false
}

// AskPermission shows the approval card and waits for the user's answer. It
// returns false when the user denies or the run stops first.
func (claudeBackend) AskPermission(ctx context.Context, rt *core.Runtime, sessionID, worktreeID, toolName, toolUseID string, input json.RawMessage) bool {
	rpcID := nextRPCID.Add(1)
	answer := make(chan bool, 1)
	permMu.Lock()
	pending[rpcID] = pendingPermission{sessionID: sessionID, answer: answer}
	permMu.Unlock()
	forget := func() {
		permMu.Lock()
		delete(pending, rpcID)
		permMu.Unlock()
	}

	toolInput, err := model.RawValue(input)
	if err != nil || len(input) == 0 {
		toolInput = model.Value("{}")
	}
	id := rpcID
	denial := model.PermissionDenial{ToolName: toolName, ToolUseID: toolUseID, ToolInput: toolInput, RPCID: &id}
	savePendingDenial(rt, sessionID, &denial)
	defer savePendingDenial(rt, sessionID, nil)
	event := model.PermissionDeniedEvent{
		SessionID: sessionID, WorktreeID: worktreeID,
		Denials: []model.PermissionDenial{denial},
	}
	if err := rt.Emit(backend.EventPermissionDenied, event); err != nil {
		log.Printf("Failed to emit Claude permission request: %v", err)
		forget()
		return false
	}

	ticker := time.NewTicker(runCheckInterval)
	defer ticker.Stop()
	approved := false
wait:
	for {
		select {
		case approved = <-answer:
			break wait
		case <-ticker.C:
			// Full access can arrive while this request is on its way to the
			// clients (parallel tool calls), so its card is never answered.
			if registry.IsYoloAutoApprove(sessionID) {
				forget()
				approved = true
				break wait
			}
			if _, _, ok := activeRun(rt, sessionID); !ok {
				forget()
				break wait
			}
		case <-ctx.Done():
			forget()
			break wait
		}
	}
	if !approved && toolUseID != "" {
		permMu.Lock()
		deniedLive[toolUseID] = true
		permMu.Unlock()
	}
	return approved
}

// savePendingDenial adds the live request to the session's
// pending_permission_denials, or with nil removes every live request whose
// rpc_id is no longer pending in this process.
func savePendingDenial(rt *core.Runtime, sessionID string, add *model.PermissionDenial) {
	store.UpdatePendingRequests(rt, sessionID, func(m *model.SessionMetadata) {
		kept := m.PendingPermissionDenials[:0:0]
		for _, d := range m.PendingPermissionDenials {
			if d.RPCID == nil || isPending(*d.RPCID) {
				kept = append(kept, d)
			}
		}
		if add != nil {
			kept = append(kept, *add)
		}
		m.PendingPermissionDenials = kept
	})
}

func isPending(rpcID uint64) bool {
	permMu.Lock()
	defer permMu.Unlock()
	_, ok := pending[rpcID]
	return ok
}

// respondPermission answers a pending live permission request of a session.
// promote (Approve with Full access) also allows the rest of the turn. It is
// set before the answer, so the next command of the run cannot ask again.
func respondPermission(sessionID string, rpcID uint64, approved, promote bool) error {
	permMu.Lock()
	p, ok := pending[rpcID]
	if !ok || p.sessionID != sessionID {
		permMu.Unlock()
		return fmt.Errorf("No pending Claude permission request %d for this session", rpcID)
	}
	delete(pending, rpcID)
	permMu.Unlock()
	if approved && promote {
		registry.SetYoloAutoApprove(sessionID, true)
	}
	select {
	case p.answer <- approved:
		return nil
	default:
		return fmt.Errorf("Claude permission request %d is no longer waiting", rpcID)
	}
}

// takeDeniedLive is true once for a tool use the user already denied live.
func takeDeniedLive(toolUseID string) bool {
	permMu.Lock()
	defer permMu.Unlock()
	if deniedLive[toolUseID] {
		delete(deniedLive, toolUseID)
		return true
	}
	return false
}

type respondPermissionArgs struct {
	SessionID     string `json:"sessionId"`
	RPCID         uint64 `json:"rpcId"`
	Approved      bool   `json:"approved"`
	PromoteToYolo bool   `json:"promoteToYolo"`
}

// respondClaudePermission is the respond_claude_permission command.
func respondClaudePermission(_ context.Context, _ *core.Runtime, args respondPermissionArgs) (any, error) {
	return nil, respondPermission(args.SessionID, args.RPCID, args.Approved, args.PromoteToYolo)
}
