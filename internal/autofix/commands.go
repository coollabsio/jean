package autofix

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// Mr. Robot commands.

func init() {
	register("get_auto_fix_status", getStatus)
	register("request_auto_fix_scan", requestScan)
	register("preview_auto_fix_issues", previewIssues)
	register("clear_auto_fix_failures", clearFailures)
	core.CommandRequired("set_auto_fix_issue_skipped", []string{"project_id", "issue_number", "skipped"}, setIssueSkipped)
	core.CommandRequired("start_auto_fix_issue", []string{"project_id", "issue_number"}, startIssueNow)
	core.OnStart(start)
	core.OnStop(stop)
}

// register adds a command whose only argument is the project id. An absent,
// null or non-string id fails with "Missing field: project_id".
func register[R any](name string, fn func(ctx context.Context, rt *core.Runtime, projectID string) (R, error)) {
	core.Register(name, func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var args struct {
			ProjectID *string `json:"projectId"`
		}
		if json.Unmarshal(raw, &args) != nil || args.ProjectID == nil {
			return nil, errors.New("Missing field: project_id")
		}
		return fn(ctx, rt, *args.ProjectID)
	})
}

func getStatus(_ context.Context, rt *core.Runtime, projectID string) (status, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return status{}, err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return status{}, errors.New("Project not found")
	}
	st := robot.status(projectID)
	st.StartedToday = startedToday(project)
	st.HeldPlans = robot.heldPlans(rt, data, projectID)
	st.ActiveNow = project.AutoFixSettings != nil && activeNow(project.AutoFixSettings)
	return st, nil
}

func requestScan(_ context.Context, rt *core.Runtime, projectID string) (any, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(projectID)
	if project == nil || project.AutoFixSettings == nil {
		return nil, errors.New("Configure Mr. Robot first")
	}
	if !project.AutoFixSettings.Enabled {
		return nil, errors.New("Mr. Robot is off")
	}
	if !activeNow(project.AutoFixSettings) {
		return nil, errors.New("Outside active hours on the Jean server")
	}
	if err := robot.requestScan(projectID); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

func previewIssues(_ context.Context, rt *core.Runtime, projectID string) ([]issuePreview, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return nil, errors.New("Project not found")
	}
	if project.AutoFixSettings == nil {
		return nil, errors.New("Configure Mr. Robot first")
	}
	settings := *project.AutoFixSettings
	if robot.status(projectID).RateLimitedUntil != nil {
		return nil, errors.New("Waiting for the GitHub rate limit to reset")
	}
	issues, err := github.ListOpenIssues(rt, project.Path)
	if err != nil {
		return nil, err
	}
	var worktrees []projects.Worktree
	for _, w := range data.Worktrees {
		if w.ProjectID == projectID {
			worktrees = append(worktrees, w)
		}
	}
	known := robot.issueState(project)
	inactive := inactiveWorktreeIDs(worktrees, issues, &settings, known.skipped)
	var active []*projects.Worktree
	for i := range worktrees {
		if isLiveAutoFix(&worktrees[i]) && !inactive[worktrees[i].ID] {
			active = append(active, &worktrees[i])
		}
	}
	return buildIssuePreview(issues, worktrees, &settings, known, robot.projectCapacity(rt, &settings, active, known)), nil
}

func clearFailures(_ context.Context, rt *core.Runtime, projectID string) (any, error) {
	robot.clearFailures(projectID)
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

type setIssueSkippedArgs struct {
	ProjectID   string `json:"projectId"`
	IssueNumber uint32 `json:"issueNumber"`
	Skipped     bool   `json:"skipped"`
}

// setIssueSkipped saves whether Mr. Robot leaves an issue alone. Skipping also
// stops its planning; a Full access turn that edits files continues.
func setIssueSkipped(ctx context.Context, rt *core.Runtime, a setIssueSkippedArgs) (any, error) {
	var stopped []projects.Worktree
	err := projects.UpdateProjectsData(rt, func(data *projects.ProjectsData) error {
		project := data.FindProject(a.ProjectID)
		if project == nil {
			return errors.New("Project not found")
		}
		project.AutoFixSkippedIssues = slices.DeleteFunc(project.AutoFixSkippedIssues, func(n uint32) bool { return n == a.IssueNumber })
		if !a.Skipped {
			return nil
		}
		project.AutoFixSkippedIssues = append(project.AutoFixSkippedIssues, a.IssueNumber)
		for i := range data.Worktrees {
			w := &data.Worktrees[i]
			if w.ProjectID == a.ProjectID && isLiveAutoFix(w) && w.IssueNumber != nil && *w.IssueNumber == a.IssueNumber {
				stopped = append(stopped, *w)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	message := "Issue skipped"
	if !a.Skipped {
		message = "Issue no longer skipped"
	}
	robot.recordActivity(a.ProjectID, message, &a.IssueNumber)
	for i := range stopped {
		robot.clearPendingForWorktrees(map[string]bool{stopped[i].ID: true})
		stopInvestigation(ctx, rt, &stopped[i])
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}
