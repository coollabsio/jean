package nativehistory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func dispatch(t *testing.T, rt *core.Runtime, name string, args any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	out, err := core.Dispatch(context.Background(), rt, name, raw)
	return string(out), err
}

func listSessions(t *testing.T, args obj) []Session {
	t.Helper()
	out, err := dispatch(t, newRuntime(t), "list_native_cli_sessions", args)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []Session
	if err := json.Unmarshal([]byte(out), &sessions); err != nil {
		t.Fatal(err)
	}
	return sessions
}

func ids(sessions []Session) string {
	var out []string
	for _, s := range sessions {
		out = append(out, s.ID)
	}
	return strings.Join(out, ",")
}

func TestListClaudeSessionsJSON(t *testing.T) {
	home := fakeHome(t)
	worktree := t.TempDir()
	project := filepath.Join(under(home, claudeProjectsDir), escapeClaudeProjectDir(worktree))
	path := writeJSONL(t, filepath.Join(project, "file-id.jsonl"),
		"not json",
		obj{"type": "user", "isSidechain": true, "sessionId": "abc", "cwd": worktree, "message": obj{"content": "sidechain"}},
		obj{"type": "user", "message": obj{"content": []any{
			obj{"type": "text", "text": "<local-command-caveat>ignore</local-command-caveat>"},
			obj{"type": "text", "text": "Fix the <b>login</b> & signup\nflow"},
		}}})
	setMtime(t, path, 1_700_000_000)
	// Another project's transcript with the same cwd is not scanned.
	writeJSONL(t, filepath.Join(under(home, claudeProjectsDir), "-other", "x.jsonl"), obj{"cwd": worktree, "sessionId": "other"})

	out, err := dispatch(t, newRuntime(t), "list_native_cli_sessions", obj{"worktree_path": worktree + "/", "backend": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`[{"backend":"claude","id":"abc","title":"Fix the <b>login</b> & signup flow","cwd":%q,"updatedAt":1700000000,"resumeArgs":["--resume","abc"],"sourcePath":%q}]`, worktree, path)
	if out != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
}

func TestListCodexSessionsSortsLimitsAndSearches(t *testing.T) {
	home := fakeHome(t)
	worktree := t.TempDir()
	root := under(home, codexSessionsDir)
	for i := range 7 {
		path := writeJSONL(t, filepath.Join(root, "2026", "08", fmt.Sprintf("%02d", i), fmt.Sprintf("rollout-%d.jsonl", i)),
			codexMeta(fmt.Sprintf("s%d", i), worktree, "codex-tui", "cli"), codexUserEvent(fmt.Sprintf("Task number %d", i)))
		setMtime(t, path, int64(1_700_000_000+i))
	}
	writeJSONL(t, filepath.Join(root, "notes.jsonl"), codexMeta("not-rollout", worktree, "codex-tui", "cli"), codexUserEvent("x"))
	writeJSONL(t, filepath.Join(root, "rollout-exec.jsonl"), codexMeta("exec", worktree, "codex_exec", "exec"), codexUserEvent("x"))
	writeJSONL(t, filepath.Join(root, "rollout-elsewhere.jsonl"), codexMeta("elsewhere", "/elsewhere", "codex-tui", "cli"), codexUserEvent("x"))

	if got := ids(listSessions(t, obj{"worktreePath": worktree, "backend": "codex"})); got != "s6,s5,s4,s3,s2" {
		t.Fatalf("default page: %s", got)
	}
	if got := ids(listSessions(t, obj{"worktreePath": worktree, "backend": "codex", "resultLimit": 0})); got != "s6" {
		t.Fatalf("limit 0 clamps to 1: %s", got)
	}
	if got := ids(listSessions(t, obj{"worktreePath": worktree, "backend": "codex", "searchQuery": "  TASK NUMBER "})); got != "s6,s5,s4,s3,s2,s1,s0" {
		t.Fatalf("a query lifts the default limit: %s", got)
	}
	if got := ids(listSessions(t, obj{"worktreePath": worktree, "backend": "codex", "searchQuery": "resume s3"})); got != "s3" {
		t.Fatalf("query matches resume args: %s", got)
	}
}

func TestListIsCachedPerWorktree(t *testing.T) {
	home := fakeHome(t)
	worktree := t.TempDir()
	root := under(home, codexSessionsDir)
	writeJSONL(t, filepath.Join(root, "rollout-a.jsonl"), codexMeta("a", worktree, "codex-tui", "cli"), codexUserEvent("first"))
	if got := ids(listSessions(t, obj{"worktreePath": worktree, "backend": "codex"})); got != "a" {
		t.Fatalf("got %s", got)
	}
	writeJSONL(t, filepath.Join(root, "rollout-b.jsonl"), codexMeta("b", worktree, "codex-tui", "cli"), codexUserEvent("second"))
	if got := ids(listSessions(t, obj{"worktreePath": worktree, "backend": "codex"})); got != "a" {
		t.Fatalf("listing rescanned within the cache TTL: %s", got)
	}
}

func TestCacheCapsToNewestFiveHundred(t *testing.T) {
	var sessions []Session
	for i := 0; i <= maxCacheRows; i++ {
		sessions = append(sessions, Session{ID: fmt.Sprintf("session-%d", i), Title: fmt.Sprintf("task %d", i), UpdatedAt: uint64(maxCacheRows - i)})
	}
	capped := newestFirst(sessions)
	if len(capped) != maxCacheRows {
		t.Fatalf("len %d", len(capped))
	}
	if got := filterSessions(capped, "task 499", maxResults); len(got) != 1 {
		t.Fatalf("row 500: %v", got)
	}
	if got := filterSessions(capped, "task 500", maxResults); len(got) != 0 {
		t.Fatalf("row 501 kept: %v", got)
	}
}

func TestListOpencodeSessions(t *testing.T) {
	home := fakeHome(t)
	worktree := t.TempDir()
	storage := under(home, opencodeStorageDir)
	writeFile(t, filepath.Join(storage, "session", "global", "ses_dir.json"),
		fmt.Sprintf(`{"id":"ses_dir","directory":%q,"title":"With directory","time":{"created":1700000000000,"updated":1700000500999}}`, worktree))
	writeFile(t, filepath.Join(storage, "session", "proj1", "ses_proj.json"),
		`{"id":"ses_proj","title":"From project","time":{"created":1600000000000}}`)
	writeFile(t, filepath.Join(storage, "project", "proj1.json"), fmt.Sprintf(`{"worktree":%q}`, worktree))
	writeFile(t, filepath.Join(storage, "session", "global", "ses_blank.json"),
		fmt.Sprintf(`{"id":"ses_blank","directory":%q,"title":"   "}`, worktree))

	sessions := listSessions(t, obj{"worktreePath": worktree, "backend": "opencode"})
	if ids(sessions) != "ses_dir,ses_proj" {
		t.Fatalf("got %+v", sessions)
	}
	if sessions[0].UpdatedAt != 1700000500 || sessions[1].UpdatedAt != 1600000000 || strings.Join(sessions[1].ResumeArgs, " ") != "--session ses_proj" {
		t.Fatalf("got %+v", sessions)
	}
}

func TestListCursorMergesCLIChatsAndTranscripts(t *testing.T) {
	home := fakeHome(t)
	worktree := t.TempDir()
	root := under(home, cursorDir)
	writeCursorMeta(t, filepath.Join(root, "chats"), "ws", "chat-1", obj{"title": "CLI chat", "updatedAtMs": 1700000000000, "cwd": worktree})
	transcripts := filepath.Join(root, "projects", strings.ToUpper(escapeCursorProjectDir(worktree)), "agent-transcripts")
	writeJSONL(t, filepath.Join(transcripts, "chat-1.jsonl"), obj{"role": "user", "message": obj{"content": "duplicate"}})
	ide := writeJSONL(t, filepath.Join(transcripts, "ide-1.jsonl"), obj{"role": "user", "message": obj{"content": "<user_query>IDE task</user_query>"}})
	setMtime(t, ide, 1_600_000_000)

	sessions := listSessions(t, obj{"worktreePath": worktree, "backend": "cursor"})
	if len(sessions) != 2 || sessions[0].Title != "CLI chat" || sessions[1].Title != "IDE task" || sessions[1].Cwd != worktree {
		t.Fatalf("got %+v", sessions)
	}
}

func TestListAntigravityUsesTheConversationCache(t *testing.T) {
	home := fakeHome(t)
	worktree := t.TempDir()
	cacheFile := under(home, antigravityCacheFile)
	writeFile(t, cacheFile, fmt.Sprintf(`{"/elsewhere":"other","%s/":"conv-1234567890"}`, worktree))
	setMtime(t, cacheFile, 1_700_000_000)

	sessions := listSessions(t, obj{"worktreePath": worktree, "backend": "antigravity"})
	want := Session{Backend: "antigravity", ID: "conv-1234567890", Title: "Antigravity conv-123", Cwd: worktree, UpdatedAt: 1_700_000_000, ResumeArgs: []string{"--conversation", "conv-1234567890"}, SourcePath: cacheFile}
	if len(sessions) != 1 || fmt.Sprint(sessions[0]) != fmt.Sprint(want) {
		t.Fatalf("got %+v", sessions)
	}

	writeFile(t, cacheFile, "{broken")
	_, err := dispatch(t, newRuntime(t), "list_native_cli_sessions", obj{"worktreePath": t.TempDir(), "backend": "antigravity"})
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to parse Antigravity conversation cache: ") {
		t.Fatalf("err %v", err)
	}
}

