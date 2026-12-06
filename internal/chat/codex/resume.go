package codex

import (
	"context"
	"log"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// resumeRun recovers a Codex run that was in flight when Jean stopped: it
// marks the run running and reconnects to its thread in the background.
// Rust: the Codex branch of resume_session.
func resumeRun(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	if req.Run.CodexThreadID == nil {
		return backend.ResumeSkipped, nil
	}
	threadID := *req.Run.CodexThreadID
	turnID := ""
	hadActiveTurn := req.Run.CodexTurnID != nil
	if hadActiveTurn {
		turnID = *req.Run.CodexTurnID
	}
	runID := req.Run.RunID
	err := store.WithExistingMetadataMut(rt, req.SessionID, func(m *model.SessionMetadata) {
		if run := m.FindRun(runID); run != nil {
			run.Status = model.RunRunning
		}
	})
	if err != nil {
		return backend.ResumeSkipped, err
	}
	go func() {
		defer req.Done()
		recovered, err := resumeAfterCrash(rt, req.SessionID, req.WorktreeID, runID, req.OutputFile, threadID, turnID, hadActiveTurn)
		if err == nil && recovered {
			// resumeAfterCrash emitted chat:done itself.
			log.Printf("Codex crash recovery succeeded for session %s, run %s", req.SessionID, runID)
			return
		}
		if err != nil {
			log.Printf("Codex crash recovery failed for session %s: %v", req.SessionID, err)
		} else {
			log.Printf("Codex crash recovery: thread expired for session %s, marking crashed", req.SessionID)
		}
		finishRun(rt, req.SessionID, runID, func(w *store.RunLogWriter) error { return w.Crash() }, "Failed to mark run as crashed")
		backend.NewEvents(rt, req.SessionID, req.WorktreeID).Done(false)
	}()
	return backend.ResumeStarted, nil
}

// finishRun applies one terminal transition to the run.
func finishRun(rt *core.Runtime, sessionID, runID string, f func(*store.RunLogWriter) error, failure string) error {
	writer, err := store.ResumeRunLogWriter(rt, sessionID, runID)
	if err != nil {
		return err
	}
	defer writer.Close()
	if err := f(writer); err != nil {
		log.Printf("%s: %v", failure, err)
		return err
	}
	return nil
}

// completeRun completes the run and, when that worked, sets the session's
// waiting state for a recovered completion.
func completeRun(rt *core.Runtime, sessionID, runID string, usage *model.UsageData, failure string) {
	err := finishRun(rt, sessionID, runID, func(w *store.RunLogWriter) error {
		return w.Complete(core.NewUUID(), nil, usage)
	}, failure)
	if err != nil {
		return
	}
	if err := persistRecoveredCompletionState(rt, sessionID, runID); err != nil {
		log.Printf("Failed to persist Codex recovered completion state: %v", err)
	}
}

// cancelOrCrashRun cancels a run the user cancelled; a run Codex
// interrupted on its own is marked crashed.
func cancelOrCrashRun(rt *core.Runtime, sessionID, runID string) {
	if runWasExplicitlyCancelled(rt, sessionID, runID) {
		assistantID := core.NewUUID()
		finishRun(rt, sessionID, runID, func(w *store.RunLogWriter) error { return w.Cancel(&assistantID, nil) }, "Failed to cancel run after Codex crash recovery")
		return
	}
	finishRun(rt, sessionID, runID, func(w *store.RunLogWriter) error { return w.Crash() },
		"Recovered Codex turn was interrupted without user cancel; failed to mark run crashed")
}

func runWasExplicitlyCancelled(rt *core.Runtime, sessionID, runID string) bool {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return false
	}
	run := metadata.FindRun(runID)
	return run != nil && (run.Status == model.RunCancelled || run.Cancelled)
}

// persistRecoveredCompletionState sets the waiting state a completed run
// leaves: a plan run waits for plan approval. Rust:
// persist_codex_recovered_completion_state.
func persistRecoveredCompletionState(rt *core.Runtime, sessionID, runID string) error {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return err
	}
	isPlanMode := false
	if run := metadata.FindRun(runID); run != nil && run.ExecutionMode != nil {
		isPlanMode = *run.ExecutionMode == "plan"
	}
	if isPlanMode {
		plan := "plan"
		metadata.WaitingForInput = true
		metadata.WaitingForInputType = &plan
	} else {
		metadata.WaitingForInput = false
		metadata.WaitingForInputType = nil
	}
	metadata.IsReviewing = false
	if metadata.StatusOverride != nil && *metadata.StatusOverride == "review" {
		metadata.StatusOverride = nil
	}
	return store.SaveMetadata(rt, metadata)
}

