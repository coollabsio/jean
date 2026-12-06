package pi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	picli "github.com/coollabsio/jean/internal/cli/pi"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// HostArg is the marker argument of the detached PI RPC host process.
// Rust: PI_RPC_HOST_ARG.
const HostArg = "--jean-pi-rpc-host"

// hostLabel names the host in socket errors.
const hostLabel = "PI RPC host"

func init() {
	backend.Register(model.BackendPi, piBackend{})
	core.RegisterHostMode(HostArg, runHost)
	registry.RegisterHostAborter(model.BackendPi.String(), func(rt *core.Runtime, sessionID, runID string) bool {
		abortHost(rt.DataDir, sessionID, runID)
		return false
	})
	store.RegisterBackendLog(model.BackendPi, store.BackendLog{Parse: parseRunToMessage})
}

// piBackend runs PI turns. It implements backend.Backend, OneShotter,
// Steerer, and Resumer.
type piBackend struct{}

// socketPath is <app data>/r/p<session><run>.sock. Rust: pi_rpc_socket_path.
func socketPath(appDataDir, sessionID, runID string) string {
	return backend.HostSocketPath(appDataDir, 'p', sessionID, runID)
}

// Run executes one PI turn. Rust: the Pi arm of send_chat_message and
// execute_pi.
func (piBackend) Run(_ context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	ownsPolicy := false
	if prefs, err := preferences.Read(rt); err == nil {
		ownsPolicy = prefs.PiAgentOwnsPolicy
	}
	r, err := execute(rt, req, ownsPolicy)
	if err != nil {
		log.Printf("execute_pi FAILED: %v", err)
		return nil, err
	}
	toolCalls := r.toolCalls
	if toolCalls == nil {
		toolCalls = []model.ToolCall{}
	}
	return &backend.TurnResult{
		Content:       r.content,
		ResumeID:      r.sessionID,
		ToolCalls:     toolCalls,
		ContentBlocks: r.contentBlocks,
		Cancelled:     r.cancelled,
		Usage:         r.usage,
	}, nil
}

func resolveInstalledCLI(rt *core.Runtime) (string, error) {
	cliPath := picli.ResolveBinary(rt)
	if !platform.ResolvedCLIExists(cliPath) {
		return "", errors.New("PI CLI not installed")
	}
	return cliPath, nil
}

func execute(rt *core.Runtime, req *backend.TurnRequest, ownsPolicy bool) (*response, error) {
	cliPath, err := resolveInstalledCLI(rt)
	if err != nil {
		return nil, err
	}
	resumeID := usableSessionID(req.ResumeID, req.SessionID)
	var r *response
	if hostSupported {
		r, err = executeHost(rt, req, cliPath, ownsPolicy)
	} else {
		r, err = executeDirect(rt, req, cliPath, ownsPolicy)
	}
	if err != nil {
		return nil, err
	}
	// The run log header carries Jean's own session id; never resume with it.
	if r.sessionID == req.SessionID {
		r.sessionID = ""
	}
	if r.sessionID == "" {
		r.sessionID = resumeID
	}
	return r, nil
}

