package projects

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// The JSON shapes below keep the field names and field order of the
// projects.json that earlier Jean versions write, so old files still load and
// save back unchanged, and the frontend reads these shapes directly.
//
// Field rules:
//   - optional, omitted when absent      → *T with omitempty.
//   - optional, written as null          → *T without omitempty.
//   - list, omitted when empty           → []T with omitempty.
//   - optional list (absent != empty)    → []T with omitzero (nil = absent, empty = []).
//   - list, always written               → []T, never nil when encoded.

// SessionType tells a base session (the project's own checkout) from a worktree.
// The zero value is SessionWorktree, the default when the field is absent.
type SessionType uint8

const (
	SessionWorktree SessionType = iota
	SessionBase
)

func (t SessionType) String() string {
	if t == SessionBase {
		return "base"
	}
	return "worktree"
}

func (t SessionType) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.String())
}

func (t *SessionType) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch s {
	case "worktree":
		*t = SessionWorktree
	case "base":
		*t = SessionBase
	default:
		return fmt.Errorf("unknown variant `%s`, expected `worktree` or `base`", s)
	}
	return nil
}

// WorktreeOrigin is the origin/category of a worktree.
type WorktreeOrigin string

const (
	OriginManual  WorktreeOrigin = "manual"
	OriginAutoFix WorktreeOrigin = "auto_fix"
)

// MergeType is how a worktree merges into its base branch.
type MergeType string

const (
	MergeMerge  MergeType = "merge"
	MergeSquash MergeType = "squash"
	MergeRebase MergeType = "rebase"
)

// LabelData is a user-assigned label with a color.
type LabelData struct {
	Name   string `json:"name"`
	Color  string `json:"color"`
	Pinned bool   `json:"pinned,omitempty"`
}

// DedupeLabelsByName drops later labels whose name matches an earlier one,
// ignoring case.
func DedupeLabelsByName(labels []LabelData) []LabelData {
	seen := make(map[string]bool, len(labels))
	out := labels[:0]
	for _, l := range labels {
		key := strings.ToLower(l.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, l)
	}
	return out
}

// ProjectServer is the SSH target of a server project.
type ProjectServer struct {
	Host             string  `json:"host"`
	User             *string `json:"user,omitempty"`
	Port             *uint16 `json:"port,omitempty"`
	IdentityFile     *string `json:"identity_file,omitempty"`
	ForwardAgent     bool    `json:"forward_agent,omitempty"`
	JeanConnectionID *string `json:"jean_connection_id,omitempty"`
	Local            bool    `json:"local,omitempty"`
}

// Destination is `user@host`, or `host` when no user is set.
func (s ProjectServer) Destination() string {
	if s.User != nil {
		if user := strings.TrimSpace(*s.User); user != "" {
			return user + "@" + s.Host
		}
	}
	return s.Host
}

// SSHCommand is the non-interactive ssh prefix, e.g. `ssh -o BatchMode=yes -p 2222 root@host`.
func (s ProjectServer) SSHCommand() string {
	identity := ""
	if s.IdentityFile != nil {
		identity = fmt.Sprintf(" -o IdentitiesOnly=yes -i '%s'", *s.IdentityFile)
	}
	port := ""
	if s.Port != nil && *s.Port != 22 {
		port = fmt.Sprintf(" -p %d", *s.Port)
	}
	forwardAgent := ""
	if s.ForwardAgent {
		forwardAgent = " -A"
	}
	return fmt.Sprintf("ssh -o BatchMode=yes%s%s%s %s", forwardAgent, identity, port, s.Destination())
}

// IdentityArgs are the ssh options that select the identity file, if one is set.
func (s ProjectServer) IdentityArgs() []string {
	if s.IdentityFile == nil {
		return nil
	}
	return []string{"-o", "IdentitiesOnly=yes", "-i", *s.IdentityFile}
}

