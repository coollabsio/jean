package grok

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	grokcli "github.com/coollabsio/jean/internal/cli/grok"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// grokBackend runs Grok CLI turns over ACP. Rust: chat/grok.rs and the Grok
// arms of send_chat_message, resume_session, steer_grok_turn, and the
// one-shot dispatchers.
type grokBackend struct{}

var (
	_ backend.Backend    = grokBackend{}
	_ backend.OneShotter = grokBackend{}
	_ backend.Steerer    = grokBackend{}
	_ backend.Resumer    = grokBackend{}
)

func init() {
	backend.Register(model.BackendGrok, grokBackend{})
	core.RegisterHostMode(HostArg, runHost)
	registry.RegisterHostAborter("grok", abortHost)
	store.RegisterBackendLog(model.BackendGrok, store.BackendLog{Parse: parseGrokRunToMessage})
	acp.RegisterHostSender(model.BackendGrok, func(appDataDir, sessionID, _, line string) error {
		return sendHostCommand(socketPath(appDataDir, sessionID), line)
	})
}

// turn is one Grok turn: the request plus what Run derived from it.
type turn struct {
	*backend.TurnRequest
	cliPath    string
	args       []string // `grok ... agent ... stdio` with the user's extra args
	mcpServers []any
	prepared   string // the message with system instructions
}

// effortFlag maps Jean's effort to Grok's --reasoning-effort; "" omits it
// so Grok picks the depth. Rust: the grok_effort table in send_chat_message.
func effortFlag(effort *model.EffortLevel) string {
	if effort == nil {
		return ""
	}
	switch *effort {
	case model.EffortMinimal, model.EffortLow:
		return "low"
	case model.EffortMedium:
		return "medium"
	case model.EffortHigh:
		return "high"
	case model.EffortXhigh:
		return "xhigh"
	case model.EffortMax, model.EffortUltracode:
		return "max"
	case model.EffortOff, model.EffortAdaptive:
		return ""
	default:
		return string(*effort)
	}
}

// Run is execute_grok.
func (grokBackend) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	cliPath := grokcli.ResolveBinary(rt)
	if !grokcli.BinaryExists(cliPath) {
		return nil, errNotInstalled
	}
	args := buildAgentArgs(req.Model, req.ExecutionMode, effortFlag(req.Effort))
	// The user's extra args go before the trailing `stdio` transport.
	extra, err := proc.ExtraArgsFor(rt, model.BackendGrok, args)
	if err != nil {
		return nil, err
	}
	args = append(args[:len(args)-1:len(args)-1], append(extra, "stdio")...)
	t := turn{
		TurnRequest: req,
		cliPath:     cliPath,
		args:        args,
		mcpServers:  mcpServers(req.MCPConfig),
		prepared:    buildMessage(req.Message, req.SystemPrompt, req.ExecutionMode),
	}

	// Grok reads disabled_mcp_servers from its config: sync it to this
	// session's MCP set and restore the user's list after the turn, but only
	// when the sync succeeded.
	previous, err := grokcli.SyncDisabledForEnabledSet(req.WorkingDir, grokcli.EnabledNamesFromMCPConfig(req.MCPConfig))
	if err != nil {
		log.Printf("[Grok MCP] failed to sync disabled_mcp_servers: %v", err)
	} else {
		defer func() {
			if err := grokcli.RestoreDisabledList(previous); err != nil {
				log.Printf("[Grok MCP] failed to restore disabled_mcp_servers: %v", err)
			}
		}()
	}
	log.Printf("[Grok] execute session=%s worktree=%s model=%q execution_mode=%q existing_grok_session_id=%q mcp_servers=%d cwd=%s",
		req.SessionID, req.WorktreeID, req.Model, req.ExecutionMode, req.ResumeID, len(t.mcpServers), req.WorkingDir)
	log.Printf("[Grok] command: %s", formatGrokCommand(cliPath, args))

	var response *grokResponse
	var pid int
	if detachedHosts {
		response, pid, err = executeDetached(rt, t)
	} else {
		response, pid, err = executeAttached(rt, t)
	}
	if err != nil {
		return nil, err
	}
	return &backend.TurnResult{
		Content:       response.Content,
		ResumeID:      response.SessionID,
		ToolCalls:     response.ToolCalls,
		ContentBlocks: response.ContentBlocks,
		Cancelled:     response.Cancelled,
		Usage:         response.Usage,
		PID:           pid,
	}, nil
}

// mcpServers converts Jean's MCP config to ACP mcpServers entries.
func mcpServers(mcpConfig string) []any {
	var servers []any
	for _, server := range grokcli.MCPConfigToACPServers(mcpConfig) {
		servers = append(servers, server)
	}
	return servers
}

