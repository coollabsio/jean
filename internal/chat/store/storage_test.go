package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func runningRun(runID string) model.RunEntry {
	return model.RunEntry{
		RunID:         runID,
		UserMessageID: runID + "-user",
		UserMessage:   "hi",
		StartedAt:     1,
		Status:        model.RunRunning,
	}
}

func mustLoad(t *testing.T, rt *core.Runtime, sessionID string) *model.SessionMetadata {
	t.Helper()
	m, err := LoadMetadata(rt, sessionID)
	if err != nil || m == nil {
		t.Fatalf("load %s: %v (nil=%v)", sessionID, err, m == nil)
	}
	return m
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestStatusVersionBumpsOnEveryPersistedTransitionAndSurvivesReload(t *testing.T) {
	rt := newRuntime(t)
	// Create through the index so the session-sync path below finds it.
	must(t, WithSessionsMut(rt, "wt", func(s *model.WorktreeSessions) error {
		session := model.NewSession("Session", 1, model.BackendClaude)
		session.ID = "s1"
		s.Sessions = append(s.Sessions, session)
		return nil
	}))
	version := func() uint64 { return mustLoad(t, rt, "s1").StatusVersion }
	if v := version(); v != 0 {
		t.Fatalf("new session version = %d", v)
	}

	// start_run shape: a running run appended.
	must(t, WithExistingMetadataMut(rt, "s1", func(m *model.SessionMetadata) { m.Runs = append(m.Runs, runningRun("r1")) }))
	if v := version(); v != 1 {
		t.Fatalf("after start = %d", v)
	}
	// An unrelated edit does not bump.
	must(t, WithExistingMetadataMut(rt, "s1", func(m *model.SessionMetadata) { m.Name = "Renamed" }))
	if v := version(); v != 1 {
		t.Fatalf("after rename = %d", v)
	}
	// complete / cancel / crash shape.
	must(t, WithExistingMetadataMut(rt, "s1", func(m *model.SessionMetadata) {
		m.Runs[0].Status = model.RunCompleted
		m.Runs[0].AssistantMessageID = core.Ptr("a1")
	}))
	if v := version(); v != 2 {
		t.Fatalf("after complete = %d", v)
	}
	// Waiting flag through load-then-save.
	cp := mustLoad(t, rt, "s1")
	cp.WaitingForInput = true
	must(t, SaveMetadata(rt, cp))
	if v := version(); v != 3 {
		t.Fatalf("after waiting = %d", v)
	}
	// The run writer path on an existing session.
	must(t, WithMetadataMut(rt, "s1", "wt", "Session", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, runningRun("r2"))
		return nil
	}))
	if v := version(); v != 4 {
		t.Fatalf("after second run = %d", v)
	}
	// UI state written back through WithSessionsMut.
	must(t, WithSessionsMut(rt, "wt", func(s *model.WorktreeSessions) error {
		s.FindSession("s1").WaitingForInput = false
		return nil
	}))
	if v := version(); v != 5 {
		t.Fatalf("after session sync = %d", v)
	}
}

func TestStatusVersionNeverGoesBackwardsFromAStaleCopy(t *testing.T) {
	rt := newRuntime(t)
	m := model.NewSessionMetadata("s1", "wt", "Session", 0)
	m.Runs = append(m.Runs, runningRun("r1"))
	must(t, SaveMetadata(rt, &m))
	stale := mustLoad(t, rt, "s1")

	must(t, WithExistingMetadataMut(rt, "s1", func(m *model.SessionMetadata) { m.Runs[0].Status = model.RunCancelled }))
	must(t, WithExistingMetadataMut(rt, "s1", func(m *model.SessionMetadata) { m.WaitingForInput = true }))
	newest := mustLoad(t, rt, "s1").StatusVersion
	if newest != stale.StatusVersion+2 {
		t.Fatalf("newest = %d, stale = %d", newest, stale.StatusVersion)
	}
	// Rewriting the stale copy: the on-disk run state differs, so the
	// version still advances.
	must(t, SaveMetadata(rt, stale))
	if v := mustLoad(t, rt, "s1").StatusVersion; v != newest+1 {
		t.Fatalf("after stale write = %d, want %d", v, newest+1)
	}
}

