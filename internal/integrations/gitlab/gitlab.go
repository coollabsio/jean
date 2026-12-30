package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// GitLab issues and merge requests through `glab api` (raw REST, whose field
// names are stable across
// glab versions). These are not commands: the GitHub issue / PR commands call
// them when a project resolves to GitLab, and results map into the
// integrations/github types so the UI is provider-agnostic.

// defaultLabelColor is the color for labels from list endpoints, which carry
// names only. Bare hex like GitHub's; the frontend adds '#'.
const defaultLabelColor = "8b949e"

// Raw GitLab REST shapes.

type glAuthor struct {
	Username string `json:"username"`
}

type glIssue struct {
	IID         uint32    `json:"iid"`
	Title       string    `json:"title"`
	Description *string   `json:"description"`
	State       string    `json:"state"`
	Labels      []string  `json:"labels"`
	CreatedAt   string    `json:"created_at"`
	Author      *glAuthor `json:"author"`
	WebURL      string    `json:"web_url"`
}

type glMR struct {
	IID             uint32    `json:"iid"`
	Title           string    `json:"title"`
	Description     *string   `json:"description"`
	State           string    `json:"state"`
	SourceBranch    string    `json:"source_branch"`
	TargetBranch    string    `json:"target_branch"`
	SourceProjectID *uint32   `json:"source_project_id"`
	TargetProjectID *uint32   `json:"target_project_id"`
	Draft           bool      `json:"draft"`
	WorkInProgress  bool      `json:"work_in_progress"`
	CreatedAt       string    `json:"created_at"`
	Author          *glAuthor `json:"author"`
	Labels          []string  `json:"labels"`
	WebURL          string    `json:"web_url"`
}

type glProjectClone struct {
	PathWithNamespace string `json:"path_with_namespace"`
	HTTPURLToRepo     string `json:"http_url_to_repo"`
	SSHURLToRepo      string `json:"ssh_url_to_repo"`
}

type glNote struct {
	Body      string          `json:"body"`
	Author    *glAuthor       `json:"author"`
	CreatedAt string          `json:"created_at"`
	System    bool            `json:"system"`
	Resolved  bool            `json:"resolved"`
	Position  *glNotePosition `json:"position"`
}

type glDiscussion struct {
	Notes []glNote `json:"notes"`
}

// glNotePosition is the diff position of an inline note.
type glNotePosition struct {
	NewPath *string `json:"new_path"`
	OldPath *string `json:"old_path"`
	NewLine *uint32 `json:"new_line"`
	OldLine *uint32 `json:"old_line"`
}

type glLabel struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type glIssueStatistics struct {
	Statistics struct {
		Counts struct {
			All    uint32 `json:"all"`
			Closed uint32 `json:"closed"`
			Opened uint32 `json:"opened"`
		} `json:"counts"`
	} `json:"statistics"`
}

// Mappers to the github types. They return empty, never nil, slices so lists
// encode as [], not null.

// mapState maps GitLab's lowercase states to the uppercase form the frontend
// compares against.
func mapState(glState string) string {
	switch glState {
	case "opened":
		return "OPEN"
	case "closed":
		return "CLOSED"
	case "merged":
		return "MERGED"
	case "locked":
		return "LOCKED"
	}
	return glState
}

func mapAuthor(a *glAuthor) github.Author {
	if a == nil || a.Username == "" {
		return github.Author{Login: "unknown"}
	}
	return github.Author{Login: a.Username}
}

func mapLabels(names []string) []github.Label {
	labels := make([]github.Label, 0, len(names))
	for _, name := range names {
		labels = append(labels, github.Label{Name: name, Color: defaultLabelColor})
	}
	return labels
}

func mapNotesToComments(notes []glNote) []github.Comment {
	comments := []github.Comment{}
	for _, n := range notes {
		if n.System || strings.TrimSpace(n.Body) == "" {
			continue
		}
		comments = append(comments, github.Comment{Body: n.Body, Author: mapAuthor(n.Author), CreatedAt: n.CreatedAt})
	}
	return comments
}

func issueToGitHub(i glIssue) github.Issue {
	return github.Issue{
		Number:    i.IID,
		Title:     i.Title,
		Body:      i.Description,
		State:     mapState(i.State),
		Labels:    mapLabels(i.Labels),
		CreatedAt: i.CreatedAt,
		Author:    mapAuthor(i.Author),
	}
}

