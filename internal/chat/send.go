package chat

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/sessions"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// send_chat_message: one chat turn from prompt to persisted reply. The
// backends are behind backend.Lookup; everything around them
// (session state, run log, prompt assembly, persistence, events) is here.

const sessionNotFoundUserError = "Session not found. Please refresh the page or create a new session."

// sendChatMessage is the Send seam. A drain-started send runs the turn
// only; every other caller also reports the run end and starts the queue
// drain, after the send claim is released (a drain that starts while the
// claim is held sees the session as busy and stops).
func sendChatMessage(ctx context.Context, rt *core.Runtime, req backend.SendRequest) (model.ChatMessage, error) {
	message, sendErr := sendInner(ctx, rt, &req)
	if !req.FromQueueDrain {
		var errMsg *string
		if sendErr != nil {
			errMsg = &sendErr.Message
		}
		// Report before the drain: a queued prompt would otherwise start the
		// next run first and the report would see the session as live.
		queue := backend.QueueService()
		queue.ReportRunEnd(rt, req.SessionID, errMsg)
		queue.DrainQueue(rt, req.WorktreeID, req.WorktreePath, req.SessionID)
	}
	if sendErr != nil {
		return model.ChatMessage{}, sendErr
	}
	return message, nil
}

func notAccepted(message string) *backend.SendError {
	return &backend.SendError{Message: message, UserTurn: model.TurnNotAccepted}
}

func busyError() *backend.SendError {
	return &backend.SendError{Message: "Session already has an active request", UserTurn: model.TurnNotAccepted, Busy: true}
}

