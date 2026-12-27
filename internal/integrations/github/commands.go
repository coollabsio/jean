package github

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
)

// Commands for GitHub issues and PRs, Dependabot alerts, repository
// advisories, discussions, search, and workflow runs.

func init() {
	command("list_github_labels", []string{"project_path"}, func(rt *core.Runtime, a projectArgs) ([]Label, error) {
		return ListLabels(rt, a.ProjectPath)
	})
	command("list_github_issues", []string{"project_path"}, func(rt *core.Runtime, a projectArgs) (IssueListResult, error) {
		return ListIssues(rt, a.ProjectPath, a.State)
	})
	command("search_github_issues", []string{"project_path", "query"}, func(rt *core.Runtime, a projectArgs) ([]Issue, error) {
		return SearchIssues(rt, a.ProjectPath, a.Query)
	})
	command("get_github_issue", []string{"project_path", "issue_number"}, func(rt *core.Runtime, a projectArgs) (IssueDetail, error) {
		return GetIssue(rt, a.ProjectPath, a.IssueNumber, deref(a.Repo))
	})
	command("get_github_issue_by_number", []string{"project_path", "issue_number"}, func(rt *core.Runtime, a projectArgs) (Issue, error) {
		return GetIssueByNumber(rt, a.ProjectPath, a.IssueNumber)
	})
	command("list_github_issues_by_number", []string{"project_path", "issue_number"}, func(rt *core.Runtime, a projectArgs) ([]Issue, error) {
		return ListIssuesByNumber(rt, a.ProjectPath, a.IssueNumber)
	})
	command("add_github_comment", []string{"project_path", "kind", "number", "body"}, func(rt *core.Runtime, a projectArgs) (any, error) {
		return nil, AddComment(rt, a.ProjectPath, a.Kind, a.Number, a.Body, deref(a.Repo))
	})

	command("list_github_prs", []string{"project_path"}, func(rt *core.Runtime, a projectArgs) ([]PullRequest, error) {
		return ListPRs(rt, a.ProjectPath, a.State)
	})
	command("search_github_prs", []string{"project_path", "query"}, func(rt *core.Runtime, a projectArgs) ([]PullRequest, error) {
		return SearchPRs(rt, a.ProjectPath, a.Query)
	})
	command("get_github_pr", []string{"project_path", "pr_number"}, func(rt *core.Runtime, a projectArgs) (PullRequestDetail, error) {
		return GetPR(rt, a.ProjectPath, a.PRNumber, deref(a.Repo))
	})
	command("get_github_pr_by_number", []string{"project_path", "pr_number"}, func(rt *core.Runtime, a projectArgs) (PullRequest, error) {
		return GetPRByNumber(rt, a.ProjectPath, a.PRNumber)
	})
	command("list_github_prs_by_number", []string{"project_path", "pr_number"}, func(rt *core.Runtime, a projectArgs) ([]PullRequest, error) {
		return ListPRsByNumber(rt, a.ProjectPath, a.PRNumber)
	})
	command("get_pr_review_comments", []string{"project_path", "pr_number"}, func(rt *core.Runtime, a projectArgs) ([]ReviewComment, error) {
		return GetPRReviewComments(rt, a.ProjectPath, a.PRNumber)
	})

	command("load_issue_context", []string{"session_id", "issue_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) (LoadedIssueContext, error) {
		return LoadIssueContext(rt, a.SessionID, a.IssueNumber, a.ProjectPath)
	})
	command("attach_loaded_context_to_session", []string{"session_id", "kind", "number", "project_path"}, func(rt *core.Runtime, a sessionArgs) (any, error) {
		return nil, AttachLoadedContextToSession(rt, a.SessionID, a.Kind, a.Number, a.ProjectPath)
	})
	command("list_loaded_issue_contexts", []string{"session_id"}, func(rt *core.Runtime, a sessionArgs) ([]LoadedIssueContext, error) {
		return ListLoadedIssueContexts(rt, a.SessionID, a.WorktreeID)
	})
	contextRemoval("remove_issue_context", []string{"session_id", "issue_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) error {
		return RemoveIssueContext(rt, a.SessionID, a.WorktreeID, a.IssueNumber, a.ProjectPath)
	})

	command("load_pr_context", []string{"session_id", "pr_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) (LoadedPullRequestContext, error) {
		return LoadPRContext(rt, a.SessionID, a.PRNumber, a.ProjectPath)
	})
	command("list_loaded_pr_contexts", []string{"session_id"}, func(rt *core.Runtime, a sessionArgs) ([]LoadedPullRequestContext, error) {
		return ListLoadedPRContexts(rt, a.SessionID, a.WorktreeID)
	})
	contextRemoval("remove_pr_context", []string{"session_id", "pr_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) error {
		return RemovePRContext(rt, a.SessionID, a.PRNumber, a.ProjectPath)
	})

	command("list_dependabot_alerts", []string{"project_path"}, func(rt *core.Runtime, a projectArgs) ([]DependabotAlert, error) {
		return ListDependabotAlerts(rt, a.ProjectPath, a.State)
	})
	command("get_dependabot_alert", []string{"project_path", "alert_number"}, func(rt *core.Runtime, a projectArgs) (DependabotAlert, error) {
		return GetDependabotAlert(rt, a.ProjectPath, a.AlertNumber)
	})
	command("load_security_alert_context", []string{"session_id", "alert_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) (LoadedSecurityAlertContext, error) {
		return LoadSecurityAlertContext(rt, a.SessionID, a.AlertNumber, a.ProjectPath)
	})
	command("list_loaded_security_contexts", []string{"session_id"}, func(rt *core.Runtime, a sessionArgs) ([]LoadedSecurityAlertContext, error) {
		return ListLoadedSecurityContexts(rt, a.SessionID, a.WorktreeID)
	})
	contextRemoval("remove_security_context", []string{"session_id", "alert_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) error {
		return RemoveSecurityContext(rt, a.SessionID, a.AlertNumber, a.ProjectPath)
	})
	command("get_security_context_content", []string{"session_id", "alert_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) (string, error) {
		return SecurityContextContent(rt, a.SessionID, a.AlertNumber, a.ProjectPath)
	})

	command("list_repository_advisories", []string{"project_path"}, func(rt *core.Runtime, a projectArgs) ([]RepositoryAdvisory, error) {
		return ListRepositoryAdvisories(rt, a.ProjectPath, a.State)
	})
	command("get_repository_advisory", []string{"project_path", "ghsa_id"}, func(rt *core.Runtime, a projectArgs) (RepositoryAdvisory, error) {
		return GetRepositoryAdvisory(rt, a.ProjectPath, a.GhsaID)
	})
	command("load_advisory_context", []string{"session_id", "ghsa_id", "project_path"}, func(rt *core.Runtime, a sessionArgs) (LoadedAdvisoryContext, error) {
		return LoadAdvisoryContext(rt, a.SessionID, a.GhsaID, a.ProjectPath)
	})
	command("list_loaded_advisory_contexts", []string{"session_id"}, func(rt *core.Runtime, a sessionArgs) ([]LoadedAdvisoryContext, error) {
		return ListLoadedAdvisoryContexts(rt, a.SessionID, a.WorktreeID)
	})
	contextRemoval("remove_advisory_context", []string{"session_id", "ghsa_id", "project_path"}, func(rt *core.Runtime, a sessionArgs) error {
		return RemoveAdvisoryContext(rt, a.SessionID, a.GhsaID, a.ProjectPath)
	})
	command("get_advisory_context_content", []string{"session_id", "ghsa_id", "project_path"}, func(rt *core.Runtime, a sessionArgs) (string, error) {
		return AdvisoryContextContent(rt, a.SessionID, a.GhsaID, a.ProjectPath, a.WorktreeID)
	})
	command("get_context_link_usage", nil, func(rt *core.Runtime, a struct {
		ProjectPath *string `json:"projectPath"`
		ProjectID   *string `json:"projectId"`
	}) (ContextLinkUsage, error) {
		return GetContextLinkUsage(rt, a.ProjectPath, a.ProjectID)
	})

	command("list_github_discussions", []string{"project_path"}, func(rt *core.Runtime, a projectArgs) (DiscussionPage, error) {
		return ListDiscussions(rt, a.ProjectPath, a.State, a.After)
	})
	command("search_github_discussions", []string{"project_path", "query"}, func(rt *core.Runtime, a projectArgs) ([]Discussion, error) {
		return SearchDiscussions(rt, a.ProjectPath, a.Query)
	})
	command("get_github_discussion", []string{"project_path", "discussion_number"}, func(rt *core.Runtime, a projectArgs) (DiscussionDetail, error) {
		return GetDiscussion(rt, a.ProjectPath, a.DiscussionNumber)
	})
	command("load_discussion_context", []string{"session_id", "discussion_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) (LoadedDiscussionContext, error) {
		return LoadDiscussionContext(rt, a.SessionID, a.DiscussionNumber, a.ProjectPath)
	})
	command("list_loaded_discussion_contexts", []string{"session_id"}, func(rt *core.Runtime, a sessionArgs) ([]LoadedDiscussionContext, error) {
		return ListLoadedDiscussionContexts(rt, a.SessionID, a.WorktreeID)
	})
	contextRemoval("remove_discussion_context", []string{"session_id", "discussion_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) error {
		return RemoveDiscussionContext(rt, a.SessionID, a.DiscussionNumber, a.ProjectPath)
	})
	command("get_discussion_context_content", []string{"session_id", "discussion_number", "project_path"}, func(rt *core.Runtime, a sessionArgs) (string, error) {
		return DiscussionContextContent(rt, a.DiscussionNumber, a.ProjectPath)
	})

	command("list_workflow_runs", []string{"project_path"}, func(rt *core.Runtime, a projectArgs) (WorkflowRunsResult, error) {
		return ListWorkflowRuns(rt, a.ProjectPath, a.Branch)
	})
	command("cancel_workflow_run", []string{"project_path", "run_id"}, func(rt *core.Runtime, a workflowRunArgs) (any, error) {
		return nil, CancelWorkflowRun(rt, a.ProjectPath, a.RunID)
	})
	command("rerun_workflow_run", []string{"project_path", "run_id"}, func(rt *core.Runtime, a workflowRunArgs) (any, error) {
		return nil, RerunWorkflowRun(rt, a.ProjectPath, a.RunID, a.FailedOnly)
	})
}