func mrToGitHub(m glMR) github.PullRequest {
	return github.PullRequest{
		Number:      m.IID,
		Title:       m.Title,
		Body:        m.Description,
		State:       mapState(m.State),
		HeadRefName: m.SourceBranch,
		BaseRefName: m.TargetBranch,
		IsDraft:     m.Draft || m.WorkInProgress,
		CreatedAt:   m.CreatedAt,
		Author:      mapAuthor(m.Author),
		Labels:      mapLabels(m.Labels),
	}
}

func mapAll[T, U any](in []T, f func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, f(v))
	}
	return out
}

// issueStateParam is the GitLab `state` query value for issues, "" for all.
func issueStateParam(state string) string {
	switch state {
	case "closed":
		return "closed"
	case "all":
		return ""
	}
	return "opened"
}

// mrStateParam is the GitLab `state` query value for merge requests, "" for
// all.
func mrStateParam(state string) string {
	switch state {
	case "closed", "merged":
		return state
	case "all":
		return ""
	}
	return "opened"
}

func stateOrOpen(state *string) string {
	if state == nil {
		return "open"
	}
	return *state
}

// getJSON runs a GET and decodes stdout into T. A decode error is prefixed
// "Failed to parse <what>" (as in "Failed to parse glab issues").
func getJSON[T any](ctx context.Context, rt *core.Runtime, projectPath, endpoint, what string) (T, error) {
	var v T
	stdout, err := glabAPI(ctx, rt, projectPath, "GET", endpoint)
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		return v, fmt.Errorf("Failed to parse %s: %w", what, err)
	}
	return v, nil
}

// fetchIssueTotalCount reads the repo-wide issue total from
// issues_statistics, the analogue of GitHub's search total_count. ok is false
// when the endpoint is unavailable (older GitLab, restricted token).
func fetchIssueTotalCount(ctx context.Context, rt *core.Runtime, projectPath, enc, state string) (uint32, bool) {
	s, err := getJSON[glIssueStatistics](ctx, rt, projectPath, "projects/"+enc+"/issues_statistics", "issue statistics")
	if err != nil {
		return 0, false
	}
	counts := s.Statistics.Counts
	switch state {
	case "closed":
		return counts.Closed, true
	case "all":
		return counts.All, true
	}
	return counts.Opened, true
}

// ListIssues lists up to 100 issues, newest first. state is "open" (nil),
// "closed", or "all". TotalCount is the repo-wide total when GitLab reports
// it, else the page length.
func ListIssues(ctx context.Context, rt *core.Runtime, projectPath string, state *string) (github.IssueListResult, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return github.IssueListResult{}, err
	}
	st := stateOrOpen(state)
	endpoint := "projects/" + enc + "/issues?per_page=100&order_by=created_at&sort=desc"
	if s := issueStateParam(st); s != "" {
		endpoint += "&state=" + s
	}
	raw, err := getJSON[[]glIssue](ctx, rt, projectPath, endpoint, "glab issues")
	if err != nil {
		return github.IssueListResult{}, err
	}
	issues := mapAll(raw, issueToGitHub)
	total, ok := fetchIssueTotalCount(ctx, rt, projectPath, enc, st)
	if !ok {
		total = uint32(len(issues))
	}
	return github.IssueListResult{Issues: issues, TotalCount: total}, nil
}

// GetIssueByNumber fetches one issue by iid.
func GetIssueByNumber(ctx context.Context, rt *core.Runtime, projectPath string, issueNumber uint32) (github.Issue, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return github.Issue{}, err
	}
	raw, err := getJSON[glIssue](ctx, rt, projectPath, fmt.Sprintf("projects/%s/issues/%d", enc, issueNumber), "glab issue")
	if err != nil {
		return github.Issue{}, err
	}
	return issueToGitHub(raw), nil
}

