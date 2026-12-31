package projects

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

type harness struct {
	t      *testing.T
	rt     *core.Runtime
	mu     sync.Mutex // background goroutines emit events too
	events []string
}

func newHarness(t *testing.T) *harness {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, rt: rt}
	rt.Subscribe(func(event string, payload json.RawMessage) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.events = append(h.events, event+" "+string(payload))
	})
	return h
}

// call dispatches like a client would and returns the JSON result.
func (h *harness) call(cmd, args string) (string, error) {
	h.t.Helper()
	out, err := core.Dispatch(context.Background(), h.rt, cmd, json.RawMessage(args))
	return string(out), err
}

func (h *harness) mustCall(cmd, args string) string {
	h.t.Helper()
	out, err := h.call(cmd, args)
	if err != nil {
		h.t.Fatalf("%s %s: %v", cmd, args, err)
	}
	return out
}

func (h *harness) save(data *ProjectsData) {
	h.t.Helper()
	if err := SaveProjectsData(h.rt, data); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) load() *ProjectsData {
	h.t.Helper()
	data, err := LoadProjectsData(h.rt)
	if err != nil {
		h.t.Fatal(err)
	}
	return data
}

func (h *harness) takeEvents() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.events
	h.events = nil
	return e
}

const projectsInvalidated = `cache:invalidate {"keys":["projects"]}`

func argsJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMissingRequiredArgumentError(t *testing.T) {
	h := newHarness(t)
	for cmd, want := range map[string]string{
		"list_worktrees":    "Missing field: project_id",
		"add_project":       "Missing field: path",
		"rename_worktree":   "Missing field: worktree_id",
		"save_worktree_pr":  "Missing field: worktree_id",
		"get_repo_branches": "Missing field: repo_path",
	} {
		if _, err := h.call(cmd, `{}`); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %s", cmd, err, want)
		}
	}
	if _, err := h.call("rename_worktree", `{"worktree_id":"w","newName":null}`); err == nil || err.Error() != "Missing field: new_name" {
		t.Errorf("null required field: got %v", err)
	}
}

func TestAddListAndGetProject(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, filepath.Join(t.TempDir(), "acme-api"))
	os.WriteFile(filepath.Join(repo, "favicon.png"), []byte("png"), 0o644)

	var added Project
	json.Unmarshal([]byte(h.mustCall("add_project", argsJSON(t, map[string]string{"path": repo}))), &added)
	if added.Name != "acme-api" || added.DefaultBranch != "main" || added.Order != 0 || deref(added.DefaultAvatarPath) != filepath.Join(repo, "favicon.png") {
		t.Fatalf("added %+v", added)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	if _, err := h.call("add_project", argsJSON(t, map[string]string{"path": repo})); err == nil || err.Error() != "Project already exists: "+repo {
		t.Fatalf("duplicate: %v", err)
	}
	stored := h.load().FindProject(added.ID)
	if stored.DefaultAvatarPath != nil {
		t.Fatal("the detected avatar is computed, never stored")
	}

	var items []ProjectListItem
	json.Unmarshal([]byte(h.mustCall("list_projects", `null`)), &items)
	// Loading created the permanent base session.
	if len(items) != 1 || items[0].WorktreeCount != 1 || !items[0].HasBaseSession || items[0].DefaultAvatarPath == nil {
		t.Fatalf("items %+v", items)
	}

	var worktrees []Worktree
	json.Unmarshal([]byte(h.mustCall("list_worktrees", argsJSON(t, map[string]string{"project_id": added.ID}))), &worktrees)
	if len(worktrees) != 1 || worktrees[0].SessionType != SessionBase {
		t.Fatalf("worktrees %+v", worktrees)
	}
	if out := h.mustCall("list_worktrees", `{"projectId":"nope"}`); out != `[]` {
		t.Fatalf("unknown project lists %s", out)
	}
	if _, err := h.call("get_worktree", `{"worktreeId":"nope"}`); err == nil || err.Error() != "Worktree not found: nope" {
		t.Fatalf("get_worktree: %v", err)
	}
	got := h.mustCall("get_worktree", argsJSON(t, map[string]string{"worktreeId": worktrees[0].ID}))
	if !strings.Contains(got, `"session_type":"base"`) {
		t.Fatal(got)
	}
}

