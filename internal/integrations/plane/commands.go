package plane

import (
	"context"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Dispatch arms of the "Plane Work Items" group in jean-core/src/http_server/dispatch.rs.

func init() {
	core.CommandRequired("list_plane_projects", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a projectArgs) ([]Project, error) {
		return ListProjects(ctx, rt, a.ProjectID)
	})
	core.CommandRequired("list_plane_work_items", []string{"project_id"}, func(ctx context.Context, rt *core.Runtime, a projectArgs) ([]WorkItem, error) {
		return ListWorkItems(ctx, rt, a.ProjectID)
	})
	core.CommandRequired("search_plane_work_items", []string{"project_id", "query"}, func(ctx context.Context, rt *core.Runtime, a searchArgs) ([]WorkItem, error) {
		return SearchWorkItems(ctx, rt, a.ProjectID, a.Query)
	})
	core.CommandRequired("get_plane_work_item", []string{"project_id", "identifier"}, func(ctx context.Context, rt *core.Runtime, a itemArgs) (WorkItemDetail, error) {
		return GetWorkItem(ctx, rt, a.ProjectID, a.Identifier)
	})
	core.CommandRequired("load_plane_work_item_context", []string{"session_id", "project_id", "identifier"}, func(ctx context.Context, rt *core.Runtime, a sessionItemArgs) (LoadedWorkItemContext, error) {
		return LoadWorkItemContext(ctx, rt, a.SessionID, a.ProjectID, a.Identifier)
	})
	core.CommandRequired("list_loaded_plane_work_item_contexts", []string{"session_id", "project_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) ([]LoadedWorkItemContext, error) {
		return ListLoadedWorkItemContexts(rt, a.SessionID, a.WorktreeID, a.ProjectID)
	})
	core.CommandRequired("get_plane_work_item_context_contents", []string{"session_id", "project_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) ([]WorkItemContextContent, error) {
		return GetWorkItemContextContents(rt, a.SessionID, a.WorktreeID, a.ProjectID)
	})
	core.CommandRequired("remove_plane_work_item_context", []string{"session_id", "project_id", "identifier"}, func(_ context.Context, rt *core.Runtime, a sessionItemArgs) (any, error) {
		return nil, RemoveWorkItemContext(rt, a.SessionID, a.ProjectID, a.Identifier)
	})
	core.CommandRequired("update_project_plane_settings", []string{"project_id", "settings"}, func(_ context.Context, rt *core.Runtime, a settingsArgs) (projects.Project, error) {
		project, err := UpdateProjectSettings(rt, a.ProjectID, a.Settings)
		if err != nil {
			return projects.Project{}, err
		}
		rt.EmitCacheInvalidation("projects")
		return project, nil
	})
}

type projectArgs struct {
	ProjectID string `json:"projectId"`
}

type searchArgs struct {
	ProjectID string `json:"projectId"`
	Query     string `json:"query"`
}

type itemArgs struct {
	ProjectID  string `json:"projectId"`
	Identifier string `json:"identifier"`
}

type sessionItemArgs struct {
	SessionID  string `json:"sessionId"`
	ProjectID  string `json:"projectId"`
	Identifier string `json:"identifier"`
}

type sessionArgs struct {
	SessionID  string  `json:"sessionId"`
	WorktreeID *string `json:"worktreeId"`
	ProjectID  string  `json:"projectId"`
}

type settingsArgs struct {
	ProjectID string                        `json:"projectId"`
	Settings  projects.PlaneProjectSettings `json:"settings"`
}