// ProjectAutoFixSettings are the per-project automated issue fixing settings.
type ProjectAutoFixSettings struct {
	Enabled              bool   `json:"enabled"`
	IntervalMinutes      uint64 `json:"interval_minutes"`
	IssueLimit           uint32 `json:"issue_limit"`
	MaxParallelWorktrees uint32 `json:"max_parallel_worktrees"`
	// MaxUnreviewedWorktrees stops new work while this many finished results
	// wait for the user. 0 = the default.
	MaxUnreviewedWorktrees uint32   `json:"max_unreviewed_worktrees,omitempty"`
	IncludedLabels         []string `json:"included_labels"`
	ExcludedLabels         []string `json:"excluded_labels"`
	PlanningBackend        string   `json:"planning_backend"`
	PlanningModel          *string  `json:"planning_model,omitempty"`
	PlanningProvider       *string  `json:"planning_provider,omitempty"`
	// PlanningEffort and YoloEffort are reasoning efforts; nil = the default.
	PlanningEffort *string `json:"planning_effort,omitempty"`
	YoloEffort     *string `json:"yolo_effort,omitempty"`
	// PriorityLabels start first, in this order.
	PriorityLabels []string `json:"priority_labels,omitempty"`
	// MaxIssuesPerDay limits automatic starts per day. 0 = no limit.
	MaxIssuesPerDay uint32 `json:"max_issues_per_day,omitempty"`
	AutoYoloEnabled bool   `json:"auto_yolo_enabled"`
	// AutoPREnabled reviews an automatic build and opens a draft pull request.
	AutoPREnabled      bool    `json:"auto_pr_enabled,omitempty"`
	YoloBackend        string  `json:"yolo_backend"`
	YoloModel          *string `json:"yolo_model,omitempty"`
	YoloProvider       *string `json:"yolo_provider,omitempty"`
	ActiveHoursEnabled bool    `json:"active_hours_enabled"`
	ActiveHoursStart   uint8   `json:"active_hours_start"` // 0-23 local hour, inclusive
	ActiveHoursEnd     uint8   `json:"active_hours_end"`   // 0-23 local hour, exclusive
}

// AutoFixDaily counts the issues that Mr. Robot started on one day.
type AutoFixDaily struct {
	Day     string `json:"day"` // YYYY-MM-DD in the server's local time
	Started uint32 `json:"started"`
}

// AutoFixStage is a step of the work after an automatic Mr. Robot build.
type AutoFixStage string

const (
	StageBuilding  AutoFixStage = "building"
	StageReviewing AutoFixStage = "reviewing"
	StageFixing    AutoFixStage = "fixing"
	StageOpeningPR AutoFixStage = "opening_pr"
	StageDone      AutoFixStage = "done"
	StageStopped   AutoFixStage = "stopped"
)

// AutoFixRun is a worktree's way from the build to a draft pull request.
type AutoFixRun struct {
	Stage     AutoFixStage `json:"stage"`
	SessionID string       `json:"session_id"`
	// Runs is the session's run count before the turn of the stage.
	Runs int `json:"runs"`
	// Message says why the run stopped.
	Message string `json:"message,omitempty"`
}

// Active is true until the run is done or stopped.
func (r *AutoFixRun) Active() bool {
	return r != nil && r.Stage != StageDone && r.Stage != StageStopped
}

// MarshalJSON writes the label lists as [] when empty: earlier Jean versions
// fail to load null there.
func (s ProjectAutoFixSettings) MarshalJSON() ([]byte, error) {
	type plain ProjectAutoFixSettings
	if s.IncludedLabels == nil {
		s.IncludedLabels = []string{}
	}
	if s.ExcludedLabels == nil {
		s.ExcludedLabels = []string{}
	}
	return marshalJSON(plain(s), "")
}

// PortEntry is a port in jean.json.
type PortEntry struct {
	Port  uint16  `json:"port"`
	Label string  `json:"label"`
	Host  *string `json:"host,omitempty"`
}

// GitProvider is a project's git hosting provider. Unknown values decode as
// github.
type GitProvider string

const (
	ProviderGitHub GitProvider = "github"
	ProviderGitLab GitProvider = "gitlab"
	// ProviderGitea also covers Forgejo and Codeberg, which share its API.
	ProviderGitea GitProvider = "gitea"
)

