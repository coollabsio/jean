package grok

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// HostArg is the Jean self-relaunch flag of the detached Grok ACP host.
const HostArg = "--jean-grok-acp-host"

const hostLabel = "Grok ACP host"

// detachedHosts is Rust's cfg(unix): turns run through the detached host
// everywhere but Windows, which keeps an in-process ACP connection.
var detachedHosts = runtime.GOOS != "windows"

var (
	// socketTimeout is how long Jean waits for a new host's socket.
	socketTimeout = 60 * time.Second
	// hostIdleTimeout is how long a warm host waits for its next prompt
	// (Rust GROK_ACP_HOST_IDLE_TIMEOUT, the Codex warm-pool window).
	hostIdleTimeout = 600 * time.Second
	// retireWait is how long a replaced host gets to exit after shutdown.
	retireWait = 1500 * time.Millisecond
)

// socketPath is <appData>/grok-acp/s<8 session chars>.sock: one host per
// Jean session, so follow-up turns find the warm host. Rust:
// grok_acp_socket_path (its run id argument does not change the path).
func socketPath(appDataDir, sessionID string) string {
	short := make([]byte, 0, 8)
	for i := 0; i < len(sessionID) && len(short) < 8; i++ {
		if c := sessionID[i]; c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			short = append(short, c)
		}
	}
	if len(short) == 0 {
		short = append(short, 'x')
	}
	return filepath.Join(appDataDir, "grok-acp", "s"+string(short)+".sock")
}

func sendHostCommand(socket, line string) error { return backend.SendHostLine(socket, line, hostLabel) }

// serializeHostCommand is serialize_grok_host_command(_with_output): one
// socket line with sorted keys; nil fields are omitted.
func serializeHostCommand(commandType string, message, id, output *string) string {
	value := map[string]any{"type": commandType}
	for key, field := range map[string]*string{"message": message, "id": id, "output": output} {
		if field != nil {
			value[key] = *field
		}
	}
	return jsonText(value) + "\n"
}

// hostRecord is the warm host's identity, kept next to its socket. Rust:
// GrokAcpHostRecord.
type hostRecord struct {
	PID         uint32 `json:"pid"`
	Fingerprint string `json:"fingerprint"`
	SessionID   string `json:"session_id"`
	KeepWarm    bool   `json:"keep_warm"`
}

// hostStatePath is the socket path with a .json extension.
func hostStatePath(socket string) string {
	return strings.TrimSuffix(socket, filepath.Ext(socket)) + ".json"
}

func readHostRecord(socket string) (hostRecord, bool) {
	data, err := os.ReadFile(hostStatePath(socket))
	if err != nil {
		return hostRecord{}, false
	}
	var record hostRecord
	if json.Unmarshal(data, &record) != nil {
		return hostRecord{}, false
	}
	return record, true
}

func writeHostRecord(socket string, record hostRecord) error {
	path := hostStatePath(socket)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("Failed to create Grok ACP host state dir: %v", err)
	}
	body, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("Failed to serialize Grok ACP host record: %v", err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return fmt.Errorf("Failed to write Grok ACP host record: %v", err)
	}
	return nil
}

func removeHostRecord(socket string) { _ = os.Remove(hostStatePath(socket)) }

// retireHost asks a host to shut down, kills it if it lingers, and removes
// its socket and record. Rust: retire_grok_acp_host.
func retireHost(socket string) {
	if record, ok := readHostRecord(socket); ok {
		pid := int(record.PID)
		if platform.IsProcessAlive(pid) {
			_ = sendHostCommand(socket, serializeHostCommand("shutdown", nil, nil, nil))
			started := time.Now()
			for platform.IsProcessAlive(pid) && time.Since(started) < retireWait {
				time.Sleep(50 * time.Millisecond)
			}
			if platform.IsProcessAlive(pid) {
				_ = platform.KillProcessTree(pid)
				_ = platform.KillProcess(pid)
			}
		}
	}
	_ = os.Remove(socket)
	removeHostRecord(socket)
}

