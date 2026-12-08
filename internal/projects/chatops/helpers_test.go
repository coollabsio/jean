package chatops

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Shared test helpers. Every test runs against temp git repos, a temp data
// dir and (where gh is needed) a fake gh script. No network.

type harness struct {
	t  *testing.T
	rt *core.Runtime

	mu     sync.Mutex
	events []string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, rt: rt}
	rt.Subscribe(func(event string, payload json.RawMessage) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.events = append(h.events, event+" "+string(payload))
	})
	return h
}

func (h *harness) call(cmd, args string) (string, error) {
	h.t.Helper()
	out, err := core.Dispatch(context.Background(), h.rt, cmd, json.RawMessage(args))
	return string(out), err
}

func (h *harness) mustCall(cmd, args string) string {
	h.t.Helper()
	out, err := h.call(cmd, args)
	if err != nil {
		h.t.Fatalf("%s %s: %v", cmd, args, err)
	}
	return out
}

func (h *harness) save(data *projects.ProjectsData) {
	h.t.Helper()
	if err := projects.SaveProjectsData(h.rt, data); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) load() *projects.ProjectsData {
	h.t.Helper()
	data, err := projects.LoadProjectsData(h.rt)
	if err != nil {
		h.t.Fatal(err)
	}
	return data
}

// eventsSnapshot returns the events emitted so far ("<name> <json payload>").
func (h *harness) eventsSnapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
}

// waitEvent waits up to 30s for an event whose name is name and returns its
// payload. Background worktree work emits from goroutines.
func (h *harness) waitEvent(name string) string {
	h.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range h.eventsSnapshot() {
			if n, payload, _ := strings.Cut(e, " "); n == name {
				return payload
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("no %s event; got %v", name, h.eventsSnapshot())
	return ""
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// initRepo creates a repo with one commit on main.
func initRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "init", "--initial-branch", "main")
	gitT(t, dir, "config", "user.email", "test@example.com")
	gitT(t, dir, "config", "user.name", "Test")
	gitT(t, dir, "config", "commit.gpgsign", "false")
	writeFile(t, filepath.Join(dir, "README"), "hi\n")
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "init")
	return dir
}

// commitFile writes and commits a file.
func commitFile(t *testing.T, dir, name, content string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, name), content)
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-m", "edit "+name)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeGh installs a shell script as the Jean-managed gh binary of h.rt (what
// gh.ResolveBinary returns with default preferences). body is POSIX sh run
// with the gh arguments in "$@"; it runs in the command's working directory.
// Every invocation appends its arguments, space-joined, as one line of the
// returned log file.
func fakeGh(t *testing.T, h *harness, body string) (logPath string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake gh is a shell script")
	}
	bin := gh.ManagedBinaryPath(h.rt)
	logPath = filepath.Join(t.TempDir(), "gh.log")
	script := "#!/bin/sh\necho \"$*\" >> '" + logPath + "'\n" + body + "\n"
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := gh.ResolveBinary(h.rt); got != bin {
		t.Fatalf("gh resolves to %s, not the fake %s", got, bin)
	}
	return logPath
}

// ghCalls reads the fake gh log: one entry per invocation.
func ghCalls(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}
