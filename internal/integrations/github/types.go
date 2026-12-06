package github

// Types from jean-core/src/projects/github_issues.rs. They use Pattern B
// (camelCase JSON) except where Rust has no rename_all.

// Label is a GitHub issue label (Rust GitHubLabel).
type Label struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Author is a GitHub user (Rust GitHubAuthor).
type Author struct {
	Login string `json:"login"`
}

// Issue is one entry of `gh issue list` (Rust GitHubIssue).
type Issue struct {
	Number    uint32  `json:"number"`
	Title     string  `json:"title"`
	Body      *string `json:"body"`
	State     string  `json:"state"`
	Labels    []Label `json:"labels"`
	CreatedAt string  `json:"createdAt"`
	Author    Author  `json:"author"`
	// Repo is the `owner/name` the issue came from; Remote is the git remote
	// that points at it. Both are set only for multi-remote lookups.
	Repo   string `json:"repo,omitempty"`
	Remote string `json:"remote,omitempty"`
}

// Comment is an issue or PR comment (Rust GitHubComment).
type Comment struct {
	Body      string `json:"body"`
	Author    Author `json:"author"`
	CreatedAt string `json:"createdAt"`
}

// IssueDetail is `gh issue view` with comments (Rust GitHubIssueDetail).
type IssueDetail struct {
	Number    uint32    `json:"number"`
	Title     string    `json:"title"`
	Body      *string   `json:"body"`
	State     string    `json:"state"`
	Labels    []Label   `json:"labels"`
	CreatedAt string    `json:"createdAt"`
	Author    Author    `json:"author"`
	URL       string    `json:"url"`
	Comments  []Comment `json:"comments"`
}

// IssueListResult is list_github_issues' result (Rust GitHubIssueListResult).
type IssueListResult struct {
	Issues     []Issue `json:"issues"`
	TotalCount uint32  `json:"totalCount"`
}

// IssueContext is an issue passed into worktree creation. Rust has no
// rename_all here, so the fields are single words.
type IssueContext struct {
	Number   uint32    `json:"number"`
	Title    string    `json:"title"`
	Body     *string   `json:"body"`
	Comments []Comment `json:"comments"`
	// Repo is `owner/name` when the issue is not the gh-selected repository.
	Repo string `json:"repo,omitempty"`
}

// LoadedIssueContext describes a saved issue context.
type LoadedIssueContext struct {
	Number       uint32 `json:"number"`
	Title        string `json:"title"`
	CommentCount int    `json:"commentCount"`
	RepoOwner    string `json:"repoOwner"`
	RepoName     string `json:"repoName"`
}

// PullRequest is one entry of `gh pr list` (Rust GitHubPullRequest).
type PullRequest struct {
	Number      uint32  `json:"number"`
	Title       string  `json:"title"`
	Body        *string `json:"body"`
	State       string  `json:"state"`
	HeadRefName string  `json:"headRefName"`
	BaseRefName string  `json:"baseRefName"`
	IsDraft     bool    `json:"isDraft"`
	CreatedAt   string  `json:"createdAt"`
	Author      Author  `json:"author"`
	Labels      []Label `json:"labels"`
	Repo        string  `json:"repo,omitempty"`
	Remote      string  `json:"remote,omitempty"`
}

// Review is a PR review (Rust GitHubReview).
type Review struct {
	Body        string  `json:"body"`
	State       string  `json:"state"`
	Author      Author  `json:"author"`
	SubmittedAt *string `json:"submittedAt"`
}

// ReviewComment is an inline review comment (Rust GitHubReviewComment).
type ReviewComment struct {
	Author     Author  `json:"author"`
	Body       string  `json:"body"`
	CreatedAt  string  `json:"createdAt"`
	DiffHunk   string  `json:"diffHunk"`
	Path       string  `json:"path"`
	StartLine  *uint32 `json:"startLine"`
	Line       *uint32 `json:"line"`
	IsOutdated bool    `json:"isOutdated"`
	IsResolved bool    `json:"isResolved"`
}

// PullRequestDetail is `gh pr view` with comments, reviews and checks
// (Rust GitHubPullRequestDetail).
type PullRequestDetail struct {
	Number      uint32    `json:"number"`
	Title       string    `json:"title"`
	Body        *string   `json:"body"`
	State       string    `json:"state"`
	HeadRefName string    `json:"headRefName"`
	BaseRefName string    `json:"baseRefName"`
	IsDraft     bool      `json:"isDraft"`
	CreatedAt   string    `json:"createdAt"`
	Author      Author    `json:"author"`
	URL         string    `json:"url"`
	Labels      []Label   `json:"labels"`
	Comments    []Comment `json:"comments"`
	Reviews     []Review  `json:"reviews"`
	Additions   uint32    `json:"additions"`
	Deletions   uint32    `json:"deletions"`
	// ReviewDecision is APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED, or "".
	ReviewDecision    string          `json:"reviewDecision"`
	ReviewRequests    []ReviewRequest `json:"reviewRequests"`
	StatusCheckRollup []StatusCheck   `json:"statusCheckRollup"`
}

// ReviewRequest is a requested reviewer: a user (Login) or a team (Name).
type ReviewRequest struct {
	Login *string `json:"login"`
	Name  *string `json:"name"`
}

