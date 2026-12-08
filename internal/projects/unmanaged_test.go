package projects

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

const pmSamplePorcelain = `worktree /jean-test/repo
HEAD aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
branch refs/heads/main

worktree /jean-test/repo/.worktrees/feature login
HEAD bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
branch refs/heads/feature/login

worktree /jean-test/already-imported/
HEAD cccccccccccccccccccccccccccccccccccccccc
branch refs/heads/already-imported

worktree /jean-test/archived
HEAD dddddddddddddddddddddddddddddddddddddddd
branch refs/heads/archived-feature

worktree /jean-test/detached
HEAD eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
detached

worktree /jean-test/locked
HEAD ffffffffffffffffffffffff
branch refs/heads/locked-feature
locked reason: index in use

worktree /jean-test/prunable
HEAD 1234abcd
branch refs/heads/gone
prunable gitdir file points to non-existent location

worktree /jean-test/bare-linked
HEAD 9999999999999999999999999999999999999999
bare
locked
`

func pmPaths(ws []UnmanagedWorktree) []string {
	paths := []string{}
	for _, w := range ws {
		paths = append(paths, w.Path)
	}
	return paths
}

func TestUnmanagedExcludesMainCheckoutTrackedAndArchivedPaths(t *testing.T) {
	got := pmUnmanagedListing(pmSamplePorcelain, "/jean-test/repo", []string{"/jean-test/already-imported", "/jean-test/archived/"}).Worktrees
	want := []string{
		"/jean-test/repo/.worktrees/feature login",
		"/jean-test/detached",
		"/jean-test/locked",
		"/jean-test/prunable",
		"/jean-test/bare-linked",
	}
	if !reflect.DeepEqual(pmPaths(got), want) {
		t.Fatalf("paths = %q", pmPaths(got))
	}
}

func TestUnmanagedFlagsAndShortHead(t *testing.T) {
	by := map[string]UnmanagedWorktree{}
	for _, w := range pmUnmanagedListing(pmSamplePorcelain, "/jean-test/repo", nil).Worktrees {
		by[w.Path] = w
	}
	feature := by["/jean-test/repo/.worktrees/feature login"]
	if deref(feature.Branch) != "feature/login" || feature.HeadShort != "bbbbbbb" || feature.Detached || feature.Locked || feature.Prunable || feature.Bare {
		t.Fatalf("feature = %+v", feature)
	}
	if d := by["/jean-test/detached"]; d.Branch != nil || !d.Detached || d.HeadShort != "eeeeeee" {
		t.Fatalf("detached = %+v", d)
	}
	if l := by["/jean-test/locked"]; !l.Locked || deref(l.Branch) != "locked-feature" || l.HeadShort != "fffffff" {
		t.Fatalf("locked = %+v", l)
	}
	if p := by["/jean-test/prunable"]; !p.Prunable || p.Head != "1234abcd" || p.HeadShort != "1234abc" {
		t.Fatalf("prunable = %+v", p)
	}
	if b := by["/jean-test/bare-linked"]; !b.Bare || !b.Locked || b.Branch != nil {
		t.Fatalf("bare = %+v", b)
	}
}

const pmLinkedPorcelain = `worktree /jean-test/repo
HEAD aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
branch refs/heads/main

worktree /jean-test/linked-project
HEAD bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
branch refs/heads/linked

worktree /jean-test/other
HEAD cccccccccccccccccccccccccccccccccccccccc
branch refs/heads/other
`