func (p *GitProvider) UnmarshalJSON(data []byte) error {
	var s *string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	value := ""
	if s != nil {
		value = strings.ToLower(*s)
	}
	switch value {
	case "gitlab":
		*p = ProviderGitLab
	case "gitea":
		*p = ProviderGitea
	case "github", "":
		*p = ProviderGitHub
	default:
		log.Printf("Unknown git provider '%s', falling back to github", value)
		*p = ProviderGitHub
	}
	return nil
}

// ProviderConfig is the optional git hosting provider binding in jean.json.
type ProviderConfig struct {
	Git  *GitProvider `json:"git,omitempty"`
	Host *string      `json:"host,omitempty"`
}

// JeanConfig is jean.json.
type JeanConfig struct {
	Scripts  JeanScripts            `json:"scripts"`
	Ports    []PortEntry            `json:"ports,omitzero"`
	Provider *ProviderConfig        `json:"provider,omitempty"`
	Magic    *preferences.JeanMagic `json:"magic,omitempty"`
}

// JeanScripts is the scripts section of jean.json.
type JeanScripts struct {
	Setup    *string    `json:"setup"`
	Teardown *string    `json:"teardown"`
	Run      *RunScript `json:"run"`
}

// RunScript is a jean.json run script: a string or an array of strings.
// It keeps the form it was read in.
type RunScript struct {
	Single   *string
	Multiple []string
}

// Scripts returns the script(s) as a list, whatever the form.
func (r RunScript) Scripts() []string {
	if r.Single != nil {
		return []string{*r.Single}
	}
	return r.Multiple
}

func (r RunScript) MarshalJSON() ([]byte, error) {
	if r.Single != nil {
		return marshalJSON(*r.Single, "")
	}
	if r.Multiple == nil {
		return []byte("[]"), nil
	}
	return marshalJSON(r.Multiple, "")
}

func (r *RunScript) UnmarshalJSON(data []byte) error {
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*r = RunScript{Single: &single}
		return nil
	}
	var multiple []string
	if err := json.Unmarshal(data, &multiple); err != nil || multiple == nil {
		return fmt.Errorf("data did not match any variant of untagged enum RunScript")
	}
	*r = RunScript{Multiple: multiple}
	return nil
}

// PlaneProjectSettings are per-project Plane settings. Empty values fall back
// to the global preference.
type PlaneProjectSettings struct {
	APIKey        *string `json:"api_key,omitempty"`
	WorkspaceSlug *string `json:"workspace_slug,omitempty"`
	BaseURL       *string `json:"base_url,omitempty"`
	ProjectID     *string `json:"project_id,omitempty"`
}

// OrbitProjectSettings are per-project Orbit settings. Empty values fall back
// to the global preferences (token, base URL), to the token's workspace, and
// to every Orbit project the token can use.
type OrbitProjectSettings struct {
	APIToken    *string  `json:"api_token,omitempty"`
	BaseURL     *string  `json:"base_url,omitempty"`
	WorkspaceID *string  `json:"workspace_id,omitempty"`
	ProjectIDs  []string `json:"project_ids,omitempty"`
}

// OrbitTaskLink is the Orbit task a worktree was created from. InstanceURL is
// the normalized Orbit instance URL; with WorkspaceID and TaskID it identifies
// the task across instances and workspaces.
type OrbitTaskLink struct {
	InstanceURL string `json:"instance_url"`
	WorkspaceID string `json:"workspace_id"`
	TaskID      string `json:"task_id"`
	Identifier  string `json:"identifier"`
	URL         string `json:"url"`
}

// SentryProjectLink is one Sentry project assigned to a Jean project.
type SentryProjectLink struct {
	OrganizationSlug string `json:"organization_slug"`
	ProjectSlug      string `json:"project_slug"`
}

// NormalizeSentryProjectLinks trims slugs and drops blank entries and repeated
// organization/project pairs, keeping the first of each.
func NormalizeSentryProjectLinks(links []SentryProjectLink) []SentryProjectLink {
	seen := map[string]bool{}
	var out []SentryProjectLink
	for _, link := range links {
		org := strings.TrimSpace(link.OrganizationSlug)
		proj := strings.TrimSpace(link.ProjectSlug)
		if org == "" || proj == "" {
			continue
		}
		key := org + "/" + proj
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, SentryProjectLink{OrganizationSlug: org, ProjectSlug: proj})
	}
	return out
}

