package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

func gsWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gsCommit(t *testing.T, repo, name, content string) {
	t.Helper()
	gsWrite(t, filepath.Join(repo, name), content)
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-m", content)
}

// gsSeedWorktree stores one project and one worktree at path.
func gsSeedWorktree(h *harness, projectPath, worktreePath string, edit func(*Worktree)) {
	w := Worktree{ID: "w1", ProjectID: "p", Name: "one", Path: worktreePath, Branch: "feature"}
	if edit != nil {
		edit(&w)
	}
	h.save(&ProjectsData{
		Projects:  []Project{{ID: "p", Name: "p", Path: projectPath, DefaultBranch: "main"}},
		Worktrees: []Worktree{w},
	})
}

func TestBaseRefDefaultsToOriginAndUsesPickedRemote(t *testing.T) {
	fork := "fork"
	if gsBaseRef(nil, "main") != "origin/main" || gsBaseRef(&fork, "main") != "fork/main" {
		t.Fatal("gsBaseRef")
	}
}

func TestGitStatusSlotCoalescesSameWorktree(t *testing.T) {
	release := gsAcquireStatusSlot("slot-test")
	if release == nil || gsAcquireStatusSlot("slot-test") != nil {
		t.Fatal("second acquire must fail while the first holds the slot")
	}
	release()
	if r := gsAcquireStatusSlot("slot-test"); r == nil {
		t.Fatal("slot must be free after release")
	} else {
		r()
	}
}

func TestOneFetchServesEveryWorktreeOfARepo(t *testing.T) {
	root := t.TempDir()
	remote := filepath.Join(root, "remote.git")
	gitT(t, root, "init", "--bare", "--initial-branch", "main", "remote.git")
	main := initRepo(t, filepath.Join(root, "main"))
	gitT(t, main, "remote", "add", "origin", remote)
	gitT(t, main, "push", "origin", "main")
	gitT(t, main, "worktree", "add", "-b", "feature", "../feature")
	feature := filepath.Join(root, "feature")

	gitT(t, root, "clone", remote, "other")
	other := filepath.Join(root, "other")
	gitT(t, other, "config", "user.email", "test@example.com")
	gitT(t, other, "config", "user.name", "Test")
	gsCommit(t, other, "a.txt", "two")
	gitT(t, other, "push", "origin", "main")
	second := gitT(t, other, "rev-parse", "HEAD")

	gsFetchRemoteBranch(main, "origin", "main")
	if got := gitT(t, feature, "rev-parse", "origin/main"); got != second {
		t.Fatalf("got %s want %s", got, second)
	}
	gsCommit(t, other, "a.txt", "three")
	gitT(t, other, "push", "origin", "main")
	if gsFetchRemoteBranch(feature, "origin", "main") {
		t.Fatal("second worktree must reuse the recent fetch")
	}
	if got := gitT(t, feature, "rev-parse", "origin/main"); got != second {
		t.Fatal("second worktree reuses the recent fetch")
	}
	if !gsClaimFetch(feature, "origin", "feature") {
		t.Fatal("another branch is not throttled")
	}
}

func TestUpstreamKeepsTheRemoteBranchName(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "remote", "add", "fork", "/nonexistent")
	gitT(t, repo, "update-ref", "refs/remotes/fork/remote-name", "HEAD")
	gitT(t, repo, "config", "branch.main.remote", "fork")
	gitT(t, repo, "config", "branch.main.merge", "refs/heads/remote-name")

	up := gsGetUpstream(repo, "main")
	if up == nil || *up != (gsUpstream{"fork/remote-name", "fork", "remote-name"}) {
		t.Fatalf("got %+v", up)
	}
	if gsGetUpstream(repo, "missing") != nil {
		t.Fatal("missing branch has no upstream")
	}
}

func TestUntrackedStatsSkipReadingLargeFiles(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gsWrite(t, filepath.Join(repo, "small.txt"), "1\n2\n3\n")
	gsWrite(t, filepath.Join(repo, "large.log"), strings.Repeat("x\n", gsUntrackedLineCountMaxBytes))
	if a, r := gsUncommittedDiffStats(repo); a != 4 || r != 0 {
		t.Fatalf("got %d %d", a, r)
	}
}

