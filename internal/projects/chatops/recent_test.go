package chatops

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// lcRecentFixture stores two projects and a folder with worktrees whose
// sessions cover every filter of get_recent_worktrees. ids maps a label to
// the session id.
func lcRecentFixture(t *testing.T) (*harness, map[string]string) {
	t.Helper()
	h := newHarness(t)
	dir := func() string { return t.TempDir() }
	archived := uint64(1)
	autoFix := projects.OriginAutoFix
	h.save(&projects.ProjectsData{
		Projects: []projects.Project{
			{ID: "p1", Name: "Alpha", Path: dir(), DefaultBranch: "main"},
			{ID: "p2", Name: "Beta", Path: dir(), DefaultBranch: "main"},
			{ID: "f", Name: "Folder", IsFolder: true},
		},
		Worktrees: []projects.Worktree{
			{ID: "w1", ProjectID: "p1", Name: "w1", Path: dir(), Branch: "w1", CreatedAt: 10,
				CachedUncommittedAdded: core.Ptr(uint32(1)), CachedUncommittedRemoved: core.Ptr(uint32(2)),
				CachedBranchDiffAdded: core.Ptr(uint32(3)), CachedBranchDiffRemoved: core.Ptr(uint32(4))},
			{ID: "w0", ProjectID: "p1", Name: "w0", Path: dir(), Branch: "w0", CreatedAt: 10},
			{ID: "w2", ProjectID: "p2", Name: "main", Path: dir(), Branch: "main", CreatedAt: 20, SessionType: projects.SessionBase,
				CachedUncommittedAdded: core.Ptr(uint32(5)), CachedUncommittedRemoved: core.Ptr(uint32(6)),
				CachedBranchDiffAdded: core.Ptr(uint32(7)), CachedBranchDiffRemoved: core.Ptr(uint32(8))},
			{ID: "wfix", ProjectID: "p1", Name: "fix", Path: dir(), Branch: "fix", CreatedAt: 30, Origin: &autoFix},
			{ID: "warch", ProjectID: "p1", Name: "arch", Path: dir(), Branch: "arch", CreatedAt: 30, ArchivedAt: &archived},
			{ID: "wbad", ProjectID: "p2", Name: "bad", Path: dir(), Branch: "bad", CreatedAt: 30},
		},
	})
	ids := map[string]string{
		"s1":     lcAddSession(t, h.rt, "w1", "s1", 100, nil),
		"closed": lcAddSession(t, h.rt, "w1", "closed", 500, core.Ptr(uint64(600))),
		"empty":  lcAddSession(t, h.rt, "w1", "empty", 0, nil),
		"s0":     lcAddSession(t, h.rt, "w0", "s0", 100, nil),
		"s5":     lcAddSession(t, h.rt, "w2", "s5", 100, nil),
		"s6":     lcAddSession(t, h.rt, "w2", "s6", 300, nil),
		"fix":    lcAddSession(t, h.rt, "wfix", "fix", 1000, nil),
		"arch":   lcAddSession(t, h.rt, "warch", "arch", 1000, nil),
	}
	writeFile(t, lcIndexPath(t, h.rt, "wbad"), "{not json")
	return h, ids
}

type lcRecentPage struct {
	Items []struct {
		ProjectID      string              `json:"projectId"`
		ProjectName    string              `json:"projectName"`
		Worktree       projects.Worktree   `json:"worktree"`
		Session        struct{ ID string } `json:"session"`
		LastActivityAt uint64              `json:"lastActivityAt"`
		Added          uint32              `json:"added"`
		Removed        uint32              `json:"removed"`
	} `json:"items"`
	Total             int      `json:"total"`
	FailedWorktreeIDs []string `json:"failedWorktreeIds"`
}

func (p lcRecentPage) sessionIDs() []string {
	out := []string{}
	for _, item := range p.Items {
		out = append(out, item.Session.ID)
	}
	return out
}

