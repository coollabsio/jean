package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

func init() {
	core.CommandRequired("start_terminal", []string{"terminal_id", "worktree_path", "cols", "rows"}, startTerminalCmd)
	core.CommandRequired("terminal_write", []string{"terminal_id", "data"}, terminalWriteCmd)
	core.CommandRequired("terminal_resize", []string{"terminal_id", "cols", "rows"}, terminalResizeCmd)
	core.CommandRequired("stop_terminal", []string{"terminal_id"}, stopTerminalCmd)
	core.CommandRequired("get_active_terminals", nil, func(context.Context, *core.Runtime, struct{}) ([]string, error) {
		return activeTerminalIDs(), nil
	})
	core.CommandRequired("has_active_terminal", []string{"terminal_id"}, func(_ context.Context, _ *core.Runtime, a terminalIDArgs) (bool, error) {
		return hasTerminal(a.TerminalID), nil
	})
	core.CommandRequired("kill_all_terminals", nil, func(context.Context, *core.Runtime, struct{}) (int, error) {
		return KillAll(), nil
	})
	core.OnStop(func(*core.Runtime) { KillAll() })
}

// --- process and registry ----------------------------------------------------

// ptyProcess is a child process attached to a pseudo-terminal: creack/pty on
// Unix, ConPTY on Windows.
type ptyProcess interface {
	io.Reader // terminal output
	io.Writer // terminal input
	Resize(cols, rows uint16) error
	Pid() int
	// Wait blocks until the process exits. It is called once per terminal.
	Wait() exitStatus
	// Kill ends the root process.
	Kill()
	// Close releases the PTY; a blocked Read then returns.
	Close() error
	// SignalForeground signals the foreground process group (Unix only).
	SignalForeground(controlSignal)
}

type controlSignal int

const (
	interruptSignal controlSignal = iota // Ctrl-C, SIGINT
	suspendSignal                        // Ctrl-Z, SIGTSTP
)

// exitStatus is how the process ended; both nil when unknown.
type exitStatus struct {
	code   *int
	signal *string
}

type session struct {
	id           string
	proc         ptyProcess
	writeMu      sync.Mutex
	worktreePath string
	command      *string
	commandArgs  []string // nil when no args were given
	sessionID    *string
	exited       chan struct{} // closed once status is set
	status       exitStatus
}

var registry = struct {
	sync.Mutex
	m map[string]*session
}{m: map[string]*session{}}

func lookup(id string) *session {
	registry.Lock()
	defer registry.Unlock()
	return registry.m[id]
}

func unregister(id string) *session {
	registry.Lock()
	defer registry.Unlock()
	s := registry.m[id]
	delete(registry.m, id)
	return s
}

func hasTerminal(id string) bool { return lookup(id) != nil }

// HasActiveWorktreeTerminal protects open shells and terminal sessions
// when a merged pull request triggers background cleanup.
func HasActiveWorktreeTerminal(path string) bool {
	registry.Lock()
	defer registry.Unlock()
	for _, s := range registry.m {
		if normalizePath(s.worktreePath) == normalizePath(path) {
			return true
		}
	}
	return false
}

// activeTerminalIDs lists live terminals, sorted.
func activeTerminalIDs() []string {
	registry.Lock()
	ids := make([]string, 0, len(registry.m))
	for id := range registry.m {
		ids = append(ids, id)
	}
	registry.Unlock()
	slices.Sort(ids)
	return ids
}

// --- events ------------------------------------------------------------------

type outputEvent struct {
	TerminalID string `json:"terminal_id"`
	Data       string `json:"data"`
}

type startedEvent struct {
	TerminalID string `json:"terminal_id"`
	Cols       uint16 `json:"cols"`
	Rows       uint16 `json:"rows"`
}

type stoppedEvent struct {
	TerminalID string  `json:"terminal_id"`
	ExitCode   *int    `json:"exit_code"`
	Signal     *string `json:"signal"`
}

// --- commands ----------------------------------------------------------------

type startTerminalArgs struct {
	TerminalID   string   `json:"terminalId"`
	WorktreePath string   `json:"worktreePath"`
	Cols         uint16   `json:"cols"`
	Rows         uint16   `json:"rows"`
	Command      *string  `json:"command"`
	CommandArgs  []string `json:"commandArgs"`
	SessionID    *string  `json:"sessionId"`
}