// executeHost runs the turn through the detached PI RPC host and tails the
// run log it writes. Rust: execute_pi (unix).
func executeHost(rt *core.Runtime, req *backend.TurnRequest, cliPath string, ownsPolicy bool) (*response, error) {
	runID := backend.RunIDFromOutputFile(req.OutputFile)
	args := rpcArgs(req, ownsPolicy)
	extra, err := proc.ExtraArgsFor(rt, model.BackendPi, args)
	if err != nil {
		return nil, err
	}
	args = append(args, extra...)
	policy := "jean"
	if ownsPolicy {
		policy = "pi"
	}
	log.Printf("[PI] spawning RPC host session=%s worktree=%s model=%q mode=%q policy=%s",
		req.SessionID, req.WorktreeID, rawModel(req.Model), req.ExecutionMode, policy)

	pid, socket, err := spawnHost(rt.DataDir, req.SessionID, runID, req.OutputFile, req.WorkingDir, cliPath, args)
	if err != nil {
		return nil, err
	}
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	if !registry.RegisterDetachedProcess(req.SessionID, pid) {
		// A cancel arrived before registration; the registry applied it.
		return &response{sessionID: usableSessionID(req.ResumeID, req.SessionID), cancelled: true}, nil
	}

	var autoCompact *bool
	if prefs, err := preferences.Read(rt); err == nil {
		autoCompact = prefs.PiAutoCompact
	}
	message := req.Message
	turnInput := autoCompactionLine(autoCompact) + rpcCommand("prompt", &message, "prompt-"+runID)
	if err := backend.SendHostLine(socket, turnInput, hostLabel); err != nil {
		registry.UnregisterProcessIfOwned(req.SessionID, pid)
		_ = platform.KillProcessTree(pid)
		_ = platform.KillProcess(pid)
		return nil, err
	}

	r, err := tailOutput(backend.NewEvents(rt, req.SessionID, req.WorktreeID), req.OutputFile, pid)
	registry.UnregisterProcessIfOwned(req.SessionID, pid)
	return r, err
}

// executeDirect runs `pi --mode json` with the prompt as its last argument,
// for platforms without the RPC host. The run does not survive Jean
// quitting and cannot be steered. Rust: execute_pi (not unix).
func executeDirect(rt *core.Runtime, req *backend.TurnRequest, cliPath string, ownsPolicy bool) (*response, error) {
	runID := backend.RunIDFromOutputFile(req.OutputFile)
	args := []string{"--mode", "json"}
	resumeID := usableSessionID(req.ResumeID, req.SessionID)
	if resumeID != "" {
		args = append(args, "--session", resumeID)
	}
	if m := rawModel(req.Model); m != "" {
		args = append(args, "--model", m)
	}
	thinking, hasThinking := thinkingLevel(req.Effort)
	if hasThinking {
		args = append(args, "--thinking", thinking)
	}
	args = appendPolicyArgs(args, req.ExecutionMode, req.SystemPrompt, ownsPolicy)
	extra, err := proc.ExtraArgsFor(rt, model.BackendPi, args)
	if err != nil {
		return nil, err
	}
	args = append(args, extra...)
	// The prompt stays the last positional argument.
	args = append(args, req.Message)

	policy := "jean"
	if ownsPolicy {
		policy = "pi"
	}
	log.Printf("[PI] spawning session=%s worktree=%s model=%q mode=%q thinking=%q policy=%s",
		req.SessionID, req.WorktreeID, rawModel(req.Model), req.ExecutionMode, thinking, policy)

	cmd := platform.WSLResolvedCLICommand(cliPath, req.WorkingDir, args...)
	cmd.Env = append(cmd.Environ(), "JEAN_SESSION_ID="+req.SessionID, "JEAN_WORKTREE_ID="+req.WorktreeID)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("Failed to capture PI stdout: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Failed to spawn PI CLI: %v", err)
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	if !registry.RegisterProcess(req.SessionID, pid) {
		platform.KillAndReap(cmd)
		return &response{sessionID: resumeID, cancelled: true}, nil
	}

	events := backend.NewEvents(rt, req.SessionID, req.WorktreeID)
	r, parseErr := parseStream(newStreamer(events, runID), stdout)
	if parseErr != nil {
		// Unblock a CLI still writing, then reap it.
		_ = stdout.Close()
	}
	waitErr := cmd.Wait()
	cancelled := !registry.IsProcessRegistered(req.SessionID, pid)
	registry.UnregisterProcessIfOwned(req.SessionID, pid)
	if parseErr != nil {
		return nil, parseErr
	}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return nil, fmt.Errorf("Failed to wait for PI CLI: %v", waitErr)
	}
	r.cancelled = cancelled
	if r.sessionID == req.SessionID {
		r.sessionID = ""
	}
	if r.sessionID == "" {
		r.sessionID = resumeID
	}

	if waitErr != nil && !cancelled {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = "PI CLI exited with a non-zero status"
		}
		events.Error(message)
		return nil, errors.New(message)
	}
	if !cancelled {
		waitingForPlan := false
		for _, tool := range r.toolCalls {
			if tool.Name == "ExitPlanMode" {
				waitingForPlan = true
				break
			}
		}
		events.Done(waitingForPlan)
	}
	return r, nil
}