// GetIssueDetail fetches an issue and its non-system notes as comments.
func GetIssueDetail(ctx context.Context, rt *core.Runtime, projectPath string, issueNumber uint32) (github.IssueDetail, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return github.IssueDetail{}, err
	}
	raw, err := getJSON[glIssue](ctx, rt, projectPath, fmt.Sprintf("projects/%s/issues/%d", enc, issueNumber), "glab issue")
	if err != nil {
		return github.IssueDetail{}, err
	}
	return github.IssueDetail{
		Number:    raw.IID,
		Title:     raw.Title,
		Body:      raw.Description,
		State:     mapState(raw.State),
		Labels:    mapLabels(raw.Labels),
		CreatedAt: raw.CreatedAt,
		Author:    mapAuthor(raw.Author),
		URL:       raw.WebURL,
		Comments:  loadNotes(ctx, rt, projectPath, enc, "issues", issueNumber),
	}, nil
}

// SearchIssues runs GitLab's issue search for query.
func SearchIssues(ctx context.Context, rt *core.Runtime, projectPath, query string) ([]github.Issue, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	raw, err := getJSON[[]glIssue](ctx, rt, projectPath, "projects/"+enc+"/issues?per_page=100&search="+pctEncode(query), "glab issues")
	if err != nil {
		return nil, err
	}
	return mapAll(raw, issueToGitHub), nil
}

// ListLabels lists the project's labels sorted by lowercase name.
func ListLabels(ctx context.Context, rt *core.Runtime, projectPath string) ([]github.Label, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	raw, err := getJSON[[]glLabel](ctx, rt, projectPath, "projects/"+enc+"/labels?per_page=100", "glab labels")
	if err != nil {
		return nil, err
	}
	labels := mapAll(raw, func(l glLabel) github.Label {
		color := defaultLabelColor
		if l.Color != "" {
			color = strings.TrimLeft(l.Color, "#")
		}
		return github.Label{Name: l.Name, Color: color}
	})
	slices.SortStableFunc(labels, func(a, b github.Label) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return labels, nil
}

// ListMRs lists up to 100 merge requests, newest first. state is "open"
// (nil), "closed", "merged", or "all".
func ListMRs(ctx context.Context, rt *core.Runtime, projectPath string, state *string) ([]github.PullRequest, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	endpoint := "projects/" + enc + "/merge_requests?per_page=100&order_by=created_at&sort=desc"
	if s := mrStateParam(stateOrOpen(state)); s != "" {
		endpoint += "&state=" + s
	}
	raw, err := getJSON[[]glMR](ctx, rt, projectPath, endpoint, "glab MRs")
	if err != nil {
		return nil, err
	}
	return mapAll(raw, mrToGitHub), nil
}

// GetMRByNumber fetches one merge request by iid.
func GetMRByNumber(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) (github.PullRequest, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return github.PullRequest{}, err
	}
	raw, err := getJSON[glMR](ctx, rt, projectPath, mrEndpoint(enc, mrNumber), "glab MR")
	if err != nil {
		return github.PullRequest{}, err
	}
	return mrToGitHub(raw), nil
}

// GetMRDetail fetches a merge request and its non-system notes as comments.
// GitLab approvals do not map onto GitHub reviews, so reviews, diff stats,
// review decision, review requests, and checks stay empty.
func GetMRDetail(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) (github.PullRequestDetail, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return github.PullRequestDetail{}, err
	}
	raw, err := getJSON[glMR](ctx, rt, projectPath, mrEndpoint(enc, mrNumber), "glab MR")
	if err != nil {
		return github.PullRequestDetail{}, err
	}
	return github.PullRequestDetail{
		Number:            raw.IID,
		Title:             raw.Title,
		Body:              raw.Description,
		State:             mapState(raw.State),
		HeadRefName:       raw.SourceBranch,
		BaseRefName:       raw.TargetBranch,
		IsDraft:           raw.Draft || raw.WorkInProgress,
		CreatedAt:         raw.CreatedAt,
		Author:            mapAuthor(raw.Author),
		URL:               raw.WebURL,
		Labels:            mapLabels(raw.Labels),
		Comments:          loadNotes(ctx, rt, projectPath, enc, "merge_requests", mrNumber),
		Reviews:           []github.Review{},
		ReviewRequests:    []github.ReviewRequest{},
		StatusCheckRollup: []github.StatusCheck{},
	}, nil
}

// SearchMRs runs GitLab's merge request search for query.
func SearchMRs(ctx context.Context, rt *core.Runtime, projectPath, query string) ([]github.PullRequest, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	raw, err := getJSON[[]glMR](ctx, rt, projectPath, "projects/"+enc+"/merge_requests?per_page=100&search="+pctEncode(query), "glab MRs")
	if err != nil {
		return nil, err
	}
	return mapAll(raw, mrToGitHub), nil
}

