package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Port of jean-core/src/projects/linear_issues.rs: Linear issues through the
// Linear GraphQL API, and Linear issue context files for sessions.

// =============================================================================
// Types
// =============================================================================

// IssueState is LinearIssueState.
type IssueState struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Color string `json:"color"`
}

// Label is LinearLabel.
type Label struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// User is LinearUser.
type User struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// Issue is LinearIssue.
type Issue struct {
	ID            string     `json:"id"`
	Identifier    string     `json:"identifier"`
	Title         string     `json:"title"`
	Description   *string    `json:"description"`
	State         IssueState `json:"state"`
	Labels        []Label    `json:"labels"`
	Assignee      *User      `json:"assignee"`
	CreatedAt     string     `json:"createdAt"`
	URL           string     `json:"url"`
	Priority      uint32     `json:"priority"`
	PriorityLabel string     `json:"priorityLabel"`
}

// Comment is LinearComment.
type Comment struct {
	Body      string `json:"body"`
	User      *User  `json:"user"`
	CreatedAt string `json:"createdAt"`
}

// IssueDetail is LinearIssueDetail: an issue with its comments.
type IssueDetail struct {
	Issue
	Comments []Comment `json:"comments"`
}

// IssueListResult is LinearIssueListResult.
type IssueListResult struct {
	Issues []Issue `json:"issues"`
}

// IssueContext is LinearIssueContext, which the frontend passes when it
// creates a worktree from a Linear issue.
type IssueContext struct {
	ID          string    `json:"id"`
	Identifier  string    `json:"identifier"`
	Title       string    `json:"title"`
	Description *string   `json:"description"`
	Comments    []Comment `json:"comments"`
}

// LoadedIssueContext is LoadedLinearIssueContext.
type LoadedIssueContext struct {
	Identifier   string  `json:"identifier"`
	Title        string  `json:"title"`
	CommentCount int     `json:"commentCount"`
	ProjectName  string  `json:"projectName"`
	URL          *string `json:"url"`
}

// Team is LinearTeam.
type Team struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
}

// IssueContextContent is LinearIssueContextContent: the markdown of one loaded
// context file.
type IssueContextContent struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Content    string `json:"content"`
}

// =============================================================================
// GraphQL client
// =============================================================================

// apiURL and transport are variables so tests can point them at a local server.
var (
	apiURL                      = "https://api.linear.app/graphql"
	transport http.RoundTripper = http.DefaultTransport
)

const maxContextImageBytes = 15 * 1024 * 1024

func httpClient() *http.Client { return &http.Client{Transport: transport} }

// statusText formats a status like reqwest's StatusCode Display ("401 Unauthorized").
func statusText(code int) string {
	text := http.StatusText(code)
	if text == "" {
		text = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, text)
}

func graphql(ctx context.Context, apiKey, query string, variables map[string]any) (map[string]any, error) {
	body := map[string]any{"query": query}
	if variables != nil {
		body["variables"] = variables
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("Linear API request failed: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("Linear API request failed: %v", err)
	}
	req.Header.Set("Authorization", apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("Linear API request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		text, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusUnauthorized {
			return nil, errors.New("Linear API key is invalid. Update it in project settings.")
		}
		return nil, fmt.Errorf("Linear API error (%s): %s", statusText(resp.StatusCode), text)
	}

	var raw map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("Failed to parse Linear response: %v", err)
	}
	if errs, ok := raw["errors"]; ok {
		var compact bytes.Buffer
		if json.Compact(&compact, errs) != nil {
			compact.Reset()
			compact.Write(errs)
		}
		return nil, fmt.Errorf("Linear GraphQL errors: %s", compact.String())
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		var value any
		dec := json.NewDecoder(bytes.NewReader(v))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("Failed to parse Linear response: %v", err)
		}
		out[k] = value
	}
	return out, nil
}

// =============================================================================
// JSON value helpers (serde_json::Value access)
// =============================================================================

func field(v any, key string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	value, ok := m[key]
	return value, ok
}

func strField(v any, key string) (string, bool) {
	value, _ := field(v, key)
	s, ok := value.(string)
	return s, ok
}

func path(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		var ok bool
		if v, ok = field(v, key); !ok {
			return nil, false
		}
	}
	return v, true
}

