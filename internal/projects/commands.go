package projects

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Project commands.

func init() {
	core.CommandRequired("list_projects", nil, listProjects)
	core.CommandRequired("browse_directory", nil, browseDirectory)
	core.CommandRequired("add_project", []string{"path"}, addProject)
	core.CommandRequired("list_worktrees", []string{"project_id"}, listWorktrees)
	core.CommandRequired("get_worktree", []string{"worktree_id"}, getWorktree)
	core.CommandRequired("get_worktree_diff", []string{"worktree_id"}, getWorktreeDiff)
	core.CommandRequired("get_project_branches", []string{"project_id"}, getProjectBranches)
	core.CommandRequired("list_worktree_branches", []string{"project_id"}, listWorktreeBranches)
	core.CommandRequired("update_project_settings", []string{"project_id"}, updateProjectSettings)
	core.CommandRequired("set_project_github_view", []string{"project_id"}, setProjectGitHubView)
	core.CommandRequired("reorder_projects", []string{"project_ids"}, reorderProjects)
	core.CommandRequired("reorder_worktrees", []string{"project_id", "worktree_ids"}, reorderWorktrees)
	core.CommandRequired("rename_worktree", []string{"worktree_id", "new_name"}, renameWorktree)
	core.CommandRequired("update_worktree_label", []string{"worktree_id"}, updateWorktreeLabel)
	core.CommandRequired("update_worktree_labels", []string{"worktree_id", "labels"}, updateWorktreeLabels)
	core.CommandRequired("has_uncommitted_changes", []string{"worktree_id"}, hasUncommittedChangesCmd)
	core.CommandRequired("get_repo_branches", []string{"repo_path"}, getRepoBranches)
	core.CommandRequired("git_pull", []string{"worktree_path", "base_branch"}, gitPullCmd)
	core.CommandRequired("commit_changes", []string{"worktree_id", "message"}, commitChangesCmd)
	core.CommandRequired("save_worktree_pr", []string{"worktree_id", "pr_number", "pr_url"}, saveWorktreePR)
	core.CommandRequired("clear_worktree_pr", []string{"worktree_id"}, clearWorktreePR)
	core.CommandRequired("revert_last_local_commit", []string{"worktree_path"}, revertLastLocalCommit)
	core.CommandRequired("update_worktree_cached_status", []string{"worktree_id"}, updateWorktreeCachedStatus)
	core.CommandRequired("list_worktree_files", []string{"worktree_path"}, listWorktreeFiles)
}

// nullable tells an absent argument (no change) from an explicit null (clear).
type nullable[T any] struct {
	Set   bool
	Value *T
}

func (n *nullable[T]) UnmarshalJSON(data []byte) error {
	n.Set = true
	if string(data) == "null" {
		n.Value = nil
		return nil
	}
	n.Value = new(T)
	return json.Unmarshal(data, n.Value)
}

func errWorktreeNotFound(id string) error { return fmt.Errorf("Worktree not found: %s", id) }
func errProjectNotFound(id string) error  { return fmt.Errorf("Project not found: %s", id) }

// =============================================================================
// Projects
// =============================================================================

func listProjects(_ context.Context, rt *core.Runtime, _ struct{}) ([]ProjectListItem, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	items := make([]ProjectListItem, 0, len(data.Projects))
	for _, project := range data.Projects {
		attachDefaultAvatar(&project)
		item := ProjectListItem{Project: project}
		for _, w := range data.WorktreesForProject(project.ID) {
			if w.ArchivedAt != nil {
				continue
			}
			item.WorktreeCount++
			item.HasBaseSession = item.HasBaseSession || w.SessionType == SessionBase
		}
		items = append(items, item)
	}
	return items, nil
}

type addProjectArgs struct {
	Path     string  `json:"path"`
	ParentID *string `json:"parentId"`
}

func addProject(_ context.Context, rt *core.Runtime, a addProjectArgs) (*Project, error) {
	// A save dialog can return a new path that does not exist yet.
	if err := ensureProjectDirectory(a.Path); err != nil {
		return nil, err
	}
	isRepo, err := validateGitRepo(a.Path)
	if err != nil {
		return nil, err
	}
	if !isRepo {
		return nil, fmt.Errorf("The selected folder is not a git repository.\n\n"+
			"To add this project, first initialize it as a git repository by running:\n"+
			"cd \"%s\" && git init", a.Path)
	}
	name, err := repoName(a.Path)
	if err != nil {
		return nil, err
	}
	// Fall back to "main" if HEAD doesn't exist yet (no commits).
	defaultBranch, err := currentBranch(a.Path)
	if err != nil {
		defaultBranch = "main"
	}

	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for _, p := range data.Projects {
		if p.Path == a.Path {
			return nil, fmt.Errorf("Project already exists: %s", a.Path)
		}
	}
	project := Project{
		ID:            core.NewUUID(),
		Name:          name,
		Path:          a.Path,
		DefaultBranch: defaultBranch,
		AddedAt:       core.NowSecs(),
		Order:         data.NextOrder(deref(a.ParentID)),
		ParentID:      a.ParentID,
	}
	data.AddProject(project)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	attachDefaultAvatar(&project)
	rt.EmitCacheInvalidation("projects")
	return &project, nil
}

