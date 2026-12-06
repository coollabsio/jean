package sentry

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
)

// Dispatch arms of the "Sentry Issues" group in jean-core/src/http_server/dispatch.rs.

func init() {
	core.CommandRequired("test_sentry_auth_token", []string{"auth_token"}, func(ctx context.Context, _ *core.Runtime, a tokenArgs) ([]ProjectMapping, error) {
		return TestAuthToken(ctx, a.AuthToken)
	})
	core.CommandRequired("list_sentry_projects", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a projectArgs) ([]ProjectMapping, error) {
		return ListProjects(ctx, rt, a.ProjectID)
	})
	core.CommandRequired("list_sentry_issues", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a listArgs) ([]Issue, error) {
		return ListIssues(ctx, rt, a.ProjectID, a.Query)
	})
	core.CommandRequired("get_sentry_issue", []string{"project_id", "issue_id"}, func(ctx context.Context, rt *core.Runtime, a issueArgs) (IssueContext, error) {
		return GetIssue(ctx, rt, a.ProjectID, a.IssueID)
	})
	core.CommandRequired("get_sentry_issue_context_contents", []string{"session_id", "project_id"}, func(ctx context.Context, rt *core.Runtime, a sessionArgs) ([]IssueContext, error) {
		return GetIssueContextContents(ctx, rt, a.SessionID, a.WorktreeID, a.ProjectID)
	})
	core.CommandRequired("load_sentry_issue_context", []string{"session_id", "project_id", "issue_id"}, func(ctx context.Context, rt *core.Runtime, a sessionIssueArgs) (IssueContext, error) {
		return LoadIssueContext(ctx, rt, a.SessionID, a.ProjectID, a.IssueID)
	})
	core.CommandRequired("remove_sentry_issue_context", []string{"session_id", "project_id", "issue_id"}, func(_ context.Context, rt *core.Runtime, a sessionIssueArgs) (any, error) {
		return nil, RemoveIssueContext(rt, a.SessionID, a.ProjectID, a.IssueID)
	})
}

type tokenArgs struct {
	AuthToken string `json:"authToken"`
}

type projectArgs struct {
	ProjectID string `json:"projectId"`
}

type listArgs struct {
	ProjectID string  `json:"projectId"`
	Query     *string `json:"query"`
}

type issueArgs struct {
	ProjectID string `json:"projectId"`
	IssueID   string `json:"issueId"`
}

type sessionArgs struct {
	SessionID  string  `json:"sessionId"`
	WorktreeID *string `json:"worktreeId"`
	ProjectID  string  `json:"projectId"`
}

type sessionIssueArgs struct {
	SessionID string `json:"sessionId"`
	ProjectID string `json:"projectId"`
	IssueID   string `json:"issueId"`
}