func mrEndpoint(enc string, mrNumber uint32) string {
	return fmt.Sprintf("projects/%s/merge_requests/%d", enc, mrNumber)
}

// loadNotes fetches the non-system notes of an issue or merge request (kind
// "issues" or "merge_requests"). Failures log and return no comments, so they
// never block showing the item.
func loadNotes(ctx context.Context, rt *core.Runtime, projectPath, enc, kind string, iid uint32) []github.Comment {
	endpoint := fmt.Sprintf("projects/%s/%s/%d/notes?per_page=100&sort=asc&order_by=created_at", enc, kind, iid)
	stdout, err := glabAPI(ctx, rt, projectPath, "GET", endpoint)
	if err != nil {
		log.Printf("Failed to fetch glab notes for %s %d: %v", kind, iid, err)
		return []github.Comment{}
	}
	var notes []glNote
	if err := json.Unmarshal([]byte(stdout), &notes); err != nil {
		log.Printf("Failed to parse glab notes for %s %d: %v", kind, iid, err)
		return []github.Comment{}
	}
	return mapNotesToComments(notes)
}

// Merge-request write path (create / merge / detect). MRBrief and CreatedMR
// name the returned fields.

// MRBrief is a merge request's iid, web URL, and title.
type MRBrief struct {
	Number uint32
	URL    string
	Title  string
}

// CreatedMR is the iid and web URL of a new merge request.
type CreatedMR struct {
	Number uint32
	URL    string
}

// ViewOpenMRForBranch finds the newest open merge request whose source branch
// is branch, or nil when there is none.
func ViewOpenMRForBranch(ctx context.Context, rt *core.Runtime, projectPath, branch string) (*MRBrief, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	// Newest first, so the pick is deterministic when several open MRs share
	// the branch.
	endpoint := "projects/" + enc + "/merge_requests?state=opened&source_branch=" + pctEncode(branch) +
		"&order_by=updated_at&sort=desc&per_page=1"
	raw, err := getJSON[[]glMR](ctx, rt, projectPath, endpoint, "glab MRs")
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || raw[0].WebURL == "" {
		return nil, nil
	}
	return &MRBrief{Number: raw[0].IID, URL: raw[0].WebURL, Title: raw[0].Title}, nil
}

// GetMRBrief fetches a merge request's iid, web URL, and title.
func GetMRBrief(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) (MRBrief, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return MRBrief{}, err
	}
	m, err := getJSON[glMR](ctx, rt, projectPath, mrEndpoint(enc, mrNumber), "glab MR")
	if err != nil {
		return MRBrief{}, err
	}
	if m.WebURL == "" {
		return MRBrief{}, fmt.Errorf("MR !%d did not return a valid URL", mrNumber)
	}
	return MRBrief{Number: m.IID, URL: m.WebURL, Title: m.Title}, nil
}

// GetMRHead returns an MR's source branch and, for a fork MR, the source
// project's clone URLs.
func GetMRHead(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) (github.PRHead, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return github.PRHead{}, err
	}
	m, err := getJSON[glMR](ctx, rt, projectPath, mrEndpoint(enc, mrNumber), "glab MR")
	if err != nil {
		return github.PRHead{}, err
	}
	if m.SourceBranch == "" {
		return github.PRHead{}, fmt.Errorf("MR !%d did not return a source branch", mrNumber)
	}
	head := github.PRHead{Branch: m.SourceBranch}
	if m.SourceProjectID == nil || m.TargetProjectID == nil {
		return github.PRHead{}, fmt.Errorf("Fork repository for MR !%d is not available (it may have been deleted)", mrNumber)
	}
	if *m.SourceProjectID == *m.TargetProjectID {
		return head, nil
	}
	head.IsFork = true
	project, err := getJSON[glProjectClone](ctx, rt, projectPath,
		"projects/"+strconv.FormatUint(uint64(*m.SourceProjectID), 10), "glab fork project")
	if err != nil {
		return github.PRHead{}, fmt.Errorf("Fork repository for MR !%d is not available: %w", mrNumber, err)
	}
	if project.HTTPURLToRepo == "" && project.SSHURLToRepo == "" {
		return github.PRHead{}, fmt.Errorf("Fork repository for MR !%d is not available (it may have been deleted)", mrNumber)
	}
	head.Owner, head.Repo = splitProjectPath(project.PathWithNamespace)
	if head.Owner == "" || head.Repo == "" {
		head.Owner, head.Repo = splitProjectPathFromURL(project.HTTPURLToRepo)
	}
	if head.Owner == "" || head.Repo == "" {
		head.Owner, head.Repo = splitProjectPathFromURL(project.SSHURLToRepo)
	}
	if head.Owner == "" || head.Repo == "" {
		return github.PRHead{}, fmt.Errorf("Fork repository for MR !%d did not return a project path", mrNumber)
	}
	head.HTTPSURL = project.HTTPURLToRepo
	head.SSHURL = project.SSHURLToRepo
	return head, nil
}

