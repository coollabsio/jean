//go:build unix

package proc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/coollabsio/jean/internal/platform"
)

// TestMain doubles as a short-lived "Jean" for the survival test: with
// PROC_TEST_SPAWN_LOG set it spawns a detached sleep, prints its pid and
// exits.
func TestMain(m *testing.M) {
	if log := os.Getenv("PROC_TEST_SPAWN_LOG"); log != "" {
		pid, err := SpawnDetachedProcess("/bin/sleep", []string{"30"}, log, filepath.Dir(log), nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(pid)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func killLater(t *testing.T, pid int) {
	t.Cleanup(func() { _ = platform.KillProcessTree(pid) })
}

func waitExit(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for platform.IsProcessAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still alive (exited child not reaped?)", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSpawnDetachedProcessOwnSession(t *testing.T) {
	dir := t.TempDir()
	pid, err := SpawnDetachedProcess("/bin/sleep", []string{"30"}, filepath.Join(dir, "out.log"), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	killLater(t, pid)
	if !platform.IsProcessAlive(pid) {
		t.Fatal("detached process not alive")
	}
	if sid, err := unix.Getsid(pid); err != nil || sid != pid {
		t.Fatalf("sid = %d (%v), want own session %d", sid, err, pid)
	}
	if pgid, err := unix.Getpgid(pid); err != nil || pgid != pid {
		t.Fatalf("pgid = %d (%v), want %d", pgid, err, pid)
	}
}

// The process keeps running after the process that spawned it exits.
func TestSpawnDetachedProcessSurvivesParentExit(t *testing.T) {
	log := filepath.Join(t.TempDir(), "out.log")
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "PROC_TEST_SPAWN_LOG="+log)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("helper output %q", out)
	}
	killLater(t, pid)
	if !platform.IsProcessAlive(pid) {
		t.Fatal("detached process died with its parent")
	}
}

func TestSpawnDetachedProcessAppendsOutputAndEnv(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "out.log")
	if err := os.WriteFile(log, []byte("earlier\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pid, err := SpawnDetachedProcess("/bin/sh", []string{"-c", `pwd; echo err >&2; echo "$JEAN_T"; read x || echo no-stdin`},
		log, dir, []string{"JEAN_T=it's set"})
	if err != nil {
		t.Fatal(err)
	}
	waitExit(t, pid)
	realDir, _ := filepath.EvalSymlinks(dir)
	want := "earlier\n" + realDir + "\nerr\nit's set\nno-stdin\n"
	if got := readFile(t, log); got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestSpawnDetachedProcessErrors(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	_, err := SpawnDetachedProcess("/bin/true", nil, filepath.Join(dir, "log"), missing, nil)
	if err == nil || err.Error() != "Working directory does not exist: "+missing {
		t.Fatalf("err = %v", err)
	}
	_, err = SpawnDetachedProcess(filepath.Join(dir, "no-such-cli"), nil, filepath.Join(dir, "log"), dir, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to spawn detached process: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestSpawnDetachedClaudePipesInput(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "input.jsonl"), filepath.Join(dir, "output.jsonl")
	payload := strings.Repeat(`{"type":"user","message":"hi"}`+"\n", 5000) // larger than a pipe buffer
	if err := os.WriteFile(input, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	script := `if [ -p /dev/stdin ]; then echo pipe; fi; cat; echo "$JEAN_T"; echo err >&2`
	pid, err := SpawnDetachedClaude("/bin/sh", []string{"-c", script}, input, output, dir, []string{"JEAN_T=env"})
	if err != nil {
		t.Fatal(err)
	}
	killLater(t, pid)
	waitExit(t, pid)
	if got, want := readFile(t, output), "pipe\n"+payload+"env\nerr\n"; got != want {
		t.Fatalf("output (%d bytes) != want (%d bytes)", len(got), len(want))
	}
}

func TestSpawnDetachedClaudeMissingWorkingDir(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "wt")
	_, err := SpawnDetachedClaude("/bin/sh", nil, filepath.Join(dir, "in"), filepath.Join(dir, "out"), missing, nil)
	want := "Working directory does not exist: " + missing + ". The worktree may still be initializing."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

func TestHostExecutable(t *testing.T) {
	exe, err := HostExecutable()
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(exe); err != nil || info.IsDir() {
		t.Fatalf("%s: %v", exe, err)
	}
}

func TestIsProcessAliveContract(t *testing.T) {
	if !platform.IsProcessAlive(os.Getpid()) || platform.IsProcessAlive(0) || platform.IsProcessAlive(999999999) {
		t.Fatal("IsProcessAlive contract broken")
	}
}
