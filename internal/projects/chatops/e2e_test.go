package chatops

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// TestWorktreeLifecycleEndToEnd drives the core user flow across files:
// create_worktree with a jean.json setup and teardown script, then
// delete_worktree, through core.Dispatch only.
func TestWorktreeLifecycleEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh scripts")
	}
	t.Setenv("SHELL", "/bin/sh")
	h := newHarness(t)
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	commitFile(t, repo, "jean.json", `{"scripts":{"setup":"echo set > setup.txt; echo ok","teardown":"echo bye > \"$JEAN_ROOT_PATH/teardown.txt\""}}`)
	h.save(&projects.ProjectsData{Projects: []projects.Project{{
		ID: "p", Name: "repo", Path: repo, DefaultBranch: "main", WorktreesDir: core.Ptr(t.TempDir()),
	}}})

	pending := decode[projects.Worktree](t, h.mustCall("create_worktree", `{"projectId":"p","customName":"lifecycle"}`))
	h.waitEvent("worktree:setup_complete")
	w := h.load().FindWorktree(pending.ID)
	if w == nil || w.Branch != "lifecycle" || deref(w.SetupSuccess) != true || deref(w.SetupOutput) != "ok" {
		t.Fatalf("created record %+v", w)
	}
	if !platform.Exists(filepath.Join(w.Path, "setup.txt")) || !branchExists(repo, "lifecycle") {
		t.Fatal("setup script did not run in the new checkout, or the branch is missing")
	}

	h.mustCall("delete_worktree", `{"worktreeId":"`+pending.ID+`"}`)
	h.waitEvent("worktree:deleted")
	if h.load().FindWorktree(pending.ID) != nil || platform.Exists(w.Path) || branchExists(repo, "lifecycle") {
		t.Fatal("record, checkout or branch left after delete")
	}
	if !platform.Exists(filepath.Join(repo, "teardown.txt")) {
		t.Fatal("teardown script did not run")
	}
}
