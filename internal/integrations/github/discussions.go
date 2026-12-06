package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// GitHub Discussions (Rust projects/github_discussions.rs), read through
// `gh api graphql`.

// DiscussionAuthor is a discussion author.
type DiscussionAuthor struct {
	Login string `json:"login"`
}

// DiscussionCategory is a discussion category.
type DiscussionCategory struct {
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
}

// Discussion is a discussion summary (Rust GitHubDiscussion).
type Discussion struct {
	Number       uint32              `json:"number"`
	Title        string              `json:"title"`
	Body         string              `json:"body"`
	URL          string              `json:"url"`
	Closed       bool                `json:"closed"`
	IsAnswered   bool                `json:"isAnswered"`
	Author       *DiscussionAuthor   `json:"author"`
	Category     *DiscussionCategory `json:"category"`
	CommentCount uint32              `json:"commentCount"`
	CreatedAt    string              `json:"createdAt"`
	UpdatedAt    string              `json:"updatedAt"`
}

// DiscussionPage is one page of discussions; pass EndCursor back as `after`.
type DiscussionPage struct {
	Discussions []Discussion `json:"discussions"`
	TotalCount  uint32       `json:"totalCount"`
	EndCursor   *string      `json:"endCursor"`
	HasNextPage bool         `json:"hasNextPage"`
}

// DiscussionDetail is a discussion with its rendered markdown. The summary
// fields are flattened into the same JSON object.
type DiscussionDetail struct {
	Discussion
	Content string `json:"content"`
}

