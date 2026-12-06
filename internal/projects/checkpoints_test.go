package projects

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const gitStatusInvalidated = `cache:invalidate {"keys":["git-status"]}`

type ckptFixture struct {
	*harness
	repo string
}

func newCkptFixture(t *testing.T) *ckptFixture {
	return &ckptFixture{harness: newHarness(t), repo: initRepo(t, filepath.Join(t.TempDir(), "repo"))}
}

func (f *ckptFixture) write(name, content string) {
	f.t.Helper()
	path := filepath.Join(f.repo, name)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *ckptFixture) read(name string) string {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.repo, name))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func (f *ckptFixture) exists(name string) bool { return platform.Exists(filepath.Join(f.repo, name)) }

func (f *ckptFixture) create(session, message string) AiCheckpoint {
	f.t.Helper()
	out := f.mustCall("create_ai_checkpoint", argsJSON(f.t, map[string]any{
		"worktree_id": "wt-1", "worktreePath": f.repo, "sessionId": session, "runId": "run-" + session, "userMessage": message,
	}))
	var cp AiCheckpoint
	if err := json.Unmarshal([]byte(out), &cp); err != nil {
		f.t.Fatal(err)
	}
	return cp
}

func (f *ckptFixture) finalize(id string) AiCheckpoint {
	f.t.Helper()
	var cp AiCheckpoint
	json.Unmarshal([]byte(f.mustCall("finalize_ai_checkpoint", f.ids(id))), &cp)
	return cp
}

func (f *ckptFixture) ids(id string) string {
	return fmt.Sprintf(`{"worktreeId":"wt-1","checkpointId":%q}`, id)
}

func (f *ckptFixture) withExtra(id, extra string) string {
	return strings.TrimSuffix(f.ids(id), "}") + "," + extra + "}"
}

func ckptDecode[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("decode %s: %v", s, err)
	}
	return v
}

func TestCaptureIncludesUncommittedAndUntrackedWithoutTouchingRepo(t *testing.T) {
	f := newCkptFixture(t)
	head := gitT(t, f.repo, "rev-parse", "HEAD")
	f.write("README", "hello world\n")
	f.write("new.txt", "brand new\n")

	commit, _, err := ckptCaptureCommits(f.repo, "test-checkpoint")
	if err != nil || len(commit) != 40 {
		t.Fatalf("commit %q, %v", commit, err)
	}
	if gitT(t, f.repo, "rev-parse", "HEAD") != head || f.read("README") != "hello world\n" || !f.exists("new.txt") {
		t.Fatal("capture changed HEAD or the working tree")
	}
	if gitT(t, f.repo, "status", "--porcelain") != "M README\n?? new.txt" {
		t.Fatalf("capture changed the index: %q", gitT(t, f.repo, "status", "--porcelain"))
	}
	if got := gitT(t, f.repo, "show", commit+":new.txt"); got != "brand new" {
		t.Fatalf("snapshot new.txt = %q", got)
	}
	if got := gitT(t, f.repo, "show", commit+":README"); got != "hello world" {
		t.Fatalf("snapshot README = %q", got)
	}
}

func TestCreateCheckpointStoresMetadataAndRef(t *testing.T) {
	f := newCkptFixture(t)
	out := f.mustCall("create_ai_checkpoint", argsJSON(t, map[string]any{
		"worktreeId": "wt-1", "worktreePath": f.repo, "sessionId": "s1", "userMessage": "  " + strings.Repeat("é", 200) + "  ",
	}))
	raw := ckptDecode[map[string]any](t, out)
	for _, key := range []string{"runId", "userMessageId", "finalizedAt", "endCommit"} {
		if _, ok := raw[key]; ok {
			t.Errorf("%s must be omitted when unset: %s", key, out)
		}
	}
	if raw["status"] != "open" || raw["filesChanged"] == nil {
		t.Fatalf("got %s", out)
	}
	cp := ckptDecode[AiCheckpoint](t, out)
	if want := strings.Repeat("é", 120) + "…"; cp.UserMessagePreview != want {
		t.Fatalf("preview %q", cp.UserMessagePreview)
	}
	if got := gitT(t, f.repo, "rev-parse", "refs/jean/checkpoints/"+cp.ID+"/start"); got != cp.StartCommit {
		t.Fatalf("start ref %s != %s", got, cp.StartCommit)
	}
	if cp.HeadCommit == nil || *cp.HeadCommit != gitT(t, f.repo, "rev-parse", "HEAD") || cp.StartIndexCommit == nil {
		t.Fatalf("head/index commit: %+v", cp)
	}
	if !platform.Exists(filepath.Join(f.rt.DataDir, "ai-checkpoints", "wt-1.json")) {
		t.Fatal("store file missing")
	}

	if _, err := f.call("create_ai_checkpoint", `{"worktreeId":"wt-1","worktreePath":"/x","sessionId":"s"}`); err == nil || err.Error() != "Missing field: user_message" {
		t.Fatalf("got %v", err)
	}
	if _, err := f.call("create_ai_checkpoint", argsJSON(t, map[string]any{"worktreeId": "wt-1", "worktreePath": t.TempDir(), "sessionId": "s", "userMessage": "m"})); err == nil || !strings.HasPrefix(err.Error(), "Not a git repository: ") {
		t.Fatalf("got %v", err)
	}
}

