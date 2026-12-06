package github

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
)

// PR status for background polling (Rust projects/pr_status.rs). The enums
// serialize as snake_case strings.

type (
	PRState         string
	ReviewDecision  string
	CheckStatus     string
	PRDisplayStatus string
	MergeableStatus string
)

const (
	PRStateOpen   PRState = "open"
	PRStateClosed PRState = "closed"
	PRStateMerged PRState = "merged"

	ReviewApproved         ReviewDecision = "approved"
	ReviewChangesRequested ReviewDecision = "changes_requested"
	ReviewRequired         ReviewDecision = "review_required"

	CheckSuccess CheckStatus = "success"
	CheckFailure CheckStatus = "failure"
	CheckPending CheckStatus = "pending"
	CheckError   CheckStatus = "error"

	DisplayDraft  PRDisplayStatus = "draft"
	DisplayOpen   PRDisplayStatus = "open"
	DisplayReview PRDisplayStatus = "review"
	DisplayMerged PRDisplayStatus = "merged"
	DisplayClosed PRDisplayStatus = "closed"

	Mergeable   MergeableStatus = "mergeable"
	Conflicting MergeableStatus = "conflicting"
	Unknown     MergeableStatus = "unknown"
)

// PRStatus is a worktree's PR status. Its JSON is snake_case.
type PRStatus struct {
	WorktreeID     string           `json:"worktree_id"`
	PRNumber       uint32           `json:"pr_number"`
	PRURL          string           `json:"pr_url"`
	BaseBranch     string           `json:"base_branch"`
	State          PRState          `json:"state"`
	IsDraft        bool             `json:"is_draft"`
	ReviewDecision *ReviewDecision  `json:"review_decision"`
	CheckStatus    *CheckStatus     `json:"check_status"`
	DisplayStatus  PRDisplayStatus  `json:"display_status"`
	Mergeable      *MergeableStatus `json:"mergeable"`
	CheckedAt      uint64           `json:"checked_at"`
}

// statusCheck is one CI signal: a check run, or a commit status mapped onto
// the same fields.
type statusCheck struct {
	Conclusion *string `json:"conclusion"`
	Status     *string `json:"status"`
}

type restPull struct {
	State              string            `json:"state"`
	Merged             bool              `json:"merged"`
	Draft              bool              `json:"draft"`
	Mergeable          *bool             `json:"mergeable"`
	RequestedReviewers []json.RawMessage `json:"requested_reviewers"`
	RequestedTeams     []json.RawMessage `json:"requested_teams"`
	Base               struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Head struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

type restReview struct {
	User *struct {
		Login string `json:"login"`
	} `json:"user"`
	State string `json:"state"`
}

// GetPRStatus fetches the status of a worktree's linked PR (GitHub) or MR
// (GitLab, through the delegate).
func GetPRStatus(rt *core.Runtime, repoPath string, prNumber uint32, prURL, worktreeID string) (PRStatus, error) {
	if gl := gitlabFor(repoPath); gl != nil {
		return mrStatus(rt, gl, repoPath, prNumber, prURL, worktreeID)
	}
	return githubPRStatus(rt, repoPath, prNumber, prURL, worktreeID)
}

// githubPRStatus uses REST, not `gh pr view`: agents spend the GraphQL quota
// on `gh pr create/view/checks`, and unchanged REST answers (304) are free.
func githubPRStatus(rt *core.Runtime, repoPath string, prNumber uint32, prURL, worktreeID string) (PRStatus, error) {
	hostname, repo := "", "{owner}/{repo}"
	if host, r, ok := parsePRURL(prURL); ok {
		repo = r
		if host != "github.com" {
			hostname = host
		}
	}
	get := func(path string, revalidate bool) (string, error) {
		body, err := gh.BackgroundRESTGet(gh.ResolveBinary(rt), repoPath, hostname, path, revalidate)
		if err == nil {
			return body, nil
		}
		switch err.Status {
		case 404:
			return "", fmt.Errorf("PR not found - may have been deleted")
		case 401:
			return "", fmt.Errorf("GitHub CLI not authenticated")
		}
		return "", err
	}
	base := "repos/" + repo
	var pull restPull
	// No ETag for the PR itself: GitHub recomputes `mergeable` after a push
	// without changing the ETag, so a 304 could keep a stale conflict.
	if err := getJSON(get, fmt.Sprintf("%s/pulls/%d", base, prNumber), false, "pull request", &pull); err != nil {
		return PRStatus{}, err
	}
	var reviews []restReview
	if err := getJSON(get, fmt.Sprintf("%s/pulls/%d/reviews?per_page=100", base, prNumber), true, "reviews", &reviews); err != nil {
		return PRStatus{}, err
	}
	var checkRuns struct {
		CheckRuns []statusCheck `json:"check_runs"`
	}
	if err := getJSON(get, fmt.Sprintf("%s/commits/%s/check-runs?per_page=100", base, pull.Head.SHA), true, "check runs", &checkRuns); err != nil {
		return PRStatus{}, err
	}
	var combined struct {
		Statuses []struct {
			State string `json:"state"`
		} `json:"statuses"`
	}
	if err := getJSON(get, fmt.Sprintf("%s/commits/%s/status", base, pull.Head.SHA), true, "commit status", &combined); err != nil {
		return PRStatus{}, err
	}

	state := parsePRState(pull.State)
	if pull.Merged {
		state = PRStateMerged
	}
	decision := computeReviewDecision(reviews, len(pull.RequestedReviewers) > 0 || len(pull.RequestedTeams) > 0)
	checks := checkRuns.CheckRuns
	for _, s := range combined.Statuses {
		checks = append(checks, commitStatusAsCheck(s.State))
	}
	mergeable := Unknown
	if pull.Mergeable != nil {
		mergeable = map[bool]MergeableStatus{true: Mergeable, false: Conflicting}[*pull.Mergeable]
	}
	return PRStatus{
		WorktreeID: worktreeID, PRNumber: prNumber, PRURL: prURL, BaseBranch: pull.Base.Ref,
		State: state, IsDraft: pull.Draft, ReviewDecision: decision, CheckStatus: computeCheckStatus(checks),
		DisplayStatus: computeDisplayStatus(state, pull.Draft, decision), Mergeable: &mergeable,
		CheckedAt: uint64(time.Now().Unix()),
	}, nil
}

func getJSON(get func(string, bool) (string, error), path string, revalidate bool, what string, into any) error {
	body, err := get(path, revalidate)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(body), into); err != nil {
		return fmt.Errorf("Failed to parse GitHub %s: %v", what, err)
	}
	return nil
}

