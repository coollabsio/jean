package autofix

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// Commands from the Mr. Robot arms of jean-core/src/http_server/dispatch.rs.

func init() {
	register("get_auto_fix_status", getStatus)
	register("request_auto_fix_scan", requestScan)
	register("preview_auto_fix_issues", previewIssues)
	register("clear_auto_fix_failures", clearFailures)
	core.OnStart(start)
	core.OnStop(stop)
}

// register adds a command whose only argument is the project id. Like Rust's
// field(), an absent, null or non-string id fails with "Missing field:
// project_id" (the snake_case retry is the error it reports).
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
	issues, err := github.ListOpenIssueLabels(rt, project.Path)
	if err != nil {
		return nil, err
	}
	var worktrees []projects.Worktree
	for _, w := range data.Worktrees {
		if w.ProjectID == projectID {
			worktrees = append(worktrees, w)
		}
	}
	return buildIssuePreview(issues, worktrees, &settings, robot.startingIssues(projectID), robot.gaveUpIssues(projectID)), nil
}

func clearFailures(_ context.Context, rt *core.Runtime, projectID string) (any, error) {
	robot.clearFailures(projectID)
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}
