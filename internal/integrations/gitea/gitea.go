package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// forge is the github.Forge of Gitea, Forgejo, and Codeberg projects. It
// speaks the Gitea REST API through `tea api` and maps the results onto the
// integrations/github types.
type forge struct{}

var _ github.Forge = forge{}

func init() { github.SetForge(projects.ProviderGitea, forge{}) }

func (forge) Provider() projects.GitProvider { return projects.ProviderGitea }

// pageLimit is the page size asked for. Servers cap it at their
// [api] MAX_RESPONSE_ITEMS (50 by default).
const pageLimit = 100

// defaultLabelColor is GitHub's grey, for labels without a color.
const defaultLabelColor = "8b949e"

// Raw Gitea REST shapes.

type gtUser struct {
	Login string `json:"login"`
}

type gtLabel struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type gtIssue struct {
	Number      uint32    `json:"number"`
	Title       string    `json:"title"`
	Body        *string   `json:"body"`
	State       string    `json:"state"`
	Labels      []gtLabel `json:"labels"`
	CreatedAt   string    `json:"created_at"`
	User        *gtUser   `json:"user"`
	HTMLURL     string    `json:"html_url"`
	PullRequest *struct {
		Merged bool `json:"merged"`
		Draft  bool `json:"draft"`
	} `json:"pull_request"`
}

type gtBranch struct {
	Ref    string     `json:"ref"`
	SHA    string     `json:"sha"`
	RepoID int64      `json:"repo_id"`
	Repo   *gtRepoRef `json:"repo"`
}

type gtRepoRef struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	FullName string  `json:"full_name"`
	Owner    *gtUser `json:"owner"`
	CloneURL string  `json:"clone_url"`
	SSHURL   string  `json:"ssh_url"`
}

type gtPull struct {
	Number             uint32    `json:"number"`
	Title              string    `json:"title"`
	Body               *string   `json:"body"`
	State              string    `json:"state"`
	Draft              bool      `json:"draft"`
	Merged             bool      `json:"merged"`
	Mergeable          bool      `json:"mergeable"`
	Head               gtBranch  `json:"head"`
	Base               gtBranch  `json:"base"`
	CreatedAt          string    `json:"created_at"`
	User               *gtUser   `json:"user"`
	Labels             []gtLabel `json:"labels"`
	HTMLURL            string    `json:"html_url"`
	Additions          uint32    `json:"additions"`
	Deletions          uint32    `json:"deletions"`
	RequestedReviewers []gtUser  `json:"requested_reviewers"`
}

type gtComment struct {
	Body      string  `json:"body"`
	User      *gtUser `json:"user"`
	CreatedAt string  `json:"created_at"`
}

type gtReview struct {
	ID            int64   `json:"id"`
	User          *gtUser `json:"user"`
	State         string  `json:"state"`
	Body          string  `json:"body"`
	SubmittedAt   *string `json:"submitted_at"`
	CommentsCount int     `json:"comments_count"`
	Dismissed     bool    `json:"dismissed"`
}

type gtReviewComment struct {
	Body             string  `json:"body"`
	User             *gtUser `json:"user"`
	CreatedAt        string  `json:"created_at"`
	Path             string  `json:"path"`
	Position         uint32  `json:"position"`
	OriginalPosition uint32  `json:"original_position"`
	DiffHunk         string  `json:"diff_hunk"`
	Resolver         *gtUser `json:"resolver"`
}

type gtRepo struct {
	HTMLURL                       string `json:"html_url"`
	DefaultBranch                 string `json:"default_branch"`
	DefaultMergeStyle             string `json:"default_merge_style"`
	AllowMergeCommits             bool   `json:"allow_merge_commits"`
	AllowRebase                   bool   `json:"allow_rebase"`
	AllowRebaseExplicit           bool   `json:"allow_rebase_explicit"`
	AllowSquashMerge              bool   `json:"allow_squash_merge"`
	AllowFastForwardOnlyMerge     bool   `json:"allow_fast_forward_only_merge"`
	DefaultDeleteBranchAfterMerge bool   `json:"default_delete_branch_after_merge"`
}

// Mappers. They return empty, never nil, slices so lists encode as [].

func mapAuthor(u *gtUser) github.Author {
	if u == nil || u.Login == "" {
		return github.Author{Login: "unknown"}
	}
	return github.Author{Login: u.Login}
}