// hostFingerprint is what a warm host was spawned with: cwd, Grok args,
// mode, and MCP servers (by name). Rust: grok_host_fingerprint.
func hostFingerprint(workingDir string, args []string, mode string, mcpServers []any) string {
	servers := append([]any(nil), mcpServers...)
	sort.SliceStable(servers, func(i, j int) bool {
		left, _ := getString(servers[i], "name")
		right, _ := getString(servers[j], "name")
		return left < right
	})
	if servers == nil {
		servers = []any{}
	}
	return workingDir + "\n" + strings.Join(args, "\x1f") + "\n" + mode + "\n" + jsonText(servers)
}

// shouldReuseHost: a warm, live host with the same fingerprint takes the
// next prompt only when it holds the requested Grok session (none for a new
// conversation). Rust: should_reuse_grok_acp_host.
func shouldReuseHost(recordFingerprint, recordSessionID string, recordKeepWarm bool, fingerprint, requestedSessionID string, keepWarm, pidAlive, socketExists bool) bool {
	if !keepWarm || !recordKeepWarm || !pidAlive || !socketExists || recordFingerprint != fingerprint {
		return false
	}
	if requested := strings.TrimSpace(requestedSessionID); requested != "" {
		return recordSessionID == requested
	}
	return recordSessionID == ""
}

// waitForSocket waits for the host to bind its socket. Rust:
// wait_for_grok_acp_socket.
func waitForSocket(socket string, pid int) error {
	started := time.Now()
	for {
		if platform.Exists(socket) {
			return nil
		}
		if !platform.IsProcessAlive(pid) {
			return fmt.Errorf("Grok ACP host exited before socket appeared at %s", socket)
		}
		if time.Since(started) > socketTimeout {
			return fmt.Errorf("Timed out waiting for Grok ACP host socket at %s", socket)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// hostOptions is what a turn hands the host.
type hostOptions struct {
	sessionID, runID, outputFile, workingDir, cliPath string
	args                                              []string
	existingSession, mode                             string
	mcpServers                                        []any
}

// prepareHost reuses the session's warm host or spawns one and waits for
// its socket. The caller sends the prompt after registering the process,
// so a queued cancel still stops the turn first. Rust: prepare_grok_acp_host.
func prepareHost(rt *core.Runtime, o hostOptions) (int, string, error) {
	socket := socketPath(rt.DataDir, o.sessionID)
	fingerprint := hostFingerprint(o.workingDir, o.args, o.mode, o.mcpServers)
	keepWarm := true
	if prefs, err := preferences.Read(rt); err == nil {
		keepWarm = prefs.KeepAIServersWarm
	}
	if record, ok := readHostRecord(socket); ok {
		pid := int(record.PID)
		if shouldReuseHost(record.Fingerprint, record.SessionID, record.KeepWarm, fingerprint, o.existingSession, keepWarm, platform.IsProcessAlive(pid), platform.Exists(socket)) {
			log.Printf("[Grok ACP host] reusing warm host pid=%d session=%s", pid, o.sessionID)
			return pid, socket, nil
		}
		log.Printf("[Grok ACP host] replacing host pid=%d session=%s (fingerprint, session, or warm flag changed)", pid, o.sessionID)
		retireHost(socket)
	} else if platform.Exists(socket) {
		_ = os.Remove(socket)
	}
	return spawnHost(rt, o, socket, keepWarm, fingerprint)
}

// spawnHost starts `jean --jean-grok-acp-host`. Rust: spawn_grok_acp_host.
func spawnHost(rt *core.Runtime, o hostOptions, socket string, keepWarm bool, fingerprint string) (int, string, error) {
	appData := rt.DataDir
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create Grok ACP socket dir: %v", err)
	}
	_ = os.Remove(socket)
	logDir := filepath.Join(appData, "grok-acp-hosts")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create Grok ACP host log dir: %v", err)
	}
	logFile := filepath.Join(logDir, o.sessionID+"-"+o.runID+".log")
	mcpFile := filepath.Join(logDir, o.sessionID+"-"+o.runID+".mcp.json")
	servers := o.mcpServers
	if servers == nil {
		servers = []any{}
	}
	// MCP server entries can carry tokens in env: owner-only, and the host
	// deletes the file once its session is open.
	if err := os.WriteFile(mcpFile, []byte(jsonText(servers)), 0o600); err != nil {
		return 0, "", fmt.Errorf("Failed to write Grok MCP servers file: %v", err)
	}
	executable, err := proc.HostExecutable()
	if err != nil {
		return 0, "", err
	}
	args := []string{
		HostArg,
		"--socket", socket,
		"--output", o.outputFile,
		"--cwd", o.workingDir,
		"--grok-cli", o.cliPath,
		"--mcp-servers-file", mcpFile,
	}
	if o.existingSession != "" {
		args = append(args, "--existing-session", o.existingSession)
	}
	if o.mode != "" {
		args = append(args, "--execution-mode", o.mode)
	}
	if keepWarm {
		args = append(args, "--keep-warm")
	}
	if fingerprint != "" {
		args = append(args, "--fingerprint", fingerprint)
	}
	for _, arg := range o.args {
		args = append(args, "--grok-arg", arg)
	}
	pid, err := proc.SpawnDetachedProcess(executable, args, logFile, appData, nil)
	if err != nil {
		return 0, "", err
	}
	if err := waitForSocket(socket, pid); err != nil {
		return 0, "", err
	}
	return pid, socket, nil
}

// hostOutput is the run log the host appends to; a follow-up prompt can
// point it at the next run's file. Safe for concurrent use.
type hostOutput struct {
	mu   sync.Mutex
	file *os.File
}

func openHostOutput(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create Grok output directory: %v", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("Failed to open Grok output file: %v", err)
	}
	return file, nil
}

