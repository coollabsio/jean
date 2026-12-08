package chatops

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// Port of purges_sessions_deleted_over_thirty_days_ago_and_keeps_recent_ones.
func TestLCCleanupDeletedItemsPurgesOldClosedSessions(t *testing.T) {
	h := newHarness(t)
	h.save(&projects.ProjectsData{Worktrees: []projects.Worktree{{
		ID: "wt-1", ProjectID: "project", Name: "base", Path: t.TempDir(), Branch: "main",
		CreatedAt: 1, SessionType: projects.SessionBase,
	}}})
	now := core.NowSecs()
	oldID := lcAddSession(t, h.rt, "wt-1", "old", 0, core.Ptr(now-31*86400))
	youngID := lcAddSession(t, h.rt, "wt-1", "young", 0, core.Ptr(now-86400))
	oldDir, youngDir := lcSessionDir(t, h.rt, oldID), lcSessionDir(t, h.rt, youngID)
	if !platform.Exists(filepath.Join(oldDir, "metadata.json")) {
		t.Fatal("fixture metadata missing")
	}

	result := decode[CleanupResult](t, h.mustCall("cleanup_deleted_items", `{}`))
	if result.DeletedSessions != 1 || result.DeletedWorktrees != 0 {
		t.Fatalf("result %+v", result)
	}
	index, err := store.LoadIndex(h.rt, "wt-1")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range index.Sessions {
		ids = append(ids, s.ID)
	}
	if !reflect.DeepEqual(ids, []string{youngID}) {
		t.Fatalf("index sessions %v, want [%s]", ids, youngID)
	}
	if platform.Exists(oldDir) {
		t.Error("purged session data dir still exists")
	}
	if !platform.Exists(filepath.Join(youngDir, "metadata.json")) {
		t.Error("young session purged")
	}
}

// Worktrees an older Jean archived go once they pass the retention window:
// record, checkout, branch and sessions. Younger ones stay.
func TestLCCleanupDeletedItemsDrainsLegacyArchivedWorktrees(t *testing.T) {
	f := newLCFixture(t, func(w *projects.Worktree) { w.ArchivedAt = core.Ptr(core.NowSecs() - 40*86400) })
	recent := filepath.Join(filepath.Dir(f.checkout), "recent")
	if err := createWorktree(f.repo, recent, "recent", "main"); err != nil {
		t.Fatal(err)
	}
	data := f.h.load()
	data.AddWorktree(projects.Worktree{ID: "wt-recent", ProjectID: "p1", Name: "recent", Path: recent, Branch: "recent", ArchivedAt: core.Ptr(core.NowSecs() - 5*86400)})
	f.h.save(data)
	sessionDir := lcSessionDir(t, f.h.rt, lcAddSession(t, f.h.rt, "wt", "s", 0, nil))

	raw := f.h.mustCall("cleanup_deleted_items", `null`)
	result := decode[CleanupResult](t, raw)
	if result.DeletedWorktrees != 1 {
		t.Fatalf("result %s", raw)
	}
	if want := `{"deleted_worktrees":1,"deleted_sessions":0,"deleted_contexts":0,"deleted_orphan_indexes":0}`; raw != want {
		t.Fatalf("result %s, want %s", raw, want)
	}
	after := f.h.load()
	if after.FindWorktree("wt") != nil || after.FindWorktree("wt-recent") == nil {
		t.Fatal("wrong worktrees drained")
	}
	if platform.Exists(f.checkout) || f.branchExists("feature") {
		t.Error("expired checkout or branch kept")
	}
	if !platform.Exists(recent) || !f.branchExists("recent") {
		t.Error("recent archived worktree removed")
	}
	if platform.Exists(sessionDir) || platform.Exists(lcIndexPath(t, f.h.rt, "wt")) {
		t.Error("expired worktree's sessions kept")
	}
	if !platform.Exists(filepath.Join(f.repo, "README")) {
		t.Error("project checkout damaged")
	}
}
