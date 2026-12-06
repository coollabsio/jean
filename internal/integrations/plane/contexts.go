package plane

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// =============================================================================
// Context files
// =============================================================================

const contextTitlePrefix = "# Plane Work Item "

func contextFile(contextsDir, projectName, identifier string) string {
	return filepath.Join(contextsDir, fmt.Sprintf("%s-plane-%s.md", projectName, strings.ToLower(identifier)))
}

// refKey is the references.json "plane" key: "{project_name}::{IDENTIFIER}".
func refKey(projectName, identifier string) string { return projectName + "::" + identifier }

// FormatWorkItemMarkdown renders a Plane work item context file.
func FormatWorkItemMarkdown(detail WorkItemDetail) string {
	item := detail.WorkItem
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s: %s\n\n", contextTitlePrefix, item.Identifier, strings.ReplaceAll(item.Title, "\n", " "))
	fmt.Fprintf(&b, "- **Status**: %s\n", item.State.Name)
	fmt.Fprintf(&b, "- **Priority**: %s\n", item.PriorityLabel)
	if len(item.Labels) > 0 {
		names := make([]string, len(item.Labels))
		for i, l := range item.Labels {
			names[i] = l.Name
		}
		fmt.Fprintf(&b, "- **Labels**: %s\n", strings.Join(names, ", "))
	}
	if item.Assignee != nil {
		fmt.Fprintf(&b, "- **Assignee**: %s\n", item.Assignee.DisplayName)
	}
	if item.URL != "" {
		fmt.Fprintf(&b, "- **URL**: %s\n", item.URL)
	}
	b.WriteString("\n---\n\n## Description\n\n")
	if item.Description != nil && *item.Description != "" {
		b.WriteString(*item.Description)
	} else {
		b.WriteString("*No description provided.*")
	}
	b.WriteString("\n\n")
	if len(detail.Comments) > 0 {
		b.WriteString("## Comments\n\n")
		for _, c := range detail.Comments {
			author := "Unknown"
			if c.User != nil {
				author = c.User.DisplayName
			}
			fmt.Fprintf(&b, "### %s (%s)\n\n", author, c.CreatedAt)
			b.WriteString(c.Body)
			b.WriteString("\n\n---\n\n")
		}
	}
	b.WriteString("---\n\n*Investigate this work item and propose a solution.*\n")
	return b.String()
}

// lines splits like Rust's str::lines: on \n, dropping a trailing \r.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range out {
		out[i] = strings.TrimSuffix(l, "\r")
	}
	return out
}

func loadedContextFromMarkdown(content, identifier, projectName string) LoadedWorkItemContext {
	ls := lines(content)
	title := "Work item " + identifier
	if len(ls) > 0 {
		if rest, ok := strings.CutPrefix(ls[0], contextTitlePrefix); ok {
			if _, t, ok := strings.Cut(rest, ": "); ok {
				title = t
			}
		}
	}
	count := 0
	if parts := strings.Split(content, "## Comments"); len(parts) > 1 {
		for _, l := range lines(parts[1]) {
			if strings.HasPrefix(l, "### ") {
				count++
			}
		}
	}
	var u *string
	for _, l := range ls {
		if rest, ok := strings.CutPrefix(l, "- **URL**: "); ok {
			u = &rest
			break
		}
	}
	return LoadedWorkItemContext{Identifier: identifier, Title: title, CommentCount: count, ProjectName: projectName, URL: u}
}

// WriteWorkItemContext mirrors write_plane_work_item_context: it writes the
// context file and references it from a session or worktree. It returns the
// file path.
func WriteWorkItemContext(rt *core.Runtime, projectName string, detail WorkItemDetail, sessionID string) (string, error) {
	identifier, ok := ParseIdentifier(detail.Identifier)
	if !ok {
		return "", errors.New("Invalid Plane work item identifier")
	}
	dir := github.ContextsDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create git-context directory: %v", err)
	}
	path := contextFile(dir, projectName, identifier)
	if err := os.WriteFile(path, []byte(FormatWorkItemMarkdown(detail)), 0o644); err != nil {
		return "", fmt.Errorf("Failed to write Plane context file: %v", err)
	}
	if err := github.AddReference(rt, github.RefPlane, refKey(projectName, identifier), sessionID); err != nil {
		return "", err
	}
	return path, nil
}