// sendInner is send_chat_message_inner. Every exit before store.StartRun
// returns NotAccepted; every exit after it emits chat:user-turn from the
// run's final state.
func sendInner(ctx context.Context, rt *core.Runtime, req *backend.SendRequest) (model.ChatMessage, *backend.SendError) {
	sid, wid, wpath := req.SessionID, req.WorktreeID, req.WorktreePath
	events := backend.NewEvents(rt, sid, wid)
	log.Printf("[SendChat] ENTRY session=%s worktree=%s model=%s execution_mode=%s", sid, wid, debugOpt(req.Model), debugOpt(req.ExecutionMode))

	if strings.TrimSpace(req.Message) == "" {
		return model.ChatMessage{}, notAccepted("Message cannot be empty")
	}
	if wpath == "" {
		return model.ChatMessage{}, notAccepted("Worktree path cannot be empty")
	}
	clearStalePendingCancelBeforeSend(sid)

	// Check managed work before taking the claim: the check counts claims,
	// so after acquisition it would reject every send as its own duplicate.
	if registry.IsSessionActivelyManaged(sid) {
		log.Printf("[SendChat] REJECTED session=%s — already actively managed (duplicate send)", sid)
		return model.ChatMessage{}, busyError()
	}
	claim, ok := registry.TryAcquireSendClaim(sid)
	if !ok {
		log.Printf("[SendChat] REJECTED session=%s — concurrent send in flight (duplicate send)", sid)
		return model.ChatMessage{}, busyError()
	}
	defer claim.Release()

	// Checked under the claim: a stop after this point finds the claim and
	// cancels the send.
	if store.IsStoppedChild(rt, sid) {
		if req.Delegated || req.FromQueueDrain {
			log.Printf("[SendChat] REJECTED session=%s — stopped with its lead", sid)
			return model.ChatMessage{}, &backend.SendError{Message: "Session was stopped together with the session that started it", UserTurn: model.TurnNotAccepted, Busy: true}
		}
		if err := store.ReleaseStoppedChild(rt, sid); err != nil {
			return model.ChatMessage{}, notAccepted(err.Error())
		}
	}

	session, err := store.LoadSession(rt, wid, sid)
	if errors.Is(err, store.ErrSessionNotFound) {
		log.Printf("[SendChat] EXIT session=%s reason=session_not_found", sid)
		events.Error(sessionNotFoundUserError)
		index, _ := store.LoadIndex(rt, wid)
		ids := make([]string, len(index.Sessions))
		for i := range index.Sessions {
			ids[i] = strconv.Quote(index.Sessions[i].ID)
		}
		err = fmt.Errorf("%w. Available sessions: [%s]", err, strings.Join(ids, ", "))
	}
	if err != nil {
		return model.ChatMessage{}, notAccepted(err.Error())
	}

	// Never run deleted sessions or inactive worktrees (MCP, UI, queue);
	// checked before any side effect.
	if err := ensureSessionCanRun(sid, session.ArchivedAt, wid, sessions.WorktreeArchivedAt(rt, wid)); err != nil {
		log.Printf("[SendChat] REJECTED session=%s — %v", sid, err)
		events.Error(err.Error())
		return model.ChatMessage{}, notAccepted(err.Error())
	}

	if err := startAutoNaming(rt, req, &session); err != nil {
		return model.ChatMessage{}, notAccepted(err.Error())
	}

	userMessageID := core.NewUUID()
	sessionName, sessionOrder := session.Name, session.Order

	// Non-UI callers often omit per-turn settings: fall back to the
	// session's saved choices. Explicit values stay one-shot overrides.
	prefs := loadPreferences(rt)
	turnModel := resolveSendModel(req.Model, session.SelectedModel, nil)
	var prefsDefaultMode *string
	if prefs != nil {
		prefsDefaultMode = &prefs.DefaultExecutionMode
	}
	executionMode := resolveSendExecutionMode(req.ExecutionMode, session.SelectedExecutionMode,
		defaultExecutionModeForWorktree(rt, wid, prefsDefaultMode))

	effectiveBackend := parseSendBackend(req.Backend, session.Backend)
	// The model string always wins over the session's backend.
	if turnModel != nil {
		effectiveBackend = inferBackendFromModel(*turnModel, effectiveBackend)
	}
	thinkingLevel, effortLevel := resolveSendReasoning(effectiveBackend, req.ThinkingLevel, req.EffortLevel,
		session.SelectedThinkingLevel, session.SelectedEffortLevel)
	if executionMode != nil {
		if err := store.ValidateExecutionPolicy(*executionMode, effectiveBackend); err != nil {
			return model.ChatMessage{}, notAccepted(err.Error())
		}
	}
	customProfileName := resolveSendProvider(req.CustomProfileName, session.SelectedProvider, func() *string {
		return defaultProviderForBackend(rt, wid, effectiveBackend, prefs)
	})

	// Final model fallback: the preference default of the resolved backend
	// (sessions from before selected_model was saved).
	if turnModel == nil {
		if effectiveBackend == model.BackendCodex && customProfileName != nil {
			turnModel = backend.DefaultModelForBackend(effectiveBackend, prefs)
		} else {
			turnModel = backend.ResolveDefaultModelForBackend(ctx, rt, effectiveBackend, prefs)
		}
		if effectiveBackend == model.BackendCodex && turnModel != nil {
			resolved := *turnModel
			if err := mutateSession(rt, wid, sid, func(s *model.Session) { s.SelectedModel = &resolved }); err != nil {
				return model.ChatMessage{}, notAccepted(err.Error())
			}
		}
	}
	if effectiveBackend == model.BackendDevin && session.DevinLocation == model.DevinCloud {
		turnModel = core.Ptr(session.DevinCloudModel())
	}
	log.Printf("[SendChat] resolved session=%s model=%s backend=%s execution_mode=%s", sid, debugOpt(turnModel), effectiveBackend, debugOpt(executionMode))

	// Notify clients only after inherited settings are resolved, so remote
	// and MCP turns show the mode that actually runs.
	emit(rt, "chat:sending", sendingEvent{
		ExecutionMode: executionMode, SessionID: sid, UserMessage: req.Message,
		UserMessageID: userMessageID, WorktreeID: wid,
	})

	// Run-log reload picks the parser from session.backend: keep it in sync
	// when the model moved the session to another backend.
	if effectiveBackend != session.Backend {
		if err := mutateSession(rt, wid, sid, func(s *model.Session) { s.Backend = effectiveBackend }); err != nil {
			return model.ChatMessage{}, notAccepted(err.Error())
		}
	}
	// Clear the previous turn's completion flags, so a web reload during
	// this turn shows no approve buttons.
	if err := mutateSession(rt, wid, sid, clearStaleTurnState); err != nil {
		return model.ChatMessage{}, notAccepted(err.Error())
	}

	// Pi once stored Jean's own session id as its resume id; drop it.
	if session.PiSessionID != nil && *session.PiSessionID == sid {
		_ = mutateSession(rt, wid, sid, func(s *model.Session) { s.PiSessionID = nil })
		session.PiSessionID = nil
	}

	plan := planResume(rt, &session, effectiveBackend, customProfileName)
	messageForBackend := req.Message
	if plan.handoff {
		messageForBackend = buildHandoffMessage(rt, sid, wid, req.Message, plan, effectiveBackend, customProfileName)
	}
	messageForBackend = withInterruptedTurnNote(plan.previousMetadata, messageForBackend)

	writer, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: sid, WorktreeID: wid, SessionName: sessionName, Order: sessionOrder,
		UserMessageID: userMessageID, UserMessage: req.Message,
		Model: turnModel, ExecutionMode: executionMode,
		ThinkingLevel:     runThinkingLevel(effectiveBackend, thinkingLevel),
		EffortLevel:       runEffortLevel(effectiveBackend, effortLevel),
		Backend:           core.Ptr(effectiveBackend),
		CustomProfileName: customProfileName,
	})
	if err != nil {
		return model.ChatMessage{}, notAccepted(err.Error())
	}
	defer writer.Close()
	runID := writer.RunID()
	// Every client and the MCP server send the investigation prompt through
	// here, so the built-in step itself tells that a review will follow.
	if strings.Contains(req.Message, preferences.DefaultInvestigateIssueCoderabbitPrompt) {
		if err := projects.LabelCodeRabbitReview(rt, wid); err != nil {
			log.Printf("Failed to add the CodeRabbit label to worktree %s: %v", wid, err)
		}
	}
	if needsSyntheticReply(effectiveBackend) {
		// The reply reaches the run log only when the turn ends: keep it in
		// memory meanwhile, for clients that reconnect mid-turn (#1021).
		store.BeginLiveReply(sid, runID)
		defer store.EndLiveReply(sid, runID)
	}

	// Recent sessions come from run metadata: invalidate once the run is
	// durable. The new run also clears the finished/unread state.
	rt.EmitCacheInvalidation("recent-worktrees", "unread-sessions")
	// Drop an auth failure left over from an earlier turn of this session.
	takeAuthFailure(sid)

	inputFile, err := writer.InputFilePath()
	if err != nil {
		return model.ChatMessage{}, withdrawUnstartedRun(rt, writer, sid, wid, err.Error())
	}
	outputFile, err := writer.OutputFilePath()
	if err != nil {
		return model.ChatMessage{}, withdrawUnstartedRun(rt, writer, sid, wid, err.Error())
	}

	attachCheckpoint(rt, req, runID, userMessageID, sessionName, sessionOrder)

	// The input file holds the effective prompt; the hidden handoff is never
	// stored as the visible user message.
	if _, err := store.WriteInputFile(rt, sid, runID, messageForBackend); err != nil {
		return model.ChatMessage{}, withdrawUnstartedRun(rt, writer, sid, wid, err.Error())
	}

	var parallelPrompt *string
	if req.ParallelExecutionPrompt != nil && strings.TrimSpace(*req.ParallelExecutionPrompt) != "" {
		parallelPrompt = upgradeLegacyParallelExecutionPrompt(req.ParallelExecutionPrompt)
	}
	includeRecap := req.IncludeRecap == nil || *req.IncludeRecap

	turn := &backend.TurnRequest{
		SessionID: sid, WorktreeID: wid, WorkingDir: wpath, RunID: runID,
		InputFile: inputFile, OutputFile: outputFile,
		ResumeID:          deref(plan.resumeID),
		Message:           messageForBackend,
		Model:             deref(turnModel),
		ExecutionMode:     deref(executionMode),
		ThinkingLevel:     thinkingLevel,
		Effort:            effortLevel,
		CustomProfileName: deref(customProfileName),
		AllowedTools:      req.AllowedTools,
		ChromeEnabled:     req.ChromeEnabled != nil && *req.ChromeEnabled,
		Devin: backend.DevinOptions{
			Location:        session.DevinLocation,
			ConfigOverrides: session.DevinConfigOverrides,
		},
		OnPID: func(pid int) {
			if err := writer.SetPID(uint32(pid)); err != nil {
				log.Printf("Failed to persist PID %d for run %s: %v", pid, runID, err)
			}
		},
	}
	turn.SystemPrompt = assembleSystemPrompt(rt, promptRequest{
		SessionID: sid, WorktreeID: wid, Backend: effectiveBackend,
		ExecutionMode: deref(executionMode), AILanguage: deref(req.AILanguage),
		ParallelPrompt: parallelPrompt, IncludeRecap: includeRecap,
		DevinLocal: session.DevinLocation == model.DevinLocal,
		// A run that another session started has no parallel prompt: only the
		// user can press the button.
		ProposeParallel: parallelPrompt != nil,
	})
	mcpConfig := req.MCPConfig
	if mcpConfig == nil && req.DefaultMCPConfig {
		mcpConfig = defaultMCPConfig(ctx, rt, &session, wid, wpath, effectiveBackend, prefs)
	}
	turn.MCPConfig = deref(turnMCPConfig(ctx, rt, sid, effectiveBackend, session.DevinLocation, mcpConfig))
	if effectiveBackend == model.BackendMuse {
		// Muse takes MCP servers per session (session/start config.mcpServers).
		turn.JeanMCPEntry = buildJeanMCPEntry(ctx, rt, sid)
	}

	// The turn outlives the request: a client that disconnects does not
	// cancel it (cancel_chat_message does).
	runCtx := context.WithoutCancel(ctx)
	// OpenCode runs over HTTP: register a cancel flag before the turn starts
	// so cancel_process finds it at once.
	var cancelFlag *registry.CancelFlag
	if effectiveBackend == model.BackendOpencode {
		cancelFlag = registry.NewCancelFlag(runCtx)
		if !registry.RegisterCancelFlag(sid, cancelFlag) {
			log.Printf("[SendChat] EXIT session=%s reason=pre_cancelled_opencode", sid)
			return model.ChatMessage{}, withdrawUnstartedRun(rt, writer, sid, wid, "Request cancelled")
		}
		runCtx = cancelFlag.Context()
	}

	result, runErr := runTurn(runCtx, rt, effectiveBackend, turn)
	if runErr != nil {
		// Keep the partial reply of a turn that failed mid-run, so history
		// shows it instead of "Response lost" (#1021).
		if result != nil && needsSyntheticReply(effectiveBackend) && (strings.TrimSpace(result.Content) != "" || len(result.ToolCalls) > 0) {
			store.AppendSyntheticReply(outputFile, result.Content, result.ContentBlocks, result.ToolCalls, strings.TrimSpace(messageForBackend), effectiveBackend == model.BackendOpencode)
		}
		return model.ChatMessage{}, failedTurn(rt, writer, req, effectiveBackend, cancelFlag, runErr)
	}

	// Clear the registry state this send owns: after cancel a newer send may
	// own the session's entries (#329). Devin, Kiro and Copilot clean
	// their own per-turn flag.
	if !savesOwnResumeID(effectiveBackend) {
		registry.CleanupOwnedSessionRegistrations(sid, result.PID, cancelFlag)
	}

	// Backends without a tailed JSONL stream get a synthetic reply in the
	// run log so history reload rebuilds the reply. Cancelled turns stay out
	// of visible history. Compare against the effective prompt: a backend
	// echoes the hidden handoff too.
	if needsSyntheticReply(effectiveBackend) && !result.Cancelled {
		store.AppendSyntheticReply(outputFile, result.Content, result.ContentBlocks, result.ToolCalls, strings.TrimSpace(messageForBackend), effectiveBackend == model.BackendOpencode)
	}
	if err := store.DeleteInputFile(rt, sid, runID); err != nil {
		log.Printf("Failed to delete input file: %v", err)
	}

	return finishTurn(rt, writer, req, turnOutcome{
		backend: effectiveBackend, executionMode: deref(executionMode), userMessageID: userMessageID,
	}, result)
}

