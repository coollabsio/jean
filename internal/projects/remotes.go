package projects

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// Git remote commands.

func init() {
	core.CommandRequired("get_git_remotes", []string{"repo_path"}, getGitRemotes)
	core.CommandRequired("list_remotes_with_branch", []string{"repo_path", "branch"}, listRemotesWithBranch)
	core.CommandRequired("get_github_remotes", []string{"repo_path"}, getGitHubRemotes)
	core.CommandRequired("get_github_branch_url", []string{"repo_path", "branch"}, getGitHubBranchURL)
	core.CommandRequired("get_github_repo_url", []string{"repo_path"}, getGitHubRepoURL)
}

// GitRemote is a git remote name.
type GitRemote struct {
	Name string `json:"name"`
}

// GitHubRemote is a forge remote (GitHub, GitLab or Gitea) with its web base URL.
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
	provider := pmProvider(a.RepoPath)
	remotes := []GitHubRemote{}
	for _, name := range names {
		r, err := runGit(a.RepoPath, "remote", "get-url", name)
		if err != nil || !r.ok {
			continue
		}
		if url, ok := ForgeWebBaseURL(strings.TrimSpace(r.stdout), provider); ok {
			remotes = append(remotes, GitHubRemote{Name: name, URL: url})
		}
	}
	// Stable sort: origin first, the rest in git's order.
	sort.SliceStable(remotes, func(i, j int) bool { return remotes[i].Name == "origin" && remotes[j].Name != "origin" })
	return remotes, nil
}

func getGitHubBranchURL(_ context.Context, _ *core.Runtime, a pmRepoBranchArgs) (string, error) {
	webURL, err := pmForgeURLForRemote(a.RepoPath, "origin")
	if err != nil {
		return "", err
	}
	return BranchWebURL(webURL, a.Branch, pmProvider(a.RepoPath)), nil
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

// pmForgeURLForRemote returns the forge web URL of remote.
func pmForgeURLForRemote(repoPath, remote string) (string, error) {
	r, err := runGit(repoPath, "remote", "get-url", remote)
	if err != nil {
		return "", fmt.Errorf("Failed to get remote URL: %v", err)
	}
	if !r.ok {
		return "", fmt.Errorf("Failed to get remote URL: %s", r.stderr)
	}
	remoteURL := strings.TrimSpace(r.stdout)
	url, ok := ForgeWebBaseURL(remoteURL, pmProvider(repoPath))
	if !ok {
		return "", fmt.Errorf("Remote URL is not a GitHub, GitLab or Gitea repository: %s", remoteURL)
	}
	return url, nil
}

// pmProvider is the project's resolved git provider.
func pmProvider(repoPath string) GitProvider {
	provider, _ := ResolveGitProvider(repoPath)
	return provider
}

// ForgeWebBaseURL turns a git remote into an https (or preserved http) web
// base URL. It accepts github.com, hosts whose name names a provider, and,
// for a project that is not on GitHub, any host without "github" in it (a
// self-hosted instance). Other remotes are rejected.
func ForgeWebBaseURL(remoteURL string, provider GitProvider) (string, bool) {
	host, ok := ExtractHost(remoteURL)
	if !ok {
		return "", false
	}
	path, ok := ExtractRepoPath(remoteURL)
	if !ok {
		return "", false
	}
	lower := asciiLower(host)
	_, _, named := DetectProviderFromURL(remoteURL)
	selfHosted := provider != ProviderGitHub && !strings.Contains(lower, "github")
	if lower != "github.com" && !(named && !strings.Contains(lower, "github")) && !selfHosted {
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

// BranchWebURL is the branch page of a forge web URL. A host whose name
// names a provider uses that provider's paths, else provider's.
func BranchWebURL(repoWebURL, branch string, provider GitProvider) string {
	base := strings.TrimRight(repoWebURL, "/")
	if provider == ProviderGitHub {
		if detected, _, ok := DetectProviderFromURL(repoWebURL); ok {
			provider = detected
		}
	}
	switch provider {
	case ProviderGitLab:
		return base + "/-/tree/" + branch
	case ProviderGitea:
		return base + "/src/branch/" + branch
	}
	return base + "/tree/" + branch
}