func startTerminalCmd(_ context.Context, rt *core.Runtime, a startTerminalArgs) (any, error) {
	return nil, startTerminal(rt, a)
}

// startTerminal starts a terminal. A backend CLI with a session
// gets lifecycle hooks (and Codex the Jean MCP session override) before the
// PTY spawns.
func startTerminal(rt *core.Runtime, a startTerminalArgs) error {
	if hasTerminal(a.TerminalID) {
		return errors.New("Terminal already exists")
	}
	args, signalPath, reportsPromptSubmit := a.CommandArgs, "", false
	if a.Command != nil && a.SessionID != nil {
		// args stays nil unless the caller passed args or Jean
		// prepended some.
		command, sessionID := *a.Command, *a.SessionID
		args, signalPath = injectLifecycleHook(rt, a.TerminalID, command, a.CommandArgs)
		if isCodexCommand(command) {
			key, value, ok := jeanmcp.CodexSessionConfigOverride(sessionID)
			args = codexJeanMCPSessionArgs(key, value, ok, args)
		}
		reportsPromptSubmit = isClaudeCommand(command)
	}

	err := spawnTerminal(rt, a.TerminalID, a.WorktreePath, a.Cols, a.Rows, a.Command, args, a.SessionID)
	if err != nil {
		// The tailer owns the signal file; without one, clean up here.
		if signalPath != "" {
			_ = os.Remove(signalPath)
		}
		return err
	}
	if signalPath != "" {
		spawnSignalTailer(rt, *a.SessionID, a.TerminalID, signalPath, reportsPromptSubmit)
	}
	return nil
}

const (
	readBufferSize   = 4096
	exitDrainGrace   = 500 * time.Millisecond
	interruptByte    = 0x03 // Ctrl-C
	suspendByte      = 0x1a // Ctrl-Z
	terminalNotFound = "Terminal not found"
)

func spawnTerminal(rt *core.Runtime, id, worktreePath string, cols, rows uint16, command *string, commandArgs []string, sessionID *string) error {
	isCommand := command != nil && *command != ""
	cols, rows = effectivePTYSize(cols, rows, isCommand)
	var customShell []string
	if prefs, err := preferences.Load(rt); err == nil {
		customShell = customShellArgv(prefs.TerminalShell, prefs.TerminalShellArgs, os.LookupEnv)
	}
	l, err := buildLaunch(worktreePath, command, commandArgs, sessionID, customShell)
	if err != nil {
		return err
	}
	proc, err := startPTY(l, cols, rows)
	if err != nil {
		log.Printf("Failed to spawn terminal %s: %v (cwd=%s, argv=%q)", id, err, l.dir, l.argv)
		return fmt.Errorf("Failed to spawn shell: %v", err)
	}
	s := &session{
		id: id, proc: proc, worktreePath: worktreePath,
		command: command, commandArgs: commandArgs, sessionID: sessionID,
		exited: make(chan struct{}),
	}

	registry.Lock()
	if _, dup := registry.m[id]; dup {
		// A concurrent start_terminal with the same id won the race.
		registry.Unlock()
		proc.Kill()
		_ = proc.Close()
		go proc.Wait()
		return errors.New("Terminal already exists")
	}
	registry.m[id] = s
	registry.Unlock()

	_ = rt.Emit("terminal:started", startedEvent{TerminalID: id, Cols: cols, Rows: rows})

	go func() {
		s.status = proc.Wait()
		close(s.exited)
		// Reader EOF is not a reliable exit signal: a detached helper that
		// inherits the PTY keeps it open, and ConPTY reports EOF only once
		// the pseudoconsole closes. Let the reader drain, then finish.
		time.Sleep(exitDrainGrace)
		finishTerminal(rt, id)
	}()
	go readOutput(rt, s)
	return nil
}

