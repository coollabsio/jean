package projects

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// initRepo creates a repo with one commit on main.
func initRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "init", "--initial-branch", "main")
	gitT(t, dir, "config", "user.email", "test@example.com")
	gitT(t, dir, "config", "user.name", "Test")
	gitT(t, dir, "config", "commit.gpgsign", "false")
	os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), 0o644)
	gitT(t, dir, "add", ".")
	gitT(t, dir, "commit", "-m", "init")
	return dir
}

func TestRepoName(t *testing.T) {
	for in, want := range map[string]string{"/Users/test/projects/my-repo": "my-repo", "/Users/test/my_project/": "my_project", "my-repo": "my-repo"} {
		if got, err := repoName(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	if _, err := repoName("/"); err == nil {
		t.Error("root has no repository name")
	}
}

func TestEnsureProjectDirectory(t *testing.T) {
	nested := filepath.Join(t.TempDir(), "missing", "project")
	if err := ensureProjectDirectory(nested); err != nil || !platform.Exists(nested) {
		t.Fatalf("create nested: %v", err)
	}
	file := filepath.Join(t.TempDir(), "project")
	os.WriteFile(file, []byte("x"), 0o644)
	if err := ensureProjectDirectory(file); err == nil || !strings.Contains(err.Error(), "Failed to create directory") {
		t.Fatalf("got %v", err)
	}
}

func TestDistinctRemoteBranchesKeepsSameNameOnEachRemote(t *testing.T) {
	branches := distinctRemoteBranches([]string{
		"origin/HEAD", "origin/main", "upstream/main", "upstream/feature/login",
		"origin/feature/login", "origin/main", "fork/HEAD -> fork/main",
	})
	var qualified []string
	for _, b := range branches {
		qualified = append(qualified, b.Qualified)
	}
	want := []string{"origin/feature/login", "origin/main", "upstream/feature/login", "upstream/main"}
	if !reflect.DeepEqual(qualified, want) {
		t.Fatalf("got %v", qualified)
	}
	if branches[1] != (RemoteBranch{Remote: "origin", Name: "main", Qualified: "origin/main"}) || branches[3].Remote != "upstream" {
		t.Fatalf("got %+v", branches)
	}
}

func TestBranchListsSurviveLocalBranchNamedLikeRemoteRef(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "update-ref", "refs/remotes/origin/next", "HEAD")
	gitT(t, repo, "update-ref", "refs/remotes/fork/main", "HEAD")
	gitT(t, repo, "branch", "origin/next")

	remote, err := remoteBranchNames(repo)
	if err != nil || !reflect.DeepEqual(remote, []string{"next", "fork/main"}) {
		t.Fatalf("remote: %v, %v", remote, err)
	}
	local, err := localBranches(repo)
	if err != nil || !slices.Contains(local, "origin/next") {
		t.Fatalf("local: %v, %v", local, err)
	}
}

func TestCurrentBranchWorksBeforeTheFirstCommit(t *testing.T) {
	dir := t.TempDir()
	gitT(t, dir, "init", "--initial-branch", "trunk")
	if got, err := currentBranch(dir); err != nil || got != "trunk" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestCheckoutBranchSwitchesTheProjectCheckout(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "branch", "v4.x")
	if err := checkoutBranch(repo, "v4.x"); err != nil {
		t.Fatal(err)
	}
	if got, _ := currentBranch(repo); got != "v4.x" {
		t.Fatalf("got %s", got)
	}
	if err := checkoutBranch(repo, "nope"); err == nil || !strings.HasPrefix(err.Error(), "Failed to checkout branch nope: ") {
		t.Fatalf("got %v", err)
	}
}

func TestCommitChanges(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	if _, err := commitChanges(repo, "empty", true); err == nil || err.Error() != "Nothing to commit, working tree clean" {
		t.Fatalf("clean tree: %v", err)
	}
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0o644)
	if _, err := commitChanges(repo, "unstaged", false); err == nil || !strings.HasPrefix(err.Error(), "No staged changes to commit.") {
		t.Fatalf("unstaged: %v", err)
	}
	hash, err := commitChanges(repo, "add a", true)
	if err != nil || hash != gitT(t, repo, "rev-parse", "HEAD") {
		t.Fatalf("got %q, %v", hash, err)
	}
	if hasUncommittedChanges(repo) {
		t.Fatal("tree should be clean after commit")
	}
}

func TestGitPullMergesTheBaseBranch(t *testing.T) {
	upstream := initRepo(t, t.TempDir())
	clone := filepath.Join(t.TempDir(), "clone")
	gitT(t, filepath.Dir(clone), "clone", upstream, clone)
	gitT(t, clone, "config", "user.email", "test@example.com")
	gitT(t, clone, "config", "user.name", "Test")
	os.WriteFile(filepath.Join(upstream, "new.txt"), []byte("new"), 0o644)
	gitT(t, upstream, "add", ".")
	gitT(t, upstream, "commit", "-m", "upstream change")

	if _, err := gitPull(clone, "main", ""); err != nil {
		t.Fatal(err)
	}
	if !platform.Exists(filepath.Join(clone, "new.txt")) {
		t.Fatal("pull did not merge origin/main")
	}
	if _, err := gitPull(clone, "missing-branch", ""); err == nil {
		t.Fatal("want fetch error for a missing branch")
	}
}