// workflowRunArgs are the arguments of the commands that change one run.
type workflowRunArgs struct {
	ProjectPath string `json:"projectPath"`
	RunID       uint64 `json:"runId"`
	FailedOnly  bool   `json:"failedOnly"`
}

// projectArgs are the arguments of the commands that address a repository.
type projectArgs struct {
	ProjectPath      string  `json:"projectPath"`
	State            *string `json:"state"`
	Query            string  `json:"query"`
	Repo             *string `json:"repo"`
	IssueNumber      uint32  `json:"issueNumber"`
	PRNumber         uint32  `json:"prNumber"`
	AlertNumber      uint32  `json:"alertNumber"`
	DiscussionNumber uint32  `json:"discussionNumber"`
	GhsaID           string  `json:"ghsaId"`
	Kind             string  `json:"kind"`
	Number           uint32  `json:"number"`
	Body             string  `json:"body"`
	After            *string `json:"after"`
	Branch           *string `json:"branch"`
}

// sessionArgs are the arguments of the commands that manage a session's
// saved contexts.
type sessionArgs struct {
	SessionID        string  `json:"sessionId"`
	WorktreeID       *string `json:"worktreeId"`
	ProjectPath      string  `json:"projectPath"`
	IssueNumber      uint32  `json:"issueNumber"`
	PRNumber         uint32  `json:"prNumber"`
	AlertNumber      uint32  `json:"alertNumber"`
	DiscussionNumber uint32  `json:"discussionNumber"`
	GhsaID           string  `json:"ghsaId"`
	Kind             string  `json:"kind"`
	Number           uint32  `json:"number"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// command registers a typed handler that needs no context. An argument
// listed in required (snake_case) that is absent or null fails with
// "Missing field: <name>" before decoding.
func command[A, R any](name string, required []string, fn func(*core.Runtime, A) (R, error)) {
	core.CommandRequired(name, required, func(_ context.Context, rt *core.Runtime, a A) (R, error) {
		return fn(rt, a)
	})
}

// contextRemoval registers a command that removes a saved context and then
// tells clients to refetch "contexts".
func contextRemoval[A any](name string, required []string, fn func(*core.Runtime, A) error) {
	command(name, required, func(rt *core.Runtime, a A) (any, error) {
		if err := fn(rt, a); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("contexts")
		return nil, nil
	})
}
