package github

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// procOutput is the outcome of a process that started.
type procOutput struct {
	stdout, stderr string
	ok             bool
}

// runProcess runs cmd, feeding stdin when it is not empty. The error is set
// only when the process could not start. Tests replace it to fake gh.
var runProcess = func(cmd *exec.Cmd, stdin string) (procOutput, error) {
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return procOutput{}, err
	}
	return procOutput{stdout: platform.Lossy(stdout.Bytes()), stderr: platform.Lossy(stderr.Bytes()), ok: err == nil}, nil
}

// runGh runs the resolved gh binary in projectPath (Rust gh_command +
// output()). what names the command in the start-failure error.
func runGh(rt *core.Runtime, projectPath, what string, args ...string) (procOutput, error) {
	return runGhStdin(rt, projectPath, what, "", args...)
}

func runGhStdin(rt *core.Runtime, projectPath, what, stdin string, args ...string) (procOutput, error) {
	cmd := platform.ResolvedCLICommand(gh.ResolveBinary(rt), projectPath, args...)
	out, err := runProcess(cmd, stdin)
	if err != nil {
		return out, fmt.Errorf("Failed to run %s: %v", what, err)
	}
	return out, nil
}

// withRepo appends `--repo <repo>` when repo is set (Rust apply_repo_flag).
func withRepo(args []string, repo string) []string {
	if repo = strings.TrimSpace(repo); repo != "" {
		return append(args, "--repo", repo)
	}
	return args
}

const errGhNotAuthenticated = "GitHub CLI not authenticated. Run 'gh auth login' first."

// isUnsupportedGitHubRepoError detects gh errors for a directory that is not
// a GitHub repository. Some include "gh auth login" as a hint but are not
// authentication failures.
func isUnsupportedGitHubRepoError(stderr string) bool {
	lower := strings.ToLower(stderr)
	for _, s := range []string{
		"none of the git remotes configured", "no git remotes found", "known github host",
		"not a github repository", "remote url is not a github repository",
		"could not resolve repository", "not a git repository",
	} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// IsGhCLIAuthError reports whether gh's stderr is an authentication failure.
func IsGhCLIAuthError(stderr string) bool {
	if isUnsupportedGitHubRepoError(stderr) {
		return false
	}
	lower := strings.ToLower(stderr)
	for _, s := range []string{"gh auth login", "not authenticated", "requires authentication", "authentication required", "bad credentials"} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

// listError maps a failed gh list/search to Rust's error strings.
func listError(stderr, failed string) error {
	switch {
	case IsGhCLIAuthError(stderr):
		return errors.New(errGhNotAuthenticated)
	case strings.Contains(stderr, "not a git repository"):
		return errors.New("Not a git repository")
	case strings.Contains(stderr, "Could not resolve"):
		return errors.New("Could not resolve repository. Is this a GitHub repository?")
	}
	return fmt.Errorf("%s failed: %s", failed, stderr)
}

func isMissingGitHubItem(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "not found") || strings.Contains(lower, "could not resolve")
}

// =============================================================================
// GitLab delegation
// =============================================================================

// GitLab is the GitLab side of the GitHub commands. Rust's github_issues.rs
// delegates to gitlab_issues.rs when a project resolves to GitLab; Go cannot
// import that package (it imports this one for the shared types), so
// internal/integrations/gitlab installs itself with SetGitLab in init().
type GitLab interface {
	// IsGitLabProject is resolve_git_provider(path) == GitLab.
	IsGitLabProject(projectPath string) bool
	ListLabels(rt *core.Runtime, projectPath string) ([]Label, error)
	ListIssues(rt *core.Runtime, projectPath string, state *string) (IssueListResult, error)
	SearchIssues(rt *core.Runtime, projectPath, query string) ([]Issue, error)
	GetIssueByNumber(rt *core.Runtime, projectPath string, number uint32) (Issue, error)
	GetIssueDetail(rt *core.Runtime, projectPath string, number uint32) (IssueDetail, error)
	ListMRs(rt *core.Runtime, projectPath string, state *string) ([]PullRequest, error)
	SearchMRs(rt *core.Runtime, projectPath, query string) ([]PullRequest, error)
	GetMRByNumber(rt *core.Runtime, projectPath string, number uint32) (PullRequest, error)
	GetMRDetail(rt *core.Runtime, projectPath string, number uint32) (PullRequestDetail, error)
	GetMRReviewComments(rt *core.Runtime, projectPath string, number uint32) ([]ReviewComment, error)
	GetMRDiff(rt *core.Runtime, projectPath string, number uint32) (string, error)
	FetchMRStatus(rt *core.Runtime, projectPath string, number uint32) (MRStatus, error)
}

// MRStatus is the part of gitlab_issues::MrStatusRaw that PR status uses.
type MRStatus struct {
	State          string
	IsDraft        bool
	PipelineStatus *string
	MergeStatus    *string
	TargetBranch   string
}

var gitlab GitLab

// SetGitLab installs the GitLab delegate. Until it is set, every project is
// treated as GitHub.
func SetGitLab(g GitLab) { gitlab = g }

// gitlabFor returns the delegate when projectPath is a GitLab project.
func gitlabFor(projectPath string) GitLab {
	if gitlab != nil && gitlab.IsGitLabProject(projectPath) {
		return gitlab
	}
	return nil
}

// =============================================================================
// Remotes and repository identity (Rust projects/git.rs + provider.rs)
// =============================================================================

// RepoIdentifier is the owner and name of the origin repository. GitLab keeps
// nested groups in Owner.
type RepoIdentifier struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
}

