package commandcode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	cccli "github.com/coollabsio/jean/internal/cli/commandcode"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

func init() {
	backend.Register(model.BackendCommandcode, commandcode{})
}

// commandcode runs turns through Command Code's documented headless mode
// (`cmd -p`), which prints only the final answer. With --verbose the CLI
// writes the native session id to stderr (`session: <id>`); Jean resumes that
// conversation with --resume on the next turn and emits one synthetic final
// chat:chunk. Docs: https://commandcode.ai/docs/core-concepts/headless.
// Rust: chat/commandcode.rs.
type commandcode struct{}

var (
	_ backend.Backend    = commandcode{}
	_ backend.OneShotter = commandcode{}
)

// defaultMaxTurns is --max-turns for one-shots and when preferences cannot
// be read.
const defaultMaxTurns = 30

const (
	planOpen     = "<jean-plan>"
	planClose    = "</jean-plan>"
	planContract = `<commandcode_plan_contract>
Jean runs Command Code headlessly, so native interactive plan-exit callbacks are unavailable.
- For normal answers, questions, greetings, and analysis that is not ready for implementation approval: respond normally.
- When you have a concrete implementation plan that should pause for Jean's Approve/YOLO controls: wrap only that plan in <jean-plan>...</jean-plan>.
- Do not call exit_plan_mode in this headless integration.
</commandcode_plan_contract>`
)

func (commandcode) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	binary := cccli.ResolveBinary(rt)
	if _, err := os.Stat(binary); err != nil {
		log.Printf("Command Code CLI not found for session=%s resolved_path=%s", req.SessionID, binary)
		return nil, errors.New("Command Code CLI not found. Install it with `npm install -g command-code` and run `cmd login`.")
	}
	mode := req.ExecutionMode
	if mode == "" {
		mode = "build"
	}
	args := []string{"-p", "--verbose", "--trust", "--skip-onboarding", "--max-turns", strconv.FormatUint(uint64(maxTurns(rt)), 10)}
	if req.ResumeID != "" {
		args = append(args, "--resume", req.ResumeID)
	}
	if m, ok := cliModel(req.Model); ok {
		args = append(args, "--model", m)
	}
	args = append(args, modeArgs(mode)...)
	cmd := platform.CLICommand(binary, req.WorkingDir, args...)
	if err := proc.ApplyExtraArgs(rt, model.BackendCommandcode, cmd); err != nil {
		return nil, err
	}
	cmd.Stdin = strings.NewReader(buildPrompt(req.SystemPrompt, req.Message, mode))
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdoutBuf, &stderrBuf
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Failed to spawn Command Code CLI: %v", err)
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	// Rust never registers this process, so cancel cannot stop it. Register
	// it like Cursor so cancel_chat_message kills it.
	if !registry.RegisterProcess(req.SessionID, pid) {
		_ = cmd.Wait()
		return &backend.TurnResult{ResumeID: req.ResumeID, Cancelled: true}, nil
	}
	code, waitErr := exitCode(cmd.Wait())
	userCancelled := !registry.IsProcessRegistered(req.SessionID, pid)
	registry.UnregisterProcessIfOwned(req.SessionID, pid)
	if waitErr != nil {
		return nil, fmt.Errorf("Failed to wait for Command Code CLI: %v", waitErr)
	}
	stdout := stripANSI(platform.Lossy(stdoutBuf.Bytes()))
	stderr := stripANSI(platform.Lossy(stderrBuf.Bytes()))

	// Prefer the id from --verbose stderr; fall back to the resumed id so a
	// turn without the verbose line still keeps its resume id.
	sessionID, ok := parseSessionID(stderr)
	if !ok {
		sessionID = req.ResumeID
	}
	ev := backend.NewEvents(rt, req.SessionID, req.WorktreeID)
	if code != 0 && (code == 130 || userCancelled) {
		ev.Done(false)
		return &backend.TurnResult{ResumeID: sessionID, Cancelled: true}, nil
	}
	if code != 0 {
		return nil, errors.New(errorForStatus(code, stderr))
	}

	content, planned := parsePlanOutput(stdout)
	waiting := mode == "plan" && planned
	var native *nativeTurn
	if sessionID != "" {
		native = readNativeTurn(sessionID)
	}
	if content != "" {
		ev.Chunk(content, req.RunID)
	} else {
		log.Printf("Command Code completed with empty stdout session=%s worktree=%s", req.SessionID, req.WorktreeID)
	}
	ev.Done(waiting)

	result := &backend.TurnResult{Content: content, ResumeID: sessionID, WaitingForPlan: waiting}
	switch {
	case native != nil:
		result.ToolCalls, result.ContentBlocks = native.toolCalls, native.blocks
	case content != "":
		result.ContentBlocks = []model.ContentBlock{model.TextBlock(content)}
	}
	return result, nil
}

