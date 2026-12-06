package cursor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	cursorcli "github.com/coollabsio/jean/internal/cli/cursor"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func init() {
	backend.Register(model.BackendCursor, cursorBackend{})
}

// cursorBackend runs Cursor Agent (`cursor-agent --print --output-format
// stream-json`) per turn. Cursor has no detached host and no resume after a
// Jean restart: the turn lives as long as the child process. Rust: chat/cursor.rs.
type cursorBackend struct{}

// Run executes one turn and maps it to send_chat_message's UnifiedResponse
// (waiting_for_plan and error_emitted false, resume id = Cursor chat id).
// Cursor's own chat:done carries waiting_for_plan. ctx is ignored: cancel
// kills the registered process, as in Rust.
func (cursorBackend) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	resp, pid, err := execute(rt, req)
	if err != nil {
		return nil, err
	}
	return &backend.TurnResult{
		Content:       resp.content,
		ResumeID:      resp.chatID,
		ToolCalls:     resp.toolCalls,
		ContentBlocks: resp.contentBlocks,
		Cancelled:     resp.cancelled,
		Usage:         resp.usage,
		PID:           pid,
	}, nil
}

// effectiveExecutionMode maps Jean's mode to the Cursor mode Jean runs.
// No mode means build, with the sandbox. Unknown modes (supervised) stay
// read-only instead of escalating.
func effectiveExecutionMode(mode string) string {
	switch mode {
	case "yolo":
		return "yolo"
	case "", "build":
		return "build"
	}
	return "plan"
}

// sandboxMode is "enabled" unless the Cursor sandbox is missing (native
// Windows without WSL).
func sandboxMode() string {
	if store.CursorBuildAvailable() {
		return "enabled"
	}
	return "disabled"
}

// modeArgs are the CLI flags for an effective mode. Build never escalates to
// Full access.
func modeArgs(mode, sandbox string) ([]string, error) {
	switch {
	case mode == "plan":
		return []string{"--mode", "plan", "--sandbox", sandbox}, nil
	case mode == "build" && sandbox == "enabled":
		return []string{"--sandbox", "enabled"}, nil
	case mode == "build":
		return nil, errors.New("Cursor Build needs the Cursor sandbox, which is not available on native Windows. Enable WSL or select Full access.")
	}
	return []string{"--yolo", "--sandbox", "disabled", "--force"}, nil
}

// rawModel drops Jean's "cursor/" model prefix.
func rawModel(m string) string {
	return strings.TrimPrefix(m, "cursor/")
}

// enabledMCPNames are the server names of the merged MCP config.
func enabledMCPNames(mcpConfig string) map[string]bool {
	names := map[string]bool{}
	var config struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if mcpConfig == "" || json.Unmarshal([]byte(mcpConfig), &config) != nil {
		return names
	}
	for name := range config.MCPServers {
		names[name] = true
	}
	return names
}

// buildMessage is the prompt Cursor reads on stdin: the system prompt (new
// chats only) and the plan-mode exit marker before the user's message.
func buildMessage(message, mode, systemPrompt string) string {
	var b strings.Builder
	if sp := strings.TrimSpace(systemPrompt); sp != "" {
		b.WriteString("<system_instructions>\n" + sp + "\n</system_instructions>\n\n")
	}
	if mode == "build" || mode == "yolo" {
		b.WriteString("<end_plan_mode/>\n\n")
	}
	b.WriteString(message)
	return b.String()
}

// baseArgs are the flags every Cursor spawn starts with.
func baseArgs(workspace string) []string {
	return []string{"--print", "--output-format", "stream-json", "--trust", "--workspace", workspace}
}

// resolveInstalledCLI returns the Cursor CLI path, or Rust's "not installed"
// error when the path does not exist on this host.
func resolveInstalledCLI(rt *core.Runtime) (string, error) {
	cliPath := cursorcli.ResolveBinary(rt)
	if _, err := os.Stat(cliPath); err != nil {
		return "", errors.New("Cursor CLI not installed")
	}
	return cliPath, nil
}

