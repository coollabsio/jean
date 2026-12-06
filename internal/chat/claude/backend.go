package claude

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	claudecli "github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// claudeBackend is the Claude CLI chat backend: detached `claude --print`
// runs (or the steerable Claude host) tailed from the run log.
type claudeBackend struct{}

var (
	_ backend.Backend         = claudeBackend{}
	_ backend.OneShotter      = claudeBackend{}
	_ backend.Steerer         = claudeBackend{}
	_ backend.Resumer         = claudeBackend{}
	_ backend.PermissionAsker = claudeBackend{}
)

func init() {
	backend.Register(model.BackendClaude, claudeBackend{})
	core.RegisterHostMode(HostArg, runHost)
	core.CommandRequired("respond_claude_permission", []string{"session_id", "rpc_id", "approved"}, respondClaudePermission)
}

// Run executes one Claude turn: the Claude arm of send_chat_message with
// execute_claude_detached. A --resume id the CLI does not know is cleared
// from the session and the turn retried once without it.
func (claudeBackend) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	allowed := append([]string(nil), req.AllowedTools...)
	// Web tools are always allowed in plan mode.
	if req.ExecutionMode == "plan" {
		allowed = append(allowed, "WebFetch", "WebSearch")
	}
	resumeID := req.ResumeID
	for {
		pid, resp, err := executeDetached(rt, req, resumeID, allowed)
		if err != nil {
			lower := strings.ToLower(err.Error())
			staleSession := strings.Contains(lower, "session") &&
				(strings.Contains(lower, "not found") || strings.Contains(lower, "invalid") || strings.Contains(lower, "expired"))
			if staleSession && resumeID != "" {
				log.Printf("Session not found, clearing stored session ID and retrying: %s", resumeID)
				if err := clearStaleSessionID(rt, req.WorktreeID, req.SessionID); err != nil {
					return nil, fmt.Errorf("Session expired and failed to clear stale session state: %v", err)
				}
				resumeID = ""
				continue
			}
			return nil, err
		}

		if resp.sessionNotFound {
			if resumeID != "" {
				log.Printf("Claude session %s not found, clearing stored session ID and retrying without --resume", resumeID)
				if err := clearStaleSessionID(rt, req.WorktreeID, req.SessionID); err != nil {
					return nil, fmt.Errorf("Session expired and failed to clear stale session state: %v", err)
				}
				// The CLI appends to the same output file: drop the failed
				// attempt so the retry's tail starts clean.
				if err := store.TruncateRunOutputToHeader(req.OutputFile); err != nil {
					log.Printf("Failed to reset Claude output before retry: %v", err)
				}
				resumeID = ""
				continue
			}
			// Not resuming, so a retry cannot help.
			backend.NewEvents(rt, req.SessionID, req.WorktreeID).Error("Claude CLI failed: No conversation found to resume")
			resp.errorEmitted = true
		}

		if shouldClearStaleResumedSession(resumeID != "", resp) {
			log.Printf("Empty response while resuming session %s, clearing stale session ID", resumeID)
			_ = clearStaleSessionID(rt, req.WorktreeID, req.SessionID)
		}

		return &backend.TurnResult{
			Content:        resp.content,
			ResumeID:       resp.sessionID,
			ToolCalls:      resp.toolCalls,
			ContentBlocks:  resp.contentBlocks,
			Cancelled:      resp.cancelled,
			WaitingForPlan: planWaitsForApproval(req.ExecutionMode, resp),
			ErrorEmitted:   resp.errorEmitted,
			Usage:          resp.usage,
			PID:            pid,
		}, nil
	}
}

// planWaitsForApproval: a plan-mode turn with content and no pending plan
// tool waits for approval (Rust: the Claude arm and
// plan_mode_content_waits_for_approval).
func planWaitsForApproval(mode string, resp response) bool {
	if mode != "plan" || resp.content == "" {
		return false
	}
	for _, tc := range resp.toolCalls {
		if isPendingPlanToolCall(tc) {
			return false
		}
	}
	return true
}

func isPendingPlanToolCall(tc model.ToolCall) bool {
	if tc.Name != "ExitPlanMode" && tc.Name != "CodexPlan" {
		return false
	}
	return tc.Output == nil || !(strings.Contains(*tc.Output, "No such tool available") ||
		strings.Contains(*tc.Output, "not enabled in this context"))
}

