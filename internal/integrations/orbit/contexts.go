package orbit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// =============================================================================
// Context files
// =============================================================================

// One context file per (instance, workspace, task): the same task ID in two
// workspaces or instances gives two files. The file and the references.json
// "orbit" key carry a hash of the three, not the task ID, so the key stays
// short and has no separators. The metadata lines of the file rebuild
// LoadedTaskContext. The token is never written.

const contextTitlePrefix = "# Orbit Task "

// taskHash is the first 16 hex digits of sha256(instance|workspace|task).
func taskHash(instanceURL, workspaceID, taskID string) string {
	sum := sha256.Sum256([]byte(instanceURL + "|" + strings.ToLower(workspaceID) + "|" + strings.ToLower(taskID)))
	return hex.EncodeToString(sum[:])[:16]
}

// contextFile replaces path separators in the project name (a display name
// such as "Team/API"), so the file stays directly in contextsDir.
func contextFile(contextsDir, projectName, hash string) string {
	safe := strings.NewReplacer("/", "_", `\`, "_").Replace(projectName)
	return filepath.Join(contextsDir, fmt.Sprintf("%s-orbit-%s.md", safe, hash))
}

// IsContextFile reports whether path names an Orbit context file: its base
// name ends in "-orbit-{16 hex digits}.md". A project name that contains
// "-orbit-" alone does not match.
func IsContextFile(path string) bool {
	name, ok := strings.CutSuffix(filepath.Base(path), ".md")
	if !ok || len(name) < 16 {
		return false
	}
	prefix, hash := name[:len(name)-16], name[len(name)-16:]
	return strings.HasSuffix(prefix, "-orbit-") && strings.Trim(hash, "0123456789abcdef") == ""
}

// refKey is the references.json "orbit" key: "{project_name}::{hash}".
func refKey(projectName, hash string) string { return projectName + "::" + hash }

// oneLine keeps a metadata value on its line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)), " ")
}

// Metadata line labels.
const (
	metaStatus      = "Status"
	metaPriority    = "Priority"
	metaLabels      = "Labels"
	metaAssignee    = "Assignee"
	metaURL         = "URL"
	metaTaskID      = "Task ID"
	metaWorkspaceID = "Workspace ID"
	metaInstanceURL = "Instance URL"
	metaComments    = "Comments"
)

// FormatTaskMarkdown renders an Orbit task context file. detail must already
// be validated (see WriteTaskContext).
func FormatTaskMarkdown(detail TaskDetail) string {
	t := detail.Task
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s: %s\n\n", contextTitlePrefix, oneLine(t.Identifier), oneLine(t.Title))
	meta := func(label, value string) { fmt.Fprintf(&b, "- **%s**: %s\n", label, oneLine(value)) }
	meta(metaStatus, t.State.Name)
	meta(metaPriority, t.PriorityLabel)
	if len(t.Labels) > 0 {
		names := make([]string, len(t.Labels))
		for i, l := range t.Labels {
			names[i] = l.Name
		}
		meta(metaLabels, strings.Join(names, ", "))
	}
	if t.Assignee != nil {
		meta(metaAssignee, t.Assignee.DisplayName)
	}
	if t.URL != "" {
		meta(metaURL, t.URL)
	}
	meta(metaTaskID, t.ID)
	meta(metaWorkspaceID, t.WorkspaceID)
	meta(metaInstanceURL, t.InstanceURL)
	meta(metaComments, strconv.Itoa(len(detail.Comments)))
	b.WriteString("\n---\n\n## Description\n\n")
	if t.Description != nil && strings.TrimSpace(*t.Description) != "" {
		b.WriteString(*t.Description)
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
			fmt.Fprintf(&b, "### %s (%s)\n\n", oneLine(author), oneLine(c.CreatedAt))
			b.WriteString(c.Body)
			b.WriteString("\n\n---\n\n")
		}
	}
	b.WriteString("---\n\n*Investigate this task and propose a solution.*\n")
	return b.String()
}

// parsedContext is what the header of a context file says. Only the lines
// before the first "---" are read, so a description cannot fake metadata.
type parsedContext struct {
	identifier, title string
	meta              map[string]string
}

func parseContext(content string) parsedContext {
	p := parsedContext{meta: map[string]string{}}
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if i == 0 {
			if rest, ok := strings.CutPrefix(line, contextTitlePrefix); ok {
				p.identifier, p.title, _ = strings.Cut(rest, ": ")
			}
			continue
		}
		if line == "---" {
			break
		}
		if rest, ok := strings.CutPrefix(line, "- **"); ok {
			if label, value, ok := strings.Cut(rest, "**: "); ok {
				p.meta[label] = value
			}
		}
	}
	return p
}

func (p parsedContext) loaded(projectName string) LoadedTaskContext {
	count, _ := strconv.Atoi(p.meta[metaComments])
	title := p.title
	if title == "" {
		title = "Task " + p.identifier
	}
	out := LoadedTaskContext{
		TaskID:       p.meta[metaTaskID],
		Identifier:   p.identifier,
		Title:        title,
		CommentCount: count,
		ProjectName:  projectName,
		WorkspaceID:  p.meta[metaWorkspaceID],
		InstanceURL:  p.meta[metaInstanceURL],
	}
	if u := p.meta[metaURL]; u != "" {
		out.URL = &u
	}
	return out
}

// WriteTaskContext writes the context file of a task and references it from a
// session or worktree. detail may come from a client (create_worktree), so
// its instance URL, workspace ID, task ID and identifier are validated and
// normalized first. It returns the file path.
func WriteTaskContext(rt *core.Runtime, projectName string, detail TaskDetail, sessionID string) (string, error) {
	link, ok := TaskLink(detail)
	if !ok {
		return "", errors.New("Invalid Orbit task: missing instance URL, workspace ID or task ID")
	}
	identifier, ok := ParseIdentifier(detail.Identifier)
	if !ok {
		return "", errors.New("Invalid Orbit task identifier")
	}
	detail.InstanceURL, detail.WorkspaceID, detail.ID, detail.Identifier = link.InstanceURL, link.WorkspaceID, link.TaskID, identifier
	dir := github.ContextsDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create git-context directory: %v", err)
	}
	hash := taskHash(link.InstanceURL, link.WorkspaceID, link.TaskID)
	path := contextFile(dir, projectName, hash)
	if err := os.WriteFile(path, []byte(FormatTaskMarkdown(detail)), 0o644); err != nil {
		return "", fmt.Errorf("Failed to write Orbit context file: %v", err)
	}
	if err := github.AddReference(rt, github.RefOrbit, refKey(projectName, hash), sessionID); err != nil {
		return "", err
	}
	return path, nil
}

// refs lists the Orbit reference keys of a session plus its worktree, sorted.
// Unreadable references yield none.
func refs(rt *core.Runtime, sessionID string, worktreeID *string) []string {
	all, err := github.LoadContextReferences(rt)
	if err != nil {
		return nil
	}
	var keys []string
	for key, entry := range all.Map(github.RefOrbit) {
		if slices.ContainsFunc(entry.Sessions, func(s string) bool {
			return s == sessionID || worktreeID != nil && s == *worktreeID
		}) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// ContextPaths returns the existing context files of the Orbit tasks loaded
// into a session or its worktree. It restores a missing context of the
// worktree's linked task first.
func ContextPaths(rt *core.Runtime, sessionID, worktreeID string) []string {
	restoreWorktreeContext(context.Background(), rt, worktreeID)
	return paths(rt, sessionID, &worktreeID)
}

// paths resolves each reference key to its existing context file. The key
// carries the project name at write time, so a later project rename keeps
// the context visible to both the agent and the context viewer.
func paths(rt *core.Runtime, sessionID string, worktreeID *string) []string {
	dir := github.ContextsDir(rt)
	out := []string{}
	for _, key := range refs(rt, sessionID, worktreeID) {
		// The hash has no "::"; a project name can.
		i := strings.LastIndex(key, "::")
		if i < 0 {
			continue
		}
		path := contextFile(dir, key[:i], key[i+2:])
		if _, err := os.Stat(path); err == nil {
			out = append(out, path)
		}
	}
	return out
}

// loadedFiles reads the context file of each task loaded into the session or
// its worktree. It restores a missing context of the worktree's linked task
// first.
func loadedFiles(rt *core.Runtime, sessionID string, worktreeID *string) []string {
	if worktreeID != nil {
		restoreWorktreeContext(context.Background(), rt, *worktreeID)
	}
	var files []string
	for _, path := range paths(rt, sessionID, worktreeID) {
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		files = append(files, string(content))
	}
	return files
}

// =============================================================================
// API
// =============================================================================

// ListWorkspaces returns the workspaces of the token (an API token has one).
func ListWorkspaces(ctx context.Context, rt *core.Runtime, projectID string) ([]Workspace, error) {
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return nil, err
	}
	return c.listWorkspaces(ctx)
}

// ListProjects returns the Orbit projects the token can use in workspaceID
// (empty: the configured workspace, else the token's workspace).
func ListProjects(ctx context.Context, rt *core.Runtime, projectID, workspaceID string) ([]Project, error) {
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return nil, err
	}
	return c.listProjects(ctx, strings.ToLower(strings.TrimSpace(workspaceID)))
}

// ListTasks returns one page of open tasks, newest updated first.
func ListTasks(ctx context.Context, rt *core.Runtime, projectID, cursor string) (TaskPage, error) {
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return TaskPage{}, err
	}
	return c.listTasks(ctx, strings.TrimSpace(cursor))
}

// SearchTasks searches the first page of tasks (open and closed) of each
// selected project.
func SearchTasks(ctx context.Context, rt *core.Runtime, projectID, query string) ([]Task, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []Task{}, nil
	}
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return nil, err
	}
	return c.search(ctx, query)
}

// GetTask returns a task (by UUID or identifier) with its comments.
func GetTask(ctx context.Context, rt *core.Runtime, projectID, taskID string) (TaskDetail, error) {
	c, _, err := clientFor(rt, projectID)
	if err != nil {
		return TaskDetail{}, err
	}
	return c.getTask(ctx, taskID)
}

// ListLoadedTaskContexts lists the Orbit task contexts loaded into a session
// or its worktree.
func ListLoadedTaskContexts(rt *core.Runtime, sessionID string, worktreeID *string, projectID string) ([]LoadedTaskContext, error) {
	project, err := loadProject(rt, projectID)
	if err != nil {
		return nil, err
	}
	out := []LoadedTaskContext{}
	for _, content := range loadedFiles(rt, sessionID, worktreeID) {
		out = append(out, parseContext(content).loaded(project.Name))
	}
	return out, nil
}

// GetTaskContextContents returns the contents of each loaded task context.
func GetTaskContextContents(rt *core.Runtime, sessionID string, worktreeID *string, projectID string) ([]TaskContextContent, error) {
	project, err := loadProject(rt, projectID)
	if err != nil {
		return nil, err
	}
	out := []TaskContextContent{}
	for _, content := range loadedFiles(rt, sessionID, worktreeID) {
		l := parseContext(content).loaded(project.Name)
		out = append(out, TaskContextContent{
			TaskID:      l.TaskID,
			Identifier:  l.Identifier,
			Title:       l.Title,
			Content:     content,
			WorkspaceID: l.WorkspaceID,
			InstanceURL: l.InstanceURL,
		})
	}
	return out, nil
}

// normalizeSettings trims values, drops empty ones and validates what is set.
// It returns nil when nothing is set.
func normalizeSettings(s projects.OrbitProjectSettings) (*projects.OrbitProjectSettings, error) {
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
	out := projects.OrbitProjectSettings{
		APIToken:    clean(s.APIToken),
		BaseURL:     clean(s.BaseURL),
		WorkspaceID: clean(s.WorkspaceID),
	}
	if out.BaseURL != nil {
		normalized, err := NormalizeInstanceURL(*out.BaseURL)
		if err != nil {
			return nil, err
		}
		out.BaseURL = &normalized
	}
	if out.WorkspaceID != nil {
		if !isUUID(*out.WorkspaceID) {
			return nil, errors.New("Invalid Orbit workspace ID")
		}
		*out.WorkspaceID = strings.ToLower(*out.WorkspaceID)
	}
	ids, err := normalizeProjectIDs(s.ProjectIDs)
	if err != nil {
		return nil, err
	}
	out.ProjectIDs = ids
	if out.APIToken == nil && out.BaseURL == nil && out.WorkspaceID == nil && len(out.ProjectIDs) == 0 {
		return nil, nil
	}
	return &out, nil
}

// UpdateProjectSettings replaces the per-project Orbit settings (empty values
// fall back to global settings).
func UpdateProjectSettings(rt *core.Runtime, projectID string, settings projects.OrbitProjectSettings) (projects.Project, error) {
	normalized, err := normalizeSettings(settings)
	if err != nil {
		return projects.Project{}, err
	}
	var updated projects.Project
	err = projects.UpdateProjectsData(rt, func(data *projects.ProjectsData) error {
		project := data.FindProject(projectID)
		if project == nil {
			return fmt.Errorf("Project not found: %s", projectID)
		}
		project.Orbit = normalized
		updated = *project
		return nil
	})
	if err != nil {
		return projects.Project{}, err
	}
	return updated, nil
}