// runTurn runs the backend and turns a panic into errTurnPanicked.
func runTurn(ctx context.Context, rt *core.Runtime, b model.Backend, turn *backend.TurnRequest) (result *backend.TurnResult, err error) {
	impl, err := backend.Lookup(b)
	if err != nil {
		return nil, err
	}
	if err := backend.CheckEnabled(rt, b); err != nil {
		return nil, err
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("[SendChat] backend %s panicked: %v", b, recovered)
			result, err = nil, errTurnPanicked
		}
	}()
	// Full access given to an earlier turn must not carry over.
	registry.SetYoloAutoApprove(turn.SessionID, turn.ExecutionMode == "yolo")
	result, err = impl.Run(ctx, rt, turn)
	if err == nil && result == nil {
		result = &backend.TurnResult{}
	}
	return result, err
}

var errTurnPanicked = turnPanicError{}

type turnPanicError struct{}

func (turnPanicError) Error() string {
	return "CLI execution thread closed unexpectedly (possible crash or panic)"
}

// failedTurn handles a backend that returned an error (or panicked). The
// CLI may have finished anyway (tail timed out): then the run is salvaged
// as completed with its resume id (#209); otherwise it is crashed, and a
// partial resume id is still kept so the next send can resume.
func failedTurn(rt *core.Runtime, writer *store.RunLogWriter, req *backend.SendRequest, b model.Backend, cancelFlag *registry.CancelFlag, runErr error) *backend.SendError {
	sid, wid, runID := req.SessionID, req.WorktreeID, writer.RunID()
	_, panicked := runErr.(turnPanicError)
	reason := "thread_error"
	if panicked {
		reason = "thread_panic"
	}
	log.Printf("[SendChat] EXIT session=%s reason=%s error=%v", sid, reason, runErr)
	if cancelFlag != nil {
		// Before the cleanup below, which drops the registry entry it reads.
		persistOpenCodeSessionIDAfterError(rt, wid, sid)
	}
	registry.CleanupOwnedSessionRegistrations(sid, registry.AnyProcess, cancelFlag)

	switch {
	case cancelFlag != nil && !panicked:
		// A set flag means cancel_process already marked the run cancelled.
		if !cancelFlag.Cancelled() {
			if err := writer.MarkCrashed(); err != nil {
				log.Printf("Failed to mark OpenCode run as crashed: %v", err)
			}
		}
	default:
		partial := store.ExtractSessionIDFromJSONL(rt, sid, runID)
		if store.JSONLHasResultLine(rt, sid, runID) {
			log.Printf("[SendChat] CLI completed despite %s for session=%s, salvaging run", reason, sid)
			if err := writer.Complete(core.NewUUID(), partial, nil); err != nil {
				log.Printf("Failed to complete salvaged run: %v", err)
			}
			// After a panic the run is only completed.
			if partial != nil && !panicked {
				if err := mutateSession(rt, wid, sid, func(s *model.Session) {
					setResumeID(s, b, *partial)
					applyNonWaitingCompletionState(s)
				}); err != nil {
					log.Printf("Failed to save salvaged resume ID (will recover on restart): %v", err)
				}
			}
			store.EmitSessionsCacheInvalidation(rt)
		} else {
			if err := writer.MarkCrashed(); err != nil {
				log.Printf("Failed to mark run as crashed after %s: %v", reason, err)
			}
			if partial != nil {
				_ = mutateSession(rt, wid, sid, func(s *model.Session) { setResumeID(s, b, *partial) })
			}
		}
	}
	// The hidden handoff/history payload must not stay on disk.
	if err := store.DeleteInputFile(rt, sid, runID); err != nil {
		log.Printf("Failed to delete input file after %s: %v", reason, err)
	}
	userTurn := emitUserTurnOutcome(rt, sid, wid, runID)
	return &backend.SendError{Message: runErr.Error(), UserTurn: userTurn}
}

