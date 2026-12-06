package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
)

const issueListJSON = "number,title,body,state,labels,createdAt,author,url"

// ParseLabelsResponse parses `gh label list --json name,color`.
func ParseLabelsResponse(stdout string) ([]Label, error) {
	var labels []Label
	if err := json.Unmarshal([]byte(stdout), &labels); err != nil {
		return nil, fmt.Errorf("Failed to parse gh labels response: %v", err)
	}
	return nonNil(labels), nil
}

// ListLabels mirrors list_github_labels: every label, sorted case-insensitively.
func ListLabels(rt *core.Runtime, projectPath string) ([]Label, error) {
	if gl := gitlabFor(projectPath); gl != nil {
		return gl.ListLabels(rt, projectPath)
	}
	out, err := runGh(rt, projectPath, "gh label list", "label", "list", "--json", "name,color", "-L", "1000")
	if err != nil {
		return nil, err
	}
	if !out.ok {
		return nil, listError(out.stderr, "gh label list")
	}
	labels, err := ParseLabelsResponse(out.stdout)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(labels, func(i, j int) bool { return strings.ToLower(labels[i].Name) < strings.ToLower(labels[j].Name) })
	return labels, nil
}

// issueURL is the field that tells an issue from a pull request: gh's issue
// commands also return PRs, whose URL contains /pull/.
type issueURL struct {
	URL *string `json:"url"`
}

func isIssueJSON(raw json.RawMessage) bool {
	var u issueURL
	return json.Unmarshal(raw, &u) == nil && u.URL != nil && strings.Contains(*u.URL, "/issues/")
}

func parseIssuesResponse(stdout string) ([]Issue, error) {
	var values []json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &values); err != nil {
		return nil, fmt.Errorf("Failed to parse gh response: %v", err)
	}
	issues := []Issue{}
	for _, raw := range values {
		if !isIssueJSON(raw) {
			continue
		}
		var issue Issue
		if err := json.Unmarshal(raw, &issue); err != nil {
			return nil, fmt.Errorf("Failed to parse gh response: %v", err)
		}
		issue.Labels = nonNil(issue.Labels)
		issues = append(issues, issue)
	}
	return issues, nil
}

// parseIssueObject decodes one gh issue, rejecting pull requests.
func parseIssueObject(stdout string, into any) error {
	var raw json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		return fmt.Errorf("Failed to parse gh response: %v", err)
	}
	if !isIssueJSON(raw) {
		return errors.New("GitHub item is not an issue")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("Failed to parse gh response: %v", err)
	}
	return nil
}

func stampIssue(issue Issue, source *LinkedRepo) Issue {
	if source != nil {
		issue.Repo, issue.Remote = source.Repo, source.Remote
	}
	return issue
}

func listIssuesOnce(rt *core.Runtime, projectPath, state string, source *LinkedRepo) (IssueListResult, error) {
	args := withRepo([]string{"issue", "list", "--json", issueListJSON, "-L", "1000", "--state", state}, sourceRepo(source))
	out, err := runGh(rt, projectPath, "gh issue list", args...)
	if err != nil {
		return IssueListResult{}, err
	}
	if !out.ok {
		return IssueListResult{}, listError(out.stderr, "gh issue list")
	}
	issues, err := parseIssuesResponse(out.stdout)
	if err != nil {
		return IssueListResult{}, err
	}
	for i := range issues {
		issues[i] = stampIssue(issues[i], source)
	}
	total, ok := issueTotalCount(rt, projectPath, state, sourceRepo(source))
	if !ok {
		total = uint32(len(issues))
	}
	return IssueListResult{Issues: issues, TotalCount: total}, nil
}