func TestFinalizeRecordsTurnChangesAndIsIdempotent(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "do it")
	f.write("README", "changed by ai\n")
	f.write("ai-new.ts", "export {}\n")

	done := f.finalize(cp.ID)
	if done.Status != CheckpointFinalized || done.EndCommit == nil || done.FinalizedAt == nil {
		t.Fatalf("got %+v", done)
	}
	paths := []string{}
	for _, fc := range done.FilesChanged {
		paths = append(paths, fc.Path+":"+fc.Status)
	}
	if !slices.Equal(paths, []string{"README:modified", "ai-new.ts:added"}) || done.TotalAdditions != 2 || done.TotalDeletions != 1 {
		t.Fatalf("files %v +%d -%d", paths, done.TotalAdditions, done.TotalDeletions)
	}
	if gitT(t, f.repo, "rev-parse", "refs/jean/checkpoints/"+cp.ID+"/end") != *done.EndCommit {
		t.Fatal("end ref not set")
	}
	f.write("README", "later\n")
	if again := f.finalize(cp.ID); *again.EndCommit != *done.EndCommit || *again.FinalizedAt != *done.FinalizedAt {
		t.Fatal("second finalize must return the stored result")
	}
	if _, err := f.call("finalize_ai_checkpoint", f.ids("nope")); err == nil || err.Error() != "Checkpoint not found: nope" {
		t.Fatalf("got %v", err)
	}
}

func TestListGetAndDelete(t *testing.T) {
	f := newCkptFixture(t)
	if out := f.mustCall("list_ai_checkpoints", `{"worktreeId":"wt-1"}`); out != "[]" {
		t.Fatalf("empty list = %s", out)
	}
	a := f.create("s1", "a")
	b := f.create("s2", "b")
	// Make a older so the newest-first order is observable.
	ckptUpdateStore(f.rt, "wt-1", func(s *ckptStore) error { s.find(a.ID).CreatedAt -= 10; return nil })

	list := ckptDecode[[]AiCheckpoint](t, f.mustCall("list_ai_checkpoints", `{"worktreeId":"wt-1"}`))
	if len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("order %v", list)
	}
	if got := ckptDecode[AiCheckpoint](t, f.mustCall("get_ai_checkpoint", f.ids(a.ID))); got.ID != a.ID {
		t.Fatalf("get %+v", got)
	}

	f.finalize(a.ID)
	if out := f.mustCall("delete_ai_checkpoint", f.ids(a.ID)); out != "null" {
		t.Fatalf("delete = %s", out)
	}
	for _, kind := range []string{"start", "end"} {
		if gitSucceeds(f.repo, "rev-parse", "--verify", "refs/jean/checkpoints/"+a.ID+"/"+kind) {
			t.Fatalf("%s ref survived delete", kind)
		}
	}
	if _, err := f.call("get_ai_checkpoint", f.ids(a.ID)); err == nil || err.Error() != "Checkpoint not found: "+a.ID {
		t.Fatalf("got %v", err)
	}
	if _, err := f.call("delete_ai_checkpoint", f.ids(a.ID)); err == nil {
		t.Fatal("deleting twice must fail")
	}
}