// OneShot runs one prompt and returns the CLI's final answer. Rust:
// execute_one_shot_commandcode.
func (commandcode) OneShot(_ context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	binary := cccli.ResolveBinary(rt)
	if _, err := os.Stat(binary); err != nil {
		log.Printf("Command Code CLI not found for one-shot resolved_path=%s", binary)
		return "", errors.New("Command Code CLI not found. Install it with `npm install -g command-code`.")
	}
	args := []string{"-p", "--trust", "--skip-onboarding", "--max-turns", strconv.Itoa(defaultMaxTurns)}
	if m, ok := cliModel(req.Model); ok {
		args = append(args, "--model", m)
	}
	mode := req.ExecutionMode
	if mode == "" {
		mode = "build"
	}
	args = append(args, modeArgs(mode)...)
	cmd := platform.CLICommand(binary, req.WorkingDir, args...)
	if err := proc.ApplyExtraArgs(rt, model.BackendCommandcode, cmd); err != nil {
		return "", err
	}
	cmd.Stdin = strings.NewReader(req.Prompt)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdoutBuf, &stderrBuf
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("Failed to spawn Command Code CLI: %v", err)
	}
	code, waitErr := exitCode(cmd.Wait())
	if waitErr != nil {
		return "", fmt.Errorf("Failed to wait for Command Code CLI: %v", waitErr)
	}
	if code != 0 {
		return "", errors.New(errorForStatus(code, stripANSI(platform.Lossy(stderrBuf.Bytes()))))
	}
	return strings.TrimSpace(stripANSI(platform.Lossy(stdoutBuf.Bytes()))), nil
}

// exitCode splits cmd.Wait's error into the exit code (0 on success, -1 when
// a signal ended the process: Rust's code() == None) and a real wait error.
func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 0, err
}

func maxTurns(rt *core.Runtime) uint32 {
	turns := uint32(defaultMaxTurns)
	if prefs, err := preferences.Read(rt); err == nil {
		turns = prefs.CommandcodeMaxTurns
	}
	// Same bounds as the Settings input; web access can patch preferences.
	return min(max(turns, 1), 200)
}

func modeArgs(mode string) []string {
	switch mode {
	case "yolo":
		return []string{"--yolo"}
	case "build":
		return []string{"--auto-accept"}
	}
	return []string{"--permission-mode", "plan"}
}

// cliModel strips Jean's "commandcode/" prefix; the default model omits
// --model.
func cliModel(m string) (string, bool) {
	m = strings.TrimSpace(m)
	if m == "" || m == "commandcode/default" || m == "default" {
		return "", false
	}
	return strings.TrimPrefix(m, "commandcode/"), true
}

// buildPrompt is the stdin prompt: Jean's context, the plan contract in plan
// mode, then the message.
func buildPrompt(systemContext, message, mode string) string {
	var prompt strings.Builder
	if ctx := strings.TrimSpace(systemContext); ctx != "" {
		prompt.WriteString("<jean_context>\n" + ctx + "\n</jean_context>\n\n")
	}
	if mode == "plan" {
		prompt.WriteString(planContract + "\n\n")
	}
	prompt.WriteString(message)
	return prompt.String()
}

// parseSessionID reads the native session id from --verbose stderr.
func parseSessionID(stderr string) (string, bool) {
	for _, line := range strings.Split(stderr, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "session:")
		if !ok {
			continue
		}
		if id := strings.TrimSpace(rest); id != "" {
			return id, true
		}
	}
	return "", false
}

// parsePlanOutput returns the plan inside <jean-plan> tags and true, or the
// whole trimmed output and false.
func parsePlanOutput(content string) (string, bool) {
	trimmed := strings.TrimSpace(content)
	_, after, ok := strings.Cut(trimmed, planOpen)
	if !ok {
		return trimmed, false
	}
	plan, _, ok := strings.Cut(after, planClose)
	if !ok {
		return trimmed, false
	}
	return strings.TrimSpace(plan), true
}

func errorForStatus(code int, stderr string) string {
	base := "Command Code run failed."
	switch code {
	case 3:
		base = "Command Code is not authenticated. Run `cmd login`."
	case 4:
		base = "Command Code denied a requested permission."
	case 5:
		base = "Command Code rate limit exceeded."
	case 6:
		base = "Command Code network failure."
	case 7:
		base = "Command Code API server error."
	case 130:
		base = "Command Code run interrupted."
	}
	if stderr = strings.TrimSpace(stripANSI(stderr)); stderr != "" {
		return base + "\n" + stderr
	}
	return base
}

// stripANSI drops CSI escape sequences and any other lone ESC.
func stripANSI(input string) string {
	var out strings.Builder
	out.Grow(len(input))
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\x1b' {
			out.WriteRune(runes[i])
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '[' {
			i++
			for i+1 < len(runes) {
				i++
				if runes[i] >= '@' && runes[i] <= '~' {
					break
				}
			}
		}
	}
	return out.String()
}