func arrayAt(v any, keys ...string) ([]any, bool) {
	value, ok := path(v, keys...)
	if !ok {
		return nil, false
	}
	arr, ok := value.([]any)
	return arr, ok
}

func u64Field(v any, key string) (uint64, bool) {
	value, _ := field(v, key)
	n, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(n.String(), 10, 64)
	return u, err == nil
}

// =============================================================================
// Helpers
// =============================================================================

// ParseIdentifierNumber extracts the number of a Linear identifier
// ("ENG-123" -> 123), or 0.
func ParseIdentifierNumber(identifier string) uint32 {
	i := strings.LastIndex(identifier, "-")
	if i < 0 {
		return 0
	}
	n, err := strconv.ParseUint(identifier[i+1:], 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

// GenerateBranchName mirrors generate_branch_name_from_linear_issue:
// "linear-<identifier lowercased>-<title slug>".
func GenerateBranchName(identifier, title string) string {
	return fmt.Sprintf("linear-%s-%s", strings.ToLower(identifier), github.SlugifyIssueTitle(title))
}

// FormatIssueContextMarkdown renders a Linear issue context file.
func FormatIssueContextMarkdown(detail IssueDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Linear Issue %s: %s\n\n", detail.Identifier, detail.Title)
	fmt.Fprintf(&b, "- **Status**: %s\n", detail.State.Name)
	fmt.Fprintf(&b, "- **Priority**: %s\n", detail.PriorityLabel)
	if len(detail.Labels) > 0 {
		names := make([]string, len(detail.Labels))
		for i, l := range detail.Labels {
			names[i] = l.Name
		}
		fmt.Fprintf(&b, "- **Labels**: %s\n", strings.Join(names, ", "))
	}
	if detail.Assignee != nil {
		fmt.Fprintf(&b, "- **Assignee**: %s\n", detail.Assignee.DisplayName)
	}
	fmt.Fprintf(&b, "- **URL**: %s\n", detail.URL)
	b.WriteString("\n---\n\n")
	b.WriteString("## Description\n\n")
	if detail.Description != nil && *detail.Description != "" {
		b.WriteString(*detail.Description)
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
			fmt.Fprintf(&b, "### %s (%s)\n\n", author, c.CreatedAt)
			b.WriteString(c.Body)
			b.WriteString("\n\n---\n\n")
		}
	}
	b.WriteString("---\n\n")
	b.WriteString("*Investigate this issue and propose a solution.*\n")
	return b.String()
}

// ContextToDetail mirrors linear_context_to_detail: the frontend's issue
// context as a detail with placeholder state, for formatting.
func ContextToDetail(ctx IssueContext) IssueDetail {
	comments := ctx.Comments
	if comments == nil {
		comments = []Comment{}
	}
	return IssueDetail{
		Issue: Issue{
			ID:            ctx.ID,
			Identifier:    ctx.Identifier,
			Title:         ctx.Title,
			Description:   ctx.Description,
			State:         IssueState{Name: "Unknown", Type: "started", Color: "#000000"},
			Labels:        []Label{},
			PriorityLabel: "No priority",
		},
		Comments: comments,
	}
}

// config is the Linear config resolved from the project and global preferences.
type config struct {
	apiKey      string
	projectName string
	teamID      string // empty: all teams
}

func getConfig(rt *core.Runtime, projectID string) (config, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return config{}, err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return config{}, fmt.Errorf("Project not found: %s", projectID)
	}
	cfg := config{projectName: project.Name}
	if project.LinearTeamID != nil {
		cfg.teamID = *project.LinearTeamID
	}
	if project.LinearAPIKey != nil && *project.LinearAPIKey != "" {
		cfg.apiKey = *project.LinearAPIKey
		return cfg, nil
	}
	prefs, err := preferences.Read(rt)
	if err != nil {
		return config{}, err
	}
	if prefs.LinearAPIKey != nil && *prefs.LinearAPIKey != "" {
		cfg.apiKey = *prefs.LinearAPIKey
		return cfg, nil
	}
	return config{}, errors.New("No Linear API key configured. Add one in Settings → Integrations, or override per-project.")
}

func parseUser(v any) *User {
	if v == nil {
		return nil
	}
	name, ok1 := strField(v, "name")
	display, ok2 := strField(v, "displayName")
	if !ok1 || !ok2 {
		return nil
	}
	return &User{Name: name, DisplayName: display}
}