func TestCreatePrunesOldestBeyondLimit(t *testing.T) {
	f := newCkptFixture(t)
	old := f.create("s0", "oldest")
	ckptUpdateStore(f.rt, "wt-1", func(s *ckptStore) error {
		for i := 1; i < ckptMaxPerWorktree; i++ {
			s.Checkpoints = append(s.Checkpoints, AiCheckpoint{ID: fmt.Sprintf("fake-%d", i), WorktreePath: f.repo, FilesChanged: []CheckpointFileSummary{}})
		}
		return nil
	})
	f.create("s1", "newest")
	list := ckptDecode[[]AiCheckpoint](t, f.mustCall("list_ai_checkpoints", `{"worktreeId":"wt-1"}`))
	if len(list) != ckptMaxPerWorktree || slices.ContainsFunc(list, func(c AiCheckpoint) bool { return c.ID == old.ID }) {
		t.Fatalf("len %d, oldest kept", len(list))
	}
	if gitSucceeds(f.repo, "rev-parse", "--verify", "refs/jean/checkpoints/"+old.ID+"/start") {
		t.Fatal("pruned checkpoint ref survived")
	}
}

func TestCheckpointDiffScopes(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "m")
	f.write("README", "turn\n")
	f.finalize(cp.ID)
	f.write("after.txt", "one\ntwo\n")

	current := ckptDecode[GitDiff](t, f.mustCall("get_ai_checkpoint_diff", f.ids(cp.ID)))
	if current.DiffType != "checkpoint" || current.TargetRef != "working directory" || current.BaseRef != cp.StartCommit || len(current.Files) != 2 {
		t.Fatalf("current %+v", current)
	}
	untracked := current.Files[1]
	if untracked.Path != "after.txt" || untracked.Status != "added" || untracked.Additions != 2 || untracked.Hunks[0].Header != "@@ -0,0 +1,2 @@" {
		t.Fatalf("untracked %+v", untracked)
	}
	if !strings.Contains(current.RawPatch, "diff --git a/after.txt b/after.txt\nnew file mode 100644\n--- /dev/null\n+++ b/after.txt\n") {
		t.Fatalf("raw patch %q", current.RawPatch)
	}

	turn := ckptDecode[GitDiff](t, f.mustCall("get_ai_checkpoint_diff", f.withExtra(cp.ID, `"scope":"turn"`)))
	if len(turn.Files) != 1 || turn.Files[0].Path != "README" || turn.TargetRef == "working directory" {
		t.Fatalf("turn %+v", turn)
	}
	raw := ckptDecode[map[string]any](t, f.mustCall("get_ai_checkpoint_diff", f.withExtra(cp.ID, `"scope":"turn"`)))
	file := raw["files"].([]any)[0].(map[string]any)
	if _, ok := file["old_path"]; !ok || file["old_path"] != nil || raw["total_additions"] == nil {
		t.Fatalf("snake_case shape with null old_path expected: %v", raw)
	}
}

func TestRestoreCheckpointRestoresTreeAndIndex(t *testing.T) {
	f := newCkptFixture(t)
	f.write("README", "staged\n")
	gitT(t, f.repo, "add", "README")
	f.write("README", "unstaged\n")
	cp := f.create("s1", "m")

	f.write("README", "mutated\n")
	gitT(t, f.repo, "add", "README")
	f.write("extra.rs", "fn x() {}\n")
	f.takeEvents()

	got := ckptDecode[AiCheckpoint](t, f.mustCall("restore_ai_checkpoint", f.ids(cp.ID)))
	if got.Status != CheckpointRestored {
		t.Fatalf("status %s", got.Status)
	}
	if f.read("README") != "unstaged\n" || f.exists("extra.rs") {
		t.Fatal("working tree not restored")
	}
	staged := gitT(t, f.repo, "diff", "--cached", "--", "README")
	unstaged := gitT(t, f.repo, "diff", "--", "README")
	if !strings.Contains(staged, "+staged") || !strings.Contains(unstaged, "-staged") || !strings.Contains(unstaged, "+unstaged") {
		t.Fatalf("index boundary lost:\n%s\n%s", staged, unstaged)
	}
	if ev := f.takeEvents(); !slices.Equal(ev, []string{gitStatusInvalidated}) {
		t.Fatalf("events %v", ev)
	}
}

func TestRestoreLegacyCheckpointKeepsCurrentIndex(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "m")
	ckptUpdateStore(f.rt, "wt-1", func(s *ckptStore) error { s.find(cp.ID).StartIndexCommit = nil; return nil })
	f.write("README", "staged later\n")
	gitT(t, f.repo, "add", "README")

	f.mustCall("restore_ai_checkpoint", f.ids(cp.ID))
	if f.read("README") != "hi\n" || !strings.Contains(gitT(t, f.repo, "diff", "--cached"), "+staged later") {
		t.Fatal("legacy restore must restore the tree and keep the current index")
	}
}

