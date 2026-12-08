package projects

import (
	"path/filepath"
	"testing"
)

func TestForgeWebBaseURL(t *testing.T) {
	for _, c := range []struct {
		remote string
		gitlab bool
		want   string
	}{
		{"https://github.com/owner/repo.git", false, "https://github.com/owner/repo"},
		{"git@github.com:owner/repo.git", false, "https://github.com/owner/repo"},
		{"git@gitlab.com:group/sub/repo.git", false, "https://gitlab.com/group/sub/repo"},
		{"https://gitlab.example.com:8443/group/repo.git", false, "https://gitlab.example.com:8443/group/repo"},
		{"https://user:tok@github.com/owner/repo", false, "https://github.com/owner/repo"},
		{"https://git.company.com/team/app.git", false, ""},
		{"https://git.company.com/team/app.git", true, "https://git.company.com/team/app"},
		{"https://bitbucket.org/team/app.git", false, ""},
		{"https://github.acme.com/owner/repo.git", false, ""},
	} {
		got, ok := pmForgeWebBaseURL(c.remote, c.gitlab)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s (gitlab=%v) = %q, %v; want %q", c.remote, c.gitlab, got, ok, c.want)
		}
	}
}

func TestBranchWebURLUsesGitLabTreePath(t *testing.T) {
	for _, c := range []struct {
		base, branch string
		gitlab       bool
		want         string
	}{
		{"https://github.com/owner/repo", "feature/one", false, "https://github.com/owner/repo/tree/feature/one"},
		{"https://gitlab.com/group/sub/repo", "feature/one", false, "https://gitlab.com/group/sub/repo/-/tree/feature/one"},
		{"https://git.company.com/team/app", "main", true, "https://git.company.com/team/app/-/tree/main"},
	} {
		if got := pmBranchWebURL(c.base, c.branch, c.gitlab); got != c.want {
			t.Errorf("%s = %q, want %q", c.base, got, c.want)
		}
	}
}

func TestRemoteCommandsAgainstARepo(t *testing.T) {
	h := newHarness(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := initRepo(t, filepath.Join(t.TempDir(), "repo"))
	args := argsJSON(t, map[string]string{"repoPath": repo, "branch": "main"})

	if got := h.mustCall("get_git_remotes", args); got != `[]` {
		t.Fatalf("no remotes = %s", got)
	}
	if got := h.mustCall("get_github_remotes", args); got != `[]` {
		t.Fatalf("no github remotes = %s", got)
	}
	if _, err := h.call("get_github_repo_url", args); err == nil || err.Error() != "Failed to get remote URL: error: No such remote 'origin'\n" {
		t.Fatalf("no origin: %v", err)
	}

	gitT(t, repo, "remote", "add", "fork", "git@github.com:me/repo.git")
	gitT(t, repo, "remote", "add", "origin", "https://github.com/owner/repo.git")
	gitT(t, repo, "remote", "add", "other", "https://bitbucket.org/team/app.git")
	gitT(t, repo, "update-ref", "refs/remotes/fork/main", "HEAD")
	gitT(t, repo, "branch", "local-only")

	if got := h.mustCall("get_git_remotes", args); got != `[{"name":"fork"},{"name":"origin"},{"name":"other"}]` {
		t.Fatalf("remotes = %s", got)
	}
	if got := h.mustCall("list_remotes_with_branch", args); got != `["fork"]` {
		t.Fatalf("with main = %s", got)
	}
	if got := h.mustCall("list_remotes_with_branch", argsJSON(t, map[string]string{"repoPath": repo, "branch": "local-only"})); got != `[]` {
		t.Fatalf("local-only = %s", got)
	}
	gitT(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	if got := h.mustCall("list_remotes_with_branch", args); got != `["fork","origin"]` {
		t.Fatalf("with main = %s", got)
	}
	if got := h.mustCall("get_github_remotes", args); got != `[{"name":"origin","url":"https://github.com/owner/repo"},{"name":"fork","url":"https://github.com/me/repo"}]` {
		t.Fatalf("github remotes = %s", got)
	}
	if got := h.mustCall("get_github_repo_url", args); got != `"https://github.com/owner/repo"` {
		t.Fatalf("repo url = %s", got)
	}
	if got := h.mustCall("get_github_branch_url", argsJSON(t, map[string]string{"repoPath": repo, "branch": "feature/x"})); got != `"https://github.com/owner/repo/tree/feature/x"` {
		t.Fatalf("branch url = %s", got)
	}
	if _, err := h.call("list_remotes_with_branch", argsJSON(t, map[string]string{"repoPath": repo})); err == nil || err.Error() != "Missing field: branch" {
		t.Fatalf("missing branch: %v", err)
	}

	gitT(t, repo, "remote", "set-url", "origin", "https://git.company.com/team/app.git")
	if _, err := h.call("get_github_repo_url", args); err == nil || err.Error() != "Remote URL is not a GitHub or GitLab repository: https://git.company.com/team/app.git" {
		t.Fatalf("unknown forge: %v", err)
	}
}
