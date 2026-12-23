package chatops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

func TestFKPrepareForkedSessionClearsBackendResumeIDsAndRuntimeState(t *testing.T) {
	source := model.NewSession("Build auth", 3, model.ParseBackend("codex"))
	source.ClaudeSessionID = core.Ptr("claude-1")
	source.CodexThreadID = core.Ptr("codex-1")
	source.CodexGoal = core.Ptr("ship the feature")
	source.OpencodeSessionID = core.Ptr("opencode-1")
	source.CursorChatID = core.Ptr("cursor-1")
	source.PiSessionID = core.Ptr("pi-1")
	source.CommandcodeSessionID = core.Ptr("command-1")
	source.GrokSessionID = core.Ptr("grok-1")
	source.KimiSessionID = core.Ptr("kimi-1")
	source.MuseSessionID = core.Ptr("muse-1")
	source.WaitingForInput = true
	source.IsReviewing = true
	source.StatusOverride = core.Ptr("review")
	source.PendingCodexPermissionRequests = make([]model.CodexPermissionRequest, 1)
	source.QueuedMessages = make([]model.Value, 1)
	source.ArchivedAt = core.Ptr(uint64(9))
	source.SessionNamingCompleted = true

	forked := fkPrepareForkedSession(source, 0, 1234)

	if forked.ID == source.ID || forked.Name != "Fork of Build auth" || forked.Order != 0 ||
		forked.CreatedAt != 1234 || forked.UpdatedAt != 1234 || deref(forked.LastOpenedAt) != 1234 ||
		forked.Backend != source.Backend || forked.ArchivedAt != nil || forked.SessionNamingCompleted {
		t.Fatalf("forked identity = %+v", forked)
	}
	for name, id := range map[string]*string{
		"claude": forked.ClaudeSessionID, "codex": forked.CodexThreadID, "goal": forked.CodexGoal,
		"opencode": forked.OpencodeSessionID, "cursor": forked.CursorChatID, "pi": forked.PiSessionID,
		"commandcode": forked.CommandcodeSessionID, "grok": forked.GrokSessionID, "kimi": forked.KimiSessionID,
		"muse": forked.MuseSessionID,
	} {
		if id != nil {
			t.Errorf("%s resume id kept: %s", name, *id)
		}
	}
	if forked.WaitingForInput || forked.IsReviewing || forked.StatusOverride != nil ||
		len(forked.PendingCodexPermissionRequests) != 0 || len(forked.QueuedMessages) != 0 {
		t.Fatalf("runtime state kept: %+v", forked)
	}
	if deref(source.ClaudeSessionID) != "claude-1" || len(source.QueuedMessages) != 1 {
		t.Fatal("the source session must not change")
	}
}

