package gitlab

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
)

// delegate is the github.GitLab the GitHub issue / PR commands call when a
// project resolves to GitLab (Rust github_issues.rs → gitlab_issues.rs).
type delegate struct{}

var _ github.GitLab = delegate{}

func init() { github.SetGitLab(delegate{}) }

func (delegate) IsGitLabProject(projectPath string) bool {
	return isGitLabProject(projectPath)
}

func (delegate) ListLabels(rt *core.Runtime, projectPath string) ([]github.Label, error) {
	return ListLabels(context.Background(), rt, projectPath)
}

func (delegate) ListIssues(rt *core.Runtime, projectPath string, state *string) (github.IssueListResult, error) {
	return ListIssues(context.Background(), rt, projectPath, state)
}

func (delegate) SearchIssues(rt *core.Runtime, projectPath, query string) ([]github.Issue, error) {
	return SearchIssues(context.Background(), rt, projectPath, query)
}

func (delegate) GetIssueByNumber(rt *core.Runtime, projectPath string, number uint32) (github.Issue, error) {
	return GetIssueByNumber(context.Background(), rt, projectPath, number)
}

func (delegate) GetIssueDetail(rt *core.Runtime, projectPath string, number uint32) (github.IssueDetail, error) {
	return GetIssueDetail(context.Background(), rt, projectPath, number)
}

func (delegate) ListMRs(rt *core.Runtime, projectPath string, state *string) ([]github.PullRequest, error) {
	return ListMRs(context.Background(), rt, projectPath, state)
}

func (delegate) SearchMRs(rt *core.Runtime, projectPath, query string) ([]github.PullRequest, error) {
	return SearchMRs(context.Background(), rt, projectPath, query)
}

func (delegate) GetMRByNumber(rt *core.Runtime, projectPath string, number uint32) (github.PullRequest, error) {
	return GetMRByNumber(context.Background(), rt, projectPath, number)
}

func (delegate) GetMRDetail(rt *core.Runtime, projectPath string, number uint32) (github.PullRequestDetail, error) {
	return GetMRDetail(context.Background(), rt, projectPath, number)
}

func (delegate) GetMRReviewComments(rt *core.Runtime, projectPath string, number uint32) ([]github.ReviewComment, error) {
	return GetMRReviewComments(context.Background(), rt, projectPath, number)
}

func (delegate) GetMRDiff(rt *core.Runtime, projectPath string, number uint32) (string, error) {
	return GetMRDiff(context.Background(), rt, projectPath, number)
}

func (delegate) FetchMRStatus(rt *core.Runtime, projectPath string, number uint32) (github.MRStatus, error) {
	s, err := FetchMRStatusRaw(context.Background(), rt, projectPath, number)
	if err != nil {
		return github.MRStatus{}, err
	}
	return github.MRStatus{
		State:          s.State,
		IsDraft:        s.IsDraft,
		PipelineStatus: s.PipelineStatus,
		MergeStatus:    s.MergeStatus,
		TargetBranch:   s.TargetBranch,
	}, nil
}