// turnOutcome is what finishTurn needs from the send besides the result.
type turnOutcome struct {
	backend       model.Backend
	executionMode string
	userMessageID string
}

// finishTurn persists a finished turn: run log status, resume id,
// completion state, events.
func finishTurn(rt *core.Runtime, writer *store.RunLogWriter, req *backend.SendRequest, t turnOutcome, result *backend.TurnResult) (model.ChatMessage, *backend.SendError) {
	sid, wid, runID := req.SessionID, req.WorktreeID, writer.RunID()

	// Instant cancels with less than 10 bytes and no tools stay out of history.
	hasMeaningfulContent := len(result.Content) >= 10
	hasToolCalls := len(result.ToolCalls) > 0
	hasContentBlocks := len(result.ContentBlocks) > 0
	hasAssistantPayload := result.Content != "" || hasToolCalls || hasContentBlocks
	hasVisibleCodexArtifacts := result.Cancelled && t.backend == model.BackendCodex && !hasAssistantPayload &&
		store.BackendRunLogHasVisibleArtifacts(rt, model.BackendCodex, sid, runID, t.executionMode == "plan")
	hasResumeWorthyPayload := hasAssistantPayload || hasVisibleCodexArtifacts
	resumeID := result.ResumeID
	cancelled := result.Cancelled

	// The backend emitted chat:error. After partial output, keep the reply
	// and resume id by finishing as cancelled-with-content. With no output
	// the prompt stays as a failed attempt, unless the user is not logged
	// in: then it is withdrawn (back to the composer) to resend after login.
	if result.ErrorEmitted && hasAssistantPayload {
		cancelled = true
	}
	if result.ErrorEmitted && !hasAssistantPayload && !cancelled {
		var err error
		if takeAuthFailure(sid) {
			err = writer.Cancel(nil, nil)
		} else {
			err = writer.RejectWithoutOutput()
		}
		if err != nil {
			log.Printf("Failed to record provider rejection: %v", err)
		}
		log.Printf("[SendChat] EXIT session=%s reason=error_emitted", sid)
		emitUserTurnOutcome(rt, sid, wid, runID)
		return cancelledReply(sid), nil
	}

	persistedResumeID := resumeIDForPersistedClaudeRun(t.backend, resumeID, hasResumeWorthyPayload)

	if cancelled && !hasMeaningfulContent && !hasToolCalls && !hasContentBlocks && !hasVisibleCodexArtifacts {
		if err := writer.Cancel(nil, persistedResumeID); err != nil {
			log.Printf("Failed to cancel run log: %v", err)
		}
		// Keep the resume id so the next run resumes the context, and remove
		// the user message (undo send: the frontend restores the draft).
		if err := mutateSession(rt, wid, sid, func(s *model.Session) {
			if resumeID != "" && (t.backend != model.BackendClaude || hasAssistantPayload) && !savesOwnResumeID(t.backend) {
				// Devin and Kiro save its id before prompting; a cancelled worker must
				// not replace a newer turn's id.
				setResumeID(s, t.backend, resumeID)
			}
			undoCancelledUserMessage(s, t.userMessageID)
		}); err != nil {
			log.Printf("[SendChat] Failed to save session state after cancel session=%s (non-fatal): %v", sid, err)
		}
		log.Printf("[SendChat] EXIT session=%s reason=cancelled_no_content", sid)
		emitUserTurnOutcome(rt, sid, wid, runID)
		return cancelledReply(sid), nil
	}

	hasContent := result.Content != ""
	hasBlockingTool, hasQuestionTool, hasPlanTool := false, false, false
	for i := range result.ToolCalls {
		call := &result.ToolCalls[i]
		// OpenCode handles questions during the turn. They cannot block
		// completion or take precedence over a plan awaiting approval.
		if t.backend == model.BackendOpencode && call.Name == "question" {
			continue
		}
		hasBlockingTool = hasBlockingTool || isPendingBlockingToolCallForMode(call, t.executionMode)
		hasQuestionTool = hasQuestionTool || isPendingQuestionToolCall(call)
		hasPlanTool = hasPlanTool || isPendingPlanToolCall(call)
	}
	waitingForPlan := planModeContentWaitsForApproval(t.backend, t.executionMode, hasContent, hasPlanTool)
	if t.backend == model.BackendCommandcode {
		waitingForPlan = result.WaitingForPlan
	}
	if t.executionMode == "plan" && (waitingForPlan || hasBlockingTool) && store.IsReadOnlyChild(rt, sid) {
		waitingForPlan, hasBlockingTool = false, hasQuestionTool
	}

	assistantID := core.NewUUID()
	reply := model.ChatMessage{
		ID: assistantID, SessionID: sid, Role: model.RoleAssistant,
		Content: result.Content, Timestamp: core.NowSecs(),
		ToolCalls: result.ToolCalls, ContentBlocks: result.ContentBlocks,
		Cancelled: cancelled, Usage: result.Usage,
	}
	if reply.ToolCalls == nil {
		reply.ToolCalls = []model.ToolCall{}
	}
	// The run log is written; the reply to the client carries capped outputs.
	model.CapToolOutputs(reply.ToolCalls)
	store.PreserveScreenshots(rt, runID, &reply)

	if cancelled {
		if err := writer.Cancel(&assistantID, persistedResumeID); err != nil {
			log.Printf("Failed to cancel run log: %v", err)
		}
	} else if err := writer.Complete(assistantID, persistedResumeID, result.Usage); err != nil {
		log.Printf("Failed to complete run log: %v", err)
	}

	// Non-fatal: the run log is final already, and startup recovery restores
	// the resume id and completion state (#209). Failing here would make the
	// frontend roll back a turn that ran.
	if err := mutateSession(rt, wid, sid, func(s *model.Session) {
		if resumeID != "" && hasResumeWorthyPayload && !savesOwnResumeID(t.backend) {
			// Devin's and Kiro's ids were saved by its worker before prompting.
			setResumeID(s, t.backend, resumeID)
		}
		applyCompletionState(s, completionState{
			cancelled:       cancelled,
			hasBlockingTool: hasBlockingTool,
			hasQuestionTool: hasQuestionTool,
			waitingForPlan:  waitingForPlan,
			assistantID:     assistantID,
		})
	}); err != nil {
		log.Printf("[SendChat] Failed to save session state for session=%s (non-fatal, will recover on restart): %v", sid, err)
	}

	store.EmitSessionsCacheInvalidation(rt)

	// Claude runs a /goal loop to completion inside one run, so a finished
	// run means the goal is met, impossible, or cleared; only a bare /goal
	// status check leaves it active.
	if t.backend == model.BackendClaude && !cancelled && strings.TrimSpace(req.Message) != "/goal" {
		clearClaudeGoalBanner(rt, wid, sid)
	}

	// Claude, Codex, Devin and Kiro get the authoritative chat:done after the run
	// log and session are persisted; it carries the plain-text plan state.
	if !cancelled && (t.backend == model.BackendClaude || t.backend == model.BackendCodex || savesOwnResumeID(t.backend)) {
		var statusVersion *uint64
		if metadata, err := store.LoadMetadata(rt, sid); err == nil && metadata != nil {
			statusVersion = &metadata.StatusVersion
		}
		emit(rt, "chat:done", backend.RunDoneEvent{
			RunID: runID, SessionID: sid, StatusVersion: statusVersion,
			WaitingForPlan: waitingForPlan, WorktreeID: wid,
		})
	}

	if cancelled {
		log.Printf("[SendChat] EXIT session=%s reason=cancelled_with_content", sid)
		emitUserTurnOutcome(rt, sid, wid, runID)
	} else {
		log.Printf("[SendChat] EXIT session=%s reason=success", sid)
	}
	return reply, nil
}

