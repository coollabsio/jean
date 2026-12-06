//go:build unix

package registry

import (
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// startChild starts a long-running process in its own process group, the way
// backends spawn CLIs, and returns its pid and a channel closed when it exits.
func startChild(t *testing.T) (int, <-chan struct{}) {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	return cmd.Process.Pid, exited
}

func waitExit(t *testing.T, exited <-chan struct{}) {
	t.Helper()
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("process still running")
	}
}

func TestCancelKillsTheRegisteredProcess(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	var cancelled int
	SetRunCanceller(func(*core.Runtime, string) error { cancelled++; return nil })
	pid, exited := startChild(t)

	RegisterDetachedProcess("s", pid)
	if ok, err := CancelProcess(rt, "s", "wt"); !ok || err != nil {
		t.Fatalf("CancelProcess = %t, %v", ok, err)
	}
	waitExit(t, exited)
	if IsSessionActivelyManaged("s") || cancelled != 1 || len(rec.named("chat:cancelled")) != 1 {
		t.Fatalf("managed=%t cancelled=%d events=%v", IsSessionActivelyManaged("s"), cancelled, rec.events)
	}
}

func TestPendingCancelKillsTheProcessOnRegistration(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	pid, exited := startChild(t)

	_, _ = CancelProcess(rt, "s", "wt")
	if RegisterProcess("s", pid) {
		t.Fatal("registration after cancel succeeded")
	}
	waitExit(t, exited)
	if IsSessionActivelyManaged("s") {
		t.Fatal("killed process left registered")
	}
}

func TestHostThatKeepsItsProcessIsNotKilled(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	installRuns(SessionRuns{Runs: []RunInfo{
		{RunID: "old-grok", Backend: "grok"},
		{RunID: "live-grok", Backend: "grok", Running: true},
	}})
	var aborted []string
	RegisterHostAborter("pi", func(*core.Runtime, string, string) bool {
		t.Error("pi aborter called without a running pi run")
		return false
	})
	RegisterHostAborter("grok", func(_ *core.Runtime, _, runID string) bool {
		aborted = append(aborted, runID)
		return true
	})
	pid, exited := startChild(t)

	RegisterProcess("s", pid)
	if ok, err := CancelProcess(rt, "s", "wt"); !ok || err != nil {
		t.Fatalf("CancelProcess = %t, %v", ok, err)
	}
	if len(aborted) != 1 || aborted[0] != "live-grok" {
		t.Fatalf("aborted %v", aborted)
	}
	select {
	case <-exited:
		t.Fatal("kept host process was killed")
	case <-time.After(200 * time.Millisecond):
	}
	if IsSessionActivelyManaged("s") || len(rec.named("chat:cancelled")) != 1 {
		t.Fatal("kept host run not cancelled")
	}
}
