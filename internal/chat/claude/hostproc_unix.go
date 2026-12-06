//go:build unix

package claude

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/platform"
)

type hostArgs struct {
	socket, input, output, cwd, cli string
	claudeArgs                      []string
}

func parseHostArgs(args []string) (hostArgs, error) {
	var h hostArgs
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
			h.socket = next()
		case "--input":
			h.input = next()
		case "--output":
			h.output = next()
		case "--cwd":
			h.cwd = next()
		case "--claude-cli":
			h.cli = next()
		case "--claude-arg":
			if i+1 < len(args) {
				h.claudeArgs = append(h.claudeArgs, next())
			}
		}
	}
	for _, req := range []struct{ value, flag string }{
		{h.socket, "--socket"}, {h.input, "--input"}, {h.output, "--output"}, {h.cwd, "--cwd"}, {h.cli, "--claude-cli"},
	} {
		if req.value == "" {
			return h, fmt.Errorf("%s is required", req.flag)
		}
	}
	return h, nil
}

// hostShared is the state the stdout reader, the socket handlers, and the
// watchdog share. stdin is nil once closed.
type hostShared struct {
	mu    sync.Mutex
	state hostState
	stdin io.WriteCloser
}

func (s *hostShared) closeStdinLocked() {
	if s.stdin != nil {
		_ = s.stdin.Close()
		s.stdin = nil
	}
}

// runHost is the Claude host process (HostArg). Rust:
// claude_host::run_claude_host_from_args.
func runHost(argv []string) error {
	h, err := parseHostArgs(argv)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(h.output, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("Failed to open Claude output file: %v", err)
	}
	defer out.Close()
	var outMu sync.Mutex
	appendLine := func(line string) {
		outMu.Lock()
		_, _ = out.WriteString(line + "\n")
		outMu.Unlock()
	}
	appendLine(compactJSON(map[string]any{"type": store.ClaudeHostStartType}))
	exitMarker := func(code any) string {
		return compactJSON(map[string]any{"type": store.ClaudeHostExitType, "code": code})
	}

	initial, err := os.ReadFile(h.input)
	if err != nil {
		return fmt.Errorf("Failed to read Claude input file: %v", err)
	}

	// Bind before spawning: a bind failure must not orphan a Claude child.
	_ = os.Remove(h.socket)
	listener, err := net.Listen("unix", h.socket)
	if err != nil {
		appendLine(fmt.Sprintf("Failed to bind Claude host socket: %v", err))
		appendLine(exitMarker(nil))
		return fmt.Errorf("Failed to bind Claude host socket: %v", err)
	}

	cmd := platform.SilentCommand(h.cli, h.claudeArgs...)
	cmd.Dir = h.cwd
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	stderr, err3 := cmd.StderrPipe()
	if err = errors.Join(err1, err2, err3); err == nil {
		err = cmd.Start()
	}
	if err != nil {
		listener.Close()
		_ = os.Remove(h.socket)
		// A plain text line: the tailer reports non-JSON lines as CLI errors.
		appendLine(fmt.Sprintf("Failed to spawn Claude CLI: %v", err))
		appendLine(exitMarker(nil))
		return fmt.Errorf("Failed to spawn Claude CLI: %v", err)
	}
	_, _ = io.WriteString(stdin, strings.TrimRightFunc(string(initial), unicode.IsSpace)+"\n")

	shared := &hostShared{stdin: stdin}

	// stderr goes to the run JSONL too (2>&1 in the plain pipeline), so
	// "No conversation found" and startup errors reach the tailer.
	var stderrDone sync.WaitGroup
	stderrDone.Add(1)
	go func() {
		defer stderrDone.Done()
		readLines(stderr, appendLine)
	}()

	var stop atomic.Bool
	go serveSteers(listener, shared, appendLine, &stop)
	go func() {
		for !stop.Load() {
			time.Sleep(500 * time.Millisecond)
			shared.mu.Lock()
			if shared.state.shouldForceClose(time.Now()) {
				log.Print("[claude-host] pending steer not consumed; closing stdin")
				shared.closeStdinLocked()
			}
			shared.mu.Unlock()
		}
	}()

	readLines(stdout, func(line string) {
		shared.mu.Lock()
		decision := shared.state.onStdoutLine(line)
		if decision.closeStdin {
			// Closing the pipe makes the CLI exit.
			shared.closeStdinLocked()
		}
		shared.mu.Unlock()
		if !decision.drop {
			appendLine(decision.write)
		}
	})

	// stdout closed: no more steers can land.
	shared.mu.Lock()
	shared.state.stdinClosed = true
	shared.closeStdinLocked()
	shared.mu.Unlock()
	stderrDone.Wait()
	var code any
	_ = cmd.Wait()
	if ps := cmd.ProcessState; ps != nil && ps.ExitCode() >= 0 {
		code = ps.ExitCode()
	}
	appendLine(exitMarker(code))

	stop.Store(true)
	listener.Close()
	_ = os.Remove(h.socket)
	return nil
}

// readLines calls fn for every line of r, without its "\n" or "\r\n".
func readLines(r io.Reader, fn func(string)) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			line = strings.TrimSuffix(line, "\n")
			fn(strings.TrimSuffix(line, "\r"))
		}
		if err != nil {
			return
		}
	}
}

func serveSteers(listener net.Listener, shared *hostShared, appendLine func(string), stop *atomic.Bool) {
	for !stop.Load() {
		conn, err := listener.Accept()
		if err != nil {
			if stop.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("[claude-host] listener error: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go handleSteerClient(conn, shared, appendLine)
	}
}

func handleSteerClient(conn net.Conn, shared *hostShared, appendLine func(string)) {
	defer conn.Close()
	line, err := bufio.NewReader(conn).ReadString('\n')
	if (err != nil && !errors.Is(err, io.EOF)) || strings.TrimSpace(line) == "" {
		return
	}
	var reply string
	req, ok := parseLine(strings.TrimSpace(line))
	if ok && strOr(req, "type", "") == "steer" {
		err = hostSteer(shared, strOr(req, "message", ""), appendLine)
	} else {
		err = fmt.Errorf("Unknown Claude host command")
	}
	if err == nil {
		reply = compactJSON(map[string]any{"ok": true})
	} else {
		reply = compactJSON(map[string]any{"ok": false, "error": err.Error()})
	}
	_, _ = conn.Write([]byte(reply + "\n"))
}

func hostSteer(shared *hostShared, text string, appendLine func(string)) error {
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("Empty steer message")
	}
	shared.mu.Lock()
	defer shared.mu.Unlock()
	line, err := shared.state.acceptSteer(text)
	if err != nil {
		return err
	}
	if shared.stdin == nil {
		err = fmt.Errorf("Claude turn already finished")
	} else if _, werr := io.WriteString(shared.stdin, line+"\n"); werr != nil {
		err = fmt.Errorf("Failed to write steer to Claude: %v", werr)
	}
	if err != nil {
		shared.state.rejectLastSteer()
		return err
	}
	// Under the lock, so the line keeps its place among steers.
	appendLine(steeredUserMessageLine(text))
	return nil
}