type projectIDArgs struct {
	ProjectID string `json:"projectId"`
}

func listWorktrees(_ context.Context, rt *core.Runtime, a projectIDArgs) ([]Worktree, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktrees := []Worktree{}
	for _, w := range data.WorktreesForProject(a.ProjectID) {
		if w.ArchivedAt == nil {
			worktrees = append(worktrees, *w)
		}
	}
	return worktrees, nil
}

type worktreeIDArgs struct {
	WorktreeID string `json:"worktreeId"`
}

func getWorktree(_ context.Context, rt *core.Runtime, a worktreeIDArgs) (*Worktree, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	w := data.FindWorktree(a.WorktreeID)
	if w == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	return w, nil
}

func getProjectBranches(_ context.Context, rt *core.Runtime, a projectIDArgs) ([]string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	// Fetch every configured remote so non-origin branches are not stale.
	_ = fetchAllRemotes(project.Path)

	remote, err := remoteBranchNames(project.Path)
	if err != nil {
		return nil, err
	}
	if len(remote) > 0 {
		sort.Strings(remote)
		return slices.Compact(remote), nil
	}
	local, err := localBranches(project.Path)
	if err != nil {
		return nil, err
	}
	sort.Strings(local)
	return local, nil
}

func listWorktreeBranches(_ context.Context, rt *core.Runtime, a projectIDArgs) ([]RemoteBranch, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	_ = fetchAllRemotes(project.Path)
	branches, err := listRemoteBranches(project.Path)
	if err != nil {
		return nil, err
	}
	if len(branches) > 0 {
		return branches, nil
	}
	local, err := localBranches(project.Path)
	if err != nil {
		return nil, err
	}
	branches = make([]RemoteBranch, 0, len(local))
	for _, name := range local {
		branches = append(branches, RemoteBranch{Qualified: name, Remote: "", Name: name})
	}
	return branches, nil
}

type updateProjectSettingsArgs struct {
	ProjectID              string                           `json:"projectId"`
	Name                   *string                          `json:"name"`
	DefaultBranch          *string                          `json:"defaultBranch"`
	EnabledMCPServers      []string                         `json:"enabledMcpServers"`
	KnownMCPServers        []string                         `json:"knownMcpServers"`
	CustomSystemPrompt     *string                          `json:"customSystemPrompt"`
	DefaultProvider        *string                          `json:"defaultProvider"`
	DefaultBackend         *string                          `json:"defaultBackend"`
	WorktreesDir           *string                          `json:"worktreesDir"`
	LinearAPIKey           *string                          `json:"linearApiKey"`
	LinearTeamID           *string                          `json:"linearTeamId"`
	SentryAuthToken        *string                          `json:"sentryAuthToken"`
	SentryOrganizationSlug *string                          `json:"sentryOrganizationSlug"`
	SentryProjectSlug      *string                          `json:"sentryProjectSlug"`
	SentryProjects         []SentryProjectLink              `json:"sentryProjects"`
	LinkedProjectIDs       []string                         `json:"linkedProjectIds"`
	AutoFixSettings        nullable[ProjectAutoFixSettings] `json:"autoFixSettings"`
}