// rawModel drops Jean's "pi/" prefix. Rust: raw_pi_model.
func rawModel(m string) string {
	return strings.TrimPrefix(m, "pi/")
}

// thinkingLevel maps the session effort to PI's --thinking. Adaptive omits
// the flag so PI chooses its own depth. Rust: pi_thinking_level.
func thinkingLevel(effort *model.EffortLevel) (string, bool) {
	if effort == nil {
		return "", false
	}
	switch *effort {
	case model.EffortAdaptive:
		return "", false
	case model.EffortXhigh, model.EffortMax, model.EffortUltracode:
		return "xhigh", true
	}
	// off, minimal, low, medium, high, and unknown values pass through.
	return string(*effort), true
}

// toolsForMode is PI's built-in tool allowlist per Jean execution mode.
func toolsForMode(mode string) string {
	if mode == "plan" {
		return "read,grep,find,ls"
	}
	return "read,grep,find,ls,bash,edit,write"
}

// appendPolicyArgs adds Jean's tool allowlist and system prompt, unless the
// user lets PI own its tools, extensions, and instructions.
func appendPolicyArgs(args []string, mode, systemPrompt string, ownsPolicy bool) []string {
	if ownsPolicy {
		return args
	}
	if mode == "" {
		mode = "build"
	}
	args = append(args, "--tools", toolsForMode(mode))
	if prompt := strings.TrimSpace(systemPrompt); prompt != "" {
		args = append(args, "--append-system-prompt", prompt)
	}
	return args
}

// usableSessionID is the PI session to resume: never blank and never Jean's
// own session id. Rust: usable_pi_session_id.
func usableSessionID(existing, jeanSessionID string) string {
	id := strings.TrimSpace(existing)
	if id == jeanSessionID {
		return ""
	}
	return id
}

// rpcArgs are the `pi --mode rpc` arguments; the prompt goes over RPC, never
// argv. Rust: build_pi_rpc_args.
func rpcArgs(req *backend.TurnRequest, ownsPolicy bool) []string {
	args := []string{"--mode", "rpc"}
	if id := usableSessionID(req.ResumeID, req.SessionID); id != "" {
		args = append(args, "--session", id)
	}
	if m := rawModel(req.Model); m != "" {
		args = append(args, "--model", m)
	}
	if thinking, ok := thinkingLevel(req.Effort); ok {
		args = append(args, "--thinking", thinking)
	}
	return appendPolicyArgs(args, req.ExecutionMode, req.SystemPrompt, ownsPolicy)
}

// OneShot runs one prompt in PI JSON mode with no session. Rust:
// execute_one_shot_pi.
func (piBackend) OneShot(_ context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	cliPath, err := resolveInstalledCLI(rt)
	if err != nil {
		return "", err
	}
	dir := req.WorkingDir
	if dir == "" {
		dir = "."
	}
	args := []string{"--mode", "json", "--no-session"}
	if req.Model != "" {
		args = append(args, "--model", rawModel(req.Model))
	}
	if req.Effort != "" {
		args = append(args, "--thinking", req.Effort)
	}
	cmd := platform.WSLResolvedCLICommand(cliPath, dir, args...)
	if err := proc.ApplyExtraArgs(rt, model.BackendPi, cmd); err != nil {
		return "", err
	}
	cmd.Args = append(cmd.Args, req.Prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return "", fmt.Errorf("Failed to run PI one-shot request: %v", err)
		}
		return "", fmt.Errorf("PI one-shot request failed: %s", strings.TrimSpace(stderr.String()))
	}
	r, err := parseStream(nil, &stdout)
	if err != nil {
		return "", err
	}
	content := strings.TrimSpace(r.content)
	if content == "" {
		return "", errors.New("No text content found in PI response")
	}
	return content, nil
}