// refs lists the Plane reference keys of a session plus its worktree, sorted.
// Unreadable references yield none.
func refs(rt *core.Runtime, sessionID string, worktreeID *string) []string {
	all, err := github.LoadContextReferences(rt)
	if err != nil {
		return nil
	}
	var keys []string
	for key, entry := range all.Map(github.RefPlane) {
		if slices.ContainsFunc(entry.Sessions, func(s string) bool {
			return s == sessionID || worktreeID != nil && s == *worktreeID
		}) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// ContextPaths mirrors get_plane_context_paths: the existing context files of
// the Plane work items loaded into a session or its worktree.
func ContextPaths(rt *core.Runtime, sessionID, worktreeID string) []string {
	dir := github.ContextsDir(rt)
	paths := []string{}
	for _, key := range refs(rt, sessionID, &worktreeID) {
		projectName, identifier, ok := strings.Cut(key, "::")
		if !ok {
			continue
		}
		path := contextFile(dir, projectName, identifier)
		if _, err := os.Stat(path); err == nil {
			paths = append(paths, path)
		}
	}
	return paths
}

type loadedFile struct{ identifier, content string }

// loadedFiles reads the context file of each work item of one Jean project
// loaded into the session or its worktree.
func loadedFiles(rt *core.Runtime, sessionID string, worktreeID *string, projectName string) []loadedFile {
	dir := github.ContextsDir(rt)
	var files []loadedFile
	for _, key := range refs(rt, sessionID, worktreeID) {
		identifier, ok := strings.CutPrefix(key, projectName+"::")
		if !ok {
			continue
		}
		content, err := os.ReadFile(contextFile(dir, projectName, identifier))
		if err != nil {
			continue
		}
		files = append(files, loadedFile{identifier, string(content)})
	}
	return files
}

// =============================================================================
// API
// =============================================================================

// ListProjects mirrors list_plane_projects: the Plane projects of the
// configured workspace (for the project filter setting).
func ListProjects(ctx context.Context, rt *core.Runtime, projectID string) ([]Project, error) {
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return nil, err
	}
	return c.listProjects(ctx)
}

// ListWorkItems mirrors list_plane_work_items: active work items for a Jean project.
func ListWorkItems(ctx context.Context, rt *core.Runtime, projectID string) ([]WorkItem, error) {
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return nil, err
	}
	return c.listWorkItems(ctx)
}

// SearchWorkItems mirrors search_plane_work_items (title or identifier).
func SearchWorkItems(ctx context.Context, rt *core.Runtime, projectID, query string) ([]WorkItem, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []WorkItem{}, nil
	}
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return nil, err
	}
	return c.search(ctx, query)
}

// GetWorkItem mirrors get_plane_work_item: a work item with comments by its
// identifier ("PROJ-123").
func GetWorkItem(ctx context.Context, rt *core.Runtime, projectID, identifier string) (WorkItemDetail, error) {
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return WorkItemDetail{}, err
	}
	return c.getWorkItem(ctx, identifier)
}

// LoadWorkItemContext mirrors load_plane_work_item_context.
func LoadWorkItemContext(ctx context.Context, rt *core.Runtime, sessionID, projectID, identifier string) (LoadedWorkItemContext, error) {
	c, project, err := clientFor(rt, projectID)
	if err != nil {
		return LoadedWorkItemContext{}, err
	}
	detail, err := c.getWorkItem(ctx, identifier)
	if err != nil {
		return LoadedWorkItemContext{}, err
	}
	if _, err := WriteWorkItemContext(rt, project.Name, detail, sessionID); err != nil {
		return LoadedWorkItemContext{}, err
	}
	u := detail.URL
	return LoadedWorkItemContext{
		Identifier:   detail.Identifier,
		Title:        detail.Title,
		CommentCount: len(detail.Comments),
		ProjectName:  project.Name,
		URL:          &u,
	}, nil
}