// DiscussionContext is a discussion passed into worktree creation.
type DiscussionContext struct {
	Number  uint32 `json:"number"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

// LoadedDiscussionContext describes a saved discussion context.
type LoadedDiscussionContext struct {
	Number       uint32 `json:"number"`
	Title        string `json:"title"`
	CommentCount int    `json:"commentCount"`
	RepoOwner    string `json:"repoOwner"`
	RepoName     string `json:"repoName"`
}

type rawReply struct {
	Author    *DiscussionAuthor `json:"author"`
	Body      string            `json:"body"`
	CreatedAt string            `json:"createdAt"`
}

type rawDiscussionComment struct {
	Author    *DiscussionAuthor `json:"author"`
	Body      string            `json:"body"`
	CreatedAt string            `json:"createdAt"`
	IsAnswer  bool              `json:"isAnswer"`
	Replies   struct {
		Nodes []rawReply `json:"nodes"`
	} `json:"replies"`
}

type rawDiscussion struct {
	Number     uint32              `json:"number"`
	Title      string              `json:"title"`
	Body       string              `json:"body"`
	URL        string              `json:"url"`
	Closed     bool                `json:"closed"`
	IsAnswered *bool               `json:"isAnswered"`
	Author     *DiscussionAuthor   `json:"author"`
	Category   *DiscussionCategory `json:"category"`
	Comments   struct {
		TotalCount uint32                 `json:"totalCount"`
		Nodes      []rawDiscussionComment `json:"nodes"`
	} `json:"comments"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func (r rawDiscussion) summary() Discussion {
	return Discussion{
		Number: r.Number, Title: r.Title, Body: r.Body, URL: r.URL, Closed: r.Closed,
		IsAnswered: r.IsAnswered != nil && *r.IsAnswered, Author: r.Author, Category: r.Category,
		CommentCount: r.Comments.TotalCount, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// graphqlData unwraps a GraphQL envelope into its data, surfacing the first
// GraphQL error when data is missing or null.
func graphqlData(stdout string) (json.RawMessage, error) {
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message *string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		return nil, fmt.Errorf("Failed to parse GitHub GraphQL response: %v", err)
	}
	if len(env.Data) > 0 && string(env.Data) != "null" {
		return env.Data, nil
	}
	message := "missing data"
	if len(env.Errors) > 0 && env.Errors[0].Message != nil {
		message = *env.Errors[0].Message
	}
	return nil, fmt.Errorf("GitHub GraphQL error: %s", message)
}

func parseDiscussionListResponse(stdout string) (DiscussionPage, error) {
	data, err := graphqlData(stdout)
	if err != nil {
		return DiscussionPage{}, err
	}
	var parsed struct {
		Repository *struct {
			HasDiscussionsEnabled *bool `json:"hasDiscussionsEnabled"`
			Discussions           *struct {
				TotalCount uint64          `json:"totalCount"`
				Nodes      json.RawMessage `json:"nodes"`
				PageInfo   *struct {
					EndCursor   *string `json:"endCursor"`
					HasNextPage bool    `json:"hasNextPage"`
				} `json:"pageInfo"`
			} `json:"discussions"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return DiscussionPage{}, fmt.Errorf("Failed to parse discussions: %v", err)
	}
	repo := parsed.Repository
	if repo == nil {
		return DiscussionPage{}, errors.New("Repository not found")
	}
	page := DiscussionPage{Discussions: []Discussion{}}
	if repo.HasDiscussionsEnabled != nil && !*repo.HasDiscussionsEnabled || repo.Discussions == nil {
		return page, nil
	}
	var raw []rawDiscussion
	if nodes := repo.Discussions.Nodes; len(nodes) > 0 && string(nodes) != "null" {
		if err := json.Unmarshal(nodes, &raw); err != nil {
			return DiscussionPage{}, fmt.Errorf("Failed to parse discussions: %v", err)
		}
	}
	for _, r := range raw {
		page.Discussions = append(page.Discussions, r.summary())
	}
	page.TotalCount = uint32(repo.Discussions.TotalCount)
	if info := repo.Discussions.PageInfo; info != nil {
		page.EndCursor, page.HasNextPage = info.EndCursor, info.HasNextPage
	}
	return page, nil
}

func parseDiscussionSearchResponse(stdout string) ([]Discussion, error) {
	data, err := graphqlData(stdout)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Search *struct {
			Nodes []map[string]json.RawMessage `json:"nodes"`
		} `json:"search"`
	}
	discussions := []Discussion{}
	if json.Unmarshal(data, &parsed) != nil || parsed.Search == nil {
		return discussions, nil
	}
	for _, node := range parsed.Search.Nodes {
		if _, ok := node["number"]; !ok {
			continue
		}
		encoded, _ := json.Marshal(node)
		var raw rawDiscussion
		if err := json.Unmarshal(encoded, &raw); err != nil {
			return nil, fmt.Errorf("Failed to parse discussion search result: %v", err)
		}
		discussions = append(discussions, raw.summary())
	}
	return discussions, nil
}

func parseDiscussionDetailResponse(stdout string, number uint32) (DiscussionDetail, error) {
	data, err := graphqlData(stdout)
	if err != nil {
		return DiscussionDetail{}, err
	}
	var parsed struct {
		Repository *struct {
			Discussion json.RawMessage `json:"discussion"`
		} `json:"repository"`
	}
	notFound := fmt.Errorf("Discussion #%d not found", number)
	if json.Unmarshal(data, &parsed) != nil || parsed.Repository == nil {
		return DiscussionDetail{}, notFound
	}
	node := parsed.Repository.Discussion
	if len(node) == 0 || string(node) == "null" {
		return DiscussionDetail{}, notFound
	}
	var raw rawDiscussion
	if err := json.Unmarshal(node, &raw); err != nil {
		return DiscussionDetail{}, fmt.Errorf("Failed to parse discussion: %v", err)
	}
	return DiscussionDetail{Discussion: raw.summary(), Content: formatDiscussionMarkdown(raw)}, nil
}

func authorLogin(a *DiscussionAuthor) string {
	if a == nil {
		return "ghost"
	}
	return a.Login
}

func formatDiscussionMarkdown(raw rawDiscussion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# GitHub Discussion #%d: %s\n\n", raw.Number, raw.Title)
	if c := raw.Category; c != nil {
		label := c.Name
		if c.Emoji != "" {
			label = c.Emoji + " " + c.Name
		}
		fmt.Fprintf(&b, "**Category:** %s\n", label)
	}
	fmt.Fprintf(&b, "**Author:** @%s\n", authorLogin(raw.Author))
	answered := raw.IsAnswered != nil && *raw.IsAnswered
	status := map[[2]bool]string{
		{true, true}: "Closed, Answered", {true, false}: "Closed", {false, true}: "Open, Answered", {false, false}: "Open",
	}[[2]bool{raw.Closed, answered}]
	fmt.Fprintf(&b, "**Status:** %s\n", status)
	fmt.Fprintf(&b, "**URL:** %s\n\n", raw.URL)

	b.WriteString("## Description\n\n")
	if body := strings.TrimSpace(raw.Body); body == "" {
		b.WriteString("*No description provided.*\n\n")
	} else {
		b.WriteString(body + "\n\n")
	}
	if len(raw.Comments.Nodes) > 0 {
		b.WriteString("## Comments\n\n")
		for _, c := range raw.Comments.Nodes {
			answer := ""
			if c.IsAnswer {
				answer = " [Accepted answer]"
			}
			fmt.Fprintf(&b, "### @%s (%s)%s\n\n%s\n\n", authorLogin(c.Author), c.CreatedAt, answer, strings.TrimSpace(c.Body))
			for _, r := range c.Replies.Nodes {
				fmt.Fprintf(&b, "#### Reply from @%s (%s)\n\n%s\n\n", authorLogin(r.Author), r.CreatedAt, strings.TrimSpace(r.Body))
			}
		}
	}
	b.WriteString("---\n\n*Investigate this discussion and propose a solution.*\n")
	return b.String()
}

// BranchNameFromDiscussion: #42 "How do I deploy?" -> "discussion-42-how-do-i-deploy".
func BranchNameFromDiscussion(number uint32, title string) string {
	return fmt.Sprintf("discussion-%d-%s", number, SlugifyIssueTitle(title))
}

const discussionFields = "number title body url closed isAnswered createdAt updatedAt author { login } category { name emoji }"

const discussionPageSize = 50

type graphqlVar struct {
	name, value string
	isInt       bool
}

// runGhGraphQL runs `gh api graphql -f query=... [-f name=value]... [-F name=n]...`
// and returns stdout. A GraphQL error body wins over gh's stderr.
func runGhGraphQL(rt *core.Runtime, projectPath, query string, vars ...graphqlVar) (string, error) {
	args := []string{"api", "graphql", "-f", "query=" + query}
	for _, v := range vars {
		if !v.isInt {
			args = append(args, "-f", v.name+"="+v.value)
		}
	}
	for _, v := range vars {
		if v.isInt {
			args = append(args, "-F", v.name+"="+v.value)
		}
	}
	out, err := runGh(rt, projectPath, "gh api graphql", args...)
	if err != nil {
		return "", err
	}
	if !out.ok {
		if IsGhCLIAuthError(out.stderr) {
			return "", errors.New(errGhNotAuthenticated)
		}
		if _, gqlErr := graphqlData(out.stdout); gqlErr != nil && strings.TrimSpace(out.stdout) != "" {
			return "", gqlErr
		}
		return "", fmt.Errorf("gh api graphql failed: %s", out.stderr)
	}
	return out.stdout, nil
}

func discussionListQuery(state *string) (string, error) {
	s := "open"
	if state != nil {
		s = *state
	}
	var states string
	switch s {
	case "open":
		states = "states: [OPEN], "
	case "closed":
		states = "states: [CLOSED], "
	case "all":
	default:
		return "", fmt.Errorf("Invalid discussion state: %s", s)
	}
	return fmt.Sprintf("query($owner: String!, $name: String!, $after: String) { repository(owner: $owner, name: $name) { hasDiscussionsEnabled discussions(first: %d, after: $after, %sorderBy: {field: UPDATED_AT, direction: DESC}) { totalCount pageInfo { endCursor hasNextPage } nodes { %s comments { totalCount } } } } }",
		discussionPageSize, states, discussionFields), nil
}

func discussionSearchQuery() string {
	return fmt.Sprintf("query($q: String!) { search(type: DISCUSSION, query: $q, first: 30) { nodes { ... on Discussion { %s comments { totalCount } } } } }", discussionFields)
}

func discussionDetailQuery() string {
	return fmt.Sprintf("query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { discussion(number: $number) { %s comments(first: 100) { totalCount nodes { author { login } body createdAt isAnswer replies(first: 50) { nodes { author { login } body createdAt } } } } } } }", discussionFields)
}

// ListDiscussions mirrors list_github_discussions: one page, most recently
// updated first. A repository with discussions disabled gives an empty page.
func ListDiscussions(rt *core.Runtime, projectPath string, state, after *string) (DiscussionPage, error) {
	if gitlabFor(projectPath) != nil {
		return DiscussionPage{Discussions: []Discussion{}}, nil
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return DiscussionPage{}, err
	}
	query, err := discussionListQuery(state)
	if err != nil {
		return DiscussionPage{}, err
	}
	vars := []graphqlVar{{name: "owner", value: id.Owner}, {name: "name", value: id.Repo}}
	if after != nil {
		vars = append(vars, graphqlVar{name: "after", value: *after})
	}
	stdout, err := runGhGraphQL(rt, projectPath, query, vars...)
	if err != nil {
		return DiscussionPage{}, err
	}
	return parseDiscussionListResponse(stdout)
}

// SearchDiscussions mirrors search_github_discussions.
func SearchDiscussions(rt *core.Runtime, projectPath, query string) ([]Discussion, error) {
	if gitlabFor(projectPath) != nil {
		return []Discussion{}, nil
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return nil, err
	}
	search := fmt.Sprintf("repo:%s/%s %s", id.Owner, id.Repo, strings.TrimSpace(query))
	stdout, err := runGhGraphQL(rt, projectPath, discussionSearchQuery(), graphqlVar{name: "q", value: search})
	if err != nil {
		return nil, err
	}
	return parseDiscussionSearchResponse(stdout)
}

// GetDiscussion mirrors get_github_discussion.
func GetDiscussion(rt *core.Runtime, projectPath string, number uint32) (DiscussionDetail, error) {
	if gitlabFor(projectPath) != nil {
		return DiscussionDetail{}, errors.New("Discussions are not available for GitLab projects.")
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return DiscussionDetail{}, err
	}
	stdout, err := runGhGraphQL(rt, projectPath, discussionDetailQuery(),
		graphqlVar{name: "owner", value: id.Owner}, graphqlVar{name: "name", value: id.Repo},
		graphqlVar{name: "number", value: strconv.FormatUint(uint64(number), 10), isInt: true})
	if err != nil {
		return DiscussionDetail{}, err
	}
	return parseDiscussionDetailResponse(stdout, number)
}

// =============================================================================
// Context references and files
// =============================================================================

// combinedDiscussionRefs is the session's discussion refs plus the
// worktree's; read errors give no refs.
func combinedDiscussionRefs(rt *core.Runtime, sessionID, worktreeID string) []string {
	keys := sessionRefsOrEmpty(rt, RefDiscussions, sessionID)
	if worktreeID != "" && worktreeID != sessionID {
		for _, key := range sessionRefsOrEmpty(rt, RefDiscussions, worktreeID) {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	return keys
}

// DiscussionContextPaths lists the existing discussion context files of a
// session and its worktree.
func DiscussionContextPaths(rt *core.Runtime, sessionID, worktreeID string) []string {
	paths := []string{}
	for _, key := range combinedDiscussionRefs(rt, sessionID, worktreeID) {
		i := strings.LastIndex(key, "-")
		if i < 0 {
			continue
		}
		n, err := strconv.ParseUint(key[i+1:], 10, 32)
		if err != nil {
			continue
		}
		path := filepath.Join(ContextsDir(rt), discussionFileName(key[:i], uint32(n)))
		if _, err := os.Stat(path); err == nil {
			paths = append(paths, path)
		}
	}
	return paths
}

func loadedDiscussionFromFile(content string, number uint32, owner, repo string) LoadedDiscussionContext {
	title, ok := titleFromFirstLine(content, "# GitHub Discussion #")
	if !ok {
		title = fmt.Sprintf("Discussion #%d", number)
	}
	return LoadedDiscussionContext{
		Number: number, Title: title, CommentCount: strings.Count(content, "\n### @"), RepoOwner: owner, RepoName: repo,
	}
}

// LoadDiscussionContext fetches a discussion and saves it as a context of sessionID.
func LoadDiscussionContext(rt *core.Runtime, sessionID string, number uint32, projectPath string) (LoadedDiscussionContext, error) {
	detail, err := GetDiscussion(rt, projectPath, number)
	if err != nil {
		return LoadedDiscussionContext{}, err
	}
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return LoadedDiscussionContext{}, err
	}
	if err := writeContextFile(rt, discussionFileName(id.Key(), number), detail.Content, "discussion"); err != nil {
		return LoadedDiscussionContext{}, err
	}
	if err := AddReference(rt, RefDiscussions, NumberedKey(id.Key(), number), sessionID); err != nil {
		return LoadedDiscussionContext{}, err
	}
	return loadedDiscussionFromFile(detail.Content, number, id.Owner, id.Repo), nil
}

// ListLoadedDiscussionContexts lists the discussion contexts of a session
// and its worktree, by number.
func ListLoadedDiscussionContexts(rt *core.Runtime, sessionID string, worktreeID *string) ([]LoadedDiscussionContext, error) {
	wt := ""
	if worktreeID != nil {
		wt = *worktreeID
	}
	contexts := []LoadedDiscussionContext{}
	for _, key := range combinedDiscussionRefs(rt, sessionID, wt) {
		owner, repo, number, ok := parseContextKey(key)
		if !ok {
			continue
		}
		content, err := os.ReadFile(contextFile(rt, discussionFileName(owner+"-"+repo, number)))
		if err != nil {
			continue
		}
		contexts = append(contexts, loadedDiscussionFromFile(string(content), number, owner, repo))
	}
	sort.SliceStable(contexts, func(i, j int) bool { return contexts[i].Number < contexts[j].Number })
	return contexts, nil
}

// RemoveDiscussionContext drops a session's discussion context, deleting the
// file when no session uses it any more.
func RemoveDiscussionContext(rt *core.Runtime, sessionID string, number uint32, projectPath string) error {
	return removeNumberedContext(rt, RefDiscussions, sessionID, number, projectPath, discussionFileName, "discussion")
}

// DiscussionContextContent reads the shared discussion context file. The
// command carries no worktree ID, so it does not check the session's refs.
func DiscussionContextContent(rt *core.Runtime, number uint32, projectPath string) (string, error) {
	id, err := RepoIdentifierFor(projectPath)
	if err != nil {
		return "", err
	}
	content, err := os.ReadFile(contextFile(rt, discussionFileName(id.Key(), number)))
	if err != nil {
		return "", fmt.Errorf("Discussion context file not found for discussion #%d", number)
	}
	return string(content), nil
}