type completionState struct {
	cancelled, hasBlockingTool, hasQuestionTool, waitingForPlan bool
	assistantID                                                 string
}

// applyCompletionState is the single authoritative write of the session's
// waiting state after a turn; both native and web clients read it.
func applyCompletionState(s *model.Session, c completionState) {
	switch {
	case c.cancelled:
		// A cancel leaves the waiting and reviewing state as it was.
	case queuedPromptSkipsPlanWait(len(s.QueuedMessages) > 0, c.hasQuestionTool, c.hasBlockingTool || c.waitingForPlan):
		// A queued prompt is an explicit "continue now": the drain that runs
		// right after this write must be able to dequeue it.
		applyNonWaitingCompletionState(s)
	case c.hasBlockingTool:
		kind := "plan"
		if c.hasQuestionTool {
			kind = "question"
		}
		markWaiting(s, kind)
		if !c.hasQuestionTool {
			s.PendingPlanMessageID = core.Ptr(c.assistantID)
		}
	case c.waitingForPlan:
		markWaiting(s, "plan")
		s.PendingPlanMessageID = core.Ptr(c.assistantID)
	default:
		applyNonWaitingCompletionState(s)
	}
}

func markWaiting(s *model.Session, kind string) {
	s.WaitingForInput = true
	s.IsReviewing = false
	if s.StatusOverride != nil && *s.StatusOverride == "review" {
		s.StatusOverride = nil
	}
	s.WaitingForInputType = &kind
}