// readOutput streams PTY output as terminal:output events.
func readOutput(rt *core.Runtime, s *session) {
	buf := make([]byte, readBufferSize+3)
	carry := 0
	for {
		n, err := s.proc.Read(buf[carry:])
		if n > 0 {
			text, rest := decodeStream(buf[:carry+n])
			if text != "" {
				_ = rt.Emit("terminal:output", outputEvent{TerminalID: s.id, Data: text})
			}
			carry = copy(buf, rest)
		}
		if err == io.EOF {
			if carry > 0 {
				// One U+FFFD per dangling byte, like from_utf8_lossy.
				_ = rt.Emit("terminal:output", outputEvent{TerminalID: s.id, Data: strings.Repeat("\uFFFD", carry)})
			}
			break
		}
		if err != nil {
			break
		}
	}
	finishTerminal(rt, s.id)
}

// finishTerminal unregisters an exited terminal and emits terminal:stopped.
// The reader (at EOF) and the exit watcher both call it; the first one acts.
func finishTerminal(rt *core.Runtime, id string) {
	s := unregister(id)
	if s == nil {
		return
	}
	<-s.exited
	_ = s.proc.Close()
	_ = rt.Emit("terminal:stopped", stoppedEvent{TerminalID: id, ExitCode: s.status.code, Signal: s.status.signal})
}

type terminalWriteArgs struct {
	TerminalID string `json:"terminalId"`
	Data       string `json:"data"`
}

func terminalWriteCmd(_ context.Context, _ *core.Runtime, a terminalWriteArgs) (any, error) {
	if err := writeToTerminal(a.TerminalID, a.Data); err != nil {
		return nil, err
	}
	clearAttentionOnInput(a.TerminalID, a.Data)
	return nil, nil
}

// writeToTerminal writes input, then reinforces Ctrl-C / Ctrl-Z by
// signalling the foreground process group: remote, WSL and raw-mode paths
// can miss the line discipline's ISIG delivery (issue #635). The byte goes
// first so cooked-mode apps still see it.
func writeToTerminal(id, data string) error {
	s := lookup(id)
	if s == nil {
		return errors.New(terminalNotFound)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := io.WriteString(s.proc, data); err != nil {
		return fmt.Errorf("Failed to write: %v", err)
	}
	if strings.IndexByte(data, interruptByte) >= 0 {
		s.proc.SignalForeground(interruptSignal)
	}
	if strings.IndexByte(data, suspendByte) >= 0 {
		s.proc.SignalForeground(suspendSignal)
	}
	return nil
}

type terminalResizeArgs struct {
	TerminalID string `json:"terminalId"`
	Cols       uint16 `json:"cols"`
	Rows       uint16 `json:"rows"`
}

func terminalResizeCmd(_ context.Context, _ *core.Runtime, a terminalResizeArgs) (any, error) {
	s := lookup(a.TerminalID)
	if s == nil {
		return nil, errors.New(terminalNotFound)
	}
	if err := s.proc.Resize(a.Cols, a.Rows); err != nil {
		return nil, fmt.Errorf("Failed to resize: %v", err)
	}
	return nil, nil
}

type terminalIDArgs struct {
	TerminalID string `json:"terminalId"`
}

// stopTerminalCmd kills the terminal and its process tree. It reports false
// when no such terminal runs.
func stopTerminalCmd(_ context.Context, rt *core.Runtime, a terminalIDArgs) (bool, error) {
	s := unregister(a.TerminalID)
	if s == nil {
		return false, nil
	}
	teardown(s)
	_ = rt.Emit("terminal:stopped", stoppedEvent{TerminalID: a.TerminalID})
	return true, nil
}

// teardown kills the shell and every descendant (foreground jobs, package
// manager workers) so nothing keeps holding ports or writing into the PTY
// (issue #635). The tree kill runs first, while the shell still roots the
// tree.
func teardown(s *session) {
	pid := s.proc.Pid()
	if err := platform.KillProcessTree(pid); err != nil {
		_ = platform.TerminateProcess(pid)
	}
	s.proc.Kill()
	_ = s.proc.Close()
}

// KillAll kills every terminal without emitting events (app exit). It
// returns how many it killed.
func KillAll() int {
	registry.Lock()
	sessions := registry.m
	registry.m = map[string]*session{}
	registry.Unlock()
	for _, s := range sessions {
		teardown(s)
	}
	return len(sessions)
}