// writePrompt sends the prompt on stdin and closes it so the CLI reads EOF.
// A prompt in argv breaks on Windows (cmd.exe parses & and |, caps the line
// near 8K, CreateProcessW fails over 32K; issue #937). The write runs on its
// own goroutine so a prompt larger than the pipe buffer cannot block the
// caller while the CLI waits on its own stdout.
func writePrompt(stdin io.WriteCloser, prompt string) {
	go func() {
		if _, err := io.WriteString(stdin, prompt); err != nil {
			log.Printf("Failed to write prompt to Cursor CLI stdin: %v", err)
		}
		_ = stdin.Close()
	}()
}

// execute runs one Cursor turn. Rust: execute_cursor. It returns the pid of
// the spawned CLI.
func execute(rt *core.Runtime, req *backend.TurnRequest) (*response, int, error) {
	cliPath, err := resolveInstalledCLI(rt)
	if err != nil {
		return nil, 0, err
	}

	// Resume an existing chat when there is an id; otherwise `--print`
	// creates the chat itself (no separate create-chat cold start).
	chatID := req.ResumeID
	isNewChat := chatID == ""

	if err := cursorcli.SyncMCPApprovals(rt, req.WorkingDir, enabledMCPNames(req.MCPConfig)); err != nil {
		return nil, 0, err
	}

	args := baseArgs(req.WorkingDir)
	if !isNewChat {
		args = append(args, "--resume", chatID)
	}
	if req.Model != "" {
		args = append(args, "--model", rawModel(req.Model))
	}
	mode := effectiveExecutionMode(req.ExecutionMode)
	flags, err := modeArgs(mode, sandboxMode())
	if err != nil {
		return nil, 0, err
	}
	args = append(args, flags...)

	cmd := platform.CLICommand(cliPath, "", args...)
	if err := proc.ApplyExtraArgs(rt, model.BackendCursor, cmd); err != nil {
		return nil, 0, err
	}
	systemPrompt := ""
	if isNewChat {
		systemPrompt = req.SystemPrompt
	}
	prompt := buildMessage(req.Message, mode, systemPrompt)

	cmd.Dir = req.WorkingDir
	depthKey, depthValue := proc.ChildDepthEnv()
	cmd.Env = append(cmd.Environ(),
		"JEAN_SESSION_ID="+req.SessionID,
		agentbrowser.SessionEnv+"="+agentbrowser.SessionName(req.SessionID),
		"JEAN_WORKTREE_ID="+req.WorktreeID,
		depthKey+"="+depthValue,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, 0, errors.New("Failed to open Cursor CLI stdin")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, errors.New("Failed to capture Cursor CLI stdout")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, 0, fmt.Errorf("Failed to spawn Cursor CLI: %v", err)
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}

	if !registry.RegisterProcess(req.SessionID, pid) {
		// Cancelled before the spawn registered: the registry killed it.
		platform.KillAndReap(cmd)
		return &response{chatID: chatID, cancelled: true}, pid, nil
	}

	writePrompt(stdin, prompt)
	resp, parseErr := parseTurnStream(rt, req, stdout, chatID)
	// Like Rust dropping the reader: a CLI still writing after a read error
	// gets EPIPE instead of blocking Wait.
	_ = stdout.Close()

	waitErr := cmd.Wait()
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		registry.UnregisterProcessIfOwned(req.SessionID, pid)
		return nil, pid, fmt.Errorf("Failed to wait for Cursor CLI: %v", waitErr)
	}
	cancelled := !registry.IsProcessRegistered(req.SessionID, pid)
	registry.UnregisterProcessIfOwned(req.SessionID, pid)

	if parseErr != nil {
		return nil, pid, parseErr
	}
	resp.cancelled = cancelled

	if exitErr != nil && !cancelled {
		// Rust reads stderr with read_to_string, which keeps nothing when
		// the bytes are not UTF-8.
		stderrText := stderr.String()
		if !utf8.ValidString(stderrText) {
			stderrText = ""
		}
		message := strings.TrimSpace(cursorcli.StripANSI(stderrText))
		if message == "" {
			message = "Cursor CLI exited with a non-zero status"
		}
		backend.NewEvents(rt, req.SessionID, req.WorktreeID).Error(message)
		return nil, pid, errors.New(message)
	}

	if resp.chatID == "" && isNewChat {
		log.Printf("Cursor new chat produced no chat_id; next message will start a fresh chat")
	}
	if !resp.cancelled {
		backend.NewEvents(rt, req.SessionID, req.WorktreeID).Done(mode == "plan" && hasPlanTool(resp.toolCalls))
	}
	return resp, pid, nil
}

