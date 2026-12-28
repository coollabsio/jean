package muse

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/model"
	cli "github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/platform"
)

// The detached Muse MSP host (Unix). Jean relaunches itself with
// HostArg; the host owns `muse serve`'s stdio, appends every server line and
// its own markers to the run JSONL, and takes prompt and cancel commands on a
// Unix socket. Muse keeps running while Jean is closed; Jean tails the run
// JSONL and reattaches after a restart.

// HostArg is the Jean self-relaunch flag of the detached Muse MSP host.
const HostArg = "--jean-muse-msp-host"

// The system prompt and MCP config reach the host through the environment,
// not argv, so they stay out of `ps`.
const (
	developerPromptEnv = "JEAN_MUSE_DEVELOPER_PROMPT"
	mcpServersEnv      = "JEAN_MUSE_MCP_SERVERS"
)

const (
	hostLabel          = "Muse MSP host"
	cancelGrace        = 10 * time.Second
	hostPromptTimeout  = 120 * time.Second
	hostSocketTimeout  = 60 * time.Second
	hostCommandTimeout = 10 * time.Second
	// cancelRequestID is the JSON-RPC id of turn/cancel, far from the ids
	// the client counts up from 1.
	cancelRequestID = math.MaxInt64 / 2
)

// socketPath is <appDataDir>/m/s<8 session chars>-r<8 run chars>.sock, short
// enough for the macOS sun_path limit. The chars are the first eight ASCII
// letters and digits of each id, "x" when there are none.
func socketPath(appDataDir, sessionID, runID string) string {
	return filepath.Join(appDataDir, "m", "s"+shortID(sessionID)+"-r"+shortID(runID)+".sock")
}

func shortID(value string) string {
	b := make([]byte, 0, 8)
	for i := 0; i < len(value) && len(b) < 8; i++ {
		if c := value[i]; c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			b = append(b, c)
		}
	}
	if len(b) == 0 {
		return "x"
	}
	return string(b)
}

// hostCommandLine is one socket command: {"type":"prompt","message":...} or
// {"type":"cancel"}, newline-terminated.
func hostCommandLine(commandType string, message *string) string {
	value := map[string]any{"type": commandType}
	if message != nil {
		value["message"] = *message
	}
	data, _ := model.MarshalCompact(value)
	return string(data) + "\n"
}

// hostConfig is everything the host needs: argv and environment in
// production, built directly by tests.
type hostConfig struct {
	socketPath      string
	outputFile      string
	cwd             string
	museCLI         string
	existingSession string
	jeanSessionID   string
	worktreeID      string
	model           string
	executionMode   string
	effort          string
	developerPrompt string
	mcpServers      map[string]any
	provider        string
	extraArgs       []string
}

// parseHostArgs reads the host's argv (the host flag itself included; flags
// without a value are skipped, so values are consumed only by the flag that
// owns them) and its environment.
func parseHostArgs(args []string) (hostConfig, error) {
	var config hostConfig
	for i := 0; i < len(args); i++ {
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch args[i] {
		case "--socket":
			config.socketPath = next()
		case "--output":
			config.outputFile = next()
		case "--cwd":
			config.cwd = next()
		case "--muse-cli":
			config.museCLI = next()
		case "--existing-session":
			config.existingSession = next()
		case "--jean-session":
			config.jeanSessionID = next()
		case "--worktree":
			config.worktreeID = next()
		case "--model":
			config.model = next()
		case "--execution-mode":
			config.executionMode = next()
		case "--effort":
			config.effort = next()
		case "--muse-arg":
			if i+1 < len(args) {
				config.extraArgs = append(config.extraArgs, next())
			}
		}
	}
	for _, required := range []struct{ name, value string }{
		{"--socket", config.socketPath},
		{"--output", config.outputFile},
		{"--cwd", config.cwd},
		{"--muse-cli", config.museCLI},
	} {
		if required.value == "" {
			return hostConfig{}, fmt.Errorf("%s is required", required.name)
		}
	}
	config.developerPrompt = os.Getenv(developerPromptEnv)
	if raw := os.Getenv(mcpServersEnv); raw != "" {
		if servers, ok := decodeLine(raw); ok {
			config.mcpServers, _ = servers.(map[string]any)
		}
	}
	config.provider = cli.ProviderOverride()
	return config, nil
}

// runHostFromArgs is the host mode entry point.
func runHostFromArgs(args []string) error {
	if runtime.GOOS == "windows" {
		return errors.New("Muse MSP host is only supported on Unix-like systems")
	}
	config, err := parseHostArgs(args)
	if err != nil {
		return err
	}
	return runHost(config)
}

// hostLog appends JSON lines to the run JSONL (compact, sorted keys).
type hostLog struct {
	mu   sync.Mutex
	file *os.File
}