func TestRestoreCheckpointFile(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "m")
	f.write("README", "mutated\n")
	f.write("dir/new.txt", "new\n")
	gitT(t, f.repo, "add", "dir/new.txt")
	f.takeEvents()

	if out := f.mustCall("restore_ai_checkpoint_file", f.withExtra(cp.ID, `"filePath":"README"`)); out != "null" || f.read("README") != "hi\n" {
		t.Fatalf("README not restored (%s)", out)
	}
	f.mustCall("restore_ai_checkpoint_file", f.withExtra(cp.ID, `"filePath":"dir/new.txt"`))
	if f.exists("dir/new.txt") || strings.Contains(gitT(t, f.repo, "status", "--porcelain"), "new.txt") {
		t.Fatal("created file must be removed and unstaged")
	}
	f.write("tree/a/b.txt", "x\n")
	f.mustCall("restore_ai_checkpoint_file", f.withExtra(cp.ID, `"filePath":"tree"`))
	if f.exists("tree") {
		t.Fatal("created directory must be removed")
	}
	if ev := f.takeEvents(); len(ev) != 3 || ev[0] != gitStatusInvalidated {
		t.Fatalf("events %v", ev)
	}
	for _, bad := range []string{"../outside.txt", "/tmp/outside.txt", "./README", ""} {
		_, err := f.call("restore_ai_checkpoint_file", f.withExtra(cp.ID, fmt.Sprintf(`"filePath":%q`, bad)))
		if err == nil || err.Error() != "Invalid checkpoint file path: "+bad {
			t.Errorf("%q: got %v", bad, err)
		}
	}
}

func TestValidatedRestorePathRejectsSymlinkOutsideWorktree(t *testing.T) {
	f := newCkptFixture(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(f.repo, "outside-link")); err != nil {
		t.Skip(err)
	}
	if _, err := ckptValidatedRestorePath(f.repo, "outside-link"); err == nil || err.Error() != "Checkpoint file path escapes the worktree: outside-link" {
		t.Fatalf("got %v", err)
	}
	if got, err := ckptValidatedRestorePath(f.repo, "a/./b"); err != nil || !strings.HasSuffix(got, filepath.Join("a", "b")) {
		t.Fatalf("interior . is allowed like Rust's Path::components: %q %v", got, err)
	}
}

