package codex

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	"github.com/coollabsio/jean/internal/chat/codex/transcript"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// recoveryPollInterval is how often a turn whose connection was restored
// (or a recovered turn) polls thread/read while no event arrives.
const recoveryPollInterval = 15 * time.Second

// codexResponse is what one turn produced. Rust: CodexResponse.
type codexResponse struct {
	content        string
	threadID       string
	toolCalls      []model.ToolCall
	contentBlocks  []model.ContentBlock
	cancelled      bool
	errorEmitted   bool
	waitingForPlan bool
	usage          *model.UsageData
}

// runTurn is the Codex arm of send_chat_message: it maps the request to
// app-server params and runs the turn. Rust: commands.rs Backend::Codex arm.
func runTurn(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	reasoningEffort := ""
	if req.Effort != nil {
		reasoningEffort = codexReasoningEffort(*req.Effort, req.Model)
	}
	resp, err := executeViaServer(rt, turnParams{
		sessionID:             req.SessionID,
		worktreeID:            req.WorktreeID,
		runID:                 req.RunID,
		outputFile:            req.OutputFile,
		workingDir:            req.WorkingDir,
		existingThreadID:      req.ResumeID,
		model:                 req.Model,
		executionMode:         req.ExecutionMode,
		reasoningEffort:       reasoningEffort,
		searchEnabled:         req.ExecutionMode == "plan", // plan mode always allows web search
		addDirs:               codexAddDirs(rt, req.SessionID, req.WorktreeID),
		prompt:                req.Message,
		developerInstructions: req.SystemPrompt,
		provider:              codexProvider(rt, req.CustomProfileName),
	})
	if err != nil {
		log.Printf("execute_codex_via_server FAILED: %v", err)
		return nil, err
	}
	return &backend.TurnResult{
		Content:        resp.content,
		ResumeID:       resp.threadID,
		ToolCalls:      resp.toolCalls,
		ContentBlocks:  resp.contentBlocks,
		Cancelled:      resp.cancelled,
		WaitingForPlan: resp.waitingForPlan,
		ErrorEmitted:   resp.errorEmitted,
		Usage:          resp.usage,
	}, nil
}

// codexReasoningEffort maps Jean's effort level to Codex's reasoning
// effort ("" omits it). Rust: commands::codex_reasoning_effort.
func codexReasoningEffort(effort model.EffortLevel, modelID string) string {
	switch effort {
	case model.EffortOff, model.EffortAdaptive:
		return ""
	case model.EffortMinimal:
		return "low"
	case model.EffortUltracode:
		switch modelID {
		case "gpt-5.6", "gpt-5.6-sol", "gpt-5.6-sol-fast", "gpt-5-6-sol", "gpt-5-6-sol-fast",
			"gpt-5.6-terra", "gpt-5.6-terra-fast", "gpt-5-6-terra", "gpt-5-6-terra-fast":
			return "ultra"
		}
		return "xhigh"
	}
	value, _ := effort.EffortValue()
	return value
}

// codexProvider is the custom Codex provider profile named name, nil when
// none matches.
func codexProvider(rt *core.Runtime, name string) *preferences.CodexProviderProfile {
	if name == "" {
		return nil
	}
	prefs, err := preferences.Read(rt)
	if err != nil {
		return nil
	}
	for i := range prefs.CustomCodexProviders {
		if prefs.CustomCodexProviders[i].Name == name {
			profile := prefs.CustomCodexProviders[i]
			return &profile
		}
	}
	return nil
}

