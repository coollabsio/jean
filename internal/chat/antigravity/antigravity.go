package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	agycli "github.com/coollabsio/jean/internal/cli/antigravity"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/platform"
)

func init() {
	backend.Register(model.BackendAntigravity, antigravity{})
	store.RegisterBackendLog(model.BackendAntigravity, store.BackendLog{Parse: parseRunToMessage})
}

// antigravity runs turns through `agy --output-format stream-json`.
type antigravity struct{}

var (
	_ backend.Backend    = antigravity{}
	_ backend.OneShotter = antigravity{}
	_ backend.Resumer    = antigravity{}
)

// detachedRuns: on Unix the CLI runs detached and writes the run log itself,
// so the run survives Jean quitting and Resume re-attaches. Elsewhere Jean
// reads the CLI's stdout and copies it to the run log.
var detachedRuns = runtime.GOOS != "windows"

// exitGrace is how long the tailer waits before it trusts a dead pid: a
// freshly spawned CLI may not be visible yet.
var exitGrace = 2 * time.Second

func (antigravity) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	binary := agycli.ResolveBinary(rt)
	if !agycli.BinaryExists(binary) {
		return nil, errors.New("Antigravity CLI not installed")
	}
	args := turnArgs(req)
	extra, err := proc.ExtraArgsFor(rt, model.BackendAntigravity, args)
	if err != nil {
		return nil, err
	}
	args = append(args, extra...)

	ev := backend.NewEvents(rt, req.SessionID, req.WorktreeID)
	run := runAttached
	if detachedRuns {
		run = runDetached
	}
	r, err := run(ev, binary, args, req)
	if err != nil {
		return nil, err
	}
	finish(ev, req.ExecutionMode, r)
	return r.turnResult(), nil
}

func turnPrompt(req *backend.TurnRequest) string {
	if req.SystemPrompt != "" {
		return req.SystemPrompt + "\n\n" + req.Message
	}
	return req.Message
}

func turnArgs(req *backend.TurnRequest) []string {
	// Detached runs must survive Jean closing. Only attached runs can rely on a pipe.
	args := []string{"--input-format", "text"}
	if detachedRuns {
		args = []string{"-p", turnPrompt(req)}
	}
	args = append(args, "--output-format", "stream-json")
	args = append(args, modeArgs(req.ExecutionMode)...)
	if req.ResumeID != "" {
		args = append(args, "--conversation", req.ResumeID)
	}
	var effort string
	if req.Effort != nil {
		effort, _ = req.Effort.EffortValue()
	}
	return appendModelArgs(args, req.Model, effort)
}

func appendModelArgs(args []string, modelID, effort string) []string {
	if m, ok := cliModel(modelID); ok {
		args = append(args, "--model", m)
		// Variant IDs select their own effort. Orchestrator has a fixed budget.
		_, variant := cliEffort(m[strings.LastIndexByte(m, '-')+1:])
		if variant || m == "gemini-pro-orchestrator" || strings.HasPrefix(m, "gemini-pro-orchestrator-") {
			return args
		}
	}
	if e, ok := cliEffort(effort); ok {
		args = append(args, "--effort", e)
	}
	return args
}

// cliModel strips Jean's "antigravity/" prefix; default and auto omit --model.
func cliModel(m string) (string, bool) {
	m = strings.TrimPrefix(m, "antigravity/")
	return m, m != "" && m != "default" && m != "auto"
}

// cliEffort passes the `agy --effort` levels of agy 1.5.x. Other levels,
// such as adaptive, omit the flag.
func cliEffort(effort string) (string, bool) {
	switch effort {
	case "low", "medium", "high", "xhigh", "max":
		return effort, true
	}
	return "", false
}

func modeArgs(mode string) []string {
	switch mode {
	case "yolo":
		return []string{"--mode", "accept-edits", "--dangerously-skip-permissions"}
	case "build", "":
		return []string{"--mode", "accept-edits", "--sandbox", "--dangerously-skip-permissions"}
	}
	return []string{"--mode", "plan", "--sandbox"}
}

