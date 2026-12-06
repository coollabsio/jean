package aiops

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// ghPullRequestSource is the gh side of release_notes.rs (load_pull_requests,
// load_pull_request_commits, load_pull_request_detail): the
// projects.PullRequestSource that PR content and release notes build their
// prompt context with.
type ghPullRequestSource struct {
	rt          *core.Runtime
	projectPath string
}

var _ projects.PullRequestSource = ghPullRequestSource{}

// ghFailure is the error of a failed gh call in release_notes.rs.
func ghFailure(stderr, what string) error {
	if strings.Contains(stderr, "gh auth login") || strings.Contains(stderr, "authentication") {
		return errors.New("GitHub CLI not authenticated. Run 'gh auth login' first.")
	}
	return fmt.Errorf("%s: %s", what, stderr)
}

func (s ghPullRequestSource) MergedPullRequests(tagDate string) ([]projects.GitHubPullRequestCandidate, error) {
	r, err := runGh(s.rt, s.projectPath, "pr", "list", "--state", "merged", "--limit", "200",
		"--search", "merged:>="+tagDate, "--json", "number,title,body,closingIssuesReferences,mergeCommit")
	if err != nil {
		return nil, fmt.Errorf("Failed to run gh pr list: %v", err)
	}
	if !r.ok {
		return nil, ghFailure(r.stderr, "Failed to list merged pull requests")
	}
	var prs []projects.GitHubPullRequestCandidate
	if err := json.Unmarshal([]byte(r.stdout), &prs); err != nil {
		return nil, fmt.Errorf("Failed to parse merged pull requests: %v", err)
	}
	return prs, nil
}

func (s ghPullRequestSource) PullRequestCommits(number uint32) ([]projects.GitHubPullRequestCommit, error) {
	n := strconv.FormatUint(uint64(number), 10)
	r, err := runGh(s.rt, s.projectPath, "pr", "view", n, "--json", "commits")
	if err != nil {
		return nil, fmt.Errorf("Failed to run gh pr view for #%s: %v", n, err)
	}
	if !r.ok {
		return nil, ghFailure(r.stderr, "Failed to load commits for PR #"+n)
	}
	var resp struct {
		Commits []projects.GitHubPullRequestCommit `json:"commits"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &resp); err != nil {
		return nil, fmt.Errorf("Failed to parse commits for PR #%s: %v", n, err)
	}
	return resp.Commits, nil
}

func (s ghPullRequestSource) PullRequestDetail(number uint32) (projects.GitHubPullRequestCandidate, []projects.GitHubPullRequestCommit, error) {
	n := strconv.FormatUint(uint64(number), 10)
	r, err := runGh(s.rt, s.projectPath, "pr", "view", n, "--json", "number,title,body,closingIssuesReferences,commits")
	if err != nil {
		return projects.GitHubPullRequestCandidate{}, nil, fmt.Errorf("Failed to run gh pr view for #%s: %v", n, err)
	}
	if !r.ok {
		return projects.GitHubPullRequestCandidate{}, nil, ghFailure(r.stderr, "Failed to load PR #"+n)
	}
	var resp struct {
		Number                  *uint32                            `json:"number"`
		Title                   *string                            `json:"title"`
		Body                    string                             `json:"body"`
		ClosingIssuesReferences []projects.GitHubIssueRef          `json:"closingIssuesReferences"`
		Commits                 []projects.GitHubPullRequestCommit `json:"commits"`
	}
	err = json.Unmarshal([]byte(r.stdout), &resp)
	if err == nil && (resp.Number == nil || resp.Title == nil) {
		err = errors.New("missing field `number` or `title`")
	}
	if err != nil {
		return projects.GitHubPullRequestCandidate{}, nil, fmt.Errorf("Failed to parse PR #%s: %v", n, err)
	}
	return projects.GitHubPullRequestCandidate{
		Number:                  *resp.Number,
		Title:                   *resp.Title,
		Body:                    resp.Body,
		ClosingIssuesReferences: resp.ClosingIssuesReferences,
	}, resp.Commits, nil
}

var (
	releaseNotesParenRE     = regexp.MustCompile(`\(([^)]*)\)`)
	releaseNotesLeadingPRRE = regexp.MustCompile(`^\s*#(\d+)\b`)
)

func sortedPRNumbers(refs projects.PRIssueRefsMap) []uint32 {
	numbers := make([]uint32, 0, len(refs))
	for n := range refs {
		numbers = append(numbers, n)
	}
	sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })
	return numbers
}

// augmentPRReferencesInBody adds each PR's issue references to the "(#123)"
// parentheticals of an AI-written body, and lists PRs with references the
// body never mentions. Rust: augment_pr_references_in_body.
func augmentPRReferencesInBody(body string, refs projects.PRIssueRefsMap) string {
	referenced := map[uint32]bool{}
	augmented := releaseNotesParenRE.ReplaceAllStringFunc(body, func(match string) string {
		content := strings.TrimSpace(match[1 : len(match)-1])
		m := releaseNotesLeadingPRRE.FindStringSubmatch(content)
		if m == nil {
			return match
		}
		n, err := strconv.ParseUint(m[1], 10, 32)
		if err != nil {
			return match
		}
		pr := uint32(n)
		referenced[pr] = true
		groups := refs[pr]
		if len(groups) == 0 {
			return match
		}
		return fmt.Sprintf("(#%d, %s)", pr, projects.FormatIssueGroups(groups))
	})

	var missing []string
	for _, pr := range sortedPRNumbers(refs) {
		if groups := refs[pr]; !referenced[pr] && len(groups) > 0 {
			missing = append(missing, fmt.Sprintf("- (#%d, %s)", pr, projects.FormatIssueGroups(groups)))
		}
	}
	if len(missing) > 0 {
		if !strings.HasSuffix(augmented, "\n") {
			augmented += "\n\n"
		}
		augmented += "Related issue references:\n" + strings.Join(missing, "\n")
	}
	return augmented
}

// formatRelatedPullRequests lists the exact references the model should use.
// Rust: format_related_pull_requests.
func formatRelatedPullRequests(refs projects.PRIssueRefsMap) string {
	if len(refs) == 0 {
		return "No merged pull requests with closing issue references were detected in this release window."
	}
	lines := make([]string, 0, len(refs))
	for _, pr := range sortedPRNumbers(refs) {
		lines = append(lines, fmt.Sprintf("- PR #%d: use exact reference `(#%d, %s)`", pr, pr, projects.FormatIssueGroups(refs[pr])))
	}
	return strings.Join(lines, "\n")
}