func mapLabels(labels []gtLabel) []github.Label {
	out := make([]github.Label, 0, len(labels))
	for _, l := range labels {
		color := strings.TrimLeft(l.Color, "#")
		if color == "" {
			color = defaultLabelColor
		}
		out = append(out, github.Label{Name: l.Name, Color: color})
	}
	return out
}

func mapAll[T, U any](in []T, f func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, f(v))
	}
	return out
}

// isWIPTitle matches Gitea's default work-in-progress prefixes, which make a
// PR a draft on servers without the draft field.
func isWIPTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	return strings.HasPrefix(lower, "wip:") || strings.HasPrefix(lower, "[wip]")
}

// itemState is the uppercase state the frontend compares against.
func itemState(state string, merged bool) string {
	if merged {
		return "MERGED"
	}
	return strings.ToUpper(state)
}

func issueToGitHub(i gtIssue) github.Issue {
	return github.Issue{
		Number: i.Number, Title: i.Title, Body: i.Body, State: itemState(i.State, false),
		Labels: mapLabels(i.Labels), CreatedAt: i.CreatedAt, Author: mapAuthor(i.User),
	}
}

func pullToGitHub(p gtPull) github.PullRequest {
	return github.PullRequest{
		Number: p.Number, Title: p.Title, Body: p.Body, State: itemState(p.State, p.Merged),
		HeadRefName: p.Head.Ref, BaseRefName: p.Base.Ref, IsDraft: p.Draft || isWIPTitle(p.Title),
		CreatedAt: p.CreatedAt, Author: mapAuthor(p.User), Labels: mapLabels(p.Labels),
	}
}

// pullIssueToGitHub maps a PR found through the issue search. The issue
// shape has no branches, so HeadRefName and BaseRefName stay empty.
func pullIssueToGitHub(i gtIssue) github.PullRequest {
	pr := github.PullRequest{
		Number: i.Number, Title: i.Title, Body: i.Body, State: itemState(i.State, false),
		IsDraft: isWIPTitle(i.Title), CreatedAt: i.CreatedAt, Author: mapAuthor(i.User), Labels: mapLabels(i.Labels),
	}
	if i.PullRequest != nil {
		pr.State = itemState(i.State, i.PullRequest.Merged)
		pr.IsDraft = pr.IsDraft || i.PullRequest.Draft
	}
	return pr
}

func commentsToGitHub(comments []gtComment) []github.Comment {
	out := []github.Comment{}
	for _, c := range comments {
		if strings.TrimSpace(c.Body) == "" {
			continue
		}
		out = append(out, github.Comment{Body: c.Body, Author: mapAuthor(c.User), CreatedAt: c.CreatedAt})
	}
	return out
}

// reviewState maps Gitea review states to GitHub's. ok is false for
// REQUEST_REVIEW, which is a review request, not a review.
func reviewState(r gtReview) (string, bool) {
	if r.Dismissed {
		return "DISMISSED", true
	}
	switch r.State {
	case "APPROVED", "PENDING":
		return r.State, true
	case "REQUEST_CHANGES":
		return "CHANGES_REQUESTED", true
	case "COMMENT":
		return "COMMENTED", true
	}
	return "", false
}

func reviewsToGitHub(reviews []gtReview) []github.Review {
	out := []github.Review{}
	for _, r := range reviews {
		if state, ok := reviewState(r); ok {
			out = append(out, github.Review{Body: r.Body, State: state, Author: mapAuthor(r.User), SubmittedAt: r.SubmittedAt})
		}
	}
	return out
}

// reviewDecision is GitHub's reviewDecision from each reviewer's latest
// verdict: any change request wins, then any approval, then an open review
// request.
func reviewDecision(reviews []gtReview, requested bool) *github.ReviewDecision {
	latest := map[string]string{}
	for _, r := range reviews {
		if r.User == nil || r.Dismissed {
			continue
		}
		switch r.State {
		case "APPROVED", "REQUEST_CHANGES":
			latest[r.User.Login] = r.State
		case "REQUEST_REVIEW":
			requested = true
		}
	}
	has := func(state string) bool {
		for _, s := range latest {
			if s == state {
				return true
			}
		}
		return false
	}
	var d github.ReviewDecision
	switch {
	case has("REQUEST_CHANGES"):
		d = github.ReviewChangesRequested
	case has("APPROVED"):
		d = github.ReviewApproved
	case requested:
		d = github.ReviewRequired
	default:
		return nil
	}
	return &d
}