// resumeAfterCrash reconnects to the run's thread with thread/resume. An
// active turn re-enters the event loop; otherwise the snapshot is written
// to the run log and the run is completed, cancelled or marked crashed.
// It returns false when the thread is gone and the run should be marked
// crashed. Rust: resume_codex_after_crash.
func resumeAfterCrash(rt *core.Runtime, sessionID, worktreeID, runID, outputFile, threadID, turnID string, hadActiveTurn bool) (bool, error) {
	log.Printf("Codex crash recovery: session=%s, thread=%s, had_active_turn=%t", sessionID, threadID, hadActiveTurn)
	if err := server.EnsureRunning(rt); err != nil {
		return false, err
	}
	events := backend.NewEvents(rt, sessionID, worktreeID)

	// Register before thread/resume: the server may stream the thread's
	// events right after accepting it, and the mailbox buffers them.
	mailbox := server.NewMailbox()
	server.RegisterSession(threadID, server.SessionContext{SessionID: sessionID, WorktreeID: worktreeID, Events: mailbox})

	snapshot, err := server.SendRequest("thread/resume", map[string]any{"threadId": threadID, "persistExtendedHistory": true})
	if err != nil {
		log.Printf("Codex crash recovery: thread/resume failed for %s: %v", threadID, err)
		server.UnregisterSession(threadID)
		return false, nil
	}

	disposition := classifyResume(snapshot, turnID, hadActiveTurn)
	if disposition == dispositionActive {
		registry.RegisterCodexTurn(sessionID, threadID, turnID)
		// Live events cover only what happens from now on; backfill the
		// items that completed while Jean was closed.
		if err := appendSnapshotToHistoryFile(outputFile, snapshot, turnID, false); err != nil {
			log.Printf("Failed to backfill Codex resume snapshot: %v", err)
		}
		metadata, err := store.LoadMetadata(rt, sessionID)
		if err != nil {
			server.UnregisterSession(threadID)
			registry.UnregisterCodexTurn(sessionID)
			return false, err
		}
		mode := ""
		if metadata != nil {
			if run := metadata.FindRun(runID); run != nil && run.ExecutionMode != nil {
				mode = *run.ExecutionMode
			}
		}
		isYoloMode := mode == "yolo"
		registry.SetCodexYoloAutoApprove(sessionID, isYoloMode)

		resp := processTurnEvents(rt, sessionID, worktreeID, runID, threadID, outputFile, mode == "plan", mode == "build", isYoloMode, mailbox, recoveryPollInterval, turnID)

		server.UnregisterSession(threadID)
		registry.UnregisterCodexTurn(sessionID)
		clearRunCodexTurnID(rt, sessionID, runID, "Failed to clear codex_turn_id after crash recovery")

		switch {
		case resp.errorEmitted:
			finishRun(rt, sessionID, runID, func(w *store.RunLogWriter) error { return w.Crash() }, "Failed to mark Codex run crashed after recovery error")
		case resp.cancelled:
			cancelOrCrashRun(rt, sessionID, runID)
		default:
			completeRun(rt, sessionID, runID, resp.usage, "Failed to complete run after crash recovery")
		}
		if !resp.cancelled && !resp.errorEmitted {
			events.Done(resp.waitingForPlan)
		}
		return true, nil
	}

	// The turn ended while Jean was down, or none was active.
	server.UnregisterSession(threadID)
	hasResult := store.JSONLHasResultLine(rt, sessionID, runID)
	if !hasResult {
		if err := appendSnapshotToHistoryFile(outputFile, snapshot, turnID, disposition == dispositionIdle); err != nil {
			log.Printf("Failed to append Codex recovery snapshot: %v", err)
		}
	}

	switch {
	case disposition == dispositionFailed:
		if turn := selectRecoveryTurn(snapshot, turnID); turn != nil {
			events.Error(recoveryErrorText(turn))
		}
		finishRun(rt, sessionID, runID, func(w *store.RunLogWriter) error { return w.Crash() }, "Failed to mark failed Codex run crashed during recovery")
		return true, nil
	case disposition == dispositionInterrupted:
		cancelOrCrashRun(rt, sessionID, runID)
	case hasResult:
		completeRun(rt, sessionID, runID, nil, "Failed to complete run during crash recovery")
	case hadActiveTurn && !snapshotHasConversationItems(snapshot, turnID):
		// Completing would show an empty reply as done; crashed lets the
		// user resend.
		log.Printf("Codex crash recovery: thread idle with no assistant items for run %s; marking crashed", runID)
		finishRun(rt, sessionID, runID, func(w *store.RunLogWriter) error { return w.Crash() }, "Failed to mark Codex run crashed during recovery (empty snapshot)")
	default:
		completeRun(rt, sessionID, runID, nil, "Failed to complete run during crash recovery")
	}
	events.Done(false)
	return true, nil
}