func TestBehindAheadCountsBothSidesOfADivergence(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "checkout", "-b", "upstream")
	gsCommit(t, repo, "a.txt", "upstream")
	gitT(t, repo, "checkout", "main")
	gsCommit(t, repo, "b.txt", "local one")
	gsCommit(t, repo, "b.txt", "local two")
	if b, a := gsBehindAhead(repo, "upstream", "HEAD"); b != 1 || a != 2 {
		t.Fatalf("got %d %d", b, a)
	}
	if b, a := gsBehindAhead(repo, "missing", "HEAD"); b != 0 || a != 0 {
		t.Fatal("missing ref")
	}
}

func TestUncommittedStatsMatchTheDiffModalForRestagedFiles(t *testing.T) {
	repo := t.TempDir()
	gitT(t, repo, "init", "--initial-branch", "main")
	gitT(t, repo, "config", "user.email", "test@example.com")
	gitT(t, repo, "config", "user.name", "Test")
	gsCommit(t, repo, "file.txt", "a\n")
	gsWrite(t, filepath.Join(repo, "file.txt"), "b\n")
	gitT(t, repo, "add", ".")
	gsWrite(t, filepath.Join(repo, "file.txt"), "c\n")
	gsWrite(t, filepath.Join(repo, "new.txt"), "x\ny\n")

	diff, err := GetGitDiff(repo, "uncommitted", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	a, r := gsUncommittedDiffStats(repo)
	if a != diff.TotalAdditions || r != diff.TotalDeletions || a != 3 || r != 1 {
		t.Fatalf("stats %d/%d, diff %d/%d", a, r, diff.TotalAdditions, diff.TotalDeletions)
	}
}

func TestUnpushedFallbackUsesThePickedRemoteBase(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitT(t, repo, "checkout", "-b", "fork-base")
	gsCommit(t, repo, "README", "fork\n")
	gitT(t, repo, "update-ref", "refs/remotes/fork/main", "HEAD")
	gitT(t, repo, "checkout", "-b", "feature")
	gsCommit(t, repo, "feature.txt", "feature\n")

	fork := "fork"
	s, err := GetBranchStatus(ActiveWorktreeInfo{WorktreeID: "id", WorktreePath: repo, BaseBranch: "main", BaseRemote: &fork})
	if err != nil {
		t.Fatal(err)
	}
	if s.WorktreeAheadCount != 1 || s.UnpushedCount != 1 {
		t.Fatalf("got %+v", s)
	}
}

func TestDetachedHeadReportsTheShortCommitNotHead(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "checkout", "--detach")
	short := gitT(t, repo, "rev-parse", "HEAD")[:7]
	s, err := GetBranchStatus(ActiveWorktreeInfo{WorktreeID: "d", WorktreePath: repo, BaseBranch: "main"})
	if err != nil || s.CurrentBranch != short {
		t.Fatalf("got %+v %v", s, err)
	}
}

func TestLocalStatusDoesNotWaitForASlowRemote(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "config", "core.sshCommand", "sleep 5 #")
	gitT(t, repo, "remote", "add", "origin", "ssh://slow.invalid/repo")
	start := time.Now()
	s, err := GetBranchStatus(ActiveWorktreeInfo{WorktreeID: "slow", WorktreePath: repo, BaseBranch: "main"})
	if err != nil || s.CurrentBranch != "main" || time.Since(start) > 3*time.Second {
		t.Fatalf("got %+v %v after %v", s, err, time.Since(start))
	}
}

func TestLocalChangeFingerprintChangesOnCommitAndStage(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	initial := GetLocalChangeFingerprint(repo)
	if GetLocalChangeFingerprint(repo) != initial || !initial[0].Present {
		t.Fatal("fingerprint must be stable")
	}
	gsWrite(t, filepath.Join(repo, "README"), "two\n")
	gitT(t, repo, "add", ".")
	staged := GetLocalChangeFingerprint(repo)
	if staged == initial {
		t.Fatal("staging changes the fingerprint")
	}
	gitT(t, repo, "commit", "-m", "second")
	if GetLocalChangeFingerprint(repo) == staged {
		t.Fatal("committing changes the fingerprint")
	}
}