// checkStatus maps a combined commit status. A commit without statuses has
// no CI signal.
func checkStatus(state string, total int) *github.CheckStatus {
	if total == 0 {
		return nil
	}
	var c github.CheckStatus
	switch state {
	case "success", "warning":
		c = github.CheckSuccess
	case "failure":
		c = github.CheckFailure
	case "error":
		c = github.CheckError
	case "pending":
		c = github.CheckPending
	default:
		return nil
	}
	return &c
}

// stateParam is the Gitea `state` value for a Jean state; merged PRs are
// closed ones with merged set.
func stateParam(state *string) string {
	if state == nil {
		return "open"
	}
	switch *state {
	case "closed", "merged":
		return "closed"
	case "all":
		return "all"
	}
	return "open"
}

func query(kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return "?" + v.Encode()
}

func number(n uint32) string { return strconv.FormatUint(uint64(n), 10) }

// Issues.

func (forge) ListLabels(ctx context.Context, rt *core.Runtime, projectPath string) ([]github.Label, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	raw, _, err := getJSON[[]gtLabel](ctx, rt, r, r.path+"/labels"+query("limit", strconv.Itoa(pageLimit)), "labels")
	if err != nil {
		return nil, err
	}
	labels := mapLabels(raw)
	slices.SortStableFunc(labels, func(a, b github.Label) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return labels, nil
}

// ListIssues lists one page of issues (type=issues excludes PRs), newest
// first. TotalCount is X-Total-Count, the repository-wide total.
func (forge) ListIssues(ctx context.Context, rt *core.Runtime, projectPath string, state *string) (github.IssueListResult, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.IssueListResult{}, err
	}
	endpoint := r.path + "/issues" + query("type", "issues", "state", stateParam(state), "limit", strconv.Itoa(pageLimit))
	raw, header, err := getJSON[[]gtIssue](ctx, rt, r, endpoint, "issues")
	if err != nil {
		return github.IssueListResult{}, err
	}
	issues := mapAll(raw, issueToGitHub)
	return github.IssueListResult{Issues: issues, TotalCount: totalCount(header, len(issues))}, nil
}

func (forge) SearchIssues(ctx context.Context, rt *core.Runtime, projectPath, q string) ([]github.Issue, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	endpoint := r.path + "/issues" + query("type", "issues", "state", "all", "q", q, "limit", strconv.Itoa(pageLimit))
	raw, _, err := getJSON[[]gtIssue](ctx, rt, r, endpoint, "issues")
	if err != nil {
		return nil, err
	}
	return mapAll(raw, issueToGitHub), nil
}

func (forge) GetIssue(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (github.Issue, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.Issue{}, err
	}
	raw, _, err := getJSON[gtIssue](ctx, rt, r, r.path+"/issues/"+number(n), "issue")
	if err != nil {
		return github.Issue{}, err
	}
	if raw.PullRequest != nil {
		return github.Issue{}, fmt.Errorf("Issue #%d not found (it is a pull request)", n)
	}
	return issueToGitHub(raw), nil
}

func (forge) GetIssueDetail(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (github.IssueDetail, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.IssueDetail{}, err
	}
	raw, _, err := getJSON[gtIssue](ctx, rt, r, r.path+"/issues/"+number(n), "issue")
	if err != nil {
		return github.IssueDetail{}, err
	}
	return github.IssueDetail{
		Number: raw.Number, Title: raw.Title, Body: raw.Body, State: itemState(raw.State, false),
		Labels: mapLabels(raw.Labels), CreatedAt: raw.CreatedAt, Author: mapAuthor(raw.User), URL: raw.HTMLURL,
		Comments: loadComments(ctx, rt, r, n),
	}, nil
}

// loadComments fetches an issue's or PR's comments. A failure logs and
// returns none, so it never blocks showing the item.
func loadComments(ctx context.Context, rt *core.Runtime, r repo, n uint32) []github.Comment {
	raw, _, err := getJSON[[]gtComment](ctx, rt, r, r.path+"/issues/"+number(n)+"/comments", "comments")
	if err != nil {
		log.Printf("Failed to fetch Gitea comments for #%d: %v", n, err)
		return []github.Comment{}
	}
	return commentsToGitHub(raw)
}