func TestUnmanagedBlocksProjectCheckoutAndDifferentMainWorktree(t *testing.T) {
	listing := pmUnmanagedListing(pmLinkedPorcelain, "/jean-test/linked-project/", nil)
	if got := pmPaths(listing.Worktrees); !reflect.DeepEqual(got, []string{"/jean-test/other"}) || deref(listing.Worktrees[0].Branch) != "other" {
		t.Fatalf("worktrees = %+v", listing.Worktrees)
	}
	wantBlocked := []BlockedImportPath{
		{Path: "/jean-test/linked-project/", Kind: BlockedImportProject},
		{Path: "/jean-test/repo", Kind: BlockedImportMain},
	}
	if !reflect.DeepEqual(listing.BlockedPaths, wantBlocked) {
		t.Fatalf("blocked = %+v", listing.BlockedPaths)
	}
	for path, want := range map[string]string{
		"/jean-test/linked-project": "Cannot import the project checkout: /jean-test/linked-project",
		"/jean-test/repo/":          "Cannot import the repository's main checkout: /jean-test/repo/",
		"/jean-test/other":          "",
	} {
		err := pmReservedCheckoutImportError(path, listing.BlockedPaths)
		if (err == nil) != (want == "") || (err != nil && err.Error() != want) {
			t.Errorf("%s: err = %v, want %q", path, err, want)
		}
	}
}

func TestUnmanagedEmptyAndMainOnlyPorcelain(t *testing.T) {
	for _, porcelain := range []string{"", "worktree /jean-test/repo\nHEAD aaaa\nbranch refs/heads/main\n"} {
		listing := pmUnmanagedListing(porcelain, "/jean-test/repo", nil)
		if listing.Worktrees == nil || len(listing.Worktrees) != 0 {
			t.Fatalf("%q: %+v", porcelain, listing.Worktrees)
		}
	}
	if got := pmBlockedImportPaths("/jean-test/repo/", "/jean-test/repo"); !reflect.DeepEqual(got, []BlockedImportPath{{Path: "/jean-test/repo/", Kind: BlockedImportProject}}) {
		t.Fatalf("blocked = %+v", got)
	}
}

func TestWorktreePathIsTrackedIgnoresTrailingSlash(t *testing.T) {
	tracked := []string{"/jean-test/other-project/", "/jean-test/archived"}
	if !pmWorktreePathIsTracked("/jean-test/other-project", tracked) || !pmWorktreePathIsTracked("/jean-test/archived/", tracked) || pmWorktreePathIsTracked("/jean-test/free", tracked) {
		t.Fatal("tracked path comparison")
	}
}

type pmFixture struct {
	root, repo, feature, detached string
}

// pmNewFixture is a repo on main with a "feature" worktree and a detached one.
func pmNewFixture(t *testing.T) pmFixture {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := pmFixture{root: root, repo: initRepo(t, filepath.Join(root, "repo")), feature: filepath.Join(root, "feature"), detached: filepath.Join(root, "detached")}
	gitT(t, f.repo, "worktree", "add", "-b", "feature", f.feature)
	gitT(t, f.repo, "worktree", "add", "--detach", f.detached)
	return f
}

func TestImportWorktreeStoresBranchOrShortOidAndEmits(t *testing.T) {
	h := newHarness(t)
	f := pmNewFixture(t)
	h.save(&ProjectsData{Projects: []Project{{ID: "a", Name: "a", Path: f.repo, DefaultBranch: "main"}}})
	h.takeEvents()

	var feature Worktree
	json.Unmarshal([]byte(h.mustCall("import_worktree", argsJSON(t, map[string]string{"projectId": "a", "path": f.feature}))), &feature)
	if feature.Branch != "feature" || feature.Name != "feature" || feature.SessionType != SessionWorktree || feature.Order != 1 {
		t.Fatalf("feature = %+v", feature)
	}
	events := h.takeEvents()
	if len(events) != 2 || !strings.HasPrefix(events[0], `worktree:created {"worktree":{"id":"`+feature.ID) || !strings.HasSuffix(events[0], `"autoOpenInJean":true}`) || events[1] != projectsInvalidated {
		t.Fatalf("events = %q", events)
	}

	var detached Worktree
	json.Unmarshal([]byte(h.mustCall("import_worktree", argsJSON(t, map[string]string{"projectId": "a", "path": f.detached}))), &detached)
	if want := gitT(t, f.detached, "rev-parse", "HEAD")[:7]; detached.Branch != want || detached.Order != 2 {
		t.Fatalf("detached = %+v, want branch %s", detached, want)
	}
	if h.load().FindWorktree(detached.ID) == nil {
		t.Fatal("imported worktree not saved")
	}
}