func TestRestoringBaseSessionsUpdatesMetadataOwner(t *testing.T) {
	rt := newRuntime(t)
	index, err := LoadIndex(rt, "old-base")
	must(t, err)
	entry := index.Sessions[0]
	m := model.NewSessionMetadata(entry.ID, "old-base", entry.Name, entry.Order)
	m.CodexThreadID = core.Ptr("resume-thread")
	must(t, SaveMetadata(rt, &m))
	from, _ := IndexPath(rt, "old-base")
	to, _ := BaseIndexPath(rt, "project")
	must(t, os.Rename(from, to))

	restored, err := RestoreBaseSessions(rt, "project", "new-base")
	must(t, err)
	got := mustLoad(t, rt, entry.ID)
	if restored == nil || restored.WorktreeID != "new-base" || got.WorktreeID != "new-base" {
		t.Fatalf("restored=%+v metadata worktree=%s", restored, got.WorktreeID)
	}
	if got.CodexThreadID == nil || *got.CodexThreadID != "resume-thread" {
		t.Fatal("codex thread lost")
	}
	if platform.Exists(to) {
		t.Fatal("preserved index not deleted")
	}
	if again, err := RestoreBaseSessions(rt, "project", "new-base"); err != nil || again != nil {
		t.Fatalf("second restore = %v, %v", again, err)
	}
}

func TestWithSessionsMutOnlyWritesChangedSessions(t *testing.T) {
	rt := newRuntime(t)
	var renamedID, otherID string
	must(t, WithSessionsMut(rt, "wt", func(s *model.WorktreeSessions) error {
		other := model.NewSession("Other", 1, model.BackendClaude)
		renamedID, otherID = s.Sessions[0].ID, other.ID
		s.Sessions = append(s.Sessions, other)
		return nil
	}))
	must(t, WithSessionsMut(rt, "wt", func(s *model.WorktreeSessions) error {
		// A run writer updates the other session during this mutation.
		m, err := loadMetadataLocked(rt, otherID)
		must(t, err)
		prior := m.RunStateStamp()
		m.ClaudeSessionID = core.Ptr("written-by-run")
		must(t, saveMetadataLocked(rt, m, &prior))
		s.FindSession(renamedID).Name = "Renamed"
		return nil
	}))
	if got := mustLoad(t, rt, renamedID).Name; got != "Renamed" {
		t.Fatalf("name = %q", got)
	}
	if got := mustLoad(t, rt, otherID).ClaudeSessionID; got == nil || *got != "written-by-run" {
		t.Fatalf("other session overwritten: %v", got)
	}
}

func TestWithSessionsMutDropsRemovedSessionsFromIndex(t *testing.T) {
	rt := newRuntime(t)
	must(t, WithSessionsMut(rt, "wt", func(s *model.WorktreeSessions) error {
		s.Sessions = append(s.Sessions, model.NewSession("Two", 1, model.BackendClaude))
		return nil
	}))
	must(t, WithSessionsMut(rt, "wt", func(s *model.WorktreeSessions) error {
		s.Sessions = s.Sessions[1:]
		return nil
	}))
	index, err := LoadIndex(rt, "wt")
	must(t, err)
	if len(index.Sessions) != 1 || index.Sessions[0].Name != "Two" {
		t.Fatalf("index = %+v", index.Sessions)
	}
}

func TestLoadSessionsBuildsIndexOnlySessionsWithExplicitPolicy(t *testing.T) {
	rt := newRuntime(t)
	must(t, os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(`{"default_backend":"codex","default_execution_mode":"build"}`), 0o644))
	sessions, err := LoadSessions(rt, "wt")
	must(t, err)
	s := sessions.Sessions[0]
	if s.Backend != model.BackendCodex || s.SelectedExecutionMode == nil || *s.SelectedExecutionMode != "build" ||
		s.SelectedPermissionMode == nil || *s.SelectedPermissionMode != "build" {
		t.Fatalf("session = backend %v exec %v perm %v", s.Backend, s.SelectedExecutionMode, s.SelectedPermissionMode)
	}
	if path, _ := IndexPath(rt, "wt"); !platform.Exists(path) {
		t.Fatal("LoadSessions must persist the new default index")
	}
}

func indexEntry(id, name string, order, count uint32) model.SessionIndexEntry {
	return model.SessionIndexEntry{ID: id, Name: name, Order: order, MessageCount: count}
}