// ListLoadedWorkItemContexts mirrors list_loaded_plane_work_item_contexts.
func ListLoadedWorkItemContexts(rt *core.Runtime, sessionID string, worktreeID *string, projectID string) ([]LoadedWorkItemContext, error) {
	project, err := loadProject(rt, projectID)
	if err != nil {
		return nil, err
	}
	out := []LoadedWorkItemContext{}
	for _, f := range loadedFiles(rt, sessionID, worktreeID, project.Name) {
		out = append(out, loadedContextFromMarkdown(f.content, f.identifier, project.Name))
	}
	return out, nil
}

// GetWorkItemContextContents mirrors get_plane_work_item_context_contents.
func GetWorkItemContextContents(rt *core.Runtime, sessionID string, worktreeID *string, projectID string) ([]WorkItemContextContent, error) {
	project, err := loadProject(rt, projectID)
	if err != nil {
		return nil, err
	}
	out := []WorkItemContextContent{}
	for _, f := range loadedFiles(rt, sessionID, worktreeID, project.Name) {
		title := loadedContextFromMarkdown(f.content, f.identifier, project.Name).Title
		out = append(out, WorkItemContextContent{Identifier: f.identifier, Title: title, Content: f.content})
	}
	return out, nil
}

// RemoveWorkItemContext mirrors remove_plane_work_item_context. When no session
// references the work item any more, the entry and its file are deleted.
func RemoveWorkItemContext(rt *core.Runtime, sessionID, projectID, input string) error {
	identifier, ok := ParseIdentifier(input)
	if !ok {
		return fmt.Errorf("Invalid Plane work item identifier: %s", input)
	}
	project, err := loadProject(rt, projectID)
	if err != nil {
		return err
	}
	key := refKey(project.Name, identifier)
	return github.UpdateContextReferences(rt, func(all *github.ContextReferences) error {
		m := all.Map(github.RefPlane)
		entry, ok := m[key]
		if !ok {
			return nil
		}
		entry.Sessions = slices.DeleteFunc(entry.Sessions, func(s string) bool { return s == sessionID })
		if len(entry.Sessions) > 0 {
			m[key] = entry
			return nil
		}
		delete(m, key)
		_ = os.Remove(contextFile(github.ContextsDir(rt), project.Name, identifier))
		return nil
	})
}

// normalizeSettings trims values, drops empty ones and validates what is set.
// It returns nil when nothing is set.
func normalizeSettings(s projects.PlaneProjectSettings) (*projects.PlaneProjectSettings, error) {
	clean := func(v *string) *string {
		if v == nil {
			return nil
		}
		t := strings.TrimSpace(*v)
		if t == "" {
			return nil
		}
		return &t
	}
	out := projects.PlaneProjectSettings{
		APIKey:        clean(s.APIKey),
		WorkspaceSlug: clean(s.WorkspaceSlug),
		BaseURL:       clean(s.BaseURL),
		ProjectID:     clean(s.ProjectID),
	}
	if out.WorkspaceSlug != nil && !isValidWorkspaceSlug(*out.WorkspaceSlug) {
		return nil, errors.New("Plane workspace slug may contain only letters, digits, '-' and '_'")
	}
	if out.BaseURL != nil {
		if _, err := ParseBaseURL(*out.BaseURL); err != nil {
			return nil, err
		}
	}
	if out.ProjectID != nil {
		if _, err := requireID(*out.ProjectID, "project"); err != nil {
			return nil, err
		}
	}
	if out == (projects.PlaneProjectSettings{}) {
		return nil, nil
	}
	return &out, nil
}

// UpdateProjectSettings mirrors update_project_plane_settings: it replaces the
// per-project Plane settings (empty values fall back to global settings).
func UpdateProjectSettings(rt *core.Runtime, projectID string, settings projects.PlaneProjectSettings) (projects.Project, error) {
	normalized, err := normalizeSettings(settings)
	if err != nil {
		return projects.Project{}, err
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return projects.Project{}, err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return projects.Project{}, fmt.Errorf("Project not found: %s", projectID)
	}
	project.Plane = normalized
	updated := *project
	if err := projects.SaveProjectsData(rt, data); err != nil {
		return projects.Project{}, err
	}
	return updated, nil
}