func TestListPiSessions(t *testing.T) {
	home := fakeHome(t)
	worktree := t.TempDir()
	writeJSONL(t, filepath.Join(under(home, piSessionsDir), "--x--", "a.jsonl"), obj{"type": "session", "id": "pi-1", "cwd": worktree})
	sessions := listSessions(t, obj{"worktreePath": worktree, "backend": "pi"})
	if len(sessions) != 1 || sessions[0].ID != "pi-1" || sessions[0].Title != "PI session" {
		t.Fatalf("got %+v", sessions)
	}
}

func TestListErrors(t *testing.T) {
	fakeHome(t)
	rt := newRuntime(t)
	if out, err := dispatch(t, rt, "list_native_cli_sessions", obj{"worktreePath": "/x", "backend": "commandcode"}); err != nil || out != "[]" {
		t.Fatalf("commandcode: %s %v", out, err)
	}
	if _, err := dispatch(t, rt, "list_native_cli_sessions", obj{"worktreePath": "/x", "backend": "grok"}); err == nil || err.Error() != "Unsupported native CLI history backend: grok" {
		t.Fatalf("err %v", err)
	}
	for name, args := range map[string]obj{
		"worktree_path":     {"backend": "codex"},
		"backend":           {"worktreePath": "/x"},
		"native_session_id": {"sessionId": "s", "backend": "codex"},
	} {
		command := "list_native_cli_sessions"
		if name == "native_session_id" {
			command = "bind_native_cli_session"
		}
		if _, err := dispatch(t, rt, command, args); err == nil || err.Error() != "Missing field: "+name {
			t.Fatalf("%s: err %v", name, err)
		}
	}
}

