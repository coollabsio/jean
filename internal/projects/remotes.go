package projects

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// Remote commands of the "Project Management (additional)" group in
// jean-core/src/http_server/dispatch.rs, with the bodies from git.rs.

func init() {
	core.CommandRequired("get_git_remotes", []string{"repo_path"}, getGitRemotes)
	core.CommandRequired("list_remotes_with_branch", []string{"repo_path", "branch"}, listRemotesWithBranch)
	core.CommandRequired("get_github_remotes", []string{"repo_path"}, getGitHubRemotes)
	core.CommandRequired("get_github_branch_url", []string{"repo_path", "branch"}, getGitHubBranchURL)
	core.CommandRequired("get_github_repo_url", []string{"repo_path"}, getGitHubRepoURL)
}

// GitRemote is a git remote name (git.rs GitRemote).
type GitRemote struct {
	Name string `json:"name"`
}

// GitHubRemote is a GitHub or GitLab remote with its web base URL.
type GitHubRemote struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type pmRepoBranchArgs struct {
	RepoPath string `json:"repoPath"`
	Branch   string `json:"branch"`
}

func getGitRemotes(_ context.Context, _ *core.Runtime, a repoPathArgs) ([]GitRemote, error) {
	names, err := pmRemoteNames(a.RepoPath)
	if err != nil {
		return nil, err
	}
	remotes := make([]GitRemote, 0, len(names))
	for _, name := range names {
		remotes = append(remotes, GitRemote{Name: name})
	}
	return remotes, nil
}

// listRemotesWithBranch names the remotes that have <remote>/<branch> fetched.
func listRemotesWithBranch(_ context.Context, _ *core.Runtime, a pmRepoBranchArgs) ([]string, error) {
	names, err := pmRemoteNames(a.RepoPath)
	if err != nil {
		return nil, err
	}
	remotes := []string{}
	for _, name := range names {
		if gitSucceeds(a.RepoPath, "rev-parse", "--verify", "refs/remotes/"+name+"/"+a.Branch) {
			remotes = append(remotes, name)
		}
	}
	return remotes, nil
}

func getGitHubRemotes(_ context.Context, _ *core.Runtime, a repoPathArgs) ([]GitHubRemote, error) {
	names, err := pmRemoteNames(a.RepoPath)
	if err != nil {
		return nil, err
	}
	treatAsGitLab := pmProjectUsesGitLab(a.RepoPath)
	remotes := []GitHubRemote{}
	for _, name := range names {
		r, err := runGit(a.RepoPath, "remote", "get-url", name)
		if err != nil || !r.ok {
			continue
		}
		if url, ok := pmForgeWebBaseURL(strings.TrimSpace(r.stdout), treatAsGitLab); ok {
			remotes = append(remotes, GitHubRemote{Name: name, URL: url})
		}
	}
	// Stable, like Rust's sort_by_key: origin first, the rest in git's order.
	sort.SliceStable(remotes, func(i, j int) bool { return remotes[i].Name == "origin" && remotes[j].Name != "origin" })
	return remotes, nil
}

func getGitHubBranchURL(_ context.Context, _ *core.Runtime, a pmRepoBranchArgs) (string, error) {
	webURL, err := pmForgeURLForRemote(a.RepoPath, "origin")
	if err != nil {
		return "", err
	}
	return pmBranchWebURL(webURL, a.Branch, pmProjectUsesGitLab(a.RepoPath)), nil
}

func getGitHubRepoURL(_ context.Context, _ *core.Runtime, a repoPathArgs) (string, error) {
	return pmForgeURLForRemote(a.RepoPath, "origin")
}

// pmRemoteNames lists `git remote` names.
func pmRemoteNames(repoPath string) ([]string, error) {
	r, err := runGit(repoPath, "remote")
	if err != nil {
		return nil, fmt.Errorf("Failed to list remotes: %v", err)
	}
	if !r.ok {
		return nil, fmt.Errorf("Failed to list remotes: %s", r.stderr)
	}
	return nonEmptyTrimmedLines(r.stdout), nil
}

// pmForgeURLForRemote is git.rs get_github_url_for_remote.
func pmForgeURLForRemote(repoPath, remote string) (string, error) {
	r, err := runGit(repoPath, "remote", "get-url", remote)
	if err != nil {
		return "", fmt.Errorf("Failed to get remote URL: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to get remote URL: %s", r.stderr)
	}
	remoteURL := strings.TrimSpace(r.stdout)
	url, ok := pmForgeWebBaseURL(remoteURL, pmProjectUsesGitLab(repoPath))
	if !ok {
		return "", fmt.Errorf("Remote URL is not a GitHub or GitLab repository: %s", remoteURL)
	}
	return url, nil
}

func pmProjectUsesGitLab(repoPath string) bool {
	provider, _ := ResolveGitProvider(repoPath)
	return provider == ProviderGitLab
}

// pmHostUsesGitLabWebPaths reports whether a host uses GitLab's `/-/` paths.
func pmHostUsesGitLabWebPaths(host string) bool {
	return strings.Contains(asciiLower(host), "gitlab")
}

// pmForgeWebBaseURL turns a git remote into an https (or preserved http) web
// base URL. It accepts github.com and GitLab hosts (name contains "gitlab", or
// any non-github host when treatAsGitLab); other forges are rejected.
func pmForgeWebBaseURL(remoteURL string, treatAsGitLab bool) (string, bool) {
	host, ok := ExtractHost(remoteURL)
	if !ok {
		return "", false
	}
	path, ok := ExtractRepoPath(remoteURL)
	if !ok {
		return "", false
	}
	lower := asciiLower(host)
	isGitLab := pmHostUsesGitLabWebPaths(host) || (treatAsGitLab && !strings.Contains(lower, "github"))
	if lower != "github.com" && !isGitLab {
		return "", false
	}
	for _, scheme := range []string{"https", "http"} {
		rest, found := strings.CutPrefix(remoteURL, scheme+"://")
		if !found {
			continue
		}
		authority, _, _ := strings.Cut(rest, "/")
		if i := strings.LastIndex(authority, "@"); i >= 0 {
			authority = authority[i+1:]
		}
		if authority == "" {
			return "", false
		}
		return scheme + "://" + authority + "/" + path, true
	}
	return "https://" + lower + "/" + path, true
}

// pmBranchWebURL is the branch page of a forge web URL. GitLab inserts `/-/`.
func pmBranchWebURL(repoWebURL, branch string, gitlabPaths bool) string {
	base := strings.TrimRight(repoWebURL, "/")
	gitlab := gitlabPaths
	if !gitlab {
		if host, ok := ExtractHost(repoWebURL); ok {
			gitlab = pmHostUsesGitLabWebPaths(host)
		}
	}
	if gitlab {
		return base + "/-/tree/" + branch
	}
	return base + "/tree/" + branch
}