func TestGitBranchStatusSerialization(t *testing.T) {
	b, _ := json.Marshal(GitBranchStatus{WorktreeID: "id", BehindCount: 5, HasUpdates: true, UncommittedAdded: 10, BranchDiffAdded: 150})
	s := string(b)
	for _, want := range []string{`"has_updates":true`, `"behind_count":5`, `"uncommitted_added":10`, `"branch_diff_added":150`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	if strings.Contains(s, "base_remote") {
		t.Error("base_remote is omitted when nil")
	}
}

func TestParseHunkHeader(t *testing.T) {
	for header, want := range map[string][4]uint32{
		"@@ -1,5 +1,7 @@":               {1, 5, 1, 7},
		"@@ -0,0 +1,10 @@":              {0, 0, 1, 10},
		"@@ -1 +1 @@":                   {1, 1, 1, 1},
		"@@ -10,5 +10,7 @@ fn main() {": {10, 5, 10, 7},
		"@@ -1000,50 +1005,55 @@":       {1000, 50, 1005, 55},
		"@@ -1,10 +0,0 @@":              {1, 10, 0, 0},
		"@@ -5 +5,3 @@":                 {5, 1, 5, 3},
		"@@ -5,3 +5 @@":                 {5, 3, 5, 1},
	} {
		a, b, c, d, ok := gsParseHunkHeader(header)
		if !ok || [4]uint32{a, b, c, d} != want {
			t.Errorf("%q: got %v %v %v %v %v", header, a, b, c, d, ok)
		}
	}
	for _, bad := range []string{"", "@@", "@@ -1,5"} {
		if _, _, _, _, ok := gsParseHunkHeader(bad); ok {
			t.Errorf("%q must not parse", bad)
		}
	}
}

func TestDiffSerialization(t *testing.T) {
	old := "src/old_name.rs"
	n := uint32(10)
	file, _ := json.Marshal(DiffFile{Path: "src/new_name.rs", OldPath: &old, Status: "renamed", Hunks: []DiffHunk{}})
	line, _ := json.Marshal(DiffLine{LineType: "addition", Content: "let x = 42;", NewLineNumber: &n})
	plain, _ := json.Marshal(DiffFile{Path: "a", Status: "modified", Hunks: []DiffHunk{}})
	for s, wants := range map[string][]string{
		string(file):  {`"old_path":"src/old_name.rs"`, `"status":"renamed"`, `"hunks":[]`},
		string(line):  {`"line_type":"addition"`, `"new_line_number":10`, `"old_line_number":null`},
		string(plain): {`"old_path":null`, `"is_binary":false`},
	} {
		for _, want := range wants {
			if !strings.Contains(s, want) {
				t.Errorf("missing %s in %s", want, s)
			}
		}
	}
}

func TestUncommittedDiffWorksBeforeFirstCommit(t *testing.T) {
	repo := t.TempDir()
	gitT(t, repo, "init")
	gsWrite(t, filepath.Join(repo, "hello.txt"), "hello\n")
	d, err := GetGitDiff(repo, "uncommitted", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.BaseRef != "empty tree" || d.TargetRef != "working directory" || d.TotalAdditions != 1 ||
		len(d.Files) != 1 || d.Files[0].Path != "hello.txt" || !strings.Contains(d.RawPatch, "diff --git a/hello.txt b/hello.txt") {
		t.Fatalf("got %+v", d)
	}
}

func TestGitPathUnquoting(t *testing.T) {
	if got := gsUnescapeCStyle(`\346\227\245\346\234\254\350\252\236.md`); got != "日本語.md" {
		t.Errorf("unescape: %q", got)
	}
	for in, want := range map[string]string{
		`"a/\346\227\245.md"`:   "a/日.md",
		"a/plain.txt":           "a/plain.txt",
		`"path with \"quote\""`: `path with "quote"`,
	} {
		if got := gsUnquotePath(in); got != want {
			t.Errorf("unquote %q: %q", in, got)
		}
	}
	for line, want := range map[string]string{
		`diff --git "a/\346\227\245\346\234\254\350\252\236.md" "b/\346\227\245\346\234\254\350\252\236.md"`: "日本語.md",
		"diff --git a/file with spaces.txt b/file with spaces.txt":                                           "file with spaces.txt",
		"diff --git a/src/main.rs b/src/main.rs":                                                             "src/main.rs",
		"diff --git a/old.rs b/new.rs":                                                                       "new.rs",
	} {
		if got := gsParseDiffGitNewPath(line); got != want {
			t.Errorf("%q: got %q", line, got)
		}
	}
}

func TestParseUnifiedDiff(t *testing.T) {
	quoted := `diff --git "a/\346\227\245\346\234\254\350\252\236.md" "b/\346\227\245\346\234\254\350\252\236.md"` + "\n" +
		"new file mode 100644\nindex 0000000..45b983b\n--- /dev/null\n" +
		`+++ "b/\346\227\245\346\234\254\350\252\236.md"` + "\n@@ -0,0 +1 @@\n+hello\n"
	files := ParseUnifiedDiff(quoted)
	if len(files) != 1 || files[0].Path != "日本語.md" || files[0].Status != "added" || files[0].Additions != 1 {
		t.Fatalf("quoted: %+v", files)
	}

	spaces := "diff --git a/file with spaces.txt b/file with spaces.txt\nindex 1234567..89abcde 100644\n" +
		"--- a/file with spaces.txt\n+++ b/file with spaces.txt\n@@ -1,2 +1,2 @@\n ctx\n-old\n+new\n"
	files = ParseUnifiedDiff(spaces)
	if len(files) != 1 || files[0].Path != "file with spaces.txt" || files[0].Additions != 1 || files[0].Deletions != 1 {
		t.Fatalf("spaces: %+v", files)
	}
	lines := files[0].Hunks[0].Lines
	if len(lines) != 3 || *lines[0].OldLineNumber != 1 || *lines[1].OldLineNumber != 2 || lines[1].NewLineNumber != nil || *lines[2].NewLineNumber != 2 {
		t.Fatalf("line numbers: %+v", lines)
	}

	rename := "diff --git a/old.txt b/new.txt\nsimilarity index 100%\nrename from old.txt\nrename to new.txt\n"
	files = ParseUnifiedDiff(rename)
	if len(files) != 1 || files[0].Path != "new.txt" || deref(files[0].OldPath) != "old.txt" || files[0].Status != "renamed" {
		t.Fatalf("rename: %+v", files)
	}
	if out, _ := json.Marshal(ParseUnifiedDiff("")); string(out) != "[]" {
		t.Fatalf("empty diff must be [], got %s", out)
	}
}

func TestUncommittedDiffHandlesNonASCIIFilenames(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "config", "core.quotePath", "true")
	name := "日本語ファイル名.md"
	gsCommit(t, repo, name, "line one\n")
	gsWrite(t, filepath.Join(repo, name), "line one\nline two\n")
	untracked := "新しい.md"
	gsWrite(t, filepath.Join(repo, untracked), "new content\n")

	d, err := GetGitDiff(repo, "uncommitted", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 2 || d.Files[0].Path != name || d.Files[1].Path != untracked || d.Files[1].Status != "untracked" {
		t.Fatalf("files %+v", d.Files)
	}
	if !strings.Contains(d.RawPatch, name) || !strings.Contains(d.RawPatch, untracked) || strings.Contains(d.RawPatch, `\346`) {
		t.Fatalf("raw patch must use raw UTF-8 paths:\n%s", d.RawPatch)
	}
}

func TestGetGitDiffCommand(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitT(t, repo, "checkout", "-b", "feature")
	gsCommit(t, repo, "f.txt", "one\ntwo\n")

	var d GitDiff
	json.Unmarshal([]byte(h.mustCall("get_git_diff", argsJSON(t, map[string]any{"worktreePath": repo, "diffType": "branch"}))), &d)
	if d.BaseRef != "origin/main" || d.TargetRef != "HEAD" || d.TotalAdditions != 2 || len(d.Files) != 1 || d.Files[0].Status != "added" {
		t.Fatalf("got %+v", d)
	}
	if _, err := h.call("get_git_diff", argsJSON(t, map[string]any{"worktreePath": repo, "diffType": "nope"})); err == nil || err.Error() != "Invalid diff_type: nope" {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("get_git_diff", argsJSON(t, map[string]any{"worktreePath": repo})); err == nil || err.Error() != "Missing field: diff_type" {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("get_git_diff", argsJSON(t, map[string]any{"worktreePath": repo, "diffType": "branch", "baseBranch": "missing"})); err == nil || !strings.HasPrefix(err.Error(), "Git diff failed: ") {
		t.Fatalf("got %v", err)
	}
}

func TestParsePorcelainFilesHandlesRenames(t *testing.T) {
	got := gsParsePorcelainFiles(" M src/lib.rs\nR  old.rs -> new.rs\n?? scratch.txt\n")
	want := [][2]string{{"M", "src/lib.rs"}, {"R", "new.rs"}, {"??", "scratch.txt"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v", got)
		}
	}
}

func TestStatusBasePrefersWorktreeBase(t *testing.T) {
	base, blank := "v4.x", "  "
	w := Worktree{BaseBranch: &base}
	if gsStatusBase(&w, "next") != "v4.x" {
		t.Fatal("worktree base wins")
	}
	w.BaseBranch = &blank
	if gsStatusBase(&w, "next") != "next" {
		t.Fatal("blank base falls back")
	}
	w.BaseBranch = nil
	if gsStatusBase(&w, "next") != "next" {
		t.Fatal("nil base falls back")
	}
}

func TestGetWorktreeChangesCommand(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "checkout", "-b", "feature")
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		gsWrite(t, filepath.Join(repo, f), "x\n")
	}
	gsSeedWorktree(h, repo, repo, nil)

	var res map[string]json.RawMessage
	json.Unmarshal([]byte(h.mustCall("get_worktree_changes", `{"worktreeId":"w1","maxFiles":2}`)), &res)
	if string(res["filesTruncated"]) != "true" || string(res["files"]) != `[{"path":"a.txt","status":"??"},{"path":"b.txt","status":"??"}]` ||
		string(res["baseBranch"]) != `"main"` || string(res["branch"]) != `"feature"` {
		t.Fatalf("got %v", res)
	}
	var status GitBranchStatus
	if err := json.Unmarshal(res["status"], &status); err != nil || status.WorktreeID != "w1" || status.UncommittedAdded != 3 || status.CurrentBranch != "feature" {
		t.Fatalf("status %s", res["status"])
	}
	if _, err := h.call("get_worktree_changes", `{"worktreeId":"nope"}`); err == nil || err.Error() != "Unknown worktreeId: nope" {
		t.Fatalf("got %v", err)
	}
}

// gsEventRecorder collects events from background goroutines.
type gsEventRecorder struct {
	mu     sync.Mutex
	events []string
}

func (r *gsEventRecorder) record(rt *core.Runtime, prefix string) {
	rt.Subscribe(func(event string, payload json.RawMessage) {
		if strings.HasPrefix(event, prefix) {
			r.mu.Lock()
			r.events = append(r.events, string(payload))
			r.mu.Unlock()
		}
	})
}

func (r *gsEventRecorder) waitFor(t *testing.T, n int) []string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		r.mu.Lock()
		got := append([]string(nil), r.events...)
		r.mu.Unlock()
		if len(got) >= n {
			return got
		}
	}
	t.Fatalf("timed out waiting for %d events", n)
	return nil
}