func TestAnalyzeAndRestoreTurn(t *testing.T) {
	f := newCkptFixture(t)
	f.write("a.txt", "a0\n")
	f.write("b.txt", "b0\n")
	f.write("c.txt", "c0\n")
	gitT(t, f.repo, "add", ".")
	gitT(t, f.repo, "commit", "-m", "base")

	first := f.create("s1", "turn one")
	f.write("a.txt", "a1\n")
	f.write("b.txt", "b1\n")
	f.write("c.txt", "c1\n")
	f.write("added.txt", "new\n")
	f.finalize(first.ID)

	second := f.create("s2", "turn two")
	f.write("b.txt", "b2\n")
	f.finalize(second.ID)
	f.write("c.txt", "user edit\n")
	ckptUpdateStore(f.rt, "wt-1", func(s *ckptStore) error { s.find(second.ID).CreatedAt++; return nil })

	analysis := ckptDecode[CheckpointRestoreAnalysis](t, f.mustCall("analyze_ai_checkpoint_restore", f.ids(first.ID)))
	status := map[string]RestorePathStatus{}
	for _, p := range analysis.Paths {
		status[p.Path] = p.Status
	}
	want := map[string]RestorePathStatus{"a.txt": RestoreClean, "added.txt": RestoreClean, "b.txt": RestoreConflictedLaterActivity, "c.txt": RestoreConflictedWorkingTree}
	if fmt.Sprint(status) != fmt.Sprint(want) || analysis.CleanCount != 2 || analysis.ConflictCount != 2 || analysis.OpenCheckpoint {
		t.Fatalf("analysis %+v", analysis)
	}
	if !slices.Equal(analysis.OverlappingSessionIDs, []string{"s2"}) {
		t.Fatalf("overlapping %v", analysis.OverlappingSessionIDs)
	}
	raw := f.mustCall("analyze_ai_checkpoint_restore", f.ids(first.ID))
	if !strings.Contains(raw, `"status":"conflictedLaterActivity"`) || !strings.Contains(raw, `"laterSessionIds":[]`) || !strings.Contains(raw, `"turnStatus":"added"`) {
		t.Fatalf("json %s", raw)
	}
	f.takeEvents()

	result := ckptDecode[RestoreTurnResult](t, f.mustCall("restore_ai_checkpoint_turn", f.ids(first.ID)))
	slices.Sort(result.RestoredPaths)
	slices.Sort(result.SkippedPaths)
	if result.Mode != RestoreCleanOnly || !slices.Equal(result.RestoredPaths, []string{"a.txt", "added.txt"}) || !slices.Equal(result.SkippedPaths, []string{"b.txt", "c.txt"}) {
		t.Fatalf("clean-only %+v", result)
	}
	if f.read("a.txt") != "a0\n" || f.exists("added.txt") || f.read("b.txt") != "b2\n" || f.read("c.txt") != "user edit\n" {
		t.Fatal("clean-only restore touched the wrong files")
	}
	if ev := f.takeEvents(); !slices.Equal(ev, []string{gitStatusInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	if got := ckptDecode[AiCheckpoint](t, f.mustCall("get_ai_checkpoint", f.ids(first.ID))); got.Status != CheckpointRestored {
		t.Fatalf("status %s", got.Status)
	}

	all := ckptDecode[RestoreTurnResult](t, f.mustCall("restore_ai_checkpoint_turn", f.withExtra(first.ID, `"mode":"all"`)))
	if all.Mode != RestoreAllTurnFiles || len(all.RestoredPaths) != 4 || f.read("b.txt") != "b0\n" || f.read("c.txt") != "c0\n" {
		t.Fatalf("all %+v", all)
	}
}

func TestRestoreTurnWithoutChangesFails(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "m")
	f.finalize(cp.ID)
	_, err := f.call("restore_ai_checkpoint_turn", f.ids(cp.ID))
	if err == nil || err.Error() != "No turn file list available for this checkpoint (empty or not finalized)" {
		t.Fatalf("got %v", err)
	}
}

func TestAnalyzeFlagsBinaryContent(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "m")
	f.write("bin.dat", "\xff\xfe\x00")
	f.finalize(cp.ID)
	a := ckptDecode[CheckpointRestoreAnalysis](t, f.mustCall("analyze_ai_checkpoint_restore", f.ids(cp.ID)))
	if len(a.Paths) != 1 || a.Paths[0].Status != RestoreBinaryOrUnreadable {
		t.Fatalf("got %+v", a)
	}
}