func (o *hostOutput) writeLine(line []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, err := o.file.Write(append(append([]byte{}, line...), '\n')); err != nil {
		return fmt.Errorf("Failed to write Grok output: %v", err)
	}
	return nil
}

func (o *hostOutput) writeValue(value any) error { return o.writeLine([]byte(jsonText(value))) }

// replace is replace_grok_host_output.
func (o *hostOutput) replace(path string) error {
	file, err := openHostOutput(path)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.file.Close()
	o.file = file
	return nil
}

func (o *hostOutput) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.file.Close()
}

// hostLineShouldPersist keeps markers and session/update notifications in
// the run log and drops JSON-RPC chatter (its numeric ids can pass for
// session ids). Rust: grok_host_line_should_persist.
func hostLineShouldPersist(line string) bool {
	value, ok := decodeJSON(line)
	if !ok {
		return false
	}
	switch lineType, _ := getString(value, "type"); lineType {
	case "session", "result", "error":
		return true
	}
	method, _ := getString(value, "method")
	return method == "session/update"
}

func sessionMarker(sessionID string) map[string]any {
	return map[string]any{"type": "session", "session_id": sessionID}
}

func steerHostID() string { return fmt.Sprintf("jean-steer-host-%d", time.Now().UnixNano()) }

// hostArgs are the flags of run_grok_acp_host_from_args.
type hostArgs struct {
	socket, output, cwd, grokCLI, existingSession, mode, mcpServersFile, fingerprint string
	keepWarm                                                                         bool
	grokArgs                                                                         []string
}

func parseHostArgs(argv []string) (hostArgs, error) {
	var a hostArgs
	for i := 0; i < len(argv); i++ {
		next := func() string {
			if i+1 < len(argv) {
				i++
				return argv[i]
			}
			return ""
		}
		switch argv[i] {
		case "--socket":
			a.socket = next()
		case "--output":
			a.output = next()
		case "--cwd":
			a.cwd = next()
		case "--grok-cli":
			a.grokCLI = next()
		case "--existing-session":
			a.existingSession = next()
		case "--execution-mode":
			a.mode = next()
		case "--mcp-servers-file":
			a.mcpServersFile = next()
		case "--keep-warm":
			a.keepWarm = true
		case "--fingerprint":
			a.fingerprint = next()
		case "--grok-arg":
			if i+1 < len(argv) {
				a.grokArgs = append(a.grokArgs, next())
			}
		}
	}
	for _, required := range []struct{ flag, value string }{
		{"--socket", a.socket}, {"--output", a.output}, {"--cwd", a.cwd}, {"--grok-cli", a.grokCLI},
	} {
		if required.value == "" {
			return a, fmt.Errorf("%s is required", required.flag)
		}
	}
	return a, nil
}

