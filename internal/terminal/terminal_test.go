//go:build !windows

package terminal

import (
	"strings"
	"testing"
)

func TestShellTerminalRunsInputResizesAndStops(t *testing.T) {
	rt, ev := newRuntime(t)
	id := "term-shell"
	t.Cleanup(func() { KillAll() })
	path := t.TempDir()
	mustDispatch(t, rt, "start_terminal", map[string]any{
		"terminalId": id, "worktreePath": path, "cols": 90, "rows": 30,
	})

	if !HasActiveWorktreeTerminal(path) || HasActiveWorktreeTerminal(t.TempDir()) {
		t.Fatal("wrong active worktree")
	}
	started, ok := ev.find("terminal:started", id)
	if !ok || string(started) != `{"terminal_id":"term-shell","cols":90,"rows":30}` {
		t.Fatalf("terminal:started = %s", started)
	}
	if got := mustDispatch(t, rt, "has_active_terminal", map[string]any{"terminalId": id}); got != "true" {
		t.Fatalf("has_active_terminal = %s", got)
	}
	if got := mustDispatch(t, rt, "get_active_terminals", nil); got != `["term-shell"]` {
		t.Fatalf("get_active_terminals = %s", got)
	}

	// The marker only appears in output when the shell runs the command:
	// the echoed input line holds "jean-%s".
	mustDispatch(t, rt, "terminal_write", map[string]any{"terminalId": id, "data": "printf 'jean-%s\\n' ready\r"})
	waitFor(t, "command output", func() bool { return strings.Contains(ev.output(id), "jean-ready") })

	mustDispatch(t, rt, "terminal_resize", map[string]any{"terminalId": id, "cols": 100, "rows": 40})
	mustDispatch(t, rt, "terminal_write", map[string]any{"terminalId": id, "data": "stty size\r"})
	waitFor(t, "resized size", func() bool { return strings.Contains(ev.output(id), "40 100") })

	if got := mustDispatch(t, rt, "stop_terminal", map[string]any{"terminalId": id}); got != "true" {
		t.Fatalf("stop_terminal = %s", got)
	}
	stopped, ok := ev.find("terminal:stopped", id)
	if !ok || string(stopped) != `{"terminal_id":"term-shell","exit_code":null,"signal":null}` {
		t.Fatalf("terminal:stopped = %s", stopped)
	}
	if got := mustDispatch(t, rt, "has_active_terminal", map[string]any{"terminalId": id}); got != "false" {
		t.Fatalf("has_active_terminal after stop = %s", got)
	}
	if got := mustDispatch(t, rt, "stop_terminal", map[string]any{"terminalId": id}); got != "false" {
		t.Fatalf("second stop_terminal = %s", got)
	}
}

func TestCommandTerminalReportsExitCode(t *testing.T) {
	rt, ev := newRuntime(t)
	id := "term-exit"
	t.Cleanup(func() { KillAll() })
	mustDispatch(t, rt, "start_terminal", map[string]any{
		"terminalId": id, "worktreePath": t.TempDir(), "cols": 10, "rows": 5,
		"command": "sh", "commandArgs": []string{"-c", "echo bye; exit 3"},
	})
	// Command PTYs floor at 80x24 (issue #624).
	started, _ := ev.find("terminal:started", id)
	if string(started) != `{"terminal_id":"term-exit","cols":80,"rows":24}` {
		t.Fatalf("terminal:started = %s", started)
	}
	waitFor(t, "terminal:stopped", func() bool { _, ok := ev.find("terminal:stopped", id); return ok })
	stopped, _ := ev.find("terminal:stopped", id)
	if string(stopped) != `{"terminal_id":"term-exit","exit_code":3,"signal":null}` {
		t.Fatalf("terminal:stopped = %s", stopped)
	}
	if !strings.Contains(ev.output(id), "bye") {
		t.Fatalf("output %q lacks the command's output", ev.output(id))
	}
	if hasTerminal(id) {
		t.Fatal("an exited terminal must leave the registry")
	}
}

func TestStartTerminalRejectsDuplicateIDs(t *testing.T) {
	rt, _ := newRuntime(t)
	t.Cleanup(func() { KillAll() })
	args := map[string]any{"terminalId": "dup", "worktreePath": t.TempDir(), "cols": 80, "rows": 24}
	mustDispatch(t, rt, "start_terminal", args)
	if _, err := dispatch(t, rt, "start_terminal", args); err == nil || err.Error() != "Terminal already exists" {
		t.Fatalf("second start: %v", err)
	}
	if got := mustDispatch(t, rt, "kill_all_terminals", nil); got != "1" {
		t.Fatalf("kill_all_terminals = %s", got)
	}
	if hasTerminal("dup") {
		t.Fatal("kill_all_terminals left the terminal registered")
	}
}

func TestCommandsOnUnknownTerminalsAndMissingArgs(t *testing.T) {
	rt, _ := newRuntime(t)
	for name, args := range map[string]map[string]any{
		"terminal_write":  {"terminalId": "nope", "data": "x"},
		"terminal_resize": {"terminalId": "nope", "cols": 80, "rows": 24},
	} {
		if _, err := dispatch(t, rt, name, args); err == nil || err.Error() != "Terminal not found" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := dispatch(t, rt, "start_terminal", map[string]any{"terminalId": "x", "cols": 80, "rows": 24}); err == nil || err.Error() != "Missing field: worktree_path" {
		t.Errorf("start_terminal without worktreePath: %v", err)
	}
	if _, err := dispatch(t, rt, "start_terminal", map[string]any{"terminalId": "x", "worktreePath": "/", "cols": 80, "rows": 24, "command": ""}); err == nil || err.Error() != "Command is empty" {
		t.Errorf("empty command: %v", err)
	}
}