// Project is a git project added to Jean, or a folder that groups projects.
type Project struct {
	ID                     string                  `json:"id"`
	Name                   string                  `json:"name"`
	Path                   string                  `json:"path"`
	DefaultBranch          string                  `json:"default_branch"`
	AddedAt                uint64                  `json:"added_at"`
	Order                  uint32                  `json:"order"`
	ParentID               *string                 `json:"parent_id,omitempty"`
	IsFolder               bool                    `json:"is_folder"`
	AvatarPath             *string                 `json:"avatar_path,omitempty"`
	DefaultAvatarPath      *string                 `json:"default_avatar_path,omitempty"`
	EnabledMCPServers      []string                `json:"enabled_mcp_servers,omitzero"`
	KnownMCPServers        []string                `json:"known_mcp_servers,omitempty"`
	CustomSystemPrompt     *string                 `json:"custom_system_prompt,omitempty"`
	DefaultProvider        *string                 `json:"default_provider,omitempty"`
	DefaultBackend         *string                 `json:"default_backend,omitempty"`
	WorktreesDir           *string                 `json:"worktrees_dir,omitempty"`
	LinearAPIKey           *string                 `json:"linear_api_key,omitempty"`
	LinearTeamID           *string                 `json:"linear_team_id,omitempty"`
	Plane                  *PlaneProjectSettings   `json:"plane,omitempty"`
	Orbit                  *OrbitProjectSettings   `json:"orbit,omitempty"`
	SentryAuthToken        *string                 `json:"sentry_auth_token,omitempty"`
	SentryOrganizationSlug *string                 `json:"sentry_organization_slug,omitempty"`
	SentryProjectSlug      *string                 `json:"sentry_project_slug,omitempty"`
	SentryProjects         []SentryProjectLink     `json:"sentry_projects,omitempty"`
	SentryBaseURL          *string                 `json:"sentry_base_url,omitempty"`
	LinkedProjectIDs       []string                `json:"linked_project_ids,omitempty"`
	AutoFixSettings        *ProjectAutoFixSettings `json:"auto_fix_settings,omitempty"`
	// AutoFixSkippedIssues are the issues Mr. Robot leaves alone.
	AutoFixSkippedIssues []uint32 `json:"auto_fix_skipped_issues,omitempty"`
	// AutoFixDaily is not in AutoFixSettings: clients save those as a whole.
	AutoFixDaily *AutoFixDaily               `json:"auto_fix_daily,omitempty"`
	Server       *ProjectServer              `json:"server,omitempty"`
	Magic        *preferences.MagicOverrides `json:"magic,omitempty"`
	// GitHubViewAddedAt is set (Unix ms) while the project is in the
	// Issues & PRs view, so every client shows the same projects.
	GitHubViewAddedAt *uint64 `json:"github_view_added_at,omitempty"`
}

// EffectiveSentryLinks returns the assigned Sentry projects. A stored list
// wins; otherwise the legacy slug pair is one entry.
func (p *Project) EffectiveSentryLinks() []SentryProjectLink {
	if stored := NormalizeSentryProjectLinks(p.SentryProjects); len(stored) > 0 {
		return stored
	}
	return NormalizeSentryProjectLinks([]SentryProjectLink{{
		OrganizationSlug: deref(p.SentryOrganizationSlug),
		ProjectSlug:      deref(p.SentryProjectSlug),
	}})
}

// SetSentryProjectLinks stores links and mirrors the first into the legacy
// slug pair for older clients. It drops the cached region URL.
func (p *Project) SetSentryProjectLinks(links []SentryProjectLink) {
	links = NormalizeSentryProjectLinks(links)
	if len(links) > 0 {
		p.SentryOrganizationSlug = core.Ptr(links[0].OrganizationSlug)
		p.SentryProjectSlug = core.Ptr(links[0].ProjectSlug)
	} else {
		p.SentryOrganizationSlug = nil
		p.SentryProjectSlug = nil
	}
	p.SentryProjects = links
	p.SentryBaseURL = nil
}

