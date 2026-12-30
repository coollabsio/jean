package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// TestMain doubles as the stdio helper: the bridge test runs this binary
// with --jean-mcp-stdio, as a coding agent runs Jean.
func TestMain(m *testing.M) {
	if os.Getenv("JEAN_MCPSERVER_TEST_HELPER") == "1" {
		handled, err := core.RunHostMode(os.Args[1:])
		if !handled {
			fmt.Fprintln(os.Stderr, "host mode not registered")
			os.Exit(3)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fixture is a temp data dir with one project ("proj-1") that has a
// worktree ("wt-1"), a second worktree ("wt-2"), a base worktree
// ("wt-base") and an archived worktree ("wt-old"); and a second project
// ("proj-2") with worktree "wt-p2".
type fixture struct {
	rt      *core.Runtime
	project string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	resetRateLimits()
	dir := t.TempDir()
	rt, err := core.NewRuntime(dir+"/data", "")
	if err != nil {
		t.Fatal(err)
	}
	// An existing preferences file keeps Load from probing the machine.
	if err := os.WriteFile(dir+"/data/preferences.json", []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := dir + "/repo"
	_ = os.MkdirAll(repo, 0o755)
	worktreesDir := dir + "/worktrees"
	archived := uint64(1)
	data := &projects.ProjectsData{
		Projects: []projects.Project{
			{ID: "proj-1", Name: "acme", Path: repo, DefaultBranch: "main", WorktreesDir: &worktreesDir},
			{ID: "proj-2", Name: "zeta", Path: dir + "/repo2", DefaultBranch: "main", WorktreesDir: &worktreesDir},
		},
		Worktrees: []projects.Worktree{
			{ID: "wt-1", ProjectID: "proj-1", Name: "feature", Path: dir + "/wt-1", Branch: "feature"},
			{ID: "wt-2", ProjectID: "proj-1", Name: "other", Path: dir + "/wt-2", Branch: "other"},
			{ID: "wt-base", ProjectID: "proj-1", Name: "main", Path: repo, Branch: "main", SessionType: projects.SessionBase},
			{ID: "wt-old", ProjectID: "proj-1", Name: "old", Path: dir + "/wt-old", Branch: "old", ArchivedAt: &archived},
			{ID: "wt-p2", ProjectID: "proj-2", Name: "zeta-feature", Path: dir + "/wt-p2", Branch: "zeta-feature"},
		},
	}
	// LoadProjectsData drops worktrees whose directory is gone.
	for _, w := range data.Worktrees {
		if err := os.MkdirAll(w.Path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := projects.SaveProjectsData(rt, data); err != nil {
		t.Fatal(err)
	}
	return &fixture{rt: rt, project: repo}
}

// addSession persists session metadata for sessionID in worktreeID.
func (f *fixture) addSession(t *testing.T, sessionID, worktreeID string, edit func(*model.SessionMetadata)) {
	t.Helper()
	m := model.NewSessionMetadata(sessionID, worktreeID, "Session "+sessionID, 0)
	if edit != nil {
		edit(&m)
	}
	if err := store.SaveMetadata(f.rt, &m); err != nil {
		t.Fatal(err)
	}
}

// dispatched records the commands a tool ran through dispatch.
type dispatched struct {
	mu    sync.Mutex
	calls []dispatchedCall
}

type dispatchedCall struct {
	Command string
	Args    map[string]any
}

func (d *dispatched) commands() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, c := range d.calls {
		out = append(out, c.Command)
	}
	return out
}

// waitFor waits until command ran n times: background sends outlive the
// tool call, and must finish before the test restores dispatchCommand.
func (d *dispatched) waitFor(t *testing.T, command string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		count := 0
		for _, c := range d.commands() {
			if c == command {
				count++
			}
		}
		if count >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s ran %d times, want %d", command, count, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (d *dispatched) last(command string) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.calls) - 1; i >= 0; i-- {
		if d.calls[i].Command == command {
			return d.calls[i].Args
		}
	}
	return nil
}

// all returns the arguments of every run of command.
func (d *dispatched) all(command string) []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []map[string]any
	for _, c := range d.calls {
		if c.Command == command {
			out = append(out, c.Args)
		}
	}
	return out
}

// fakeDispatch replaces Jean's commands for the test: handlers answers by
// command name; any other command fails like an unregistered one.
func fakeDispatch(t *testing.T, handlers map[string]func(args map[string]any) (any, error)) *dispatched {
	t.Helper()
	rec := &dispatched{}
	prev := dispatchCommand
	dispatchCommand = func(_ context.Context, _ *core.Runtime, name string, raw json.RawMessage) (json.RawMessage, error) {
		var a map[string]any
		_ = decodeJSON(raw, &a)
		rec.mu.Lock()
		rec.calls = append(rec.calls, dispatchedCall{name, a})
		rec.mu.Unlock()
		h, ok := handlers[name]
		if !ok {
			return nil, fmt.Errorf("Unknown command: %s", name)
		}
		v, err := h(a)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	}
	t.Cleanup(func() { dispatchCommand = prev })
	return rec
}

// run calls a tool as the MCP client source would and returns the decoded
// tool result (the JSON inside the text content).
func (f *fixture) run(t *testing.T, source, name string, arguments string) (any, *toolError) {
	t.Helper()
	out, terr := callTool(context.Background(), f.rt, name, json.RawMessage(arguments), source, 0)
	if terr != nil {
		return nil, terr
	}
	text := out.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var v any
	if err := decodeJSON([]byte(text), &v); err != nil {
		t.Fatalf("tool text is not JSON: %v\n%s", err, text)
	}
	return v, nil
}

func (f *fixture) mustRun(t *testing.T, source, name, arguments string) any {
	t.Helper()
	v, terr := f.run(t, source, name, arguments)
	if terr != nil {
		t.Fatalf("%s: %d %s", name, terr.Code, terr.Message)
	}
	return v
}

func (f *fixture) mustFail(t *testing.T, source, name, arguments string) *toolError {
	t.Helper()
	_, terr := f.run(t, source, name, arguments)
	if terr == nil {
		t.Fatalf("%s(%s) succeeded, want an error", name, arguments)
	}
	return terr
}

// resetRateLimits empties the process-wide rate buckets, so tests (and
// -count runs) do not use up each other's budget.
func resetRateLimits() {
	rateMu.Lock()
	rateBuckets = map[string][]time.Time{}
	rateMu.Unlock()
}
