package chat

import (
	"context"
	"log"
	"sync"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Resuming runs whose detached process (or provider turn) outlived Jean.
// Rust: commands.rs resume_session, check_resumable_sessions,
// resume_recovered_runs. The per-backend tails are behind backend.Resumer.

// ResumeSessionResponse is resume_session's result.
type ResumeSessionResponse struct {
	// Resumed: at least one run was re-attached.
	Resumed bool `json:"resumed"`
	// RunCount is the number of resumable runs found.
	RunCount int `json:"run_count"`
}

// resumingSessions holds sessions whose resume is between "metadata
// loaded" and "tail registered". The registry only knows a session once its
// tail registers, so two callers (startup resume and a client's
// check_resumable_sessions) need this to not both start a tail.
var (
	resumingMu       sync.Mutex
	resumingSessions = map[string]bool{}
)

func acquireResumeGuard(sessionID string) (release func(), ok bool) {
	resumingMu.Lock()
	defer resumingMu.Unlock()
	if resumingSessions[sessionID] {
		return nil, false
	}
	resumingSessions[sessionID] = true
	return func() {
		resumingMu.Lock()
		delete(resumingSessions, sessionID)
		resumingMu.Unlock()
	}, true
}

// resumeBackend is the backend that re-attaches a run, in Rust's order:
// OpenCode 2.x turns, Codex threads, the detached-host backends, else the
// Claude PID path.
func resumeBackend(run *model.RunEntry) model.Backend {
	switch {
	case run.OpencodeTurn != nil:
		return model.BackendOpencode
	case run.CodexThreadID != nil:
		return model.BackendCodex
	case run.Backend != nil:
		switch *run.Backend {
		case model.BackendPi, model.BackendAntigravity, model.BackendKimi, model.BackendMuse, model.BackendGrok:
			return *run.Backend
		}
	}
	return model.BackendClaude
}

func isResumableRun(run *model.RunEntry) bool {
	return run.Status == model.RunResumable && (run.PID != nil || run.CodexThreadID != nil || run.OpencodeTurn != nil)
}

// resumeSession re-attaches every resumable run of a session and tails it
// in the background. Called at startup for the runs recovery found alive,
// and by a native client after check_resumable_sessions.
func resumeSession(ctx context.Context, rt *core.Runtime, sessionID, worktreeID string) (ResumeSessionResponse, error) {
	notResumed := ResumeSessionResponse{}
	release, ok := acquireResumeGuard(sessionID)
	if !ok {
		return notResumed, nil
	}
	defer release()
	// A session a send is tailing must not get a second tail that re-emits
	// every event from the start of the output file.
	if registry.IsSessionActivelyManaged(sessionID) {
		return notResumed, nil
	}
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil {
		return notResumed, err
	}
	if metadata == nil {
		return notResumed, nil
	}
	var runs []model.RunEntry
	for i := range metadata.Runs {
		if isResumableRun(&metadata.Runs[i]) {
			runs = append(runs, metadata.Runs[i])
		}
	}
	if len(runs) == 0 {
		return notResumed, nil
	}
	for _, run := range runs {
		b := resumeBackend(&run)
		resumer, err := backend.Capability[backend.Resumer](b)
		if err != nil {
			log.Printf("Cannot resume run %s of session %s: %v", run.RunID, sessionID, err)
			continue
		}
		outputFile, err := store.RunLogPath(rt, sessionID, run.RunID)
		if err != nil {
			return notResumed, err
		}
		var once sync.Once
		outcome, err := resumer.Resume(ctx, rt, backend.ResumeRequest{
			SessionID: sessionID, WorktreeID: worktreeID, Run: run, OutputFile: outputFile,
			Done: func() {
				once.Do(func() { backend.QueueService().ReportRunEnd(rt, sessionID, nil) })
			},
		})
		if err != nil {
			return notResumed, err
		}
		if outcome == backend.ResumeRefused {
			log.Printf("Resume session %s was cancelled before tailing started", sessionID)
			return notResumed, nil
		}
	}
	return ResumeSessionResponse{Resumed: true, RunCount: len(runs)}, nil
}

// checkResumableSessions repairs unfinished runs and returns the ones that
// still run, plus the sessions a send is tailing right now (web clients
// mark them as sending). resume_session is a no-op for the latter.
func checkResumableSessions(rt *core.Runtime) ([]store.RecoveredRun, error) {
	recovered, err := store.RecoverIncompleteRuns(rt)
	if err != nil {
		return nil, err
	}
	resumable := []store.RecoveredRun{}
	reported := map[string]bool{}
	for _, run := range recovered {
		if run.Resumable {
			resumable = append(resumable, run)
			reported[run.SessionID] = true
		}
	}
	for sessionID := range registry.ActivelyManagedSessions() {
		if reported[sessionID] {
			continue
		}
		metadata, err := store.LoadMetadata(rt, sessionID)
		if err != nil {
			return nil, err
		}
		if metadata == nil {
			continue
		}
		for i := len(metadata.Runs) - 1; i >= 0; i-- {
			run := &metadata.Runs[i]
			if run.Status != model.RunRunning {
				continue
			}
			resumable = append(resumable, store.RecoveredRun{
				SessionID: sessionID, WorktreeID: metadata.WorktreeID, RunID: run.RunID,
				UserMessage: run.UserMessage, Resumable: true,
				ExecutionMode: run.ExecutionMode, StartedAt: run.StartedAt,
			})
			break
		}
	}
	return resumable, nil
}

// resumeRecoveredRuns resumes, in the background, every session the
// startup repair found with a live run.
func resumeRecoveredRuns(rt *core.Runtime, recovered []store.RecoveredRun) {
	targets := resumableSessions(recovered)
	if len(targets) == 0 {
		return
	}
	log.Printf("Resuming %d session(s) with live detached runs after restart", len(targets))
	go func() {
		for _, run := range targets {
			response, err := resumeSession(context.Background(), rt, run.SessionID, run.WorktreeID)
			switch {
			case err != nil:
				log.Printf("Failed to resume session %s after restart: %v", run.SessionID, err)
			case response.Resumed:
				log.Printf("Resumed session %s (%d run(s)) after restart", run.SessionID, response.RunCount)
			}
		}
	}()
}

// resumableSessions keeps one entry per session with a run worth resuming:
// resume_session handles every run of that session itself.
func resumableSessions(recovered []store.RecoveredRun) []store.RecoveredRun {
	seen := map[string]bool{}
	var out []store.RecoveredRun
	for _, run := range recovered {
		if run.Resumable && !seen[run.SessionID] {
			seen[run.SessionID] = true
			out = append(out, run)
		}
	}
	return out
}