// codexAddDirs are the directories outside the worktree Codex may write:
// Jean's attachment and context dirs, the session's run dir, the skill
// roots (skill badges inject absolute SKILL.md paths), and linked projects.
// Rust builds these in release builds; debug builds added the whole data dir.
func codexAddDirs(rt *core.Runtime, sessionID, worktreeID string) []string {
	var dirs []string
	for _, sub := range []string{"pasted-images", "pasted-texts", "session-context", "git-context", "combined-contexts"} {
		dirs = append(dirs, filepath.Join(rt.DataDir, sub))
	}
	dirs = append(dirs, filepath.Join(rt.DataDir, "runs", sessionID))
	if home, err := os.UserHomeDir(); err == nil {
		for _, dir := range []string{
			filepath.Join(home, ".agents", "skills"),
			filepath.Join(home, ".codex", "skills"),
			filepath.Join(home, ".jean", "skills", "codex"),
		} {
			if _, err := os.Stat(dir); err == nil {
				dirs = append(dirs, dir)
			}
		}
	}
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if project := data.ProjectForWorktree(worktreeID); project != nil {
			for _, id := range project.LinkedProjectIDs {
				if linked := data.FindProject(id); linked != nil && strings.TrimSpace(linked.Path) != "" {
					dirs = append(dirs, linked.Path)
				}
			}
		}
	}
	return dirs
}

// resolveGitDirs returns the absolute git dir and common dir of a checkout;
// a worktree's git metadata lives outside it (issue #280). Rust:
// projects::git::resolve_git_dirs.
func resolveGitDirs(workingDir string) (gitDir, commonDir string, ok bool) {
	cmd := platform.SilentCommand("git", "rev-parse", "--git-dir", "--git-common-dir")
	cmd.Dir = workingDir
	out, err := cmd.Output()
	if err != nil {
		return "", "", false
	}
	lines := strings.Split(string(out), "\n")
	if len(lines) < 2 {
		return "", "", false
	}
	resolve := func(p string) (string, bool) {
		p = strings.TrimSpace(strings.TrimSuffix(p, "\r"))
		if !filepath.IsAbs(p) {
			p = filepath.Join(workingDir, p)
		}
		abs, err := filepath.EvalSymlinks(p)
		if err != nil {
			return "", false
		}
		abs, err = filepath.Abs(abs)
		return abs, err == nil
	}
	if gitDir, ok = resolve(lines[0]); !ok {
		return "", "", false
	}
	if commonDir, ok = resolve(lines[1]); !ok {
		return "", "", false
	}
	return gitDir, commonDir, true
}

type turnParams struct {
	sessionID, worktreeID, runID, outputFile, workingDir string
	existingThreadID, model, executionMode               string
	reasoningEffort                                      string
	searchEnabled                                        bool
	addDirs                                              []string
	prompt, developerInstructions                        string
	provider                                             *preferences.CodexProviderProfile
}

// resumeOverrideKeys are the thread/start fields thread/resume overrides.
var resumeOverrideKeys = []string{"model", "cwd", "approvalPolicy", "approvalsReviewer", "sandbox", "config", "serviceTier", "developerInstructions"}