// parseIssueNode mirrors parse_issue_node: false when a required field is missing.
func parseIssueNode(node any) (Issue, bool) {
	state, ok := field(node, "state")
	if !ok {
		return Issue{}, false
	}
	labels := []Label{}
	labelNodes, _ := arrayAt(node, "labels", "nodes")
	for _, l := range labelNodes {
		name, ok1 := strField(l, "name")
		color, ok2 := strField(l, "color")
		if ok1 && ok2 {
			labels = append(labels, Label{Name: name, Color: color})
		}
	}
	var assignee *User
	if a, ok := field(node, "assignee"); ok {
		assignee = parseUser(a)
	}

	var issue Issue
	var okID, okIdent, okTitle, okName, okType, okColor, okCreated, okURL, okPriority bool
	issue.ID, okID = strField(node, "id")
	issue.Identifier, okIdent = strField(node, "identifier")
	issue.Title, okTitle = strField(node, "title")
	if d, ok := strField(node, "description"); ok {
		issue.Description = &d
	}
	issue.State.Name, okName = strField(state, "name")
	issue.State.Type, okType = strField(state, "type")
	issue.State.Color, okColor = strField(state, "color")
	issue.Labels = labels
	issue.Assignee = assignee
	issue.CreatedAt, okCreated = strField(node, "createdAt")
	issue.URL, okURL = strField(node, "url")
	priority, okPriority := u64Field(node, "priority")
	issue.Priority = uint32(priority)
	issue.PriorityLabel = "No priority"
	if p, ok := strField(node, "priorityLabel"); ok {
		issue.PriorityLabel = p
	}
	if !(okID && okIdent && okTitle && okName && okType && okColor && okCreated && okURL && okPriority) {
		return Issue{}, false
	}
	return issue, true
}

func parseIssueNodes(nodes []any) []Issue {
	issues := []Issue{}
	for _, node := range nodes {
		if issue, ok := parseIssueNode(node); ok {
			issues = append(issues, issue)
		}
	}
	return issues
}

// =============================================================================
// GraphQL queries
// =============================================================================

const issueFields = `
            id
            identifier
            title
            description
            state { name type color }
            labels { nodes { name color } }
            assignee { name displayName }
            createdAt
            url
            priority
            priorityLabel
`

func teamFilter(teamID string) string {
	if teamID == "" {
		return ""
	}
	return `, team: { id: { eq: $teamId } }`
}

func buildListIssuesQuery(teamID string) string {
	vars := ""
	if teamID != "" {
		vars = "($teamId: ID!)"
	}
	return `query ListIssues` + vars + ` {
    issues(
        filter: {
            state: { type: { in: ["started", "unstarted", "backlog", "triage"] } }` + teamFilter(teamID) + `
        }
        orderBy: updatedAt
        first: 100
    ) {
        nodes {` + issueFields + `
        }
    }
}`
}

func buildSearchIssuesQuery(teamID string) string {
	vars := "($query: String!)"
	if teamID != "" {
		vars = "($query: String!, $teamId: ID!)"
	}
	return `query SearchIssues` + vars + ` {
    issueSearch(query: $query, first: 50, filter: {
        state: { type: { in: ["started", "unstarted", "backlog", "triage"] } }` + teamFilter(teamID) + `
    }) {
        nodes {` + issueFields + `
        }
    }
}`
}

const listTeamsQuery = `
query ListTeams {
    teams(first: 250) {
        nodes {
            id
            name
            key
        }
    }
}
`

func buildIssueByNumberQuery(teamID string) string {
	vars := "($number: Float!)"
	if teamID != "" {
		vars = "($number: Float!, $teamId: ID!)"
	}
	return `query GetIssueByNumber` + vars + ` {
    issues(
        filter: {
            number: { eq: $number }` + teamFilter(teamID) + `
        }
        first: 1
    ) {
        nodes {` + issueFields + `
        }
    }
}`
}

const getIssueQuery = `
query GetIssue($id: String!) {
    issue(id: $id) {
        id
        identifier
        title
        description
        state { name type color }
        labels { nodes { name color } }
        assignee { name displayName }
        createdAt
        url
        priority
        priorityLabel
        comments {
            nodes {
                body
                user { name displayName }
                createdAt
            }
        }
    }
}
`

// =============================================================================
// API
// =============================================================================

