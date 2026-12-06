package kimi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	kimicli "github.com/coollabsio/jean/internal/cli/kimi"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// kimiBackend runs Kimi Code turns over ACP. Rust: chat/kimi.rs and the
// Kimi arms of send_chat_message, resume_session, and the one-shot
// dispatchers.
type kimiBackend struct{}

var (
	_ backend.Backend    = kimiBackend{}
	_ backend.OneShotter = kimiBackend{}
	_ backend.Resumer    = kimiBackend{}
)

func init() {
	backend.Register(model.BackendKimi, kimiBackend{})
	core.RegisterHostMode(HostArg, runHost)
	registry.RegisterHostAborter("kimi", abortHost)
	store.RegisterBackendLog(model.BackendKimi, store.BackendLog{Parse: parseRunToMessage})
	acp.RegisterHostSender(model.BackendKimi, func(appDataDir, sessionID, runID, line string) error {
		return sendHostCommand(socketPath(appDataDir, sessionID, runID), line)
	})
}

var errNotInstalled = errors.New("Kimi Code CLI not installed")

// turn is one Kimi turn: the TurnRequest fields Kimi reads, mapped.
type turn struct {
	*backend.TurnRequest
	cliPath string
	effort  string // effort_value(), "" = None
}

// Run is execute_kimi.
func (kimiBackend) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	cliPath := kimicli.ResolveBinary(rt)
	if !kimicli.BinaryExists(cliPath) {
		return nil, errNotInstalled
	}
	t := turn{TurnRequest: req, cliPath: cliPath}
	if req.Effort != nil {
		t.effort, _ = req.Effort.EffortValue()
	}
	var response *kimiResponse
	var pid int
	var err error
	if detachedHosts {
		response, pid, err = executeDetached(rt, t)
	} else {
		response, pid, err = executeAttached(rt, t)
	}
	if err != nil {
		return nil, err
	}
	response = finishResponse(rt, req.SessionID, req.WorktreeID, req.ExecutionMode, response)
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

func cancelledResponse(existingSession string) *kimiResponse {
	return &kimiResponse{SessionID: existingSession, Cancelled: true}
}