// executeDetached runs the turn through the session's detached host. Rust:
// the cfg(unix) half of execute_grok.
func executeDetached(rt *core.Runtime, t turn) (*grokResponse, int, error) {
	runID := backend.RunIDFromOutputFile(t.OutputFile)
	pid, socket, err := prepareHost(rt, hostOptions{
		sessionID: t.SessionID, runID: runID, outputFile: t.OutputFile, workingDir: t.WorkingDir,
		cliPath: t.cliPath, args: t.args, existingSession: t.ResumeID, mode: t.ExecutionMode,
		mcpServers: t.mcpServers,
	})
	if err != nil {
		return nil, 0, err
	}
	if t.OnPID != nil {
		t.OnPID(pid)
	}
	if !registry.RegisterDetachedProcess(t.SessionID, pid) {
		_ = platform.KillProcessTree(pid)
		_ = platform.KillProcess(pid)
		return &grokResponse{SessionID: t.ResumeID, Cancelled: true}, pid, nil
	}
	promptID, output := "prompt-"+runID, t.OutputFile
	if err := sendHostCommand(socket, serializeHostCommand("prompt", &t.prepared, &promptID, &output)); err != nil {
		registry.UnregisterProcess(t.SessionID)
		_ = platform.KillProcessTree(pid)
		_ = platform.KillProcess(pid)
		return nil, pid, err
	}
	// The host takes interjections now: drain the steerable queue.
	backend.QueueService().TriggerQueueSteer(rt, model.BackendGrok, t.WorktreeID, t.WorkingDir, t.SessionID)

	response, err := tailGrokOutput(rt, t.SessionID, t.WorktreeID, t.OutputFile, pid)
	registry.UnregisterProcess(t.SessionID)
	if err != nil {
		newGrokEvents(rt, t.SessionID, t.WorktreeID).error(err.Error())
		return nil, pid, err
	}
	if response.SessionID == "" {
		response.SessionID = t.ResumeID
	}
	planID := ""
	if t.ExecutionMode == "plan" {
		planID = injectSyntheticPlan(response)
	}
	if !response.Cancelled && planID != "" {
		// The tail already sent chat:done; send the plan tool and a
		// waiting-for-plan done.
		events := newGrokEvents(rt, t.SessionID, t.WorktreeID)
		emitPlanTool(events, response, planID)
		events.done(true, response.Content)
	}
	log.Printf("[Grok ACP host] turn finished session=%s pid=%d cancelled=%t content_len=%d tool_calls=%d",
		t.SessionID, pid, response.Cancelled, len(response.Content), len(response.ToolCalls))
	return response, pid, nil
}

// abortHost cancels the running turn through its host and keeps the warm
// host alive. Rust: try_abort_grok_acp_host (false on Windows).
func abortHost(rt *core.Runtime, sessionID, runID string) bool {
	if !detachedHosts {
		return false
	}
	id := "abort-" + runID
	if err := sendHostCommand(socketPath(rt.DataDir, sessionID), serializeHostCommand("abort", nil, &id, nil)); err != nil {
		log.Printf("Failed to send Grok ACP abort before kill for session %s: %v", sessionID, err)
		return false
	}
	return true
}

// OneShot is execute_one_shot_grok.
func (grokBackend) OneShot(ctx context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	return executeOneShotGrok(ctx, rt, req)
}

// Steer injects text into the session's running Grok turn, records it in
// the run log, and emits chat:steered. Rust: steer_text_into_grok_turn.
func (grokBackend) Steer(_ context.Context, rt *core.Runtime, req backend.SteerRequest) error {
	metadata, err := store.LoadMetadata(rt, req.SessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return fmt.Errorf("No metadata found for session: %s", req.SessionID)
	}
	var run *model.RunEntry
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		if r := &metadata.Runs[i]; r.Status == model.RunRunning && r.Backend != nil && *r.Backend == model.BackendGrok {
			run = r
			break
		}
	}
	if run == nil {
		return fmt.Errorf("No running Grok run for session: %s", req.SessionID)
	}
	if err := injectInterjection(rt, req.SessionID, run, req.Text); err != nil {
		return err
	}
	if writer, err := store.ResumeRunLogWriter(rt, req.SessionID, run.RunID); err != nil {
		log.Printf("Failed to open run log for Grok steered message: %v", err)
	} else {
		line := jsonText(map[string]any{"type": "steered_user_message", "text": req.Text})
		if err := writer.WriteLine(line); err != nil {
			log.Printf("Failed to persist Grok steered message for session %s: %v", req.SessionID, err)
		}
		_ = writer.Close()
	}
	backend.NewEvents(rt, req.SessionID, req.WorktreeID).Steered(req.Text)
	return nil
}