// Binding and tracking

func saveTerminalSession(t *testing.T, rt *core.Runtime, id string, backend model.Backend, surface string) {
	t.Helper()
	m := model.NewSessionMetadata(id, "worktree-1", "Session", 0)
	m.Backend = backend
	m.PrimarySurface = &surface
	if err := store.SaveMetadata(rt, &m); err != nil {
		t.Fatal(err)
	}
}

func loadSession(t *testing.T, rt *core.Runtime, id string) *model.SessionMetadata {
	t.Helper()
	m, err := store.LoadMetadata(rt, id)
	if err != nil || m == nil {
		t.Fatalf("load %s: %v %v", id, m, err)
	}
	return m
}

type eventLog struct {
	mu     sync.Mutex
	events []string
}

func recordEvents(rt *core.Runtime) *eventLog {
	l := &eventLog{}
	rt.Subscribe(func(event string, payload json.RawMessage) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.events = append(l.events, event+" "+string(payload))
	})
	return l
}

func (l *eventLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.events, "\n")
}

func TestBindStoresTheNativeIDOnTheMatchingField(t *testing.T) {
	rt := newRuntime(t)
	events := recordEvents(rt)
	saveTerminalSession(t, rt, "jean-codex", model.BackendCodex, "terminal")
	saveTerminalSession(t, rt, "jean-pi", model.BackendPi, "terminal")

	if _, err := dispatch(t, rt, "bind_native_cli_session", obj{"session_id": "jean-codex", "backend": "codex", "native_session_id": "thread-1"}); err != nil {
		t.Fatal(err)
	}
	if got := loadSession(t, rt, "jean-codex").CodexThreadID; got == nil || *got != "thread-1" {
		t.Fatalf("codex_thread_id %v", got)
	}
	if _, err := dispatch(t, rt, "bind_native_cli_session", obj{"sessionId": "jean-pi", "backend": "pi", "nativeSessionId": "pi-1"}); err != nil {
		t.Fatal(err)
	}
	if got := loadSession(t, rt, "jean-pi").PiSessionID; got == nil || *got != "pi-1" {
		t.Fatalf("pi_session_id %v", got)
	}
	if got := events.String(); got != "cache:invalidate {\"keys\":[\"sessions\"]}\ncache:invalidate {\"keys\":[\"sessions\"]}" {
		t.Fatalf("events %q", got)
	}
}