// Pull requests.

// ListPRs lists one page of PRs. Gitea has no merged filter: "merged" lists
// closed PRs and keeps the merged ones.
func (forge) ListPRs(ctx context.Context, rt *core.Runtime, projectPath string, state *string) ([]github.PullRequest, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	endpoint := r.path + "/pulls" + query("state", stateParam(state), "limit", strconv.Itoa(pageLimit))
	raw, _, err := getJSON[[]gtPull](ctx, rt, r, endpoint, "pull requests")
	if err != nil {
		return nil, err
	}
	if state != nil && *state == "merged" {
		raw = slices.DeleteFunc(raw, func(p gtPull) bool { return !p.Merged })
	}
	return mapAll(raw, pullToGitHub), nil
}

// SearchPRs uses the issue search (type=pulls): the pulls endpoint has no
// text search.
func (forge) SearchPRs(ctx context.Context, rt *core.Runtime, projectPath, q string) ([]github.PullRequest, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	endpoint := r.path + "/issues" + query("type", "pulls", "state", "all", "q", q, "limit", strconv.Itoa(pageLimit))
	raw, _, err := getJSON[[]gtIssue](ctx, rt, r, endpoint, "pull requests")
	if err != nil {
		return nil, err
	}
	return mapAll(raw, pullIssueToGitHub), nil
}

func getPull(ctx context.Context, rt *core.Runtime, r repo, n uint32) (gtPull, error) {
	p, _, err := getJSON[gtPull](ctx, rt, r, r.path+"/pulls/"+number(n), "pull request")
	return p, err
}

func (forge) GetPR(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (github.PullRequest, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.PullRequest{}, err
	}
	p, err := getPull(ctx, rt, r, n)
	if err != nil {
		return github.PullRequest{}, err
	}
	return pullToGitHub(p), nil
}

// GetPRDetail adds comments and reviews. Checks stay empty; PR status
// polling reports CI.
func (forge) GetPRDetail(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (github.PullRequestDetail, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.PullRequestDetail{}, err
	}
	p, err := getPull(ctx, rt, r, n)
	if err != nil {
		return github.PullRequestDetail{}, err
	}
	reviews, _, err := getJSON[[]gtReview](ctx, rt, r, r.path+"/pulls/"+number(n)+"/reviews", "reviews")
	if err != nil {
		log.Printf("Failed to fetch Gitea reviews for #%d: %v", n, err)
		reviews = nil
	}
	requests := []github.ReviewRequest{}
	for _, u := range p.RequestedReviewers {
		requests = append(requests, github.ReviewRequest{Login: &u.Login})
	}
	decision := ""
	if d := reviewDecision(reviews, len(p.RequestedReviewers) > 0); d != nil {
		decision = strings.ToUpper(string(*d))
	}
	pr := pullToGitHub(p)
	return github.PullRequestDetail{
		Number: pr.Number, Title: pr.Title, Body: pr.Body, State: pr.State,
		HeadRefName: pr.HeadRefName, BaseRefName: pr.BaseRefName, IsDraft: pr.IsDraft,
		CreatedAt: pr.CreatedAt, Author: pr.Author, URL: p.HTMLURL, Labels: pr.Labels,
		Comments: loadComments(ctx, rt, r, n), Reviews: reviewsToGitHub(reviews),
		Additions: p.Additions, Deletions: p.Deletions, ReviewDecision: decision,
		ReviewRequests: requests, StatusCheckRollup: []github.StatusCheck{},
	}, nil
}

// GetPRReviewComments lists the inline comments of every review.
func (forge) GetPRReviewComments(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) ([]github.ReviewComment, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	base := r.path + "/pulls/" + number(n) + "/reviews"
	reviews, _, err := getJSON[[]gtReview](ctx, rt, r, base, "reviews")
	if err != nil {
		return nil, err
	}
	out := []github.ReviewComment{}
	for _, review := range reviews {
		if review.CommentsCount == 0 {
			continue
		}
		comments, _, err := getJSON[[]gtReviewComment](ctx, rt, r, base+"/"+strconv.FormatInt(review.ID, 10)+"/comments", "review comments")
		if err != nil {
			return nil, err
		}
		for _, c := range comments {
			out = append(out, reviewCommentToGitHub(c))
		}
	}
	return out, nil
}