// executeDetached runs the turn through a detached host. Rust:
// execute_kimi_detached.
func executeDetached(rt *core.Runtime, t turn) (*kimiResponse, int, error) {
	prepared := preparedMessage(t.Message, t.SystemPrompt)
	pid, socket, err := spawnHost(rt, hostOptions{
		sessionID: t.SessionID, worktreeID: t.WorktreeID, workingDir: t.WorkingDir,
		outputFile: t.OutputFile, cliPath: t.cliPath, existingSession: t.ResumeID,
		model: t.Model, executionMode: t.ExecutionMode, effort: t.effort,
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
		return cancelledResponse(t.ResumeID), pid, nil
	}
	if err := sendHostCommand(socket, serializeHostCommand("prompt", &prepared)); err != nil {
		registry.UnregisterProcess(t.SessionID)
		_ = platform.KillProcessTree(pid)
		_ = platform.KillProcess(pid)
		return nil, pid, err
	}
	response, err := tailOutput(rt, t.SessionID, t.WorktreeID, t.OutputFile, pid)
	registry.UnregisterProcess(t.SessionID)
	if err != nil {
		return nil, pid, err
	}
	if response.SessionID == "" {
		response.SessionID = t.ResumeID
	}
	return response, pid, nil
}

// executeAttached runs `kimi acp` as Jean's child (Windows: no detached
// host, the turn dies with Jean). Rust: execute_kimi_attached.
func executeAttached(rt *core.Runtime, t turn) (*kimiResponse, int, error) {
	cmd := platform.CLICommand(t.cliPath, t.WorkingDir, "acp")
	if err := proc.ApplyExtraArgs(rt, model.BackendKimi, cmd); err != nil {
		return nil, 0, err
	}
	cmd.Dir = t.WorkingDir
	depthKey, depthValue := proc.ChildDepthEnv()
	cmd.Env = append(os.Environ(),
		"JEAN_SESSION_ID="+t.SessionID,
		agentbrowser.SessionEnv+"="+agentbrowser.SessionName(t.SessionID),
		"JEAN_WORKTREE_ID="+t.WorktreeID,
		depthKey+"="+depthValue,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, 0, errors.New("Failed to open Kimi ACP stdin")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, errors.New("Failed to capture Kimi ACP stdout")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, 0, fmt.Errorf("Failed to start Kimi Code ACP: %v", err)
	}
	pid := cmd.Process.Pid
	if t.OnPID != nil {
		t.OnPID(pid)
	}
	if !registry.RegisterProcess(t.SessionID, pid) {
		platform.KillAndReap(cmd)
		return cancelledResponse(t.ResumeID), pid, nil
	}
	isRunning := func() bool { return registry.IsProcessRegistered(t.SessionID, pid) }
	scope := acp.AttachedScope(rt, t.SessionID, t.WorktreeID, t.OutputFile, model.BackendKimi, isRunning)
	events := newKimiEvents(rt, t.SessionID, t.WorktreeID)
	conn := &rpcConn{
		stdin:  stdin,
		reader: bufio.NewReader(proc.FlushBeforeRead(stdout, events.flush)),
		mode:   t.ExecutionMode,
		scope:  scope,
		nextID: 1,
	}
	response, err := executeChild(conn, events, t, isRunning)
	cancelled := !isRunning()
	registry.UnregisterProcess(t.SessionID)
	platform.KillAndReap(cmd)
	if text := strings.TrimSpace(stderr.String()); text != "" {
		log.Printf("[Kimi ACP stderr] %s", text)
	}
	if err != nil {
		if cancelled {
			return cancelledResponse(t.ResumeID), pid, nil
		}
		return nil, pid, err
	}
	response.Cancelled = response.Cancelled || cancelled
	return response, pid, nil
}

// executeChild drives one attached turn. Rust: execute_kimi_child.
func executeChild(conn *rpcConn, events *kimiEvents, t turn, isRunning func() bool) (*kimiResponse, error) {
	sessionID, err := conn.openSession(t.WorkingDir, t.ResumeID, t.Model, t.effort)
	if err != nil {
		return nil, err
	}
	blocks, err := promptBlocks(preparedMessage(t.Message, t.SystemPrompt))
	if err != nil {
		return nil, err
	}
	promptID := conn.nextID
	if err := conn.sendRequest(promptID, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": blocks}); err != nil {
		return nil, err
	}
	response := &kimiResponse{SessionID: sessionID}
	for {
		line, eof, err := conn.readLine()
		if err != nil {
			return nil, fmt.Errorf("Failed to read Kimi ACP stream: %v", err)
		}
		if eof {
			if !isRunning() {
				// Stopped by the user: hand back what already streamed so the
				// turn stays in history as cancelled-with-content.
				events.flush()
				response.Cancelled = true
				response.Content = strings.TrimSpace(response.Content)
				return response, nil
			}
			return nil, errors.New("Kimi ACP exited before the turn completed")
		}
		value, ok := decodeLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		handled, err := conn.handleReverseRequest(value)
		if err != nil {
			events.flush()
			return nil, err
		}
		if handled {
			continue
		}
		if item, ok := parseStreamItem(value); ok {
			if item.kind == itemText {
				response.Content += item.text
				pushTextBlock(&response.ContentBlocks, item.text)
				events.pushChunk(item.text)
			} else {
				events.flush()
				switch item.kind {
				case itemThinking:
					response.ContentBlocks = append(response.ContentBlocks, model.ThinkingBlock(item.text))
				case itemToolStart:
					addToolStart(response, item)
				case itemToolResult:
					setToolOutput(response, item)
				}
				events.item(item)
			}
		}
		if id, ok := asI64(get(value, "id")); ok && id == promptID {
			events.flush()
			if errValue, present := field(value, "error"); present {
				return nil, fmt.Errorf("Kimi ACP prompt failed: %s", jsonText(errValue))
			}
			response.Usage = usageFromResult(value)
			stop, _ := get(get(value, "result"), "stopReason").(string)
			response.Cancelled = stop == "cancelled"
			break
		}
	}
	response.Content = strings.TrimSpace(response.Content)
	return response, nil
}

// OneShot is execute_one_shot_kimi: `kimi -p <prompt>` with a strict JSON
// instruction, answered with the JSON object of its stdout.
func (kimiBackend) OneShot(_ context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	cliPath := kimicli.ResolveBinary(rt)
	if !kimicli.BinaryExists(cliPath) {
		return "", errNotInstalled
	}
	schemaInstruction := ""
	if req.JSONSchema != "" {
		schemaInstruction = " The object must match this JSON Schema exactly: " + req.JSONSchema
	}
	prompt := req.Prompt + "\n\nReturn only one valid JSON object with no markdown." + schemaInstruction
	dir := req.WorkingDir
	if dir == "" {
		dir = "."
	}
	args := []string{"-p", prompt}
	if m := kimiModel(req.Model); m != "" {
		args = append(args, "--model", m)
	}
	cmd := platform.CLICommand(cliPath, dir, args...)
	if err := proc.ApplyExtraArgs(rt, model.BackendKimi, cmd); err != nil {
		return "", err
	}
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr interface{ ExitCode() int }
		if !errors.As(err, &exitErr) {
			return "", fmt.Errorf("Failed to run Kimi one-shot request: %v", err)
		}
		return "", fmt.Errorf("Kimi one-shot request failed: %s", strings.TrimSpace(strings.ToValidUTF8(stderr.String(), "�")))
	}
	return backend.ExtractJSONObject(strings.ToValidUTF8(stdout.String(), "�"), "Kimi")
}