func TestBindRejections(t *testing.T) {
	rt := newRuntime(t)
	events := recordEvents(rt)
	saveTerminalSession(t, rt, "jean-codex", model.BackendCodex, "terminal")
	saveTerminalSession(t, rt, "jean-chat", model.BackendCodex, "chat")
	for _, c := range []struct{ session, backend, want string }{
		{"jean-codex", "opencode", "Backend opencode does not match session jean-codex"},
		{"jean-codex", "commandcode", "Backend commandcode does not match session jean-codex"},
		{"jean-chat", "codex", "Session jean-chat is not a terminal session"},
		{"missing", "codex", "Session missing not found"},
		{"../escape", "codex", "Session ../escape not found"},
		{`..\escape`, "codex", `Session ..\escape not found`},
	} {
		_, err := dispatch(t, rt, "bind_native_cli_session", obj{"sessionId": c.session, "backend": c.backend, "nativeSessionId": "n"})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s/%s: err %v, want %q", c.session, c.backend, err, c.want)
		}
	}
	if m := loadSession(t, rt, "jean-codex"); m.CodexThreadID != nil || m.OpencodeSessionID != nil {
		t.Fatalf("rejected bind changed metadata: %+v", m)
	}
	if _, err := os.Stat(filepath.Join(rt.DataDir, "sessions", "escape")); !os.IsNotExist(err) {
		t.Fatalf("traversal id created a directory: %v", err)
	}
	if events.String() != "" {
		t.Fatalf("rejected bind emitted %q", events.String())
	}
}

func TestTrackRejections(t *testing.T) {
	fakeHome(t)
	rt := newRuntime(t)
	saveTerminalSession(t, rt, "jean-codex", model.BackendCodex, "terminal")
	saveTerminalSession(t, rt, "jean-cursor", model.BackendCursor, "terminal")
	saveTerminalSession(t, rt, "jean-chat", model.BackendCodex, "chat")
	for _, c := range []struct{ session, backend, want string }{
		{"jean-codex", "claude", "Native CLI tracking is not supported for backend claude"},
		{"jean-codex", "pi", "Native CLI tracking is not supported for backend pi"},
		{"jean-codex", "opencode", "Backend opencode does not match session jean-codex"},
		{"jean-cursor", "codex", "Backend codex does not match session jean-cursor"},
		{"jean-chat", "codex", "Session jean-chat is not a terminal session"},
		{"missing", "codex", "Session missing not found"},
		{"../../x", "codex", "Session ../../x not found"},
	} {
		_, err := dispatch(t, rt, "track_native_cli_session", obj{"worktreePath": t.TempDir(), "sessionId": c.session, "backend": c.backend})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s/%s: err %v, want %q", c.session, c.backend, err, c.want)
		}
	}
}