func TestAddProjectRejectsFolderWithoutGit(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	_, err := h.call("add_project", argsJSON(t, map[string]string{"path": dir}))
	if err == nil || !strings.HasPrefix(err.Error(), "The selected folder is not a git repository.") {
		t.Fatalf("got %v", err)
	}
}

func seedSettings(h *harness) {
	h.save(&ProjectsData{Projects: []Project{
		{ID: "a", Name: "A", DefaultBranch: "main", LinkedProjectIDs: []string{"b"}, AutoFixSettings: &ProjectAutoFixSettings{PlanningBackend: "claude"}},
		{ID: "b", Name: "B", DefaultBranch: "main", LinkedProjectIDs: []string{"a"}},
		{ID: "c", Name: "C", DefaultBranch: "main"},
	}})
}

func TestUpdateProjectSettings(t *testing.T) {
	h := newHarness(t)
	seedSettings(h)

	out := h.mustCall("update_project_settings", `{"project_id":"a","name":"  Renamed  ","customSystemPrompt":"  ","defaultProvider":"__none__","defaultBackend":"codex","worktreesDir":" /w ","enabledMcpServers":[],"linkedProjectIds":["c","a","c"]}`)
	var p Project
	json.Unmarshal([]byte(out), &p)
	if p.Name != "Renamed" || p.CustomSystemPrompt != nil || p.DefaultProvider != nil || deref(p.DefaultBackend) != "codex" || deref(p.WorktreesDir) != "/w" {
		t.Fatalf("got %+v", p)
	}
	if p.EnabledMCPServers == nil || len(p.EnabledMCPServers) != 0 {
		t.Fatal("an empty list must be stored as 'no servers', not 'inherit'")
	}
	if p.AutoFixSettings == nil {
		t.Fatal("absent autoFixSettings must keep the stored settings")
	}
	data := h.load()
	if !reflect.DeepEqual(data.FindProject("a").LinkedProjectIDs, []string{"c"}) ||
		len(data.FindProject("b").LinkedProjectIDs) != 0 ||
		!reflect.DeepEqual(data.FindProject("c").LinkedProjectIDs, []string{"a"}) {
		t.Fatal("links must stay bidirectional")
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}

	h.mustCall("update_project_settings", `{"projectId":"a","autoFixSettings":null}`)
	if h.load().FindProject("a").AutoFixSettings != nil {
		t.Fatal("null autoFixSettings must clear them")
	}

	if _, err := h.call("update_project_settings", `{"projectId":"a","name":" "}`); err == nil || err.Error() != "Project name cannot be empty" {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("update_project_settings", `{"projectId":"zz"}`); err == nil || err.Error() != "Project not found: zz" {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateProjectSettingsLegacySentrySlugs(t *testing.T) {
	h := newHarness(t)
	seedSettings(h)
	h.mustCall("update_project_settings", `{"projectId":"a","sentryOrganizationSlug":" acme ","sentryProjectSlug":"api"}`)
	p := h.load().FindProject("a")
	if len(p.SentryProjects) != 1 || p.SentryProjects[0] != (SentryProjectLink{OrganizationSlug: "acme", ProjectSlug: "api"}) || deref(p.SentryOrganizationSlug) != "acme" {
		t.Fatalf("got %+v", p)
	}
}

func TestChangingDefaultBranchChecksOutTheProjectRepository(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "branch", "v4.x")
	h.save(&ProjectsData{Projects: []Project{{ID: "p", Name: "p", Path: repo, DefaultBranch: "main"}}})

	h.mustCall("update_project_settings", `{"projectId":"p","defaultBranch":"v4.x"}`)
	if got, _ := currentBranch(repo); got != "v4.x" || h.load().FindProject("p").DefaultBranch != "v4.x" {
		t.Fatalf("branch %s", got)
	}
}

func seedWorktrees(h *harness, path string) {
	h.save(&ProjectsData{
		Projects: []Project{{ID: "p", Name: "p", DefaultBranch: "main"}, {ID: "q", Name: "q", DefaultBranch: "main"}},
		Worktrees: []Worktree{
			{ID: "base", ProjectID: "p", Name: "main", Path: path, SessionType: SessionBase},
			{ID: "w1", ProjectID: "p", Name: "one", Path: path, Order: 1},
			{ID: "w2", ProjectID: "p", Name: "two", Path: path, Order: 2},
			{ID: "arch", ProjectID: "p", Name: "old", Path: path, ArchivedAt: core.Ptr(uint64(5))},
		},
	})
}

func TestReorderProjectsAndWorktrees(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())

	h.mustCall("reorder_projects", `{"projectIds":["q","p"]}`)
	if data := h.load(); data.Projects[0].ID != "q" || data.Projects[1].Order != 1 {
		t.Fatalf("got %+v", data.Projects)
	}
	h.mustCall("reorder_worktrees", `{"projectId":"p","worktreeIds":["w2","base","w1"]}`)
	data := h.load()
	if data.FindWorktree("w2").Order != 1 || data.FindWorktree("w1").Order != 2 || data.FindWorktree("base").Order != 0 {
		t.Fatal("base sessions keep order 0 and take no slot")
	}
	if ev := h.takeEvents(); len(ev) != 2 || ev[1] != projectsInvalidated {
		t.Fatalf("events %v", ev)
	}
}

func TestSetProjectGitHubViewIsSharedThroughTheProjectList(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())

	h.mustCall("set_project_github_view", `{"projectId":"p","addedAt":1700000000123}`)
	if out := h.mustCall("list_projects", `{}`); strings.Count(out, `"github_view_added_at":1700000000123`) != 1 {
		t.Fatalf("projects %s", out)
	}
	h.mustCall("set_project_github_view", `{"projectId":"p","addedAt":null}`)
	if out := h.mustCall("list_projects", `{}`); strings.Contains(out, "github_view_added_at") {
		t.Fatalf("still added: %s", out)
	}
	if ev := h.takeEvents(); len(ev) != 2 || ev[0] != projectsInvalidated {
		t.Fatalf("events %v", ev)
	}
	if _, err := h.call("set_project_github_view", `{"projectId":"nope","addedAt":1}`); err == nil {
		t.Fatal("unknown project accepted")
	}
}