// ListIssues mirrors list_github_issues across every linked GitHub remote.
// state is "open" (default), "closed", or "all".
func ListIssues(rt *core.Runtime, projectPath string, state *string) (IssueListResult, error) {
	if gl := gitlabFor(projectPath); gl != nil {
		return gl.ListIssues(rt, projectPath, state)
	}
	stateArg := "open"
	if state != nil {
		stateArg = *state
	}
	results, err := collectLinked(projectPath, func(source *LinkedRepo) (IssueListResult, error) {
		return listIssuesOnce(rt, projectPath, stateArg, source)
	})
	if err != nil {
		return IssueListResult{}, err
	}
	merged := IssueListResult{Issues: []Issue{}}
	for _, r := range results {
		merged.TotalCount = saturatingAdd(merged.TotalCount, r.TotalCount)
		merged.Issues = append(merged.Issues, r.Issues...)
	}
	return merged, nil
}

func saturatingAdd(a, b uint32) uint32 {
	if a+b < a {
		return ^uint32(0)
	}
	return a + b
}

// issueTotalCount asks the search API for the real total. ok is false on any
// failure, so callers fall back to the number of listed issues.
func issueTotalCount(rt *core.Runtime, projectPath, state, repo string) (uint32, bool) {
	slug := strings.TrimSpace(repo)
	if slug == "" {
		id, err := RepoIdentifierFor(projectPath)
		if err != nil {
			return 0, false
		}
		slug = id.Owner + "/" + id.Repo
	}
	qualifier := "+state:open"
	switch state {
	case "closed":
		qualifier = "+state:closed"
	case "all":
		qualifier = ""
	}
	query := fmt.Sprintf("search/issues?q=repo:%s+is:issue%s&per_page=1", slug, qualifier)
	out, err := runGh(rt, projectPath, "gh api", "api", query)
	if err != nil || !out.ok {
		return 0, false
	}
	var resp struct {
		TotalCount *uint64 `json:"total_count"`
	}
	if json.Unmarshal([]byte(out.stdout), &resp) != nil || resp.TotalCount == nil {
		return 0, false
	}
	return uint32(*resp.TotalCount), true
}

// OpenIssue is an open issue's number and label names, for Mr. Robot scans
// (Rust AutoFixIssueCandidate).
type OpenIssue struct {
	Number uint32
	Labels []string
}

// ListOpenIssueLabels mirrors list_open_issue_labels: numbers and labels of
// open issues, without bodies or the search-API total.
func ListOpenIssueLabels(rt *core.Runtime, projectPath string) ([]OpenIssue, error) {
	out, err := runGh(rt, projectPath, "gh issue list", "issue", "list", "--json", "number,labels", "-L", "1000", "--state", "open")
	if err != nil {
		return nil, err
	}
	if !out.ok {
		if IsGhCLIAuthError(out.stderr) {
			return nil, errors.New(errGhNotAuthenticated)
		}
		return nil, fmt.Errorf("gh issue list failed: %s", strings.TrimSpace(out.stderr))
	}
	var entries []struct {
		Number uint32  `json:"number"`
		Labels []Label `json:"labels"`
	}
	if err := json.Unmarshal([]byte(out.stdout), &entries); err != nil {
		return nil, fmt.Errorf("Failed to parse gh issue list output: %v", err)
	}
	issues := make([]OpenIssue, 0, len(entries))
	for _, e := range entries {
		names := make([]string, 0, len(e.Labels))
		for _, l := range e.Labels {
			names = append(names, l.Name)
		}
		issues = append(issues, OpenIssue{Number: e.Number, Labels: names})
	}
	return issues, nil
}

func searchIssuesOnce(rt *core.Runtime, projectPath, query string, source *LinkedRepo) ([]Issue, error) {
	args := withRepo([]string{"issue", "list", "--search", query, "--json", issueListJSON, "-L", "100", "--state", "all"}, sourceRepo(source))
	out, err := runGh(rt, projectPath, "gh issue list --search", args...)
	if err != nil {
		return nil, err
	}
	if !out.ok {
		return nil, listError(out.stderr, "gh issue list --search")
	}
	issues, err := parseIssuesResponse(out.stdout)
	if err != nil {
		return nil, err
	}
	for i := range issues {
		issues[i] = stampIssue(issues[i], source)
	}
	return issues, nil
}