// ProjectListItem is a project as the sidebar lists it: worktrees reduced to counts.
type ProjectListItem struct {
	Project
	WorktreeCount  int  `json:"worktree_count"`
	HasBaseSession bool `json:"has_base_session"`
}

// Worktree is a git worktree created for a project, or the project's base session.
type Worktree struct {
	ID                          string          `json:"id"`
	ProjectID                   string          `json:"project_id"`
	Name                        string          `json:"name"`
	Path                        string          `json:"path"`
	Branch                      string          `json:"branch"`
	BaseBranch                  *string         `json:"base_branch,omitempty"`
	BaseRemote                  *string         `json:"base_remote,omitempty"`
	CreatedAt                   uint64          `json:"created_at"`
	SetupOutput                 *string         `json:"setup_output,omitempty"`
	SetupScript                 *string         `json:"setup_script,omitempty"`
	SetupSuccess                *bool           `json:"setup_success,omitempty"`
	SessionType                 SessionType     `json:"session_type"`
	PRNumber                    *uint32         `json:"pr_number,omitempty"`
	PRURL                       *string         `json:"pr_url,omitempty"`
	IssueNumber                 *uint32         `json:"issue_number,omitempty"`
	LinearIssueIdentifier       *string         `json:"linear_issue_identifier,omitempty"`
	SentryIssueShortID          *string         `json:"sentry_issue_short_id,omitempty"`
	PlaneWorkItemIdentifier     *string         `json:"plane_work_item_identifier,omitempty"`
	OrbitTask                   *OrbitTaskLink  `json:"orbit_task,omitempty"`
	SecurityAlertNumber         *uint32         `json:"security_alert_number,omitempty"`
	SecurityAlertURL            *string         `json:"security_alert_url,omitempty"`
	AdvisoryGHSAID              *string         `json:"advisory_ghsa_id,omitempty"`
	AdvisoryURL                 *string         `json:"advisory_url,omitempty"`
	CachedPRStatus              *string         `json:"cached_pr_status,omitempty"`
	CachedCheckStatus           *string         `json:"cached_check_status,omitempty"`
	CachedBehindCount           *uint32         `json:"cached_behind_count,omitempty"`
	CachedAheadCount            *uint32         `json:"cached_ahead_count,omitempty"`
	CachedStatusAt              *uint64         `json:"cached_status_at,omitempty"`
	CachedUncommittedAdded      *uint32         `json:"cached_uncommitted_added,omitempty"`
	CachedUncommittedRemoved    *uint32         `json:"cached_uncommitted_removed,omitempty"`
	CachedBranchDiffAdded       *uint32         `json:"cached_branch_diff_added,omitempty"`
	CachedBranchDiffRemoved     *uint32         `json:"cached_branch_diff_removed,omitempty"`
	CachedBaseBranchAheadCount  *uint32         `json:"cached_base_branch_ahead_count,omitempty"`
	CachedBaseBranchBehindCount *uint32         `json:"cached_base_branch_behind_count,omitempty"`
	CachedWorktreeAheadCount    *uint32         `json:"cached_worktree_ahead_count,omitempty"`
	CachedUnpushedCount         *uint32         `json:"cached_unpushed_count,omitempty"`
	PRPushRemote                *string         `json:"pr_push_remote,omitempty"`
	PRPushBranch                *string         `json:"pr_push_branch,omitempty"`
	Order                       uint32          `json:"order"`
	Origin                      *WorktreeOrigin `json:"origin,omitempty"`
	AutoFixRun                  *AutoFixRun     `json:"auto_fix_run,omitempty"`
	Labels                      []LabelData     `json:"labels,omitempty"`
	// Label is the legacy single-label field: read for migration, never written.
	Label        *LabelData `json:"-"`
	ArchivedAt   *uint64    `json:"archived_at,omitempty"`
	LastOpenedAt *uint64    `json:"last_opened_at,omitempty"`
}