// runDetached starts the CLI detached with its output appended to the run
// log, then tails the log until the result event or the process exits.
func runDetached(ev backend.Events, binary string, args []string, req *backend.TurnRequest) (*response, error) {
	pid, err := proc.SpawnDetachedProcess(binary, args, req.OutputFile, req.WorkingDir, mcpauth.SessionEnv(req.SessionID))
	if err != nil {
		return nil, err
	}
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	if !registry.RegisterDetachedProcess(req.SessionID, pid) {
		_ = platform.KillProcessTree(pid)
		return nil, errors.New("Antigravity run cancelled before it started")
	}
	defer registry.UnregisterProcessIfOwned(req.SessionID, pid)
	return tail(ev, req.OutputFile, pid)
}

// tail reads the run log from its first line until the result event, or
// until the process is gone.
func tail(ev backend.Events, outputFile string, pid int) (*response, error) {
	tailer, err := proc.NewTailerFromStart(outputFile)
	if err != nil {
		return nil, err
	}
	defer tailer.Close()
	r := &response{}
	co := proc.NewChunkCoalescer()
	start := time.Now()
	lastData := start
	for {
		lines, err := tailer.Poll()
		if err != nil {
			return nil, err
		}
		if len(lines) > 0 {
			lastData = time.Now()
		}
		for _, line := range lines {
			value, ok := parseLine(line)
			if !ok {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					r.diagnostics = append(r.diagnostics, trimmed)
				}
				continue
			}
			before := len(r.blocks)
			if r.merge(value) {
				flush(ev, co)
				r.content = strings.TrimSpace(r.content)
				if err := r.failure(); err != nil {
					return nil, err
				}
				return r, nil
			}
			r.emitNew(ev, before, co)
		}
		// Release buffered text once its window elapsed, even when the
		// stream idles mid-sentence.
		if deadline, ok := co.Deadline(); ok && !time.Now().Before(deadline) {
			flush(ev, co)
		}
		if !platform.IsProcessAlive(pid) && time.Since(start) > exitGrace {
			flush(ev, co)
			return finalizeDeadProcess(r)
		}
		sleep := proc.NextPollInterval(len(lines) > 0, time.Since(lastData))
		if deadline, ok := co.Deadline(); ok {
			sleep = max(0, min(sleep, time.Until(deadline)))
		}
		time.Sleep(sleep)
	}
}