// injectInterjection sends text to the running turn: through the host
// socket when there is one, else over the in-process connection. Grok
// takes it at its next safe point. Rust: inject_grok_interjection.
func injectInterjection(rt *core.Runtime, sessionID string, run *model.RunEntry, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("Cannot steer empty message into Grok turn")
	}
	// Rust checks registry::is_process_running; the run's pid is the
	// process registered for it.
	if run.PID == nil || !registry.IsProcessRegistered(sessionID, int(*run.PID)) {
		return fmt.Errorf("No active Grok turn for session: %s", sessionID)
	}
	if detachedHosts {
		if socket := socketPath(rt.DataDir, sessionID); platform.Exists(socket) {
			id := "interject-" + run.RunID
			if err := sendHostCommand(socket, serializeHostCommand("interject", &text, &id, nil)); err != nil {
				return err
			}
			log.Printf("[GrokSteer] host interject session=%s run=%s text_len=%d", sessionID, run.RunID, len(text))
			return nil
		}
	}
	handle, ok := lookupSteerHandle(sessionID)
	if !ok {
		return fmt.Errorf("No Grok ACP connection for session: %s", sessionID)
	}
	acpSessionID := handle.session.get()
	if acpSessionID == "" {
		return fmt.Errorf("Grok ACP session id not ready for session: %s", sessionID)
	}
	interjectionID := fmt.Sprintf("jean-steer-%s-%d", sessionID, time.Now().UnixNano())
	requestID, err := handle.writer.request(interjectMethod, interjectParams(acpSessionID, text, interjectionID))
	if err != nil {
		return err
	}
	log.Printf("[GrokSteer] interject session=%s acp_session=%s request_id=%d method=%s text_len=%d",
		sessionID, acpSessionID, requestID, interjectMethod, len(text))
	return nil
}

// Resume re-attaches to a Grok run whose detached host outlived Jean. Rust:
// the Grok branch of resume_session.
func (grokBackend) Resume(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	if req.Run.PID == nil {
		return backend.ResumeSkipped, nil
	}
	pid := int(*req.Run.PID)
	runID := req.Run.RunID
	err := store.WithExistingMetadataMut(rt, req.SessionID, func(metadata *model.SessionMetadata) {
		if run := metadata.FindRun(runID); run != nil {
			run.Status = model.RunRunning
		}
	})
	if err != nil {
		return backend.ResumeSkipped, err
	}
	if !registry.RegisterDetachedProcess(req.SessionID, pid) {
		log.Printf("Resume Grok session %s was cancelled before tailing started", req.SessionID)
		return backend.ResumeRefused, nil
	}
	go resumeTail(rt, req, pid)
	return backend.ResumeStarted, nil
}

// grokCancelledDone is the chat:done of a recovered cancelled run: the text
// already on disk, so a client that missed the replay keeps it.
type grokCancelledDone struct {
	Content        string `json:"content"`
	SessionID      string `json:"session_id"`
	WaitingForPlan bool   `json:"waiting_for_plan"`
	WorktreeID     string `json:"worktree_id"`
}

func resumeTail(rt *core.Runtime, req backend.ResumeRequest, pid int) {
	defer req.Done()
	sessionID, worktreeID, runID := req.SessionID, req.WorktreeID, req.Run.RunID
	response, err := tailGrokOutput(rt, sessionID, worktreeID, req.OutputFile, pid)
	if err != nil {
		log.Printf("Resume Grok tail failed for run: %s, error: %v", runID, err)
		if writer, werr := store.ResumeRunLogWriter(rt, sessionID, runID); werr == nil {
			if err := writer.Crash(); err != nil {
				log.Printf("Failed to mark Grok run as crashed: %v", err)
			}
			_ = writer.Close()
		}
		registry.UnregisterProcess(sessionID)
		backend.NewEvents(rt, sessionID, worktreeID).Error(err.Error())
		return
	}
	if response.Cancelled {
		if err := rt.Emit(backend.EventDone, grokCancelledDone{Content: response.Content, SessionID: sessionID, WorktreeID: worktreeID}); err != nil {
			log.Printf("Failed to emit chat:done event: %v", err)
		}
	}
	if writer, werr := store.ResumeRunLogWriter(rt, sessionID, runID); werr == nil {
		messageID := core.NewUUID()
		var finish error
		if response.Cancelled {
			finish = writer.Cancel(&messageID, nil)
		} else {
			finish = writer.Complete(messageID, nil, response.Usage)
		}
		if finish != nil {
			log.Printf("Failed to finish resumed Grok run: %v", finish)
		}
		_ = writer.Close()
	}
	registry.UnregisterProcess(sessionID)
	if response.SessionID != "" {
		grokSessionID := response.SessionID
		err := store.WithExistingMetadataMut(rt, sessionID, func(metadata *model.SessionMetadata) {
			metadata.GrokSessionID = &grokSessionID
			if run := metadata.FindRun(runID); run != nil {
				run.GrokSessionID = &grokSessionID
				run.Usage = response.Usage
			}
		})
		if err != nil {
			log.Printf("Failed to persist recovered Grok session id: %v", err)
		}
	}
}