// UnmarshalJSON also reads the legacy "label" field, which Worktree never writes.
func (w *Worktree) UnmarshalJSON(data []byte) error {
	type plain Worktree
	aux := struct {
		*plain
		Label *LabelData `json:"label"`
	}{plain: (*plain)(w)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	w.Label = aux.Label
	return nil
}

// NewBaseWorktree is the base session record for a project. It uses the
// project's own checkout, so no git worktree exists for it.
func NewBaseWorktree(project *Project, id string, createdAt uint64) Worktree {
	return Worktree{
		ID:          id,
		ProjectID:   project.ID,
		Name:        project.DefaultBranch,
		Path:        project.Path,
		Branch:      project.DefaultBranch,
		CreatedAt:   createdAt,
		SessionType: SessionBase,
		Order:       0, // base sessions are always first
	}
}

// NormalizeLabels moves a legacy single label into Labels and dedupes.
func (w *Worktree) NormalizeLabels() {
	if len(w.Labels) == 0 {
		if w.Label != nil {
			w.Labels = append(w.Labels, *w.Label)
			w.Label = nil
		}
	} else {
		w.Label = nil
	}
	w.Labels = DedupeLabelsByName(w.Labels)
}

// ProjectsData is everything in projects.json.
//
// Find* methods return pointers into the slices: they stay valid until the
// slice is appended to or an element is removed.
type ProjectsData struct {
	Projects  []Project  `json:"projects"`
	Worktrees []Worktree `json:"worktrees"`
}

// MarshalJSON writes empty lists as []: earlier Jean versions fail to load
// null there.
func (d ProjectsData) MarshalJSON() ([]byte, error) {
	type plain ProjectsData
	if d.Projects == nil {
		d.Projects = []Project{}
	}
	if d.Worktrees == nil {
		d.Worktrees = []Worktree{}
	}
	return marshalJSON(plain(d), "")
}

// WorktreesForProject returns pointers to the project's worktrees, in stored order.
func (d *ProjectsData) WorktreesForProject(projectID string) []*Worktree {
	var out []*Worktree
	for i := range d.Worktrees {
		if d.Worktrees[i].ProjectID == projectID {
			out = append(out, &d.Worktrees[i])
		}
	}
	return out
}

func (d *ProjectsData) FindProject(id string) *Project {
	for i := range d.Projects {
		if d.Projects[i].ID == id {
			return &d.Projects[i]
		}
	}
	return nil
}

func (d *ProjectsData) FindWorktree(id string) *Worktree {
	for i := range d.Worktrees {
		if d.Worktrees[i].ID == id {
			return &d.Worktrees[i]
		}
	}
	return nil
}

// ProjectForWorktree is the project a worktree ID belongs to.
func (d *ProjectsData) ProjectForWorktree(worktreeID string) *Project {
	w := d.FindWorktree(worktreeID)
	if w == nil {
		return nil
	}
	return d.FindProject(w.ProjectID)
}

func (d *ProjectsData) AddProject(p Project) { d.Projects = append(d.Projects, p) }

// RemoveProject removes a project by ID and returns it, or false when absent.
func (d *ProjectsData) RemoveProject(id string) (Project, bool) {
	for i := range d.Projects {
		if d.Projects[i].ID == id {
			p := d.Projects[i]
			d.Projects = append(d.Projects[:i], d.Projects[i+1:]...)
			return p, true
		}
	}
	return Project{}, false
}

func (d *ProjectsData) AddWorktree(w Worktree) { d.Worktrees = append(d.Worktrees, w) }

// RemoveWorktree removes a worktree by ID and returns it, or false when absent.
func (d *ProjectsData) RemoveWorktree(id string) (Worktree, bool) {
	for i := range d.Worktrees {
		if d.Worktrees[i].ID == id {
			w := d.Worktrees[i]
			d.Worktrees = append(d.Worktrees[:i], d.Worktrees[i+1:]...)
			return w, true
		}
	}
	return Worktree{}, false
}

// WorktreeNameExists reports whether the project already has a worktree with this name.
func (d *ProjectsData) WorktreeNameExists(projectID, name string) bool {
	for _, w := range d.Worktrees {
		if w.ProjectID == projectID && w.Name == name {
			return true
		}
	}
	return false
}

func (d *ProjectsData) HasBaseSession(projectID string) bool {
	return d.FindBaseSession(projectID) != nil
}

func (d *ProjectsData) FindBaseSession(projectID string) *Worktree {
	for i := range d.Worktrees {
		if d.Worktrees[i].ProjectID == projectID && d.Worktrees[i].SessionType == SessionBase {
			return &d.Worktrees[i]
		}
	}
	return nil
}

// AddedBase names a base session record that EnsureBaseSessions created.
type AddedBase struct{ ProjectID, WorktreeID string }

// EnsureBaseSessions gives every project with an existing checkout exactly one
// active base session: it unarchives legacy archived bases and adds a record
// when a project has none.
func (d *ProjectsData) EnsureBaseSessions(pathExists func(string) bool, newID func() string, createdAt uint64) []AddedBase {
	for i := range d.Worktrees {
		if d.Worktrees[i].SessionType == SessionBase {
			d.Worktrees[i].ArchivedAt = nil
		}
	}
	var missing []Project
	for _, p := range d.Projects {
		if !p.IsFolder && pathExists(p.Path) && d.FindBaseSession(p.ID) == nil {
			missing = append(missing, p)
		}
	}
	var added []AddedBase
	for i := range missing {
		base := NewBaseWorktree(&missing[i], newID(), createdAt)
		added = append(added, AddedBase{ProjectID: missing[i].ID, WorktreeID: base.ID})
		d.AddWorktree(base)
	}
	return added
}

// Children returns the projects and folders directly under parentID ("" = root).
func (d *ProjectsData) Children(parentID string) []*Project {
	var out []*Project
	for i := range d.Projects {
		if sameParent(d.Projects[i].ParentID, parentID) {
			out = append(out, &d.Projects[i])
		}
	}
	return out
}

// sameParent compares an optional parent ID with a level ("" = root).
func sameParent(stored *string, parentID string) bool {
	if parentID == "" {
		return stored == nil
	}
	return stored != nil && *stored == parentID
}

// NestingLevel is how many folders contain the item (0 = root).
func (d *ProjectsData) NestingLevel(projectID string) uint32 {
	level := uint32(0)
	current := &projectID
	for current != nil {
		p := d.FindProject(*current)
		if p == nil {
			break
		}
		current = p.ParentID
		if current != nil {
			level++
		}
	}
	return level
}

// FolderIsEmpty reports whether nothing sits directly in the folder.
func (d *ProjectsData) FolderIsEmpty(folderID string) bool {
	for _, p := range d.Projects {
		if p.ParentID != nil && *p.ParentID == folderID {
			return false
		}
	}
	return true
}

// IsDescendantOf reports whether itemID is ancestorID or sits inside it.
func (d *ProjectsData) IsDescendantOf(itemID, ancestorID string) bool {
	current := &itemID
	for current != nil {
		if *current == ancestorID {
			return true
		}
		p := d.FindProject(*current)
		if p == nil {
			break
		}
		current = p.ParentID
	}
	return false
}

// MaxSubtreeDepth is how deep the item's descendants go.
func (d *ProjectsData) MaxSubtreeDepth(itemID string) uint32 {
	depth := uint32(0)
	for _, p := range d.Projects {
		if p.ParentID != nil && *p.ParentID == itemID {
			depth = max(depth, 1+d.MaxSubtreeDepth(p.ID))
		}
	}
	return depth
}

// WouldExceedMaxDepth reports whether moving the item under newParentID ("" =
// root) would exceed 3 levels of folders.
func (d *ProjectsData) WouldExceedMaxDepth(itemID, newParentID string) bool {
	parentDepth := uint32(0)
	if newParentID != "" {
		parentDepth = d.NestingLevel(newParentID) + 1
	}
	return parentDepth+d.MaxSubtreeDepth(itemID) > 3
}

// NextOrder is the order value for a new item at the given level ("" = root).
func (d *ProjectsData) NextOrder(parentID string) uint32 {
	children := d.Children(parentID)
	if len(children) == 0 {
		return 0
	}
	highest := uint32(0)
	for _, c := range children {
		highest = max(highest, c.Order)
	}
	return highest + 1
}

// FolderNameExists reports whether a folder with this name (ignoring ASCII
// case) exists at the level, other than excludeID.
func (d *ProjectsData) FolderNameExists(name, parentID, excludeID string) bool {
	for _, p := range d.Children(parentID) {
		if p.IsFolder && asciiLower(p.Name) == asciiLower(name) && (excludeID == "" || p.ID != excludeID) {
			return true
		}
	}
	return false
}

// =============================================================================
// Worktree lifecycle events
// =============================================================================

// WorktreeCreatingEvent is emitted as "worktree:creating" when background creation starts.
type WorktreeCreatingEvent struct {
	ID                  string          `json:"id"`
	ProjectID           string          `json:"projectId"`
	Name                string          `json:"name"`
	Path                string          `json:"path"`
	Branch              string          `json:"branch"`
	PRNumber            *uint64         `json:"prNumber"`
	IssueNumber         *uint64         `json:"issueNumber"`
	SecurityAlertNumber *uint64         `json:"securityAlertNumber"`
	AdvisoryGHSAID      *string         `json:"advisoryGhsaId"`
	Origin              *WorktreeOrigin `json:"origin"`
	AutoOpenInJean      bool            `json:"autoOpenInJean"`
}

// WorktreeCreatedEvent is emitted as "worktree:created".
type WorktreeCreatedEvent struct {
	Worktree       Worktree `json:"worktree"`
	AutoOpenInJean bool     `json:"autoOpenInJean"`
}

// WorktreeSetupCompleteEvent is emitted when the setup script finishes.
type WorktreeSetupCompleteEvent struct {
	ID           string `json:"id"`
	ProjectID    string `json:"project_id"`
	SetupOutput  string `json:"setup_output"`
	SetupScript  string `json:"setup_script"`
	SetupSuccess bool   `json:"setup_success"`
}

// WorktreeCreateErrorEvent is emitted when worktree creation fails.
type WorktreeCreateErrorEvent struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Error     string `json:"error"`
}

