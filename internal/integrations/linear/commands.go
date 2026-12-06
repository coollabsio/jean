package linear

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
)

// Dispatch arms of the "Linear Issues" group in jean-core/src/http_server/dispatch.rs.

func init() {
	core.CommandRequired("list_linear_teams", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a projectArgs) ([]Team, error) {
		return ListTeams(ctx, rt, a.ProjectID)
	})
	core.CommandRequired("list_linear_issues", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a projectArgs) (IssueListResult, error) {
		return ListIssues(ctx, rt, a.ProjectID)
	})
	core.CommandRequired("search_linear_issues", []string{"project_id", "query"}, func(ctx context.Context, rt *core.Runtime, a searchArgs) ([]Issue, error) {
		return SearchIssues(ctx, rt, a.ProjectID, a.Query)
	})
	core.CommandRequired("get_linear_issue", []string{"project_id", "issue_id"}, func(ctx context.Context, rt *core.Runtime, a issueArgs) (IssueDetail, error) {
		return GetIssue(ctx, rt, a.ProjectID, a.IssueID)
	})
	core.CommandRequired("get_linear_issue_by_number", []string{"project_id", "issue_number"}, func(ctx context.Context, rt *core.Runtime, a issueNumberArgs) (*Issue, error) {
		return GetIssueByNumber(ctx, rt, a.ProjectID, a.IssueNumber)
	})
	core.CommandRequired("load_linear_issue_context", []string{"session_id", "project_id", "issue_id"}, func(ctx context.Context, rt *core.Runtime, a sessionIssueArgs) (LoadedIssueContext, error) {
		return LoadIssueContext(ctx, rt, a.SessionID, a.ProjectID, a.IssueID)
	})
	core.CommandRequired("list_loaded_linear_issue_contexts", []string{"session_id", "project_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) ([]LoadedIssueContext, error) {
		return ListLoadedIssueContexts(rt, a.SessionID, a.WorktreeID, a.ProjectID)
	})
	core.CommandRequired("get_linear_issue_context_contents", []string{"session_id", "project_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) ([]IssueContextContent, error) {
		return GetIssueContextContents(rt, a.SessionID, a.WorktreeID, a.ProjectID)
	})
	core.CommandRequired("remove_linear_issue_context", []string{"session_id", "project_id", "identifier"}, func(_ context.Context, rt *core.Runtime, a removeArgs) (any, error) {
		return nil, RemoveIssueContext(rt, a.SessionID, a.ProjectID, a.Identifier)
	})
}

type projectArgs struct {
	ProjectID string `json:"projectId"`
}

type searchArgs struct {
	ProjectID string `json:"projectId"`
	Query     string `json:"query"`
}

type issueArgs struct {
	ProjectID string `json:"projectId"`
	IssueID   string `json:"issueId"`
}

type issueNumberArgs struct {
	ProjectID   string `json:"projectId"`
	IssueNumber int64  `json:"issueNumber"`
}

type sessionIssueArgs struct {
	SessionID string `json:"sessionId"`
	ProjectID string `json:"projectId"`
	IssueID   string `json:"issueId"`
}

type sessionArgs struct {
	SessionID  string  `json:"sessionId"`
	WorktreeID *string `json:"worktreeId"`
	ProjectID  string  `json:"projectId"`
}

type removeArgs struct {
	SessionID  string `json:"sessionId"`
	ProjectID  string `json:"projectId"`
	Identifier string `json:"identifier"`
}
