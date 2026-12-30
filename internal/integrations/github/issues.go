package github

import (
	"context"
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

// ListLabels returns every label, sorted case-insensitively.
func ListLabels(rt *core.Runtime, projectPath string) ([]Label, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.ListLabels(context.Background(), rt, projectPath)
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

// ListIssues lists issues across every linked GitHub remote.
// state is "open" (default), "closed", or "all".
func ListIssues(rt *core.Runtime, projectPath string, state *string) (IssueListResult, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.ListIssues(context.Background(), rt, projectPath, state)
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

// OpenIssue is an open issue as Mr. Robot scans see it.
type OpenIssue struct {
	Number uint32
	// Title is text from any GitHub user: show it, but do not send it to an agent.
	Title  string
	Labels []string
	// TrustedAuthor: the author can write to the repository.
	TrustedAuthor bool
	// ConfirmedLabels are the labels that a person other than the author
	// added after the author's last change of the title or text.
	ConfirmedLabels []string
	// HasOpenPR: an open pull request closes the issue.
	HasOpenPR bool
}

// IsTrustedAssociation reports a GitHub author association that only people
// with a role in the repository have. "CONTRIBUTOR" is not one: any merged
// pull request gives it.
func IsTrustedAssociation(association string) bool {
	switch association {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	}
	return false
}

// openIssueFields: `gh issue list` has no author association or label history.
const openIssueFields = `number title state authorAssociation author{login} editor{login} lastEditedAt labels(first:100){nodes{name}} closedByPullRequestsReferences(first:10,includeClosedPrs:false){nodes{state}} timelineItems(last:50,itemTypes:[LABELED_EVENT,RENAMED_TITLE_EVENT]){nodes{__typename ... on LabeledEvent{createdAt actor{__typename login} label{name}} ... on RenamedTitleEvent{createdAt actor{__typename login}}}}`

const openIssuesQuery = `query($owner:String!,$name:String!,$cursor:String){repository(owner:$owner,name:$name){issues(first:100,after:$cursor,states:OPEN,orderBy:{field:CREATED_AT,direction:DESC}){nodes{` + openIssueFields + `} pageInfo{hasNextPage endCursor}}}}`

const openIssueQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){issue(number:$number){` + openIssueFields + `}}}`

// openIssuesPages limits a listing to 1,000 issues.
const openIssuesPages = 10

type issueActor struct {
	Type  string `json:"__typename"`
	Login string `json:"login"`
}

// openIssueNode is openIssueFields. A deleted account is a null actor.
type openIssueNode struct {
	Number            uint32      `json:"number"`
	Title             string      `json:"title"`
	State             string      `json:"state"`
	AuthorAssociation string      `json:"authorAssociation"`
	Author            *issueActor `json:"author"`
	Editor            *issueActor `json:"editor"`
	LastEditedAt      string      `json:"lastEditedAt"`
	Labels            struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	ClosedBy struct {
		Nodes []struct {
			State string `json:"state"`
		} `json:"nodes"`
	} `json:"closedByPullRequestsReferences"`
	Timeline struct {
		Nodes []struct {
			Type      string      `json:"__typename"`
			CreatedAt string      `json:"createdAt"`
			Actor     *issueActor `json:"actor"`
			Label     struct {
				Name string `json:"name"`
			} `json:"label"`
		} `json:"nodes"`
	} `json:"timelineItems"`
}

func (n *openIssueNode) issue() OpenIssue {
	issue := OpenIssue{Number: n.Number, Title: n.Title, Labels: []string{}, TrustedAuthor: IsTrustedAssociation(n.AuthorAssociation)}
	for _, l := range n.Labels.Nodes {
		issue.Labels = append(issue.Labels, l.Name)
	}
	for _, pr := range n.ClosedBy.Nodes {
		issue.HasOpenPR = issue.HasOpenPR || pr.State == "OPEN"
	}
	// An unknown account counts as the author.
	byOther := func(a *issueActor) bool { return a != nil && (n.Author == nil || a.Login != n.Author.Login) }

	// The timestamps are RFC 3339 in UTC, so they sort as text.
	changedAt := ""
	if n.LastEditedAt != "" && !byOther(n.Editor) {
		changedAt = n.LastEditedAt
	}
	confirmedAt := map[string]string{}
	for _, e := range n.Timeline.Nodes {
		switch {
		case e.Type == "RenamedTitleEvent" && !byOther(e.Actor):
			changedAt = max(changedAt, e.CreatedAt)
		case e.Type == "LabeledEvent" && byOther(e.Actor) && e.Actor.Type == "User":
			confirmedAt[e.Label.Name] = e.CreatedAt
		case e.Type == "LabeledEvent":
			// Bots add labels by content, which the author controls. This event
			// also means that an earlier label was removed.
			delete(confirmedAt, e.Label.Name)
		}
	}
	for _, label := range issue.Labels {
		if at := confirmedAt[label]; at != "" && at > changedAt {
			issue.ConfirmedLabels = append(issue.ConfirmedLabels, label)
		}
	}
	return issue
}

// queryRepository runs a GraphQL query on the project's repository and
// decodes data.repository.
func queryRepository(rt *core.Runtime, projectPath, query string, into any, args ...string) error {
	args = append([]string{"api", "graphql", "-F", "owner={owner}", "-F", "name={repo}", "-f", "query=" + query}, args...)
	out, err := runGh(rt, projectPath, "gh api graphql", args...)
	if err != nil {
		return err
	}
	if !out.ok {
		if IsGhCLIAuthError(out.stderr) {
			return errors.New(errGhNotAuthenticated)
		}
		return fmt.Errorf("gh api graphql failed: %s", strings.TrimSpace(out.stderr))
	}
	var resp struct {
		Data struct {
			Repository json.RawMessage `json:"repository"`
		} `json:"data"`
	}
	if err = json.Unmarshal([]byte(out.stdout), &resp); err == nil {
		err = json.Unmarshal(resp.Data.Repository, into)
	}
	if err != nil {
		return fmt.Errorf("Failed to parse gh issues response: %v", err)
	}
	return nil
}

// ListOpenIssues returns the open issues, newest first, without bodies.
func ListOpenIssues(rt *core.Runtime, projectPath string) ([]OpenIssue, error) {
	issues := []OpenIssue{}
	var cursor []string
	for range openIssuesPages {
		var repo struct {
			Issues struct {
				Nodes    []openIssueNode `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"issues"`
		}
		if err := queryRepository(rt, projectPath, openIssuesQuery, &repo, cursor...); err != nil {
			return nil, err
		}
		for i := range repo.Issues.Nodes {
			issues = append(issues, repo.Issues.Nodes[i].issue())
		}
		if !repo.Issues.PageInfo.HasNextPage {
			break
		}
		cursor = []string{"-f", "cursor=" + repo.Issues.PageInfo.EndCursor}
	}
	return issues, nil
}

// GetOpenIssue returns one issue, nil when it is closed.
func GetOpenIssue(rt *core.Runtime, projectPath string, number uint32) (*OpenIssue, error) {
	var repo struct {
		Issue *openIssueNode `json:"issue"`
	}
	if err := queryRepository(rt, projectPath, openIssueQuery, &repo, "-F", fmt.Sprintf("number=%d", number)); err != nil {
		return nil, err
	}
	if repo.Issue == nil || repo.Issue.State != "OPEN" {
		return nil, nil
	}
	issue := repo.Issue.issue()
	return &issue, nil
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

// SearchIssues searches issues (GitHub search syntax).
func SearchIssues(rt *core.Runtime, projectPath, query string) ([]Issue, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.SearchIssues(context.Background(), rt, projectPath, query)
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

// GetIssueByNumber returns the first match across linked remotes.
func GetIssueByNumber(rt *core.Runtime, projectPath string, number uint32) (Issue, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.GetIssue(context.Background(), rt, projectPath, number)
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

// ListIssuesByNumber returns every issue with number: the same number in
// two linked repositories is returned twice, each stamped with its source.
func ListIssuesByNumber(rt *core.Runtime, projectPath string, number uint32) ([]Issue, error) {
	if f := ForgeFor(projectPath); f != nil {
		issue, err := f.GetIssue(context.Background(), rt, projectPath, number)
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

// GetIssue returns the issue with comments. repo is
// `owner/name` when the issue is not on the gh default repository.
func GetIssue(rt *core.Runtime, projectPath string, number uint32, repo string) (IssueDetail, error) {
	if f := ForgeFor(projectPath); f != nil {
		return f.GetIssueDetail(context.Background(), rt, projectPath, number)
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

// AddComment posts body as the gh user on an
// issue ("issue") or pull request ("pr"). The body goes through stdin.
func AddComment(rt *core.Runtime, projectPath, kind string, number uint32, body, repo string) error {
	if kind != "issue" && kind != "pr" {
		return fmt.Errorf("Cannot comment on item type '%s'", kind)
	}
	if strings.TrimSpace(body) == "" {
		return errors.New("Comment is empty")
	}
	if f := ForgeFor(projectPath); f != nil {
		return f.AddComment(context.Background(), rt, projectPath, kind, number, body)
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

// isAlphanumeric reports whether r is a Unicode letter or number.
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