func shouldClearStaleResumedSession(resuming bool, resp response) bool {
	return resuming && !resp.cancelled && resp.content == "" && len(resp.toolCalls) == 0 &&
		len(resp.contentBlocks) == 0 && resp.usage == nil
}

func clearStaleSessionID(rt *core.Runtime, worktreeID, sessionID string) error {
	return store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		if session := sessions.FindSession(sessionID); session != nil {
			session.ClaudeSessionID = nil
		}
		return nil
	})
}

// executeDetached spawns one detached Claude run and tails it. Rust:
// execute_claude_detached.
func executeDetached(rt *core.Runtime, req *backend.TurnRequest, resumeID string, allowed []string) (int, response, error) {
	ev := backend.NewEvents(rt, req.SessionID, req.WorktreeID)
	fail := func(msg string) (int, response, error) {
		log.Print(msg)
		ev.Error(msg)
		return 0, response{}, fmt.Errorf("%s", msg)
	}

	cliPath := claudecli.ResolveBinary(rt)
	if !platform.ResolvedCLIExists(cliPath) {
		return fail(fmt.Sprintf("Claude CLI not found at %s. Please complete setup in Settings > Advanced.", cliPath))
	}
	in := argsInput{
		SessionID: req.SessionID, WorktreeID: req.WorktreeID, WorkingDir: req.WorkingDir,
		ResumeID: resumeID, Model: req.Model, ExecutionMode: req.ExecutionMode,
		ThinkingLevel: req.ThinkingLevel, Effort: req.Effort, AllowedTools: allowed,
		MCPConfig: req.MCPConfig, Chrome: req.ChromeEnabled, CustomProfileName: req.CustomProfileName,
		SystemPrompt: req.SystemPrompt, CLIPath: cliPath,
	}
	args, env := buildArgs(rt, in)
	extra, err := proc.ExtraArgsFor(rt, model.BackendClaude, args)
	if err != nil {
		return fail(err.Error())
	}
	args = append(args, extra...)

	var pid int
	if useHost(rt, cliPath) {
		pid, err = spawnHost(rt, req.SessionID, cliPath, append(args, replayUserMessagesFlag), req.InputFile, req.OutputFile, req.WorkingDir, env)
	} else {
		pid, err = proc.SpawnDetachedClaude(cliPath, args, req.InputFile, req.OutputFile, req.WorkingDir, env)
	}
	if err != nil {
		return fail(fmt.Sprintf("Failed to start Claude CLI: %v", err))
	}
	// Persist the pid before tailing, for crash recovery.
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	// A pending cancel kills the process here.
	if !registry.RegisterDetachedProcess(req.SessionID, pid) {
		return pid, response{cancelled: true}, nil
	}
	resp, err := tailOutput(rt, req.SessionID, req.WorktreeID, req.OutputFile, pid)
	registry.UnregisterProcessIfOwned(req.SessionID, pid)
	if err != nil {
		return 0, response{}, err
	}
	return pid, resp, nil
}

// Steer injects text into the session's running Claude turn through the
// detached host. It fails when the run is not host-backed or the turn
// already finished; callers fall back to the queue. Rust:
// steer_text_into_claude_turn.
func (claudeBackend) Steer(_ context.Context, rt *core.Runtime, req backend.SteerRequest) error {
	if runtime.GOOS == "windows" {
		return fmt.Errorf("Claude steering is only available on macOS/Linux")
	}
	metadata, err := store.LoadMetadata(rt, req.SessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return fmt.Errorf("No metadata found for session: %s", req.SessionID)
	}
	runID := ""
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := metadata.Runs[i]
		if run.Status == model.RunRunning && run.Backend != nil && *run.Backend == model.BackendClaude {
			runID = run.RunID
			break
		}
	}
	if runID == "" {
		return fmt.Errorf("No running Claude run for session: %s", req.SessionID)
	}
	socket := hostSocketPath(rt.DataDir, req.SessionID, runID)
	// The host writes the steer to the run log on accept. Mark it first so
	// the tailer does not show it a second time when it reads that line.
	markSteerAnnounced(req.SessionID, req.Text)
	if err := sendHostSteer(socket, req.Text); err != nil {
		takeAnnouncedSteer(req.SessionID, req.Text)
		return err
	}
	backend.NewEvents(rt, req.SessionID, req.WorktreeID).Steered(req.Text)
	return nil
}