// reviewCommentToGitHub: Gitea puts a new-side line in position and an
// old-side line in original_position.
func reviewCommentToGitHub(c gtReviewComment) github.ReviewComment {
	var line *uint32
	switch {
	case c.Position > 0:
		line = &c.Position
	case c.OriginalPosition > 0:
		line = &c.OriginalPosition
	}
	return github.ReviewComment{
		Author: mapAuthor(c.User), Body: c.Body, CreatedAt: c.CreatedAt, DiffHunk: c.DiffHunk,
		Path: c.Path, Line: line, IsResolved: c.Resolver != nil,
	}
}

// GetPRDiff returns the PR's unified diff. A failed request returns "" (as
// a failed `gh pr diff` does).
func (forge) GetPRDiff(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (string, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return "", err
	}
	resp, err := r.call(ctx, rt, http.MethodGet, r.path+"/pulls/"+number(n)+".diff", nil)
	if err != nil {
		log.Printf("Gitea PR diff failed: %v", err)
		return "", nil
	}
	return resp.body, nil
}

// GetPRHead returns a PR's source branch and, for a fork PR, the head
// repository's clone URLs.
func (forge) GetPRHead(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (github.PRHead, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.PRHead{}, err
	}
	p, err := getPull(ctx, rt, r, n)
	if err != nil {
		return github.PRHead{}, err
	}
	if p.Head.Ref == "" {
		return github.PRHead{}, fmt.Errorf("PR #%d did not return a head branch", n)
	}
	head := github.PRHead{Branch: p.Head.Ref}
	if !isForkPull(p, r) {
		return head, nil
	}
	head.IsFork = true
	fork := p.Head.Repo
	if fork == nil || (fork.CloneURL == "" && fork.SSHURL == "") {
		return github.PRHead{}, fmt.Errorf("Fork repository for PR #%d is not available (it may have been deleted)", n)
	}
	head.HTTPSURL, head.SSHURL = fork.CloneURL, fork.SSHURL
	fullName := strings.Trim(fork.FullName, "/")
	if i := strings.LastIndex(fullName, "/"); i > 0 && i < len(fullName)-1 {
		head.Owner, head.Repo = fullName[:i], fullName[i+1:]
	}
	if fork.Owner != nil && fork.Owner.Login != "" {
		head.Owner = fork.Owner.Login
	}
	if fork.Name != "" {
		head.Repo = fork.Name
	}
	if head.Owner == "" || head.Repo == "" {
		for _, u := range []string{fork.CloneURL, fork.SSHURL} {
			path, ok := projects.ExtractRepoPath(u)
			if !ok {
				continue
			}
			if i := strings.LastIndex(path, "/"); i > 0 && i < len(path)-1 {
				head.Owner, head.Repo = path[:i], path[i+1:]
				break
			}
		}
	}
	if head.Owner == "" || head.Repo == "" {
		return github.PRHead{}, fmt.Errorf("Fork repository for PR #%d did not return a repository name", n)
	}
	return head, nil
}

// isForkPull reports whether the PR's head is in another repository.
func isForkPull(p gtPull, r repo) bool {
	if p.Head.RepoID != 0 && p.Base.RepoID != 0 {
		return p.Head.RepoID != p.Base.RepoID
	}
	if p.Head.Repo != nil && p.Base.Repo != nil && p.Head.Repo.ID != 0 && p.Base.Repo.ID != 0 {
		return p.Head.Repo.ID != p.Base.Repo.ID
	}
	if p.Head.Repo != nil && p.Head.Repo.FullName != "" {
		return !strings.EqualFold(strings.Trim(p.Head.Repo.FullName, "/"), r.owner+"/"+r.name)
	}
	return false
}

// AddComment posts a comment on an issue ("issue") or PR ("pr"). Gitea uses
// the issue comments endpoint for both.
func (forge) AddComment(ctx context.Context, rt *core.Runtime, projectPath, kind string, n uint32, body string) error {
	if kind != "issue" && kind != "pr" {
		return fmt.Errorf("Cannot comment on item type '%s'", kind)
	}
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return err
	}
	_, err = r.call(ctx, rt, http.MethodPost, r.path+"/issues/"+number(n)+"/comments", map[string]string{"body": body})
	return err
}

