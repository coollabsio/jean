package autofix

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// End-to-end tests of the scheduler: a temporary data dir, a shell-script
// fake gh, and fake handlers for the commands other packages own (they are
// not linked into this test binary). No network.

type call struct {
	command string
	args    map[string]any
}

// fakes answers the commands Mr. Robot dispatches. Each test sets handlers.
var fakes struct {
	once     sync.Once
	mu       sync.Mutex
	handlers map[string]func(rt *core.Runtime, args map[string]any) (any, error)
	calls    []call
}

var fakeCommandNames = []string{
	"create_worktree", "start_background_investigation", "mark_plan_approved",
	"set_session_backend", "set_session_model", "set_session_provider",
	"broadcast_session_setting", "clear_message_queue", "cancel_chat_message",
}

func installFakes(t *testing.T, handlers map[string]func(rt *core.Runtime, args map[string]any) (any, error)) {
	t.Helper()
	fakes.once.Do(func() {
		for _, name := range fakeCommandNames {
			core.Register(name, func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
				var args map[string]any
				_ = json.Unmarshal(raw, &args)
				fakes.mu.Lock()
				fakes.calls = append(fakes.calls, call{name, args})
				h := fakes.handlers[name]
				fakes.mu.Unlock()
				if h == nil {
					return nil, nil
				}
				return h(rt, args)
			})
		}
	})
	fakes.mu.Lock()
	fakes.handlers = handlers
	fakes.calls = nil
	fakes.mu.Unlock()
}

func callsOf(command string) []map[string]any {
	fakes.mu.Lock()
	defer fakes.mu.Unlock()
	var out []map[string]any
	for _, c := range fakes.calls {
		if c.command == command {
			out = append(out, c.args)
		}
	}
	return out
}