func TestMoveSessionBetweenIndexesReassignsCompleteSession(t *testing.T) {
	moved := indexEntry("session-move", "Investigate bug", 4, 12)
	remaining := indexEntry("session-stays", "Other work", 1, 3)
	source := model.WorktreeIndex{WorktreeID: "source", ActiveSessionID: core.Ptr(moved.ID), Sessions: []model.SessionIndexEntry{moved, remaining}, Version: 1, BranchNamingCompleted: true}
	target := model.WorktreeIndex{WorktreeID: "target", ActiveSessionID: core.Ptr("target-existing"), Sessions: []model.SessionIndexEntry{indexEntry("target-existing", "Existing", 0, 0)}, Version: 1, BranchNamingCompleted: true}
	m := model.NewSessionMetadata(moved.ID, "source", moved.Name, moved.Order)
	m.ClaudeSessionID = core.Ptr("claude-resume-id")

	must(t, moveSessionBetweenIndexes(&source, &target, &m, "session-move"))

	if len(source.Sessions) != 1 || source.Sessions[0].ID != remaining.ID || *source.ActiveSessionID != "session-stays" {
		t.Fatalf("source = %+v", source)
	}
	if *target.ActiveSessionID != "session-move" || len(target.Sessions) != 2 || target.Sessions[1].ID != "session-move" || target.Sessions[1].Order != 1 {
		t.Fatalf("target = %+v", target)
	}
	if m.WorktreeID != "target" || m.Order != 1 || *m.ClaudeSessionID != "claude-resume-id" {
		t.Fatalf("metadata = %s %d", m.WorktreeID, m.Order)
	}
}

func TestMoveSessionBetweenIndexesRejectsInvalidMovesWithoutMutation(t *testing.T) {
	entry := indexEntry("session-1", "Session 1", 0, 0)
	source := model.WorktreeIndex{WorktreeID: "source", ActiveSessionID: core.Ptr(entry.ID), Sessions: []model.SessionIndexEntry{entry}, Version: 1}
	target := model.WorktreeIndex{WorktreeID: "target", ActiveSessionID: core.Ptr(entry.ID), Sessions: []model.SessionIndexEntry{entry}, Version: 1}
	m := model.NewSessionMetadata("session-1", "source", "Session 1", 0)

	err := moveSessionBetweenIndexes(&source, &target, &m, "session-1")
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v", err)
	}
	if len(source.Sessions) != 1 || len(target.Sessions) != 1 || m.WorktreeID != "source" {
		t.Fatal("rejected move mutated its inputs")
	}
}

func TestMoveSessionOnDisk(t *testing.T) {
	rt := newRuntime(t)
	index, err := LoadIndex(rt, "a")
	must(t, err)
	id := index.Sessions[0].ID
	m := model.NewSessionMetadata(id, "a", "Session 1", 0)
	must(t, SaveMetadata(rt, &m))
	if err := MoveSession(rt, "b", "a", id); err == nil || err.Error() != "Session "+id+" belongs to worktree a, not b" {
		t.Fatalf("wrong-source err = %v", err)
	}
	must(t, MoveSession(rt, "a", "b", id))
	if got := mustLoad(t, rt, id).WorktreeID; got != "b" {
		t.Fatalf("worktree = %s", got)
	}
	b, _ := LoadIndex(rt, "b")
	if b.FindSession(id) == nil || *b.ActiveSessionID != id {
		t.Fatalf("target index = %+v", b)
	}
}