func (forge) GetPRStatus(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (github.ForgePRStatus, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.ForgePRStatus{}, err
	}
	p, err := getPull(ctx, rt, r, n)
	if err != nil {
		return github.ForgePRStatus{}, err
	}
	status := github.ForgePRStatus{State: github.PRStateOpen, IsDraft: p.Draft || isWIPTitle(p.Title), BaseBranch: p.Base.Ref}
	switch {
	case p.Merged:
		status.State = github.PRStateMerged
	case p.State == "closed":
		status.State = github.PRStateClosed
	default:
		// Gitea reports mergeable=false while it is still checking, too;
		// the check is quick, and the next poll corrects it.
		m := map[bool]github.MergeableStatus{true: github.Mergeable, false: github.Conflicting}[p.Mergeable]
		status.Mergeable = &m
	}
	if reviews, _, err := getJSON[[]gtReview](ctx, rt, r, r.path+"/pulls/"+number(n)+"/reviews", "reviews"); err == nil {
		status.ReviewDecision = reviewDecision(reviews, len(p.RequestedReviewers) > 0)
	}
	if p.Head.SHA != "" {
		combined, _, err := getJSON[struct {
			State      string `json:"state"`
			TotalCount int    `json:"total_count"`
		}](ctx, rt, r, r.path+"/commits/"+url.PathEscape(p.Head.SHA)+"/status", "commit status")
		if err == nil {
			status.CheckStatus = checkStatus(combined.State, combined.TotalCount)
		}
	}
	return status, nil
}

// Write path.

func linkOf(p gtPull) github.PRLink {
	return github.PRLink{Number: p.Number, URL: p.HTMLURL, Title: p.Title}
}

// FindOpenPRForBranch pages through open PRs, most recently updated first,
// for one from branch in this repository.
func (forge) FindOpenPRForBranch(ctx context.Context, rt *core.Runtime, projectPath, branch string) (*github.PRLink, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return nil, err
	}
	seen := 0
	for page := 1; page <= 20; page++ {
		endpoint := r.path + "/pulls" + query("state", "open", "sort", "recentupdate", "limit", "50", "page", strconv.Itoa(page))
		pulls, header, err := getJSON[[]gtPull](ctx, rt, r, endpoint, "pull requests")
		if err != nil {
			return nil, err
		}
		for _, p := range pulls {
			if p.Head.Ref == branch && p.Head.RepoID == p.Base.RepoID && p.HTMLURL != "" {
				link := linkOf(p)
				return &link, nil
			}
		}
		seen += len(pulls)
		if len(pulls) == 0 || seen >= int(totalCount(header, seen)) {
			break
		}
	}
	return nil, nil
}

func (forge) GetPRLink(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) (github.PRLink, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.PRLink{}, err
	}
	p, err := getPull(ctx, rt, r, n)
	if err != nil {
		return github.PRLink{}, err
	}
	if p.HTMLURL == "" {
		return github.PRLink{}, fmt.Errorf("PR #%d did not return a valid URL", n)
	}
	return linkOf(p), nil
}

// CreatePR posts the PR as a JSON body. Gitea answers 409 when the branch
// already has an open PR.
func (forge) CreatePR(ctx context.Context, rt *core.Runtime, projectPath, head, base, title, body string) (github.PRLink, error) {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return github.PRLink{}, err
	}
	resp, err := r.call(ctx, rt, http.MethodPost, r.path+"/pulls", map[string]string{
		"head": head, "base": base, "title": title, "body": body,
	})
	if err != nil {
		return github.PRLink{}, err
	}
	var p gtPull
	if err := json.Unmarshal([]byte(resp.body), &p); err != nil {
		return github.PRLink{}, fmt.Errorf("Failed to parse created pull request: %w", err)
	}
	return linkOf(p), nil
}