// newTestRuntime makes a data dir whose preferences pin the Jean-managed gh,
// so the fake below runs and never a gh from PATH.
func newTestRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake gh")
	}
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(`{"gh_cli_source":"jean"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return rt
}

// writeFakeGh installs a gh that answers rate_limit, `issue list` with
// issueList, and `issue view` with an open issue titled "Issue <n>".
func writeFakeGh(t *testing.T, rt *core.Runtime, issueList string) {
	t.Helper()
	path := gh.ManagedBinaryPath(rt)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$1 $2" in
"api rate_limit") echo '{"resources":{"core":{"limit":5000,"remaining":5000,"reset":4102444800},"graphql":{"limit":5000,"remaining":5000,"reset":4102444800}}}' ;;
"issue list") echo '` + issueList + `' ;;
"issue view") echo "{\"number\":$3,\"title\":\"Issue $3\",\"body\":\"boom\",\"state\":\"OPEN\",\"labels\":[],\"createdAt\":\"2026-01-01T00:00:00Z\",\"author\":{\"login\":\"a\"},\"url\":\"https://github.com/acme/app/issues/$3\",\"comments\":[]}" ;;
*) echo "unexpected gh $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func saveProjects(t *testing.T, rt *core.Runtime, data *projects.ProjectsData) {
	t.Helper()
	if err := projects.SaveProjectsData(rt, data); err != nil {
		t.Fatal(err)
	}
}

func addSession(t *testing.T, rt *core.Runtime, worktreeID, sessionID string, b model.Backend, edit func(*model.Session)) {
	t.Helper()
	err := store.WithSessionsMut(rt, worktreeID, func(s *model.WorktreeSessions) error {
		session := model.NewSession("Session", uint32(len(s.Sessions)), b)
		session.ID = sessionID
		if edit != nil {
			edit(&session)
		}
		s.Sessions = append(s.Sessions, session)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func hasActivity(s *state, projectID, message string) bool {
	for _, a := range s.status(projectID).Activity {
		if a.Message == message {
			return true
		}
	}
	return false
}

// A scan stops the investigation of a worktree whose issue closed, recovers
// a worktree that never got its investigation, starts the next issue
// (worktree, then investigation), and queues every planning session for
// auto-yolo. Once a plan waits for approval, the yolo start approves it,
// switches the session to the yolo settings and sends the Full access prompt.
func TestScanStartsIssueAndAutoYoloRunsApprovedPlan(t *testing.T) {
	rt := newTestRuntime(t)
	writeFakeGh(t, rt, `[{"number":5,"labels":[{"name":"bug","color":"r"}]},{"number":7,"labels":[{"name":"Bug","color":"r"}]},{"number":8,"labels":[{"name":"bug","color":"r"},{"name":"hold","color":"r"}]}]`)
	settings := testSettings(true)
	settings.MaxParallelWorktrees = 2
	settings.IncludedLabels = []string{"bug"}
	settings.ExcludedLabels = []string{"hold"}
	settings.AutoYoloEnabled = true
	settings.YoloBackend = "codex"
	settings.YoloProvider = str("ignored for codex")
	project := testProject("p", &settings, false)
	project.Path = t.TempDir()
	worktree := func(id string, issue uint32) projects.Worktree {
		w := testWorktree(id, &issue, projects.OriginAutoFix, nil)
		w.ProjectID = "p"
		w.Path = t.TempDir()
		return w
	}
	closed, recovering := worktree("wt-closed", 99), worktree("wt-recover", 5)
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}, Worktrees: []projects.Worktree{closed, recovering}})
	addSession(t, rt, "wt-closed", "sess-closed", model.BackendClaude, nil)
	// The queue lives in the metadata only; session writes do not carry it.
	if err := store.WithExistingMetadataMut(rt, "sess-closed", func(m *model.SessionMetadata) {
		m.QueuedMessages = []model.Value{model.Value(`{}`)}
	}); err != nil {
		t.Fatal(err)
	}

	newWorktreePath := t.TempDir()
	installFakes(t, map[string]func(*core.Runtime, map[string]any) (any, error){
		"create_worktree": func(rt *core.Runtime, args map[string]any) (any, error) {
			issue := uint32(args["issueContext"].(map[string]any)["number"].(float64))
			id := fmt.Sprintf("wt-%d", issue)
			created := projects.Worktree{ID: id, ProjectID: "p", Name: id, Path: newWorktreePath, Branch: id, IssueNumber: &issue}
			// Emitted before create_worktree returns: the waiter must still see it.
			_ = rt.Emit("worktree:created", projects.WorktreeCreatedEvent{Worktree: created})
			return projects.Worktree{ID: id, ProjectID: "p", Name: id, Path: newWorktreePath, Branch: id}, nil
		},
		"start_background_investigation": func(rt *core.Runtime, args map[string]any) (any, error) {
			sessionID := "sess-" + args["worktreeId"].(string)
			addSession(t, rt, args["worktreeId"].(string), sessionID, model.BackendClaude, nil)
			return map[string]string{"sessionId": sessionID, "worktreeId": args["worktreeId"].(string), "status": "investigation_started"}, nil
		},
	})

	s := newState()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.queueYolo(pendingYolo{projectID: "p", worktreeID: "wt-closed", sessionID: "stale"})

	_, enabled := s.scan(ctx, rt)
	if enabled == nil || !*enabled {
		t.Fatal("scan did not see the enabled project")
	}
	waitFor(t, "issue 7 to start", func() bool { return hasActivity(s, "p", "Planning started") })
	waitFor(t, "starting to clear", func() bool { return len(s.status("p").StartingIssues) == 0 })

	st := s.status("p")
	if st.LastScanSummary == nil || *st.LastScanSummary != "3 open issues · 1 next scan candidates" || st.Scanning {
		t.Fatalf("status %+v", st)
	}
	if got := callsOf("clear_message_queue"); len(got) != 1 || got[0]["sessionId"] != "sess-closed" || got[0]["worktreeId"] != "wt-closed" {
		t.Fatalf("clear_message_queue calls %v", got)
	}
	if _, ok := s.pendingYolo("stale"); ok {
		t.Fatal("pending yolo of the closed issue's worktree kept")
	}
	creates := callsOf("create_worktree")
	if len(creates) != 1 || creates[0]["origin"] != "auto_fix" || creates[0]["autoOpenInJean"] != false ||
		creates[0]["projectId"] != "p" || creates[0]["issueContext"].(map[string]any)["title"] != "Issue 7" {
		t.Fatalf("create_worktree calls %v", creates)
	}
	investigations := callsOf("start_background_investigation")
	if len(investigations) != 2 {
		t.Fatalf("investigations %v", investigations)
	}
	byWorktree := map[string]map[string]any{}
	for _, inv := range investigations {
		byWorktree[inv["worktreeId"].(string)] = inv
	}
	for wt, issue := range map[string]string{"wt-recover": "#5", "wt-7": "#7"} {
		inv := byWorktree[wt]
		if inv == nil || inv["model"] != "claude-opus-5-5" || inv["backend"] != "claude" || inv["provider"] != nil ||
			!strings.Contains(inv["message"].(string), "Investigate the loaded GitHub issue ("+issue+")") {
			t.Fatalf("investigation for %s: %v", wt, inv)
		}
	}
	if byWorktree["wt-7"]["worktreePath"] != newWorktreePath {
		t.Fatalf("investigation ran in %v", byWorktree["wt-7"]["worktreePath"])
	}
	for _, id := range []string{"sess-wt-recover", "sess-wt-7"} {
		if _, ok := s.pendingYolo(id); !ok {
			t.Fatalf("%s not queued for yolo", id)
		}
	}

	// The plan of issue 7 now waits for approval.
	err := store.WithSessionsMut(rt, "wt-7", func(ws *model.WorktreeSessions) error {
		session := ws.FindSession("sess-wt-7")
		session.WaitingForInput = true
		session.WaitingForInputType = str("plan")
		session.PendingPlanMessageID = str("msg-1")
		session.StatusOverride = str("review")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sent := make(chan backend.SendRequest, 1)
	backend.SetSender(func(_ context.Context, _ *core.Runtime, req backend.SendRequest) (model.ChatMessage, error) {
		sent <- req
		return model.ChatMessage{}, nil
	})
	t.Cleanup(func() { backend.SetSender(nil) })
	// The issue 7 investigation also started a watcher; either may win.
	s.tryStartYolo(ctx, rt, "sess-wt-7")
	var req backend.SendRequest
	select {
	case req = <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("yolo prompt not sent")
	}
	if req.SessionID != "sess-wt-7" || req.WorktreeID != "wt-7" || req.Message != yoloPrompt ||
		*req.Model != "gpt-6.3-astra" || *req.ExecutionMode != "yolo" || *req.Backend != "codex" ||
		*req.ThinkingLevel != model.ThinkingOff || *req.EffortLevel != model.EffortMedium || req.CustomProfileName != nil {
		t.Fatalf("send %+v", req)
	}
	if got := callsOf("mark_plan_approved"); len(got) != 1 || got[0]["messageId"] != "msg-1" {
		t.Fatalf("mark_plan_approved %v", got)
	}
	for command, want := range map[string]any{"set_session_backend": "codex", "set_session_model": "gpt-6.3-astra", "set_session_provider": nil} {
		got := callsOf(command)
		key := strings.TrimPrefix(command, "set_session_")
		if len(got) != 1 || got[0][key] != want || got[0]["sessionId"] != "sess-wt-7" {
			t.Fatalf("%s %v", command, got)
		}
	}
	if got := callsOf("broadcast_session_setting"); len(got) != 2 || got[0]["key"] != "executionMode" || got[1]["value"] != "false" {
		t.Fatalf("broadcast %v", got)
	}
	metadata, err := store.LoadMetadata(rt, "sess-wt-7")
	if err != nil || metadata == nil {
		t.Fatal(err)
	}
	if metadata.WaitingForInput || metadata.WaitingForInputType != nil || metadata.PendingPlanMessageID != nil ||
		metadata.StatusOverride != nil || metadata.SelectedExecutionMode == nil || *metadata.SelectedExecutionMode != "yolo" {
		t.Fatalf("session state not switched to yolo: %+v", metadata)
	}
	if !hasActivity(s, "p", "Building started") {
		t.Fatal("no Building started activity")
	}
	if _, ok := s.pendingYolo("sess-wt-7"); ok {
		t.Fatal("started session still pending")
	}
}

// A backend quota/auth chat:error in a Mr. Robot worktree switches Mr. Robot
// off for the project, drops its pending yolo starts, and notifies once.
func TestQuotaChatErrorStopsMrRobotOnce(t *testing.T) {
	rt := newTestRuntime(t)
	settings := testSettings(true)
	project := testProject("p", &settings, false)
	project.Path = t.TempDir()
	w := testWorktree("wt-q", u32(3), projects.OriginAutoFix, nil)
	w.ProjectID = "p"
	w.Path = t.TempDir()
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}, Worktrees: []projects.Worktree{w}})
	addSession(t, rt, "wt-q", "sess-q", model.BackendCodex, nil)

	var mu sync.Mutex
	var stopped []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		if event == "auto-fix:stopped" {
			mu.Lock()
			stopped = append(stopped, string(payload))
			mu.Unlock()
		}
	})
	defer unsubscribe()

	s := newState()
	s.queueYolo(pending("p", "sess-q"))
	ctx := context.Background()
	payload := json.RawMessage(`{"session_id":"sess-q","worktree_id":"wt-q","error":"Codex token expired. Run codex to log in again."}`)
	s.onEvent(ctx, rt, "chat:error", payload)
	waitFor(t, "auto-fix:stopped", func() bool { mu.Lock(); defer mu.Unlock(); return len(stopped) == 1 })
	want := `{"projectId":"p","projectName":"p","backend":"codex","error":"Codex token expired. Run codex to log in again."}`
	if stopped[0] != want {
		t.Fatalf("event %s", stopped[0])
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil || data.FindProject("p").AutoFixSettings.Enabled {
		t.Fatalf("Mr. Robot still on (%v)", err)
	}
	if _, ok := s.pendingYolo("sess-q"); ok {
		t.Fatal("pending yolo kept")
	}
	st := s.status("p")
	if st.LastError == nil || st.LastError.Message != "Stopped after a codex quota/auth error: Codex token expired. Run codex to log in again." {
		t.Fatalf("last error %+v", st.LastError)
	}
	waitFor(t, "session activity", func() bool {
		return hasActivity(s, "p", "Session failed: Codex token expired. Run codex to log in again.")
	})

	// Reported again (yolo start path): no second notification.
	s.onEvent(ctx, rt, "chat:error", payload)
	s.onEvent(ctx, rt, "chat:done", json.RawMessage(`{"sessionId":"sess-q"}`))
	waitFor(t, "turn activity", func() bool { return hasActivity(s, "p", "Turn completed") })
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(stopped) != 1 {
		t.Fatalf("notified %d times", len(stopped))
	}
}

// Worktree creation fails with the exact worktree:error text.
func TestCreateWorktreeReturnsTheCreationError(t *testing.T) {
	rt := newTestRuntime(t)
	installFakes(t, map[string]func(*core.Runtime, map[string]any) (any, error){
		"create_worktree": func(rt *core.Runtime, _ map[string]any) (any, error) {
			go func() {
				time.Sleep(20 * time.Millisecond)
				_ = rt.Emit("worktree:error", projects.WorktreeCreateErrorEvent{ID: "other", ProjectID: "p", Error: "not ours"})
				_ = rt.Emit("worktree:error", projects.WorktreeCreateErrorEvent{ID: "wt-1", ProjectID: "p", Error: "git worktree add failed"})
			}()
			return projects.Worktree{ID: "wt-1", ProjectID: "p"}, nil
		},
	})
	_, err := createWorktree(context.Background(), rt, "p", githubIssue(1))
	if err == nil || err.Error() != "git worktree add failed" {
		t.Fatalf("got %v", err)
	}
}

func githubIssue(n uint32) github.IssueContext {
	return github.IssueContext{Number: n, Title: "t", Comments: []github.Comment{}}
}

func TestSavedIntervalAppliesOnNextScanTick(t *testing.T) {
	rt := newCommandRuntime(t)
	writeFakeGh(t, rt, "[]")
	settings := testSettings(true)
	settings.IntervalMinutes = 30
	project := testProject("p", &settings, false)
	project.Path = t.TempDir()
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}})

	robot.scan(t.Context(), rt)
	before := robot.status("p")
	if before.LastScanSummary == nil || *before.NextScanAt != *before.LastScanAt+1800 {
		t.Fatalf("initial scan: %+v", before)
	}
	settings.IntervalMinutes = 2
	args, err := json.Marshal(map[string]any{"projectId": "p", "autoFixSettings": settings})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invoke(t, rt, "update_project_settings", string(args)); err != nil {
		t.Fatal(err)
	}
	robot.scan(t.Context(), rt)
	after := robot.status("p")
	if *after.NextScanAt != *after.LastScanAt+120 {
		t.Fatalf("scan after save: %+v", after)
	}
}
