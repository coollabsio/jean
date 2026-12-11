package projects

import (
	"path/filepath"
	"testing"
)

func TestForgeWebBaseURL(t *testing.T) {
	for _, c := range []struct {
		remote   string
		provider GitProvider
		want     string
	}{
		{"https://github.com/owner/repo.git", ProviderGitHub, "https://github.com/owner/repo"},
		{"git@github.com:owner/repo.git", ProviderGitHub, "https://github.com/owner/repo"},
		{"git@gitlab.com:group/sub/repo.git", ProviderGitHub, "https://gitlab.com/group/sub/repo"},
		{"https://gitlab.example.com:8443/group/repo.git", ProviderGitHub, "https://gitlab.example.com:8443/group/repo"},
		{"https://user:tok@github.com/owner/repo", ProviderGitHub, "https://github.com/owner/repo"},
		{"https://git.company.com/team/app.git", ProviderGitHub, ""},
		{"https://git.company.com/team/app.git", ProviderGitLab, "https://git.company.com/team/app"},
		{"https://git.company.com/team/app.git", ProviderGitea, "https://git.company.com/team/app"},
		{"git@codeberg.org:owner/repo.git", ProviderGitHub, "https://codeberg.org/owner/repo"},
		{"http://gitea.local:3000/owner/repo.git", ProviderGitHub, "http://gitea.local:3000/owner/repo"},
		{"https://bitbucket.org/team/app.git", ProviderGitHub, ""},
		{"https://github.acme.com/owner/repo.git", ProviderGitHub, ""},
		{"https://github.acme.com/owner/repo.git", ProviderGitea, ""},
	} {
		got, ok := ForgeWebBaseURL(c.remote, c.provider)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s (%s) = %q, %v; want %q", c.remote, c.provider, got, ok, c.want)
		}
	}
}

func TestBranchWebURLUsesEachProvidersTreePath(t *testing.T) {
	for _, c := range []struct {
		base, branch string
		provider     GitProvider
		want         string
	}{
		{"https://github.com/owner/repo", "feature/one", ProviderGitHub, "https://github.com/owner/repo/tree/feature/one"},
		{"https://gitlab.com/group/sub/repo", "feature/one", ProviderGitHub, "https://gitlab.com/group/sub/repo/-/tree/feature/one"},
		{"https://git.company.com/team/app", "main", ProviderGitLab, "https://git.company.com/team/app/-/tree/main"},
		{"https://codeberg.org/owner/repo", "main", ProviderGitHub, "https://codeberg.org/owner/repo/src/branch/main"},
		{"https://git.company.com/team/app", "fix/x", ProviderGitea, "https://git.company.com/team/app/src/branch/fix/x"},
	} {
		if got := BranchWebURL(c.base, c.branch, c.provider); got != c.want {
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
	if _, err := h.call("get_github_repo_url", args); err == nil || err.Error() != "Remote URL is not a GitHub, GitLab or Gitea repository: https://git.company.com/team/app.git" {
		t.Fatalf("unknown forge: %v", err)
	}
}