// cancelledReply is the minimal cancelled message the UI gets when nothing
// is persisted.
func cancelledReply(sessionID string) model.ChatMessage {
	return model.ChatMessage{
		ID: core.NewUUID(), SessionID: sessionID, Role: model.RoleAssistant,
		Timestamp: core.NowSecs(), ToolCalls: []model.ToolCall{}, Cancelled: true,
	}
}

// clearStaleTurnState resets what the previous turn left: completion
// flags, permission denials, and a manual status pin.
func clearStaleTurnState(s *model.Session) {
	s.WaitingForInput = false
	s.IsReviewing = false
	s.PendingPermissionDenials = []model.PermissionDenial{}
	s.DeniedMessageContext = nil
	s.StatusOverride = nil
	s.WaitingForInputType = nil
}

// resumePlan is how the turn continues the backend's conversation.
type resumePlan struct {
	// resumeID is the native id to resume; nil starts a new conversation.
	resumeID *string
	// handoff: the provider (or Claude profile) changed, so the history is
	// prepended to the prompt.
	handoff, profileHandoff bool
	previousBackend         *model.Backend
	previousProfile         *string
	previousMetadata        *model.SessionMetadata
}

// planResume picks the resume id for the turn. On a provider switch the
// target backend always starts fresh: its old conversation lacks what ran
// elsewhere, which the handoff injects. A changed Claude profile or custom
// Codex provider also needs a new conversation.
func planResume(rt *core.Runtime, session *model.Session, b model.Backend, customProfile *string) resumePlan {
	var plan resumePlan
	if metadata, err := store.LoadMetadata(rt, session.ID); err == nil {
		plan.previousMetadata = metadata
	}
	if plan.previousMetadata != nil {
		plan.previousBackend = latestCompletedBackend(plan.previousMetadata)
		plan.previousProfile = latestCompletedCustomProfile(plan.previousMetadata)
	}
	backendHandoff := shouldInjectHandoff(plan.previousBackend, b)
	plan.profileHandoff = shouldInjectClaudeProfileHandoff(b, plan.previousBackend, plan.previousProfile, customProfile)
	plan.handoff = backendHandoff || plan.profileHandoff

	resumeID := sessionResumeID(session, b)
	profileChanged := (b == model.BackendClaude || b == model.BackendCodex) && resumeID != nil &&
		!equalOptional(plan.previousProfile, customProfile)
	if plan.handoff || profileChanged {
		if b == model.BackendCodex {
			log.Printf("[SendChat] Codex starting new thread session=%s (profile_changed=%t handoff=%t)", session.ID, profileChanged, plan.handoff)
		}
		resumeID = nil
	}
	plan.resumeID = resumeID
	return plan
}

// buildHandoffMessage prepends the hidden provider-switch handoff; the plain
// message when there is no history to hand off.
func buildHandoffMessage(rt *core.Runtime, sid, wid, message string, plan resumePlan, current model.Backend, customProfile *string) string {
	history := buildHandoffHistoryText(rt, sid, plan.previousMetadata)
	if strings.TrimSpace(history) == "" {
		log.Printf("[SendChat] provider-switch handoff requested but history empty session=%s current=%s", sid, current)
		return message
	}
	if plan.previousBackend == nil {
		return message
	}
	template := preferences.DefaultProviderSwitchHandoffPrompt
	if prefs := loadPreferences(rt); prefs != nil {
		custom := projects.EffectiveMagicFor(rt, prefs, wid, "").MagicPrompts.ProviderSwitchHandoff
		if custom != nil && strings.TrimSpace(*custom) != "" {
			template = *custom
		}
	}
	var prompt string
	if plan.profileHandoff {
		prompt = buildClaudeProfileHandoffPrompt(template, plan.previousProfile, customProfile, history)
	} else {
		prompt = buildHandoffPrompt(template, *plan.previousBackend, current, history)
	}
	log.Printf("[SendChat] injecting hidden provider-switch handoff session=%s previous=%s current=%s history_chars=%d",
		sid, *plan.previousBackend, current, len([]rune(history)))
	return prependHiddenHandoff(message, prompt)
}

// turnMCPConfig always injects Jean MCP for the backends that honor a
// runtime MCP config, so sends without a frontend config (magic, MCP) keep
// Jean MCP enabled. Cloud Devin gets none.
func turnMCPConfig(ctx context.Context, rt *core.Runtime, sid string, b model.Backend, location model.DevinLocation, frontend *string) *string {
	switch {
	case b == model.BackendClaude || b == model.BackendGrok || b == model.BackendCursor || b == model.BackendKiro || b == model.BackendCopilot ||
		(b == model.BackendDevin && location == model.DevinLocal):
		if merged := mergeIntoMCPConfig(ctx, rt, sid, frontend); merged != nil {
			return merged
		}
		return frontend
	case b == model.BackendDevin:
		return nil
	}
	return frontend
}