// executeViaServer runs one turn on the shared app-server: it starts or
// resumes the thread, starts the turn, and streams its events until the
// turn ends. Rust: codex::execute_codex_via_server.
func executeViaServer(rt *core.Runtime, p turnParams) (codexResponse, error) {
	mode := orBuild(p.executionMode)
	isPlanMode, isBuildMode, isYoloMode := mode == "plan", mode == "build", mode == "yolo"
	verbosity := resolveModelVerbosity(rt)
	var autoCompactLimit *uint64
	if prefs, err := preferences.Read(rt); err == nil {
		autoCompactLimit = prefs.CodexAutoCompactTokenLimit
	}
	// Yolo turns and a mid-turn Approve (yolo) both auto-accept residual
	// command and permission prompts (issue #328).
	registry.SetCodexYoloAutoApprove(p.sessionID, isYoloMode)

	if err := server.EnsureRunning(rt); err != nil {
		return codexResponse{}, err
	}
	// The app-server outlives sessions, so its MCP registry may predate
	// ~/.codex/config.toml changes: refresh it first.
	if err := reloadMCPServersBeforeThreadStart(server.SendRequest); err != nil {
		server.DecrementUsageCount()
		return codexResponse{}, fmt.Errorf("Failed to reload Codex MCP servers: %v", err)
	}

	startParams := func() map[string]any {
		params := buildThreadStartParams(p.workingDir, p.model, p.executionMode, p.searchEnabled, p.developerInstructions, verbosity, p.provider)
		applyAgentBrowserSession(params, p.sessionID)
		applyAutoCompactTokenLimit(params, autoCompactLimit)
		return params
	}
	startNewThread := func() (string, error) {
		result, err := server.SendRequest("thread/start", startParams())
		if err != nil {
			return "", err
		}
		threadID, ok := jv.AsStr(jv.Path(result, "thread", "id"))
		if !ok {
			return "", errors.New("thread/start response missing thread.id")
		}
		log.Printf("Started new Codex thread: %s", threadID)
		return threadID, nil
	}

	var threadID string
	var err error
	if p.existingThreadID != "" {
		overrides := startParams()
		resumeParams := map[string]any{"threadId": p.existingThreadID, "persistExtendedHistory": true}
		for _, key := range resumeOverrideKeys {
			if v, ok := overrides[key]; ok {
				resumeParams[key] = v
			}
		}
		if _, rerr := server.SendRequest("thread/resume", resumeParams); rerr != nil {
			log.Printf("Failed to resume thread %s: %v, starting new thread", p.existingThreadID, rerr)
			threadID, err = startNewThread()
		} else {
			threadID = p.existingThreadID
		}
	} else {
		threadID, err = startNewThread()
	}
	if err != nil {
		// EnsureRunning counted a usage, but no session is registered.
		server.DecrementUsageCount()
		return codexResponse{}, err
	}

	var gitWritableRoots []string
	if gitDir, commonDir, ok := resolveGitDirs(p.workingDir); ok {
		gitWritableRoots = append(gitWritableRoots, gitDir)
		if commonDir != gitDir {
			gitWritableRoots = append(gitWritableRoots, commonDir)
		}
	}

	// Crash recovery finds the thread through the run entry.
	setRunCodexIDs(rt, p.sessionID, p.runID, threadID, nil, "Failed to persist codex_thread_id on run")
	// A /goal set before the first turn goes to the server now.
	flushPendingCodexGoal(rt, p.sessionID, threadID)

	turnStart := buildTurnStartParams(threadID, p.prompt, p.workingDir, p.executionMode, p.reasoningEffort, p.addDirs, gitWritableRoots, p.model)

	mailbox := server.NewMailbox()
	server.RegisterSession(threadID, server.SessionContext{SessionID: p.sessionID, WorktreeID: p.worktreeID, Events: mailbox})
	// The turn id arrives with turn/started; register for cancel now.
	registry.RegisterCodexTurn(p.sessionID, threadID, "")

	if _, err := server.SendRequest("turn/start", turnStart); err != nil {
		server.UnregisterSession(threadID)
		registry.UnregisterCodexTurn(p.sessionID)
		return codexResponse{}, fmt.Errorf("Failed to start turn: %v", err)
	}

	resp := processTurnEvents(rt, p.sessionID, p.worktreeID, p.runID, threadID, p.outputFile, isPlanMode, isBuildMode, isYoloMode, mailbox, 0, "")

	server.UnregisterSession(threadID)
	registry.UnregisterCodexTurn(p.sessionID)
	clearRunCodexTurnID(rt, p.sessionID, p.runID, "Failed to clear codex_turn_id after turn complete")

	if resp.threadID == "" {
		resp.threadID = threadID
	}
	return resp, nil
}

func setRunCodexIDs(rt *core.Runtime, sessionID, runID, threadID string, turnID *string, failure string) {
	writer, err := store.ResumeRunLogWriter(rt, sessionID, runID)
	if err != nil {
		return
	}
	defer writer.Close()
	if err := writer.SetCodexIDs(threadID, turnID); err != nil {
		log.Printf("%s: %v", failure, err)
	}
}

func clearRunCodexTurnID(rt *core.Runtime, sessionID, runID, failure string) {
	writer, err := store.ResumeRunLogWriter(rt, sessionID, runID)
	if err != nil {
		return
	}
	defer writer.Close()
	if err := writer.ClearCodexTurnID(); err != nil {
		log.Printf("%s: %v", failure, err)
	}
}

// historyWriter appends lines to the run log; a nil file drops them, as
// Rust's optional writer did.
type historyWriter struct{ file *os.File }

func openHistory(path string) historyWriter {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return historyWriter{}
	}
	return historyWriter{file}
}