func fastPolling(t *testing.T) {
	t.Helper()
	saved := pollDelay
	pollDelay = func(int) time.Duration { return 5 * time.Millisecond }
	t.Cleanup(func() { pollDelay = saved })
}

// waitUntilTrackerStops waits for the session's tracker to finish.
func waitUntilTrackerStops(t *testing.T, sessionID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		trackers.mu.Lock()
		active := trackers.active[sessionID]
		trackers.mu.Unlock()
		if !active {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("tracker still running")
}

func TestTrackBindsTheOneNewCodexSession(t *testing.T) {
	home := fakeHome(t)
	fastPolling(t)
	rt := newRuntime(t)
	worktree := t.TempDir()
	root := under(home, codexSessionsDir)
	saveTerminalSession(t, rt, "jean-track", model.BackendCodex, "terminal")
	writeJSONL(t, filepath.Join(root, "rollout-old.jsonl"), codexMeta("old", worktree, "codex-tui", "cli"), codexUserEvent("x"))

	if _, err := dispatch(t, rt, "track_native_cli_session", obj{"worktreePath": worktree, "sessionId": "jean-track", "backend": "codex"}); err != nil {
		t.Fatal(err)
	}
	// A new session in another worktree or from codex exec is not ours.
	writeJSONL(t, filepath.Join(root, "rollout-other.jsonl"), codexMeta("other", "/elsewhere", "codex-tui", "cli"))
	writeJSONL(t, filepath.Join(root, "rollout-exec.jsonl"), codexMeta("exec", worktree, "codex_exec", "exec"))
	// The session is tracked before its first prompt.
	writeJSONL(t, filepath.Join(root, "rollout-new.jsonl"), codexMeta("new", worktree, "codex-tui", "cli"))
	waitUntilTrackerStops(t, "jean-track")

	if got := loadSession(t, rt, "jean-track").CodexThreadID; got == nil || *got != "new" {
		t.Fatalf("codex_thread_id %v", got)
	}
}

func TestTrackNeverGuessesBetweenTwoNewSessions(t *testing.T) {
	home := fakeHome(t)
	fastPolling(t)
	rt := newRuntime(t)
	worktree := t.TempDir()
	saveTerminalSession(t, rt, "jean-ambiguous", model.BackendCodex, "terminal")

	if _, err := dispatch(t, rt, "track_native_cli_session", obj{"worktreePath": worktree, "sessionId": "jean-ambiguous", "backend": "codex"}); err != nil {
		t.Fatal(err)
	}
	// Both sessions appear in one rename, so no poll sees only one.
	staging := t.TempDir()
	writeJSONL(t, filepath.Join(staging, "day", "rollout-a.jsonl"), codexMeta("a", worktree, "codex-tui", "cli"))
	writeJSONL(t, filepath.Join(staging, "day", "rollout-b.jsonl"), codexMeta("b", worktree, "codex-tui", "cli"))
	if err := os.MkdirAll(filepath.Dir(under(home, codexSessionsDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staging, under(home, codexSessionsDir)); err != nil {
		t.Fatal(err)
	}
	waitUntilTrackerStops(t, "jean-ambiguous")

	if got := loadSession(t, rt, "jean-ambiguous").CodexThreadID; got != nil {
		t.Fatalf("guessed %q", *got)
	}
}

func TestFindNewSession(t *testing.T) {
	known := []string{"existing"}
	if _, state := findNewSession(known, []string{"existing"}); state != newPending {
		t.Fatal("expected pending")
	}
	if id, state := findNewSession(known, []string{"existing", "new-session"}); state != newFound || id != "new-session" {
		t.Fatalf("got %q %v", id, state)
	}
	if _, state := findNewSession(known, []string{"existing", "new-a", "new-b"}); state != newAmbiguous {
		t.Fatal("expected ambiguous")
	}
}
