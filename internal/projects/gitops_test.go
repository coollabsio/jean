package projects

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// gopFixture is a project repo on main plus a "feature" worktree registered
// as worktree "w".
type gopFixture struct {
	h              *harness
	repo, worktree string
}

func newGopFixture(t *testing.T) *gopFixture {
	t.Helper()
	root := t.TempDir()
	repo := initRepo(t, filepath.Join(root, "repo"))
	worktree := filepath.Join(root, "wt")
	gitT(t, repo, "worktree", "add", "-b", "feature", worktree)
	h := newHarness(t)
	h.save(&ProjectsData{
		Projects: []Project{{ID: "p", Name: "repo", Path: repo, DefaultBranch: "main"}},
		Worktrees: []Worktree{
			{ID: "base", ProjectID: "p", Name: "main", Path: repo, Branch: "main", SessionType: SessionBase},
			{ID: "w", ProjectID: "p", Name: "feature", Path: worktree, Branch: "feature", BaseBranch: core.Ptr("main")},
		},
	})
	return &gopFixture{h: h, repo: repo, worktree: worktree}
}

func gopWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gopCommit(t *testing.T, dir, name, content string) {
	t.Helper()
	gopWrite(t, dir, name, content)
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-m", "edit "+name)
}

func TestMergeWorktreeToBaseCommitsMergesAndCleansUp(t *testing.T) {
	f := newGopFixture(t)
	gopCommit(t, f.worktree, "feature.txt", "committed\n")
	gopWrite(t, f.worktree, "pending.txt", "uncommitted\n")

	var calledWith string
	GenerateMergeCommitMessage = func(_ *core.Runtime, path, id string) (string, error) {
		calledWith = id + " " + gitT(t, path, "diff", "--cached", "--name-only")
		return "feat: AI message", nil
	}
	var cancelled []string
	CancelWorktreeProcesses = func(_ *core.Runtime, id string) { cancelled = append(cancelled, id) }
	t.Cleanup(func() { GenerateMergeCommitMessage, CancelWorktreeProcesses = nil, nil })

	got := decode[MergeWorktreeResponse](t, f.h.mustCall("merge_worktree_to_base", `{"worktreeId":"w","mergeType":"merge"}`))
	if !got.Success || !got.CleanedUp || got.Conflicts != nil || got.ConflictDiff != nil {
		t.Fatalf("got %+v", got)
	}
	if head := gitT(t, f.repo, "rev-parse", "HEAD"); deref(got.CommitHash) != head {
		t.Fatalf("commit hash %v, HEAD %s", got.CommitHash, head)
	}
	if calledWith != "w pending.txt" {
		t.Fatalf("message hook saw %q", calledWith)
	}
	if merge, feature := gitT(t, f.repo, "log", "-1", "--format=%s"), gitT(t, f.repo, "log", "-1", "--format=%s", "HEAD^2"); merge != "Merge branch 'feature'" || feature != "feat: AI message" {
		t.Fatalf("merge %q, feature tip %q", merge, feature)
	}
	for _, name := range []string{"feature.txt", "pending.txt"} {
		if !platform.Exists(filepath.Join(f.repo, name)) {
			t.Errorf("%s not merged into main", name)
		}
	}
	if platform.Exists(f.worktree) || gitSucceeds(f.repo, "rev-parse", "--verify", "refs/heads/feature") {
		t.Fatal("worktree directory and branch are removed")
	}
	if f.h.load().FindWorktree("w") != nil {
		t.Fatal("worktree is removed from storage")
	}
	if !slices.Equal(cancelled, []string{"w"}) {
		t.Fatalf("cancelled %v", cancelled)
	}
	want := []string{
		`worktree:deleting {"id":"w","project_id":"p"}`,
		`worktree:deleted {"id":"w","project_id":"p"}`,
	}
	if ev := f.h.takeEvents(); !slices.Equal(ev, want) {
		t.Fatalf("events %v", ev)
	}
}

func TestMergeWorktreeToBaseFallbackMessageAndSquash(t *testing.T) {
	f := newGopFixture(t)
	gopCommit(t, f.worktree, "a.txt", "a\n")
	gopWrite(t, f.worktree, "b.txt", "b\n")
	got := decode[MergeWorktreeResponse](t, f.h.mustCall("merge_worktree_to_base", `{"worktreeId":"w","mergeType":"squash"}`))
	if !got.Success {
		t.Fatalf("got %+v", got)
	}
	if subjects := gitT(t, f.repo, "log", "--format=%s", "-2"); subjects != "Squashed commit from 'feature'\ninit" {
		t.Fatalf("squash makes one commit on main, got %q", subjects)
	}
}