// attachCheckpoint snapshots the worktree before the agent can change it,
// so the user can review and restore files later. Failures do not stop the
// turn. Server projects use a non-git scratch folder: no checkpoints.
func attachCheckpoint(rt *core.Runtime, req *backend.SendRequest, runID, userMessageID, sessionName string, order uint32) {
	if projects.IsServerWorktree(rt, req.WorktreeID) {
		return
	}
	checkpoint, err := projects.CreateCheckpoint(rt, projects.CreateCheckpointArgs{
		WorktreeID: req.WorktreeID, WorktreePath: req.WorktreePath, SessionID: req.SessionID,
		RunID: &runID, UserMessageID: &userMessageID, UserMessage: req.Message,
	})
	if err != nil {
		log.Printf("[Checkpoint] create failed session=%s run=%s: %v", req.SessionID, runID, err)
		return
	}
	id := checkpoint.ID
	if err := store.WithMetadataMut(rt, req.SessionID, req.WorktreeID, sessionName, order, func(m *model.SessionMetadata) error {
		if run := m.FindRun(runID); run != nil {
			run.CheckpointID = &id
		}
		return nil
	}); err != nil {
		log.Printf("[Checkpoint] failed to attach id to run %s: %v", runID, err)
	}
	emit(rt, "checkpoint:created", checkpointCreatedEvent{
		CheckpointID: id, RunID: runID, SessionID: req.SessionID,
		UserMessageID: userMessageID, WorktreeID: req.WorktreeID,
	})
}

// savesOwnResumeID: Devin, Kiro and Copilot run attached ACP turns that save their
// session id before prompting and write their own run log result line.
func savesOwnResumeID(b model.Backend) bool {
	return b == model.BackendDevin || b == model.BackendKiro || b == model.BackendCopilot
}

// needsSyntheticReply: backends whose reply is not tailed from a JSONL
// stream. Unix Grok, Kimi, Muse and Pi hosts write their stream and a
// result marker, so a synthetic line would double the content; Devin
// and Kiro write their own.
func needsSyntheticReply(b model.Backend) bool {
	switch b {
	case model.BackendOpencode, model.BackendCursor, model.BackendCommandcode:
		return true
	case model.BackendPi, model.BackendGrok, model.BackendKimi, model.BackendMuse:
		return !unixHosts
	}
	return false
}

// persistOpenCodeSessionIDAfterError keeps the live OpenCode session id of
// a failed run: the server may still finish the turn, and the next send
// must resume that context.
func persistOpenCodeSessionIDAfterError(rt *core.Runtime, wid, sid string) {
	opencodeID, ok := registry.OpenCodeSessionID(sid)
	if !ok {
		return
	}
	if err := mutateSession(rt, wid, sid, func(s *model.Session) {
		setResumeID(s, model.BackendOpencode, opencodeID)
	}); err != nil {
		log.Printf("Failed to persist OpenCode session id after error: %v", err)
	}
}

// clearStalePendingCancelBeforeSend drops a cancel queued for an idle
// session, so it cannot stop this fresh send.
func clearStalePendingCancelBeforeSend(sid string) {
	if !registry.HasActiveSend(sid) && !registry.IsSessionActivelyManaged(sid) && registry.ClearPendingCancel(sid) {
		log.Printf("Cleared stale pending cancel before fresh send: %s", sid)
	}
}

// withdrawUnstartedRun: the run is recorded but nothing ran. Hide it and
// hand the prompt back.
func withdrawUnstartedRun(rt *core.Runtime, writer *store.RunLogWriter, sid, wid, message string) *backend.SendError {
	log.Printf("[SendChat] EXIT session=%s reason=run_setup_failed error=%s", sid, message)
	if err := writer.Cancel(nil, nil); err != nil {
		log.Printf("Failed to withdraw unstarted run: %v", err)
	}
	_ = store.DeleteInputFile(rt, sid, writer.RunID())
	userTurn := emitUserTurnOutcome(rt, sid, wid, writer.RunID())
	return &backend.SendError{Message: message, UserTurn: userTurn}
}

// emitUserTurnOutcome reads the run's final state and tells every client
// what happened to the prompt. Called once per send, after the run log and
// session are final.
func emitUserTurnOutcome(rt *core.Runtime, sid, wid, runID string) model.UserTurnOutcome {
	metadata, _ := store.LoadMetadata(rt, sid)
	var run *model.RunEntry
	if metadata != nil {
		run = metadata.FindRun(runID)
	}
	outcome := model.TurnWithdrawn
	event := backend.UserTurnEvent{SessionID: sid, WorktreeID: wid, RunID: runID, EmittedAtMs: nowMillis()}
	if run == nil {
		log.Printf("[SendChat] run %s missing when reporting user turn; treating as withdrawn", runID)
	} else {
		outcome = run.UserTurnOutcome()
		event.UserMessageID = run.UserMessageID
		event.Failed = run.UserTurnFailed()
	}
	if metadata != nil {
		event.StatusVersion = metadata.StatusVersion
	}
	event.UserTurn = outcome
	event.RestoreDraft = outcome.RestoreDraft()
	log.Printf("[SendChat] user turn session=%s run=%s outcome=%v failed=%t", sid, runID, outcome, event.Failed)
	emit(rt, "chat:user-turn", event)
	// chat:error and chat:cancelled go out before the final status is on disk.
	// A client that refetched on them can hold the old "running" status.
	store.EmitSessionsCacheInvalidation(rt)
	return outcome
}