func TestSanitizeFilename(t *testing.T) {
	for in, want := range map[string]string{
		"test-id": "test-id", "test_id": "test_id", "TestId123": "TestId123",
		"test/id": "test-id", "test:id": "test-id", "test id": "test-id", "test.id": "test-id",
		"550e8400-e29b-41d4-a716-446655440000": "550e8400-e29b-41d4-a716-446655440000",
		"café½":                                "café½",
	} {
		if got := SanitizeFilename(in); got != want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindSessionWorktreeIDReadsIndexFiles(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "wt-1.json"), []byte(`{"worktree_id":"wt-1","sessions":[{"id":"s-1"},{"id":"s-2"}]}`), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{ s-3"), 0o644))
	for id, want := range map[string]*string{"s-2": core.Ptr("wt-1"), "s-3": nil, "s-": nil} {
		got, err := findSessionWorktreeIDInDir(dir, id)
		must(t, err)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", id, got, want)
		}
	}
}

func TestCleanupOrphanedSessionIndexesKeepsLinkedAndBaseIndexes(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"wt-1.json", "base-project-1.json", "orphan-wt.json", "base-old-project.json", "notes.txt"} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644))
	}
	deleted, err := cleanupOrphanedSessionIndexesInDir(dir, map[string]bool{"wt-1": true, "base-project-1": true})
	must(t, err)
	if deleted != 2 {
		t.Fatalf("deleted = %d", deleted)
	}
	for name, want := range map[string]bool{"wt-1.json": true, "base-project-1.json": true, "orphan-wt.json": false, "base-old-project.json": false, "notes.txt": true} {
		if platform.Exists(filepath.Join(dir, name)) != want {
			t.Errorf("%s exists = %v", name, !want)
		}
	}
}

func runFromJSON(t *testing.T, s string) model.RunEntry {
	t.Helper()
	var run model.RunEntry
	must(t, json.Unmarshal([]byte(s), &run))
	return run
}

