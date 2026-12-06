//go:build unix

package pi

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/proc"
	picli "github.com/coollabsio/jean/internal/cli/pi"
	"github.com/coollabsio/jean/internal/platform"
)

// hostSupported: Unix runs go through the detached PI RPC host, so they
// survive Jean quitting and take steering.
const hostSupported = true

// spawnHost starts the detached PI RPC host for one run and waits for its
// socket. Rust: spawn_pi_rpc_host.
func spawnHost(appDataDir, sessionID, runID, outputFile, workingDir, cliPath string, piArgs []string) (int, string, error) {
	socketPath := socketPath(appDataDir, sessionID, runID)
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create PI RPC socket dir: %v", err)
	}
	_ = os.Remove(socketPath)

	logDir := filepath.Join(appDataDir, "pi-rpc-hosts")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return 0, "", fmt.Errorf("Failed to create PI RPC host log dir: %v", err)
	}
	logFile := filepath.Join(logDir, sessionID+"-"+runID+".log")
	exe, err := proc.HostExecutable()
	if err != nil {
		return 0, "", err
	}

	args := []string{
		HostArg,
		"--socket", socketPath,
		"--output", outputFile,
		"--cwd", workingDir,
		"--pi-cli", cliPath,
	}
	for _, arg := range piArgs {
		args = append(args, "--pi-arg", arg)
	}
	pid, err := proc.SpawnDetachedProcess(exe, args, logFile, appDataDir, nil)
	if err != nil {
		return 0, "", err
	}
	if err := backend.WaitForHostSocket(socketPath, pid, hostLabel); err != nil {
		return 0, "", err
	}
	return pid, socketPath, nil
}

type hostArgs struct {
	socket, output, cwd, piCLI string
	piArgs                     []string
}

func parseHostArgs(args []string) (hostArgs, error) {
	var h hostArgs
	for i := 0; i < len(args); i++ {
		next := func() (string, bool) {
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch args[i] {
		case "--socket":
			h.socket, _ = next()
		case "--output":
			h.output, _ = next()
		case "--cwd":
			h.cwd, _ = next()
		case "--pi-cli":
			h.piCLI, _ = next()
		case "--pi-arg":
			if value, ok := next(); ok {
				h.piArgs = append(h.piArgs, value)
			}
		}
	}
	switch {
	case h.socket == "":
		return h, errors.New("--socket is required")
	case h.output == "":
		return h, errors.New("--output is required")
	case h.cwd == "":
		return h, errors.New("--cwd is required")
	case h.piCLI == "":
		return h, errors.New("--pi-cli is required")
	}
	return h, nil
}

// runHost is the detached PI RPC host process (--jean-pi-rpc-host). It owns
// `pi --mode rpc`, keeps its stdin open after Jean quits, appends PI's stdout
// JSONL to the run log, and forwards socket lines (prompt, steer, abort) to
// PI's stdin. It stops PI at the end of the run and writes the synthetic
// result marker the tailer waits for. Rust: run_pi_rpc_host_from_args.
func runHost(args []string) error {
	h, err := parseHostArgs(args)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(h.socket), 0o755); err != nil {
		return fmt.Errorf("Failed to create PI RPC socket directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(h.output), 0o755); err != nil {
		return fmt.Errorf("Failed to create PI output directory: %v", err)
	}
	output, err := os.OpenFile(h.output, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("Failed to open PI output file: %v", err)
	}
	defer output.Close()

	child := platform.SilentCommand(h.piCLI, h.piArgs...)
	child.Dir = h.cwd
	childStdin, err := child.StdinPipe()
	if err != nil {
		return fmt.Errorf("Failed to capture PI RPC stdin: %v", err)
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		return fmt.Errorf("Failed to capture PI RPC stdout: %v", err)
	}
	stderr, err := child.StderrPipe()
	if err != nil {
		return fmt.Errorf("Failed to capture PI RPC stderr: %v", err)
	}
	if err := child.Start(); err != nil {
		return fmt.Errorf("Failed to spawn PI RPC child: %v", err)
	}
	stopChild := func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			fmt.Fprintf(os.Stderr, "[pi-rpc] %s\n", scanner.Text())
		}
	}()

	stdin := &lockedWriter{w: childStdin}

	_ = os.Remove(h.socket)
	listener, err := net.Listen("unix", h.socket)
	if err != nil {
		stopChild()
		return fmt.Errorf("Failed to bind PI RPC host socket: %v", err)
	}
	go acceptClients(listener, stdin)

	if err := stdin.writeLine(rpcCommand("get_state", nil, "jean-get-state")); err != nil {
		listener.Close()
		stopChild()
		return fmt.Errorf("Failed to write PI RPC get_state command: %v", err)
	}

	// `pi --version` runs next to the RPC child, so it adds no prompt latency.
	// Only agent_end needs the answer.
	settledSupport := make(chan bool, 1)
	go func() {
		version := platform.SilentCommand(h.piCLI, "--version")
		var out, errOut bytes.Buffer
		version.Stdout, version.Stderr = &out, &errOut
		_ = version.Run()
		settledSupport <- picli.VersionEmitsAgentSettled(picli.ParseVersion(out.Bytes(), errOut.Bytes()))
	}()
	emitsAgentSettled, versionKnown := false, false

	readErr := pumpStdout(stdout, output, func(line []byte) bool {
		if !versionKnown && bytes.Contains(line, []byte(`"agent_end"`)) {
			emitsAgentSettled, versionKnown = <-settledSupport, true
		}
		return lineEndsRun(line, emitsAgentSettled)
	})

	// Close wakes the blocking Accept and unlinks the socket.
	listener.Close()
	stopChild()
	_ = os.Remove(h.socket)
	return readErr
}