func TestListWorktreesHidesArchived(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())
	var worktrees []Worktree
	json.Unmarshal([]byte(h.mustCall("list_worktrees", `{"projectId":"p"}`)), &worktrees)
	if len(worktrees) != 3 || slices.ContainsFunc(worktrees, func(w Worktree) bool { return w.ID == "arch" }) {
		t.Fatalf("got %d worktrees", len(worktrees))
	}
}

func TestRenameWorktree(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())
	if _, err := h.call("rename_worktree", `{"worktreeId":"w1","newName":"two"}`); err == nil || err.Error() != "A worktree named 'two' already exists in this project" {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("rename_worktree", `{"worktreeId":"w1","newName":"  "}`); err == nil || err.Error() != "Name cannot be empty" {
		t.Fatalf("got %v", err)
	}
	out := h.mustCall("rename_worktree", `{"worktreeId":"w1","newName":" uno "}`)
	if !strings.Contains(out, `"name":"uno"`) || h.load().FindWorktree("w1").Name != "uno" {
		t.Fatal(out)
	}
}

func TestUpdateWorktreeLabels(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())
	h.mustCall("update_worktree_labels", `{"worktreeId":"w1","labels":[{"name":"Bug","color":"#f00"},{"name":"bug","color":"#0f0"}]}`)
	if got := h.load().FindWorktree("w1").Labels; len(got) != 1 || got[0].Color != "#f00" {
		t.Fatalf("got %+v", got)
	}
	h.mustCall("update_worktree_label", `{"worktreeId":"w1","label":null}`)
	if got := h.load().FindWorktree("w1").Labels; len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if ev := h.takeEvents(); len(ev) != 0 {
		t.Fatalf("label updates emit nothing, got %v", ev)
	}
}