func TestCollectSessionPastedPathsIncludesCancelledRuns(t *testing.T) {
	m := model.NewSessionMetadata("session-1", "worktree-1", "Session 1", 0)
	m.Runs = append(m.Runs, runFromJSON(t, `{"run_id":"run-1","user_message_id":"message-1","user_message":"Cancelled prompt\n\n[Image attached: /tmp/pasted-images/image.png - Use the Read tool to view this image]\n[Text file attached: /tmp/pasted-texts/paste.txt - Use the Read tool to view this file]","started_at":1,"ended_at":2,"status":"cancelled","cancelled":true}`))
	q, err := model.RawValue([]byte(`{"pendingImages":[{"path":"/tmp/pasted-images/queued.png"}],"pendingTextFiles":[{"path":"/tmp/pasted-texts/queued.txt"}]}`))
	must(t, err)
	m.QueuedMessages = append(m.QueuedMessages, q)

	want := []string{"/tmp/pasted-images/image.png", "/tmp/pasted-images/queued.png", "/tmp/pasted-texts/paste.txt", "/tmp/pasted-texts/queued.txt"}
	if got := collectSessionPastedPaths(&m); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestSessionPastedPathsSafeToDeleteKeepsSharedImages(t *testing.T) {
	source := model.NewSessionMetadata("source", "worktree-1", "Source", 0)
	source.Runs = append(source.Runs, runFromJSON(t, `{"run_id":"run-1","user_message_id":"message-1","user_message":"[Image attached: /tmp/pasted-images/shared.png - Use the Read tool to view this image]","started_at":1,"status":"completed"}`))
	fork := source
	fork.ID = "fork"
	if got := sessionPastedPathsSafeToDelete(&source, []*model.SessionMetadata{&fork}); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestDeleteSessionDataRemovesOwnPastedFilesOnly(t *testing.T) {
	rt := newRuntime(t)
	images, _ := ImagesDir(rt)
	own := filepath.Join(images, "own.png")
	shared := filepath.Join(images, "shared.png")
	outside := filepath.Join(rt.DataDir, "outside.png")
	for _, p := range []string{own, shared, outside} {
		must(t, os.WriteFile(p, []byte("x"), 0o644))
	}
	prompt := func(paths ...string) string {
		var b strings.Builder
		for _, p := range paths {
			b.WriteString("[Image attached: " + p + " - Use the Read tool to view this image]\n")
		}
		return b.String()
	}
	a := model.NewSessionMetadata("a", "wt", "A", 0)
	a.Runs = []model.RunEntry{{RunID: "r", UserMessage: prompt(own, shared, outside), Status: model.RunCompleted}}
	b := model.NewSessionMetadata("b", "wt", "B", 1)
	b.Runs = []model.RunEntry{{RunID: "r", UserMessage: prompt(shared), Status: model.RunCompleted}}
	must(t, SaveMetadata(rt, &a))
	must(t, SaveMetadata(rt, &b))
	index := RunStateIndexFor(rt)

	must(t, DeleteSessionData(rt, "a"))
	if platform.Exists(own) || !platform.Exists(shared) || !platform.Exists(outside) {
		t.Fatalf("own=%v shared=%v outside=%v", platform.Exists(own), platform.Exists(shared), platform.Exists(outside))
	}
	if dir, _ := DataDir(rt); platform.Exists(filepath.Join(dir, "a")) {
		t.Fatal("session dir left behind")
	}
	if got := index.Snapshot([]string{"a", "b"}); len(got) != 1 || got[0].SessionID != "b" {
		t.Fatalf("run-state index = %+v", got)
	}
}

func TestCleanupOrphanedCombinedContextsAndSessionData(t *testing.T) {
	rt := newRuntime(t)
	index, err := LoadIndex(rt, "wt")
	must(t, err)
	kept := index.Sessions[0].ID
	dir := filepath.Join(rt.DataDir, "combined-contexts")
	must(t, os.MkdirAll(dir, 0o755))
	for _, name := range []string{kept + "-combined.md", kept + "-codex-combined.md", "gone-combined.md", "gone-codex-combined.md", "notes.md"} {
		must(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))
	}
	n, err := CleanupOrphanedCombinedContexts(rt)
	must(t, err)
	if n != 2 || !platform.Exists(filepath.Join(dir, kept+"-codex-combined.md")) || !platform.Exists(filepath.Join(dir, "notes.md")) {
		t.Fatalf("deleted %d", n)
	}

	orphan := model.NewSessionMetadata("orphan", "wt", "O", 0)
	must(t, SaveMetadata(rt, &orphan))
	listed := model.NewSessionMetadata(kept, "wt", "K", 0)
	must(t, SaveMetadata(rt, &listed))
	n, err = CleanupOrphanedSessionData(rt)
	must(t, err)
	ids, _ := ListAllSessionIDs(rt)
	if n != 1 || !reflect.DeepEqual(ids, []string{kept}) {
		t.Fatalf("deleted %d, left %v", n, ids)
	}
}

func TestUnreadSummarySyncsToIndex(t *testing.T) {
	rt := newRuntime(t)
	index, err := LoadIndex(rt, "wt")
	must(t, err)
	id := index.Sessions[0].ID
	m := model.NewSessionMetadata(id, "wt", "Session 1", 0)
	m.WaitingForInput = true
	must(t, SaveMetadata(rt, &m))
	index, _ = LoadIndex(rt, "wt")
	if s := index.Sessions[0].UnreadSummary; s == nil || !s.HasUnreadActivity {
		t.Fatalf("summary = %+v", s)
	}
	must(t, WithExistingMetadataMut(rt, id, func(m *model.SessionMetadata) { m.WaitingForInput = false }))
	index, _ = LoadIndex(rt, "wt")
	if s := index.Sessions[0].UnreadSummary; s == nil || s.HasUnreadActivity {
		t.Fatalf("summary after clear = %+v", s)
	}
	if err := WithExistingMetadataMut(rt, "missing", func(*model.SessionMetadata) {}); err == nil || err.Error() != "Session missing not found" {
		t.Fatalf("missing err = %v", err)
	}
}

func TestConcurrentMetadataMutationsLoseNoUpdate(t *testing.T) {
	rt := newRuntime(t)
	m := model.NewSessionMetadata("s", "wt", "S", 0)
	must(t, SaveMetadata(rt, &m))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			must(t, WithExistingMetadataMut(rt, "s", func(m *model.SessionMetadata) {
				m.AnsweredQuestions = append(m.AnsweredQuestions, "q")
			}))
		}()
	}
	wg.Wait()
	if got := len(mustLoad(t, rt, "s").AnsweredQuestions); got != 20 {
		t.Fatalf("answered = %d", got)
	}
}