// clearClaudeGoalBanner drops the persisted goal banner of a Claude session.
func clearClaudeGoalBanner(rt *core.Runtime, wid, sid string) {
	metadata, err := store.LoadMetadata(rt, sid)
	if err != nil || metadata == nil || metadata.CodexGoal == nil {
		return
	}
	if err := backend.PersistCodexGoal(rt, wid, sid, nil); err != nil {
		log.Printf("Failed to clear Claude goal banner: %v", err)
	}
}

// startAutoNaming spawns session and/or branch naming on the first message.
// Branch: the worktree's first user message ever, not attempted yet.
// Session: this session's first user message, not attempted yet.
func startAutoNaming(rt *core.Runtime, req *backend.SendRequest, session *model.Session) error {
	sid, wid := req.SessionID, req.WorktreeID
	if !sessionHasNoPriorUserMessages(session) {
		return nil
	}
	firstWorktreeMessage, err := isFirstWorktreeMessage(rt, wid)
	if err != nil {
		return err
	}
	firstSessionMessage := !session.SessionNamingCompleted
	if !firstWorktreeMessage && !firstSessionMessage {
		return nil
	}
	prefs, err := preferences.Load(rt)
	if err != nil {
		// Flags stay unset, so a transient failure does not skip naming forever.
		log.Printf("[Naming] Skipping auto-naming for session=%s: failed to load preferences: %v", sid, err)
		return nil
	}
	projects.ApplyEffectiveMagic(rt, &prefs, wid, "")
	data, _ := projects.LoadProjectsData(rt)
	var worktree *projects.Worktree
	if data != nil {
		worktree = data.FindWorktree(wid)
	}
	generateBranch := firstWorktreeMessage && prefs.AutoBranchNaming && shouldAutoNameBranch(worktree)
	generateSession := firstSessionMessage && prefs.AutoSessionNaming
	if generateBranch || generateSession {
		log.Printf("[Naming] Spawning naming task session=%s worktree=%s (session: %t, branch: %t)", sid, wid, generateSession, generateBranch)
		existing := []string{}
		if generateBranch && data != nil {
			for i := range data.Worktrees {
				existing = append(existing, data.Worktrees[i].Name)
			}
		}
		var customPrompt *string
		if generateSession {
			customPrompt = prefs.MagicPrompts.SessionNaming
		}
		backend.SpawnNaming(rt, backend.NamingRequest{
			SessionID: sid, WorktreeID: wid, WorktreePath: req.WorktreePath,
			FirstMessage:        req.Message,
			Model:               prefs.MagicPromptModels.SessionNamingModel,
			ExistingBranchNames: existing,
			GenerateSessionName: generateSession,
			GenerateBranchName:  generateBranch,
			CustomSessionPrompt: customPrompt,
			// None means Anthropic (no custom profile), as in manual
			// regeneration, not the global default provider.
			CustomProfileName: prefs.MagicPromptProviders.SessionNamingProvider,
			BackendOverride:   prefs.MagicPromptBackends.SessionNamingBackend,
			ReasoningEffort:   prefs.MagicPromptEfforts.SessionNamingEffort,
		})
	}
	if firstWorktreeMessage {
		if err := store.WithIndexMut(rt, wid, func(index *model.WorktreeIndex) error {
			index.BranchNamingCompleted = true
			return nil
		}); err != nil {
			return err
		}
	}
	if firstSessionMessage {
		return mutateSession(rt, wid, sid, func(s *model.Session) { s.SessionNamingCompleted = true })
	}
	return nil
}

// isFirstWorktreeMessage: branch naming was not attempted and no session of
// the worktree has a user message. It stops at the first one that has.
func isFirstWorktreeMessage(rt *core.Runtime, worktreeID string) (bool, error) {
	index, err := store.LoadIndex(rt, worktreeID)
	if err != nil || index.BranchNamingCompleted {
		return false, err
	}
	for i := range index.Sessions {
		s, err := store.LoadSession(rt, worktreeID, index.Sessions[i].ID)
		if err == nil && !sessionHasNoPriorUserMessages(&s) {
			return false, nil
		}
	}
	return true, nil
}

// mutateSession changes one session of the worktree index; a missing
// session is left alone.
func mutateSession(rt *core.Runtime, wid, sid string, f func(*model.Session)) error {
	err := store.WithSessionMut(rt, wid, sid, func(s *model.Session) error {
		f(s)
		return nil
	})
	if errors.Is(err, store.ErrSessionNotFound) {
		return nil
	}
	return err
}

// loadPreferences loads the preferences, nil on error.
func loadPreferences(rt *core.Runtime) *preferences.AppPreferences {
	prefs, err := preferences.Load(rt)
	if err != nil {
		return nil
	}
	return &prefs
}

func emit(rt *core.Runtime, event string, payload any) {
	if err := rt.Emit(event, payload); err != nil {
		log.Printf("Failed to emit %s event: %v", event, err)
	}
}

// debugOpt renders an optional string for logs: None or Some("...").
func debugOpt(s *string) string {
	if s == nil {
		return "None"
	}
	return "Some(" + strconv.Quote(*s) + ")"
}

// Event payloads. Fields are in key order, so the JSON keys come out sorted.

type sendingEvent struct {
	ExecutionMode *string `json:"execution_mode"`
	SessionID     string  `json:"session_id"`
	UserMessage   string  `json:"user_message"`
	UserMessageID string  `json:"user_message_id"`
	WorktreeID    string  `json:"worktree_id"`
}

type checkpointCreatedEvent struct {
	CheckpointID  string `json:"checkpoint_id"`
	RunID         string `json:"run_id"`
	SessionID     string `json:"session_id"`
	UserMessageID string `json:"user_message_id"`
	WorktreeID    string `json:"worktree_id"`
}