func TestApplyRestoreProposal(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "m")
	f.write("keep.txt", "x\n")
	f.write("gone.txt", "y\n")
	f.write("README", "turn\n")
	f.takeEvents()

	out := f.mustCall("apply_ai_checkpoint_restore_proposal", f.withExtra(cp.ID, `"files":[
		{"path":"nested/w.txt","action":"write","content":"written"},
		{"path":"gone.txt","action":"delete"},
		{"path":"keep.txt","action":"skip","reason":"later work"},
		{"path":"nocontent.txt","action":"write"},
		{"path":"../escape.txt","action":"delete"}
	],"also_restore_clean_paths":["README"]`))
	res := ckptDecode[ApplyRestoreProposalResult](t, out)
	if !slices.Equal(res.AppliedPaths, []string{"README", "nested/w.txt", "gone.txt"}) || !slices.Equal(res.SkippedPaths, []string{"keep.txt"}) {
		t.Fatalf("result %s", out)
	}
	if !slices.Equal(res.Errors, []string{"nocontent.txt: write action missing content", "../escape.txt: Invalid checkpoint file path: ../escape.txt"}) {
		t.Fatalf("errors %q", res.Errors)
	}
	if f.read("nested/w.txt") != "written" || f.exists("gone.txt") || !f.exists("keep.txt") || f.read("README") != "hi\n" {
		t.Fatal("files not applied")
	}
	if ev := f.takeEvents(); !slices.Equal(ev, []string{gitStatusInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	if _, err := f.call("apply_ai_checkpoint_restore_proposal", f.withExtra(cp.ID, `"files":[{"path":"a","action":"merge"}]`)); err == nil || !strings.Contains(err.Error(), "unknown variant `merge`") {
		t.Fatalf("got %v", err)
	}
	if _, err := f.call("apply_ai_checkpoint_restore_proposal", f.ids(cp.ID)); err == nil || err.Error() != "Missing field: files" {
		t.Fatalf("got %v", err)
	}
}

func TestProposeRestore(t *testing.T) {
	f := newCkptFixture(t)
	cp := f.create("s1", "make b better")
	f.write("README", "turn\n")
	f.finalize(cp.ID)

	clean := ckptDecode[CheckpointRestoreProposal](t, f.mustCall("propose_ai_checkpoint_restore", f.ids(cp.ID)))
	if clean.Summary != "No conflicted files — clean paths can be restored deterministically." || !slices.Equal(clean.CleanPaths, []string{"README"}) || clean.Files == nil {
		t.Fatalf("clean %+v", clean)
	}

	f.write("README", "user edit\n") // working tree drifts from the turn's end
	t.Cleanup(func() { GenerateCheckpointRestoreJSON = nil })
	GenerateCheckpointRestoreJSON = nil
	if _, err := f.call("propose_ai_checkpoint_restore", f.ids(cp.ID)); err == nil {
		t.Fatal("conflicts without an AI backend must fail")
	}

	var got CheckpointRestoreRequest
	GenerateCheckpointRestoreJSON = func(_ *core.Runtime, req CheckpointRestoreRequest) (string, error) {
		got = req
		return `{"summary":"undo","files":[{"path":"README","action":"WRITE","content":"user edit\n"},{"path":"evil/../b.ts","action":"delete"}]}`, nil
	}
	p := ckptDecode[CheckpointRestoreProposal](t, f.mustCall("propose_ai_checkpoint_restore", f.ids(cp.ID)))
	if p.Summary != "undo" || len(p.Files) != 1 || p.Files[0].Path != "README" || p.Files[0].Action != RestoreWrite {
		t.Fatalf("proposal %+v", p)
	}
	if got.Model != "sonnet" || got.Schema != CheckpointRestoreSchema || got.WorkingDir != f.repo || got.WorktreeID != "wt-1" {
		t.Fatalf("request %+v", got)
	}
	for _, want := range []string{"make b better", "### File 1 — `README`", "Status: ConflictedWorkingTree", "<<<<BASE\nhi\n\nBASE>>>>", "<<<<CURRENT\nuser edit\n\nCURRENT>>>>", "Missing: base=false a_end=false current=false"} {
		if !strings.Contains(got.Prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}

	GenerateCheckpointRestoreJSON = func(*core.Runtime, CheckpointRestoreRequest) (string, error) { return `{"files":[]}`, nil }
	if _, err := f.call("propose_ai_checkpoint_restore", f.ids(cp.ID)); err == nil || !strings.HasPrefix(err.Error(), "Failed to parse AI restore proposal: ") {
		t.Fatalf("got %v", err)
	}
}

func TestParseUnifiedDiffPaths(t *testing.T) {
	raw := "diff --git a/file with spaces.txt b/file with spaces.txt\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\r\n+b\n" +
		"diff --git \"a/\\346\\227\\245.txt\" \"b/\\346\\227\\245.txt\"\nnew file mode 100644\n" +
		"diff --git a/old.txt b/new.txt\nrename from old.txt\nrename to new.txt\n"
	files := ParseUnifiedDiff(raw)
	if len(files) != 3 {
		t.Fatalf("got %d files", len(files))
	}
	if files[0].Path != "file with spaces.txt" || files[0].Hunks[0].Lines[0].Content != "a" || files[0].Additions != 1 || files[0].Deletions != 1 {
		t.Fatalf("file 0 %+v", files[0])
	}
	if files[1].Path != "日.txt" || files[1].Status != "added" {
		t.Fatalf("file 1 %+v", files[1])
	}
	if files[2].Path != "new.txt" || files[2].Status != "renamed" || *files[2].OldPath != "old.txt" {
		t.Fatalf("file 2 %+v", files[2])
	}
}

func TestCheckpointStoreLockIsSharedPerWorktree(t *testing.T) {
	if ckptLock("worktree-a") != ckptLock("worktree-a") || ckptLock("worktree-a") == ckptLock("worktree-b") {
		t.Fatal("locks must be per worktree")
	}
}

func TestStorePathSanitizesWorktreeID(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	path, err := ckptStorePath(rt, "../é/x")
	if err != nil || filepath.Base(path) != "_____x.json" || filepath.Dir(path) != filepath.Join(rt.DataDir, "ai-checkpoints") {
		t.Fatalf("got %s %v", path, err)
	}
}