// ListTeams mirrors list_linear_teams.
func ListTeams(ctx context.Context, rt *core.Runtime, projectID string) ([]Team, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return nil, err
	}
	resp, err := graphql(ctx, cfg.apiKey, listTeamsQuery, nil)
	if err != nil {
		return nil, err
	}
	nodes, ok := arrayAt(resp, "data", "teams", "nodes")
	if !ok {
		return nil, errors.New("Unexpected Linear API response format")
	}
	teams := []Team{}
	for _, node := range nodes {
		id, ok1 := strField(node, "id")
		name, ok2 := strField(node, "name")
		key, ok3 := strField(node, "key")
		if ok1 && ok2 && ok3 {
			teams = append(teams, Team{ID: id, Name: name, Key: key})
		}
	}
	return teams, nil
}

// ListIssues mirrors list_linear_issues: active issues, newest update first.
func ListIssues(ctx context.Context, rt *core.Runtime, projectID string) (IssueListResult, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return IssueListResult{}, err
	}
	var variables map[string]any
	if cfg.teamID != "" {
		variables = map[string]any{"teamId": cfg.teamID}
	}
	resp, err := graphql(ctx, cfg.apiKey, buildListIssuesQuery(cfg.teamID), variables)
	if err != nil {
		return IssueListResult{}, err
	}
	nodes, ok := arrayAt(resp, "data", "issues", "nodes")
	if !ok {
		return IssueListResult{}, errors.New("Unexpected Linear API response format")
	}
	return IssueListResult{Issues: parseIssueNodes(nodes)}, nil
}

// SearchIssues mirrors search_linear_issues.
func SearchIssues(ctx context.Context, rt *core.Runtime, projectID, query string) ([]Issue, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return nil, err
	}
	variables := map[string]any{"query": query}
	if cfg.teamID != "" {
		variables["teamId"] = cfg.teamID
	}
	resp, err := graphql(ctx, cfg.apiKey, buildSearchIssuesQuery(cfg.teamID), variables)
	if err != nil {
		return nil, err
	}
	nodes, ok := arrayAt(resp, "data", "issueSearch", "nodes")
	if !ok {
		return nil, errors.New("Unexpected Linear search response format")
	}
	return parseIssueNodes(nodes), nil
}

// GetIssue mirrors get_linear_issue: one issue with its comments.
func GetIssue(ctx context.Context, rt *core.Runtime, projectID, issueID string) (IssueDetail, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return IssueDetail{}, err
	}
	resp, err := graphql(ctx, cfg.apiKey, getIssueQuery, map[string]any{"id": issueID})
	if err != nil {
		return IssueDetail{}, err
	}
	node, ok := path(resp, "data", "issue")
	if !ok {
		return IssueDetail{}, errors.New("Issue not found")
	}
	base, ok := parseIssueNode(node)
	if !ok {
		return IssueDetail{}, errors.New("Failed to parse Linear issue")
	}
	comments := []Comment{}
	commentNodes, _ := arrayAt(node, "comments", "nodes")
	for _, c := range commentNodes {
		body, ok1 := strField(c, "body")
		createdAt, ok2 := strField(c, "createdAt")
		if !ok1 || !ok2 {
			continue
		}
		var user *User
		if u, ok := field(c, "user"); ok {
			user = parseUser(u)
		}
		comments = append(comments, Comment{Body: body, User: user, CreatedAt: createdAt})
	}
	return IssueDetail{Issue: base, Comments: comments}, nil
}

// GetIssueByNumber mirrors get_linear_issue_by_number (#12 -> ENG-12). It
// returns nil when no issue has that number.
func GetIssueByNumber(ctx context.Context, rt *core.Runtime, projectID string, number int64) (*Issue, error) {
	cfg, err := getConfig(rt, projectID)
	if err != nil {
		return nil, err
	}
	variables := map[string]any{"number": number}
	if cfg.teamID != "" {
		variables["teamId"] = cfg.teamID
	}
	resp, err := graphql(ctx, cfg.apiKey, buildIssueByNumberQuery(cfg.teamID), variables)
	if err != nil {
		return nil, err
	}
	nodes, ok := arrayAt(resp, "data", "issues", "nodes")
	if !ok {
		return nil, errors.New("Unexpected Linear API response format")
	}
	if len(nodes) == 0 {
		return nil, nil
	}
	if issue, ok := parseIssueNode(nodes[0]); ok {
		return &issue, nil
	}
	return nil, nil
}