// SearchIssues mirrors search_github_issues (GitHub search syntax).
func SearchIssues(rt *core.Runtime, projectPath, query string) ([]Issue, error) {
	if gl := gitlabFor(projectPath); gl != nil {
		return gl.SearchIssues(rt, projectPath, query)
	}
	batches, err := collectLinked(projectPath, func(source *LinkedRepo) ([]Issue, error) {
		return searchIssuesOnce(rt, projectPath, query, source)
	})
	if err != nil {
		return nil, err
	}
	issues := []Issue{}
	for _, b := range batches {
		issues = append(issues, b...)
	}
	return issues, nil
}

func viewIssueOnce(rt *core.Runtime, projectPath string, number uint32, source *LinkedRepo) (Issue, error) {
	args := withRepo([]string{"issue", "view", strconv.FormatUint(uint64(number), 10), "--json", issueListJSON}, sourceRepo(source))
	out, err := runGh(rt, projectPath, "gh issue view", args...)
	if err != nil {
		return Issue{}, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return Issue{}, errors.New(errGhNotAuthenticated)
		case isMissingGitHubItem(out.stderr):
			return Issue{}, fmt.Errorf("Issue #%d not found", number)
		}
		return Issue{}, fmt.Errorf("gh issue view failed: %s", out.stderr)
	}
	var issue Issue
	if err := parseIssueObject(out.stdout, &issue); err != nil {
		return Issue{}, err
	}
	issue.Labels = nonNil(issue.Labels)
	return stampIssue(issue, source), nil
}

// GetIssueByNumber mirrors get_github_issue_by_number: the first match across
// linked remotes.
func GetIssueByNumber(rt *core.Runtime, projectPath string, number uint32) (Issue, error) {
	if gl := gitlabFor(projectPath); gl != nil {
		return gl.GetIssueByNumber(rt, projectPath, number)
	}
	issues, err := ListIssuesByNumber(rt, projectPath, number)
	if err != nil {
		return Issue{}, err
	}
	if len(issues) == 0 {
		return Issue{}, fmt.Errorf("Issue #%d not found", number)
	}
	return issues[0], nil
}

// ListIssuesByNumber mirrors list_github_issues_by_number: the same number in
// two linked repositories is returned twice, each stamped with its source.
func ListIssuesByNumber(rt *core.Runtime, projectPath string, number uint32) ([]Issue, error) {
	if gl := gitlabFor(projectPath); gl != nil {
		issue, err := gl.GetIssueByNumber(rt, projectPath, number)
		if err != nil {
			if strings.Contains(err.Error(), "not found") {
				return []Issue{}, nil
			}
			return nil, err
		}
		return []Issue{issue}, nil
	}
	return byNumber(projectPath, func(source *LinkedRepo) (Issue, error) {
		return viewIssueOnce(rt, projectPath, number, source)
	})
}

// byNumber collects exact-number lookups across linked remotes. Missing items
// are skipped; the first other error is returned when nothing matched.
func byNumber[T any](projectPath string, view func(*LinkedRepo) (T, error)) ([]T, error) {
	found := []T{}
	var firstErr error
	for _, source := range sourcesAt(projectPath) {
		v, err := view(source)
		switch {
		case err == nil:
			found = append(found, v)
		case isMissingGitHubItem(err.Error()) || strings.Contains(err.Error(), "not found"):
		case IsGhCLIAuthError(err.Error()):
			return nil, err
		case firstErr == nil:
			firstErr = err
		}
	}
	if len(found) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return found, nil
}