// runAttached runs the CLI as a child, copies each stdout line to the run
// log and merges it as it arrives. The run does not survive Jean.
func runAttached(ev backend.Events, binary string, args []string, req *backend.TurnRequest) (*response, error) {
	logFile, err := os.OpenFile(req.OutputFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("Failed to open Antigravity run log: %v", err)
	}
	defer logFile.Close()

	cmd := platform.CLICommand(binary, req.WorkingDir, args...)
	cmd.Env = append(cmd.Environ(), mcpauth.SessionEnv(req.SessionID)...)
	// Keep the full handoff outside the Windows CreateProcess command line.
	prompt := turnPrompt(req)
	if prompt == "" {
		return nil, errors.New("Antigravity requires a prompt")
	}
	cmd.Stdin = strings.NewReader(prompt)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("Failed to start Antigravity CLI: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Failed to start Antigravity CLI: %v", err)
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	if !registry.RegisterProcess(req.SessionID, pid) {
		platform.KillAndReap(cmd)
		return nil, errors.New("Antigravity run cancelled before it started")
	}
	defer registry.UnregisterProcessIfOwned(req.SessionID, pid)

	r := &response{}
	sawResult := false
	// Coalesce deltas; flush before blocking on more CLI output and when the
	// stream ends.
	co := proc.NewChunkCoalescer()
	reader := bufio.NewReader(proc.FlushBeforeRead(stdout, func() { flush(ev, co) }))
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil && readErr != io.EOF {
			platform.KillAndReap(cmd)
			return nil, fmt.Errorf("Failed to read Antigravity output: %v", readErr)
		}
		if line != "" {
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			if _, err := fmt.Fprintln(logFile, line); err != nil {
				flush(ev, co)
				platform.KillAndReap(cmd)
				return nil, fmt.Errorf("Failed to save Antigravity output: %v", err)
			}
			if value, ok := parseLine(line); ok {
				before := len(r.blocks)
				if r.merge(value) {
					sawResult = true
				}
				r.emitNew(ev, before, co)
			} else if trimmed := strings.TrimSpace(line); trimmed != "" {
				r.diagnostics = append(r.diagnostics, trimmed)
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	flush(ev, co)

	waitErr := cmd.Wait()
	if err := r.failure(); err != nil {
		return nil, err
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			return nil, errors.New("Antigravity CLI exited before it completed. Open Settings → Antigravity CLI to check authentication and permissions.")
		}
		return nil, fmt.Errorf("Failed to wait for Antigravity CLI: %v", waitErr)
	}
	if !sawResult {
		return finalizeDeadProcess(r)
	}
	r.content = strings.TrimSpace(r.content)
	return r, nil
}

// Resume re-attaches to a detached run that outlived Jean.
func (antigravity) Resume(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	if req.Run.PID == nil || !platform.IsProcessAlive(int(*req.Run.PID)) {
		return backend.ResumeSkipped, nil
	}
	pid := int(*req.Run.PID)
	runID := req.Run.RunID
	err := store.WithExistingMetadataMut(rt, req.SessionID, func(m *model.SessionMetadata) {
		if run := m.FindRun(runID); run != nil {
			run.Status = model.RunRunning
		}
	})
	if err != nil {
		return backend.ResumeSkipped, err
	}
	if !registry.RegisterDetachedProcess(req.SessionID, pid) {
		return backend.ResumeRefused, nil
	}
	executionMode := ""
	if req.Run.ExecutionMode != nil {
		executionMode = *req.Run.ExecutionMode
	}
	go func() {
		defer req.Done()
		defer registry.UnregisterProcessIfOwned(req.SessionID, pid)
		ev := backend.NewEvents(rt, req.SessionID, req.WorktreeID)
		r, err := tail(ev, req.OutputFile, pid)
		if err != nil {
			log.Printf("Resume Antigravity tail failed for run %s: %v", runID, err)
			if writer, werr := store.ResumeRunLogWriter(rt, req.SessionID, runID); werr == nil {
				_ = writer.Crash()
				_ = writer.Close()
			}
			ev.Error(err.Error())
			return
		}
		finish(ev, executionMode, r)
		if writer, werr := store.ResumeRunLogWriter(rt, req.SessionID, runID); werr == nil {
			_ = writer.Complete(core.NewUUID(), nil, r.usage)
			_ = writer.Close()
		}
		if r.sessionID == "" {
			return
		}
		_ = store.WithExistingMetadataMut(rt, req.SessionID, func(m *model.SessionMetadata) {
			id := r.sessionID
			m.AntigravitySessionID = &id
			if run := m.FindRun(runID); run != nil {
				run.AntigravitySessionID = &id
				run.Usage = r.usage
			}
		})
	}()
	return backend.ResumeStarted, nil
}

// OneShot runs one prompt in plan mode with JSON output.
func (antigravity) OneShot(_ context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	binary := agycli.ResolveBinary(rt)
	if !agycli.BinaryExists(binary) {
		return "", errors.New("Antigravity CLI not installed")
	}
	dir := req.WorkingDir
	if dir == "" {
		dir = "."
	}
	if req.Prompt == "" {
		return "", errors.New("Antigravity requires a prompt")
	}
	args := append([]string{"--input-format", "text", "--output-format", "json"}, modeArgs("plan")...)
	if req.JSONSchema != "" {
		args = append(args, "--json-schema", req.JSONSchema)
	}
	args = appendModelArgs(args, req.Model, req.Effort)
	cmd := platform.CLICommand(binary, dir, args...)
	cmd.Stdin = strings.NewReader(req.Prompt)
	if err := proc.ApplyExtraArgs(rt, model.BackendAntigravity, cmd); err != nil {
		return "", err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			var result struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(stdout.Bytes(), &result) == nil && result.Error != "" {
				return "", errors.New(result.Error)
			}
			return "", fmt.Errorf("Antigravity one-shot request failed: %s", strings.TrimSpace(stderr.String()))
		}
		return "", fmt.Errorf("Failed to run Antigravity one-shot request: %v", err)
	}
	return oneShotReply(stdout.Bytes())
}

// oneShotReply is the structured output of a `--output-format json`
// envelope (as compact JSON), else its response text.
func oneShotReply(stdout []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(stdout))
	dec.UseNumber()
	var envelope any
	if err := dec.Decode(&envelope); err != nil {
		return "", fmt.Errorf("Failed to parse Antigravity JSON output: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", errors.New("Failed to parse Antigravity JSON output: trailing characters")
	}
	if structured, ok := get(envelope, "structured_output"); ok {
		return string(mustValue(structured)), nil
	}
	if text, ok := asStr(get(envelope, "response")); ok {
		return text, nil
	}
	return "", errors.New("Antigravity JSON output did not contain structured_output or response")
}