func splitProjectPath(path string) (owner, repo string) {
	path = strings.Trim(strings.TrimSpace(path), "/")
	i := strings.LastIndex(path, "/")
	if i <= 0 || i == len(path)-1 {
		return "", ""
	}
	return path[:i], path[i+1:]
}

func splitProjectPathFromURL(raw string) (owner, repo string) {
	path, ok := projects.ExtractRepoPath(raw)
	if !ok {
		return "", ""
	}
	return splitProjectPath(path)
}

// AddComment posts a note on an issue ("issue") or merge request ("pr").
func AddComment(ctx context.Context, rt *core.Runtime, projectPath, kind string, number uint32, body string) error {
	var kindPath string
	switch kind {
	case "issue":
		kindPath = "issues"
	case "pr":
		kindPath = "merge_requests"
	default:
		return fmt.Errorf("Cannot comment on item type '%s'", kind)
	}
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("projects/%s/%s/%d/notes", enc, kindPath, number)
	_, err = glabAPIJSON(ctx, rt, projectPath, "POST", endpoint, map[string]string{"body": body})
	return err
}

// CreateMR opens a merge request. Params go in the POST body, not the URL.
func CreateMR(ctx context.Context, rt *core.Runtime, projectPath, sourceBranch, targetBranch, title, body string) (CreatedMR, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return CreatedMR{}, err
	}
	stdout, err := glabAPI(ctx, rt, projectPath, "POST", "projects/"+enc+"/merge_requests",
		field{"source_branch", sourceBranch},
		field{"target_branch", targetBranch},
		field{"title", title},
		field{"description", body},
	)
	if err != nil {
		return CreatedMR{}, err
	}
	var m glMR
	if err := json.Unmarshal([]byte(stdout), &m); err != nil {
		return CreatedMR{}, fmt.Errorf("Failed to parse created MR: %w", err)
	}
	return CreatedMR{Number: m.IID, URL: m.WebURL}, nil
}

// resolveSquashFromOption reads squash_option (never | default_off |
// default_on | always): squash whenever the project allows it.
func resolveSquashFromOption(opt *string) bool {
	if opt == nil {
		return false
	}
	switch *opt {
	case "always", "default_on", "default_off":
		return true
	}
	return false
}

// mergeBlockedReason turns an MR's state, draft flag, and
// detailed_merge_status into an actionable error, or "" when it looks
// mergeable.
func mergeBlockedReason(state string, isDraft bool, mergeStatus *string) string {
	if state != "opened" {
		return fmt.Sprintf("Merge request is not open (state: %s)", state)
	}
	if isDraft {
		return "Merge request is a draft; mark it ready before merging"
	}
	if mergeStatus == nil {
		return ""
	}
	switch *mergeStatus {
	case "conflict", "broken_status", "cannot_be_merged", "cannot_be_merged_recheck":
		return "Merge request has conflicts that must be resolved first"
	case "discussions_not_resolved":
		return "Merge request has unresolved threads that must be resolved first"
	case "ci_must_pass", "ci_still_running":
		return "Merge request pipeline must succeed before merging"
	case "not_approved":
		return "Merge request needs required approvals before merging"
	case "draft_status":
		return "Merge request is a draft; mark it ready before merging"
	}
	return ""
}

