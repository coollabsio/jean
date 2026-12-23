package chatops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/background"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// lcFixture is a project repo with one Jean worktree ("wt", branch
// "feature") checked out under a temp worktrees dir.
type lcFixture struct {
	h        *harness
	repo     string
	checkout string
}

func newLCFixture(t *testing.T, mutate func(*projects.Worktree)) *lcFixture {
	t.Helper()
	h := newHarness(t)
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	base := t.TempDir()
	checkout := filepath.Join(base, "proj", "feature")
	if err := createWorktree(repo, checkout, "feature", "main"); err != nil {
		t.Fatal(err)
	}
	w := projects.Worktree{ID: "wt", ProjectID: "p1", Name: "feature", Path: checkout, Branch: "feature", CreatedAt: 1}
	if mutate != nil {
		mutate(&w)
	}
	h.save(&projects.ProjectsData{
		Projects:  []projects.Project{{ID: "p1", Name: "proj", Path: repo, DefaultBranch: "main", WorktreesDir: &base}},
		Worktrees: []projects.Worktree{w},
	})
	return &lcFixture{h: h, repo: repo, checkout: checkout}
}

// lcAddSession stores a session in a worktree, as the chat store writes it:
// its metadata and its index entry. lastMessageAt > 0 adds one completed run
// ending then; archivedAt marks it closed.
func lcAddSession(t *testing.T, rt *core.Runtime, worktreeID, name string, lastMessageAt uint64, archivedAt *uint64) string {
	t.Helper()
	m := model.NewSessionMetadata(model.NewSession(name, 0, model.BackendClaude).ID, worktreeID, name, 0)
	if lastMessageAt > 0 {
		m.Runs = []model.RunEntry{{
			RunID: "run-1", UserMessageID: "u1", UserMessage: "hi", StartedAt: lastMessageAt - 1,
			EndedAt: core.Ptr(lastMessageAt), Status: model.RunCompleted, AssistantMessageID: core.Ptr("a1"),
		}}
	}
	m.ArchivedAt = archivedAt
	// A missing index loads with a default session; start from an empty one.
	if !platform.Exists(lcIndexPath(t, rt, worktreeID)) {
		if err := store.SaveEmptyIndex(rt, worktreeID); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveMetadata(rt, &m); err != nil {
		t.Fatal(err)
	}
	session := m.ToSession()
	err := store.WithIndexMut(rt, worktreeID, func(index *model.WorktreeIndex) error {
		index.Sessions = append(index.Sessions, model.IndexEntryFromSession(&session))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func lcSessionDir(t *testing.T, rt *core.Runtime, sessionID string) string {
	t.Helper()
	dir, err := store.SessionDir(rt, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func lcIndexPath(t *testing.T, rt *core.Runtime, worktreeID string) string {
	t.Helper()
	path, err := store.IndexPath(rt, worktreeID)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *lcFixture) branchExists(name string) bool { return branchExists(f.repo, name) }

func TestLCDeleteWorktreeRemovesCheckoutBranchAndSessions(t *testing.T) {
	f := newLCFixture(t, nil)
	sid := lcAddSession(t, f.h.rt, "wt", "Session 1", 0, nil)
	sessionDir := lcSessionDir(t, f.h.rt, sid)
	if !platform.Exists(filepath.Join(sessionDir, "metadata.json")) || !platform.Exists(lcIndexPath(t, f.h.rt, "wt")) {
		t.Fatal("session fixture not on disk")
	}

	if out := f.h.mustCall("delete_worktree", `{"worktreeId":"wt"}`); out != "null" {
		t.Fatalf("delete_worktree returned %s", out)
	}
	// The record goes synchronously; the deleting event and the dispatch
	// arm's invalidation are out before the command returns.
	if f.h.load().FindWorktree("wt") != nil {
		t.Fatal("record still stored after delete_worktree returned")
	}
	if got := f.h.waitEvent("worktree:deleting"); got != `{"id":"wt","project_id":"p1"}` {
		t.Fatalf("deleting payload %s", got)
	}
	if got := f.h.waitEvent("cache:invalidate"); got != `{"keys":["projects"]}` {
		t.Fatalf("invalidation %s", got)
	}
	if got := f.h.waitEvent("worktree:deleted"); got != `{"id":"wt","project_id":"p1"}` {
		t.Fatalf("deleted payload %s", got)
	}
	if platform.Exists(f.checkout) {
		t.Error("checkout still exists")
	}
	if f.branchExists("feature") {
		t.Error("branch still exists")
	}
	if platform.Exists(sessionDir) {
		t.Error("session data still exists")
	}
	if platform.Exists(lcIndexPath(t, f.h.rt, "wt")) {
		t.Error("session index still exists")
	}
	if !platform.Exists(filepath.Join(f.repo, "README")) {
		t.Error("project checkout damaged")
	}
}

func TestLCDeleteWorktreeRunsTeardownWithJeanEnv(t *testing.T) {
	f := newLCFixture(t, nil)
	envFile := filepath.Join(t.TempDir(), "env")
	writeFile(t, filepath.Join(f.repo, "jean.json"),
		`{"scripts":{"teardown":"echo \"$JEAN_WORKSPACE_PATH|$JEAN_ROOT_PATH|$JEAN_BRANCH|$(pwd)\" > '`+envFile+`'; echo torn down"}}`)

	f.h.mustCall("delete_worktree", `{"worktreeId":"wt"}`)
	deleted := decode[projects.WorktreeDeletedEvent](t, f.h.waitEvent("worktree:deleted"))
	if deleted.TeardownOutput == nil || *deleted.TeardownOutput != "torn down" {
		t.Fatalf("teardown_output = %v", deleted.TeardownOutput)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(strings.TrimSpace(string(data)), "|")
	if len(parts) != 4 || parts[0] != f.checkout || parts[1] != f.repo || parts[2] != "feature" || parts[3] != f.checkout {
		t.Fatalf("teardown env = %q", data)
	}
	if platform.Exists(f.checkout) {
		t.Error("checkout still exists")
	}
}

// Port of delete_worktree_can_skip_failed_teardown.
func TestLCDeleteWorktreeCanSkipFailedTeardown(t *testing.T) {
	f := newLCFixture(t, nil)
	writeFile(t, filepath.Join(f.repo, "jean.json"), `{"scripts":{"teardown":"echo boom; exit 1"}}`)

	f.h.mustCall("delete_worktree", `{"worktreeId":"wt"}`)
	failure := decode[projects.WorktreeDeleteErrorEvent](t, f.h.waitEvent("worktree:delete_error"))
	if !strings.HasPrefix(failure.Error, "Teardown script failed: teardown script failed:") || !strings.Contains(failure.Error, "boom") {
		t.Fatalf("error = %q", failure.Error)
	}
	if !platform.Exists(f.checkout) || !f.branchExists("feature") {
		t.Fatal("failed teardown removed the checkout")
	}
	if f.h.load().FindWorktree("wt") == nil {
		t.Fatal("failed teardown did not restore the record")
	}

	f.h.mustCall("delete_worktree", `{"worktreeId":"wt","skipTeardown":true}`)
	f.h.waitEvent("worktree:deleted")
	if platform.Exists(f.checkout) || f.branchExists("feature") || f.h.load().FindWorktree("wt") != nil {
		t.Fatal("skip_teardown delete left the worktree behind")
	}
}

func TestLCDeleteWorktreeSkipsTeardownWhenCheckoutIsGone(t *testing.T) {
	f := newLCFixture(t, nil)
	writeFile(t, filepath.Join(f.repo, "jean.json"), `{"scripts":{"teardown":"exit 1"}}`)
	// Emptied outside Jean: the folder stays (projects.json keeps the record)
	// but holds no checkout.
	if err := os.Remove(filepath.Join(f.checkout, ".git")); err != nil {
		t.Fatal(err)
	}
	f.h.mustCall("delete_worktree", `{"worktreeId":"wt"}`)
	f.h.waitEvent("worktree:deleted")
	if f.branchExists("feature") {
		t.Error("branch still exists")
	}
}

func TestLCDeleteWorktreeRefusesBaseSessionAndProjectCheckout(t *testing.T) {
	f := newLCFixture(t, nil)
	data := f.h.load()
	base := data.FindBaseSession("p1")
	if base == nil {
		t.Fatal("no base session")
	}
	_, err := f.h.call("delete_worktree", `{"worktreeId":"`+base.ID+`"}`)
	if err == nil || err.Error() != "Cannot delete a base session. Use the project settings to manage the base branch." {
		t.Fatalf("base session: %v", err)
	}

	// A non-base record pointing at the project checkout: removeWorktree
	// refuses, the record comes back and the repo is untouched.
	data.AddWorktree(projects.Worktree{ID: "onroot", ProjectID: "p1", Name: "main", Path: f.repo, Branch: "main", CreatedAt: 2})
	f.h.save(data)
	f.h.mustCall("delete_worktree", `{"worktreeId":"onroot","skipTeardown":true}`)
	failure := decode[projects.WorktreeDeleteErrorEvent](t, f.h.waitEvent("worktree:delete_error"))
	if !strings.HasPrefix(failure.Error, "Refusing to remove main working tree") {
		t.Fatalf("error = %q", failure.Error)
	}
	if !platform.Exists(filepath.Join(f.repo, "README")) || !f.branchExists("main") {
		t.Fatal("project checkout damaged")
	}
	if f.h.load().FindWorktree("onroot") == nil {
		t.Fatal("record not restored")
	}
}

func TestLCDeleteWorktreeUnknownIdIsNoopAndArgsChecked(t *testing.T) {
	h := newHarness(t)
	if out := h.mustCall("delete_worktree", `{"worktree_id":"gone","skip_teardown":true}`); out != "null" {
		t.Fatalf("got %s", out)
	}
	for _, e := range h.eventsSnapshot() {
		if strings.HasPrefix(e, "worktree:") {
			t.Fatalf("unexpected event %s", e)
		}
	}
	if _, err := h.call("delete_worktree", `{}`); err == nil || err.Error() != "Missing field: worktree_id" {
		t.Fatalf("missing id: %v", err)
	}
	if _, err := h.call("remove_project", `{}`); err == nil || err.Error() != "Missing field: project_id" {
		t.Fatalf("missing project id: %v", err)
	}
}

func TestLCDeleteWorktreeDropsUnusedPRRemote(t *testing.T) {
	f := newLCFixture(t, func(w *projects.Worktree) { w.PRPushRemote = core.Ptr("fork-pr") })
	gitT(t, f.repo, "remote", "add", "origin", "https://example.com/origin.git")
	gitT(t, f.repo, "remote", "add", "fork-pr", "https://example.com/fork.git")
	f.h.mustCall("delete_worktree", `{"worktreeId":"wt"}`)
	if remoteExists(f.repo, "fork-pr") {
		t.Error("fork remote kept")
	}
	if !remoteExists(f.repo, "origin") {
		t.Error("origin removed")
	}
	f.h.waitEvent("worktree:deleted")
}

// =============================================================================
// remove_project
// =============================================================================

// Port of remove_project_keeps_files_on_disk_and_rejects_folders, plus the
// base session, legacy archived worktrees and links going with the project.
func TestLCRemoveProjectKeepsFilesAndRejectsFolders(t *testing.T) {
	h := newHarness(t)
	repo := filepath.Join(t.TempDir(), "repo")
	writeFile(t, filepath.Join(repo, "keep.txt"), "keep")
	archived := uint64(5)
	h.save(&projects.ProjectsData{
		Projects: []projects.Project{
			{ID: "folder", Name: "Folder", IsFolder: true},
			{ID: "project", Name: "Test", Path: repo, DefaultBranch: "main", ParentID: core.Ptr("folder")},
			{ID: "other", Name: "Other", Path: repo, DefaultBranch: "main", LinkedProjectIDs: []string{"project", "x"}},
		},
		Worktrees: []projects.Worktree{
			{ID: "base", ProjectID: "project", Name: "main", Path: repo, Branch: "main", SessionType: projects.SessionBase},
			{ID: "old", ProjectID: "project", Name: "old", Path: repo, Branch: "old", ArchivedAt: &archived},
		},
	})
	sessionDir := lcSessionDir(t, h.rt, lcAddSession(t, h.rt, "base", "Session 1", 0, nil))
	baseIndex, err := store.BaseIndexPath(h.rt, "project")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, baseIndex, "{}")

	if _, err := h.call("remove_project", `{"projectId":"folder"}`); err == nil || !strings.Contains(err.Error(), "folder") {
		t.Fatalf("folder: %v", err)
	}
	if h.load().FindProject("folder") == nil {
		t.Fatal("folder removed")
	}

	h.mustCall("remove_project", `{"projectId":"project"}`)
	data := h.load()
	if data.FindProject("project") != nil || data.FindWorktree("base") != nil || data.FindWorktree("old") != nil {
		t.Fatal("project or its worktrees still stored")
	}
	if links := data.FindProject("other").LinkedProjectIDs; len(links) != 1 || links[0] != "x" {
		t.Fatalf("links = %v", links)
	}
	if !platform.Exists(filepath.Join(repo, "keep.txt")) {
		t.Fatal("project files deleted")
	}
	if platform.Exists(sessionDir) || platform.Exists(lcIndexPath(t, h.rt, "base")) || platform.Exists(baseIndex) {
		t.Fatal("session files kept")
	}
	if got := cwWaitEvents(h, "worktree:deleted", 2); got[0] != `{"id":"base","project_id":"project"}` {
		t.Fatalf("deleted events %v", got)
	}
	if got := h.waitEvent("cache:invalidate"); got != `{"keys":["projects"]}` {
		t.Fatalf("invalidation %s", got)
	}

	if _, err := h.call("remove_project", `{"projectId":"project"}`); err == nil || err.Error() != "Project not found: project" {
		t.Fatalf("second remove: %v", err)
	}
}

func TestLCRemoveProjectRefusesActiveWorktrees(t *testing.T) {
	f := newLCFixture(t, nil)
	_, err := f.h.call("remove_project", `{"projectId":"p1"}`)
	if err == nil || err.Error() != "Cannot remove project with existing worktrees. Delete worktrees first." {
		t.Fatalf("got %v", err)
	}
	if f.h.load().FindProject("p1") == nil {
		t.Fatal("project removed")
	}
}

// =============================================================================
// PR remotes (ports of pr_remote_cleanup_tests)
// =============================================================================

func lcMinimalWorktree(id string, prPushRemote, baseRemote *string) projects.Worktree {
	return projects.Worktree{ID: id, ProjectID: "proj", Name: id, Path: "/tmp/" + id, Branch: "feature", PRPushRemote: prPushRemote, BaseRemote: baseRemote}
}

func TestLCRemoteStillReferencedChecksOtherWorktreesOnly(t *testing.T) {
	data := &projects.ProjectsData{Worktrees: []projects.Worktree{
		lcMinimalWorktree("a", core.Ptr("fork-a"), nil),
		lcMinimalWorktree("b", core.Ptr("fork-b"), nil),
		lcMinimalWorktree("c", nil, core.Ptr("fork-a")),
	}}
	if !lcRemoteStillReferenced(data, "a", "fork-a") {
		t.Error("c still bases on fork-a")
	}
	if lcRemoteStillReferenced(data, "b", "fork-b") {
		t.Error("nobody else uses fork-b")
	}
	if !lcRemoteStillReferenced(data, "c", "fork-a") {
		t.Error("a still pushes to fork-a")
	}
}

func TestLCCleanupUnusedPRRemotesRemovesOnlyUnreferencedForks(t *testing.T) {
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	gitT(t, repo, "remote", "add", "origin", "https://example.com/origin.git")
	gitT(t, repo, "remote", "add", "fork-keep", "https://example.com/keep.git")
	gitT(t, repo, "remote", "add", "fork-drop", "https://example.com/drop.git")
	gitT(t, repo, "config", "branch.main.remote", "fork-drop")
	data := &projects.ProjectsData{Worktrees: []projects.Worktree{
		lcMinimalWorktree("clearing", core.Ptr("fork-drop"), nil),
		lcMinimalWorktree("other", core.Ptr("fork-keep"), nil),
	}}

	lcCleanupUnusedPRRemotes(data, "clearing", repo, "fork-drop", "main")

	if remoteExists(repo, "fork-drop") {
		t.Error("fork-drop kept")
	}
	if !remoteExists(repo, "fork-keep") || !remoteExists(repo, "origin") {
		t.Error("referenced remote or origin removed")
	}

	// The branch's configured remote is a candidate too, and origin never is.
	gitT(t, repo, "remote", "add", "fork-branch", "https://example.com/branch.git")
	gitT(t, repo, "config", "branch.main.remote", "fork-branch")
	lcCleanupUnusedPRRemotes(data, "clearing", repo, "origin", "main")
	if remoteExists(repo, "fork-branch") || !remoteExists(repo, "origin") {
		t.Error("configured branch remote not removed, or origin removed")
	}
}

func lcMergedPRData(w projects.Worktree) *projects.ProjectsData {
	return &projects.ProjectsData{
		Projects:  []projects.Project{{ID: "proj", Name: "proj", Path: "/tmp/repo", DefaultBranch: "main"}},
		Worktrees: []projects.Worktree{w},
	}
}

func lcWorktreeWithPR(n uint32) projects.Worktree {
	w := lcMinimalWorktree("wt", nil, nil)
	w.PRNumber = core.Ptr(n)
	return w
}

func TestLCMergedPRDecision(t *testing.T) {
	if got := lcMergedPRCleanup(lcMergedPRData(lcWorktreeWithPR(7)), "wt", 7); got != lcMergedDelete {
		t.Errorf("merged PR: %v", got)
	}
	base := lcWorktreeWithPR(7)
	base.SessionType = projects.SessionBase
	if got := lcMergedPRCleanup(lcMergedPRData(base), "wt", 7); got != lcMergedClearPR {
		t.Errorf("base session: %v", got)
	}
	onRoot := lcWorktreeWithPR(7)
	onRoot.Path = "/tmp/repo"
	if got := lcMergedPRCleanup(lcMergedPRData(onRoot), "wt", 7); got != lcMergedClearPR {
		t.Errorf("repo root: %v", got)
	}
	data := lcMergedPRData(lcWorktreeWithPR(8))
	if lcMergedPRCleanup(data, "wt", 7) != lcMergedSkip || lcMergedPRCleanup(data, "gone", 8) != lcMergedSkip {
		t.Error("relinked or missing worktree not skipped")
	}
}

func lcSetAutoDelete(t *testing.T, h *harness, on bool) {
	t.Helper()
	prefs := preferences.Default()
	prefs.AutoDeleteWorktreeOnPRMerged = on
	if err := preferences.Save(context.Background(), h.rt, prefs); err != nil {
		t.Fatal(err)
	}
}

// The poller's merged-PR hook, end to end: a fake gh reports PR #7 merged,
// the background package calls the installed hook, and the worktree goes.
func TestLCMergedPRCleanupThroughBackgroundHook(t *testing.T) {
	f := newLCFixture(t, func(w *projects.Worktree) { w.PRNumber = core.Ptr(uint32(7)) })
	gitT(t, f.repo, "update-ref", "refs/remotes/origin/feature", "feature")
	lcSetAutoDelete(t, f.h, true)
	fakeGh(t, f.h, `case "$*" in
*pulls/7/reviews*) printf 'HTTP/2.0 200 OK\r\n\r\n[]' ;;
*pulls/7) printf 'HTTP/2.0 200 OK\r\n\r\n{"state":"closed","merged":true,"head":{"sha":"abc"}}' ;;
*check-runs*) printf 'HTTP/2.0 200 OK\r\n\r\n{"check_runs":[]}' ;;
*/status) printf 'HTTP/2.0 200 OK\r\n\r\n{"statuses":[]}' ;;
*) exit 1 ;;
esac`)

	background.RefreshPRStatusAfterPush(f.h.rt, "wt", f.checkout, 7, "https://github.com/o/r/pull/7")
	f.h.waitEvent("worktree:deleted")
	if platform.Exists(f.checkout) || f.h.load().FindWorktree("wt") != nil {
		t.Fatal("merged PR worktree not deleted")
	}
}

func TestLCMergedPRCleanupRespectsPreferenceAndBaseSession(t *testing.T) {
	f := newLCFixture(t, func(w *projects.Worktree) { w.PRNumber = core.Ptr(uint32(7)) })
	lcSetAutoDelete(t, f.h, false)
	if err := lcCleanupWorktreeForMergedPR(f.h.rt, "wt", 7); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if !platform.Exists(f.checkout) || f.h.load().FindWorktree("wt") == nil {
		t.Fatal("deleted with the preference off")
	}

	lcSetAutoDelete(t, f.h, true)
	data := f.h.load()
	base := data.FindBaseSession("p1")
	base.PRNumber = core.Ptr(uint32(9))
	base.PRURL = core.Ptr("https://github.com/o/r/pull/9")
	f.h.save(data)
	if err := lcCleanupWorktreeForMergedPR(f.h.rt, base.ID, 9); err != nil {
		t.Fatal(err)
	}
	after := f.h.load().FindBaseSession("p1")
	if after == nil || after.PRNumber != nil || after.PRURL != nil {
		t.Fatalf("base session PR not unlinked: %+v", after)
	}
	if got := f.h.waitEvent("cache:invalidate"); got != `{"keys":["projects"]}` {
		t.Fatalf("invalidation %s", got)
	}
	if !platform.Exists(filepath.Join(f.repo, "README")) {
		t.Fatal("project checkout damaged")
	}
}

func TestMergedPRKeepsLocalWork(t *testing.T) {
	for _, kind := range []string{"untracked", "modified", "unpushed", "active", "unknown remote"} {
		t.Run(kind, func(t *testing.T) {
			f := newLCFixture(t, func(w *projects.Worktree) { w.PRNumber = core.Ptr(uint32(7)) })
			if kind != "unknown remote" {
				gitT(t, f.repo, "update-ref", "refs/remotes/origin/feature", "feature")
			}
			switch kind {
			case "untracked":
				writeFile(t, filepath.Join(f.checkout, "notes"), "draft")
			case "modified":
				writeFile(t, filepath.Join(f.checkout, "README"), "draft")
			case "unpushed":
				gitT(t, f.checkout, "commit", "--allow-empty", "-m", "follow-up")
			case "active":
				sid := lcAddSession(t, f.h.rt, "wt", "busy", 0, nil)
				if _, ok := registry.TryAcquireSendClaim(sid); !ok {
					t.Fatal("send claim")
				}
				defer registry.ReleaseActiveSend(sid)
			}
			if err := lcCleanupWorktreeForMergedPR(f.h.rt, "wt", 7); err != nil {
				t.Fatal(err)
			}
			if f.h.load().FindWorktree("wt") == nil {
				t.Fatal("unsafe cleanup")
			}
		})
	}
}
