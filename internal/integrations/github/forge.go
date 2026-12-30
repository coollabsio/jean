package github

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Forge serves the issue and pull request commands for a project hosted on
// a forge other than GitHub. Results use this package's types, so the UI
// does not depend on the provider. This package cannot import the forge
// packages (they import it for the types), so each one registers itself with
// SetForge in init().
type Forge interface {
	// Provider is the provider the forge serves.
	Provider() projects.GitProvider

	ListLabels(ctx context.Context, rt *core.Runtime, projectPath string) ([]Label, error)
	// ListIssues: state is "open" (nil), "closed", or "all".
	ListIssues(ctx context.Context, rt *core.Runtime, projectPath string, state *string) (IssueListResult, error)
	SearchIssues(ctx context.Context, rt *core.Runtime, projectPath, query string) ([]Issue, error)
	GetIssue(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (Issue, error)
	GetIssueDetail(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (IssueDetail, error)

	// ListPRs: state is "open" (nil), "closed", "merged", or "all".
	ListPRs(ctx context.Context, rt *core.Runtime, projectPath string, state *string) ([]PullRequest, error)
	SearchPRs(ctx context.Context, rt *core.Runtime, projectPath, query string) ([]PullRequest, error)
	GetPR(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (PullRequest, error)
	GetPRDetail(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (PullRequestDetail, error)
	GetPRReviewComments(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) ([]ReviewComment, error)
	GetPRDiff(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (string, error)
	GetPRStatus(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (ForgePRStatus, error)
	// GetPRHead returns the PR's source branch and, for a fork PR, the fork
	// repository's clone URLs.
	GetPRHead(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (PRHead, error)

	// FindOpenPRForBranch is the newest open PR whose head is branch, or nil.
	FindOpenPRForBranch(ctx context.Context, rt *core.Runtime, projectPath, branch string) (*PRLink, error)
	GetPRLink(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (PRLink, error)
	// CreatePR opens a PR from head into base. An error for a PR that
	// already exists contains "already exists" or "409".
	CreatePR(ctx context.Context, rt *core.Runtime, projectPath, head, base, title, body string) (PRLink, error)
	// MergePR merges with the repository's merge defaults. It refuses PRs
	// that cannot merge with an actionable error.
	MergePR(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) error
	// OpenNewPRPage pushes the current branch and opens the forge's new PR
	// page in the browser (the `gh pr create --web` counterpart). A blank
	// base keeps the forge's default. It returns what to show the user.
	OpenNewPRPage(ctx context.Context, rt *core.Runtime, projectPath string, draft bool, base string) (string, error)

	// AddComment posts a comment on an issue ("issue") or PR ("pr").
	AddComment(ctx context.Context, rt *core.Runtime, projectPath, kind string, number uint32, body string) error
}

// PRLink is a PR's number, web URL, and title.
type PRLink struct {
	Number uint32
	URL    string
	Title  string
}

// PRHead is a PR's source branch and fork details. Fork fields are empty for a
// same-repository PR.
type PRHead struct {
	Branch   string
	IsFork   bool
	Owner    string
	Repo     string
	HTTPSURL string
	SSHURL   string
}

// ForgePRStatus is a forge's PR status. GetPRStatus adds the worktree, URL,
// display status, and check time. Nil fields are unknown.
type ForgePRStatus struct {
	State          PRState
	IsDraft        bool
	BaseBranch     string
	ReviewDecision *ReviewDecision
	CheckStatus    *CheckStatus
	Mergeable      *MergeableStatus
}

var forges = map[projects.GitProvider]Forge{}

// SetForge registers the forge of provider. A provider without a forge (and
// GitHub always) is served by gh.
func SetForge(provider projects.GitProvider, f Forge) {
	if f == nil {
		delete(forges, provider)
		return
	}
	forges[provider] = f
}

// ForgeFor is the forge of the project's provider, or nil for GitHub.
func ForgeFor(projectPath string) Forge {
	return forges[providerOf(projectPath)]
}

func providerOf(projectPath string) projects.GitProvider {
	provider, _ := projects.ResolveGitProvider(projectPath)
	return provider
}

// unavailableOn is the error for a GitHub-only feature on another forge.
func unavailableOn(f Forge, what string) string {
	return what + " are not available for " + f.Provider().DisplayName() + " projects."
}