// pumpStdout appends every PI stdout line to output. After a line for which
// endsRun is true it writes the result marker and returns.
func pumpStdout(stdout io.Reader, output io.Writer, endsRun func(line []byte) bool) error {
	reader := bufio.NewReader(stdout)
	var sessionID *string
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = trimNewline(line)
			if id, ok := lineSessionID(line); ok {
				sessionID = &id
			}
			if _, err := output.Write(append(line, '\n')); err != nil {
				return fmt.Errorf("Failed to write PI output: %v", err)
			}
			if endsRun(line) {
				marker := marshalLine(struct {
					SessionID *string `json:"session_id"`
					Type      string  `json:"type"`
				}{sessionID, "result"})
				if _, err := io.WriteString(output, marker); err != nil {
					return fmt.Errorf("Failed to write PI result marker: %v", err)
				}
				return nil
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return fmt.Errorf("Failed to read PI RPC stdout: %v", readErr)
		}
	}
}

// acceptClients forwards each non-blank line of every client to PI's stdin
// until the listener closes.
func acceptClients(listener net.Listener, stdin *lockedWriter) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			fmt.Fprintf(os.Stderr, "[pi-rpc-host] listener error: %v\n", err)
			continue
		}
		go func() {
			defer conn.Close()
			reader := bufio.NewReader(conn)
			for {
				line, err := reader.ReadBytes('\n')
				if trimmed := trimNewline(line); len(bytes.TrimSpace(trimmed)) > 0 {
					_ = stdin.writeLine(string(trimmed) + "\n")
				}
				if err != nil {
					return
				}
			}
		}()
	}
}

// lockedWriter serializes whole-line writes to PI's stdin from the socket
// clients and the host itself.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) writeLine(line string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err := io.WriteString(l.w, line)
	return err
}

// abortHost asks the run's host to abort PI's turn before the registry kills
// it. Rust: registry::try_abort_pi_rpc_host.
func abortHost(appDataDir, sessionID, runID string) {
	line := rpcCommand("abort", nil, "abort-"+runID)
	if err := backend.SendHostLine(socketPath(appDataDir, sessionID, runID), line, hostLabel); err != nil {
		log.Printf("Failed to send Pi RPC abort before kill for session %s: %v", sessionID, err)
	}
}
