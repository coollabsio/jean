package chatops

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

func TestCreateWorktreeAndRemoveIt(t *testing.T) {
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	wt := filepath.Join(t.TempDir(), "nested", "wt")
	if err := createWorktree(repo, wt, "feature", "main"); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, wt, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
		t.Fatalf("branch %q", got)
	}
	if got, ok := findWorktreeForBranch(repo, "feature"); !ok || !samePath(got, wt) {
		t.Fatalf("findWorktreeForBranch = %q %v", got, ok)
	}
	if err := createWorktree(repo, wt+"2", "feature", "main"); err == nil || !strings.HasPrefix(err.Error(), "Failed to create worktree: ") {
		t.Fatalf("duplicate branch error = %v", err)
	}

	if err := removeWorktree(repo, repo); err == nil || !strings.Contains(err.Error(), "Refusing to remove main working tree") {
		t.Fatalf("removing the main worktree: %v", err)
	}
	if err := removeWorktree(repo, wt); err != nil {
		t.Fatal(err)
	}
	if platform.Exists(wt) {
		t.Fatal("worktree directory still exists")
	}
	if err := deleteBranch(repo, "feature"); err != nil {
		t.Fatal(err)
	}
	if branchExists(repo, "feature") {
		t.Fatal("branch still exists")
	}
	if err := deleteBranch(repo, "feature"); err != nil {
		t.Fatalf("deleting a missing branch must succeed: %v", err)
	}
}

func TestCleanupStaleBranchRemovesItsWorktree(t *testing.T) {
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	wt := filepath.Join(t.TempDir(), "wt")
	gitT(t, repo, "worktree", "add", "-b", "stale", wt)
	cleanupStaleBranch(repo, "stale")
	if branchExists(repo, "stale") || platform.Exists(wt) {
		t.Fatalf("stale branch or worktree left: branch=%v dir=%v", branchExists(repo, "stale"), platform.Exists(wt))
	}
}

func TestPlanExistingBranchCheckout(t *testing.T) {
	root := t.TempDir()
	upstream := initRepo(t, filepath.Join(root, "upstream"))
	gitT(t, upstream, "branch", "next")
	gitT(t, upstream, "branch", "feature")
	repo := filepath.Join(root, "clone")
	gitT(t, root, "clone", "-q", upstream, repo)
	gitT(t, repo, "remote", "add", "fork", upstream)
	gitT(t, repo, "fetch", "-q", "fork")

	cases := map[string]existingBranchCheckout{
		"main":         {LocalBranch: "main"},
		"feature/x":    {LocalBranch: "feature/x"},
		"origin/next":  {LocalBranch: "next", Remote: "origin", RemoteBranch: "next"},
		"origin/main":  {LocalBranch: "main"},
		"fork/feature": {LocalBranch: "fork/feature", Remote: "fork", RemoteBranch: "feature"},
	}
	for requested, want := range cases {
		if got := planExistingBranchCheckout(repo, requested); got != want {
			t.Errorf("%s: got %+v, want %+v", requested, got, want)
		}
	}
	if b, r := (existingBranchCheckout{LocalBranch: "fork/feature", Remote: "fork", RemoteBranch: "feature"}).base(); b != "feature" || deref(r) != "fork" {
		t.Errorf("base() = %s %v", b, r)
	}

	wt := filepath.Join(root, "wt")
	if err := createWorktreeFromExistingBranch(repo, wt, planExistingBranchCheckout(repo, "fork/feature")); err != nil {
		t.Fatal(err)
	}
	if remote, merge := gitT(t, wt, "config", "branch.fork/feature.remote"), gitT(t, wt, "config", "branch.fork/feature.merge"); remote != "fork" || merge != "refs/heads/feature" {
		t.Fatalf("upstream %s %s", remote, merge)
	}
}

func TestGetValidBaseBranch(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	os.MkdirAll(empty, 0o755)
	gitT(t, empty, "init", "-q")
	if _, err := getValidBaseBranch(empty, "main"); err == nil || !strings.Contains(err.Error(), "no commits yet") {
		t.Fatalf("empty repo: %v", err)
	}
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	if got, _ := getValidBaseBranch(repo, "develop"); got != "main" {
		t.Fatalf("fallback = %q", got)
	}
	gitT(t, repo, "checkout", "-q", "-b", "trunk")
	gitT(t, repo, "branch", "-m", "main", "old")
	if got, _ := getValidBaseBranch(repo, "develop"); got != "trunk" {
		t.Fatalf("current-branch fallback = %q", got)
	}
}

func TestRunSetupScriptEnvironmentAndFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh script")
	}
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	out, err := runSetupScript(dir, "/root/path", "feat", `echo "$JEAN_WORKSPACE_PATH|$JEAN_ROOT_PATH|$JEAN_BRANCH|$(pwd)"`)
	if err != nil {
		t.Fatal(err)
	}
	if want := dir + "|/root/path|feat|"; !strings.HasPrefix(out, want) {
		t.Fatalf("output %q, want prefix %q", out, want)
	}
	if _, err := runSetupScript(dir, "/r", "b", "echo boom >&2; exit 3"); err == nil || err.Error() != "setup script failed:\nboom" {
		t.Fatalf("failure error = %v", err)
	}
	if _, err := runTeardownScript("relative", "/r", "b", "true"); err == nil || err.Error() != "JEAN_WORKSPACE_PATH is not an absolute path: relative" {
		t.Fatalf("relative path error = %v", err)
	}
	if _, err := runSetupScript(dir, "/r", "", "true"); err == nil || !strings.HasPrefix(err.Error(), "JEAN_BRANCH is empty") {
		t.Fatalf("empty branch error = %v", err)
	}

	old := jeanScriptTimeout
	jeanScriptTimeout = 200 * 1e6 // 200ms
	t.Cleanup(func() { jeanScriptTimeout = old })
	if _, err := runSetupScript(dir, "/r", "b", "echo started; sleep 5"); err == nil || err.Error() != "setup script timed out after 1 minute(s)\nstarted" {
		t.Fatalf("timeout error = %v", err)
	}
}