func TestUpdateWorktreeCachedStatusWritesOnlyChanges(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())

	h.mustCall("update_worktree_cached_status", `{"worktreeId":"base","branch":"next","aheadCount":2,"prStatus":"open"}`)
	w := h.load().FindWorktree("base")
	if w.Branch != "next" || w.Name != "next" || deref(w.CachedAheadCount) != 2 || deref(w.CachedPRStatus) != "open" || w.CachedStatusAt == nil {
		t.Fatalf("got %+v", w)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}

	// Same values again, and absent values: no write, no invalidation.
	h.mustCall("update_worktree_cached_status", `{"worktreeId":"base","branch":"next","aheadCount":2}`)
	if ev := h.takeEvents(); len(ev) != 0 {
		t.Fatalf("unchanged status must not invalidate, got %v", ev)
	}
	h.mustCall("update_worktree_cached_status", `{"worktreeId":"w1","branch":"feature"}`)
	if h.load().FindWorktree("w1").Name != "one" {
		t.Fatal("a regular worktree keeps its display name")
	}
}

func TestProvidedValueChangedIgnoresMissingUpdates(t *testing.T) {
	one, two := uint32(1), uint32(2)
	if providedValueChanged(nil, &one) || providedValueChanged(&one, &one) || !providedValueChanged(&two, &one) || !providedValueChanged(&one, nil) {
		t.Fatal("providedValueChanged")
	}
}

func TestSaveAndClearWorktreePR(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "remote", "add", "origin", "https://example.com/origin.git")
	gitT(t, repo, "remote", "add", "fork-keep", "https://example.com/keep.git")
	gitT(t, repo, "remote", "add", "fork-drop", "https://example.com/drop.git")
	gitT(t, repo, "config", "branch.main.remote", "fork-drop")
	h.save(&ProjectsData{
		Projects: []Project{{ID: "p", Name: "p", Path: repo, DefaultBranch: "main"}},
		Worktrees: []Worktree{
			{ID: "clearing", ProjectID: "p", Path: repo, Branch: "main", PRPushRemote: core.Ptr("fork-drop")},
			{ID: "other", ProjectID: "p", Path: repo, Branch: "x", PRPushRemote: core.Ptr("fork-keep")},
		},
	})

	h.mustCall("save_worktree_pr", `{"worktreeId":"clearing","prNumber":42,"prUrl":"https://github.com/a/b/pull/42"}`)
	if w := h.load().FindWorktree("clearing"); deref(w.PRNumber) != 42 {
		t.Fatalf("got %+v", w)
	}
	h.mustCall("clear_worktree_pr", `{"worktreeId":"clearing"}`)
	w := h.load().FindWorktree("clearing")
	if w.PRNumber != nil || w.PRURL != nil || w.PRPushRemote != nil {
		t.Fatalf("got %+v", w)
	}
	if remoteExists(repo, "fork-drop") || !remoteExists(repo, "fork-keep") || !remoteExists(repo, "origin") {
		t.Fatal("only the unreferenced fork remote may be removed")
	}
	if ev := h.takeEvents(); len(ev) != 2 || ev[0] != projectsInvalidated || ev[1] != projectsInvalidated {
		t.Fatalf("events %v", ev)
	}
}

func TestRemoteReferencedByOtherWorktreesChecksOthersOnly(t *testing.T) {
	data := &ProjectsData{Worktrees: []Worktree{
		{ID: "a", PRPushRemote: core.Ptr("fork-a")},
		{ID: "b", PRPushRemote: core.Ptr("fork-b")},
		{ID: "c", BaseRemote: core.Ptr("fork-a")},
	}}
	if !remoteReferencedByOtherWorktrees(data, "a", "fork-a") || remoteReferencedByOtherWorktrees(data, "b", "fork-b") || !remoteReferencedByOtherWorktrees(data, "c", "fork-a") {
		t.Fatal("remoteReferencedByOtherWorktrees")
	}
}

