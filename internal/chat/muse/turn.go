package muse

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	cli "github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// museBackend runs Muse turns. Rust: chat/muse.rs execute_muse and the Muse
// arm and resume_session branch of chat/commands.rs.
type museBackend struct{}

var errNotInstalled = errors.New("Muse Code CLI not installed")

// useDetachedHost: Unix turns run through the detached MSP host; Windows
// runs `muse serve` attached (Rust cfg(unix)).
var useDetachedHost = runtime.GOOS != "windows"

const (
	tailStartupTimeout     = 120 * time.Second
	tailDeadProcessTimeout = 2 * time.Second
)

func (museBackend) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	binary := cli.ResolveBinary(rt)
	if !cli.BinaryExists(binary) {
		return nil, errNotInstalled
	}
	effort := ""
	if req.Effort != nil {
		effort, _ = req.Effort.EffortValue()
	}
	events := backend.NewEvents(rt, req.SessionID, req.WorktreeID)
	run := runDetached
	if !useDetachedHost {
		run = runAttached
	}
	r, err := run(rt, req, events, binary, effort)
	if err != nil {
		return nil, err
	}
	r = finishResponse(events, req.ExecutionMode, r)
	return &backend.TurnResult{
		Content:       r.content,
		ResumeID:      r.sessionID,
		ToolCalls:     r.toolCalls,
		ContentBlocks: r.blocks,
		Cancelled:     r.cancelled,
		Usage:         r.usage,
	}, nil
}

func cancelledResponse(req *backend.TurnRequest) response {
	return response{sessionID: req.ResumeID, cancelled: true}
}

func killHost(pid int) {
	_ = platform.KillProcessTree(pid)
	_ = platform.KillProcess(pid)
}

func runDetached(rt *core.Runtime, req *backend.TurnRequest, events backend.Events, binary, effort string) (response, error) {
	pid, socket, err := spawnHost(rt, req, binary, effort)
	if err != nil {
		return response{}, err
	}
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	if !registry.RegisterDetachedProcess(req.SessionID, pid) {
		killHost(pid)
		return cancelledResponse(req), nil
	}
	message := req.Message
	if err := backend.SendHostLine(socket, hostCommandLine("prompt", &message), hostLabel); err != nil {
		registry.UnregisterProcessIfOwned(req.SessionID, pid)
		killHost(pid)
		return response{}, err
	}
	r, err := tailOutput(events, req.OutputFile, pid)
	registry.UnregisterProcessIfOwned(req.SessionID, pid)
	if err != nil {
		return response{}, err
	}
	if r.sessionID == "" {
		r.sessionID = req.ResumeID
	}
	return r, nil
}

// spawnHost relaunches Jean as the detached MSP host and waits for its
// socket. It returns the host pid and socket path.
func spawnHost(rt *core.Runtime, req *backend.TurnRequest, binary, effort string) (int, string, error) {
	runID := backend.RunIDFromOutputFile(req.OutputFile)
	socket := socketPath(rt.DataDir, req.SessionID, runID)
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create Muse MSP socket directory: %v", err)
	}
	_ = os.Remove(socket)
	logDir := filepath.Join(rt.DataDir, "muse-msp-hosts")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create Muse MSP host log directory: %v", err)
	}
	logFile := filepath.Join(logDir, req.SessionID+"-"+runID+".log")
	executable, err := proc.HostExecutable()
	if err != nil {
		return 0, "", err
	}
	args, err := hostArgs(rt, req, socket, binary, effort)
	if err != nil {
		return 0, "", err
	}
	var env []string
	if req.SystemPrompt != "" {
		env = append(env, developerPromptEnv+"="+req.SystemPrompt)
	}
	if servers := mspMCPServers(req.JeanMCPEntry); servers != nil {
		env = append(env, mcpServersEnv+"="+compact(servers))
	}
	pid, err := proc.SpawnDetachedProcess(executable, args, logFile, rt.DataDir, env)
	if err != nil {
		return 0, "", err
	}
	if err := waitForHostSocket(socket, pid, hostSocketTimeout); err != nil {
		return 0, "", err
	}
	return pid, socket, nil
}

