//go:build unix

package server

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/platform"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSocketTransportEndToEndAndServerDeath(t *testing.T) {
	rt := fakeRuntime(t, false)
	exerciseServer(t, rt)
	pid := currentPID(t)
	t.Cleanup(func() { _ = platform.KillProcess(pid) })
	socket := filepath.Join(rt.DataDir, "codex-app-server.sock")
	if _, err := os.Stat(socket); err != nil {
		t.Fatalf("socket missing: %v", err)
	}
	pidFile, _ := os.ReadFile(filepath.Join(rt.DataDir, "codex-app-server.pid"))
	if want := `{"jean_pid":` + strconv.Itoa(os.Getpid()) + `,"server_pid":` + strconv.Itoa(pid) + `,"socket_path":` + jv.Marshal(socket) + `}`; string(pidFile) != want {
		t.Fatalf("pid file = %s, want %s", pidFile, want)
	}

	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	ctx, events := session("thread-9")
	RegisterSession("thread-9", ctx)
	_ = platform.KillProcess(pid)
	ev, err := events.RecvTimeout(10 * time.Second)
	if err != nil || ev.Kind != ServerDied {
		t.Fatalf("after kill got %+v, %v; want ServerDied", ev, err)
	}
	waitFor(t, "connection marked dead", func() bool { return !IsServerAlive() })
	UnregisterSession("thread-9")

	// The next user respawns a fresh server.
	if err := EnsureRunning(rt); err != nil {
		t.Fatalf("respawn: %v", err)
	}
	newPID := currentPID(t)
	t.Cleanup(func() { _ = platform.KillProcess(newPID) })
	if newPID == pid {
		t.Fatal("expected a new server process")
	}
	ReleaseUsage()
}

func TestRestartedJeanAdoptsTheDetachedServer(t *testing.T) {
	rt := fakeRuntime(t, false)
	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	pid := currentPID(t)
	t.Cleanup(func() { _ = platform.KillProcess(pid) })
	ReleaseUsage()

	// Jean exits while a Codex run is unfinished: only the connection drops.
	mu.Lock()
	current.transport.close()
	current = nil
	mu.Unlock()
	if !platform.IsProcessAlive(pid) {
		t.Fatal("detached server must survive the dropped connection")
	}
	// The pid file now names a dead Jean: write one for "jean pid 1".
	data, _ := os.ReadFile(filepath.Join(rt.DataDir, "codex-app-server.pid"))
	if !strings.Contains(string(data), `"server_pid":`+strconv.Itoa(pid)) {
		t.Fatalf("pid file = %s", data)
	}

	if err := EnsureRunning(rt); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got := currentPID(t); got != pid {
		t.Fatalf("adopted pid %d, want %d", got, pid)
	}
	if res, err := SendRequest("thread/goal/get", nil); err != nil || jv.Marshal(res) != `{"goal":null}` {
		t.Fatalf("request on adopted server = %s, %v", jv.Marshal(res), err)
	}
	ReleaseUsage()
}

func TestCleanupOrphanedServerKillsServerOfDeadJean(t *testing.T) {
	rt := fakeRuntime(t, false)
	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	pid := currentPID(t)
	t.Cleanup(func() { _ = platform.KillProcess(pid) })
	ReleaseUsage()
	mu.Lock()
	current.transport.close()
	current = nil
	mu.Unlock()

	// A previous Jean (pid that cannot be alive) owned it.
	socket := filepath.Join(rt.DataDir, "codex-app-server.sock")
	writePidFile(serverPidRecord{JeanPID: 0x7ffffffe, ServerPID: uint32(pid), SocketPath: &socket})
	CleanupOrphanedServer(rt)
	waitFor(t, "orphaned server killed", func() bool { return !platform.IsProcessAlive(pid) })
	if _, err := os.Stat(filepath.Join(rt.DataDir, "codex-app-server.pid")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pid file must be removed")
	}
}

// A tool command that outlives the killed stdio server must not hang the
// reap through an inherited stderr.
func TestStdioShutdownDoesNotWaitForAToolHoldingStderr(t *testing.T) {
	rt := fakeRuntime(t, true)
	toolPidFile := filepath.Join(t.TempDir(), "tool.pid")
	t.Setenv("JEAN_FAKE_CODEX_TOOL_PID_FILE", toolPidFile)
	t.Setenv("JEAN_FAKE_CODEX_TOOL_INHERIT_STDERR", "1")
	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	var toolPID int
	waitFor(t, "tool command", func() bool {
		data, err := os.ReadFile(toolPidFile)
		toolPID, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil && toolPID > 0
	})
	t.Cleanup(func() { _ = platform.KillProcess(toolPID) })

	done := make(chan struct{})
	go func() { ShutdownServer(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("ShutdownServer hung on the stderr pipe a tool command holds")
	}
}

func TestIdleShutdownKeepsServerWhileToolCommandRuns(t *testing.T) {
	rt := fakeRuntime(t, true)
	toolPidFile := filepath.Join(t.TempDir(), "tool.pid")
	t.Setenv("JEAN_FAKE_CODEX_TOOL_PID_FILE", toolPidFile)
	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	var toolPID int
	waitFor(t, "tool command", func() bool {
		data, err := os.ReadFile(toolPidFile)
		toolPID, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil && toolPID > 0
	})
	t.Cleanup(func() { _ = platform.KillProcess(toolPID) })

	idleTimeoutMs.Store(300)
	ReleaseUsage()
	time.Sleep(time.Second)
	kept := serverRunning()
	toolAlive := platform.IsProcessAlive(toolPID)
	_ = platform.KillProcess(toolPID)
	time.Sleep(time.Second)
	stopped := !serverRunning()

	if !kept {
		t.Error("server with a running tool command must be kept")
	}
	if !toolAlive {
		t.Error("tool command must not be killed")
	}
	if !stopped {
		t.Error("server stops once the tool command has exited")
	}
}

func TestReconnectAndPreservePolicies(t *testing.T) {
	cases := []struct{ alive, adopted, want bool }{{true, true, true}, {true, false, false}, {false, true, false}, {false, false, false}}
	for _, c := range cases {
		if got := shouldAutoReconnectSocket(c.alive, c.adopted); got != c.want {
			t.Errorf("shouldAutoReconnectSocket(%v, %v) = %v", c.alive, c.adopted, got)
		}
	}
	if !shouldPreserveUnreachableLiveServer(true) || shouldPreserveUnreachableLiveServer(false) {
		t.Error("an unreachable live server is kept only while runs are active")
	}
}