// mergeStyle picks the repository's default merge style when it is
// allowed, else the first allowed one. Gitea refuses a disallowed style.
func mergeStyle(repo gtRepo) string {
	allowed := map[string]bool{
		"merge":             repo.AllowMergeCommits,
		"rebase":            repo.AllowRebase,
		"rebase-merge":      repo.AllowRebaseExplicit,
		"squash":            repo.AllowSquashMerge,
		"fast-forward-only": repo.AllowFastForwardOnlyMerge,
	}
	if allowed[repo.DefaultMergeStyle] {
		return repo.DefaultMergeStyle
	}
	for _, style := range []string{"merge", "squash", "rebase", "rebase-merge", "fast-forward-only"} {
		if allowed[style] {
			return style
		}
	}
	return "merge"
}

// mergeBlockedReason is an actionable error for a PR that cannot merge, or
// "".
func mergeBlockedReason(p gtPull) string {
	switch {
	case p.Merged:
		return "Pull request is already merged"
	case p.State != "open":
		return fmt.Sprintf("Pull request is not open (state: %s)", p.State)
	case p.Draft || isWIPTitle(p.Title):
		return "Pull request is a draft (work in progress); mark it ready before merging"
	case !p.Mergeable:
		return "Pull request has conflicts that must be resolved first"
	}
	return ""
}

// MergePR merges with the repository's merge style and branch deletion
// default, pinned to the head commit it checked.
func (forge) MergePR(ctx context.Context, rt *core.Runtime, projectPath string, n uint32) error {
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return err
	}
	p, err := getPull(ctx, rt, r, n)
	if err != nil {
		return err
	}
	if reason := mergeBlockedReason(p); reason != "" {
		return errors.New(reason)
	}
	settings, _, err := getJSON[gtRepo](ctx, rt, r, r.path, "repository")
	if err != nil {
		settings = gtRepo{AllowMergeCommits: true}
	}
	body := map[string]any{
		"Do":                        mergeStyle(settings),
		"delete_branch_after_merge": settings.DefaultDeleteBranchAfterMerge,
		"head_commit_id":            p.Head.SHA,
	}
	if _, err := r.call(ctx, rt, http.MethodPost, r.path+"/pulls/"+number(n)+"/merge", body); err != nil {
		var httpErr *HTTPError
		if errors.As(err, &httpErr) {
			switch httpErr.Status {
			case http.StatusMethodNotAllowed:
				return fmt.Errorf("Pull request is not mergeable: %s", httpErr.Message)
			case http.StatusConflict:
				return errors.New("Pull request changed on the server; refresh and try again")
			}
		}
		return err
	}
	return nil
}

// OpenNewPRPage pushes the current branch and opens Gitea's compare page
// for it. Gitea has no draft flag on that page; a draft is a "WIP:" title,
// which the user sets there.
func (forge) OpenNewPRPage(ctx context.Context, rt *core.Runtime, projectPath string, _ bool, base string) (string, error) {
	// Push first so the compare page has the branch; a failed push shows
	// there as a missing branch.
	_, _ = run(ctx, platform.WSLAwareCommand("git", projectPath, "push", "-u", "origin", "HEAD"), nil)
	branchOut, err := run(ctx, platform.WSLAwareCommand("git", projectPath, "rev-parse", "--abbrev-ref", "HEAD"), nil)
	if err != nil || !branchOut.ok {
		return "", errors.New("Failed to read the current branch")
	}
	branch := strings.TrimSpace(branchOut.stdout)
	r, err := repoFor(ctx, projectPath)
	if err != nil {
		return "", err
	}
	settings, _, err := getJSON[gtRepo](ctx, rt, r, r.path, "repository")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(base) == "" {
		base = settings.DefaultBranch
	}
	pageURL := compareURL(settings.HTMLURL, base, branch)
	if err := platform.OpenURLInBrowser(pageURL); err != nil {
		return "", fmt.Errorf("Failed to open %s: %v", pageURL, err)
	}
	return pageURL, nil
}

// compareURL is the new-PR page of branch into base.
func compareURL(repoWebURL, base, branch string) string {
	return strings.TrimRight(repoWebURL, "/") + "/compare/" + pathEscapeRef(base) + "..." + pathEscapeRef(branch)
}

// pathEscapeRef escapes each segment of a branch name, keeping its slashes.
// It also escapes "&", which url.PathEscape keeps: on Windows the URL goes
// through `cmd /c start`, where "&" would start a second command.
func pathEscapeRef(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(url.PathEscape(p), "&", "%26")
	}
	return strings.Join(parts, "/")
}