func TestImportWorktreeRejectsReservedAndTrackedPaths(t *testing.T) {
	h := newHarness(t)
	f := pmNewFixture(t)
	notGit := filepath.Join(f.root, "plain")
	os.Mkdir(notGit, 0o755)
	h.save(&ProjectsData{
		Projects:  []Project{{ID: "a", Name: "a", Path: f.detached, DefaultBranch: "main"}, {ID: "b", Name: "b", Path: f.repo, DefaultBranch: "main"}},
		Worktrees: []Worktree{{ID: "other", ProjectID: "b", Name: "other", Path: f.feature + "/", ArchivedAt: core.Ptr(uint64(1))}},
	})
	for path, want := range map[string]string{
		f.detached:                    "Cannot import the project checkout: " + f.detached,
		f.repo + "/":                  "Cannot import the repository's main checkout: " + f.repo + "/",
		f.feature:                     "A worktree with this path is already tracked: " + f.feature,
		filepath.Join(f.root, "none"): "Path does not exist: " + filepath.Join(f.root, "none"),
		notGit:                        "Path is not a git worktree or repository: " + notGit,
	} {
		if _, err := h.call("import_worktree", argsJSON(t, map[string]string{"projectId": "a", "path": path})); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", path, err, want)
		}
	}
	if _, err := h.call("import_worktree", argsJSON(t, map[string]string{"projectId": "zzz", "path": f.repo})); err == nil || err.Error() != "Project not found: zzz" {
		t.Errorf("missing project: %v", err)
	}
}

func TestListUnmanagedWorktreesHidesTrackedAndReportsBlocked(t *testing.T) {
	h := newHarness(t)
	f := pmNewFixture(t)
	archived := filepath.Join(f.root, "archived")
	free := filepath.Join(f.root, "free")
	gitT(t, f.repo, "worktree", "add", "-b", "archived-feature", archived)
	gitT(t, f.repo, "worktree", "add", "-b", "free", free)
	h.save(&ProjectsData{
		Projects: []Project{{ID: "a", Name: "a", Path: f.repo, DefaultBranch: "main"}, {ID: "b", Name: "b", Path: f.feature, DefaultBranch: "main"}, {ID: "dir", Name: "dir", IsFolder: true}},
		Worktrees: []Worktree{
			{ID: "shared", ProjectID: "b", Name: "shared", Path: f.feature},
			{ID: "old", ProjectID: "b", Name: "old", Path: archived + "/", ArchivedAt: core.Ptr(uint64(1))},
		},
	})

	var listing UnmanagedWorktreeListing
	out := h.mustCall("list_unmanaged_worktrees", `{"projectId":"a"}`)
	json.Unmarshal([]byte(out), &listing)
	if got := pmPaths(listing.Worktrees); !reflect.DeepEqual(got, []string{f.detached, free}) {
		t.Fatalf("worktrees = %q", got)
	}
	if !reflect.DeepEqual(listing.BlockedPaths, []BlockedImportPath{{Path: f.repo, Kind: BlockedImportProject}}) {
		t.Fatalf("blocked = %+v", listing.BlockedPaths)
	}
	if !strings.Contains(out, `"headShort":"`) || !strings.Contains(out, `"blockedPaths":[{"path":`) || !strings.Contains(out, `"branch":null`) {
		t.Fatalf("json shape: %s", out)
	}

	if _, err := h.call("list_unmanaged_worktrees", `{"projectId":"dir"}`); err == nil || err.Error() != "Folders do not have git worktrees to import" {
		t.Fatalf("folder: %v", err)
	}
	if _, err := h.call("list_unmanaged_worktrees", `{}`); err == nil || err.Error() != "Missing field: project_id" {
		t.Fatalf("missing arg: %v", err)
	}
}
