package background

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
	"github.com/coollabsio/jean/internal/server"
)

// fastTiming polls fast enough for tests; remote and sweep intervals stay
// long so only triggers start them.
var fastTiming = timing{
	gitPoll:           time.Hour,
	minLocalDebounce:  time.Hour,
	changeCheck:       20 * time.Millisecond,
	remotePoll:        time.Hour,
	remoteTick:        20 * time.Millisecond,
	gitSweep:          time.Hour,
	prSweep:           time.Hour,
	usagePoll:         time.Hour,
	cleanupPoll:       time.Hour,
	wakeupPoll:        20 * time.Millisecond,
	postPushFirst:     time.Millisecond,
	postPushRetry:     time.Millisecond,
	postPushMaxChecks: 4,
}

func worktree(id string) projects.ActiveWorktreeInfo {
	return projects.ActiveWorktreeInfo{WorktreeID: id, WorktreePath: "/tmp/" + id, BaseBranch: "main"}
}

func ptr[T any](v T) *T { return &v }

func targetIDs(m *Manager) []string {
	var ids []string
	for _, t := range m.targets() {
		ids = append(ids, t.WorktreeID)
	}
	return ids
}

// takeRequests consumes the (local, remote) immediate poll requests.
func takeRequests(m *Manager) (bool, bool) {
	return m.immediateLocal.Swap(false), m.immediateRemote.Swap(false)
}

func newTestManager() *Manager { return newManager(fastTiming, defaultPollers) }

func TestPollsBeforeAnyClientReportsFocus(t *testing.T) {
	if !newTestManager().isFocused.Load() {
		t.Fatal("not polling before any focus report")
	}
}

func TestOneFocusedClientKeepsPollingWhileAnotherBlurs(t *testing.T) {
	m := newTestManager()
	m.SetClientFocus(nativeClient, true)
	m.SetClientFocus("ws:1", false)
	if !m.isFocused.Load() {
		t.Fatal("paused while native is focused")
	}
	m.SetClientFocus(nativeClient, false)
	if m.isFocused.Load() {
		t.Fatal("still polling with every client blurred")
	}
}

func TestDisconnectingLastFocusedClientPausesPolling(t *testing.T) {
	m := newTestManager()
	m.SetClientFocus(nativeClient, false)
	m.SetClientFocus("ws:7", true)
	m.RemoveClient("ws:7")
	if m.isFocused.Load() {
		t.Fatal("still polling after the focused client left")
	}
}

func TestRegainingFocusRequestsImmediatePoll(t *testing.T) {
	m := newTestManager()
	m.SetClientFocus("ws:1", false)
	info := worktree("wt")
	info.PRNumber, info.PRURL = ptr(uint32(3)), ptr("https://github.com/o/r/pull/3")
	m.SetActiveWorktree("ws:2", &info)
	takeRequests(m)

	m.SetClientFocus("ws:2", true)
	if l, r := takeRequests(m); !l || !r {
		t.Fatalf("requests = %v, %v; want both", l, r)
	}
	m.SetClientFocus(nativeClient, true)
	if l, r := takeRequests(m); l || r {
		t.Fatalf("requests = %v, %v; want none", l, r)
	}
}

func TestFocusDebounceSkipsRecentlyPolledWorktree(t *testing.T) {
	m := newTestManager()
	m.SetClientFocus("ws:1", false)
	info := worktree("wt")
	m.SetActiveWorktree("ws:1", &info)
	m.lastLocal["wt"], m.lastRemote["wt"] = time.Now(), time.Now()
	takeRequests(m)

	m.SetClientFocus("ws:1", true)
	if l, r := takeRequests(m); l || r {
		t.Fatalf("requests = %v, %v; want none inside the debounce", l, r)
	}
}