// hostControl is what the socket listener hands the prompt loop.
type hostControl struct {
	mu        sync.Mutex
	prompt    *string
	output    *string
	interject []string
	wake      chan struct{} // a prompt or shutdown arrived
	abortWake chan struct{} // an abort arrived
	abort     atomic.Bool
	shutdown  atomic.Bool
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// takePrompt returns the pending prompt and its output path.
func (c *hostControl) takePrompt() (message string, output *string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prompt == nil {
		return "", nil, false
	}
	message, output = *c.prompt, c.output
	c.prompt, c.output = nil, nil
	return message, output, true
}

func (c *hostControl) takeInterjections() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	queued := c.interject
	c.interject = nil
	return queued
}

// serveClient handles one socket connection. Rust: handle_client.
func (c *hostControl) serveClient(conn net.Conn, writer *acpWriter, acpSessionID string) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for scanner.Scan() {
		value, ok := decodeJSON(strings.TrimSpace(scanner.Text()))
		if !ok {
			continue
		}
		switch lineType, _ := getString(value, "type"); lineType {
		case "permission_reply":
			id, idOK := getString(value, "request_id")
			option, optionOK := getString(value, "option_id")
			if idOK && optionOK {
				if err := acp.Reply(id, option); err != nil {
					fmt.Fprintf(os.Stderr, "[grok-acp-host] approval reply failed: %v\n", err)
				}
			}
		case "prompt":
			c.mu.Lock()
			if output, ok := getString(value, "output"); ok {
				c.output = &output
			}
			if message, ok := getString(value, "message"); ok {
				c.prompt = &message
			}
			c.mu.Unlock()
			signal(c.wake)
		case "shutdown":
			c.shutdown.Store(true)
			signal(c.wake)
		case "interject", "steer":
			message, ok := getString(value, "message")
			if message = strings.TrimSpace(message); !ok || message == "" {
				continue
			}
			// Best effort now; queued for the next prompt when the write fails.
			if _, err := writer.request(interjectMethod, interjectParams(acpSessionID, message, steerHostID())); err != nil {
				c.mu.Lock()
				c.interject = append(c.interject, message)
				c.mu.Unlock()
			}
		case "abort":
			c.abort.Store(true)
			signal(c.abortWake)
		}
	}
}