// parsePRURL: https://host/owner/repo/pull/123 -> (host, "owner/repo").
func parsePRURL(url string) (host, repo string, ok bool) {
	_, rest, found := strings.Cut(url, "://")
	if !found {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 4 || parts[3] != "pull" {
		return "", "", false
	}
	return parts[0], parts[1] + "/" + parts[2], true
}

// computeReviewDecision approximates GitHub's reviewDecision from each
// reviewer's latest verdict; "required" means a review was requested.
func computeReviewDecision(reviews []restReview, reviewRequested bool) *ReviewDecision {
	latest := map[string]string{}
	for _, r := range reviews {
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			if r.User != nil {
				latest[r.User.Login] = r.State
			}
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
	var d ReviewDecision
	switch {
	case has("CHANGES_REQUESTED"):
		d = ReviewChangesRequested
	case has("APPROVED"):
		d = ReviewApproved
	case reviewRequested:
		d = ReviewRequired
	default:
		return nil
	}
	return &d
}

func commitStatusAsCheck(state string) statusCheck {
	if state == "pending" {
		status := "pending"
		return statusCheck{Status: &status}
	}
	completed := state
	status := "completed"
	return statusCheck{Conclusion: &completed, Status: &status}
}

func parsePRState(s string) PRState {
	switch strings.ToUpper(s) {
	case "MERGED":
		return PRStateMerged
	case "CLOSED":
		return PRStateClosed
	}
	// OPEN, OPENED, and GitLab's LOCKED (open but discussion-locked) are open.
	return PRStateOpen
}

// computeCheckStatus: any failure or error wins, then any pending, else success.
func computeCheckStatus(checks []statusCheck) *CheckStatus {
	if len(checks) == 0 {
		return nil
	}
	result := func(s CheckStatus) *CheckStatus { return &s }
	pending := false
	for _, c := range checks {
		if c.Conclusion != nil {
			switch *c.Conclusion {
			case "FAILURE", "failure":
				return result(CheckFailure)
			case "ERROR", "error":
				return result(CheckError)
			}
		}
		if c.Status != nil {
			switch *c.Status {
			case "IN_PROGRESS", "QUEUED", "PENDING", "in_progress", "queued", "pending":
				pending = true
			}
			if c.Conclusion == nil && *c.Status != "COMPLETED" && *c.Status != "completed" {
				pending = true
			}
		}
	}
	if pending {
		return result(CheckPending)
	}
	return result(CheckSuccess)
}

func computeDisplayStatus(state PRState, isDraft bool, decision *ReviewDecision) PRDisplayStatus {
	switch state {
	case PRStateMerged:
		return DisplayMerged
	case PRStateClosed:
		return DisplayClosed
	}
	switch {
	case isDraft:
		return DisplayDraft
	case decision != nil:
		return DisplayReview
	}
	return DisplayOpen
}

// mrStatus maps a GitLab merge request onto PRStatus. GitLab has no review
// decision; CI comes from the pipeline, mergeability from merge_status.
func mrStatus(rt *core.Runtime, gl GitLab, repoPath string, number uint32, prURL, worktreeID string) (PRStatus, error) {
	raw, err := gl.FetchMRStatus(rt, repoPath, number)
	if err != nil {
		return PRStatus{}, err
	}
	state := parsePRState(raw.State)
	status := PRStatus{
		WorktreeID: worktreeID, PRNumber: number, PRURL: prURL, BaseBranch: raw.TargetBranch,
		State: state, IsDraft: raw.IsDraft, DisplayStatus: computeDisplayStatus(state, raw.IsDraft, nil),
		CheckedAt: uint64(time.Now().Unix()),
	}
	if raw.PipelineStatus != nil {
		status.CheckStatus = parseGitLabPipelineStatus(*raw.PipelineStatus)
	}
	if raw.MergeStatus != nil {
		m := parseGitLabMergeStatus(*raw.MergeStatus)
		status.Mergeable = &m
	}
	return status, nil
}

func parseGitLabPipelineStatus(s string) *CheckStatus {
	var c CheckStatus
	switch s {
	case "success":
		c = CheckSuccess
	case "failed":
		c = CheckFailure
	case "running", "pending", "created", "waiting_for_resource", "preparing", "scheduled", "manual":
		c = CheckPending
	default:
		return nil
	}
	return &c
}

func parseGitLabMergeStatus(s string) MergeableStatus {
	switch s {
	case "can_be_merged", "mergeable":
		return Mergeable
	case "cannot_be_merged", "cannot_be_merged_recheck", "broken_status", "conflict":
		return Conflicting
	}
	return Unknown
}