func TestCommitHasUncommittedAndRevert(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	h.save(&ProjectsData{Projects: []Project{{ID: "p", Path: repo, DefaultBranch: "main"}}, Worktrees: []Worktree{{ID: "w", ProjectID: "p", Path: repo}}})

	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o644)
	if out := h.mustCall("has_uncommitted_changes", `{"worktreeId":"w"}`); out != "true" {
		t.Fatal(out)
	}
	hash := h.mustCall("commit_changes", `{"worktreeId":"w","message":"add a","stageAll":true}`)
	if hash != `"`+gitT(t, repo, "rev-parse", "HEAD")+`"` {
		t.Fatal(hash)
	}
	out := h.mustCall("revert_last_local_commit", argsJSON(t, map[string]string{"worktreePath": repo}))
	var resp RevertCommitResponse
	json.Unmarshal([]byte(out), &resp)
	if !strings.Contains(out, `"commit_hash"`) || resp.CommitMessage != "add a" || gitT(t, repo, "log", "-1", "--format=%s") != "init" {
		t.Fatal(out)
	}
	if gitT(t, repo, "diff", "--cached", "--name-only") != "a.txt" {
		t.Fatal("the reverted commit's changes must stay staged")
	}
}

func TestGetWorktreeDiff(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	h.save(&ProjectsData{Projects: []Project{{ID: "p", Path: repo, DefaultBranch: "main"}}, Worktrees: []Worktree{{ID: "w", ProjectID: "p", Path: repo}}})
	os.WriteFile(filepath.Join(repo, "README"), []byte("hi\nthere ünïcode\n"), 0o644)

	var got map[string]any
	json.Unmarshal([]byte(h.mustCall("get_worktree_diff", `{"worktreeId":"w","maxBytes":0}`)), &got)
	if got["truncated"] != true || got["maxBytes"] != float64(1) || got["baseBranch"] != "main" || got["path"] != nil || got["diffType"] != "uncommitted" {
		t.Fatalf("got %v", got)
	}
	json.Unmarshal([]byte(h.mustCall("get_worktree_diff", `{"worktreeId":"w","path":"README"}`)), &got)
	if !strings.Contains(got["patch"].(string), "+there ünïcode") || got["path"] != "README" {
		t.Fatalf("got %v", got)
	}
	if _, err := h.call("get_worktree_diff", `{"worktreeId":"w","diffType":"x"}`); err == nil || err.Error() != "Invalid diffType: x; expected uncommitted or branch" {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("get_worktree_diff", `{"worktreeId":"zz"}`); err == nil || err.Error() != "Unknown worktreeId: zz" {
		t.Fatalf("got %v", err)
	}
}

func TestTruncateUTF8PreservesCharBoundaries(t *testing.T) {
	got, truncated := truncateUTF8("åååå", 3)
	if !truncated || !strings.HasPrefix(got, "å\n\n[diff truncated: showing 2 of 8 bytes]") {
		t.Fatalf("got %q", got)
	}
}

func TestProjectAndWorktreeBranches(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "branch", "dev")
	h.save(&ProjectsData{Projects: []Project{{ID: "p", Path: repo, DefaultBranch: "main"}}})

	if out := h.mustCall("get_project_branches", `{"projectId":"p"}`); out != `["dev","main"]` {
		t.Fatalf("local fallback: %s", out)
	}
	if out := h.mustCall("list_worktree_branches", `{"projectId":"p"}`); out != `[{"remote":"","name":"dev","qualified":"dev"},{"remote":"","name":"main","qualified":"main"}]` {
		t.Fatalf("local fallback: %s", out)
	}
	gitT(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitT(t, repo, "update-ref", "refs/remotes/upstream/main", "HEAD")
	if out := h.mustCall("get_project_branches", `{"projectId":"p"}`); out != `["main","upstream/main"]` {
		t.Fatalf("remote: %s", out)
	}
	if out := h.mustCall("get_repo_branches", argsJSON(t, map[string]string{"repoPath": repo})); out != `["dev","main"]` {
		t.Fatalf("repo branches: %s", out)
	}
	if _, err := h.call("get_project_branches", `{"projectId":"zz"}`); err == nil || err.Error() != "Project not found: zz" {
		t.Fatalf("got %v", err)
	}
}

func TestBrowseDirectoryListsVisibleDirectoriesFirst(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	for _, d := range []string{"beta", "Alpha", ".hidden", "repo/.git"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "file.txt"), nil, 0o644)

	var res BrowseDirectoryResult
	json.Unmarshal([]byte(h.mustCall("browse_directory", argsJSON(t, map[string]string{"path": root}))), &res)
	var names []string
	for _, e := range res.Entries {
		names = append(names, e.Name)
	}
	if !reflect.DeepEqual(names, []string{"Alpha", "beta", "repo", ".hidden"}) || !res.Entries[2].IsGitRepo || !res.Entries[3].IsHidden {
		t.Fatalf("got %+v", res.Entries)
	}
	if deref(res.ParentPath) != filepath.Dir(res.CurrentPath) {
		t.Fatalf("parent %v", res.ParentPath)
	}
	if out := h.mustCall("browse_directory", `{"path":"/"}`); !strings.Contains(out, `"current_path":"/","parent_path":null`) {
		t.Fatal(out)
	}
	if _, err := h.call("browse_directory", argsJSON(t, map[string]string{"path": filepath.Join(root, "file.txt")})); err == nil || !strings.HasPrefix(err.Error(), "Path is not a directory: ") {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("browse_directory", argsJSON(t, map[string]string{"path": filepath.Join(root, "missing")})); err == nil || !strings.HasPrefix(err.Error(), "Failed to access directory: ") {
		t.Fatalf("got %v", err)
	}
}

func listFiles(t *testing.T, root string, maxFiles int) []string {
	t.Helper()
	var paths []string
	for _, f := range walkWorktreeFiles(root, maxFiles) {
		paths = append(paths, f.RelativePath)
	}
	return paths
}

func TestListWorktreeFilesIncludesGitignoredEnvFiles(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755)
		os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644)
	}
	write(".gitignore", ".env\nnode_modules/\nvendor/\n")
	write(".env", "SECRET=1\n")
	write(".env.example", "SECRET=\n")
	write("README.md", "hi\n")
	write("node_modules/pkg/index.js", "x")
	write("vendor/pkg/autoload.php", "x")
	write(".git/HEAD", "x")
	write("src/main.rs", "fn main() {}\n")

	h := newHarness(t)
	var files []WorktreeFile
	json.Unmarshal([]byte(h.mustCall("list_worktree_files", argsJSON(t, map[string]string{"worktreePath": root}))), &files)
	want := []WorktreeFile{
		{"src", "", true},
		{".env", "", false}, {".env.example", "example", false}, {".gitignore", "", false},
		{"README.md", "md", false}, {"src/main.rs", "rs", false},
	}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("got %+v", files)
	}
}