// runHost is the detached host entry point: it owns the Grok ACP child,
// writes its stream to the run JSONL for Jean to tail, and takes prompt,
// interject, abort, and permission lines on a Unix socket, so a turn
// survives Jean quitting. With keep-warm it stays up for follow-up prompts
// until idle. Rust: run_grok_acp_host_from_args.
func runHost(argv []string) error {
	if !detachedHosts {
		return errors.New("Grok ACP host is only supported on Unix-like systems")
	}
	a, err := parseHostArgs(argv)
	if err != nil {
		return err
	}
	var mcpServers []any
	if a.mcpServersFile != "" {
		if data, err := os.ReadFile(a.mcpServersFile); err == nil {
			if value, ok := decodeJSON(string(data)); ok {
				mcpServers, _ = value.([]any)
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(a.socket), 0o755); err != nil {
		return fmt.Errorf("Failed to create Grok ACP socket directory: %v", err)
	}
	file, err := openHostOutput(a.output)
	if err != nil {
		return err
	}
	output := &hostOutput{file: file}
	defer output.close()

	child := platform.SilentCommand(a.grokCLI, a.grokArgs...)
	child.Dir = a.cwd
	stdin, stdout, childDone, err := startACPChild(child, func(line string) {
		fmt.Fprintf(os.Stderr, "[grok-acp] %s\n", line)
	})
	if err != nil {
		return fmt.Errorf("Failed to spawn Grok ACP child: %v", err)
	}
	killChild := func() {
		if child.Process != nil {
			_ = child.Process.Kill()
		}
		<-childDone
	}
	writer := newACPWriter(stdin)
	control := &hostControl{wake: make(chan struct{}, 1), abortWake: make(chan struct{}, 1)}
	client := newClientState(a.mode, &acp.Scope{Backend: model.BackendGrok, Emit: output.writeLine, Cancelled: control.abort.Load})
	reader := bufio.NewReader(stdout)

	// Initialize, authenticate, and open the session before the socket
	// exists, so Jean's wait fails fast when Grok cannot start.
	acpSessionID, err := openSession(reader, writer, client, a.cwd, a.existingSession, mcpServers, true)
	if err != nil {
		killChild()
		return err
	}
	// The session id goes first so crash recovery can resume the conversation.
	if err := output.writeValue(sessionMarker(acpSessionID)); err != nil {
		killChild()
		return err
	}
	if a.mcpServersFile != "" {
		_ = os.Remove(a.mcpServersFile)
	}
	if err := writeHostRecord(a.socket, hostRecord{PID: uint32(os.Getpid()), Fingerprint: a.fingerprint, SessionID: acpSessionID, KeepWarm: a.keepWarm}); err != nil {
		fmt.Fprintf(os.Stderr, "[grok-acp-host] failed to write host record: %v\n", err)
	}
	_ = os.Remove(a.socket)
	listener, err := net.Listen("unix", a.socket)
	if err != nil {
		killChild()
		return fmt.Errorf("Failed to bind Grok ACP host socket: %v", err)
	}
	listenerSession := acpSessionID
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go control.serveClient(conn, writer, listenerSession)
		}
	}()
	shutdown := func() {
		listener.Close()
		client.releaseTerminals()
		killChild()
		_ = os.Remove(a.socket)
		removeHostRecord(a.socket)
	}

	// One reader feeds the prompt loop so an abort is seen without waiting
	// for Grok's next line.
	lines := make(chan string, 64)
	var readErr error
	go func() {
		defer close(lines)
		for {
			line, err := reader.ReadString('\n')
			if line != "" {
				lines <- line
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr = err
				}
				return
			}
		}
	}()

	currentOutput := a.output
	awaitingFirstPrompt := true
	for {
		message, nextOutput, ok := waitForPrompt(control, childDone)
		if !ok {
			childDied := isDone(childDone)
			shutdown()
			if awaitingFirstPrompt && childDied {
				return errors.New("Grok ACP exited before receiving prompt")
			}
			return nil
		}
		awaitingFirstPrompt = false
		control.abort.Store(false)
		if nextOutput != nil && *nextOutput != currentOutput {
			if err := output.replace(*nextOutput); err != nil {
				shutdown()
				return err
			}
			currentOutput = *nextOutput
			if err := output.writeValue(sessionMarker(acpSessionID)); err != nil {
				shutdown()
				return err
			}
		}
		for _, queued := range control.takeInterjections() {
			_, _ = writer.request(interjectMethod, interjectParams(acpSessionID, queued, steerHostID()))
		}
		next, err := runHostPrompt(control, writer, client, output, lines, &readErr, acpSessionID, message)
		acpSessionID = next
		if err != nil {
			shutdown()
			return err
		}
		client.releaseTerminals()
		if record, ok := readHostRecord(a.socket); ok && record.SessionID != acpSessionID {
			record.SessionID = acpSessionID
			_ = writeHostRecord(a.socket, record)
		}
		if !a.keepWarm || isDone(childDone) {
			break
		}
	}
	shutdown()
	return nil
}

