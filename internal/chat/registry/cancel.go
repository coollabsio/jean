package registry

import (
	"fmt"
	"log"
	"runtime"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// cancelledEvent is the chat:cancelled payload (claude.rs CancelledEvent).
// It only tells clients to stop rendering the live turn; the prompt's fate
// arrives later in chat:user-turn.
type cancelledEvent struct {
	SessionID     string  `json:"session_id"`
	WorktreeID    string  `json:"worktree_id"`
	EmittedAtMs   uint64  `json:"emitted_at_ms"`
	RunID         *string `json:"run_id,omitempty"`
	StatusVersion *uint64 `json:"status_version,omitempty"`
}

// userTurnEvent is the chat:user-turn payload (claude.rs UserTurnEvent).
type userTurnEvent struct {
	SessionID     string `json:"session_id"`
	WorktreeID    string `json:"worktree_id"`
	RunID         string `json:"run_id"`
	UserMessageID string `json:"user_message_id"`
	UserTurn      string `json:"user_turn"`
	RestoreDraft  bool   `json:"restore_draft"`
	Failed        bool   `json:"failed"`
	EmittedAtMs   uint64 `json:"emitted_at_ms"`
	StatusVersion uint64 `json:"status_version"`
}

func nowMs() uint64 { return uint64(time.Now().UnixMilli()) }

// EmitCancelledEvent emits chat:cancelled with the session's latest run id and
// run-state version, when its metadata can be read.
func EmitCancelledEvent(rt *core.Runtime, sessionID, worktreeID string) {
	event := cancelledEvent{SessionID: sessionID, WorktreeID: worktreeID, EmittedAtMs: nowMs()}
	if runs, ok := loadSessionRuns(rt, sessionID); ok {
		if n := len(runs.Runs); n > 0 {
			runID := runs.Runs[n-1].RunID
			event.RunID = &runID
		}
		version := runs.StatusVersion
		event.StatusVersion = &version
	}
	if err := rt.Emit("chat:cancelled", event); err != nil {
		log.Printf("Failed to emit chat:cancelled event: %v", err)
	}
}

// latestRunningRun returns the newest running run, of backend when it is not "".
func latestRunningRun(runs []RunInfo, backend string) (RunInfo, bool) {
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].Running && (backend == "" || runs[i].Backend == backend) {
			return runs[i], true
		}
	}
	return RunInfo{}, false
}

// abortHosts asks every installed detached host to abort its running run and
// reports whether one keeps its process.
func abortHosts(rt *core.Runtime, sessionID string) (keepProcess bool) {
	if runtime.GOOS == "windows" || len(hostAborters) == 0 {
		return false
	}
	runs, ok := loadSessionRuns(rt, sessionID)
	if !ok {
		return false
	}
	for _, host := range hostAborters {
		if run, ok := latestRunningRun(runs.Runs, host.backend); ok && host.abort(rt, sessionID, run.RunID) {
			keepProcess = true
		}
	}
	return keepProcess
}

// stopAndAnnounce marks the session's running run cancelled, synchronously so
// a client refetch sees Cancelled, then emits chat:cancelled.
func stopAndAnnounce(rt *core.Runtime, sessionID, worktreeID string) {
	markRunningRunCancelled(rt, sessionID)
	EmitCancelledEvent(rt, sessionID, worktreeID)
}

// cancelRegistered stops whatever the session has registered: its process,
// its Codex turn, or its OpenCode cancel flag. It reports false when nothing
// is registered.
func cancelRegistered(rt *core.Runtime, sessionID, worktreeID string) (bool, error) {
	mu.Lock()
	pid, hasPID := processes[sessionID]
	delete(processes, sessionID)
	delete(detached, sessionID)
	mu.Unlock()

	if hasPID {
		// Never kill PID 0 (our own process group) or PID 1 (init/launchd).
		if pid == 0 || pid == 1 {
			log.Printf("Refusing to kill dangerous PID: %d", pid)
			return false, fmt.Errorf("Invalid PID: %d", pid)
		}
		if abortHosts(rt, sessionID) {
			log.Printf("Grok ACP host left running after cancel for session %s", sessionID)
			stopAndAnnounce(rt, sessionID, worktreeID)
			return true, nil
		}
		if !platform.IsProcessAlive(pid) {
			log.Printf("Process %d check failed (may have exited)", pid)
		}
		if err := platform.KillProcessTree(pid); err != nil {
			log.Printf("Failed to kill process tree for pid=%d: %v", pid, err)
		}
		_ = platform.KillProcess(pid)
		stopAndAnnounce(rt, sessionID, worktreeID)
		return true, nil
	}

	mu.Lock()
	turn, hasTurn := codexTurns[sessionID]
	delete(codexTurns, sessionID)
	mu.Unlock()
	if hasTurn {
		log.Printf("Codex app-server session %s: interrupting turn %s", sessionID, turn.turnID)
		interruptCodexTurn(turn.threadID, turn.turnID)
		stopAndAnnounce(rt, sessionID, worktreeID)
		return true, nil
	}

	// Free the slot at once so a follow-up send is not rejected while the
	// cancelled HTTP worker unwinds (#329, #375). The worker keeps the flag.
	mu.Lock()
	entry, hasFlag := cancelFlags[sessionID]
	delete(cancelFlags, sessionID)
	mu.Unlock()
	if hasFlag {
		log.Printf("OpenCode session %s: setting cancel flag", sessionID)
		entry.flag.Cancel()
		if entry.opencodeSessionID != "" {
			AbortOpenCodeSession(entry.opencodeSessionID, entry.workingDir)
		}
		stopAndAnnounce(rt, sessionID, worktreeID)
		return true, nil
	}
	return false, nil
}