func TestStripNonTTYShellNoise(t *testing.T) {
	in := "bash: cannot set terminal process group (1): Inappropriate ioctl for device\nbash: no job control in this shell\nhello\n\nzsh: job control off\nworld\n"
	if got := stripNonTTYShellNoise(in); got != "hello\n\nworld" {
		t.Fatalf("got %q", got)
	}
}

func TestResolveJeanConfigPrefersDirtyThenNewest(t *testing.T) {
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	commitFile(t, repo, "jean.json", `{"scripts":{"setup":"echo old"}}`)
	wt := filepath.Join(t.TempDir(), "wt")
	gitT(t, repo, "worktree", "add", "-q", "-b", "f", wt)

	setup := func() string {
		c := projects.ResolveJeanConfig(wt, repo)
		if c == nil || c.Scripts.Setup == nil {
			return ""
		}
		return *c.Scripts.Setup
	}
	if got := setup(); got != "echo old" {
		t.Fatalf("same commit: %q", got)
	}
	// An uncommitted project-root edit (Settings) wins.
	writeFile(t, filepath.Join(repo, "jean.json"), `{"scripts":{"setup":"echo settings"}}`)
	if got := setup(); got != "echo settings" {
		t.Fatalf("dirty project: %q", got)
	}
	gitT(t, repo, "checkout", "jean.json")
	// A newer commit in the worktree wins over the older project copy.
	gitT(t, wt, "config", "user.email", "t@e")
	gitT(t, wt, "config", "user.name", "T")
	writeFile(t, filepath.Join(wt, "jean.json"), `{"scripts":{"setup":"echo newer"}}`)
	gitT(t, wt, "add", "jean.json")
	t.Setenv("GIT_COMMITTER_DATE", "@4102444800 +0000")
	gitT(t, wt, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "newer")
	if got := setup(); got != "echo newer" {
		t.Fatalf("newer worktree commit: %q", got)
	}
	if projects.ResolveJeanConfig(t.TempDir(), "") != nil {
		t.Fatal("config without jean.json")
	}
}

func TestParseOpenPRList(t *testing.T) {
	list := `[
	 {"number":7,"url":"https://github.com/someone/repo/pull/7","title":"fork","isCrossRepository":true,"headRepositoryOwner":{"login":"someone"}},
	 {"number":8,"url":"https://github.com/me/repo/pull/8","title":"mine","isCrossRepository":true,"headRepositoryOwner":{"login":"Me"}}
	]`
	got, err := parseOpenPRList([]byte(list), []string{"me"})
	if err != nil || got == nil || got.PRNumber != 8 || got.Title != "mine" {
		t.Fatalf("got %+v %v", got, err)
	}
	if got, _ := parseOpenPRList([]byte(list), nil); got != nil {
		t.Fatalf("fork PRs only: %+v", got)
	}
	if got, _ := parseOpenPRList([]byte(`[{"number":3,"url":"u","title":"t"}]`), nil); got == nil || got.PRNumber != 3 {
		t.Fatalf("same-repo PR: %+v", got)
	}
	if _, err := parseOpenPRList([]byte("nope"), nil); err == nil || !strings.HasPrefix(err.Error(), "Failed to parse open PR response") {
		t.Fatalf("bad json: %v", err)
	}
	if owner, ok := remoteOwnerFromWebURL("https://github.com/acme/repo"); !ok || owner != "acme" {
		t.Fatalf("owner %q", owner)
	}
}

func TestFindOpenPRForBranchUsesFakeGh(t *testing.T) {
	h := newHarness(t)
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	gitT(t, repo, "remote", "add", "origin", "https://github.com/acme/repo.git")
	gitT(t, repo, "checkout", "-q", "-b", "feat")
	log := fakeGh(t, h, `echo '[{"number":12,"url":"https://github.com/acme/repo/pull/12","title":"Feat","isCrossRepository":false}]'`)
	got, err := findOpenPRForBranch(t.Context(), h.rt, repo)
	if err != nil || got == nil || got.PRNumber != 12 || got.PRURL != "https://github.com/acme/repo/pull/12" {
		t.Fatalf("got %+v %v", got, err)
	}
	if calls := ghCalls(t, log); len(calls) != 1 || calls[0] != "pr list --state open --head feat --json number,url,title,isCrossRepository,headRepositoryOwner --limit 30" {
		t.Fatalf("gh calls %q", calls)
	}
}

func TestCreateWorktreeRetriesConfigLock(t *testing.T) {
	r := newPRRepos(t)
	lock := filepath.Join(r.clone, ".git", "config.lock")
	writeFile(t, lock, "")
	time.AfterFunc(200*time.Millisecond, func() { _ = os.Remove(lock) })
	// A remote base makes git write the branch's upstream to .git/config.
	if err := createWorktree(r.clone, filepath.Join(r.root, "wt"), "feature", "origin/main"); err != nil {
		t.Fatal(err)
	}
	if got := configuredBranchRemote(r.clone, "feature"); got != "origin" {
		t.Fatalf("upstream remote = %q", got)
	}
}