// Key is "{owner}-{repo}", the prefix of context file names and reference keys.
func (r RepoIdentifier) Key() string { return r.Owner + "-" + r.Repo }

// RepoIdentifierFor reads the origin remote of repoPath (Rust get_repo_identifier).
func RepoIdentifierFor(repoPath string) (RepoIdentifier, error) {
	webURL, err := forgeURLForRemote(repoPath, "origin")
	if err != nil {
		return RepoIdentifier{}, err
	}
	path, ok := projects.ExtractRepoPath(webURL)
	if ok {
		if i := strings.LastIndex(path, "/"); i > 0 && i < len(path)-1 {
			return RepoIdentifier{Owner: path[:i], Repo: path[i+1:]}, nil
		}
	}
	return RepoIdentifier{}, fmt.Errorf("Could not parse owner/repo from repository URL: %s", webURL)
}

func runGit(repoPath string, args ...string) (procOutput, error) {
	return runProcess(platform.WSLAwareCommand("git", repoPath, args...), "")
}

func forgeURLForRemote(repoPath, remote string) (string, error) {
	out, err := runGit(repoPath, "remote", "get-url", remote)
	if err != nil {
		return "", fmt.Errorf("Failed to get remote URL: %v", err)
	}
	if !out.ok {
		return "", fmt.Errorf("Failed to get remote URL: %s", out.stderr)
	}
	raw := strings.TrimSpace(out.stdout)
	if url, ok := forgeWebBaseURL(raw, gitlabFor(repoPath) != nil); ok {
		return url, nil
	}
	return "", fmt.Errorf("Remote URL is not a GitHub or GitLab repository: %s", raw)
}

// Remote is a git remote with its normalized web URL (Rust GitHubRemote).
type Remote struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// githubRemotes lists the remotes that point at GitHub or GitLab, origin
// first (Rust get_github_remotes).
func githubRemotes(repoPath string) ([]Remote, error) {
	out, err := runGit(repoPath, "remote")
	if err != nil {
		return nil, fmt.Errorf("Failed to list remotes: %v", err)
	}
	if !out.ok {
		return nil, fmt.Errorf("Failed to list remotes: %s", out.stderr)
	}
	treatAsGitLab := gitlabFor(repoPath) != nil
	var remotes []Remote
	for _, line := range strings.Split(out.stdout, "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		urlOut, err := runGit(repoPath, "remote", "get-url", name)
		if err != nil || !urlOut.ok {
			continue
		}
		if url, ok := forgeWebBaseURL(strings.TrimSpace(urlOut.stdout), treatAsGitLab); ok {
			remotes = append(remotes, Remote{Name: name, URL: url})
		}
	}
	sort.SliceStable(remotes, func(i, j int) bool { return remotes[i].Name == "origin" && remotes[j].Name != "origin" })
	return remotes, nil
}

// trimSuffixAll is Rust's trim_end_matches(suffix).
func trimSuffixAll(s, suffix string) string {
	for strings.HasSuffix(s, suffix) {
		s = strings.TrimSuffix(s, suffix)
	}
	return s
}

func hostUsesGitLabWebPaths(host string) bool {
	lower := strings.ToLower(host)
	return lower == "gitlab.com" || strings.Contains(lower, "gitlab")
}