func TestLCGetRecentWorktreesOrderingAndPaging(t *testing.T) {
	h, ids := lcRecentFixture(t)
	get := func(args string) lcRecentPage {
		t.Helper()
		return decode[lcRecentPage](t, h.mustCall("get_recent_worktrees", args))
	}
	want := func(page lcRecentPage, labels ...string) {
		t.Helper()
		expected := []string{}
		for _, l := range labels {
			expected = append(expected, ids[l])
		}
		if got := page.sessionIDs(); !reflect.DeepEqual(got, expected) {
			names := map[string]string{}
			for l, id := range ids {
				names[id] = l
			}
			var gotNames []string
			for _, id := range got {
				gotNames = append(gotNames, names[id])
			}
			t.Fatalf("sessions %v, want %v", gotNames, labels)
		}
	}

	all := get(`{}`)
	// Newest activity first; ties go to the newer worktree, then the lower id.
	want(all, "s6", "s5", "s0", "s1")
	if all.Total != 4 || !reflect.DeepEqual(all.FailedWorktreeIDs, []string{"wbad"}) {
		t.Fatalf("total %d failed %v", all.Total, all.FailedWorktreeIDs)
	}
	first := all.Items[0]
	if first.ProjectID != "p2" || first.ProjectName != "Beta" || first.Worktree.ID != "w2" || first.LastActivityAt != 300 {
		t.Fatalf("first item %+v", first)
	}
	// The base session counts only uncommitted changes; a worktree adds its branch diff.
	if first.Added != 5 || first.Removed != 6 || all.Items[3].Added != 4 || all.Items[3].Removed != 6 {
		t.Fatalf("diff counts: base %d/%d, w1 %d/%d", first.Added, first.Removed, all.Items[3].Added, all.Items[3].Removed)
	}

	want(get(`{"limit":2}`), "s6", "s5")
	want(get(`{"offset":2,"limit":1}`), "s0")
	if page := get(`{"offset":10}`); len(page.Items) != 0 || page.Total != 4 {
		t.Fatalf("past the end: %+v", page)
	}
	want(get(`{"limit":0}`), "s6")
	// The page grows to hold every session active after activeSince.
	want(get(`{"limit":1,"activeSince":50}`), "s6", "s5", "s0", "s1")
	want(get(`{"limit":1,"activeSince":200}`), "s6")
	// Included sessions outside the page are appended once.
	want(get(`{"limit":1,"includeSessionIds":["`+ids["s1"]+`","`+ids["s6"]+`","`+ids["fix"]+`"]}`), "s6", "s1")
	// Folders never match; project filters narrow the rows.
	p1 := get(`{"projectIds":["p1","f"]}`)
	want(p1, "s0", "s1")
	if p1.Total != 2 || len(p1.FailedWorktreeIDs) != 0 {
		t.Fatalf("p1 filter: %+v", p1)
	}

	// Rust's dispatch also reads the snake_case keys.
	want(get(`{"project_ids":["p1"],"active_since":150,"limit":1}`), "s0")

	// Empty results are arrays, not null.
	raw := h.mustCall("get_recent_worktrees", `{"projectIds":[]}`)
	if raw != `{"items":[],"total":0,"failedWorktreeIds":[]}` {
		t.Fatalf("empty: %s", raw)
	}
}

func TestLCBootstrapProjectShape(t *testing.T) {
	h, ids := lcRecentFixture(t)
	raw := h.mustCall("bootstrap_project", `{"projectId":"p1"}`)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &keys); err != nil {
		t.Fatal(err)
	}
	var names []string
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"runStates", "sessionsByWorktree", "worktrees"}) {
		t.Fatalf("keys %v", names)
	}
	if string(keys["runStates"]) != "[]" {
		t.Fatalf("runStates %s", keys["runStates"])
	}

	var got struct {
		Worktrees          []projects.Worktree `json:"worktrees"`
		SessionsByWorktree map[string]struct {
			WorktreeID string `json:"worktree_id"`
			Sessions   []struct {
				ID           string  `json:"id"`
				MessageCount *uint32 `json:"message_count"`
			} `json:"sessions"`
		} `json:"sessionsByWorktree"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	var worktreeIDs []string
	for _, w := range got.Worktrees {
		if w.ProjectID != "p1" || w.ArchivedAt != nil {
			t.Fatalf("worktree %+v", w)
		}
		worktreeIDs = append(worktreeIDs, w.ID)
		if _, ok := got.SessionsByWorktree[w.ID]; !ok {
			t.Fatalf("no sessions entry for %s", w.ID)
		}
	}
	if len(got.SessionsByWorktree) != len(got.Worktrees) {
		t.Fatalf("sessions for %d worktrees, %d worktrees", len(got.SessionsByWorktree), len(got.Worktrees))
	}
	for _, id := range []string{"w1", "w0", "wfix"} {
		if !slices.Contains(worktreeIDs, id) {
			t.Fatalf("worktrees %v lack %s", worktreeIDs, id)
		}
	}
	if slices.Contains(worktreeIDs, "warch") {
		t.Fatal("archived worktree listed")
	}
	w1 := got.SessionsByWorktree["w1"]
	if w1.WorktreeID != "w1" || len(w1.Sessions) != 2 {
		t.Fatalf("w1 sessions %+v", w1)
	}
	for _, s := range w1.Sessions {
		if s.ID == ids["closed"] {
			t.Fatal("closed session listed")
		}
		if s.MessageCount == nil {
			t.Fatalf("session %s has no message count", s.ID)
		}
	}

	if out := h.mustCall("bootstrap_project", `{"projectId":"nope"}`); out != `{"worktrees":[],"sessionsByWorktree":{},"runStates":[]}` {
		t.Fatalf("unknown project: %s", out)
	}
	if _, err := h.call("bootstrap_project", `{}`); err == nil || err.Error() != "Missing field: project_id" {
		t.Fatalf("missing id: %v", err)
	}
}