// GetIssue mirrors get_github_issue: the issue with comments. repo is
// `owner/name` when the issue is not on the gh default repository.
func GetIssue(rt *core.Runtime, projectPath string, number uint32, repo string) (IssueDetail, error) {
	if gl := gitlabFor(projectPath); gl != nil {
		return gl.GetIssueDetail(rt, projectPath, number)
	}
	args := withRepo([]string{"issue", "view", strconv.FormatUint(uint64(number), 10), "--json", issueListJSON + ",comments"}, repo)
	out, err := runGh(rt, projectPath, "gh issue view", args...)
	if err != nil {
		return IssueDetail{}, err
	}
	if !out.ok {
		switch {
		case IsGhCLIAuthError(out.stderr):
			return IssueDetail{}, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "Could not resolve") || strings.Contains(out.stderr, "not found"):
			return IssueDetail{}, fmt.Errorf("Issue #%d not found", number)
		}
		return IssueDetail{}, fmt.Errorf("gh issue view failed: %s", out.stderr)
	}
	var issue IssueDetail
	if err := parseIssueObject(out.stdout, &issue); err != nil {
		return IssueDetail{}, err
	}
	issue.normalize()
	return issue, nil
}

// AddComment mirrors add_github_comment: posts body as the gh user on an
// issue ("issue") or pull request ("pr"). The body goes through stdin.
func AddComment(rt *core.Runtime, projectPath, kind string, number uint32, body, repo string) error {
	if kind != "issue" && kind != "pr" {
		return fmt.Errorf("Cannot comment on item type '%s'", kind)
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("Comment is empty")
	}
	if gitlabFor(projectPath) != nil {
		return errors.New("Commenting is only supported for GitHub projects")
	}
	args := withRepo([]string{kind, "comment", strconv.FormatUint(uint64(number), 10), "--body-file", "-"}, repo)
	out, err := runGhStdin(rt, projectPath, "gh "+kind+" comment", body, args...)
	if err != nil {
		return err
	}
	if !out.ok {
		if IsGhCLIAuthError(out.stderr) {
			return errors.New(errGhNotAuthenticated)
		}
		return fmt.Errorf("gh %s comment failed: %s", kind, out.stderr)
	}
	return nil
}

// =============================================================================
// Branch names and context markdown
// =============================================================================

// isAlphanumeric matches Rust char::is_alphanumeric (Alphabetic or Numeric).
func isAlphanumeric(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
}

// floorCharBoundary is the longest prefix of s within n bytes that ends on a
// character boundary.
func floorCharBoundary(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// SlugifyIssueTitle turns a title into a branch slug: lowercase, first five
// words, at most 40 bytes. "Fix the login bug" -> "fix-the-login-bug".
func SlugifyIssueTitle(title string) string {
	mapped := strings.Map(func(r rune) rune {
		if isAlphanumeric(r) || r == ' ' {
			return r
		}
		return ' '
	}, strings.ToLower(title))
	words := strings.Fields(mapped)
	if len(words) > 5 {
		words = words[:5]
	}
	slug := strings.Join(words, "-")
	if len(slug) > 40 {
		return strings.TrimRight(floorCharBoundary(slug, 40), "-")
	}
	return slug
}

// BranchNameFromIssue: issue #123 "Fix the login bug" -> "issue-123-fix-the-login-bug".
func BranchNameFromIssue(number uint32, title string) string {
	return fmt.Sprintf("issue-%d-%s", number, SlugifyIssueTitle(title))
}

// FormatIssueContextMarkdown renders an issue context file.
func FormatIssueContextMarkdown(ctx IssueContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# GitHub Issue #%d: %s\n\n", ctx.Number, ctx.Title)
	b.WriteString("---\n\n## Description\n\n")
	b.WriteString(descriptionOrPlaceholder(ctx.Body))
	b.WriteString("\n\n")
	if len(ctx.Comments) > 0 {
		b.WriteString("## Comments\n\n")
		writeComments(&b, ctx.Comments)
	}
	b.WriteString("---\n\n*Investigate this issue and propose a solution.*\n")
	return b.String()
}

func descriptionOrPlaceholder(body *string) string {
	if body == nil || *body == "" {
		return "*No description provided.*"
	}
	return *body
}

func writeComments(b *strings.Builder, comments []Comment) {
	for _, c := range comments {
		fmt.Fprintf(b, "### @%s (%s)\n\n%s\n\n---\n\n", c.Author.Login, c.CreatedAt, c.Body)
	}
}