// waitForPrompt blocks until a prompt arrives; ok is false on shutdown,
// child exit, or the idle timeout. A stale abort is dropped.
func waitForPrompt(control *hostControl, childDone <-chan struct{}) (string, *string, bool) {
	idle := time.NewTimer(hostIdleTimeout)
	defer idle.Stop()
	for {
		if control.shutdown.Load() {
			return "", nil, false
		}
		if message, output, ok := control.takePrompt(); ok {
			return message, output, true
		}
		control.abort.Store(false)
		select {
		case <-control.wake:
		case <-control.abortWake:
		case <-childDone:
			if message, output, ok := control.takePrompt(); ok {
				return message, output, true
			}
			return "", nil, false
		case <-idle.C:
			fmt.Fprintln(os.Stderr, "[grok-acp-host] idle timeout, shutting down")
			return "", nil, false
		}
	}
}

// runHostPrompt sends one prompt and persists its stream until Grok answers
// it, writing exactly one terminal marker (result, error, or the cancel
// marker). It returns the possibly updated ACP session id.
func runHostPrompt(control *hostControl, writer *acpWriter, client *clientState, output *hostOutput, lines <-chan string, readErr *error, acpSessionID, message string) (string, error) {
	prompt, err := buildACPPrompt(message)
	if err != nil {
		return acpSessionID, err
	}
	promptID, err := writer.request("session/prompt", map[string]any{"sessionId": acpSessionID, "prompt": prompt})
	if err != nil {
		return acpSessionID, err
	}
	cancelling := false
	for {
		if control.abort.Load() && !cancelling {
			cancelling = true
			_ = writer.notify("session/cancel", map[string]any{"sessionId": acpSessionID})
			if err := output.writeValue(grokHostCancelledMarker(acpSessionID)); err != nil {
				return acpSessionID, err
			}
		}
		var line string
		var open bool
		select {
		case line, open = <-lines:
		case <-control.abortWake:
			continue
		}
		if !open {
			if *readErr != nil {
				return acpSessionID, fmt.Errorf("Failed to read Grok ACP prompt stream: %v", *readErr)
			}
			return acpSessionID, nil
		}
		trimmed := strings.TrimSpace(line)
		value, ok := decodeJSON(trimmed)
		if !ok {
			continue
		}
		if sessionID, ok := extractACPSessionID(value); ok {
			acpSessionID = sessionID
		}
		_, hasMethod := lookup(value, "method")
		_, hasID := lookup(value, "id")
		if hasMethod && hasID {
			// Answer client requests (fs, terminal, permission) without
			// persisting them; a failed one gets a JSON-RPC error.
			answerClientRequest(writer, client, value, "during prompt")
			continue
		}
		// Lines after an abort are kept: Grok may still send the reply that
		// was on screen, and dropping it would lose it on reload.
		if hostLineShouldPersist(trimmed) {
			if err := output.writeLine([]byte(trimmed)); err != nil {
				return acpSessionID, err
			}
		}
		id, isID := asI64(get(value, "id"))
		if !isID {
			continue
		}
		if id != promptID {
			if errValue, failed := lookup(value, "error"); failed {
				fmt.Fprintf(os.Stderr, "[grok-acp-host] non-prompt JSON-RPC error id=%d: %s\n", id, jsonText(errValue))
			}
			continue
		}
		if !cancelling {
			errValue, failed := lookup(value, "error")
			if err := output.writeValue(grokHostTerminalMarker(acpSessionID, errValue, failed)); err != nil {
				return acpSessionID, err
			}
		}
		return acpSessionID, nil
	}
}

func isDone(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// startACPChild starts cmd with piped stdio. stdout and stderr are plain
// pipes, so the returned channel closes when the process exits (try_wait)
// while its output is still being read. Each stderr line goes to onStderr.
func startACPChild(cmd *exec.Cmd, onStderr func(line string)) (io.WriteCloser, *os.File, <-chan struct{}, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		stdoutR.Close()
		stdoutW.Close()
		return nil, nil, nil, err
	}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	err = cmd.Start()
	stdoutW.Close()
	stderrW.Close()
	if err != nil {
		stdoutR.Close()
		stderrR.Close()
		return nil, nil, nil, err
	}
	go func() {
		defer stderrR.Close()
		scanner := bufio.NewScanner(stderrR)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			onStderr(scanner.Text())
		}
	}()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return stdin, stdoutR, done, nil
}
