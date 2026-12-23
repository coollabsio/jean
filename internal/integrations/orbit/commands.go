package orbit

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Orbit task commands. All of them read; none changes an Orbit task.

func init() {
	core.CommandRequired("list_orbit_workspaces", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a projectArgs) ([]Workspace, error) {
		return ListWorkspaces(ctx, rt, a.ProjectID)
	})
	core.CommandRequired("list_orbit_projects", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a projectsArgs) ([]Project, error) {
		return ListProjects(ctx, rt, a.ProjectID, deref(a.WorkspaceID))
	})
	core.CommandRequired("list_orbit_tasks", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a listArgs) (TaskPage, error) {
		return ListTasks(ctx, rt, a.ProjectID, deref(a.Cursor))
	})
	core.CommandRequired("search_orbit_tasks", []string{"project_id", "query"}, func(ctx context.Context, rt *core.Runtime, a searchArgs) ([]Task, error) {
		return SearchTasks(ctx, rt, a.ProjectID, a.Query)
	})
	core.CommandRequired("get_orbit_task", []string{"project_id", "task_id"}, func(ctx context.Context, rt *core.Runtime, a taskArgs) (TaskDetail, error) {
		return GetTask(ctx, rt, a.ProjectID, a.TaskID)
	})
	core.CommandRequired("list_loaded_orbit_task_contexts", []string{"session_id", "project_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) ([]LoadedTaskContext, error) {
		return ListLoadedTaskContexts(rt, a.SessionID, a.WorktreeID, a.ProjectID)
	})
	core.CommandRequired("get_orbit_task_context_contents", []string{"session_id", "project_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) ([]TaskContextContent, error) {
		return GetTaskContextContents(rt, a.SessionID, a.WorktreeID, a.ProjectID)
	})
	core.CommandRequired("update_project_orbit_settings", []string{"project_id", "settings"}, func(_ context.Context, rt *core.Runtime, a settingsArgs) (projects.Project, error) {
		project, err := UpdateProjectSettings(rt, a.ProjectID, a.Settings)
		if err != nil {
			return projects.Project{}, err
		}
		rt.EmitCacheInvalidation("projects")
		return project, nil
	})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type projectArgs struct {
	ProjectID string `json:"projectId"`
}

type projectsArgs struct {
	ProjectID   string  `json:"projectId"`
	WorkspaceID *string `json:"workspaceId"`
}

type listArgs struct {
	ProjectID string  `json:"projectId"`
	Cursor    *string `json:"cursor"`
}

type searchArgs struct {
	ProjectID string `json:"projectId"`
	Query     string `json:"query"`
}

type taskArgs struct {
	ProjectID string `json:"projectId"`
	TaskID    string `json:"taskId"`
}

type sessionArgs struct {
	SessionID  string  `json:"sessionId"`
	WorktreeID *string `json:"worktreeId"`
	ProjectID  string  `json:"projectId"`
}

type settingsArgs struct {
	ProjectID string                        `json:"projectId"`
	Settings  projects.OrbitProjectSettings `json:"settings"`
}