// forgeWebBaseURL mirrors git::forge_web_base_url: an https (or preserved
// http) web URL for github.com and GitLab hosts, nothing for other forges.
func forgeWebBaseURL(remoteURL string, treatAsGitLab bool) (string, bool) {
	host, ok := projects.ExtractHost(remoteURL)
	if !ok {
		return "", false
	}
	path, ok := projects.ExtractRepoPath(remoteURL)
	if !ok {
		return "", false
	}
	lower := strings.ToLower(host)
	isGitLab := hostUsesGitLabWebPaths(host) || (treatAsGitLab && !strings.Contains(lower, "github"))
	if lower != "github.com" && !isGitLab {
		return "", false
	}
	for _, scheme := range []string{"https", "http"} {
		if rest, found := strings.CutPrefix(remoteURL, scheme+"://"); found {
			authority, _, _ := strings.Cut(rest, "/")
			authority = authority[strings.LastIndex(authority, "@")+1:]
			if authority == "" {
				return "", false
			}
			return scheme + "://" + authority + "/" + path, true
		}
	}
	return "https://" + lower + "/" + path, true
}

// LinkedRepo is a GitHub repository reached through one of the project's
// remotes (Rust LinkedGitHubRepo).
type LinkedRepo struct {
	Remote string
	Repo   string // owner/name
}

// RepoSlug returns `owner/name` from a GitHub remote URL (HTTPS or SSH).
func RepoSlug(url string) (string, bool) {
	url = trimSuffixAll(trimSuffixAll(strings.TrimSpace(url), "/"), ".git")
	var path string
	found := false
	for _, prefix := range []string{"https://github.com/", "http://github.com/", "ssh://git@github.com/", "git@github.com:"} {
		if path, found = strings.CutPrefix(url, prefix); found {
			break
		}
	}
	if !found {
		return "", false
	}
	owner, name, ok := strings.Cut(path, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return owner + "/" + name, true
}

// linkedRepos returns one entry per GitHub `owner/name`, in remote order.
func linkedRepos(remotes []Remote) []LinkedRepo {
	seen := map[string]bool{}
	var linked []LinkedRepo
	for _, r := range remotes {
		repo, ok := RepoSlug(r.URL)
		if !ok || seen[repo] {
			continue
		}
		seen[repo] = true
		linked = append(linked, LinkedRepo{Remote: r.Name, Repo: repo})
	}
	return linked
}

func linkedReposAt(projectPath string) []LinkedRepo {
	remotes, err := githubRemotes(projectPath)
	if err != nil {
		log.Printf("Could not list GitHub remotes for %s: %v", projectPath, err)
		return nil
	}
	return linkedRepos(remotes)
}

// RemoteNameForRepo returns the remote whose URL is `owner/name`
// (Rust remote_name_for_github_repo).
func RemoteNameForRepo(projectPath, repo string) (string, bool) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", false
	}
	for _, linked := range linkedReposAt(projectPath) {
		if linked.Repo == repo {
			return linked.Remote, true
		}
	}
	return "", false
}

// ContextRepoKey is the context-file key for a source repository, falling
// back to the origin remote (Rust context_repo_key).
func ContextRepoKey(projectPath, repo string) (string, error) {
	if owner, name, ok := strings.Cut(strings.TrimSpace(repo), "/"); ok && owner != "" && name != "" {
		return owner + "-" + name, nil
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return "", err
	}
	return id.Key(), nil
}

// ItemKey keeps issue #12 of two repositories distinct (Rust github_item_key).
func ItemKey(repo string, number uint32) string {
	if repo = strings.TrimSpace(repo); repo != "" {
		return fmt.Sprintf("%s#%d", repo, number)
	}
	return fmt.Sprintf("#%d", number)
}

// collectLinked runs query once per linked GitHub repository (or once with
// nil when there is none). A failing remote is skipped unless every remote
// fails; an authentication error stops at once.
func collectLinked[T any](projectPath string, query func(source *LinkedRepo) (T, error)) ([]T, error) {
	repos := linkedReposAt(projectPath)
	if len(repos) == 0 {
		v, err := query(nil)
		if err != nil {
			return nil, err
		}
		return []T{v}, nil
	}
	var values []T
	var firstErr error
	for i := range repos {
		v, err := query(&repos[i])
		if err != nil {
			if IsGhCLIAuthError(err.Error()) {
				return nil, err
			}
			log.Printf("Skipping GitHub remote %s (%s): %v", repos[i].Remote, repos[i].Repo, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		values = append(values, v)
	}
	if len(values) == 0 {
		if firstErr == nil {
			firstErr = errors.New("GitHub query failed")
		}
		return nil, firstErr
	}
	return values, nil
}

// sourcesAt is every linked repository, or a single nil source.
func sourcesAt(projectPath string) []*LinkedRepo {
	repos := linkedReposAt(projectPath)
	if len(repos) == 0 {
		return []*LinkedRepo{nil}
	}
	sources := make([]*LinkedRepo, len(repos))
	for i := range repos {
		sources[i] = &repos[i]
	}
	return sources
}

func sourceRepo(source *LinkedRepo) string {
	if source == nil {
		return ""
	}
	return source.Repo
}