// parseTurnStream parses the live stream and emits chat events. Token deltas
// are coalesced into fewer chat:chunk events; buffered text is flushed before
// tool events, before blocking on more CLI output, and at the end, so event
// order is kept. Rust: parse_cursor_stream.
func parseTurnStream(rt *core.Runtime, req *backend.TurnRequest, stdout io.Reader, chatID string) (*response, error) {
	events := backend.NewEvents(rt, req.SessionID, req.WorktreeID)
	coalescer := proc.NewChunkCoalescer()
	emitChunk := func(batch string) {
		if batch != "" {
			events.Chunk(batch, req.RunID)
		}
	}
	flush := func() { emitChunk(coalescer.Flush()) }
	resp, err := parseStream(proc.FlushBeforeRead(stdout, flush), chatID, streamCallbacks{
		onChunk: func(chunk string) { emitChunk(coalescer.Push(chunk)) },
		onToolUse: func(tool parsedToolCall) {
			flush()
			events.ToolUse(tool.id, tool.name, toValue(tool.input), "")
			events.ToolBlock(tool.id)
		},
		onToolResult: func(toolUseID, output string) {
			flush()
			events.ToolResult(toolUseID, output, nil)
		},
	})
	flush()
	return resp, err
}

// OneShot runs one prompt in Cursor's read-only ask mode and returns the
// reply text. JSONSchema, Effort and the Claude options do not apply to
// Cursor. ctx is ignored, as Rust cannot stop a one-shot either. Rust:
// execute_one_shot_cursor.
func (cursorBackend) OneShot(_ context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	cliPath, err := resolveInstalledCLI(rt)
	if err != nil {
		return "", err
	}
	dir := req.WorkingDir
	if dir == "" {
		dir = "."
	}
	modelName := rawModel(req.Model)
	if modelName == "" {
		modelName = "auto"
	}
	args := append(baseArgs(dir), "--mode", "ask", "--sandbox", sandboxMode(), "--model", modelName)
	cmd := platform.CLICommand(cliPath, "", args...)
	if err := proc.ApplyExtraArgs(rt, model.BackendCursor, cmd); err != nil {
		return "", err
	}
	cmd.Dir = dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", errors.New("Failed to open Cursor CLI stdin")
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("Failed to run Cursor one-shot request: %v", err)
	}
	writePrompt(stdin, req.Prompt)

	waitErr := cmd.Wait()
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		stderrText := strings.ToValidUTF8(stderr.String(), "\uFFFD")
		return "", fmt.Errorf("Cursor one-shot request failed: %s", strings.TrimSpace(cursorcli.StripANSI(stderrText)))
	}
	if waitErr != nil {
		return "", fmt.Errorf("Failed to run Cursor one-shot request: %v", waitErr)
	}

	resp, err := parseStream(&stdout, "", streamCallbacks{})
	if err != nil {
		return "", err
	}
	if resp.content == "" {
		return "", errors.New("No text content found in Cursor response")
	}
	return resp.content, nil
}