// CancelProcess cancels the session's run. It kills the process tree, or
// interrupts the Codex turn, or sets the OpenCode cancel flag. When nothing is
// registered yet it queues a pending cancel that the next registration
// applies, and withdraws the prompt of a run that never started. It returns an
// error only for a dangerous PID (0 or 1).
func CancelProcess(rt *core.Runtime, sessionID, worktreeID string) (bool, error) {
	log.Printf("cancel_process called for session: %s", sessionID)
	if handled, err := cancelRegistered(rt, sessionID, worktreeID); handled || err != nil {
		return handled, err
	}

	mu.Lock()
	pendingCancels[sessionID] = struct{}{}
	// Nothing is registered now. If the current send registered something
	// earlier, it is tearing down a turn that already ran: send_chat_message
	// reports the real outcome instead of an early "withdrawn".
	started := currentSendStartedLocked(sessionID)
	mu.Unlock()

	unstartedRun := ""
	if !started {
		if runs, ok := loadSessionRuns(rt, sessionID); ok {
			if run, ok := latestRunningRun(runs.Runs, ""); ok {
				unstartedRun = run.RunID
			}
		}
	}
	// The run may not exist yet while the send prepares.
	if markRunCancelled != nil {
		_ = markRunCancelled(rt, sessionID)
	}
	EmitCancelledEvent(rt, sessionID, worktreeID)
	if unstartedRun != "" {
		emitWithdrawnUserTurn(rt, sessionID, worktreeID, unstartedRun)
	}
	return true, nil
}

// emitWithdrawnUserTurn says at once that a pending cancel withdrew the
// prompt, which holds however the send's teardown ends. send_chat_message
// repeats the verdict for the same run and clients drop the duplicate by run
// id.
func emitWithdrawnUserTurn(rt *core.Runtime, sessionID, worktreeID, runID string) {
	event := userTurnEvent{
		SessionID:    sessionID,
		WorktreeID:   worktreeID,
		RunID:        runID,
		UserTurn:     "withdrawn",
		RestoreDraft: true,
		EmittedAtMs:  nowMs(),
	}
	if runs, ok := loadSessionRuns(rt, sessionID); ok {
		event.StatusVersion = runs.StatusVersion
		for _, run := range runs.Runs {
			if run.RunID == runID {
				event.UserMessageID = run.UserMessageID
				break
			}
		}
	}
	log.Printf("[Registry] pending cancel withdraws session=%s run=%s", sessionID, runID)
	if err := rt.Emit("chat:user-turn", event); err != nil {
		log.Printf("Failed to emit chat:user-turn event: %v", err)
	}
}

// CancelProcessIfRunning cancels the session's run only when something is
// registered. Unlike CancelProcess it queues no pending cancel and emits
// nothing for an idle session, so close operations can call it freely.
func CancelProcessIfRunning(rt *core.Runtime, sessionID, worktreeID string) (bool, error) {
	return cancelRegistered(rt, sessionID, worktreeID)
}

// CancelProcessesForWorktree cancels the runs of every session in a worktree.
// Called before the worktree is deleted.
func CancelProcessesForWorktree(rt *core.Runtime, worktreeID string) {
	if listSessions == nil {
		return
	}
	ids, err := listSessions(rt, worktreeID)
	if err != nil {
		// Not an error: the worktree may have no sessions yet.
		return
	}
	for _, id := range ids {
		_, _ = CancelProcess(rt, id, worktreeID)
	}
}