// hostArgs is the host's argv. The user's extra serve args ride along as
// --muse-arg values so they never read as host flags.
func hostArgs(rt *core.Runtime, req *backend.TurnRequest, socket, binary, effort string) ([]string, error) {
	args := []string{
		HostArg,
		"--socket", socket,
		"--output", req.OutputFile,
		"--cwd", req.WorkingDir,
		"--muse-cli", binary,
		"--jean-session", req.SessionID,
		"--worktree", req.WorktreeID,
	}
	for _, flag := range []struct{ name, value string }{
		{"--existing-session", req.ResumeID},
		{"--model", req.Model},
		{"--execution-mode", req.ExecutionMode},
		{"--effort", effort},
	} {
		if flag.value != "" {
			args = append(args, flag.name, flag.value)
		}
	}
	extra, err := proc.ExtraArgsFor(rt, model.BackendMuse, serveJeanArgs)
	if err != nil {
		return nil, err
	}
	for _, value := range extra {
		args = append(args, "--muse-arg", value)
	}
	return args, nil
}

// waitForHostSocket waits until the host accepts connections, failing early
// when the host exits. backend.WaitForHostSocket has a 15 s timeout and other
// messages; the Muse host gets 60 s (its session/start comes first).
func waitForHostSocket(socket string, pid int, timeout time.Duration) error {
	started := time.Now()
	for {
		if conn, err := net.Dial("unix", socket); err == nil {
			conn.Close()
			return nil
		}
		if !platform.IsProcessAlive(pid) {
			return fmt.Errorf("Muse MSP host exited before socket appeared at %s", socket)
		}
		if time.Since(started) > timeout {
			return fmt.Errorf("Timed out waiting for Muse MSP host socket at %s", socket)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// tailOutput follows a host run's JSONL from the start until the result
// marker, emitting live events. It also serves resumed runs after a restart.
func tailOutput(events backend.Events, outputFile string, pid int) (response, error) {
	tailer, err := proc.NewTailerFromStart(outputFile)
	if err != nil {
		return response{}, err
	}
	defer tailer.Close()
	sink := newTurnSink(events)
	startedAt := time.Now()
	lastOutputAt := time.Now()
	receivedOutput := false
	for {
		lines, err := tailer.Poll()
		if err != nil {
			return response{}, err
		}
		completed := false
		for _, line := range lines {
			v, ok := decodeLine(strings.TrimSpace(line))
			if !ok {
				continue
			}
			terminal, err := mergeHostLine(&sink.response, v)
			if err != nil {
				sink.flush()
				return response{}, err
			}
			completed = completed || terminal
			sink.handle(v)
			receivedOutput = true
			lastOutputAt = time.Now()
		}
		if deadline, ok := sink.coalescer.Deadline(); ok && !time.Now().Before(deadline) {
			sink.flush()
		}
		if completed {
			break
		}
		if !platform.IsProcessAlive(pid) {
			if !receivedOutput && time.Since(startedAt) > tailStartupTimeout ||
				receivedOutput && time.Since(lastOutputAt) > tailDeadProcessTimeout {
				sink.response.cancelled = true
				break
			}
		}
		sleep := proc.NextPollInterval(len(lines) > 0, time.Since(lastOutputAt))
		if deadline, ok := sink.coalescer.Deadline(); ok {
			sleep = max(0, min(sleep, time.Until(deadline)))
		}
		time.Sleep(sleep)
	}
	return sink.finish(), nil
}

// runAttached runs `muse serve` in-process, for platforms without the
// detached host. It compiles everywhere so it cannot rot.
func runAttached(rt *core.Runtime, req *backend.TurnRequest, events backend.Events, binary, effort string) (response, error) {
	mode := cli.ModeFor(req.ExecutionMode)
	env := []string{
		"JEAN_SESSION_ID=" + req.SessionID,
		agentbrowser.SessionEnv + "=" + agentbrowser.SessionName(req.SessionID),
		"JEAN_WORKTREE_ID=" + req.WorktreeID,
	}
	extra, err := proc.ExtraArgsFor(rt, model.BackendMuse, serveJeanArgs)
	if err != nil {
		return response{}, err
	}
	cmd, client, err := spawnServe(binary, serveOptions{
		cwd:             req.WorkingDir,
		mode:            mode,
		model:           req.Model,
		developerPrompt: req.SystemPrompt,
		provider:        cli.ProviderOverride(),
		extraArgs:       extra,
	}, env)
	if err != nil {
		return response{}, err
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	if !registry.RegisterProcess(req.SessionID, pid) {
		platform.KillAndReap(cmd)
		return cancelledResponse(req), nil
	}

	sink := newTurnSink(events)
	completed, turnEnded, turnErr := func() (any, bool, error) {
		museSessionID, err := func() (string, error) {
			if _, err := initialize(client, ignoreLines); err != nil {
				return "", err
			}
			return openSession(client, req.WorkingDir, mode, req.ResumeID, mspMCPServers(req.JeanMCPEntry), ignoreLines)
		}()
		if err != nil {
			return nil, false, err
		}
		sink.response.sessionID = museSessionID
		live := func(v any) error { sink.handle(v); return nil }
		if _, err := startTurn(client, museSessionID, req.Message, effort, live); err != nil {
			return nil, false, err
		}
		return client.readUntil(isTurnCompleted, live)
	}()
	cancelled := !registry.IsProcessRegistered(req.SessionID, pid)
	registry.UnregisterProcessIfOwned(req.SessionID, pid)
	platform.KillAndReap(cmd)

	outcome := turnOutcome{kind: turnCompleted}
	switch {
	case turnErr != nil && cancelled:
		outcome.kind = turnCancelled
	case turnErr != nil:
		return response{}, turnErr
	case turnEnded:
		outcome, _ = parseTurnOutcome(completed)
	case cancelled:
		outcome.kind = turnCancelled
	default:
		outcome = turnOutcome{kind: turnFailed, message: "Muse exited before the turn completed"}
	}
	r := sink.finish()
	switch outcome.kind {
	case turnCancelled:
		r.cancelled = true
	case turnFailed:
		return response{}, errors.New(outcome.message)
	}
	r.cancelled = r.cancelled || cancelled
	return r, nil
}

// Resume re-attaches to a host run that outlived Jean. Rust: the Muse branch
// of resume_session.
func (museBackend) Resume(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	if req.Run.PID == nil {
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
		log.Printf("Resume Muse session %s was cancelled before tailing started", req.SessionID)
		return backend.ResumeRefused, nil
	}
	executionMode := ""
	if req.Run.ExecutionMode != nil {
		executionMode = *req.Run.ExecutionMode
	}
	go func() {
		defer req.Done()
		resumeTail(rt, req.SessionID, req.WorktreeID, runID, executionMode, req.OutputFile, pid)
	}()
	return backend.ResumeStarted, nil
}

func resumeTail(rt *core.Runtime, sessionID, worktreeID, runID, executionMode, outputFile string, pid int) {
	events := backend.NewEvents(rt, sessionID, worktreeID)
	r, err := tailOutput(events, outputFile, pid)
	if err != nil {
		log.Printf("Resume Muse tail failed for run %s: %v", runID, err)
		if writer, err := store.ResumeRunLogWriter(rt, sessionID, runID); err == nil {
			_ = writer.Crash()
			_ = writer.Close()
		}
		registry.UnregisterProcessIfOwned(sessionID, pid)
		events.Done(false)
		return
	}
	r = finishResponse(events, executionMode, r)
	if writer, err := store.ResumeRunLogWriter(rt, sessionID, runID); err == nil {
		if err := writer.Complete(core.NewUUID(), nil, r.usage); err != nil {
			log.Printf("Failed to mark resumed Muse run completed: %v", err)
		}
		_ = writer.Close()
	}
	registry.UnregisterProcessIfOwned(sessionID, pid)
	if r.cancelled {
		events.Done(false)
	}
	if r.sessionID == "" {
		return
	}
	err = store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		museSessionID := r.sessionID
		m.MuseSessionID = &museSessionID
		if run := m.FindRun(runID); run != nil {
			run.MuseSessionID = &museSessionID
			run.Usage = r.usage
		}
	})
	if err != nil {
		log.Printf("Failed to persist recovered Muse session id: %v", err)
	}
}

// abortHost asks a session's running host to cancel its turn before the
// registry kills it. Rust: registry::try_abort_muse_msp_host.
func abortHost(rt *core.Runtime, sessionID, runID string) (keepProcess bool) {
	if err := backend.SendHostLine(socketPath(rt.DataDir, sessionID, runID), hostCommandLine("cancel", nil), hostLabel); err != nil {
		log.Printf("Failed to send Muse MSP cancel before kill for session %s: %v", sessionID, err)
	}
	return false
}