// WorktreeDeletingEvent is emitted when background deletion starts.
type WorktreeDeletingEvent struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
}

// WorktreeDeletedEvent is emitted as "worktree:deleted".
type WorktreeDeletedEvent struct {
	ID             string  `json:"id"`
	ProjectID      string  `json:"project_id"`
	TeardownOutput *string `json:"teardown_output,omitempty"`
}

// WorktreeDeleteErrorEvent is emitted when worktree deletion fails.
type WorktreeDeleteErrorEvent struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Error     string `json:"error"`
}

// WorktreePermanentlyDeletedEvent is emitted when a worktree is permanently deleted.
type WorktreePermanentlyDeletedEvent struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
}

// WorktreePathExistsEvent is emitted when the worktree path already exists.
// The *Context fields carry the GitHub issue contexts verbatim (nil encodes
// null).
type WorktreePathExistsEvent struct {
	ID              string          `json:"id"`
	ProjectID       string          `json:"project_id"`
	Path            string          `json:"path"`
	SuggestedName   string          `json:"suggested_name"`
	IssueContext    json.RawMessage `json:"issue_context"`
	PRContext       json.RawMessage `json:"pr_context"`
	SecurityContext json.RawMessage `json:"security_context"`
	AdvisoryContext json.RawMessage `json:"advisory_context"`
	Origin          *WorktreeOrigin `json:"origin"`
}

// WorktreeBranchExistsEvent is emitted when the branch already exists.
type WorktreeBranchExistsEvent struct {
	ID              string          `json:"id"`
	ProjectID       string          `json:"project_id"`
	Branch          string          `json:"branch"`
	SuggestedName   string          `json:"suggested_name"`
	IssueContext    json.RawMessage `json:"issue_context"`
	PRContext       json.RawMessage `json:"pr_context"`
	SecurityContext json.RawMessage `json:"security_context"`
	AdvisoryContext json.RawMessage `json:"advisory_context"`
	OrbitContext    json.RawMessage `json:"orbit_context"`
	Origin          *WorktreeOrigin `json:"origin"`
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