func TestListWorktreeFilesRespectsMaxFiles(t *testing.T) {
	root := t.TempDir()
	for i := range 10 {
		os.WriteFile(filepath.Join(root, "f"+string(rune('0'+i))+".txt"), nil, 0o644)
	}
	if got := listFiles(t, root, 3); len(got) != 3 {
		t.Fatalf("got %v", got)
	}
}

func TestListWorktreeFilesBFSKeepsTopLevelWhenCapped(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "app/deep/nested"), 0o755)
	os.WriteFile(filepath.Join(root, "app/deep/nested/leaf.php"), nil, 0o644)
	os.MkdirAll(filepath.Join(root, "bootstrap"), 0o755)
	os.WriteFile(filepath.Join(root, "bootstrap/app.php"), nil, 0o644)
	os.MkdirAll(filepath.Join(root, "zzz/deep"), 0o755)
	for i := range 50 {
		os.WriteFile(filepath.Join(root, "zzz/deep", "f"+strings.Repeat("x", i)+".txt"), nil, 0o644)
	}
	os.WriteFile(filepath.Join(root, "README.md"), nil, 0o644)

	got := listFiles(t, root, 8)
	if len(got) != 8 || !slices.Contains(got, "app") || !slices.Contains(got, "bootstrap") || !slices.Contains(got, "README.md") {
		t.Fatalf("got %v", got)
	}
}

