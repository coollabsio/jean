package kimi

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// HostArg is the Jean self-relaunch flag of the detached Kimi ACP host.
const HostArg = "--jean-kimi-acp-host"

// detachedHosts is Rust's cfg(unix): turns run through the detached host
// everywhere but Windows, which uses the attached fallback.
var detachedHosts = runtime.GOOS != "windows"

const hostLabel = "Kimi ACP host"

// socketTimeout is how long Jean waits for a new host's socket (Rust: 60 s).
var socketTimeout = 60 * time.Second

// promptTimeout is how long the host waits for its prompt (Rust: 120 s).
var promptTimeout = 120 * time.Second

// socketPath is <appData>/k/s<8 session chars>-r<8 run chars>.sock, short
// enough for the macOS socket path limit. Rust: kimi_acp_socket_path.
func socketPath(appDataDir, sessionID, runID string) string {
	return filepath.Join(appDataDir, "k", "s"+shortID(sessionID)+"-r"+shortID(runID)+".sock")
}

func shortID(value string) string {
	var b strings.Builder
	for _, c := range value {
		if b.Len() == 8 {
			break
		}
		if c < 0x80 && (c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "x"
	}
	return b.String()
}

// sendHostCommand writes one line to the host. Rust: send_kimi_acp_host_command.
func sendHostCommand(path, line string) error {
	return backend.SendHostLine(path, line, hostLabel)
}

func waitForSocket(path string, pid int) error {
	started := time.Now()
	for {
		if conn, err := net.Dial("unix", path); err == nil {
			conn.Close()
			return nil
		}
		if !platform.IsProcessAlive(pid) {
			return fmt.Errorf("Kimi ACP host exited before socket appeared at %s", path)
		}
		if time.Since(started) > socketTimeout {
			return fmt.Errorf("Timed out waiting for Kimi ACP host socket at %s", path)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// hostOptions are the arguments of one detached host.
type hostOptions struct {
	sessionID, worktreeID, workingDir, outputFile, cliPath string
	existingSession, model, executionMode, effort          string
}

// spawnHost starts the detached host for one turn and waits for its socket.
// Rust: spawn_kimi_acp_host.
func spawnHost(rt *core.Runtime, o hostOptions) (int, string, error) {
	appData := rt.DataDir
	runID := backend.RunIDFromOutputFile(o.outputFile)
	socket := socketPath(appData, o.sessionID, runID)
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create Kimi ACP socket directory: %v", err)
	}
	_ = os.Remove(socket)
	logDir := filepath.Join(appData, "kimi-acp-hosts")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create Kimi ACP host log directory: %v", err)
	}
	logFile := filepath.Join(logDir, o.sessionID+"-"+runID+".log")
	executable, err := proc.HostExecutable()
	if err != nil {
		return 0, "", err
	}
	args := []string{
		HostArg,
		"--socket", socket,
		"--output", o.outputFile,
		"--cwd", o.workingDir,
		"--kimi-cli", o.cliPath,
		"--jean-session", o.sessionID,
		"--worktree", o.worktreeID,
	}
	for _, opt := range []struct{ name, value string }{
		{"--existing-session", o.existingSession},
		{"--model", o.model},
		{"--execution-mode", o.executionMode},
		{"--effort", o.effort},
	} {
		if opt.value != "" {
			args = append(args, opt.name, opt.value)
		}
	}
	// User flags for `kimi acp`, one host arg per argv item.
	extra, err := proc.ExtraArgsFor(rt, model.BackendKimi, []string{"acp"})
	if err != nil {
		return 0, "", err
	}
	for _, value := range extra {
		args = append(args, "--kimi-arg", value)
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

// hostOutput appends lines to the run log; safe for concurrent use.
type hostOutput struct {
	mu   sync.Mutex
	file *os.File
}

// writeValue appends value as serde_json writes it (sorted keys).
func (o *hostOutput) writeValue(value any) error {
	return o.writeLine([]byte(jsonText(value)))
}

func (o *hostOutput) writeLine(line []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, err := o.file.Write(append(append([]byte{}, line...), '\n')); err != nil {
		return fmt.Errorf("Failed to write Kimi ACP output: %v", err)
	}
	return nil
}

// runHost is the detached host entry point: it owns `kimi acp`'s stdio and
// appends stream updates to the run JSONL, so Jean can quit and reattach.
// Rust: run_kimi_acp_host_from_args.
func runHost(argv []string) error {
	if !detachedHosts {
		return errors.New("Kimi ACP host is only supported on Unix-like systems")
	}
	var socket, outputFile, cwd, kimiCLI, existingSession, jeanSession, worktreeID, modelName, mode, effort string
	var kimiArgs []string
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
			socket = next()
		case "--output":
			outputFile = next()
		case "--cwd":
			cwd = next()
		case "--kimi-cli":
			kimiCLI = next()
		case "--existing-session":
			existingSession = next()
		case "--jean-session":
			jeanSession = next()
		case "--worktree":
			worktreeID = next()
		case "--model":
			modelName = next()
		case "--execution-mode":
			mode = next()
		case "--effort":
			effort = next()
		case "--kimi-arg":
			if i+1 < len(argv) {
				kimiArgs = append(kimiArgs, next())
			}
		}
	}
	for _, required := range []struct{ flag, value string }{
		{"--socket", socket}, {"--output", outputFile}, {"--cwd", cwd}, {"--kimi-cli", kimiCLI},
	} {
		if required.value == "" {
			return fmt.Errorf("%s is required", required.flag)
		}
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		return fmt.Errorf("Failed to create Kimi ACP socket directory: %v", err)
	}
	file, err := os.OpenFile(outputFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("Failed to open Kimi ACP output: %v", err)
	}
	defer file.Close()
	output := &hostOutput{file: file}

	cmd := platform.SilentCommand(kimiCLI, append([]string{"acp"}, kimiArgs...)...)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	if jeanSession != "" {
		cmd.Env = append(cmd.Env, agentbrowser.SessionEnv+"="+agentbrowser.SessionName(jeanSession), "JEAN_SESSION_ID="+jeanSession)
	}
	if worktreeID != "" {
		cmd.Env = append(cmd.Env, "JEAN_WORKTREE_ID="+worktreeID)
	}
	depthKey, depthValue := proc.ChildDepthEnv()
	cmd.Env = append(cmd.Env, depthKey+"="+depthValue)
	stdin, stdout, err := startACP(cmd)
	if err != nil {
		return err
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	abort := &atomic.Bool{}
	conn := &rpcConn{
		stdin:  stdin,
		reader: bufio.NewReader(stdout),
		mode:   mode,
		nextID: 1,
		scope: &acp.Scope{
			Backend:   model.BackendKimi,
			Emit:      output.writeLine,
			Cancelled: abort.Load,
		},
	}
	sessionID, err := conn.openSession(cwd, existingSession, modelName, effort)
	if err != nil {
		return err
	}
	if err := output.writeValue(map[string]any{"type": "session", "session_id": sessionID}); err != nil {
		return err
	}

	_ = os.Remove(socket)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return fmt.Errorf("Failed to bind Kimi ACP host socket: %v", err)
	}
	defer os.Remove(socket)
	defer listener.Close()
	prompts := make(chan string, 1)
	go serveHostSocket(listener, prompts, abort)

	var message string
	select {
	case message = <-prompts:
	case <-time.After(promptTimeout):
		return errors.New("Timed out waiting for Kimi ACP prompt")
	}
	blocks, err := promptBlocks(message)
	if err != nil {
		return err
	}
	promptID := conn.nextID
	if err := conn.sendRequest(promptID, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": blocks}); err != nil {
		return err
	}
	var promptResult any
	gotResult := false
	for {
		line, eof, err := conn.readLine()
		if err != nil {
			return fmt.Errorf("Failed to read Kimi ACP stream: %v", err)
		}
		if eof {
			break
		}
		value, ok := decodeLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		handled, err := conn.handleReverseRequest(value)
		if err != nil {
			return err
		}
		if handled {
			continue
		}
		if updateFromMessage(value) != nil {
			if err := output.writeValue(value); err != nil {
				return err
			}
		}
		if id, ok := asI64(get(value, "id")); ok && id == promptID {
			promptResult, gotResult = value, true
			break
		}
		if abort.Load() {
			break
		}
	}
	return output.writeValue(resultMarker(sessionID, promptResult, gotResult, abort.Load()))
}

// resultMarker is the last line the host writes: an error marker or the
// result marker with usage and the cancelled flag.
func resultMarker(sessionID string, promptResult any, gotResult, aborted bool) map[string]any {
	if gotResult {
		if errValue, present := field(promptResult, "error"); present {
			return map[string]any{"type": "error", "session_id": sessionID, "error": errValue}
		}
	} else if !aborted {
		return map[string]any{"type": "error", "session_id": sessionID, "error": "Kimi ACP exited before the turn completed"}
	}
	var usage any
	if gotResult {
		if u := usageFromResult(promptResult); u != nil {
			usage = u
		}
	}
	stop, _ := get(get(promptResult, "result"), "stopReason").(string)
	return map[string]any{"type": "result", "session_id": sessionID, "usage": usage, "cancelled": aborted || stop == "cancelled"}
}

// serveHostSocket handles socket commands: permission replies, the prompt,
// and abort. Each connection carries one command and closes.
func serveHostSocket(listener net.Listener, prompts chan<- string, abort *atomic.Bool) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		data, err := io.ReadAll(conn)
		conn.Close()
		if err != nil {
			continue
		}
		value, ok := decodeLine(strings.TrimSpace(string(data)))
		if !ok {
			continue
		}
		switch get(value, "type") {
		case "permission_reply":
			id, idOK := get(value, "request_id").(string)
			option, optionOK := get(value, "option_id").(string)
			if idOK && optionOK {
				if err := acp.Reply(id, option); err != nil {
					fmt.Fprintf(os.Stderr, "[kimi-acp] approval reply failed: %v\n", err)
				}
			}
		case "prompt":
			if message, ok := get(value, "message").(string); ok {
				select {
				case prompts <- message:
				default:
				}
			}
		case "abort":
			abort.Store(true)
		}
	}
}

// startACP starts `kimi acp` with piped stdio and forwards its stderr to
// ours, prefixed like Rust's eprintln.
func startACP(cmd *exec.Cmd) (io.WriteCloser, io.ReadCloser, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, errors.New("Failed to open Kimi ACP stdin")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, errors.New("Failed to capture Kimi ACP stdout")
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("Failed to start Kimi Code ACP: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("Failed to start Kimi Code ACP: %v", err)
	}
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			fmt.Fprintf(os.Stderr, "[kimi-acp] %s\n", scanner.Text())
		}
	}()
	return stdin, stdout, nil
}

// abortHost asks the run's host to stop before its process is killed. It
// never keeps the process. Rust: try_abort_kimi_acp_host.
func abortHost(rt *core.Runtime, sessionID, runID string) bool {
	line := serializeHostCommand("abort", nil)
	if err := sendHostCommand(socketPath(rt.DataDir, sessionID, runID), line); err != nil {
		log.Printf("Failed to send Kimi ACP abort before kill for session %s: %v", sessionID, err)
	}
	return false
}