// mapMergeError maps a raw glab merge failure (405/409/422) to an actionable
// message; other errors pass through.
func mapMergeError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "405"):
		return errors.New("Merge request is not mergeable (draft, closed, or already merged)")
	case strings.Contains(msg, "409"):
		return errors.New("Merge request changed on the server; refresh and try again")
	case strings.Contains(msg, "422"):
		return errors.New("Merge request cannot be merged (unresolved threads or pipeline must succeed)")
	}
	return err
}

// resolveMRMergeOptions reads the project's merge defaults, falling back to
// no squash and keeping the source branch when they cannot be read.
func resolveMRMergeOptions(ctx context.Context, rt *core.Runtime, projectPath, enc string) (squash, removeSourceBranch bool) {
	s, err := getJSON[struct {
		SquashOption                 *string `json:"squash_option"`
		RemoveSourceBranchAfterMerge *bool   `json:"remove_source_branch_after_merge"`
	}](ctx, rt, projectPath, "projects/"+enc, "project merge settings")
	if err != nil {
		return false, false
	}
	return resolveSquashFromOption(s.SquashOption), s.RemoveSourceBranchAfterMerge != nil && *s.RemoveSourceBranchAfterMerge
}

// GetMRReviewComments maps the diff notes of a merge request's discussions
// onto GitHub's review-comment shape. System notes and notes without a diff
// position are skipped.
func GetMRReviewComments(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) ([]github.ReviewComment, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	discussions, err := getJSON[[]glDiscussion](ctx, rt, projectPath, mrEndpoint(enc, mrNumber)+"/discussions?per_page=100", "glab MR discussions")
	if err != nil {
		return nil, err
	}
	out := []github.ReviewComment{}
	for _, d := range discussions {
		// A resolved thread means every diff note in it is resolved.
		resolved := slices.ContainsFunc(d.Notes, func(n glNote) bool { return n.Resolved })
		for _, note := range d.Notes {
			if note.System || note.Position == nil {
				continue
			}
			pos := note.Position
			path := ""
			if pos.NewPath != nil {
				path = *pos.NewPath
			} else if pos.OldPath != nil {
				path = *pos.OldPath
			}
			line := pos.NewLine
			if line == nil {
				line = pos.OldLine
			}
			out = append(out, github.ReviewComment{
				Author:     mapAuthor(note.Author),
				Body:       note.Body,
				CreatedAt:  note.CreatedAt,
				Path:       path,
				Line:       line,
				IsResolved: note.Resolved || resolved,
			})
		}
	}
	return out, nil
}

// OpenMRWeb pushes the current branch, then opens GitLab's new merge request
// page via `glab mr create --fill --web` (the `gh pr create --web`
// counterpart). A blank baseBranch keeps glab's default target. Returns glab's
// trimmed stdout.
func OpenMRWeb(ctx context.Context, rt *core.Runtime, projectPath string, draft bool, baseBranch string) (string, error) {
	// Push first so the MR has a source; a failed push is left to glab.
	_, _ = run(ctx, platform.WSLAwareCommand("git", projectPath, "push", "-u", "origin", "HEAD"))

	args := []string{"mr", "create", "--fill", "--web"}
	if strings.TrimSpace(baseBranch) != "" {
		args = append(args, "--target-branch", baseBranch)
	}
	if draft {
		args = append(args, "--draft")
	}
	out, err := runGlab(ctx, rt, projectPath, args...)
	if err != nil {
		return "", fmt.Errorf("Failed to run glab mr create: %w", err)
	}
	if !out.ok {
		if isGlabAuthError(out.stderr) {
			return "", errNotAuthenticated
		}
		return "", fmt.Errorf("Failed to open merge request: %s", out.stderr)
	}
	return strings.TrimSpace(out.stdout), nil
}

// GetMRDiff returns a merge request's unified diff via `glab mr diff`. A
// failed diff returns "" (parity with the `gh pr diff` path).
func GetMRDiff(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) (string, error) {
	out, err := runGlab(ctx, rt, projectPath, "mr", "diff", strconv.FormatUint(uint64(mrNumber), 10))
	if err != nil {
		return "", fmt.Errorf("Failed to run glab mr diff: %w", err)
	}
	if !out.ok {
		log.Printf("glab mr diff failed: %s", out.stderr)
		return "", nil
	}
	return out.stdout, nil
}

