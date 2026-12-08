package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

type fakeInitChat struct {
	sessions  map[string][]model.Session // by worktree id
	runStates []model.RunState
	limits    []uint32
	mu        sync.Mutex
}

func (f *fakeInitChat) StartupScanFinished(context.Context, *core.Runtime) error { return nil }

func (f *fakeInitChat) WorktreeSessions(_ context.Context, _ *core.Runtime, worktreeID, _ string) (model.WorktreeSessions, error) {
	return model.WorktreeSessions{WorktreeID: worktreeID, Sessions: f.sessions[worktreeID], Version: 2}, nil
}

func (f *fakeInitChat) Session(_ context.Context, _ *core.Runtime, worktreeID, _, sessionID string, limit uint32) (model.Session, error) {
	f.mu.Lock()
	f.limits = append(f.limits, limit)
	f.mu.Unlock()
	for _, s := range f.sessions[worktreeID] {
		if s.ID == sessionID {
			return s, nil
		}
	}
	return model.Session{}, errors.New("Session not found")
}

func (f *fakeInitChat) RunStates(context.Context, *core.Runtime) ([]model.RunState, error) {
	return f.runStates, nil
}

const testClientID = "11111111-1111-4111-8111-111111111111"

func seedInitData(t *testing.T, rt *core.Runtime) {
	t.Helper()
	base := t.TempDir()
	data := &projects.ProjectsData{
		Projects: []projects.Project{{ID: "p1", Name: "p1", Path: filepath.Join(base, "p1")}},
		Worktrees: []projects.Worktree{
			{ID: "w1", ProjectID: "p1", Name: "w1", Path: filepath.Join(base, "w1")},
			{ID: "w2", ProjectID: "p1", Name: "w2", Path: filepath.Join(base, "w2")},
		},
	}
	for _, wt := range data.Worktrees {
		if err := os.MkdirAll(wt.Path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := projects.SaveProjectsData(rt, data); err != nil {
		t.Fatal(err)
	}
	ui := preferences.DefaultUIState()
	project := "p1"
	ui.ActiveProjectID = &project
	ui.ActiveSessionIDs = map[string]string{"w1": "s-gone", "w2": "s2", "w-other": "x"}
	if err := preferences.SaveUIState(rt, testClientID, ui); err != nil {
		t.Fatal(err)
	}
}

func getInit(t *testing.T, srv *Server, query string) map[string]json.RawMessage {
	t.Helper()
	res, err := http.Get(srv.URL() + "/api/init?token=secret&" + query)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("init = %d %s", res.StatusCode, body)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func keysOf(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestInitScopesToSelectedProjectAndRepairsStaleActiveSessions(t *testing.T) {
	srv := startTestServer(t)
	rt := srv.rt
	seedInitData(t, rt)
	archived := uint64(1)
	chat := &fakeInitChat{
		sessions: map[string][]model.Session{
			"w1": {{ID: "s-arch", ArchivedAt: &archived}, {ID: "s-ok"}},
			"w2": {{ID: "s2"}},
		},
		runStates: []model.RunState{{SessionID: "s2", WorktreeID: "w2", Status: model.RunStateRunning, ActivelyManaged: true}},
	}
	SetInitChat(chat)
	t.Cleanup(func() { SetInitChat(nil) })

	_ = rt.Emit("chat:chunk", map[string]string{"session_id": "s2", "content": "a"})
	_ = rt.Emit("chat:chunk", map[string]string{"session_id": "other", "content": "x"})
	_ = rt.Emit("chat:chunk", map[string]string{"session_id": "s2", "content": "b"})
	var invalidated []string
	unsub := rt.Subscribe(func(event string, payload json.RawMessage) {
		if event == "cache:invalidate" {
			invalidated = append(invalidated, string(payload))
		}
	})
	defer unsub()

	out := getInit(t, srv, "client_id="+testClientID)

	if got := keysOf(t, out["worktreesByProject"]); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Errorf("worktreesByProject keys = %v", got)
	}
	if got := keysOf(t, out["sessionsByWorktree"]); !reflect.DeepEqual(got, []string{"w1", "w2"}) {
		t.Errorf("sessionsByWorktree keys = %v", got)
	}
	if got := keysOf(t, out["activeSessions"]); !reflect.DeepEqual(got, []string{"s-ok", "s2"}) {
		t.Errorf("activeSessions keys = %v", got)
	}
	var ui preferences.UIState
	_ = json.Unmarshal(out["uiState"], &ui)
	want := map[string]string{"w1": "s-ok", "w2": "s2", "w-other": "x"}
	if !reflect.DeepEqual(ui.ActiveSessionIDs, want) {
		t.Errorf("uiState.active_session_ids = %v", ui.ActiveSessionIDs)
	}
	saved, _ := preferences.LoadUIState(rt, testClientID)
	if !reflect.DeepEqual(saved.ActiveSessionIDs, want) {
		t.Errorf("persisted active_session_ids = %v", saved.ActiveSessionIDs)
	}
	if !reflect.DeepEqual(invalidated, []string{`{"keys":["ui-state"]}`}) {
		t.Errorf("cache invalidations = %v", invalidated)
	}
	for _, limit := range chat.limits {
		if limit != 50 {
			t.Errorf("session window = %d, want 50", limit)
		}
	}

	var replay []struct {
		Event   string            `json:"event"`
		Seq     uint64            `json:"seq"`
		Payload map[string]string `json:"payload"`
	}
	if err := json.Unmarshal(out["replayEvents"], &replay); err != nil {
		t.Fatal(err)
	}
	if len(replay) != 2 || replay[0].Payload["content"] != "a" || replay[1].Payload["content"] != "b" || replay[0].Seq >= replay[1].Seq {
		t.Errorf("replayEvents = %+v", replay)
	}
	for _, key := range []string{"projects", "preferences", "appDataDir", "webBuildId", "appVersion", "serverPlatform", "nativeOpenAllowed", "runStates"} {
		if _, ok := out[key]; !ok {
			t.Errorf("missing key %s", key)
		}
	}
}

func TestInitWithoutChatLeavesSessionsToLazyLoad(t *testing.T) {
	srv := startTestServer(t)
	seedInitData(t, srv.rt)
	out := getInit(t, srv, "client_id="+testClientID)
	for _, key := range []string{"sessionsByWorktree", "activeSessions", "replayEvents"} {
		if _, ok := out[key]; ok {
			t.Errorf("unexpected key %s", key)
		}
	}
	if string(out["runStates"]) != "[]" {
		t.Errorf("runStates = %s", out["runStates"])
	}
	var ui preferences.UIState
	_ = json.Unmarshal(out["uiState"], &ui)
	if ui.ActiveSessionIDs["w1"] != "s-gone" {
		t.Errorf("active sessions changed without chat data: %v", ui.ActiveSessionIDs)
	}

	// A browser selection that is not a project scopes nothing.
	out = getInit(t, srv, "client_id="+testClientID+"&selected_project=missing")
	if _, ok := out["worktreesByProject"]; ok {
		t.Error("worktreesByProject for an unknown project")
	}
}

func TestSelectedProjectIDForInit(t *testing.T) {
	disk := "disk-project"
	empty := ""
	ui := &preferences.UIState{ActiveProjectID: &disk}
	if got := selectedProjectIDForInit("browser-project", ui); got != "browser-project" {
		t.Errorf("browser selection: %s", got)
	}
	if got := selectedProjectIDForInit("", ui); got != "disk-project" {
		t.Errorf("fallback: %s", got)
	}
	if got := selectedProjectIDForInit("", &preferences.UIState{ActiveProjectID: &empty}); got != "" {
		t.Errorf("empty: %s", got)
	}
}