func TestFKForkedSessionName(t *testing.T) {
	cases := map[string]string{
		"Build auth":          "Fork of Build auth",
		"  padded  ":          "Fork of padded",
		"":                    "Forked Session",
		"   ":                 "Forked Session",
		"Fork of Build auth":  "Fork of Build auth",
		"Fork of Fork of x  ": "Fork of Fork of x",
	}
	for in, want := range cases {
		if got := fkForkedSessionName(in); got != want {
			t.Errorf("fkForkedSessionName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFKPrepareForkedMetadataKeepsRunsAndClearsResumeIDs(t *testing.T) {
	forked := model.NewSession("Fork of x", 0, model.BackendClaude)
	source := model.NewSessionMetadata("src", "wt-old", "x", 4)
	source.ClaudeSessionID = core.Ptr("claude-1")
	source.Runs = []model.RunEntry{{RunID: "run-1", Status: model.RunCompleted}}
	source.StatusOverride = core.Ptr("completed")

	m := fkPrepareForkedMetadata(&source, &forked, "wt-new")
	if m.ID != forked.ID || m.WorktreeID != "wt-new" || m.Name != "Fork of x" || m.Order != 0 ||
		m.CreatedAt != forked.CreatedAt || m.ClaudeSessionID != nil || len(m.Runs) != 1 ||
		deref(m.StatusOverride) != "completed" {
		t.Fatalf("metadata = %+v", m)
	}
	if fresh := fkPrepareForkedMetadata(nil, &forked, "wt-new"); fresh.ID != forked.ID || fresh.WorktreeID != "wt-new" {
		t.Fatalf("fresh metadata = %+v", fresh)
	}
}

func TestFKCopyDirtyWorktreeStateCopiesTrackedChangesAndUntrackedFiles(t *testing.T) {
	temp := t.TempDir()
	repo := initRepo(t, filepath.Join(temp, "repo"))
	fork := filepath.Join(temp, "fork")
	writeFile(t, filepath.Join(repo, "tracked.txt"), "before\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-m", "initial")
	gitT(t, repo, "worktree", "add", "-b", "fork", fork, "HEAD")

	writeFile(t, filepath.Join(repo, "tracked.txt"), "after\n")
	writeFile(t, filepath.Join(repo, "notes", "untracked.md"), "scratch\n")

	if err := fkCopyDirtyWorktreeState(repo, fork); err != nil {
		t.Fatal(err)
	}
	if got := fkRead(t, filepath.Join(fork, "tracked.txt")); got != "after\n" {
		t.Fatalf("tracked.txt = %q", got)
	}
	if got := fkRead(t, filepath.Join(fork, "notes", "untracked.md")); got != "scratch\n" {
		t.Fatalf("notes/untracked.md = %q", got)
	}
}

func fkRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// =============================================================================
// End to end through core.Dispatch
// =============================================================================

type fkFixture struct {
	h            *harness
	repo         string
	sourcePath   string
	worktreesDir string
	session      model.Session
}

// newFKFixture is project p1 with worktree wt1 (branch feat, its own git
// worktree, linked to PR 4) holding one Codex session with resume ids, a
// queued message and one run log file.
func newFKFixture(t *testing.T) *fkFixture {
	t.Helper()
	h := newHarness(t)
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	base := t.TempDir()
	source := filepath.Join(t.TempDir(), "feat")
	gitT(t, repo, "worktree", "add", "-q", "-b", "feat", source)
	h.save(&projects.ProjectsData{
		Projects: []projects.Project{{ID: "p1", Name: "proj", Path: repo, DefaultBranch: "main", WorktreesDir: &base}},
		Worktrees: []projects.Worktree{{
			ID: "wt1", ProjectID: "p1", Name: "feat", Path: source, Branch: "feat",
			BaseBranch: core.Ptr("develop"), PRNumber: core.Ptr(uint32(4)), PRURL: core.Ptr("https://github.com/acme/app/pull/4"),
			SessionType: projects.SessionWorktree, Order: 3,
		}},
	})

	session := model.NewSession("Build auth", 0, model.ParseBackend("codex"))
	session.CodexThreadID = core.Ptr("codex-1")
	session.ClaudeSessionID = core.Ptr("claude-1")
	if err := store.WithSessionsMut(h.rt, "wt1", func(s *model.WorktreeSessions) error {
		s.Sessions = append(s.Sessions, session)
		s.ActiveSessionID = core.Ptr(session.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.WithExistingMetadataMut(h.rt, session.ID, func(m *model.SessionMetadata) {
		m.QueuedMessages = []model.Value{fkValue(t, map[string]string{"text": "later"})}
		m.Runs = []model.RunEntry{{RunID: "run-1", Status: model.RunCompleted}}
	}); err != nil {
		t.Fatal(err)
	}
	dir, err := store.SessionDir(h.rt, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "run-1.jsonl"), "{\"type\":\"result\"}\n")
	return &fkFixture{h: h, repo: repo, sourcePath: source, worktreesDir: filepath.Join(base, "proj"), session: session}
}

func fkValue(t *testing.T, v any) model.Value {
	t.Helper()
	val, err := model.NewValue(v)
	if err != nil {
		t.Fatal(err)
	}
	return val
}

func (f *fkFixture) fork() (fkResponse, error) {
	f.h.t.Helper()
	out, err := f.h.call("fork_session_to_worktree",
		`{"sourceWorktreeId":"wt1","sourceSessionId":"`+f.session.ID+`"}`)
	if err != nil {
		return fkResponse{}, err
	}
	return decode[fkResponse](f.h.t, out), nil
}

func TestFKForkSessionToWorktree(t *testing.T) {
	f := newFKFixture(t)
	writeFile(t, filepath.Join(f.sourcePath, "README"), "changed\n")
	writeFile(t, filepath.Join(f.sourcePath, "staged.txt"), "staged\n")
	gitT(t, f.sourcePath, "add", "staged.txt")
	writeFile(t, filepath.Join(f.sourcePath, "notes", "todo.md"), "untracked\n")

	resp, err := f.fork()
	if err != nil {
		t.Fatal(err)
	}

	wt := resp.Worktree
	if !strings.HasPrefix(wt.Name, "fork-feat-") || len(wt.Name) != len("fork-feat-")+4 || wt.Branch != wt.Name ||
		wt.Path != filepath.Join(f.worktreesDir, wt.Name) || deref(wt.BaseBranch) != "develop" ||
		deref(wt.PRNumber) != 4 || deref(wt.PRURL) == "" || wt.Order != 4 ||
		deref(wt.Origin) != projects.OriginManual || wt.LastOpenedAt == nil {
		t.Fatalf("worktree = %+v", wt)
	}
	if gitT(t, wt.Path, "rev-parse", "HEAD") != gitT(t, f.sourcePath, "rev-parse", "HEAD") {
		t.Fatal("fork must start at the source HEAD")
	}
	for file, want := range map[string]string{"README": "changed\n", "staged.txt": "staged\n", "notes/todo.md": "untracked\n"} {
		if got := fkRead(t, filepath.Join(wt.Path, file)); got != want {
			t.Errorf("%s = %q, want %q", file, got, want)
		}
	}

	s := resp.Session
	if s.ID == f.session.ID || s.Name != "Fork of Build auth" || s.CodexThreadID != nil || s.ClaudeSessionID != nil ||
		len(s.QueuedMessages) != 0 || s.Backend != f.session.Backend {
		t.Fatalf("session = %+v", s)
	}
	sessions, err := store.LoadSessions(f.h.rt, wt.ID)
	if err != nil || len(sessions.Sessions) != 1 || sessions.Sessions[0].ID != s.ID || deref(sessions.ActiveSessionID) != s.ID {
		t.Fatalf("forked worktree sessions = %+v, %v", sessions, err)
	}
	meta, err := store.LoadMetadata(f.h.rt, s.ID)
	if err != nil || meta == nil || meta.WorktreeID != wt.ID || meta.CodexThreadID != nil || meta.Name != "Fork of Build auth" ||
		len(meta.Runs) != 1 || len(meta.QueuedMessages) != 0 {
		t.Fatalf("forked metadata = %+v, %v", meta, err)
	}
	dir, _ := store.SessionDir(f.h.rt, s.ID)
	if got := fkRead(t, filepath.Join(dir, "run-1.jsonl")); got != "{\"type\":\"result\"}\n" {
		t.Fatalf("run log = %q", got)
	}
	// A copied metadata.json would make this write land on the source.
	if src, _ := store.LoadMetadata(f.h.rt, f.session.ID); src == nil || deref(src.CodexThreadID) != "codex-1" ||
		src.Name != "Build auth" || len(src.QueuedMessages) != 1 {
		t.Fatalf("the source session must not change: %+v", src)
	}
	if got := f.h.load().FindWorktree(wt.ID); got == nil || got.Order != 4 {
		t.Fatalf("stored = %+v", got)
	}

	var events []string
	for _, e := range f.h.eventsSnapshot() {
		if name, payload, _ := strings.Cut(e, " "); name != "worktree:created" {
			events = append(events, e)
		} else if created := decode[projects.WorktreeCreatedEvent](t, payload); created.AutoOpenInJean || created.Worktree.ID != wt.ID {
			t.Fatalf("created = %s", payload)
		} else {
			events = append(events, name)
		}
	}
	want := []string{
		"worktree:created",
		`worktrees:changed {"project_id":"p1"}`,
		`cache:invalidate {"keys":["sessions","projects"]}`,
		`cache:invalidate {"keys":["projects","sessions","session"]}`,
	}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %v", events)
	}
}

// The fork keeps the source's task and PR links, so it must also see their
// context files: references of the source worktree and session are copied.
func TestFKForkCopiesContextReferences(t *testing.T) {
	f := newFKFixture(t)
	for _, r := range []struct {
		kind    github.RefKind
		key, id string
	}{
		{github.RefOrbit, "proj::wt-task", "wt1"},
		{github.RefOrbit, "proj::session-task", f.session.ID},
		{github.RefPRs, "acme-app-4", "wt1"},
		{github.RefOrbit, "proj::other", "other-session"},
	} {
		if err := github.AddReference(f.h.rt, r.kind, r.key, r.id); err != nil {
			t.Fatal(err)
		}
	}

	resp, err := f.fork()
	if err != nil {
		t.Fatal(err)
	}

	refs, err := github.LoadContextReferences(f.h.rt)
	if err != nil {
		t.Fatal(err)
	}
	orbit, prs := refs.Map(github.RefOrbit), refs.Map(github.RefPRs)
	for _, c := range []struct {
		got  []string
		want []string
	}{
		{orbit["proj::wt-task"].Sessions, []string{"wt1", resp.Worktree.ID}},
		{orbit["proj::session-task"].Sessions, []string{f.session.ID, resp.Session.ID}},
		{prs["acme-app-4"].Sessions, []string{"wt1", resp.Worktree.ID}},
		{orbit["proj::other"].Sessions, []string{"other-session"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("sessions = %v, want %v", c.got, c.want)
		}
	}
}

func TestFKForkCleansUpWhenCopyFails(t *testing.T) {
	f := newFKFixture(t)
	// Untracked paths that are not UTF-8 are refused after the git worktree
	// exists, so the fork is rolled back.
	if err := os.WriteFile(filepath.Join(f.sourcePath, "bad\xff.txt"), []byte("x"), 0o644); err != nil {
		t.Skipf("filesystem rejects non-UTF-8 names: %v", err)
	}

	_, err := f.fork()
	if err == nil || !strings.HasPrefix(err.Error(), "Git returned a non-UTF8 untracked path") {
		t.Fatalf("err = %v", err)
	}
	entries, _ := os.ReadDir(f.worktreesDir)
	if len(entries) != 0 {
		t.Fatalf("fork worktree directory left behind: %v", entries)
	}
	if branches := gitT(t, f.repo, "branch", "--list", "fork-*"); branches != "" {
		t.Fatalf("fork branch left behind: %s", branches)
	}
	for _, w := range f.h.load().Worktrees {
		if strings.HasPrefix(w.Name, "fork-") {
			t.Fatalf("fork record saved: %+v", w)
		}
	}
	for _, e := range f.h.eventsSnapshot() {
		if strings.HasPrefix(e, "worktree:") || strings.HasPrefix(e, "cache:invalidate") {
			t.Fatalf("a failed fork must not emit: %s", e)
		}
	}
}

func TestFKForkRejectsBadArguments(t *testing.T) {
	f := newFKFixture(t)
	cases := map[string]string{
		`{}`:                         "Missing field: source_worktree_id",
		`{"sourceWorktreeId":"wt1"}`: "Missing field: source_session_id",
		`{"sourceWorktreeId":"nope","sourceSessionId":"s"}`:         "Worktree not found: nope",
		`{"source_worktree_id":"wt1","source_session_id":"../wt1"}`: "Session not found: ../wt1",
	}
	for args, want := range cases {
		if _, err := f.h.call("fork_session_to_worktree", args); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}
	if entries, _ := os.ReadDir(f.worktreesDir); len(entries) != 0 {
		t.Fatalf("rejected calls must not create worktrees: %v", entries)
	}
}

func TestFKForkResponseJSONShape(t *testing.T) {
	raw, err := json.Marshal(fkResponse{Worktree: projects.Worktree{ID: "w"}, Session: model.NewSession("s", 0, model.BackendClaude)})
	if err != nil {
		t.Fatal(err)
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(raw, &shape); err != nil || len(shape) != 2 || shape["worktree"] == nil || shape["session"] == nil {
		t.Fatalf("response = %s", raw)
	}
}