// trimmedOrNil trims s and maps "" to nil, the rule for most text settings.
func trimmedOrNil(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

// noneSentinel maps the frontend's "__none__" choice to nil.
func noneSentinel(s string) *string {
	if s == "__none__" {
		return nil
	}
	return &s
}

func updateProjectSettings(_ context.Context, rt *core.Runtime, a updateProjectSettingsArgs) (*Project, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}

	if a.Name != nil {
		name := strings.TrimSpace(*a.Name)
		if name == "" {
			return nil, errors.New("Project name cannot be empty")
		}
		project.Name = name
	}
	if a.DefaultBranch != nil && *a.DefaultBranch != project.DefaultBranch {
		if err := checkoutBranch(project.Path, *a.DefaultBranch); err != nil {
			return nil, err
		}
		project.DefaultBranch = *a.DefaultBranch
	}
	if a.EnabledMCPServers != nil {
		project.EnabledMCPServers = a.EnabledMCPServers
	}
	if a.KnownMCPServers != nil {
		project.KnownMCPServers = a.KnownMCPServers
	}
	if a.CustomSystemPrompt != nil {
		project.CustomSystemPrompt = trimmedOrNil(*a.CustomSystemPrompt)
	}
	if a.DefaultProvider != nil {
		project.DefaultProvider = noneSentinel(*a.DefaultProvider)
	}
	if a.DefaultBackend != nil {
		project.DefaultBackend = noneSentinel(*a.DefaultBackend)
	}
	if a.WorktreesDir != nil {
		project.WorktreesDir = trimmedOrNil(*a.WorktreesDir)
	}
	if a.LinearAPIKey != nil {
		project.LinearAPIKey = trimmedOrNil(*a.LinearAPIKey)
	}
	if a.LinearTeamID != nil {
		project.LinearTeamID = trimmedOrNil(*a.LinearTeamID)
	}
	if a.SentryAuthToken != nil {
		project.SentryAuthToken = trimmedOrNil(*a.SentryAuthToken)
		// The region host is derived from the org; drop it so it re-resolves.
		project.SentryBaseURL = nil
	}
	if a.SentryProjects != nil {
		project.SetSentryProjectLinks(a.SentryProjects)
	} else if a.SentryOrganizationSlug != nil || a.SentryProjectSlug != nil {
		if a.SentryOrganizationSlug != nil {
			project.SentryOrganizationSlug = trimmedOrNil(*a.SentryOrganizationSlug)
		}
		if a.SentryProjectSlug != nil {
			project.SentryProjectSlug = trimmedOrNil(*a.SentryProjectSlug)
		}
		project.SentryProjects = nil
		project.SetSentryProjectLinks(project.EffectiveSentryLinks())
	}
	if a.AutoFixSettings.Set {
		project.AutoFixSettings = a.AutoFixSettings.Value
	}

	if a.LinkedProjectIDs != nil {
		// Drop self-references and duplicates, then keep links bidirectional.
		seen := map[string]bool{}
		clean := []string{}
		for _, id := range a.LinkedProjectIDs {
			if id != a.ProjectID && !seen[id] {
				seen[id] = true
				clean = append(clean, id)
			}
		}
		old := project.LinkedProjectIDs
		project.LinkedProjectIDs = clean
		for _, id := range clean {
			if other := data.FindProject(id); other != nil && !slices.Contains(old, id) && !slices.Contains(other.LinkedProjectIDs, a.ProjectID) {
				other.LinkedProjectIDs = append(other.LinkedProjectIDs, a.ProjectID)
			}
		}
		for _, id := range old {
			if other := data.FindProject(id); other != nil && !slices.Contains(clean, id) {
				other.LinkedProjectIDs = slices.DeleteFunc(other.LinkedProjectIDs, func(v string) bool { return v == a.ProjectID })
			}
		}
	}

	updated := *project
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return &updated, nil
}

type setProjectGitHubViewArgs struct {
	ProjectID string  `json:"projectId"`
	AddedAt   *uint64 `json:"addedAt"` // Unix ms; absent or null removes the project
}

