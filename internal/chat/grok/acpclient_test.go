package grok

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

// Regression: terminal/wait_for_exit returned before the pipe readers
// drained, so terminal/output could miss output written just before exit.
func TestTerminalExitWaitsForPipeOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	client := newClientState("yolo", nil)
	var replies bytes.Buffer
	// The shell exits at once; a background child writes after it.
	command := "(sleep 0.3; echo late) &"
	if err := client.createTerminal(newACPWriter(&replies), 1, map[string]any{"command": command, "cwd": t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	terminal := client.terminals["grok-terminal-1"]
	if terminal == nil {
		t.Fatalf("no terminal created: %s", replies.String())
	}
	<-terminal.done
	terminal.mu.Lock()
	output := terminal.output
	terminal.mu.Unlock()
	if !strings.Contains(output, "late") {
		t.Fatalf("output = %q, want the background child's output", output)
	}
}