func TestClientTargets(t *testing.T) {
	desktop, phone := worktree("desktop"), worktree("phone")
	cases := []struct {
		name  string
		setup func(m *Manager)
		want  []string
	}{
		{"each client's worktree", func(m *Manager) {
			m.SetActiveWorktree(nativeClient, &desktop)
			m.SetActiveWorktree("ws:1", &phone)
		}, []string{"desktop", "phone"}},
		{"blurred client skipped", func(m *Manager) {
			m.SetActiveWorktree(nativeClient, &desktop)
			m.SetActiveWorktree("ws:1", &phone)
			m.SetClientFocus(nativeClient, true)
			m.SetClientFocus("ws:1", false)
		}, []string{"desktop"}},
		{"removed client dropped", func(m *Manager) {
			m.SetActiveWorktree(nativeClient, &desktop)
			m.SetActiveWorktree("ws:1", &phone)
			m.RemoveClient("ws:1")
			m.SetClientFocus(nativeClient, true)
			m.SetClientFocus("ws:1", true)
		}, []string{"desktop"}},
		{"cleared worktree", func(m *Manager) {
			m.SetActiveWorktree("ws:1", &phone)
			m.SetActiveWorktree("ws:1", nil)
		}, nil},
		{"shared worktree once", func(m *Manager) {
			m.SetActiveWorktree(nativeClient, &desktop)
			m.SetActiveWorktree("ws:1", &desktop)
		}, []string{"desktop"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newTestManager()
			c.setup(m)
			if got := targetIDs(m); !slices.Equal(got, c.want) {
				t.Fatalf("targets = %v, want %v", got, c.want)
			}
		})
	}
}

func TestSweepsSkipFastPolledWorktrees(t *testing.T) {
	all := []projects.ActiveWorktreeInfo{worktree("desktop"), worktree("phone"), worktree("other")}
	got := sweepCandidates(all, all[:2])
	if len(got) != 1 || got[0].WorktreeID != "other" {
		t.Fatalf("sweep candidates = %v", got)
	}
}

func TestForEachBoundedProcessesEveryItemOnceWithinCap(t *testing.T) {
	var mu sync.Mutex
	var seen []int
	var running, maxRunning atomic.Int64
	items := make([]int, 40)
	for i := range items {
		items[i] = i
	}
	forEachBounded(items, 3, func(i int) {
		n := running.Add(1)
		for {
			cur := maxRunning.Load()
			if n <= cur || maxRunning.CompareAndSwap(cur, n) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		mu.Lock()
		seen = append(seen, i)
		mu.Unlock()
		running.Add(-1)
	})
	slices.Sort(seen)
	if !slices.Equal(seen, items) || maxRunning.Load() != 3 {
		t.Fatalf("seen %d items, max running %d", len(seen), maxRunning.Load())
	}
}

// ---------------------------------------------------------------------------
// Loops against a real repository and runtime
// ---------------------------------------------------------------------------

type event struct {
	name    string
	payload json.RawMessage
}

// harness runs a manager on a runtime and records its events.
type harness struct {
	rt     *core.Runtime
	m      *Manager
	events chan event
}

func newHarness(t *testing.T, p pollers) *harness {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{rt: rt, m: newManager(fastTiming, p), events: make(chan event, 256)}
	unsubscribe := rt.Subscribe(func(name string, payload json.RawMessage) {
		select {
		case h.events <- event{name, payload}:
		default:
		}
	})
	h.m.start(rt)
	t.Cleanup(func() {
		h.m.stop()
		h.m.jobs.Wait()
		unsubscribe()
	})
	return h
}

// next waits for the next event named name.
func (h *harness) next(t *testing.T, name string) json.RawMessage {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-h.events:
			if e.name == name {
				return e.payload
			}
		case <-deadline:
			t.Fatalf("no %s event", name)
		}
	}
}

// none asserts no event named name arrives within d.
func (h *harness) none(t *testing.T, name string, d time.Duration) {
	t.Helper()
	deadline := time.After(d)
	for {
		select {
		case e := <-h.events:
			if e.name == name {
				t.Fatalf("unexpected %s: %s", name, e.payload)
			}
		case <-deadline:
			return
		}
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func commitFile(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "-m", name)
}

func tempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	commitFile(t, dir, "a.txt")
	return dir
}