func TestMergeWorktreeToBaseRebase(t *testing.T) {
	f := newGopFixture(t)
	gopCommit(t, f.repo, "main.txt", "main\n")
	gopCommit(t, f.worktree, "feature.txt", "feature\n")
	got := decode[MergeWorktreeResponse](t, f.h.mustCall("merge_worktree_to_base", `{"worktreeId":"w","mergeType":"rebase"}`))
	if !got.Success {
		t.Fatalf("got %+v", got)
	}
	if subjects := gitT(t, f.repo, "log", "--format=%s"); subjects != "edit feature.txt\nedit main.txt\ninit" {
		t.Fatalf("rebase keeps history linear, got %q", subjects)
	}
}

func TestMergeWorktreeToBaseConflictLeavesWorktree(t *testing.T) {
	for _, mergeType := range []string{"merge", "rebase"} {
		t.Run(mergeType, func(t *testing.T) {
			f := newGopFixture(t)
			gopCommit(t, f.repo, "README", "main side\n")
			gopCommit(t, f.worktree, "README", "feature side\n")
			got := decode[MergeWorktreeResponse](t, f.h.mustCall("merge_worktree_to_base",
				`{"worktreeId":"w","mergeType":"`+mergeType+`"}`))
			if got.Success || got.CleanedUp || got.CommitHash != nil || !slices.Equal(got.Conflicts, []string{"README"}) ||
				!strings.Contains(deref(got.ConflictDiff), "<<<<<<<") {
				t.Fatalf("got %+v", got)
			}
			if hasUncommittedChanges(f.repo) || hasUncommittedChanges(f.worktree) {
				t.Fatal("the merge or rebase is aborted")
			}
			if f.h.load().FindWorktree("w") == nil || !platform.Exists(f.worktree) {
				t.Fatal("worktree stays for resolution")
			}
		})
	}
}

func TestMergeWorktreeToBaseErrors(t *testing.T) {
	f := newGopFixture(t)
	for args, want := range map[string]string{
		`{"worktreeId":"w"}`:                        "Missing field: merge_type",
		`{"worktreeId":"w","mergeType":"octopus"}`:  "Missing field: merge_type",
		`{"worktreeId":"nope","mergeType":"merge"}`: "Worktree not found: nope",
		`{"worktreeId":"base","mergeType":"merge"}`: "Cannot merge base branch into itself",
	} {
		if _, err := f.h.call("merge_worktree_to_base", args); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}

	data := f.h.load()
	data.FindWorktree("w").PRNumber = core.Ptr(uint32(7))
	f.h.save(data)
	if _, err := f.h.call("merge_worktree_to_base", `{"worktreeId":"w","mergeType":"merge"}`); err == nil ||
		err.Error() != "Cannot merge locally while a PR is open. Close or merge the PR on GitHub first." {
		t.Fatalf("got %v", err)
	}

	data.FindWorktree("w").PRNumber = nil
	f.h.save(data)
	gopWrite(t, f.repo, "README", "dirty\n")
	if _, err := f.h.call("merge_worktree_to_base", `{"worktreeId":"w","mergeType":"merge"}`); err == nil ||
		err.Error() != "Cannot merge: there are uncommitted changes in the base branch. Please commit or stash them first." {
		t.Fatalf("got %v", err)
	}
}

func TestGetMergeConflicts(t *testing.T) {
	f := newGopFixture(t)
	if got := f.h.mustCall("get_merge_conflicts", `{"worktreeId":"w"}`); got != `{"has_conflicts":false,"conflicts":[],"conflict_diff":""}` {
		t.Fatalf("got %s", got)
	}
	gopCommit(t, f.repo, "README", "main side\n")
	gopCommit(t, f.worktree, "README", "feature side\n")
	if gitSucceeds(f.worktree, "merge", "main") {
		t.Fatal("merge should conflict")
	}
	got := decode[MergeConflictsResponse](t, f.h.mustCall("get_merge_conflicts", `{"worktreeId":"w"}`))
	if !got.HasConflicts || !slices.Equal(got.Conflicts, []string{"README"}) || !strings.Contains(got.ConflictDiff, "<<<<<<<") {
		t.Fatalf("got %+v", got)
	}
	if _, err := f.h.call("get_merge_conflicts", `{"worktreeId":"x"}`); err == nil || err.Error() != "Worktree not found: x" {
		t.Fatalf("got %v", err)
	}
}

