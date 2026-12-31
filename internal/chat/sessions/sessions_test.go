package sessions

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

type event struct {
	name    string
	payload string
}

type harness struct {
	t      *testing.T
	rt     *core.Runtime
	mu     sync.Mutex
	events []event
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, rt: rt}
	rt.Subscribe(func(name string, payload json.RawMessage) {
		h.mu.Lock()
		h.events = append(h.events, event{name, string(payload)})
		h.mu.Unlock()
	})
	return h
}

// call dispatches a command like a WebSocket client and decodes the result
// into out (when non-nil).
func (h *harness) call(name string, args map[string]any, out any) error {
	h.t.Helper()
	raw, _ := json.Marshal(args)
	res, err := core.Dispatch(context.Background(), h.rt, name, raw)
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(res, out); err != nil {
			h.t.Fatalf("%s: decode %s: %v", name, res, err)
		}
	}
	return nil
}

func (h *harness) mustCall(name string, args map[string]any, out any) {
	h.t.Helper()
	if err := h.call(name, args, out); err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
}

func (h *harness) takeEvents() []event {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.events
	h.events = nil
	return out
}

func wt(extra map[string]any) map[string]any {
	args := map[string]any{"worktreeId": "wt-1", "worktreePath": "/tmp/wt-1"}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

// addRun gives a session one completed run with a run log, so it has a
// message and is soft-deleted (not removed) on close.
func addRun(t *testing.T, rt *core.Runtime, sessionID string) {
	t.Helper()
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		assistant := "assistant-1"
		end := uint64(20)
		m.Runs = append(m.Runs, model.RunEntry{
			RunID: "run-1", UserMessageID: "user-1", UserMessage: "hello",
			StartedAt: 10, EndedAt: &end, Status: model.RunCompleted, AssistantMessageID: &assistant,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := store.SessionDir(rt, sessionID)
	if err := os.WriteFile(filepath.Join(dir, "run-1.jsonl"), []byte(`{"type":"result","result":"hi"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSessionLifecycleThroughCommands(t *testing.T) {
	h := newHarness(t)

	var created model.Session
	h.mustCall("create_session", wt(map[string]any{"backend": "codex"}), &created)
	if created.Backend != model.BackendCodex || created.Name != "Session 2" || created.Order != 1 {
		t.Fatalf("created = %s %q order %d", created.Backend, created.Name, created.Order)
	}
	if got := h.takeEvents(); len(got) != 1 || got[0].payload != `{"keys":["sessions"]}` {
		t.Fatalf("create events = %v", got)
	}

	var sessions model.WorktreeSessions
	h.mustCall("get_sessions", wt(map[string]any{"includeMessageCounts": true}), &sessions)
	if len(sessions.Sessions) != 2 || *sessions.ActiveSessionID != created.ID {
		t.Fatalf("sessions = %d active %v", len(sessions.Sessions), sessions.ActiveSessionID)
	}

	h.mustCall("rename_session", wt(map[string]any{"sessionId": created.ID, "newName": "Mine"}), nil)
	events := h.takeEvents()
	want := []event{
		{"session-renamed", `{"session_id":"` + created.ID + `","worktree_id":"wt-1","old_name":"Session 2","new_name":"Mine"}`},
		{"cache:invalidate", `{"keys":["sessions"]}`},
	}
	if !slices.Equal(events, want) {
		t.Fatalf("rename events = %v", events)
	}

	// A session with messages is soft-deleted; the left neighbor becomes active.
	addRun(t, h.rt, created.ID)
	var active *string
	h.mustCall("close_session", wt(map[string]any{"sessionId": created.ID}), &active)
	if active == nil || *active != sessions.Sessions[0].ID {
		t.Fatalf("active after close = %v", active)
	}
	h.mustCall("get_sessions", wt(nil), &sessions)
	if len(sessions.Sessions) != 1 {
		t.Fatalf("deleted session still listed: %d", len(sessions.Sessions))
	}
	if err := h.call("close_session", wt(map[string]any{"sessionId": created.ID}), nil); err == nil || err.Error() != "Session is already deleted" {
		t.Fatalf("second close = %v", err)
	}

	h.mustCall("restore_session", wt(map[string]any{"sessionId": created.ID}), nil)
	h.mustCall("get_sessions", wt(nil), &sessions)
	if len(sessions.Sessions) != 2 || *sessions.ActiveSessionID != created.ID {
		t.Fatalf("after restore: %d active %v", len(sessions.Sessions), sessions.ActiveSessionID)
	}

	h.mustCall("close_session", wt(map[string]any{"sessionId": created.ID}), nil)
	h.mustCall("restore_session", wt(map[string]any{"sessionId": created.ID, "keepActive": true}), nil)
	h.mustCall("get_sessions", wt(nil), &sessions)
	if len(sessions.Sessions) != 2 || *sessions.ActiveSessionID == created.ID {
		t.Fatalf("after restore with keepActive: %d active %v", len(sessions.Sessions), *sessions.ActiveSessionID)
	}

	// Closing the last live session opens a new one. The deleted session
	// still counts for the "Session N" number.
	h.mustCall("close_session", wt(map[string]any{"sessionId": sessions.Sessions[0].ID}), &active)
	h.mustCall("close_session", wt(map[string]any{"sessionId": created.ID}), &active)
	h.mustCall("get_sessions", wt(nil), &sessions)
	if len(sessions.Sessions) != 1 || sessions.Sessions[0].ID != *active || sessions.Sessions[0].Name != "Session 2" {
		t.Fatalf("after closing all: %+v active %v", sessions.Sessions, *active)
	}
	var all model.AllSessionsResponse
	h.mustCall("list_all_sessions", nil, &all)
}

func TestGetSessionLoadsMessagesAndApprovedPlans(t *testing.T) {
	h := newHarness(t)
	var created model.Session
	h.mustCall("create_session", wt(nil), &created)
	addRun(t, h.rt, created.ID)
	if err := store.WithExistingMetadataMut(h.rt, created.ID, func(m *model.SessionMetadata) {
		m.ApprovedPlanMessageIDs = []string{"assistant-1"}
	}); err != nil {
		t.Fatal(err)
	}

	var got model.Session
	h.mustCall("get_session", wt(map[string]any{"sessionId": created.ID, "limit": 5}), &got)
	if len(got.Messages) != 2 || got.TotalRuns != 1 || !got.Messages[1].PlanApproved {
		t.Fatalf("messages = %+v total %d", got.Messages, got.TotalRuns)
	}
	if got.LastMessageAt == nil {
		t.Fatal("last_message_at not set from messages")
	}

	var older model.LoadedMessages
	h.mustCall("load_older_session_messages", map[string]any{"sessionId": created.ID, "beforeRunIndex": 1, "limit": 5}, &older)
	if len(older.Messages) != 2 || !older.Messages[1].PlanApproved {
		t.Fatalf("older = %+v", older.Messages)
	}

	if err := h.call("get_session", wt(map[string]any{"sessionId": "nope"}), nil); err == nil || err.Error() != "Session not found: nope" {
		t.Fatalf("missing session error = %v", err)
	}
}

func TestMissingFieldErrorsUseSnakeNames(t *testing.T) {
	h := newHarness(t)
	cases := map[string]map[string]any{
		"get_sessions":                {"worktreeId": "wt-1"},
		"set_session_model":           wt(map[string]any{"sessionId": "s"}),
		"rename_session":              wt(map[string]any{"sessionId": "s"}),
		"load_older_session_messages": {"sessionId": "s", "limit": 1},
	}
	want := map[string]string{
		"get_sessions":                "Missing field: worktree_path",
		"set_session_model":           "Missing field: model",
		"rename_session":              "Missing field: new_name",
		"load_older_session_messages": "Missing field: before_run_index",
	}
	for name, args := range cases {
		if err := h.call(name, args, nil); err == nil || err.Error() != want[name] {
			t.Errorf("%s: %v, want %q", name, err, want[name])
		}
	}
	// snake_case keys work too (camelized by core.Dispatch).
	h.mustCall("get_sessions", map[string]any{"worktree_id": "wt-1", "worktree_path": "/p"}, nil)
}

func TestSettingsCommandsAndInvalidation(t *testing.T) {
	h := newHarness(t)
	var created model.Session
	h.mustCall("create_session", wt(nil), &created)
	h.takeEvents()
	id := map[string]any{"sessionId": created.ID}

	h.mustCall("set_session_model", wt(merge(id, map[string]any{"model": "opus"})), nil)
	h.mustCall("set_session_thinking_level", wt(merge(id, map[string]any{"thinkingLevel": "think"})), nil)
	h.mustCall("set_session_effort_level", wt(merge(id, map[string]any{"effortLevel": "high"})), nil)
	h.mustCall("set_session_provider", wt(merge(id, map[string]any{"provider": "work"})), nil)
	h.mustCall("set_session_backend", wt(merge(id, map[string]any{"backend": "nonsense"})), nil)

	invalidations := 0
	for _, e := range h.takeEvents() {
		if e.payload == `{"keys":["session","sessions"]}` {
			invalidations++
		} else {
			t.Errorf("unexpected event %v", e)
		}
	}
	// model, provider, backend invalidate; thinking and effort level do not.
	if invalidations != 3 {
		t.Fatalf("invalidations = %d", invalidations)
	}

	var got model.Session
	h.mustCall("get_session", wt(id), &got)
	if *got.SelectedModel != "opus" || *got.SelectedThinkingLevel != "think" || *got.SelectedEffortLevel != "high" ||
		*got.SelectedProvider != "work" || got.Backend != model.BackendClaude {
		t.Fatalf("settings not saved: %+v", got)
	}
	h.mustCall("set_session_provider", wt(merge(id, map[string]any{"provider": nil})), nil)
	h.mustCall("get_session", wt(id), &got)
	if got.SelectedProvider != nil {
		t.Fatal("null provider did not clear")
	}

	if err := h.call("set_session_devin_location", wt(merge(id, map[string]any{"location": "cloud"})), nil); err == nil ||
		err.Error() != "Location is only available for Devin sessions" {
		t.Fatalf("devin location on claude = %v", err)
	}
	if err := h.call("set_session_model", wt(map[string]any{"sessionId": "gone", "model": "x"}), nil); err == nil ||
		err.Error() != "Session not found: gone" {
		t.Fatalf("missing session = %v", err)
	}
}

func merge(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func TestUpdateSessionStateNullRules(t *testing.T) {
	h := newHarness(t)
	var created model.Session
	h.mustCall("create_session", wt(nil), &created)
	id := map[string]any{"sessionId": created.ID}
	h.takeEvents()

	h.mustCall("update_session_state", wt(merge(id, map[string]any{
		"label":                  map[string]any{"name": "Bug", "color": "red"},
		"planFilePath":           "/plan.md",
		"isReviewing":            true,
		"selectedPermissionMode": "auto",
		"answeredQuestions":      []string{"q1"},
	})), nil)
	events := h.takeEvents()
	if len(events) != 3 || events[0].name != "session:setting-changed" ||
		events[0].payload != `{"key":"permissionMode","session_id":"`+created.ID+`","value":"auto"}` {
		t.Fatalf("events = %v", events)
	}

	var got model.Session
	h.mustCall("get_session", wt(id), &got)
	if got.Label == nil || got.Label.Name != "Bug" || *got.PlanFilePath != "/plan.md" || *got.StatusOverride != "review" ||
		*got.SelectedPermissionMode != "auto" || !slices.Equal(got.AnsweredQuestions, []string{"q1"}) {
		t.Fatalf("state = %+v", got)
	}

	// null clears label and status_override, but planFilePath null reads
	// as absent and leaves the path.
	h.mustCall("update_session_state", wt(merge(id, map[string]any{"label": nil, "statusOverride": nil, "planFilePath": nil})), nil)
	h.mustCall("get_session", wt(id), &got)
	if got.Label != nil || got.StatusOverride != nil || got.IsReviewing || got.PlanFilePath == nil {
		t.Fatalf("after nulls: label %v status %v reviewing %v plan %v", got.Label, got.StatusOverride, got.IsReviewing, got.PlanFilePath)
	}

	for args, want := range map[string]string{
		`{"statusOverride":5}`:              "Invalid status_override: expected string or null",
		`{"statusOverride":"busy"}`:         "Invalid status_override 'busy'. Expected idle, review, completed, or cancelled.",
		`{"selectedPermissionMode":"plan"}`: "Unsupported permission policy: plan",
	} {
		var extra map[string]any
		_ = json.Unmarshal([]byte(args), &extra)
		if err := h.call("update_session_state", wt(merge(id, extra)), nil); err == nil || err.Error() != want {
			t.Errorf("%s: %v", args, err)
		}
	}
	if err := h.call("update_session_state", wt(merge(id, map[string]any{"label": "x"})), nil); err == nil ||
		!strings.HasPrefix(err.Error(), "Invalid label: ") {
		t.Errorf("bad label: %v", err)
	}
	// A session that is gone is skipped without error.
	h.mustCall("update_session_state", wt(map[string]any{"sessionId": "gone", "isReviewing": true}), nil)
}

func TestSummaryAndStatusShapes(t *testing.T) {
	h := newHarness(t)
	var created model.Session
	h.mustCall("create_session", wt(nil), &created)
	addRun(t, h.rt, created.ID)

	var summary map[string]json.RawMessage
	h.mustCall("list_sessions_summary", wt(nil), &summary)
	var items []map[string]json.RawMessage
	_ = json.Unmarshal(summary["sessions"], &items)
	keys := []string{"archivedAt", "backend", "createdAt", "delegatedBy", "id", "lastMessageAt", "lastRunStartedAt", "lastRunStatus",
		"messageCount", "name", "order", "selectedExecutionMode", "selectedModel", "selectedPermissionMode", "selectedProvider",
		"updatedAt", "waitingForInput", "waitingForInputType"}
	if len(items) != 2 || len(items[0]) != len(keys) {
		t.Fatalf("summary = %s", summary["sessions"])
	}
	for _, k := range keys {
		if _, ok := items[1][k]; !ok {
			t.Errorf("summary misses %s", k)
		}
	}

	var status map[string]any
	h.mustCall("get_session_status", map[string]any{"sessionId": created.ID}, &status)
	latest, _ := status["latestRun"].(map[string]any)
	if status["status"] != "idle" || status["worktreeId"] != "wt-1" || latest["runId"] != "run-1" || latest["status"] != "completed" {
		t.Fatalf("status = %v", status)
	}
	for _, id := range []string{"missing", "../escape"} {
		if err := h.call("get_session_status", map[string]any{"sessionId": id}, nil); err == nil || err.Error() != "Unknown sessionId: "+id {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := os.Stat(filepath.Join(h.rt.DataDir, "sessions", "escape")); !os.IsNotExist(err) {
		t.Fatal("a ../ session id created a directory outside sessions/data")
	}

	var debug model.SessionDebugInfo
	h.mustCall("get_session_debug_info", wt(map[string]any{"sessionId": created.ID}), &debug)
	if len(debug.RunLogFiles) != 1 || debug.RunLogFiles[0].UserMessagePreview != "hello" || debug.ManifestFile == nil {
		t.Fatalf("debug = %+v", debug)
	}
}

func TestUnreadSessionsAndLastOpened(t *testing.T) {
	h := newHarness(t)
	writeProjects(t, h.rt)
	var created model.Session
	h.mustCall("create_session", wt(nil), &created)
	addRun(t, h.rt, created.ID)
	if err := store.WithExistingMetadataMut(h.rt, created.ID, func(m *model.SessionMetadata) {}); err != nil {
		t.Fatal(err)
	}

	var count int
	h.mustCall("get_unread_session_count", nil, &count)
	if count != 1 {
		t.Fatalf("unread = %d", count)
	}
	var unread model.AllSessionsResponse
	h.mustCall("list_unread_sessions", nil, &unread)
	if len(unread.Entries) != 1 || unread.Entries[0].ProjectName != "Proj" || unread.Entries[0].Sessions[0].ID != created.ID {
		t.Fatalf("unread = %+v", unread)
	}

	h.takeEvents()
	h.mustCall("set_sessions_last_opened_bulk", map[string]any{"sessionIds": []string{"unknown", "../x", created.ID}}, nil)
	if got := h.takeEvents(); len(got) != 1 {
		t.Fatalf("bulk events = %v", got)
	}
	h.mustCall("get_unread_session_count", nil, &count)
	if count != 0 {
		t.Fatalf("unread after open = %d", count)
	}
	// Unknown sessions are a silent no-op with no invalidation.
	h.mustCall("set_session_last_opened", map[string]any{"sessionId": "unknown"}, nil)
	if got := h.takeEvents(); len(got) != 0 {
		t.Fatalf("unknown last opened events = %v", got)
	}
}

// A sub-session reports to its lead, so its completed run is not unread, also
// when an index from before this rule says so.
func TestUnreadSkipsCompletedSubSessions(t *testing.T) {
	h := newHarness(t)
	writeProjects(t, h.rt)
	var created model.Session
	h.mustCall("create_session", wt(nil), &created)
	addRun(t, h.rt, created.ID)
	update := func(f func(*model.SessionMetadata)) {
		t.Helper()
		if err := store.WithExistingMetadataMut(h.rt, created.ID, f); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(what string, want int) {
		t.Helper()
		var count int
		h.mustCall("get_unread_session_count", nil, &count)
		if count != want {
			t.Fatalf("%s: unread = %d, want %d", what, count, want)
		}
	}
	update(func(m *model.SessionMetadata) {
		m.DelegatedBy = &model.SessionDelegation{OriginSessionID: "lead", OriginWorktreeID: "wt-1"}
	})
	expect("completed", 0)

	if err := store.WithIndexMut(h.rt, "wt-1", func(index *model.WorktreeIndex) error {
		index.FindSession(created.ID).UnreadSummary.HasUnreadActivity = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	expect("old index", 1)
	var unread model.AllSessionsResponse
	h.mustCall("list_unread_sessions", nil, &unread)
	if len(unread.Entries) != 0 {
		t.Fatalf("unread = %+v", unread)
	}
	expect("repaired index", 0)

	update(func(m *model.SessionMetadata) { m.WaitingForInput = true })
	expect("waiting", 1)
	update(func(m *model.SessionMetadata) {
		m.WaitingForInput = false
		m.Runs[len(m.Runs)-1].Status = model.RunCrashed
	})
	expect("crashed", 1)
}

func writeProjects(t *testing.T, rt *core.Runtime) {
	t.Helper()
	dir, _ := json.Marshal(t.TempDir())
	data := `{"projects":[{"id":"p1","name":"Proj","path":` + string(dir) + `,"default_branch":"main","added_at":1,"order":0}],` +
		`"worktrees":[{"id":"wt-1","project_id":"p1","name":"wt","path":` + string(dir) + `,"branch":"wt","created_at":1,"order":0}]}`
	if err := os.WriteFile(filepath.Join(rt.DataDir, "projects.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runStateSession(t *testing.T, rt *core.Runtime, id string, status model.RunStatus, codexThread *string) {
	t.Helper()
	m := model.NewSessionMetadata(id, "wt", "Session", 0)
	build := "build"
	m.Runs = append(m.Runs, model.RunEntry{
		RunID: id + "-run", UserMessageID: id + "-user", UserMessage: "hi", ExecutionMode: &build,
		StartedAt: 10, Status: status, CodexThreadID: codexThread,
	})
	if err := store.SaveMetadata(rt, &m); err != nil {
		t.Fatal(err)
	}
}

func TestGetRunStatesWithoutIDsReturnsOnlyLiveSessionsAfterRepair(t *testing.T) {
	h := newHarness(t)
	thread := "thread-1"
	runStateSession(t, h.rt, "managed", model.RunRunning, nil)
	runStateSession(t, h.rt, "orphaned", model.RunRunning, nil)
	runStateSession(t, h.rt, "resumable", model.RunRunning, &thread)
	runStateSession(t, h.rt, "finished", model.RunCompleted, nil)
	if !registry.RegisterProcess("managed", 1<<31-1) {
		t.Fatal("register")
	}
	states, err := GetRunStates(h.rt, nil)
	registry.CleanupSessionRegistrations("managed")
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(states, func(a, b model.RunState) int { return strings.Compare(a.SessionID, b.SessionID) })
	if len(states) != 2 || states[0].SessionID != "managed" || states[0].Status != model.RunStateRunning ||
		states[1].SessionID != "resumable" || states[1].Status != model.RunStateResumable {
		t.Fatalf("states = %+v", states)
	}
	if *states[0].RunID != "managed-run" || *states[0].StartedAt != 10 || *states[0].ExecutionMode != "build" {
		t.Fatalf("managed = %+v", states[0])
	}

	orphan, _ := store.LoadMetadata(h.rt, "orphaned")
	if orphan.Runs[0].Status != model.RunCrashed || orphan.StatusVersion != 1 {
		t.Fatalf("orphan = %s v%d", orphan.Runs[0].Status, orphan.StatusVersion)
	}
	var explicit []model.RunState
	h.mustCall("get_run_states", map[string]any{"sessionIds": []string{"orphaned", "finished"}}, &explicit)
	if len(explicit) != 2 || explicit[0].Status != model.RunStateError || explicit[0].StatusVersion != 1 || explicit[1].Status != model.RunStateIdle {
		t.Fatalf("explicit = %+v", explicit)
	}
	// Idempotent: a second read repairs nothing further.
	_, _ = GetRunStates(h.rt, nil)
	if orphan, _ := store.LoadMetadata(h.rt, "orphaned"); orphan.StatusVersion != 1 {
		t.Fatalf("second read bumped version to %d", orphan.StatusVersion)
	}
	var none []model.RunState
	h.mustCall("get_run_states", map[string]any{"sessionIds": []string{}}, &none)
	if none == nil || len(none) != 0 {
		t.Fatalf("empty ids = %v", none)
	}
}

func TestRestoreSessionIn(t *testing.T) {
	closed := model.NewSession("Closed", 0, model.BackendClaude)
	at := uint64(123)
	closed.ArchivedAt = &at
	other := model.NewSession("Other", 1, model.BackendClaude)
	sessions := model.WorktreeSessions{Sessions: []model.Session{closed, other}, ActiveSessionID: &other.ID}
	if err := restoreSessionIn(&sessions, closed.ID); err != nil {
		t.Fatal(err)
	}
	if sessions.FindSession(closed.ID).ArchivedAt != nil || *sessions.ActiveSessionID != closed.ID {
		t.Fatal("not restored")
	}
	if err := restoreSessionIn(&sessions, closed.ID); err != nil {
		t.Fatal("repeat should succeed")
	}
	if err := restoreSessionIn(&sessions, "gone"); err == nil || err.Error() != "Session can no longer be restored" {
		t.Fatalf("removed = %v", err)
	}
}

func TestNeighborLiveSessionID(t *testing.T) {
	mk := func(id string, archived bool) model.Session {
		s := model.NewSession(id, 0, model.BackendClaude)
		s.ID = id
		if archived {
			at := uint64(1)
			s.ArchivedAt = &at
		}
		return s
	}
	// s3 (index 2) removed from [s1 s2 s3 s4]: left neighbor wins.
	if got := neighborLiveSessionID([]model.Session{mk("s1", false), mk("s2", false), mk("s4", false)}, 2); *got != "s2" {
		t.Fatalf("got %s", *got)
	}
	// Left side all deleted: fall back right.
	if got := neighborLiveSessionID([]model.Session{mk("s1", true), mk("s2", true), mk("s4", false)}, 2); *got != "s4" {
		t.Fatalf("got %s", *got)
	}
	if got := neighborLiveSessionID([]model.Session{mk("s1", true)}, 1); got != nil {
		t.Fatalf("got %s", *got)
	}
}

func TestUnreadRules(t *testing.T) {
	base := func() model.Session {
		s := model.NewSession("S", 0, model.BackendClaude)
		s.UpdatedAt = 100
		return s
	}
	finished := base()
	completed := model.RunCompleted
	finished.LastRunStatus = &completed
	if !isUnreadSession(&finished) {
		t.Fatal("finished unopened session should be unread")
	}
	opened := uint64(100)
	finished.LastOpenedAt = &opened
	if isUnreadSession(&finished) {
		t.Fatal("opened session should be read")
	}
	waiting := base()
	waiting.WaitingForInput = true
	review := base()
	review.ReviewResults, _ = model.NewValue(map[string]any{"status": "completed"})
	if !isUnreadSession(&waiting) || !isUnreadSession(&review) {
		t.Fatal("waiting and review activity should be unread")
	}
	at := uint64(1)
	waiting.ArchivedAt = &at
	if isUnreadSession(&waiting) {
		t.Fatal("deleted sessions are never unread")
	}

	m := model.NewSessionMetadata("s", "w", "S", 0)
	m.WaitingForInput = true
	q := "question"
	m.WaitingForInputType = &q
	acknowledgeSessionOpened(&m, 10)
	if *m.LastOpenedAt != m.UpdatedAt() || m.ToUnreadSummary().IsUnread() || !m.WaitingForInput {
		t.Fatal("opening a chat session must acknowledge it but keep its question")
	}
	terminal := "terminal"
	m.PrimarySurface = &terminal
	acknowledgeSessionOpened(&m, 10)
	if m.WaitingForInput || m.WaitingForInputType != nil {
		t.Fatal("opening a terminal session clears its attention signal")
	}
}

func TestNativeTerminalResumeIDs(t *testing.T) {
	h := newHarness(t)
	for b, field := range map[string]func(*model.Session) *string{
		"claude":   func(s *model.Session) *string { return s.ClaudeSessionID },
		"codex":    func(s *model.Session) *string { return s.CodexThreadID },
		"opencode": func(s *model.Session) *string { return s.OpencodeSessionID },
		"muse":     func(s *model.Session) *string { return s.MuseSessionID },
	} {
		var s model.Session
		h.mustCall("create_session", wt(map[string]any{"backend": b, "primarySurface": "terminal", "nativeSessionId": "native-" + b}), &s)
		if got := field(&s); got == nil || *got != "native-"+b || s.SelectedModel != nil {
			t.Errorf("%s: resume id %v model %v", b, got, s.SelectedModel)
		}
	}
	if err := h.call("create_session", wt(map[string]any{"nativeSessionId": "x"}), nil); err == nil ||
		err.Error() != "Native session IDs are only valid for terminal sessions" {
		t.Fatalf("chat native id = %v", err)
	}
}

func TestInheritedDefaultModels(t *testing.T) {
	h := newHarness(t)
	work := "work"
	prefs := preferences.AppPreferences{SelectedCodexModel: "provider-only-model", DefaultCodexProvider: &work, SelectedModel: "claude-sonnet-4-6[1m]", SelectedCommandcodeModel: "  "}
	// No Codex backend is registered in this package: the preference stands.
	if got := backend.ResolveDefaultModelForBackend(context.Background(), h.rt, model.BackendCodex, &prefs); got == nil || *got != "provider-only-model" {
		t.Fatalf("codex = %v", got)
	}
	if got := backend.ResolveDefaultModelForBackend(context.Background(), h.rt, model.BackendClaude, &prefs); got == nil || *got != "claude-sonnet-4-6[1m]" {
		t.Fatalf("claude = %v", got)
	}
	if got := backend.DefaultModelForBackend(model.BackendCommandcode, &prefs); got != nil {
		t.Fatalf("blank commandcode = %v", *got)
	}
}

func TestParseMCPListOutput(t *testing.T) {
	out := "Checking MCP server health...\n\n" +
		"notion: https://mcp.notion.com/mcp (HTTP) - ! Needs authentication\n" +
		"filesystem: /usr/bin/fs-server (STDIO) - connected\n" +
		"broken: http://localhost:9999 (HTTP) - ! Could not connect\n" +
		"my-disabled: /usr/bin/disabled (STDIO) - disabled\n" +
		"claude.ai Gmail: https://gmailmcp.googleapis.com/mcp/v1 - ✔ Connected\n" +
		"plugin:tools:search: npx -y search-mcp - ✘ Failed to connect"
	got := parseMCPListOutput(out)
	want := map[string]mcp.HealthStatus{
		"notion": mcp.NeedsAuthentication, "filesystem": mcp.Connected, "broken": mcp.CouldNotConnect,
		"my-disabled": mcp.Disabled, "claude.ai Gmail": mcp.Connected, "plugin:tools:search": mcp.CouldNotConnect,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %s, want %s", k, got[k], v)
		}
	}
	if len(parseMCPListOutput("")) != 0 {
		t.Fatal("empty output")
	}
}

func TestParseCodexMCPListJSON(t *testing.T) {
	got := parseCodexMCPListJSON(`[
		{"name":"login", "enabled":true, "auth_status":"not_logged_in"},
		{"name":"oauth", "enabled":true, "auth_status":"o_auth"},
		{"name":"token", "enabled":true, "auth_status":"bearer_token"},
		{"name":"off", "enabled":false, "auth_status":"not_logged_in"},
		{"name":"stdio", "enabled":true, "auth_status":"unsupported"},
		{"name":"unknown", "enabled":true, "auth_status":"unknown"},
		{"name":"legacy", "status":"connected"}, 7]`)
	want := map[string]mcp.HealthStatus{
		"login": mcp.NeedsAuthentication, "oauth": mcp.Authenticated, "token": mcp.Authenticated, "off": mcp.Disabled,
		"stdio": mcp.Unknown, "unknown": mcp.Unknown, "legacy": mcp.Connected,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %s, want %s", k, got[k], v)
		}
	}
}

func TestCheckMCPHealthCodexWithFakeCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script CLI")
	}
	h := newHarness(t)
	binary := codex.BinaryPath(h.rt)
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nif [ \"$1\" = mcp ]; then echo '[{\"name\":\"docs\",\"enabled\":true,\"auth_status\":\"o_auth\"}]'; exit 0; fi\nexit 0\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var result mcp.HealthResult
	h.mustCall("check_mcp_health", map[string]any{"backend": "codex", "worktreePath": t.TempDir()}, &result)
	if len(result.Statuses) != 1 || result.Statuses["docs"] != mcp.Authenticated {
		t.Fatalf("statuses = %v", result.Statuses)
	}

	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho boom >&2\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.call("check_mcp_health", map[string]any{"backend": "codex"}, nil); err == nil || err.Error() != "codex mcp list failed: boom\n" {
		t.Fatalf("failing CLI = %v", err)
	}
}

func TestGetMCPServersAndConfiguredHealth(t *testing.T) {
	h := newHarness(t)
	wtDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wtDir, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".cursor", "mcp.json"), []byte(`{"mcpServers":{"fs":{"command":"fs"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var servers []mcp.ServerInfo
	h.mustCall("get_mcp_servers", map[string]any{"backend": "cursor", "worktreePath": wtDir}, &servers)
	if len(servers) != 1 || servers[0].Name != "fs" || servers[0].Backend != "cursor" {
		t.Fatalf("servers = %+v", servers)
	}
	var none []mcp.ServerInfo
	h.mustCall("get_mcp_servers", map[string]any{"backend": "kimi"}, &none)
	if none == nil {
		t.Fatal("no servers must encode as []")
	}
	var result mcp.HealthResult
	h.mustCall("check_mcp_health", map[string]any{"backend": "muse"}, &result)
	if result.Statuses == nil {
		t.Fatal("statuses must be an object")
	}
}

func TestRegistersEveryOwnedCommand(t *testing.T) {
	owned := strings.Fields(`get_sessions list_sessions_summary get_session get_session_status get_run_states
		list_all_sessions list_unread_sessions get_unread_session_count load_older_session_messages create_session
		rename_session close_session restore_session reorder_sessions set_active_session set_session_last_opened
		set_sessions_last_opened_bulk set_session_backend set_session_provider set_session_model
		set_session_thinking_level set_session_effort_level set_session_devin_config set_session_devin_location
		update_session_state broadcast_session_setting get_session_debug_info get_mcp_servers check_mcp_health`)
	registered := core.Commands()
	for _, name := range owned {
		if !slices.Contains(registered, name) {
			t.Errorf("%s is not registered", name)
		}
	}
	if len(owned) != 29 {
		t.Fatalf("owned = %d", len(owned))
	}
}

// A client that missed a live request must not write it away; it still owns
// the after-turn Claude denials.
func TestUpdateSessionStateKeepsLiveRequests(t *testing.T) {
	h := newHarness(t)
	var created model.Session
	h.mustCall("create_session", wt(nil), &created)
	rpc := uint64(9)
	if err := store.WithExistingMetadataMut(h.rt, created.ID, func(m *model.SessionMetadata) {
		m.Runs = append(m.Runs, model.RunEntry{RunID: "r", Status: model.RunRunning})
		m.PendingPermissionDenials = []model.PermissionDenial{{ToolName: "Edit", ToolUseID: "live", RPCID: &rpc}}
		m.PendingCodexCommandApprovalRequests = []model.CodexCommandApprovalRequest{{RPCID: 1}}
		m.PendingOpencodePermissionRequests = []model.OpenCodePermissionRequest{{RequestID: "per_1"}}
	}); err != nil {
		t.Fatal(err)
	}
	h.mustCall("update_session_state", wt(map[string]any{
		"sessionId":                           created.ID,
		"pendingPermissionDenials":            []map[string]any{{"tool_name": "Bash", "tool_use_id": "after-turn", "tool_input": map[string]any{}}},
		"pendingCodexCommandApprovalRequests": []any{},
		"pendingOpencodePermissionRequests":   []any{},
	}), nil)
	var got model.Session
	h.mustCall("get_session", wt(map[string]any{"sessionId": created.ID}), &got)
	ids := []string{}
	for _, d := range got.PendingPermissionDenials {
		ids = append(ids, d.ToolUseID)
	}
	if !slices.Equal(ids, []string{"after-turn", "live"}) || len(got.PendingCodexCommandApprovalRequests) != 1 || len(got.PendingOpencodePermissionRequests) != 1 {
		t.Fatalf("denials %v, codex %v, opencode %v", ids, got.PendingCodexCommandApprovalRequests, got.PendingOpencodePermissionRequests)
	}
}

func TestOnlyAChangedModeSwitchesAutoApprove(t *testing.T) {
	h := newHarness(t)
	var s model.Session
	h.mustCall("create_session", map[string]any{"worktreeId": "wt-1", "worktreePath": "/tmp/wt"}, &s)
	t.Cleanup(func() { registry.SetYoloAutoApprove(s.ID, false) })
	save := func(mode string) {
		h.mustCall("update_session_state", map[string]any{"worktreeId": "wt-1", "worktreePath": "/tmp/wt", "sessionId": s.ID, "selectedExecutionMode": mode}, nil)
	}
	save("build")
	save("yolo")
	if !registry.IsYoloAutoApprove(s.ID) {
		t.Fatal("a switch to yolo must auto-approve")
	}
	// A turn capped below the saved mode starts; the client then re-sends
	// the unchanged mode with other UI state.
	registry.SetYoloAutoApprove(s.ID, false)
	save("yolo")
	if registry.IsYoloAutoApprove(s.ID) {
		t.Fatal("an unchanged mode raised auto-approve")
	}
	save("build")
	save("yolo")
	if !registry.IsYoloAutoApprove(s.ID) {
		t.Fatal("a new switch to yolo must auto-approve")
	}
}