func noPR(*core.Runtime, string, uint32, string, string) (github.PRStatus, error) {
	panic("unexpected PR status call")
}

func gitPollers() pollers {
	p := defaultPollers
	p.prStatus = noPR
	p.refreshUsage = func(context.Context, *core.Runtime) {}
	return p
}

type gitStatus struct {
	WorktreeID    string `json:"worktree_id"`
	CurrentBranch string `json:"current_branch"`
	AheadCount    uint32 `json:"ahead_count"`
	UnpushedCount uint32 `json:"unpushed_count"`
}

func TestActiveWorktreeEmitsGitStatusAndRefreshesOnCommit(t *testing.T) {
	repo := tempRepo(t)
	git(t, repo, "checkout", "-q", "-b", "feature")
	h := newHarness(t, gitPollers())

	h.m.SetActiveWorktree(nativeClient, &projects.ActiveWorktreeInfo{WorktreeID: "wt", WorktreePath: repo, BaseBranch: "main"})
	var s gitStatus
	if err := json.Unmarshal(h.next(t, "git:status-update"), &s); err != nil {
		t.Fatal(err)
	}
	if s.WorktreeID != "wt" || s.CurrentBranch != "feature" || s.UnpushedCount != 0 {
		t.Fatalf("status = %+v", s)
	}

	// A commit changes the git files; the change check picks it up. (The
	// first status may refresh the index once, which also counts as a change.)
	commitFile(t, repo, "b.txt")
	for s.UnpushedCount != 1 {
		if err := json.Unmarshal(h.next(t, "git:status-update"), &s); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackgroundWorktreeRefreshesOnlyAfterItChanges(t *testing.T) {
	repo := tempRepo(t)
	h := newHarness(t, gitPollers())
	h.m.lastGitSweep = time.Now() // only the change check may emit
	h.m.SetAllWorktrees([]projects.ActiveWorktreeInfo{{WorktreeID: "bg", WorktreePath: repo, BaseBranch: "main"}})

	h.none(t, "git:status-update", 150*time.Millisecond) // baseline only
	commitFile(t, repo, "b.txt")
	var s gitStatus
	if err := json.Unmarshal(h.next(t, "git:status-update"), &s); err != nil || s.WorktreeID != "bg" {
		t.Fatalf("status = %+v, %v", s, err)
	}
}

// countingPollers count status and PR calls and never touch git.
type countingPollers struct {
	status, pr atomic.Int64
	merged     bool
}

func (c *countingPollers) pollers() pollers {
	return pollers{
		fingerprint: func(string) projects.LocalChangeFingerprint { return projects.LocalChangeFingerprint{} },
		branchStatus: func(info projects.ActiveWorktreeInfo) (*projects.GitBranchStatus, error) {
			c.status.Add(1)
			return &projects.GitBranchStatus{WorktreeID: info.WorktreeID}, nil
		},
		fetchRemotes: func(projects.ActiveWorktreeInfo) bool { return false },
		prStatus: func(_ *core.Runtime, _ string, n uint32, url, id string) (github.PRStatus, error) {
			c.pr.Add(1)
			display := github.DisplayOpen
			if c.merged {
				display = github.DisplayMerged
			}
			return github.PRStatus{WorktreeID: id, PRNumber: n, PRURL: url, DisplayStatus: display}, nil
		},
		refreshUsage: func(context.Context, *core.Runtime) {},
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestBlurredAppDoesNotPollUntilRefocused(t *testing.T) {
	var c countingPollers
	h := newHarness(t, c.pollers())
	h.m.SetClientFocus(nativeClient, false)
	h.m.SetActiveWorktree(nativeClient, ptr(worktree("wt")))
	h.m.TriggerImmediatePoll()
	h.m.TriggerImmediateRemotePoll()

	time.Sleep(150 * time.Millisecond)
	if n := c.status.Load(); n != 0 {
		t.Fatalf("%d status polls while blurred", n)
	}

	h.m.SetClientFocus(nativeClient, true)
	eventually(t, "status poll after refocus", func() bool { return c.status.Load() == 1 })
	h.next(t, "git:status-update")
}

func TestImmediatePollTriggersBypassIntervals(t *testing.T) {
	var c countingPollers
	h := newHarness(t, c.pollers())
	info := worktree("wt")
	info.PRNumber, info.PRURL = ptr(uint32(9)), ptr("https://github.com/o/r/pull/9")
	h.m.SetActiveWorktree(nativeClient, &info)
	eventually(t, "first local poll", func() bool { return c.status.Load() == 1 })
	eventually(t, "first remote poll", func() bool { return c.pr.Load() == 1 })

	// Intervals are an hour: only triggers poll again.
	time.Sleep(100 * time.Millisecond)
	if c.status.Load() != 1 || c.pr.Load() != 1 {
		t.Fatalf("polled without a trigger: status %d, pr %d", c.status.Load(), c.pr.Load())
	}
	h.m.TriggerImmediatePoll()
	eventually(t, "triggered local poll", func() bool { return c.status.Load() == 2 })
	h.m.TriggerImmediateRemotePoll()
	eventually(t, "triggered remote poll", func() bool { return c.pr.Load() == 2 })
	var pr github.PRStatus
	if err := json.Unmarshal(h.next(t, "pr:status-update"), &pr); err != nil || pr.PRNumber != 9 || pr.WorktreeID != "wt" {
		t.Fatalf("pr status = %+v, %v", pr, err)
	}
}

func TestMergedPRRunsCleanupHook(t *testing.T) {
	c := countingPollers{merged: true}
	cleaned := make(chan string, 1)
	SetMergedPRCleanup(func(_ *core.Runtime, id string, n uint32) error {
		cleaned <- id
		return nil
	})
	t.Cleanup(func() { hooks.mergedPRCleanup.Store(nil) })

	h := newHarness(t, c.pollers())
	h.m.refreshPRStatusAfterPush(h.rt, "wt", "/tmp/wt", 4, "https://github.com/o/r/pull/4")
	h.next(t, "pr:status-update")
	select {
	case id := <-cleaned:
		if id != "wt" {
			t.Fatalf("cleaned %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("merged PR cleanup hook not called")
	}
}

func TestPostPushRetriesWhileMergeableUnknown(t *testing.T) {
	var calls atomic.Int64
	p := (&countingPollers{}).pollers()
	p.prStatus = func(_ *core.Runtime, _ string, n uint32, url, id string) (github.PRStatus, error) {
		mergeable := github.Unknown
		if calls.Add(1) == 3 {
			mergeable = github.Mergeable
		}
		return github.PRStatus{WorktreeID: id, PRNumber: n, PRURL: url, DisplayStatus: github.DisplayOpen, Mergeable: &mergeable}, nil
	}
	h := newHarness(t, p)
	h.m.refreshPRStatusAfterPush(h.rt, "wt", "/tmp/wt", 4, "u")
	h.m.jobs.Wait()
	if calls.Load() != 3 {
		t.Fatalf("checked %d times, want 3 (stop once mergeable is known)", calls.Load())
	}
}

func TestPeriodicJobsRunInstalledHooks(t *testing.T) {
	var fired atomic.Int64
	SetWakeupFirer(func(*core.Runtime) { fired.Add(1) })
	t.Cleanup(func() { hooks.wakeupFirer.Store(nil) })

	h := newHarness(t, (&countingPollers{}).pollers())
	h.m.SetClientFocus(nativeClient, false) // wakeups fire whatever the focus
	eventually(t, "two wakeup ticks", func() bool { return fired.Load() >= 2 })
}

// ---------------------------------------------------------------------------
// Commands
// ---------------------------------------------------------------------------

// withManager points the commands at a fresh, unstarted manager.
func withManager(t *testing.T) (*core.Runtime, *Manager) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prev := manager
	manager = newTestManager()
	t.Cleanup(func() { manager = prev })
	return rt, manager
}

func dispatch(ctx context.Context, rt *core.Runtime, name string, args any) error {
	raw, _ := json.Marshal(args)
	_, err := core.Dispatch(ctx, rt, name, raw)
	return err
}

func TestCommandErrors(t *testing.T) {
	rt, _ := withManager(t)
	cases := []struct {
		cmd  string
		args any
		want string
	}{
		{"set_app_focus_state", map[string]any{}, "Missing field: focused"},
		{"set_all_worktrees_for_polling", map[string]any{}, "Missing field: worktrees"},
		{"set_pr_worktrees_for_polling", map[string]any{}, "Missing field: worktrees"},
		{"set_all_worktrees_for_polling", map[string]any{"worktrees": []any{map[string]any{"worktreeId": "a", "worktreePath": "/a"}}},
			"Invalid field 'worktrees': missing field `baseBranch`"},
		{"set_pr_worktrees_for_polling", map[string]any{"worktrees": []any{map[string]any{"worktreeId": "a", "worktreePath": "/a", "baseBranch": "main", "prNumber": 1}}},
			"Invalid field 'worktrees': missing field `prUrl`"},
	}
	for _, c := range cases {
		err := dispatch(context.Background(), rt, c.cmd, c.args)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s %v: err = %v, want %q", c.cmd, c.args, err, c.want)
		}
	}
}

func TestTriggerCommandsRequestPolls(t *testing.T) {
	rt, m := withManager(t)
	if err := dispatch(context.Background(), rt, "trigger_immediate_git_poll", nil); err != nil {
		t.Fatal(err)
	}
	if l, r := takeRequests(m); !l || r {
		t.Fatalf("git trigger requests = %v, %v", l, r)
	}
	if err := dispatch(context.Background(), rt, "trigger_immediate_remote_poll", nil); err != nil {
		t.Fatal(err)
	}
	if l, r := takeRequests(m); l || !r {
		t.Fatalf("remote trigger requests = %v, %v", l, r)
	}
}

func TestCommandsUpdatePerClientState(t *testing.T) {
	rt, m := withManager(t)
	wsCtx := core.WithClient(context.Background(), "ws:3")
	native := core.WithClient(context.Background(), "native")

	if err := dispatch(native, rt, "set_app_focus_state", map[string]any{"focused": false}); err != nil {
		t.Fatal(err)
	}
	if err := dispatch(wsCtx, rt, "set_app_focus_state", map[string]any{"focused": true}); err != nil {
		t.Fatal(err)
	}
	// snake_case keys reach the handler camelCased, as Rust's field() accepted both.
	if err := dispatch(wsCtx, rt, "set_active_worktree_for_polling", map[string]any{
		"worktree_id": "phone", "worktree_path": "/tmp/phone", "base_branch": "main", "pr_number": 5, "prUrl": "u",
	}); err != nil {
		t.Fatal(err)
	}
	targets := m.targets()
	if len(targets) != 1 || targets[0].WorktreeID != "phone" || *targets[0].PRNumber != 5 || *targets[0].PRURL != "u" {
		t.Fatalf("targets = %+v", targets)
	}

	// Missing path clears the selection.
	if err := dispatch(native, rt, "set_active_worktree_for_polling", map[string]any{"worktreeId": "desktop"}); err != nil {
		t.Fatal(err)
	}
	if got := targetIDs(m); !slices.Equal(got, []string{"phone"}) {
		t.Fatalf("targets = %v", got)
	}
}

func TestClosedWebSocketForgetsItsClient(t *testing.T) {
	rt, m := withManager(t)
	srv, err := server.Start(rt, server.Config{Host: "127.0.0.1", Token: "secret", TokenRequired: true, DistDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Shutdown(context.Background()) })
	if err := dispatch(core.WithClient(context.Background(), "native"), rt, "set_app_focus_state", map[string]any{"focused": false}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, strings.Replace(srv.URL(), "http://", "ws://", 1)+"/ws?token=secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, msg := range []string{
		`{"type":"invoke","id":"0","command":"set_app_focus_state","args":{"focused":true}}`,
		`{"type":"invoke","id":"1","command":"set_active_worktree_for_polling","args":{"worktreeId":"phone","worktreePath":"/tmp/phone","baseBranch":"main"}}`,
	} {
		if err := conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			var r struct{ Type, ID string }
			if json.Unmarshal(data, &r) == nil && r.Type == "response" && r.ID == strconv.Itoa(i) {
				break
			}
		}
	}
	if !m.isFocused.Load() || !slices.Equal(targetIDs(m), []string{"phone"}) {
		t.Fatalf("before close: focused %v targets %v", m.isFocused.Load(), targetIDs(m))
	}

	// Closing the connection forgets its focus and worktree.
	conn.Close(websocket.StatusNormalClosure, "")
	eventually(t, "client removal", func() bool { return !m.isFocused.Load() })
	if got := targetIDs(m); got != nil {
		t.Fatalf("targets after disconnect = %v", got)
	}
}

func TestWorktreeListsUseStatusContextAndSkipServerProjects(t *testing.T) {
	rt, m := withManager(t)
	repoW1, boxW2 := t.TempDir(), t.TempDir() // projects data drops worktrees whose path is gone
	data := map[string]any{
		"projects": []any{
			map[string]any{"id": "p1", "name": "app", "path": "/repo", "default_branch": "main", "order": 0},
			map[string]any{"id": "p2", "name": "box", "path": "/box", "default_branch": "main", "order": 1,
				"server": map[string]any{"host": "h"}},
		},
		"worktrees": []any{
			map[string]any{"id": "w1", "project_id": "p1", "name": "w1", "path": repoW1, "branch": "f", "created_at": 0, "order": 0,
				"base_remote": "fork", "pr_push_remote": "me", "pr_push_branch": "pb"},
			map[string]any{"id": "w2", "project_id": "p2", "name": "w2", "path": boxW2, "branch": "f", "created_at": 0, "order": 0},
		},
	}
	raw, _ := json.Marshal(data)
	path, err := projects.ProjectsPath(rt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if !projects.IsServerWorktree(rt, "w2") {
		t.Fatal("fixture: w2 is not a server worktree")
	}

	all := []any{
		map[string]any{"worktreeId": "w1", "worktreePath": repoW1, "baseBranch": "main"},
		map[string]any{"worktreeId": "w2", "worktreePath": boxW2, "baseBranch": "main"},
	}
	if err := dispatch(context.Background(), rt, "set_all_worktrees_for_polling", map[string]any{"worktrees": all}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	got := m.allWorktrees
	m.mu.Unlock()
	if len(got) != 1 || got[0].WorktreeID != "w1" || *got[0].BaseRemote != "fork" || *got[0].PRPushRemote != "me" || *got[0].PRPushBranch != "pb" {
		t.Fatalf("all worktrees = %+v", got)
	}

	prs := []any{map[string]any{"worktreeId": "w1", "worktreePath": repoW1, "baseBranch": "main", "prNumber": 7, "prUrl": "u"}}
	if err := dispatch(context.Background(), rt, "set_pr_worktrees_for_polling", map[string]any{"worktrees": prs}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	gotPR := m.prWorktrees
	m.mu.Unlock()
	if len(gotPR) != 1 || *gotPR[0].PRNumber != 7 || *gotPR[0].BaseRemote != "fork" {
		t.Fatalf("pr worktrees = %+v", gotPR)
	}

	// A server project's worktree is never fast-polled.
	if err := dispatch(context.Background(), rt, "set_active_worktree_for_polling", map[string]any{
		"worktreeId": "w2", "worktreePath": boxW2, "baseBranch": "main",
	}); err != nil {
		t.Fatal(err)
	}
	if got := targetIDs(m); got != nil {
		t.Fatalf("server worktree fast-polled: %v", got)
	}
}