// newGopRemoteFixture is a project cloned from an upstream repo, with a
// "feature" worktree registered as "w".
func newGopRemoteFixture(t *testing.T) (f *gopFixture, upstream string) {
	t.Helper()
	root := t.TempDir()
	upstream = initRepo(t, filepath.Join(root, "upstream"))
	repo := filepath.Join(root, "repo")
	gitT(t, root, "clone", "-q", upstream, repo)
	gitT(t, repo, "config", "user.email", "test@example.com")
	gitT(t, repo, "config", "user.name", "Test")
	gitT(t, repo, "config", "commit.gpgsign", "false")
	worktree := filepath.Join(root, "wt")
	gitT(t, repo, "worktree", "add", "-b", "feature", worktree)
	h := newHarness(t)
	h.save(&ProjectsData{
		Projects:  []Project{{ID: "p", Name: "repo", Path: repo, DefaultBranch: "main"}},
		Worktrees: []Worktree{{ID: "w", ProjectID: "p", Name: "feature", Path: worktree, Branch: "feature"}},
	})
	return &gopFixture{h: h, repo: repo, worktree: worktree}, upstream
}

func TestFetchAndMergeBase(t *testing.T) {
	t.Run("clean merge keeps the commit", func(t *testing.T) {
		f, upstream := newGopRemoteFixture(t)
		gopCommit(t, upstream, "upstream.txt", "new\n")
		gopCommit(t, f.worktree, "feature.txt", "feature\n")
		if got := f.h.mustCall("fetch_and_merge_base", `{"worktreeId":"w"}`); got != `{"has_conflicts":false,"conflicts":[],"conflict_diff":""}` {
			t.Fatalf("got %s", got)
		}
		if !platform.Exists(filepath.Join(f.worktree, "upstream.txt")) {
			t.Fatal("origin/main is merged into the worktree")
		}
	})
	t.Run("conflict stays for resolution", func(t *testing.T) {
		f, upstream := newGopRemoteFixture(t)
		gopCommit(t, upstream, "README", "upstream side\n")
		gopCommit(t, f.worktree, "README", "feature side\n")
		got := decode[MergeConflictsResponse](t, f.h.mustCall("fetch_and_merge_base", `{"worktreeId":"w"}`))
		if !got.HasConflicts || !slices.Equal(got.Conflicts, []string{"README"}) || !strings.Contains(got.ConflictDiff, "upstream side") {
			t.Fatalf("got %+v", got)
		}
		if !gitSucceeds(f.worktree, "rev-parse", "--verify", "MERGE_HEAD") {
			t.Fatal("the merge is left in progress")
		}
	})
	t.Run("stored base remote", func(t *testing.T) {
		f, _ := newGopRemoteFixture(t)
		data := f.h.load()
		data.FindWorktree("w").BaseRemote = core.Ptr("fork")
		f.h.save(data)
		_, err := f.h.call("fetch_and_merge_base", `{"worktreeId":"w"}`)
		if err == nil || !strings.HasPrefix(err.Error(), "Failed to fetch fork/main: ") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestSelectTargetBranch(t *testing.T) {
	// The linked PR base wins, then the worktree base, then the project default.
	if got := gopSelectTargetBranch("v4.x", "develop", "next"); got != "v4.x" {
		t.Error(got)
	}
	if got := gopSelectTargetBranch("", "develop", "next"); got != "develop" {
		t.Error(got)
	}
	if got := gopSelectTargetBranch(" ", "", "next"); got != "next" {
		t.Error(got)
	}
}

func TestRemoveWorktreeRefusesMainWorkingTree(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	if err := gopRemoveWorktree(repo, repo); err == nil || !strings.HasPrefix(err.Error(), "Refusing to remove main working tree") {
		t.Fatalf("got %v", err)
	}
	if !platform.Exists(filepath.Join(repo, "README")) {
		t.Fatal("repo is intact")
	}
	if err := gopDeleteBranch(repo, "missing"); err != nil {
		t.Fatalf("a missing branch is not an error: %v", err)
	}
}