func TestLoadMCPSessionMetadataCreatesIndexOnlySession(t *testing.T) {
	rt := newRuntime(t)
	dir := t.TempDir()
	projectsJSON := `{"projects":[{"id":"p","name":"P","path":"` + dir + `","default_branch":"main","added_at":1,"order":0}],"worktrees":[{"id":"wt","project_id":"p","name":"w","path":"` + dir + `","branch":"b","created_at":1,"order":0}]}`
	must(t, os.WriteFile(filepath.Join(rt.DataDir, "projects.json"), []byte(projectsJSON), 0o644))
	index, err := LoadIndex(rt, "wt")
	must(t, err)
	id := index.Sessions[0].ID
	m, err := LoadMCPSessionMetadata(rt, id)
	must(t, err)
	if m == nil || m.WorktreeID != "wt" || m.SelectedExecutionMode == nil || *m.SelectedExecutionMode != "supervised" {
		t.Fatalf("metadata = %+v", m)
	}
	if mustLoad(t, rt, id).WorktreeID != "wt" {
		t.Fatal("metadata not persisted")
	}
	if none, err := LoadMCPSessionMetadata(rt, "unknown"); err != nil || none != nil {
		t.Fatalf("unknown = %v, %v", none, err)
	}
}

func TestSavedContextsMetadataRoundTrip(t *testing.T) {
	rt := newRuntime(t)
	if got := LoadSavedContextsMetadata(rt); len(got.Names) != 0 {
		t.Fatalf("empty = %+v", got)
	}
	m := model.SavedContextsMetadata{Names: map[string]string{"a.md": "A"}}
	must(t, SaveSavedContextsMetadata(rt, &m))
	if got := LoadSavedContextsMetadata(rt); got.Names["a.md"] != "A" {
		t.Fatalf("loaded = %+v", got)
	}
	path, _ := SavedContextsMetadataPath(rt)
	must(t, os.WriteFile(path, []byte("{broken"), 0o644))
	if got := LoadSavedContextsMetadata(rt); len(got.Names) != 0 {
		t.Fatalf("corrupt = %+v", got)
	}
}

func TestSessionIDsCannotLeaveTheDataDir(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(rt.DataDir, "victim")
	if err := os.MkdirAll(victim, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", ".", "..", "../victim", "../../victim", victim, "a/b", `a\b`, "a\x00b"} {
		if _, err := SessionDir(rt, id); err == nil {
			t.Errorf("SessionDir(%q) accepted", id)
		}
		if err := DeleteSessionData(rt, id); err == nil {
			t.Errorf("DeleteSessionData(%q) accepted", id)
		}
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("victim dir removed: %v", err)
	}
	if _, err := SessionDir(rt, "5527f6f4-c42d-4d9f-8a3f-b57b6c642944"); err != nil {
		t.Fatalf("uuid refused: %v", err)
	}
}

func TestOrphanCleanupStopsOnBrokenIndex(t *testing.T) {
	rt := newRuntime(t)
	m := model.NewSessionMetadata("live", "wt", "Live", 0)
	must(t, SaveMetadata(rt, &m))
	path, err := IndexPath(rt, "wt")
	must(t, err)
	must(t, os.WriteFile(path, []byte("{"), 0600))
	if n, err := CleanupOrphanedSessionData(rt); err == nil || n != 0 {
		t.Fatalf("deleted %d with broken index: %v", n, err)
	}
	if mustLoad(t, rt, "live").ID != "live" {
		t.Fatal("lost live session")
	}
}

// Starting sub-sessions changes one session many times. Reading the others
// each time made the start take seconds in a worktree with many sessions.
func TestOneSessionChangesDoNotReadTheOtherSessions(t *testing.T) {
	rt := newRuntime(t)
	add := func(name string) model.Session {
		t.Helper()
		s, err := AddSession(rt, "wt-1", func(index *model.WorktreeIndex) model.Session {
			return model.NewSession(name, uint32(len(index.Sessions)), model.BackendClaude)
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	other := add("Other")
	path, err := MetadataPath(rt, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	child := add("Child")
	if err := WithSessionMut(rt, "wt-1", child.ID, func(s *model.Session) error {
		s.Name, s.SelectedModel = "Renamed", core.Ptr("m")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSession(rt, "wt-1", child.ID)
	if err != nil || got.Name != "Renamed" || got.SelectedModel == nil || *got.SelectedModel != "m" {
		t.Fatalf("session %+v, %v", got, err)
	}
	index, err := LoadIndex(rt, "wt-1")
	if err != nil || index.FindSession(other.ID) == nil || index.FindSession(child.ID).Name != "Renamed" {
		t.Fatalf("index %+v, %v", index, err)
	}
	if err := WithSessionMut(rt, "wt-1", "missing", func(*model.Session) error { return nil }); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("err = %v", err)
	}
}
