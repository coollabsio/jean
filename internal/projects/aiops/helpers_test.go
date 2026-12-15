package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// fakeShot is one recorded one-shot call.
type fakeShot struct {
	backend model.Backend
	req     backend.OneShotRequest
}

// fakeBackends answers one-shots for every backend except Devin (which has
// no one-shot, so RunOneShot falls back to Claude). Tests set reply with
// setOneShot.
type fakeBackend struct{ b model.Backend }

var (
	fakeMu    sync.Mutex
	fakeReply func(model.Backend, backend.OneShotRequest) (string, error)
	fakeCalls []fakeShot
)

func (f fakeBackend) Run(context.Context, *core.Runtime, *backend.TurnRequest) (*backend.TurnResult, error) {
	panic("not used")
}

type fakeShotter struct{ fakeBackend }

// OneShot acts like a CLI that is killed when ctx is cancelled. A cancelled
// run never reaches reply, so a run that outlives its test cannot call the
// next test's reply.
func (f fakeShotter) OneShot(ctx context.Context, _ *core.Runtime, req backend.OneShotRequest) (string, error) {
	if ctx.Err() != nil {
		return "", errKilled
	}
	fakeMu.Lock()
	fakeCalls = append(fakeCalls, fakeShot{f.b, req})
	reply := fakeReply
	fakeMu.Unlock()
	if reply == nil {
		panic("no fake one-shot reply set")
	}
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := reply(f.b, req)
		done <- result{text, err}
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-ctx.Done():
		return "", errKilled
	}
}

var errKilled = errors.New("signal: killed")

func init() {
	for _, b := range model.Backends {
		if b == model.BackendDevin {
			backend.Register(b, fakeBackend{b})
			continue
		}
		backend.Register(b, fakeShotter{fakeBackend{b}})
	}
}

// setOneShot installs reply for the test and returns the recorded calls.
func setOneShot(t *testing.T, reply func(model.Backend, backend.OneShotRequest) (string, error)) func() []fakeShot {
	t.Helper()
	fakeMu.Lock()
	fakeReply, fakeCalls = reply, nil
	fakeMu.Unlock()
	t.Cleanup(func() {
		fakeMu.Lock()
		fakeReply, fakeCalls = nil, nil
		fakeMu.Unlock()
	})
	return func() []fakeShot {
		fakeMu.Lock()
		defer fakeMu.Unlock()
		return append([]fakeShot(nil), fakeCalls...)
	}
}

type harness struct {
	t      *testing.T
	rt     *core.Runtime
	mu     *sync.Mutex
	events *[]string
}

func newHarness(t *testing.T) harness {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	mu := &sync.Mutex{}
	events := &[]string{}
	rt.Subscribe(func(event string, payload json.RawMessage) {
		mu.Lock()
		*events = append(*events, event+" "+string(payload))
		mu.Unlock()
	})
	return harness{t, rt, mu, events}
}

func (h harness) call(name string, args map[string]any) (json.RawMessage, error) {
	raw, _ := json.Marshal(args)
	return core.Dispatch(context.Background(), h.rt, name, raw)
}

func (h harness) mustCall(name string, args map[string]any) string {
	h.t.Helper()
	out, err := h.call(name, args)
	if err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	return string(out)
}

func (h harness) eventLog() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), *h.events...)
}

// writePreferences writes preferences.json into the data dir.
func (h harness) writePreferences(json string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.rt.DataDir, "preferences.json"), []byte(json), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// fakeGh writes a shell script as the Jean-managed gh. It logs each call's
// arguments (one line, space separated) to the returned file. Unix only.
func fakeGh(t *testing.T, rt *core.Runtime, body string) (logPath string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake gh")
	}
	path := gh.ManagedBinaryPath(rt)
	logPath = filepath.Join(t.TempDir(), "gh-calls.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\n" + body
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return logPath
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

// git runs git in dir and fails the test on error.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@e.x", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@e.x")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

// gitRepoWithOrigin makes a repository with one commit on main, pushed to a
// bare "origin" repository, and returns (repo, bare).
func gitRepoWithOrigin(t *testing.T) (string, string) {
	t.Helper()
	bare := t.TempDir()
	git(t, bare, "init", "-q", "--bare", "-b", "main")
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "config", "user.name", "T")
	git(t, repo, "config", "user.email", "t@e.x")
	git(t, repo, "config", "commit.gpgsign", "false")
	writeFile(t, filepath.Join(repo, "README.md"), "hello\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "initial")
	git(t, repo, "remote", "add", "origin", bare)
	git(t, repo, "push", "-q", "-u", "origin", "main")
	return repo, bare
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

// addWorktree stores a project at projectPath and a worktree of it at
// worktreePath on branch, and returns the worktree id ("wt1").
func (h harness) addWorktree(projectPath, worktreePath, branch string) string {
	h.t.Helper()
	data, err := projects.LoadProjectsData(h.rt)
	if err != nil {
		h.t.Fatal(err)
	}
	data.AddProject(projects.Project{ID: "p1", Name: "app", Path: projectPath, DefaultBranch: "main"})
	data.AddWorktree(projects.Worktree{ID: "wt1", ProjectID: "p1", Name: "feature", Path: worktreePath, Branch: branch})
	if err := projects.SaveProjectsData(h.rt, data); err != nil {
		h.t.Fatal(err)
	}
	return "wt1"
}
