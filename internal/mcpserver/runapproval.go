package mcpserver

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// A Run command executes the worktree's own files, and a session can edit
// those files and jean.json itself. So a session below yolo needs the user's
// approval to start one, unless the user gave the running turn Full access.

// runApprovalWait is how long one tool call waits for the user. It is below the
// shortest tool timeout of the CLIs (Codex: 60 s). The card stays after that,
// and the next call waits on the same card.
var runApprovalWait = 45 * time.Second

// runApprovalKey is what the user approves: one start of one command by one run.
type runApprovalKey struct{ sessionID, runID, worktreeID, command string }

type runApproval struct {
	done     chan struct{} // closed after approved is set
	approved bool
}

var (
	runApprovalsMu sync.Mutex
	runApprovals   = map[runApprovalKey]*runApproval{}
)

// approveRunCommand returns nil when the caller may start command now.
func approveRunCommand(c *call, worktreeID, worktreePath, command string) error {
	mode, inJean := callerExecutionMode(c.rt, c.source)
	if !inJean || mode == "yolo" || registry.IsYoloAutoApprove(c.source) {
		return nil
	}
	const useRunButton = "Tell the user to start it with the Run button in Jean, then call get_run_environments."
	m, err := store.LoadMetadata(c.rt, c.source)
	if err != nil {
		return internalErr("load_metadata: %s", err.Error())
	}
	if m == nil || currentRun(m) == nil {
		return invalidParams("Only a running yolo session or the user can start a Run environment here. %s", useRunButton)
	}

	key := runApprovalKey{c.source, currentRun(m).RunID, worktreeID, command}
	runApprovalsMu.Lock()
	request := runApprovals[key]
	if request == nil {
		asker, err := backend.Capability[backend.PermissionAsker](model.BackendClaude)
		if err != nil {
			runApprovalsMu.Unlock()
			return internalErr("%s", err.Error())
		}
		request = &runApproval{done: make(chan struct{})}
		runApprovals[key] = request
		go func() {
			defer close(request.done)
			request.approved = askRunCommand(c.rt, asker, key, m.WorktreeID, worktreePath)
		}()
	}
	runApprovalsMu.Unlock()

	select {
	case <-request.done:
	case <-c.ctx.Done():
		return internalErr("%s", c.ctx.Err().Error())
	case <-time.After(runApprovalWait):
		return internalErr("The user has not answered yet. The approval card for %q is still open in Jean. Call start_run_environment again to wait for the answer. The card closes when your turn ends. If you stop waiting: %s", command, useRunButton)
	}
	// One answer allows one start.
	runApprovalsMu.Lock()
	first := runApprovals[key] == request
	if first {
		delete(runApprovals, key)
	}
	runApprovalsMu.Unlock()
	if !first {
		return internalErr("Another call used this approval. Call get_run_environments.")
	}
	if !request.approved {
		return invalidParams("The user did not approve the start of %q. Do not try again. %s", command, useRunButton)
	}
	return nil
}

// askRunCommand shows the card. It outlives the tool call; AskPermission ends
// it when the run ends.
func askRunCommand(rt *core.Runtime, asker backend.PermissionAsker, key runApprovalKey, worktreeID, worktreePath string) bool {
	input, err := json.Marshal(map[string]string{"command": key.command, "worktreePath": worktreePath})
	if err != nil {
		return false
	}
	return asker.AskPermission(context.Background(), rt, key.sessionID, worktreeID, "start_run_environment", core.NewUUID(), input)
}