// Resume re-attaches to a Claude run that outlived Jean: it marks the run
// running, registers its pid, and tails the run log in the background.
// Rust: the Claude PID branch of resume_session.
func (claudeBackend) Resume(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	if req.Run.PID == nil {
		return backend.ResumeSkipped, nil
	}
	pid := int(*req.Run.PID)
	runID := req.Run.RunID
	err := store.WithExistingMetadataMut(rt, req.SessionID, func(m *model.SessionMetadata) {
		for i := range m.Runs {
			if m.Runs[i].RunID == runID {
				m.Runs[i].Status = model.RunRunning
			}
		}
	})
	if err != nil {
		return backend.ResumeSkipped, err
	}
	// A pending cancel kills the process here.
	if !registry.RegisterDetachedProcess(req.SessionID, pid) {
		log.Printf("Resume session %s was cancelled before tailing started", req.SessionID)
		return backend.ResumeRefused, nil
	}
	mode := ""
	if req.Run.ExecutionMode != nil {
		mode = *req.Run.ExecutionMode
	}
	go func() {
		defer req.Done()
		finishResumedRun(rt, req.SessionID, req.WorktreeID, runID, req.OutputFile, mode, pid)
	}()
	return backend.ResumeStarted, nil
}

func finishResumedRun(rt *core.Runtime, sessionID, worktreeID, runID, outputFile, mode string, pid int) {
	resp, err := tailOutput(rt, sessionID, worktreeID, outputFile, pid)
	if err != nil {
		// tailOutput already emitted chat:error.
		log.Printf("Resume Claude tail failed for run: %s, error: %v", runID, err)
		if w, werr := store.ResumeRunLogWriter(rt, sessionID, runID); werr == nil {
			if err := w.Crash(); err != nil {
				log.Printf("Failed to mark run as crashed: %v", err)
			}
			w.Close()
		}
		registry.UnregisterProcessIfOwned(sessionID, pid)
		return
	}

	completed := !resp.cancelled && !resp.errorEmitted && !resp.sessionNotFound
	hasPayload := resp.content != "" || len(resp.toolCalls) > 0 || len(resp.contentBlocks) > 0
	// Persist the run status first, then emit the terminal event, so a
	// refetch on chat:done sees the final state.
	if w, err := store.ResumeRunLogWriter(rt, sessionID, runID); err == nil {
		assistantID := core.NewUUID()
		var resumeSID *string
		if resp.sessionID != "" {
			resumeSID = &resp.sessionID
		}
		var finishErr error
		switch {
		case completed:
			finishErr = w.Complete(assistantID, resumeSID, resp.usage)
		case resp.errorEmitted && !hasPayload && !resp.cancelled && !isCLIAuthError(resp.errorText):
			// A provider rejection before output keeps the user request.
			finishErr = w.RejectWithoutOutput()
		case hasPayload:
			// Keep partial output and its resume id.
			finishErr = w.Cancel(&assistantID, resumeSID)
		default:
			finishErr = w.Cancel(nil, nil)
		}
		if finishErr != nil {
			log.Printf("Failed to finish resumed run: %v", finishErr)
		}
		w.Close()
		_ = store.DeleteInputFile(rt, sessionID, runID)
	}
	// The run is final on disk before the registry lets orphan repair look
	// at it. PID-scoped: never remove a newer run's registration.
	registry.UnregisterProcessIfOwned(sessionID, pid)

	// Exactly one terminal event: chat:error was already emitted for a
	// failed turn.
	if !resp.errorEmitted {
		backend.NewEvents(rt, sessionID, worktreeID).Done(completed && planWaitsForApproval(mode, resp))
	}
}

// isCLIAuthError reports whether a backend error means the CLI is not logged
// in. Rust: auth_failure::is_cli_auth_error (the orchestrator owns the
// listener; the resume path reads its own error).
func isCLIAuthError(errText string) bool {
	lower := strings.ToLower(errText)
	for _, marker := range []string{
		"not logged in", "please run /login", "not authenticated", "authentication required",
		"auth required", "login required", "please log in", "please login", "unauthorized",
		"token expired", "session expired", "to authenticate", "to log in again", "to login again",
		"run `claude`", "run `codex`", "run `opencode`", "run `devin`", "run `agy`",
		"run `muse login`", "launch the cli without arguments to sign in",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return strings.Contains(lower, "isn't available in this environment") && strings.Contains(lower, "login")
}