func TestFetchWorktreesStatusEmitsAndCachesStatus(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "checkout", "-b", "renamed")
	gsWrite(t, filepath.Join(repo, "new.txt"), "1\n2\n")
	gsSeedWorktree(h, repo, repo, nil)
	var rec gsEventRecorder
	rec.record(h.rt, "git:status-update")

	if out := h.mustCall("fetch_worktrees_status", `{"projectId":"p"}`); out != "null" {
		t.Fatalf("got %s", out)
	}
	var ev map[string]any
	for _, e := range rec.waitFor(t, len(h.load().WorktreesForProject("p"))) {
		var m map[string]any
		json.Unmarshal([]byte(e), &m)
		if m["worktree_id"] == "w1" {
			ev = m
		}
	}
	if ev["cache_persisted"] != true || ev["current_branch"] != "renamed" || ev["uncommitted_added"] != float64(2) {
		t.Fatalf("event %v", ev)
	}

	// The batched cache write follows the events.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		w := h.load().FindWorktree("w1")
		if w.CachedStatusAt != nil {
			if w.Branch != "renamed" || w.Name != "one" || deref(w.CachedUncommittedAdded) != 2 {
				t.Fatalf("cached %+v", w)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("status was never cached")
		}
	}
	if _, err := h.call("fetch_worktrees_status", `{"projectId":"nope"}`); err == nil || err.Error() != "Project not found: nope" {
		t.Fatalf("got %v", err)
	}
}

func TestApplyCachedStatusRenamesBaseSessionsAndSkipsNoops(t *testing.T) {
	w := Worktree{Name: "main", Branch: "main", SessionType: SessionBase}
	s := &GitBranchStatus{CurrentBranch: "dev", AheadCount: 1, CheckedAt: 7}
	if !gsApplyCachedStatus(&w, s) || w.Name != "dev" || w.Branch != "dev" || deref(w.CachedAheadCount) != 1 || deref(w.CachedStatusAt) != 7 {
		t.Fatalf("got %+v", w)
	}
	s2 := *s
	s2.CheckedAt = 9
	if gsApplyCachedStatus(&w, &s2) || deref(w.CachedStatusAt) != 7 {
		t.Fatal("an unchanged status must not count as a change")
	}
}