func TestListWorktreeFilesMissingPathReturnsEmpty(t *testing.T) {
	if got := walkWorktreeFiles("/tmp/jean-file-browser-path-that-does-not-exist-xyz", 10); got == nil || len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestExtractIconHrefsCollectsMultipleLocalIcons(t *testing.T) {
	source := `
		<link rel="stylesheet" href="/app.css">
		<link rel="shortcut icon" href="/missing.ico">
		<link rel="apple-touch-icon preload" href="/apple-touch-icon.png">
		<link rel="icon" href="https://example.com/icon.png">
		<link rel="icon" href="data:image/svg+xml;base64,abc">
		{ rel: "icon", href: "/route-icon.svg?v=2" }`
	if got := extractIconHrefs(source); !reflect.DeepEqual(got, []string{"/missing.ico", "/apple-touch-icon.png", "/route-icon.svg"}) {
		t.Fatalf("got %v", got)
	}
}

func TestDetectProjectDefaultAvatarPath(t *testing.T) {
	t.Run("direct candidate", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "public"), 0o755)
		os.WriteFile(filepath.Join(dir, "public/favicon.svg"), []byte("<svg />"), 0o644)
		if got := detectProjectDefaultAvatarPath(dir); got != filepath.Join(dir, "public/favicon.svg") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("later valid html icon", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "public"), 0o755)
		os.WriteFile(filepath.Join(dir, "public/apple-touch-icon.png"), []byte("png"), 0o644)
		os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<link rel="icon" href="/missing.ico"><link rel="apple-touch-icon" href="/apple-touch-icon.png">`), 0o644)
		if got := detectProjectDefaultAvatarPath(dir); got != filepath.Join(dir, "public/apple-touch-icon.png") {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("rejects traversal href", func(t *testing.T) {
		dir, outside := t.TempDir(), t.TempDir()
		os.WriteFile(filepath.Join(outside, "icon.png"), []byte("png"), 0o644)
		os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<link rel="icon" href="../`+filepath.Base(outside)+`/icon.png">`), 0o644)
		if got := detectProjectDefaultAvatarPath(dir); got != "" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("rejects symlink outside project", func(t *testing.T) {
		dir, outside := t.TempDir(), t.TempDir()
		os.WriteFile(filepath.Join(outside, "icon.png"), []byte("png"), 0o644)
		if err := os.Symlink(filepath.Join(outside, "icon.png"), filepath.Join(dir, "favicon.png")); err != nil {
			t.Skip("symlinks unsupported")
		}
		if got := detectProjectDefaultAvatarPath(dir); got != "" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("custom avatar wins", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "favicon.png"), []byte("png"), 0o644)
		p := Project{Path: dir, AvatarPath: core.Ptr("avatars/project.png"), DefaultAvatarPath: core.Ptr("stale")}
		attachDefaultAvatar(&p)
		if p.DefaultAvatarPath != nil {
			t.Fatal("custom avatar must clear the detected one")
		}
	})
}

func TestNullableTellsAbsentFromNull(t *testing.T) {
	var absent, null, set struct {
		V nullable[ProjectAutoFixSettings] `json:"v"`
	}
	json.Unmarshal([]byte(`{}`), &absent)
	json.Unmarshal([]byte(`{"v":null}`), &null)
	json.Unmarshal([]byte(`{"v":{"enabled":true}}`), &set)
	if absent.V.Set || !null.V.Set || null.V.Value != nil || !set.V.Set || !set.V.Value.Enabled {
		t.Fatalf("absent %+v null %+v set %+v", absent.V, null.V, set.V)
	}
}