// setProjectGitHubView adds a project to the Issues & PRs view or removes it.
func setProjectGitHubView(_ context.Context, rt *core.Runtime, a setProjectGitHubViewArgs) (any, error) {
	err := UpdateProjectsData(rt, func(data *ProjectsData) error {
		project := data.FindProject(a.ProjectID)
		if project == nil {
			return errProjectNotFound(a.ProjectID)
		}
		project.GitHubViewAddedAt = a.AddedAt
		return nil
	})
	if err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

type reorderProjectsArgs struct {
	ProjectIDs []string `json:"projectIds"`
}

func reorderProjects(_ context.Context, rt *core.Runtime, a reorderProjectsArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for index, id := range a.ProjectIDs {
		if p := data.FindProject(id); p != nil {
			p.Order = uint32(index)
		}
	}
	sort.SliceStable(data.Projects, func(i, j int) bool { return data.Projects[i].Order < data.Projects[j].Order })
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

type reorderWorktreesArgs struct {
	ProjectID   string   `json:"projectId"`
	WorktreeIDs []string `json:"worktreeIds"`
}

// reorderWorktrees numbers worktrees from 1 in the given order. Base sessions
// stay at 0 and take no slot.
func reorderWorktrees(_ context.Context, rt *core.Runtime, a reorderWorktreesArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	next := uint32(1)
	for _, id := range a.WorktreeIDs {
		if w := data.FindWorktree(id); w != nil && w.SessionType != SessionBase {
			w.Order = next
			next++
		}
	}
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// =============================================================================
// Worktrees
// =============================================================================

type renameWorktreeArgs struct {
	WorktreeID string `json:"worktreeId"`
	NewName    string `json:"newName"`
}

// renameWorktree changes the display name only; the branch stays.
func renameWorktree(_ context.Context, rt *core.Runtime, a renameWorktreeArgs) (*Worktree, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	name := strings.TrimSpace(a.NewName)
	if name == "" {
		return nil, errors.New("Name cannot be empty")
	}
	for _, w := range data.Worktrees {
		if w.ProjectID == worktree.ProjectID && w.Name == name && w.ID != a.WorktreeID {
			return nil, fmt.Errorf("A worktree named '%s' already exists in this project", name)
		}
	}
	worktree.Name = name
	updated := *worktree
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects", "sub-sessions")
	return &updated, nil
}

type updateWorktreeLabelsArgs struct {
	WorktreeID string      `json:"worktreeId"`
	Labels     []LabelData `json:"labels"`
}

func updateWorktreeLabels(_ context.Context, rt *core.Runtime, a updateWorktreeLabelsArgs) (any, error) {
	return nil, setWorktreeLabels(rt, a.WorktreeID, a.Labels)
}

type updateWorktreeLabelArgs struct {
	WorktreeID string     `json:"worktreeId"`
	Label      *LabelData `json:"label"`
}

// updateWorktreeLabel is the single-label form kept for old clients.
func updateWorktreeLabel(_ context.Context, rt *core.Runtime, a updateWorktreeLabelArgs) (any, error) {
	var labels []LabelData
	if a.Label != nil {
		labels = []LabelData{*a.Label}
	}
	return nil, setWorktreeLabels(rt, a.WorktreeID, labels)
}

func setWorktreeLabels(rt *core.Runtime, worktreeID string, labels []LabelData) error {
	labels = DedupeLabelsByName(labels)
	data, err := LoadProjectsData(rt)
	if err != nil {
		return err
	}
	worktree := data.FindWorktree(worktreeID)
	if worktree == nil {
		return errWorktreeNotFound(worktreeID)
	}
	worktree.Labels = labels
	worktree.Label = nil
	return SaveProjectsData(rt, data)
}

func hasUncommittedChangesCmd(_ context.Context, rt *core.Runtime, a worktreeIDArgs) (bool, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return false, err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return false, errWorktreeNotFound(a.WorktreeID)
	}
	return hasUncommittedChanges(worktree.Path), nil
}

type commitChangesArgs struct {
	WorktreeID string `json:"worktreeId"`
	Message    string `json:"message"`
	StageAll   *bool  `json:"stageAll"`
}

func commitChangesCmd(_ context.Context, rt *core.Runtime, a commitChangesArgs) (string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return "", err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return "", errWorktreeNotFound(a.WorktreeID)
	}
	return commitChanges(worktree.Path, a.Message, deref(a.StageAll))
}

type saveWorktreePRArgs struct {
	WorktreeID string `json:"worktreeId"`
	PRNumber   uint32 `json:"prNumber"`
	PRURL      string `json:"prUrl"`
}

func saveWorktreePR(_ context.Context, rt *core.Runtime, a saveWorktreePRArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	worktree.PRNumber = &a.PRNumber
	worktree.PRURL = &a.PRURL
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// clearWorktreePR unlinks the worktree's PR and removes the fork remotes the
// PR brought in, unless another worktree still uses them.
func clearWorktreePR(_ context.Context, rt *core.Runtime, a worktreeIDArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	projectID, worktreePath, branch := worktree.ProjectID, worktree.Path, worktree.Branch
	prPushRemote := deref(worktree.PRPushRemote)

	worktree.PRNumber = nil
	worktree.PRURL = nil
	worktree.PRPushRemote = nil
	worktree.PRPushBranch = nil
	worktree.CachedPRStatus = nil
	worktree.CachedCheckStatus = nil
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}

	// The main checkout shares the git dir and remotes with every worktree.
	repoPath := worktreePath
	if project := data.FindProject(projectID); project != nil {
		repoPath = project.Path
	}
	cleanupUnusedPRRemotes(data, a.WorktreeID, repoPath, prPushRemote, branch)
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// remoteReferencedByOtherWorktrees reports whether a worktree other than
// excludeID pushes to or bases on remote.
func remoteReferencedByOtherWorktrees(data *ProjectsData, excludeID, remote string) bool {
	for _, w := range data.Worktrees {
		if w.ID != excludeID && (deref(w.PRPushRemote) == remote || deref(w.BaseRemote) == remote) {
			return true
		}
	}
	return false
}

// cleanupUnusedPRRemotes removes the remembered PR push remote and the
// branch's configured remote (what `gh pr checkout` adds for forks). It never
// removes origin, nor a remote another worktree still references.
func cleanupUnusedPRRemotes(data *ProjectsData, excludeID, repoPath, prPushRemote, branch string) {
	var candidates []string
	if isEphemeralPRRemote(prPushRemote) {
		candidates = append(candidates, prPushRemote)
	}
	if configured := configuredBranchRemote(repoPath, branch); isEphemeralPRRemote(configured) && !slices.Contains(candidates, configured) {
		candidates = append(candidates, configured)
	}
	for _, remote := range candidates {
		if !remoteReferencedByOtherWorktrees(data, excludeID, remote) {
			tryRemoveEphemeralRemote(repoPath, remote)
		}
	}
}

type updateWorktreeCachedStatusArgs struct {
	WorktreeID            string  `json:"worktreeId"`
	Branch                *string `json:"branch"`
	PRStatus              *string `json:"prStatus"`
	CheckStatus           *string `json:"checkStatus"`
	BehindCount           *uint32 `json:"behindCount"`
	AheadCount            *uint32 `json:"aheadCount"`
	UncommittedAdded      *uint32 `json:"uncommittedAdded"`
	UncommittedRemoved    *uint32 `json:"uncommittedRemoved"`
	BranchDiffAdded       *uint32 `json:"branchDiffAdded"`
	BranchDiffRemoved     *uint32 `json:"branchDiffRemoved"`
	BaseBranchAheadCount  *uint32 `json:"baseBranchAheadCount"`
	BaseBranchBehindCount *uint32 `json:"baseBranchBehindCount"`
	WorktreeAheadCount    *uint32 `json:"worktreeAheadCount"`
	UnpushedCount         *uint32 `json:"unpushedCount"`
	BaseBranch            *string `json:"baseBranch"`
}

// providedValueChanged reports whether an update carries a value that differs
// from the stored one. A missing update never counts as a change.
func providedValueChanged[T comparable](incoming, current *T) bool {
	return incoming != nil && (current == nil || *current != *incoming)
}

// setIfProvided overwrites the stored value only when the update carries one.
func setIfProvided[T any](stored **T, incoming *T) {
	if incoming != nil {
		*stored = incoming
	}
}

// updateWorktreeCachedStatus stores the status pollers report. It writes and
// invalidates only when a provided value changed, because pollers resend the
// same values constantly.
func updateWorktreeCachedStatus(_ context.Context, rt *core.Runtime, a updateWorktreeCachedStatusArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	w := data.FindWorktree(a.WorktreeID)
	if w == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	changed := (a.Branch != nil && *a.Branch != w.Branch) ||
		providedValueChanged(a.PRStatus, w.CachedPRStatus) ||
		providedValueChanged(a.CheckStatus, w.CachedCheckStatus) ||
		providedValueChanged(a.BehindCount, w.CachedBehindCount) ||
		providedValueChanged(a.AheadCount, w.CachedAheadCount) ||
		providedValueChanged(a.UncommittedAdded, w.CachedUncommittedAdded) ||
		providedValueChanged(a.UncommittedRemoved, w.CachedUncommittedRemoved) ||
		providedValueChanged(a.BranchDiffAdded, w.CachedBranchDiffAdded) ||
		providedValueChanged(a.BranchDiffRemoved, w.CachedBranchDiffRemoved) ||
		providedValueChanged(a.BaseBranchAheadCount, w.CachedBaseBranchAheadCount) ||
		providedValueChanged(a.BaseBranchBehindCount, w.CachedBaseBranchBehindCount) ||
		providedValueChanged(a.WorktreeAheadCount, w.CachedWorktreeAheadCount) ||
		providedValueChanged(a.UnpushedCount, w.CachedUnpushedCount) ||
		providedValueChanged(a.BaseBranch, w.BaseBranch)
	if !changed {
		return nil, nil
	}

	if a.Branch != nil {
		w.Branch = *a.Branch
		// A base session's display name follows its branch.
		if w.SessionType == SessionBase {
			w.Name = *a.Branch
		}
	}
	setIfProvided(&w.CachedPRStatus, a.PRStatus)
	setIfProvided(&w.CachedCheckStatus, a.CheckStatus)
	setIfProvided(&w.CachedBehindCount, a.BehindCount)
	setIfProvided(&w.CachedAheadCount, a.AheadCount)
	setIfProvided(&w.CachedUncommittedAdded, a.UncommittedAdded)
	setIfProvided(&w.CachedUncommittedRemoved, a.UncommittedRemoved)
	setIfProvided(&w.CachedBranchDiffAdded, a.BranchDiffAdded)
	setIfProvided(&w.CachedBranchDiffRemoved, a.BranchDiffRemoved)
	setIfProvided(&w.CachedBaseBranchAheadCount, a.BaseBranchAheadCount)
	setIfProvided(&w.CachedBaseBranchBehindCount, a.BaseBranchBehindCount)
	setIfProvided(&w.CachedWorktreeAheadCount, a.WorktreeAheadCount)
	setIfProvided(&w.CachedUnpushedCount, a.UnpushedCount)
	setIfProvided(&w.BaseBranch, a.BaseBranch)
	w.CachedStatusAt = core.Ptr(core.NowSecs())

	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// =============================================================================
// Git by path
// =============================================================================

type getWorktreeDiffArgs struct {
	WorktreeID string  `json:"worktreeId"`
	DiffType   *string `json:"diffType"`
	Path       *string `json:"path"`
	MaxBytes   *uint   `json:"maxBytes"`
}

// emptyTreeOID is git's empty tree, the diff base of a repository without commits.
const emptyTreeOID = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// getWorktreeDiff returns a bounded unified diff of a worktree, uncommitted
// (vs HEAD) or branch (vs <base remote>/<base branch>).
func getWorktreeDiff(_ context.Context, rt *core.Runtime, a getWorktreeDiffArgs) (map[string]any, error) {
	const defaultMaxBytes, maxMaxBytes = 60_000, 200_000
	diffType := "uncommitted"
	if a.DiffType != nil {
		diffType = *a.DiffType
	}
	maxBytes := uint(defaultMaxBytes)
	if a.MaxBytes != nil {
		maxBytes = min(max(*a.MaxBytes, 1), maxMaxBytes)
	}
	worktree, projectDefault, err := resolveWorktreeAndProjectDefault(rt, a.WorktreeID)
	if err != nil {
		return nil, err
	}
	baseBranch := projectDefault
	if worktree.BaseBranch != nil {
		baseBranch = *worktree.BaseBranch
	}
	// core.quotePath=false keeps non-ASCII paths raw UTF-8 (issue #631).
	var args []string
	switch diffType {
	case "uncommitted":
		base := emptyTreeOID
		if gitHasHead(worktree.Path) {
			base = "HEAD"
		}
		args = []string{"-c", "core.quotePath=false", "diff", base, "--unified=3"}
	case "branch":
		args = []string{"-c", "core.quotePath=false", "diff", "--unified=3", baseRef(deref(worktree.BaseRemote), baseBranch) + "...HEAD"}
	default:
		return nil, fmt.Errorf("Invalid diffType: %s; expected uncommitted or branch", diffType)
	}
	var path *string
	if a.Path != nil && strings.TrimSpace(*a.Path) != "" {
		path = a.Path
		args = append(args, "--", *path)
	}
	raw, err := gitOutput(worktree.Path, args...)
	if err != nil {
		return nil, err
	}
	patch, truncated := truncateUTF8(raw, int(maxBytes))
	return map[string]any{
		"worktreeId": worktree.ID,
		"diffType":   diffType,
		"baseBranch": baseBranch,
		"path":       path,
		"maxBytes":   maxBytes,
		"truncated":  truncated,
		"rawBytes":   len(raw),
		"patch":      patch,
	}, nil
}

func resolveWorktreeAndProjectDefault(rt *core.Runtime, worktreeID string) (Worktree, string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return Worktree{}, "", err
	}
	worktree := data.FindWorktree(worktreeID)
	if worktree == nil {
		return Worktree{}, "", fmt.Errorf("Unknown worktreeId: %s", worktreeID)
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return Worktree{}, "", fmt.Errorf("Worktree %s has no parent project", worktreeID)
	}
	return *worktree, project.DefaultBranch, nil
}

// baseRef is "<remote>/<branch>", with origin as the default remote.
func baseRef(remote, branch string) string {
	if remote == "" {
		remote = "origin"
	}
	return remote + "/" + branch
}

// truncateUTF8 cuts s to at most maxBytes on a character boundary and appends
// a note saying how much was shown.
func truncateUTF8(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return fmt.Sprintf("%s\n\n[diff truncated: showing %d of %d bytes]", s[:end], end, len(s)), true
}

type repoPathArgs struct {
	RepoPath string `json:"repoPath"`
}

func getRepoBranches(_ context.Context, _ *core.Runtime, a repoPathArgs) ([]string, error) {
	return localBranches(a.RepoPath)
}

type gitPullArgs struct {
	WorktreePath string  `json:"worktreePath"`
	BaseBranch   string  `json:"baseBranch"`
	Remote       *string `json:"remote"`
}

func gitPullCmd(_ context.Context, _ *core.Runtime, a gitPullArgs) (string, error) {
	return gitPull(a.WorktreePath, a.BaseBranch, deref(a.Remote))
}

type worktreePathArgs struct {
	WorktreePath string `json:"worktreePath"`
}

// RevertCommitResponse is the undone commit.
type RevertCommitResponse struct {
	CommitHash    string `json:"commit_hash"`
	CommitMessage string `json:"commit_message"`
}

// revertLastLocalCommit undoes HEAD with `reset --soft`, keeping its changes staged.
func revertLastLocalCommit(_ context.Context, rt *core.Runtime, a worktreePathArgs) (*RevertCommitResponse, error) {
	logRun, err := runGit(a.WorktreePath, "log", "-1", "--format=%H%n%s")
	if err != nil {
		return nil, fmt.Errorf("Failed to get current commit: %v", err)
	}
	if !logRun.ok {
		return nil, fmt.Errorf("No commits to revert: %s", logRun.stderr)
	}
	lines := strings.Split(strings.TrimSpace(logRun.stdout), "\n")
	resp := RevertCommitResponse{CommitHash: strings.TrimSuffix(lines[0], "\r")}
	if len(lines) > 1 {
		resp.CommitMessage = strings.TrimSuffix(lines[1], "\r")
	}
	if resp.CommitHash == "" {
		return nil, errors.New("No commits to revert")
	}
	reset, err := runGit(a.WorktreePath, "reset", "--soft", "HEAD~1")
	if err != nil {
		return nil, fmt.Errorf("Failed to revert commit: %v", err)
	}
	if !reset.ok {
		return nil, fmt.Errorf("Failed to revert commit: %s", reset.stderr)
	}
	rt.EmitCacheInvalidation("projects")
	return &resp, nil
}

// =============================================================================
// Directory and file browsing
// =============================================================================

// DirEntry is a directory shown by browse_directory.
type DirEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	IsGitRepo bool   `json:"is_git_repo"`
	IsHidden  bool   `json:"is_hidden"`
}

// BrowseDirectoryResult is a directory listing for the folder picker.
type BrowseDirectoryResult struct {
	CurrentPath string     `json:"current_path"`
	ParentPath  *string    `json:"parent_path"`
	Entries     []DirEntry `json:"entries"`
}

type browseDirectoryArgs struct {
	Path *string `json:"path"`
}

// browseDirectory lists up to 500 subdirectories of path (default: home),
// visible ones first, each group by case-insensitive name.
func browseDirectory(_ context.Context, _ *core.Runtime, a browseDirectoryArgs) (*BrowseDirectoryResult, error) {
	requested := deref(a.Path)
	if a.Path == nil {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, errors.New("No home directory found")
		}
		requested = home
	}
	current, err := canonicalize(requested)
	if err != nil {
		return nil, fmt.Errorf("Failed to access directory: %v", err)
	}
	if info, err := os.Stat(current); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("Path is not a directory: %s", current)
	}
	var parent *string
	if dir := filepath.Dir(current); dir != current {
		parent = &dir
	}

	dir, err := os.Open(current)
	if err != nil {
		return nil, fmt.Errorf("Failed to read directory %s: %v", current, err)
	}
	defer dir.Close()
	// Directory order, not sorted: the 500 cap keeps the first entries read.
	listing, err := dir.ReadDir(-1)
	if err != nil && !errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("Failed to read directory entry: %v", err)
	}
	entries := []DirEntry{}
	for _, e := range listing {
		if len(entries) >= 500 {
			break
		}
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(current, e.Name())
		entries = append(entries, DirEntry{
			Name:      e.Name(),
			Path:      path,
			IsDir:     true,
			IsGitRepo: platform.Exists(filepath.Join(path, ".git")),
			IsHidden:  strings.HasPrefix(e.Name(), "."),
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsHidden != entries[j].IsHidden {
			return !entries[i].IsHidden
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return &BrowseDirectoryResult{CurrentPath: current, ParentPath: parent, Entries: entries}, nil
}

// canonicalize returns the absolute path with symlinks resolved; the path
// must exist.
func canonicalize(path string) (string, error) {
	if path == "" {
		return "", os.ErrNotExist
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// WorktreeFile is one entry of list_worktree_files.
type WorktreeFile struct {
	RelativePath string `json:"relative_path"` // forward slashes on every platform
	Extension    string `json:"extension"`     // "" for directories and extensionless files
	IsDir        bool   `json:"is_dir"`
}

// skippedFileBrowserDirs are dependency and build trees the file browser skips
// so the max-files cap still shows the project's own files. Gitignored files
// such as .env stay listed on purpose.
var skippedFileBrowserDirs = map[string]bool{
	".git": true, "node_modules": true, "target": true, "dist": true, "build": true,
	".next": true, ".nuxt": true, ".turbo": true, ".cache": true, "coverage": true,
	"__pycache__": true, ".venv": true, "venv": true, "elm-stuff": true, "vendor": true,
	"Pods": true, "bower_components": true, ".gradle": true, ".pnpm-store": true,
	"site-packages": true, ".tox": true, ".mypy_cache": true, ".pytest_cache": true,
	".sass-cache": true, "DerivedData": true, ".dart_tool": true, ".parcel-cache": true,
	".svelte-kit": true, ".vercel": true, ".output": true,
}

type listWorktreeFilesArgs struct {
	WorktreePath string `json:"worktreePath"`
	MaxFiles     *int   `json:"maxFiles"`
}

func listWorktreeFiles(_ context.Context, _ *core.Runtime, a listWorktreeFilesArgs) ([]WorktreeFile, error) {
	maxFiles := 5000
	if a.MaxFiles != nil {
		maxFiles = *a.MaxFiles
	}
	return walkWorktreeFiles(a.WorktreePath, maxFiles), nil
}

// walkWorktreeFiles lists up to maxFiles entries breadth-first, so a cap still
// leaves a complete shallow tree. It never follows symlinks. The result lists
// directories first, then everything by path. A missing root lists nothing.
func walkWorktreeFiles(root string, maxFiles int) []WorktreeFile {
	files := []WorktreeFile{}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return files
	}
	queue := []string{root}
	for len(queue) > 0 && len(files) < maxFiles {
		dir := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(dir) // sorted by name: deterministic truncation
		if err != nil {
			continue
		}
		for _, e := range entries {
			if len(files) >= maxFiles {
				break
			}
			if skippedFileBrowserDirs[e.Name()] {
				continue
			}
			path := filepath.Join(dir, e.Name())
			rel, err := filepath.Rel(root, path)
			if err != nil || rel == "" || rel == "." {
				continue
			}
			isDir := e.Type().IsDir()
			ext := ""
			if !isDir {
				ext = pathExtension(e.Name())
			}
			files = append(files, WorktreeFile{
				RelativePath: strings.ReplaceAll(rel, "\\", "/"),
				Extension:    ext,
				IsDir:        isDir,
			})
			if isDir {
				queue = append(queue, path)
			}
		}
	}
	sort.SliceStable(files, func(i, j int) bool {
		if files[i].IsDir != files[j].IsDir {
			return files[i].IsDir
		}
		return files[i].RelativePath < files[j].RelativePath
	})
	return files
}

// pathExtension returns the text after the last dot, with none for names that
// start with their only dot (".env").
func pathExtension(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return ""
	}
	return name[i+1:]
}

// =============================================================================
// Default project avatar
// =============================================================================

const maxIconSourceBytes = 1024 * 1024

var faviconCandidates = []string{
	"favicon.svg", "favicon.ico", "favicon.png", "apple-touch-icon.png",
	"public/favicon.svg", "public/favicon.ico", "public/favicon.png", "public/apple-touch-icon.png",
	"app/favicon.ico", "app/favicon.png", "app/icon.svg", "app/icon.png", "app/icon.ico",
	"src/favicon.ico", "src/favicon.svg", "src/app/favicon.ico", "src/app/icon.svg", "src/app/icon.png",
	"assets/icon.svg", "assets/icon.png", "assets/logo.svg", "assets/logo.png",
	".idea/icon.svg",
}

var iconSourceFiles = []string{
	"index.html", "public/index.html", "app/routes/__root.tsx", "src/routes/__root.tsx",
	"app/root.tsx", "src/root.tsx", "src/index.html",
}

var (
	linkTagRE  = regexp.MustCompile(`<link\b[^>]*>`)
	htmlRelRE  = regexp.MustCompile(`\brel=["']([^"']+)["']`)
	htmlHrefRE = regexp.MustCompile(`\bhref=["']([^"'?]+)`)
	objectRE   = regexp.MustCompile(`\{[^}]*\}`)
	objRelRE   = regexp.MustCompile(`\brel\s*:\s*["']([^"']+)["']`)
	objHrefRE  = regexp.MustCompile(`\bhref\s*:\s*["']([^"'?]+)`)
)

// attachDefaultAvatar sets DefaultAvatarPath to an icon found in the project,
// unless it is a folder or has a custom avatar.
func attachDefaultAvatar(p *Project) {
	p.DefaultAvatarPath = nil
	if p.IsFolder || p.AvatarPath != nil {
		return
	}
	if icon := detectProjectDefaultAvatarPath(p.Path); icon != "" {
		p.DefaultAvatarPath = &icon
	}
}

// detectProjectDefaultAvatarPath finds a well-known icon file, else a local
// icon that an HTML or route source links to. It never returns a file outside
// the project (via "..", or a symlink).
func detectProjectDefaultAvatarPath(projectPath string) string {
	for _, candidate := range faviconCandidates {
		path := joinPath(projectPath, candidate)
		if platform.IsFile(path) && pathWithinProject(projectPath, path) {
			return path
		}
	}
	for _, sourceFile := range iconSourceFiles {
		info, err := os.Stat(joinPath(projectPath, sourceFile))
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxIconSourceBytes {
			continue
		}
		source, err := os.ReadFile(joinPath(projectPath, sourceFile))
		if err != nil || !utf8.Valid(source) {
			continue
		}
		for _, href := range extractIconHrefs(string(source)) {
			clean := strings.TrimLeft(href, "/")
			for _, candidate := range []string{joinPath(joinPath(projectPath, "public"), clean), joinPath(projectPath, clean)} {
				if platform.IsFile(candidate) && pathWithinProject(projectPath, candidate) {
					return candidate
				}
			}
		}
	}
	return ""
}

// extractIconHrefs collects local icon hrefs from <link> tags, then from
// object literals such as `{ rel: "icon", href: "/favicon.ico" }`.
func extractIconHrefs(source string) []string {
	var hrefs []string
	collect := func(tagRE, relRE, hrefRE *regexp.Regexp) {
		for _, tag := range tagRE.FindAllString(source, -1) {
			rel := relRE.FindStringSubmatch(tag)
			href := hrefRE.FindStringSubmatch(tag)
			if rel != nil && href != nil && isIconRel(rel[1]) && isLocalIconHref(href[1]) {
				hrefs = append(hrefs, href[1])
			}
		}
	}
	collect(linkTagRE, htmlRelRE, htmlHrefRE)
	collect(objectRE, objRelRE, objHrefRE)
	return hrefs
}

func isIconRel(rel string) bool {
	for _, token := range strings.Fields(strings.ToLower(rel)) {
		if token == "icon" || token == "apple-touch-icon" || token == "apple-touch-startup-image" {
			return true
		}
	}
	return false
}

func isLocalIconHref(href string) bool {
	href = strings.TrimSpace(href)
	lower := strings.ToLower(href)
	return href != "" && !strings.HasPrefix(href, "#") && !strings.HasPrefix(href, "//") &&
		!strings.HasPrefix(lower, "data:") && !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://")
}

// pathWithinProject compares canonical paths component-wise.
func pathWithinProject(projectPath, candidate string) bool {
	project, err := canonicalize(projectPath)
	if err != nil {
		project = projectPath
	}
	resolved, err := canonicalize(candidate)
	if err != nil {
		resolved = candidate
	}
	rel, err := filepath.Rel(project, resolved)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// joinPath joins rel to base without cleaning the result; an absolute rel
// replaces base.
func joinPath(base, rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	if base == "" || os.IsPathSeparator(base[len(base)-1]) {
		return base + rel
	}
	return base + string(filepath.Separator) + rel
}
