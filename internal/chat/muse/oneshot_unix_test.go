//go:build unix

package muse

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	cli "github.com/coollabsio/jean/internal/cli/muse"
)

// grandchildScript keeps a `sleep` child on the inherited stdout and stderr
// and records its pid so the cleanup can kill it.
func grandchildScript(t *testing.T) (script string) {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "pid")
	t.Cleanup(func() {
		if data, err := os.ReadFile(pidFile); err == nil {
			if pid, _ := strconv.Atoi(strings.TrimSpace(string(data))); pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return "sleep 60 & echo $! > '" + pidFile + "'; wait"
}

func returnsWithin(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s hung on a pipe held by a grandchild", what)
	}
}

func TestRunWithContextReturnsOnCancelWhenAGrandchildHoldsThePipes(t *testing.T) {
	cmd := exec.Command("sh", "-c", grandchildScript(t))
	var stdout strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stdout
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	returnsWithin(t, "runWithContext", func() {
		if err := runWithContext(ctx, cmd); err == nil {
			t.Error("runWithContext = nil, want the kill's exit error")
		}
	})
}

func TestListModelsReturnsOnTimeoutWhenAGrandchildHoldsStdout(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "muse")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"+grandchildScript(t)+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	returnsWithin(t, "listModels", func() {
		if _, err := listModels(ctx, binary, cli.ModeFor("plan")); err == nil {
			t.Error("listModels = nil error, want a failure")
		}
	})
}