// StatusCheck is one statusCheckRollup entry: a CheckRun (name, status,
// conclusion, detailsUrl) or a StatusContext (context, state, targetUrl).
type StatusCheck struct {
	Name         *string `json:"name"`
	WorkflowName *string `json:"workflowName"`
	Status       *string `json:"status"`
	Conclusion   *string `json:"conclusion"`
	DetailsURL   *string `json:"detailsUrl"`
	Context      *string `json:"context"`
	State        *string `json:"state"`
	TargetURL    *string `json:"targetUrl"`
}

// PullRequestContext is a PR passed into worktree creation.
type PullRequestContext struct {
	Number      uint32    `json:"number"`
	Title       string    `json:"title"`
	Body        *string   `json:"body"`
	HeadRefName string    `json:"headRefName"`
	BaseRefName string    `json:"baseRefName"`
	Comments    []Comment `json:"comments"`
	Reviews     []Review  `json:"reviews"`
	Diff        *string   `json:"diff"`
	Repo        string    `json:"repo,omitempty"`
}

// LoadedPullRequestContext describes a saved PR context.
type LoadedPullRequestContext struct {
	Number       uint32 `json:"number"`
	Title        string `json:"title"`
	CommentCount int    `json:"commentCount"`
	ReviewCount  int    `json:"reviewCount"`
	RepoOwner    string `json:"repoOwner"`
	RepoName     string `json:"repoName"`
}

// DependabotAlert is a Dependabot alert flattened for the frontend.
type DependabotAlert struct {
	Number           uint32  `json:"number"`
	State            string  `json:"state"`
	PackageName      string  `json:"packageName"`
	PackageEcosystem string  `json:"packageEcosystem"`
	ManifestPath     string  `json:"manifestPath"`
	GhsaID           string  `json:"ghsaId"`
	CveID            *string `json:"cveId"`
	Severity         string  `json:"severity"`
	Summary          string  `json:"summary"`
	Description      string  `json:"description"`
	CreatedAt        string  `json:"createdAt"`
	HTMLURL          string  `json:"htmlUrl"`
}

// SecurityAlertContext is a Dependabot alert passed into worktree creation.
type SecurityAlertContext struct {
	Number           uint32  `json:"number"`
	PackageName      string  `json:"packageName"`
	PackageEcosystem string  `json:"packageEcosystem"`
	Severity         string  `json:"severity"`
	Summary          string  `json:"summary"`
	Description      string  `json:"description"`
	GhsaID           string  `json:"ghsaId"`
	CveID            *string `json:"cveId"`
	ManifestPath     string  `json:"manifestPath"`
	HTMLURL          *string `json:"htmlUrl"`
}

// LoadedSecurityAlertContext describes a saved security alert context.
type LoadedSecurityAlertContext struct {
	Number      uint32 `json:"number"`
	PackageName string `json:"packageName"`
	Severity    string `json:"severity"`
	Summary     string `json:"summary"`
	RepoOwner   string `json:"repoOwner"`
	RepoName    string `json:"repoName"`
}

// AdvisoryVulnerability is one affected package of an advisory.
type AdvisoryVulnerability struct {
	PackageName            string  `json:"packageName"`
	PackageEcosystem       string  `json:"packageEcosystem"`
	VulnerableVersionRange *string `json:"vulnerableVersionRange"`
	PatchedVersions        *string `json:"patchedVersions"`
}

// RepositoryAdvisory is a repository security advisory for the frontend.
type RepositoryAdvisory struct {
	GhsaID          string                  `json:"ghsaId"`
	CveID           *string                 `json:"cveId"`
	Summary         string                  `json:"summary"`
	Description     string                  `json:"description"`
	Severity        string                  `json:"severity"`
	State           string                  `json:"state"`
	AuthorLogin     *string                 `json:"authorLogin"`
	CreatedAt       string                  `json:"createdAt"`
	PublishedAt     *string                 `json:"publishedAt"`
	HTMLURL         string                  `json:"htmlUrl"`
	Vulnerabilities []AdvisoryVulnerability `json:"vulnerabilities"`
}

// AdvisoryContext is an advisory passed into worktree creation.
type AdvisoryContext struct {
	GhsaID          string                  `json:"ghsaId"`
	Severity        string                  `json:"severity"`
	Summary         string                  `json:"summary"`
	Description     string                  `json:"description"`
	CveID           *string                 `json:"cveId"`
	Vulnerabilities []AdvisoryVulnerability `json:"vulnerabilities"`
	HTMLURL         *string                 `json:"htmlUrl"`
}

// LoadedAdvisoryContext describes a saved advisory context.
type LoadedAdvisoryContext struct {
	GhsaID    string `json:"ghsaId"`
	Severity  string `json:"severity"`
	Summary   string `json:"summary"`
	RepoOwner string `json:"repoOwner"`
	RepoName  string `json:"repoName"`
}

// nonNil returns s, or an empty slice for nil, so it encodes as [] like a
// Rust Vec.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (i *IssueDetail) normalize() {
	i.Labels = nonNil(i.Labels)
	i.Comments = nonNil(i.Comments)
}

func (p *PullRequestDetail) normalize() {
	p.Labels = nonNil(p.Labels)
	p.Comments = nonNil(p.Comments)
	p.Reviews = nonNil(p.Reviews)
	p.ReviewRequests = nonNil(p.ReviewRequests)
	p.StatusCheckRollup = nonNil(p.StatusCheckRollup)
}