func (l *hostLog) write(v any) error {
	value, err := model.NewValue(v)
	if err != nil {
		return fmt.Errorf("Failed to write Muse MSP output: %v", err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.file.Write(append(value, '\n')); err != nil {
		return fmt.Errorf("Failed to write Muse MSP output: %v", err)
	}
	return nil
}

type hostCommand struct {
	cancel  bool
	message string
}

// runHost is the host body.
func runHost(config hostConfig) error {
	if err := os.MkdirAll(filepath.Dir(config.socketPath), 0o755); err != nil {
		return fmt.Errorf("Failed to create Muse MSP socket directory: %v", err)
	}
	file, err := os.OpenFile(config.outputFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("Failed to open Muse MSP output: %v", err)
	}
	defer file.Close()
	output := &hostLog{file: file}

	mode := cli.ModeFor(config.executionMode)
	var env []string
	if config.jeanSessionID != "" {
		// The host inherits the Jean MCP identity (mcpauth.SessionEnv).
		env = append(env, agentbrowser.SessionEnv+"="+agentbrowser.SessionName(config.jeanSessionID))
	}
	if config.worktreeID != "" {
		env = append(env, "JEAN_WORKTREE_ID="+config.worktreeID)
	}
	cmd, client, err := spawnServe(config.museCLI, serveOptions{
		cwd:             config.cwd,
		mode:            mode,
		model:           config.model,
		developerPrompt: config.developerPrompt,
		provider:        config.provider,
		extraArgs:       config.extraArgs,
	}, env)
	if err != nil {
		return err
	}
	childPID := cmd.Process.Pid
	sink := func(v any) error { return output.write(v) }

	sessionID, err := func() (string, error) {
		if _, err := initialize(client, sink); err != nil {
			return "", err
		}
		return openSession(client, config.cwd, mode, config.existingSession, config.mcpServers, sink)
	}()
	if err != nil {
		_ = output.write(map[string]any{"type": markerError, "error": err.Error()})
		platform.KillAndReap(cmd)
		return err
	}
	if err := output.write(map[string]any{"type": markerSession, "session_id": sessionID}); err != nil {
		platform.KillAndReap(cmd)
		return err
	}

	_ = os.Remove(config.socketPath)
	listener, err := net.Listen("unix", config.socketPath)
	if err != nil {
		platform.KillAndReap(cmd)
		return fmt.Errorf("Failed to bind Muse MSP host socket: %v", err)
	}
	var done, cancelled atomic.Bool
	commands := make(chan hostCommand, 16)
	go serveHostSocket(listener, func(command hostCommand) {
		if command.cancel {
			cancelled.Store(true)
		}
		select {
		case commands <- command:
		default:
		}
		if !command.cancel {
			return
		}
		// Ask politely, then kill the server once the grace period lapses.
		_ = client.stdin.writeRequest(cancelRequestID, "turn/cancel", map[string]any{"commandId": commandID(), "sessionId": sessionID})
		go func() {
			time.Sleep(cancelGrace)
			if !done.Load() {
				_ = platform.KillProcessTree(childPID)
				_ = platform.KillProcess(childPID)
			}
		}()
	})

	var completed any
	var turnEnded bool
	var turnErr error
	select {
	case command := <-commands:
		if !command.cancel {
			if _, turnErr = startTurn(client, sessionID, command.message, config.effort, sink); turnErr == nil {
				completed, turnEnded, turnErr = client.readUntil(isTurnCompleted, sink)
			}
		}
	case <-time.After(hostPromptTimeout):
		turnErr = errors.New("Timed out waiting for Muse MSP prompt")
	}
	done.Store(true)

	writeErr := output.write(resultMarker(sessionID, completed, turnEnded, turnErr, cancelled.Load()))

	_ = listener.Close()
	platform.KillAndReap(cmd)
	_ = os.Remove(config.socketPath)
	return writeErr
}

// resultMarker is the host's last run-log line: a result marker, or an error
// marker when the turn failed.
func resultMarker(sessionID string, completed any, turnEnded bool, turnErr error, cancelled bool) map[string]any {
	errorMarker := func(message string) map[string]any {
		return map[string]any{"type": markerError, "session_id": sessionID, "error": message}
	}
	switch {
	case turnErr != nil:
		return errorMarker(turnErr.Error())
	case !turnEnded && !cancelled:
		return errorMarker("Muse exited before the turn completed")
	}
	var usage any
	outcome, hasOutcome := parseTurnOutcome(completed)
	if raw, ok := pointer(completed, "params", "usage"); ok && isObject(raw) {
		usage = raw
	}
	if hasOutcome && outcome.kind == turnFailed {
		return errorMarker(outcome.message)
	}
	return map[string]any{
		"type":       markerResult,
		"session_id": sessionID,
		"usage":      usage,
		"cancelled":  cancelled || hasOutcome && outcome.kind == turnCancelled,
	}
}

// serveHostSocket reads one JSON command per connection until the listener
// closes.
func serveHostSocket(listener net.Listener, handle func(hostCommand)) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(hostCommandTimeout))
		data, err := io.ReadAll(conn)
		conn.Close()
		if err != nil {
			continue
		}
		v, ok := decodeLine(string(data))
		if !ok {
			continue
		}
		switch commandType, _ := getStr(v, "type"); commandType {
		case "prompt":
			if message, ok := getStr(v, "message"); ok {
				handle(hostCommand{message: message})
			}
		case "cancel":
			handle(hostCommand{cancel: true})
		}
	}
}