// Resume re-attaches to a Kimi run whose detached host outlived Jean. Rust:
// the Kimi branch of resume_session.
func (kimiBackend) Resume(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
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
		log.Printf("Resume Kimi session %s was cancelled before tailing started", req.SessionID)
		return backend.ResumeRefused, nil
	}
	executionMode := ""
	if req.Run.ExecutionMode != nil {
		executionMode = *req.Run.ExecutionMode
	}
	go resumeTail(rt, req, pid, executionMode)
	return backend.ResumeStarted, nil
}

func resumeTail(rt *core.Runtime, req backend.ResumeRequest, pid int, executionMode string) {
	defer req.Done()
	sessionID, worktreeID, runID := req.SessionID, req.WorktreeID, req.Run.RunID
	events := backend.NewEvents(rt, sessionID, worktreeID)
	response, err := tailOutput(rt, sessionID, worktreeID, req.OutputFile, pid)
	if err != nil {
		log.Printf("Resume Kimi tail failed for run %s: %v", runID, err)
		if writer, werr := store.ResumeRunLogWriter(rt, sessionID, runID); werr == nil {
			_ = writer.Crash()
			_ = writer.Close()
		}
		registry.UnregisterProcess(sessionID)
		events.Done(false)
		return
	}
	response = finishResponse(rt, sessionID, worktreeID, executionMode, response)
	if writer, werr := store.ResumeRunLogWriter(rt, sessionID, runID); werr == nil {
		if err := writer.Complete(core.NewUUID(), nil, response.Usage); err != nil {
			log.Printf("Failed to mark resumed Kimi run completed: %v", err)
		}
		_ = writer.Close()
	}
	registry.UnregisterProcess(sessionID)
	if response.Cancelled {
		events.Done(false)
	}
	if response.SessionID != "" {
		kimiSessionID := response.SessionID
		err := store.WithExistingMetadataMut(rt, sessionID, func(metadata *model.SessionMetadata) {
			metadata.KimiSessionID = &kimiSessionID
			if run := metadata.FindRun(runID); run != nil {
				run.KimiSessionID = &kimiSessionID
				run.Usage = response.Usage
			}
		})
		if err != nil {
			log.Printf("Failed to persist recovered Kimi session id: %v", err)
		}
	}
}