// Steer sends text into the session's running PI turn through its host,
// records it in the run log, and emits chat:steered. Rust:
// steer_text_into_pi_turn.
func (piBackend) Steer(_ context.Context, rt *core.Runtime, req backend.SteerRequest) error {
	if !hostSupported {
		return errors.New("Pi steering is only available for detached Unix RPC hosts")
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
		run := &metadata.Runs[i]
		if run.Status == model.RunRunning && run.Backend != nil && *run.Backend == model.BackendPi {
			runID = run.RunID
			break
		}
	}
	if runID == "" {
		return fmt.Errorf("No running Pi run for session: %s", req.SessionID)
	}
	text := req.Text
	line := rpcCommand("steer", &text, "steer-"+runID)
	if err := backend.SendHostLine(socketPath(rt.DataDir, req.SessionID, runID), line, hostLabel); err != nil {
		return err
	}

	if writer, err := store.ResumeRunLogWriter(rt, req.SessionID, runID); err != nil {
		log.Printf("Failed to open run log for Pi steered message: %v", err)
	} else {
		steered := strings.TrimSuffix(marshalLine(struct {
			Text string `json:"text"`
			Type string `json:"type"`
		}{text, "steered_user_message"}), "\n")
		if err := writer.WriteLine(steered); err != nil {
			log.Printf("Failed to persist Pi steered message for session %s: %v", req.SessionID, err)
		}
		_ = writer.Close()
	}

	backend.NewEvents(rt, req.SessionID, req.WorktreeID).Steered(text)
	return nil
}

// Resume re-attaches to a host-backed PI run that outlived Jean: it marks the
// run running and tails its run log in the background. Rust: the Pi branch
// of resume_session.
func (piBackend) Resume(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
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
		log.Printf("Resume Pi session %s was cancelled before tailing started", req.SessionID)
		return backend.ResumeRefused, nil
	}
	go tailResumed(rt, req, pid)
	return backend.ResumeStarted, nil
}

func tailResumed(rt *core.Runtime, req backend.ResumeRequest, pid int) {
	defer req.Done()
	runID := req.Run.RunID
	events := backend.NewEvents(rt, req.SessionID, req.WorktreeID)

	r, err := tailOutput(events, req.OutputFile, pid)
	if err != nil {
		log.Printf("Resume Pi tail failed for run: %s, error: %v", runID, err)
		if writer, werr := store.ResumeRunLogWriter(rt, req.SessionID, runID); werr == nil {
			if err := writer.Crash(); err != nil {
				log.Printf("Failed to mark Pi run as crashed: %v", err)
			}
			_ = writer.Close()
		}
		registry.UnregisterProcessIfOwned(req.SessionID, pid)
		events.Done(false)
		return
	}

	if writer, err := store.ResumeRunLogWriter(rt, req.SessionID, runID); err == nil {
		if err := writer.Complete(core.NewUUID(), nil, r.usage); err != nil {
			log.Printf("Failed to mark resumed Pi run completed: %v", err)
		}
		_ = writer.Close()
	}
	registry.UnregisterProcessIfOwned(req.SessionID, pid)
	if r.cancelled {
		events.Done(false)
	}

	if r.sessionID != "" {
		sessionID, usage := r.sessionID, r.usage
		err := store.WithExistingMetadataMut(rt, req.SessionID, func(m *model.SessionMetadata) {
			m.PiSessionID = &sessionID
			// Pi runs have no per-run resume id; the session-level
			// pi_session_id is the one Jean resumes with.
			if run := m.FindRun(runID); run != nil {
				run.Usage = usage
			}
		})
		if err != nil {
			log.Printf("Failed to persist recovered Pi session id: %v", err)
		}
	}
}
