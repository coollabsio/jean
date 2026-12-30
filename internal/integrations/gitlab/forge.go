package gitlab

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// forge is the github.Forge of GitLab projects. Merge requests are its pull
// requests.
type forge struct{}

var _ github.Forge = forge{}

func init() { github.SetForge(projects.ProviderGitLab, forge{}) }

func (forge) Provider() projects.GitProvider { return projects.ProviderGitLab }

func (forge) ListLabels(ctx context.Context, rt *core.Runtime, projectPath string) ([]github.Label, error) {
	return ListLabels(ctx, rt, projectPath)
}

func (forge) ListIssues(ctx context.Context, rt *core.Runtime, projectPath string, state *string) (github.IssueListResult, error) {
	return ListIssues(ctx, rt, projectPath, state)
}

func (forge) SearchIssues(ctx context.Context, rt *core.Runtime, projectPath, query string) ([]github.Issue, error) {
	return SearchIssues(ctx, rt, projectPath, query)
}

func (forge) GetIssue(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (github.Issue, error) {
	return GetIssueByNumber(ctx, rt, projectPath, number)
}

func (forge) GetIssueDetail(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (github.IssueDetail, error) {
	return GetIssueDetail(ctx, rt, projectPath, number)
}

func (forge) ListPRs(ctx context.Context, rt *core.Runtime, projectPath string, state *string) ([]github.PullRequest, error) {
	return ListMRs(ctx, rt, projectPath, state)
}

func (forge) SearchPRs(ctx context.Context, rt *core.Runtime, projectPath, query string) ([]github.PullRequest, error) {
	return SearchMRs(ctx, rt, projectPath, query)
}

func (forge) GetPR(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (github.PullRequest, error) {
	return GetMRByNumber(ctx, rt, projectPath, number)
}

func (forge) GetPRDetail(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (github.PullRequestDetail, error) {
	return GetMRDetail(ctx, rt, projectPath, number)
}

func (forge) GetPRReviewComments(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) ([]github.ReviewComment, error) {
	return GetMRReviewComments(ctx, rt, projectPath, number)
}

func (forge) GetPRDiff(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (string, error) {
	return GetMRDiff(ctx, rt, projectPath, number)
}

// GetPRStatus has no review decision: GitLab approvals do not map onto
// GitHub reviews. CI comes from the pipeline, mergeability from merge_status.
func (forge) GetPRStatus(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (github.ForgePRStatus, error) {
	raw, err := FetchMRStatusRaw(ctx, rt, projectPath, number)
	if err != nil {
		return github.ForgePRStatus{}, err
	}
	status := github.ForgePRStatus{
		State: prState(raw.State), IsDraft: raw.IsDraft, BaseBranch: raw.TargetBranch,
	}
	if raw.PipelineStatus != nil {
		status.CheckStatus = pipelineCheckStatus(*raw.PipelineStatus)
	}
	if raw.MergeStatus != nil {
		m := mergeableStatus(*raw.MergeStatus)
		status.Mergeable = &m
	}
	return status, nil
}

func (forge) GetPRHead(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (github.PRHead, error) {
	return GetMRHead(ctx, rt, projectPath, number)
}

func (forge) FindOpenPRForBranch(ctx context.Context, rt *core.Runtime, projectPath, branch string) (*github.PRLink, error) {
	mr, err := ViewOpenMRForBranch(ctx, rt, projectPath, branch)
	if err != nil || mr == nil {
		return nil, err
	}
	return &github.PRLink{Number: mr.Number, URL: mr.URL, Title: mr.Title}, nil
}

func (forge) GetPRLink(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) (github.PRLink, error) {
	mr, err := GetMRBrief(ctx, rt, projectPath, number)
	if err != nil {
		return github.PRLink{}, err
	}
	return github.PRLink{Number: mr.Number, URL: mr.URL, Title: mr.Title}, nil
}

func (forge) CreatePR(ctx context.Context, rt *core.Runtime, projectPath, head, base, title, body string) (github.PRLink, error) {
	mr, err := CreateMR(ctx, rt, projectPath, head, base, title, body)
	if err != nil {
		return github.PRLink{}, err
	}
	return github.PRLink{Number: mr.Number, URL: mr.URL, Title: title}, nil
}

func (forge) MergePR(ctx context.Context, rt *core.Runtime, projectPath string, number uint32) error {
	return MergeMR(ctx, rt, projectPath, number)
}

func (forge) OpenNewPRPage(ctx context.Context, rt *core.Runtime, projectPath string, draft bool, base string) (string, error) {
	return OpenMRWeb(ctx, rt, projectPath, draft, base)
}

func (forge) AddComment(ctx context.Context, rt *core.Runtime, projectPath, kind string, number uint32, body string) error {
	return AddComment(ctx, rt, projectPath, kind, number, body)
}

// prState maps GitLab's MR state. locked (open, discussion locked) is open.
func prState(s string) github.PRState {
	switch s {
	case "merged":
		return github.PRStateMerged
	case "closed":
		return github.PRStateClosed
	}
	return github.PRStateOpen
}

func pipelineCheckStatus(s string) *github.CheckStatus {
	var c github.CheckStatus
	switch s {
	case "success":
		c = github.CheckSuccess
	case "failed":
		c = github.CheckFailure
	case "running", "pending", "created", "waiting_for_resource", "preparing", "scheduled", "manual":
		c = github.CheckPending
	default:
		return nil
	}
	return &c
}

func mergeableStatus(s string) github.MergeableStatus {
	switch s {
	case "can_be_merged", "mergeable":
		return github.Mergeable
	case "cannot_be_merged", "cannot_be_merged_recheck", "broken_status", "conflict":
		return github.Conflicting
	}
	return github.Unknown
}
