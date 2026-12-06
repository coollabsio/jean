package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	clientA = "11111111-1111-4111-8111-111111111111"
	clientB = "22222222-2222-4222-8222-222222222222"
)

func loadUI(t *testing.T, rt *core.Runtime, clientID string) UIState {
	t.Helper()
	var s UIState
	mustDecode(t, mustDispatch(t, rt, "load_ui_state", map[string]any{"clientId": clientID}), &s)
	return s
}

func saveUI(t *testing.T, rt *core.Runtime, clientID string, s UIState) {
	t.Helper()
	mustDispatch(t, rt, "save_ui_state", map[string]any{"clientId": clientID, "uiState": s})
}

func writeUIFile(t *testing.T, path string, s UIState) {
	t.Helper()
	data, err := marshalPretty(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readSharedUI(t *testing.T, rt *core.Runtime) UIState {
	t.Helper()
	var s UIState
	mustDecode(t, readFile(t, filepath.Join(rt.DataDir, "ui-state.json")), &s)
	return s
}

func uiWith(f func(*UIState)) UIState {
	s := DefaultUIState()
	f(&s)
	return s
}

func pins(t *testing.T, out []byte) string {
	t.Helper()
	var ids []string
	mustDecode(t, out, &ids)
	if ids == nil {
		t.Fatalf("pins encoded as %s, want an array", out)
	}
	return strings.Join(ids, ",")
}

func TestReadsStateSavedWithRemovedDockSettings(t *testing.T) {
	rt := newRuntime(t)
	path := filepath.Join(rt.DataDir, "ui-clients", clientA+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{
		"active_worktree_id": "worktree-1",
		"modal_terminal_open": { "worktree-1": true },
		"modal_terminal_dock_mode": "right",
		"modal_terminal_pinned": true,
		"modal_terminal_width": 480,
		"browser_side_pane_open": { "worktree-1": true },
		"browser_bottom_panel_height": 390
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := loadUI(t, rt, clientA)
	if s.ActiveWorktreeID == nil || *s.ActiveWorktreeID != "worktree-1" || !s.ModalTerminalOpen["worktree-1"] {
		t.Fatalf("state = %+v", s)
	}
}

func TestSetPinnedAppendsOnceAndRemoves(t *testing.T) {
	rt := newRuntime(t)
	events := recordEvents(t, rt)
	writeUIFile(t, filepath.Join(rt.DataDir, "ui-state.json"), uiWith(func(s *UIState) {
		s.ActiveWorktreeID = ptr("worktree-1")
		s.PinnedRecentSessionIDs = []string{"a"}
	}))
	for _, step := range []struct {
		id     string
		pinned bool
		want   string
	}{
		{"b", true, "a,b"}, {"b", true, "a,b"}, {"a", false, "b"}, {"a", false, "b"},
	} {
		out := mustDispatch(t, rt, "set_recent_session_pinned", map[string]any{"sessionId": step.id, "pinned": step.pinned})
		if got := pins(t, out); got != step.want {
			t.Fatalf("pin %s=%v: pins %q, want %q", step.id, step.pinned, got, step.want)
		}
	}
	if got := len(events()); got != 2 {
		t.Fatalf("%d invalidations, want 2 (one per change)", got)
	}
	if got := pins(t, mustDispatch(t, rt, "get_pinned_recent_session_ids", nil)); got != "b" {
		t.Fatalf("stored pins %q", got)
	}
	if s := readSharedUI(t, rt); *s.ActiveWorktreeID != "worktree-1" {
		t.Fatal("pinning dropped other shared state")
	}
}

func TestSetPinnedWorksWithoutExistingFile(t *testing.T) {
	rt := newRuntime(t)
	shared := filepath.Join(rt.DataDir, "ui-state.json")
	if got := pins(t, mustDispatch(t, rt, "set_recent_session_pinned", map[string]any{"sessionId": "a", "pinned": false})); got != "" {
		t.Fatalf("pins %q", got)
	}
	if platform.Exists(shared) {
		t.Fatal("a no-op unpin created ui-state.json")
	}
	if got := pins(t, mustDispatch(t, rt, "get_pinned_recent_session_ids", nil)); got != "" {
		t.Fatalf("pins %q", got)
	}
	if got := pins(t, mustDispatch(t, rt, "set_recent_session_pinned", map[string]any{"session_id": "a", "pinned": true})); got != "a" {
		t.Fatalf("pins %q", got)
	}
	if got := readSharedUI(t, rt).PinnedRecentSessionIDs; len(got) != 1 || got[0] != "a" {
		t.Fatalf("stored %v", got)
	}
}

func TestSetPinnedRejectsBadInputAndKeepsCorruptFile(t *testing.T) {
	rt := newRuntime(t)
	wantError(t, rt, "set_recent_session_pinned", map[string]any{"sessionId": "  ", "pinned": true}, "Session ID is required")
	wantError(t, rt, "set_recent_session_pinned", map[string]any{"pinned": true}, "Missing field: session_id")
	wantError(t, rt, "set_recent_session_pinned", map[string]any{"sessionId": "a"}, "Missing field: pinned")

	shared := filepath.Join(rt.DataDir, "ui-state.json")
	if err := os.WriteFile(shared, []byte("{ not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := dispatch(t, rt, "set_recent_session_pinned", map[string]any{"sessionId": "a", "pinned": true}); err == nil ||
		!strings.HasPrefix(err.Error(), "Failed to parse UI state: ") {
		t.Fatalf("err = %v", err)
	}
	if got := string(readFile(t, shared)); got != "{ not json" {
		t.Fatalf("corrupt file was rewritten: %q", got)
	}
}

func TestClientsKeepIndependentNavigationAndSharePins(t *testing.T) {
	rt := newRuntime(t)
	events := recordEvents(t, rt)
	writeUIFile(t, filepath.Join(rt.DataDir, "ui-state.json"), uiWith(func(s *UIState) {
		s.PinnedRecentSessionIDs = []string{"shared-pin"}
		s.ActiveWorktreeID = ptr("legacy-worktree")
	}))
	saveUI(t, rt, clientA, uiWith(func(s *UIState) {
		s.ActiveWorktreeID = ptr("worktree-a")
		s.ActiveProjectID = ptr("project-a")
		s.InputDrafts = map[string]string{"session-a": "draft-a"}
		s.ProjectCanvasSettings = map[string]ProjectCanvasSettings{
			"project-a": {PinnedLabels: []LabelData{{Name: "Important", Color: "#ef4444", Pinned: true}}},
		}
		s.PinnedRecentSessionIDs = []string{"stale-pin"}
	}))
	if got := events(); len(got) != 1 || got[0][0] != "ui-state" {
		t.Fatalf("events = %v", got)
	}

	fresh := loadUI(t, rt, "33333333-3333-4333-8333-333333333333")
	if fresh.ActiveWorktreeID != nil || len(fresh.InputDrafts) != 0 ||
		strings.Join(fresh.PinnedRecentSessionIDs, ",") != "shared-pin" ||
		fresh.ProjectCanvasSettings["project-a"].PinnedLabels[0].Name != "Important" {
		t.Fatalf("fresh client = %+v", fresh)
	}

	saveUI(t, rt, clientB, uiWith(func(s *UIState) {
		s.ActiveWorktreeID = ptr("worktree-b")
		s.InputDrafts = map[string]string{"session-b": "draft-b"}
		s.ProjectCanvasSettings = fresh.ProjectCanvasSettings
	}))
	a, b := loadUI(t, rt, clientA), loadUI(t, rt, clientB)
	if *a.ActiveWorktreeID != "worktree-a" || *a.ActiveProjectID != "project-a" || a.InputDrafts["session-a"] != "draft-a" {
		t.Fatalf("client A = %+v", a)
	}
	if *b.ActiveWorktreeID != "worktree-b" || b.InputDrafts["session-a"] != "" {
		t.Fatalf("client B = %+v", b)
	}
	if strings.Join(a.PinnedRecentSessionIDs, ",") != "shared-pin" || strings.Join(b.PinnedRecentSessionIDs, ",") != "shared-pin" {
		t.Fatal("pins are not shared")
	}
	shared := readSharedUI(t, rt)
	if *shared.ActiveWorktreeID != "legacy-worktree" || strings.Join(shared.PinnedRecentSessionIDs, ",") != "shared-pin" {
		t.Fatalf("shared = %+v", shared)
	}
}

func TestNativeClientClaimsLegacyNavigationOnce(t *testing.T) {
	rt := newRuntime(t)
	writeUIFile(t, filepath.Join(rt.DataDir, "ui-state.json"), uiWith(func(s *UIState) {
		s.ActiveWorktreeID = ptr("desktop-worktree")
		s.ActiveProjectID = ptr("desktop-project")
		s.ActiveSessionIDs = map[string]string{"desktop-worktree": "desktop-session"}
		s.InputDrafts = map[string]string{"desktop-session": "keep me"}
		s.PinnedRecentSessionIDs = []string{"pin"}
	}))

	browser := loadUI(t, rt, clientB)
	if browser.ActiveWorktreeID != nil || len(browser.InputDrafts) != 0 || strings.Join(browser.PinnedRecentSessionIDs, ",") != "pin" {
		t.Fatalf("browser = %+v", browser)
	}

	var nativeID string
	mustDecode(t, mustDispatch(t, rt, "get_native_client_id", nil), &nativeID)
	if _, err := canonicalClientID(nativeID); err != nil {
		t.Fatalf("native id %q is not a canonical UUID", nativeID)
	}
	native := loadUI(t, rt, nativeID)
	if *native.ActiveWorktreeID != "desktop-worktree" || *native.ActiveProjectID != "desktop-project" ||
		native.InputDrafts["desktop-session"] != "keep me" || strings.Join(native.PinnedRecentSessionIDs, ",") != "pin" {
		t.Fatalf("native = %+v", native)
	}
	shared := readSharedUI(t, rt)
	if shared.ActiveWorktreeID != nil || len(shared.ActiveSessionIDs) != 0 || len(shared.InputDrafts) != 0 ||
		strings.Join(shared.PinnedRecentSessionIDs, ",") != "pin" {
		t.Fatalf("shared after claim = %+v", shared)
	}

	saveUI(t, rt, clientB, uiWith(func(s *UIState) { s.ActiveWorktreeID = ptr("phone-worktree") }))
	var again string
	mustDecode(t, mustDispatch(t, rt, "get_native_client_id", nil), &again)
	if again != nativeID {
		t.Fatal("a second startup must keep the same native client")
	}
	if got := *loadUI(t, rt, nativeID).ActiveWorktreeID; got != "desktop-worktree" {
		t.Fatalf("native after restart = %s", got)
	}
	if got := *loadUI(t, rt, clientB).ActiveWorktreeID; got != "phone-worktree" {
		t.Fatalf("browser after restart = %s", got)
	}
	if readSharedUI(t, rt).ActiveWorktreeID != nil {
		t.Fatal("legacy navigation came back to the shared file")
	}
}

func TestInvalidClientIDsAreRejected(t *testing.T) {
	rt := newRuntime(t)
	for _, id := range []string{
		"../ui-state", "not-a-uuid", "", "00000000-0000-0000-0000-000000000000", "UUID",
		"11111111-1111-4111-8111-11111111111A", "{11111111-1111-4111-8111-111111111111}",
	} {
		wantError(t, rt, "save_ui_state", map[string]any{"clientId": id, "uiState": DefaultUIState()}, InvalidClientID)
		wantError(t, rt, "load_ui_state", map[string]any{"clientId": id}, InvalidClientID)
	}
	if platform.Exists(filepath.Join(rt.DataDir, "ui-clients")) {
		t.Fatal("an invalid id created ui-clients/")
	}
	wantError(t, rt, "save_ui_state", map[string]any{"clientId": clientA}, "Missing field: ui_state")
	wantError(t, rt, "save_ui_state", map[string]any{"uiState": DefaultUIState()}, "Missing field: client_id")
	wantError(t, rt, "load_ui_state", nil, "Missing field: client_id")
	if s := loadUI(t, rt, " "+clientA+"\n"); s.Version != 1 {
		t.Fatal("a padded canonical id was rejected")
	}
}

func TestLoadUIStateForInitIgnoresMissingOrInvalidClient(t *testing.T) {
	rt := newRuntime(t)
	writeUIFile(t, filepath.Join(rt.DataDir, "ui-state.json"), uiWith(func(s *UIState) {
		s.ActiveWorktreeID = ptr("someone-else")
		s.PinnedRecentSessionIDs = []string{"pin"}
	}))
	for _, id := range []*string{nil, ptr(" "), ptr("not-a-uuid")} {
		s, err := LoadUIStateForInit(rt, id)
		if err != nil || s.ActiveWorktreeID != nil || strings.Join(s.PinnedRecentSessionIDs, ",") != "pin" {
			t.Fatalf("id %v: state %+v err %v", id, s, err)
		}
	}
}

func TestAggregatedTerminalsUnionClientsAndDropSessionConflicts(t *testing.T) {
	rt := newRuntime(t)
	term := func(id string) TerminalInstancePersisted {
		return TerminalInstancePersisted{ID: id, Command: ptr("bun run dev"), Label: "dev", Kind: ptr("panel")}
	}
	saveUI(t, rt, clientA, uiWith(func(s *UIState) {
		s.TerminalInstances = map[string][]TerminalInstancePersisted{"wt": {term("term-a"), term("shared-term")}}
		s.ActiveSessionIDs = map[string]string{"wt": "session-a", "other": "only-a"}
	}))
	saveUI(t, rt, clientB, uiWith(func(s *UIState) {
		s.TerminalInstances = map[string][]TerminalInstancePersisted{"wt": {term("term-b"), term("shared-term")}}
		s.ActiveSessionIDs = map[string]string{"wt": "session-b", "other": "only-a"}
	}))
	snap, err := AggregatedTerminalSnapshot(rt)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, term := range snap.TerminalInstances["wt"] {
		ids = append(ids, term.ID)
	}
	sort.Strings(ids)
	if strings.Join(ids, ",") != "shared-term,term-a,term-b" {
		t.Fatalf("terminals %v", ids)
	}
	if _, ok := snap.ActiveSessionIDs["wt"]; ok || snap.ActiveSessionIDs["other"] != "only-a" {
		t.Fatalf("sessions %v", snap.ActiveSessionIDs)
	}
}

func TestUIStateFileFormatRoundTrips(t *testing.T) {
	rt := newRuntime(t)
	in := readFile(t, "testdata/decode/ui_full.json")
	var s UIState
	mustDecode(t, in, &s)
	s.PinnedRecentSessionIDs = []string{"stale-pin"} // pins live only in ui-state.json
	saveUI(t, rt, clientA, s)
	raw := readFile(t, filepath.Join(rt.DataDir, "ui-clients", clientA+".json"))
	var back map[string]json.RawMessage
	mustDecode(t, raw, &back)
	if string(back["pinned_recent_session_ids"]) != "[]" || !strings.Contains(string(raw), "\n  \"version\": 3") {
		t.Fatalf("client file:\n%s", raw)
	}
	if strings.HasSuffix(string(raw), "\n") {
		t.Fatal("ui state files have no trailing newline in Rust")
	}
}