// MergeMR merges (accepts) a merge request. It rejects drafts, conflicts,
// unresolved threads, and pending pipelines up front, and applies the
// project's squash and delete-source-branch defaults.
func MergeMR(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) error {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return err
	}
	status, err := FetchMRStatusRaw(ctx, rt, projectPath, mrNumber)
	if err != nil {
		return err
	}
	if reason := mergeBlockedReason(status.State, status.IsDraft, status.MergeStatus); reason != "" {
		return errors.New(reason)
	}
	squash, removeSourceBranch := resolveMRMergeOptions(ctx, rt, projectPath, enc)
	fields := []field{
		{"squash", strconv.FormatBool(squash)},
		{"should_remove_source_branch", strconv.FormatBool(removeSourceBranch)},
	}
	// Some instances (self-hosted 19.x) reject the merge with "SHA must be
	// provided" unless the head SHA is passed; elsewhere it is a harmless check.
	if status.SHA != nil {
		fields = append(fields, field{"sha", *status.SHA})
	}
	if _, err := glabAPI(ctx, rt, projectPath, "PUT", mrEndpoint(enc, mrNumber)+"/merge", fields...); err != nil {
		return mapMergeError(err)
	}
	return nil
}

// MRStatusRaw is the merge request status that PR status polling builds a
// PRStatus from.
type MRStatusRaw struct {
	State          string
	IsDraft        bool
	PipelineStatus *string
	MergeStatus    *string
	// SHA is the head commit, required as the merge `sha` param on instances
	// that enforce it; nil when the API omits it.
	SHA *string
	// TargetBranch maps onto PrStatus.base_branch.
	TargetBranch string
}

type glPipeline struct {
	Status *string `json:"status"`
}

type glMRStatus struct {
	State               string      `json:"state"`
	Draft               bool        `json:"draft"`
	WorkInProgress      bool        `json:"work_in_progress"`
	MergeStatus         *string     `json:"merge_status"`
	DetailedMergeStatus *string     `json:"detailed_merge_status"`
	Pipeline            *glPipeline `json:"pipeline"`
	HeadPipeline        *glPipeline `json:"head_pipeline"`
	SHA                 *string     `json:"sha"`
	DiffRefs            *struct {
		HeadSHA *string `json:"head_sha"`
	} `json:"diff_refs"`
	TargetBranch string `json:"target_branch"`
}

// pickHeadSHA prefers the top-level sha and falls back to diff_refs.head_sha;
// instances vary in which they fill. Empty values count as missing.
func pickHeadSHA(topSHA, diffRefsHead *string) *string {
	for _, sha := range []*string{topSHA, diffRefsHead} {
		if sha != nil && *sha != "" {
			return sha
		}
	}
	return nil
}

func (m glMRStatus) headSHA() *string {
	var diffRefsHead *string
	if m.DiffRefs != nil {
		diffRefsHead = m.DiffRefs.HeadSHA
	}
	return pickHeadSHA(m.SHA, diffRefsHead)
}

// FetchMRStatusRaw fetches a merge request's pipeline and mergeability
// signals for status polling.
func FetchMRStatusRaw(ctx context.Context, rt *core.Runtime, projectPath string, mrNumber uint32) (MRStatusRaw, error) {
	enc, err := projectPathEncoded(ctx, projectPath)
	if err != nil {
		return MRStatusRaw{}, err
	}
	m, err := getJSON[glMRStatus](ctx, rt, projectPath, mrEndpoint(enc, mrNumber), "MR status")
	if err != nil {
		return MRStatusRaw{}, err
	}
	// head_pipeline is richer than the deprecated pipeline; on modern GitLab
	// detailed_merge_status supersedes merge_status.
	var pipelineStatus *string
	if m.HeadPipeline != nil {
		pipelineStatus = m.HeadPipeline.Status
	}
	if pipelineStatus == nil && m.Pipeline != nil {
		pipelineStatus = m.Pipeline.Status
	}
	mergeStatus := m.DetailedMergeStatus
	if mergeStatus == nil {
		mergeStatus = m.MergeStatus
	}
	return MRStatusRaw{
		State:          m.State,
		IsDraft:        m.Draft || m.WorkInProgress,
		PipelineStatus: pipelineStatus,
		MergeStatus:    mergeStatus,
		SHA:            m.headSHA(),
		TargetBranch:   m.TargetBranch,
	}, nil
}