func (h historyWriter) writeLine(line string) {
	if h.file != nil && line != "" {
		_, _ = h.file.WriteString(line + "\n")
	}
}

func (h historyWriter) close() {
	if h.file != nil {
		h.file.Close()
	}
}

// processTurnEvents streams the thread's events until its turn ends,
// writing the run log and emitting Jean events. pollInterval > 0 polls
// thread/read when no event arrives for that long (recovered turns).
// Rust: process_turn_events.
func processTurnEvents(rt *core.Runtime, sessionID, worktreeID, runID, threadID, outputFile string, isPlanMode, isBuildMode, isYoloMode bool, mailbox *server.Mailbox, pollInterval time.Duration, recoveryTurnID string) codexResponse {
	s := newTurnState(rt, sessionID, worktreeID, runID, threadID, isPlanMode)
	history := openHistory(outputFile)
	defer history.close()
	recoveredConnection := false

	// failFromSnapshot reports the failed turn of a snapshot.
	failFromSnapshot := func(snapshot any) {
		if turn := selectRecoveryTurn(snapshot, recoveryTurnID); turn != nil {
			s.emitError(recoveryErrorText(turn))
		}
		s.errorEmitted = true
	}

loop:
	for {
		var event server.Event
		var err error
		if deadline, ok := earliestDeadline(s); ok {
			// Wait only until the coalescing window ends, so buffered text
			// is not held back while the stream idles.
			event, err = mailbox.RecvTimeout(time.Until(deadline))
			if errors.Is(err, server.ErrTimeout) {
				s.flushCoalescers()
				continue
			}
		} else if pollInterval > 0 {
			event, err = mailbox.RecvTimeout(pollInterval)
			if errors.Is(err, server.ErrTimeout) {
				snapshot, err := server.SendRequest("thread/read", map[string]any{"threadId": threadID, "includeTurns": true})
				if err != nil {
					log.Printf("Codex recovery status poll failed: %v", err)
					continue
				}
				disposition := classifyResume(snapshot, recoveryTurnID, true)
				if disposition == dispositionActive {
					continue
				}
				if err := appendSnapshotToHistoryFile(outputFile, snapshot, recoveryTurnID, false); err != nil {
					log.Printf("Failed to append Codex snapshot after idle poll: %v", err)
				}
				switch disposition {
				case dispositionFailed:
					failFromSnapshot(snapshot)
				case dispositionInterrupted:
					s.cancelled = true
					s.serverInterrupted = true
				}
				break loop
			}
		} else {
			event, err = mailbox.Recv()
		}
		if err != nil {
			log.Printf("Event channel disconnected for session %s", sessionID)
			s.cancelled = true
			break
		}

		switch event.Kind {
		case server.Notification:
			history.writeLine(notificationToHistoryLine(event.Method, event.Params))
			s.handleNotification(event.Method, event.Params)
			if event.Method == "turn/started" {
				if turnID, ok := jv.AsStr(jv.Path(event.Params, "turn", "id")); ok {
					recoveryTurnID = turnID
					registry.RegisterCodexTurn(sessionID, threadID, turnID)
					// A turn id on the run tells crash recovery a turn was in flight.
					setRunCodexIDs(rt, sessionID, runID, threadID, &turnID, "Failed to persist codex_turn_id on run")
					// Prompts queued before the turn became steerable.
					backend.QueueService().TriggerQueueSteer(rt, model.BackendCodex, worktreeID, "", sessionID)
				}
			}

		case server.ServerRequest:
			history.writeLine(jv.Marshal(map[string]any{"method": event.Method, "id": event.ID, "params": event.Params}))
			// Approval requests emit their own events.
			s.flushCoalescers()
			handleApprovalRequest(rt, sessionID, worktreeID, event.ID, event.Method, event.Params, isBuildMode, isPlanMode, isYoloMode)

		case server.Reconnected:
			recoveredConnection = true
			if pollInterval == 0 {
				pollInterval = recoveryPollInterval
			}
			log.Printf("Codex app-server connection recovered during turn for session %s", sessionID)
			s.flushCoalescers()
			disposition := classifyResume(event.Snapshot, recoveryTurnID, true)
			if disposition != dispositionActive {
				if err := appendSnapshotToHistoryFile(outputFile, event.Snapshot, recoveryTurnID, disposition == dispositionIdle); err != nil {
					log.Printf("Failed to backfill Codex reconnect snapshot: %v", err)
				}
			}
			switch disposition {
			case dispositionActive:
				continue
			case dispositionIdle:
				s.completed = true
			case dispositionInterrupted:
				s.cancelled = true
				s.serverInterrupted = true
			case dispositionFailed:
				failFromSnapshot(event.Snapshot)
			}
			break loop

		case server.ServerDied:
			log.Printf("Codex app-server died during turn for session %s", sessionID)
			s.flushCoalescers()
			if !s.errorEmitted {
				s.emitError("Codex server connection lost. Try sending your message again.")
				s.errorEmitted = true
			}
			s.cancelled = true
			break loop
		}

		if s.completed {
			break
		}
	}

	// A reconnect snapshot may hold in-progress items; once the turn is
	// done, backfill the gap from one authoritative snapshot.
	if recoveredConnection && s.completed {
		snapshot, err := server.SendRequest("thread/read", map[string]any{"threadId": threadID, "includeTurns": true})
		if err != nil {
			log.Printf("Failed to read completed Codex reconnect snapshot: %v", err)
		} else if err := appendSnapshotToHistoryFile(outputFile, snapshot, recoveryTurnID, true); err != nil {
			log.Printf("Failed to backfill completed Codex reconnect snapshot: %v", err)
		}
	}

	s.flushCoalescers()

	// Keep partial text of a cancelled or failed run, unless a completed
	// agent_message already carries it (a second copy would duplicate it).
	if (s.cancelled || s.errorEmitted) && s.fullContent != "" && !s.receivedCompletedAgentMessage {
		history.writeLine(jv.Marshal(map[string]any{
			"type": "item.completed",
			"item": map[string]any{"type": "agent_message", "text": s.fullContent},
		}))
	}

	ok := !s.cancelled && !s.errorEmitted
	hasExecutedTools := false
	for i := range s.toolCalls {
		if s.toolCalls[i].Name != transcript.PlanToolName {
			hasExecutedTools = true
			break
		}
	}
	detectedPlainTextPlan := false
	if ok && isPlanMode && !hasExecutedTools {
		detectedPlainTextPlan = transcript.EnsurePlainTextPlanTool(&s.toolCalls, &s.blocks, s.fullContent)
	}
	if ok && isPlanMode {
		transcript.EnrichThinPlan(&s.toolCalls, &s.blocks, s.fullContent)
	}
	waitingForPlan := ok && isPlanMode && (transcript.HasPlanTool(s.toolCalls) || detectedPlainTextPlan)

	// The caller emits chat:done after it persists the run, so a refetch
	// does not restore a stale running state.
	if ok {
		// Result marker for crash recovery (store.JSONLHasResultLine).
		history.writeLine(`{"type":"result"}`)
	} else if s.serverInterrupted && !s.errorEmitted {
		// Codex ended the turn itself (e.g. a pending approval). A user
		// cancel already emitted chat:cancelled; a duplicate is harmless.
		id := runID
		s.events.Cancelled(&id, nil)
	}

	return codexResponse{
		content:        s.fullContent,
		threadID:       s.threadID,
		toolCalls:      s.toolCalls,
		contentBlocks:  s.blocks,
		cancelled:      s.cancelled,
		errorEmitted:   s.errorEmitted,
		waitingForPlan: waitingForPlan,
		usage:          s.usage,
	}
}

func earliestDeadline(s *turnState) (time.Time, bool) {
	chunk, chunkOK := s.chunk.Deadline()
	thinking, thinkingOK := s.thinking.Deadline()
	switch {
	case chunkOK && thinkingOK:
		if thinking.Before(chunk) {
			return thinking, true
		}
		return chunk, true
	case chunkOK:
		return chunk, true
	case thinkingOK:
		return thinking, true
	}
	return time.Time{}, false
}
