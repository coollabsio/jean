package plane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Port of jean-core/src/projects/plane_issues.rs: Plane (https://plane.so)
// work items through the Plane REST API v1, which Plane Cloud and self-hosted
// Plane both serve. Work item JSON has the shape of a Linear issue, so the
// frontend shares the issue list UI between both providers.

// =============================================================================
// Types
// =============================================================================

// WorkItemState is PlaneWorkItemState. Group is the Plane state group:
// backlog, unstarted, started, completed, cancelled, triage.
type WorkItemState struct {
	Name  string `json:"name"`
	Group string `json:"type"`
	Color string `json:"color"`
}

// Label is PlaneLabel.
type Label struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// User is PlaneUser.
type User struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// WorkItem is PlaneWorkItem. Identifier is the human identifier ("PROJ-123");
// Priority uses Linear's scale (0 none, 1 urgent, 2 high, 3 medium, 4 low).
type WorkItem struct {
	ID            string        `json:"id"`
	Identifier    string        `json:"identifier"`
	Title         string        `json:"title"`
	Description   *string       `json:"description"`
	State         WorkItemState `json:"state"`
	Labels        []Label       `json:"labels"`
	Assignee      *User         `json:"assignee"`
	CreatedAt     string        `json:"createdAt"`
	URL           string        `json:"url"`
	Priority      uint32        `json:"priority"`
	PriorityLabel string        `json:"priorityLabel"`
}

// Comment is PlaneComment.
type Comment struct {
	Body      string `json:"body"`
	User      *User  `json:"user"`
	CreatedAt string `json:"createdAt"`
}

// WorkItemDetail is a work item with its comments. The frontend passes it back
// as planeContext when it creates a worktree from a work item.
type WorkItemDetail struct {
	WorkItem
	Comments []Comment `json:"comments"`
}

// MarshalJSON writes missing lists as [] (Rust's serde(default) Vec).
func (d WorkItemDetail) MarshalJSON() ([]byte, error) {
	type plain WorkItemDetail
	p := plain(d)
	if p.Labels == nil {
		p.Labels = []Label{}
	}
	if p.Comments == nil {
		p.Comments = []Comment{}
	}
	return json.Marshal(p)
}

// Project is PlaneProject. Identifier is the work item key ("PROJ").
type Project struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Identifier string `json:"identifier"`
}

// LoadedWorkItemContext is LoadedPlaneWorkItemContext.
type LoadedWorkItemContext struct {
	Identifier   string  `json:"identifier"`
	Title        string  `json:"title"`
	CommentCount int     `json:"commentCount"`
	ProjectName  string  `json:"projectName"`
	URL          *string `json:"url"`
}

// WorkItemContextContent is PlaneWorkItemContextContent.
type WorkItemContextContent struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Content    string `json:"content"`
}

// =============================================================================
// Validation and URL building
// =============================================================================

// CloudAPIURL is the Plane Cloud API, used when no base URL is configured.
const CloudAPIURL = "https://api.plane.so"

const (
	cloudAPIHost = "api.plane.so"
	cloudAppHost = "app.plane.so"
	// Without a Plane project filter, list work items from at most this many projects.
	maxUnfilteredProjects = 10
)

var activeStateGroups = []string{"backlog", "unstarted", "started", "triage"}

func isASCIIAlnum(r rune) bool {
	return r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
}

func allRunes(s string, ok func(rune) bool) bool {
	for _, r := range s {
		if !ok(r) {
			return false
		}
	}
	return true
}

// ParseIdentifier normalizes a work item identifier ("proj-12" -> "PROJ-12").
// It accepts only "<1-12 letters/digits>-<positive number>".
func ParseIdentifier(input string) (string, bool) {
	trimmed := strings.TrimSpace(input)
	i := strings.LastIndex(trimmed, "-")
	if i < 0 {
		return "", false
	}
	prefix, number := trimmed[:i], trimmed[i+1:]
	if prefix == "" || len(prefix) > 12 || !allRunes(prefix, isASCIIAlnum) {
		return "", false
	}
	if number == "" || !allRunes(number, func(r rune) bool { return r >= '0' && r <= '9' }) {
		return "", false
	}
	n, err := strconv.ParseUint(number, 10, 64)
	if err != nil || n == 0 {
		return "", false
	}
	return fmt.Sprintf("%s-%d", strings.ToUpper(prefix), n), true
}

func isValidWorkspaceSlug(slug string) bool {
	return slug != "" && len(slug) <= 64 &&
		allRunes(slug, func(r rune) bool { return isASCIIAlnum(r) || r == '-' || r == '_' })
}

// isValidID: Plane resource IDs are UUIDs.
func isValidID(id string) bool {
	return id != "" && len(id) <= 64 && allRunes(id, func(r rune) bool {
		return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' || r == '-'
	})
}

func requireID(id, what string) (string, error) {
	if isValidID(id) {
		return id, nil
	}
	return "", fmt.Errorf("Invalid Plane %s ID", what)
}

// ParseBaseURL parses the configured Plane base URL; empty means Plane Cloud.
// It accepts only http/https URLs without credentials and strips a trailing
// /api or /api/v1, so users can paste either the app URL or the API URL.
func ParseBaseURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = CloudAPIURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return nil, errors.New("Plane base URL is not a valid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("Plane base URL must start with http:// or https://")
	}
	if u.Opaque != "" || u.Hostname() == "" {
		return nil, errors.New("Plane base URL must include a host")
	}
	if u.User != nil {
		if _, hasPassword := u.User.Password(); u.User.Username() != "" || hasPassword {
			return nil, errors.New("Plane base URL must not contain credentials")
		}
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && !(scheme == "http" && port == "80" || scheme == "https" && port == "443") {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	p := strings.TrimRight(u.EscapedPath(), "/")
	if s, ok := strings.CutSuffix(p, "/api/v1"); ok {
		p = s
	} else if s, ok := strings.CutSuffix(p, "/api"); ok {
		p = s
	}
	if p == "" {
		p = "/"
	}
	out := &url.URL{Scheme: scheme, Host: host}
	setEscapedPath(out, p)
	return out, nil
}

func setEscapedPath(u *url.URL, escaped string) {
	if unescaped, err := url.PathUnescape(escaped); err == nil {
		u.Path = unescaped
		u.RawPath = escaped
	} else {
		u.Path = escaped
		u.RawPath = ""
	}
}

// joinSegments appends percent-encoded path segments and a trailing slash,
// which Plane requires (rust-url pop_if_empty().extend(segments).push("")).
// Like rust-url, "." and ".." segments are skipped.
func joinSegments(base *url.URL, segments ...string) *url.URL {
	p := strings.TrimSuffix(base.EscapedPath(), "/")
	for _, s := range segments {
		if s == "." || s == ".." {
			continue
		}
		p += "/" + url.PathEscape(s)
	}
	out := *base
	setEscapedPath(&out, p+"/")
	return &out
}

func apiURL(base *url.URL, workspace string, segments ...string) *url.URL {
	return joinSegments(base, append([]string{"api", "v1", "workspaces", workspace}, segments...)...)
}

// WorkItemWebURL is the browser URL of a work item. Plane Cloud serves the API
// and the app on different hosts.
func WorkItemWebURL(base *url.URL, workspace, identifier string) string {
	web := *base
	if web.Hostname() == cloudAPIHost {
		web.Host = cloudAppHost
	}
	return strings.TrimSuffix(joinSegments(&web, workspace, "browse", identifier).String(), "/")
}

// GenerateBranchName mirrors generate_branch_name_from_plane_work_item:
// "plane-<identifier lowercased>-<title slug>".
func GenerateBranchName(identifier, title string) string {
	return fmt.Sprintf("plane-%s-%s", strings.ToLower(identifier), github.SlugifyIssueTitle(title))
}

// =============================================================================
// Config
// =============================================================================

// config is the Plane config resolved from project settings, then global preferences.
type config struct {
	apiKey         string
	workspaceSlug  string
	baseURL        *url.URL
	planeProjectID string // empty: no project filter
}

func nonEmpty(values ...*string) string {
	for _, v := range values {
		if v != nil {
			if s := strings.TrimSpace(*v); s != "" {
				return s
			}
		}
	}
	return ""
}

func resolveConfig(project *projects.Project, prefs *preferences.AppPreferences) (config, error) {
	var settings projects.PlaneProjectSettings
	if project.Plane != nil {
		settings = *project.Plane
	}
	apiKey := nonEmpty(settings.APIKey, prefs.PlaneAPIKey)
	if apiKey == "" {
		return config{}, errors.New("No Plane API key configured. Add one in Settings → Integrations.")
	}
	slug := nonEmpty(settings.WorkspaceSlug, prefs.PlaneWorkspaceSlug)
	if slug == "" {
		return config{}, errors.New("No Plane workspace slug configured. Add one in Settings → Integrations.")
	}
	if !isValidWorkspaceSlug(slug) {
		return config{}, errors.New("Plane workspace slug may contain only letters, digits, '-' and '_'")
	}
	base, err := ParseBaseURL(nonEmpty(settings.BaseURL, prefs.PlaneBaseURL))
	if err != nil {
		return config{}, err
	}
	projectID := nonEmpty(settings.ProjectID)
	if projectID != "" {
		if _, err := requireID(projectID, "project"); err != nil {
			return config{}, err
		}
	}
	return config{apiKey: apiKey, workspaceSlug: slug, baseURL: base, planeProjectID: projectID}, nil
}

func loadProject(rt *core.Runtime, projectID string) (projects.Project, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return projects.Project{}, err
	}
	p := data.FindProject(projectID)
	if p == nil {
		return projects.Project{}, fmt.Errorf("Project not found: %s", projectID)
	}
	return *p, nil
}

func clientFor(rt *core.Runtime, projectID string) (*client, projects.Project, error) {
	project, err := loadProject(rt, projectID)
	if err != nil {
		return nil, projects.Project{}, err
	}
	prefs, err := preferences.Read(rt)
	if err != nil {
		return nil, projects.Project{}, err
	}
	cfg, err := resolveConfig(&project, &prefs)
	if err != nil {
		return nil, projects.Project{}, err
	}
	return newClient(cfg), project, nil
}

// =============================================================================
// Response parsing (serde_json::Value access)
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

func strOr(v any, key, fallback string) string {
	if s, ok := strField(v, key); ok {
		return s
	}
	return fallback
}

// resultsArray: paginated v1 endpoints return {"results": [...]}; some return a bare array.
func resultsArray(v any) []any {
	if arr, ok := v.([]any); ok {
		return arr
	}
	results, _ := field(v, "results")
	arr, _ := results.([]any)
	return arr
}

var (
	htmlBreakRe = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|li|h[1-6]|pre|blockquote)>`)
	htmlTagRe   = regexp.MustCompile(`<[^>]*>`)
)

// htmlToText converts Plane rich-text HTML to plain text. Entities are decoded
// one after another, &amp; last, as the Rust replace chain does.
func htmlToText(html string) string {
	text := htmlBreakRe.ReplaceAllString(html, "\n")
	text = htmlTagRe.ReplaceAllString(text, "")
	for _, pair := range [][2]string{{"&nbsp;", " "}, {"&lt;", "<"}, {"&gt;", ">"}, {"&quot;", "\""}, {"&#39;", "'"}, {"&amp;", "&"}} {
		text = strings.ReplaceAll(text, pair[0], pair[1])
	}
	return strings.TrimSpace(text)
}

// plainText prefers Plane's plain-text field, else converts the HTML field.
func plainText(node any, strippedKey, htmlKey string) *string {
	if s, ok := strField(node, strippedKey); ok {
		if s = strings.TrimSpace(s); s != "" {
			return &s
		}
	}
	if h, ok := strField(node, htmlKey); ok {
		if s := htmlToText(h); s != "" {
			return &s
		}
	}
	return nil
}

func parseUser(node any) *User {
	display, ok := strField(node, "display_name")
	if !ok {
		return nil
	}
	full := strings.TrimSpace(strOr(node, "first_name", "") + " " + strOr(node, "last_name", ""))
	if full == "" {
		full = display
	}
	return &User{Name: full, DisplayName: display}
}

func priorityFromPlane(priority string) (uint32, string) {
	switch priority {
	case "urgent":
		return 1, "Urgent"
	case "high":
		return 2, "High"
	case "medium":
		return 3, "Medium"
	case "low":
		return 4, "Low"
	}
	return 0, "No priority"
}

func unknownState() WorkItemState {
	return WorkItemState{Name: "Unknown", Group: "unstarted", Color: "#94a3b8"}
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

// parseWorkItem parses a v1 work item. state, labels and assignees are objects
// when the request used expand=state,labels,assignees, otherwise UUID strings.
func parseWorkItem(node any, projectIdentifier string, base *url.URL, workspace string) (WorkItem, bool) {
	seq, ok := u64Field(node, "sequence_id")
	if !ok {
		return WorkItem{}, false
	}
	identifier, ok := ParseIdentifier(fmt.Sprintf("%s-%d", projectIdentifier, seq))
	if !ok {
		return WorkItem{}, false
	}
	state := unknownState()
	if s, _ := field(node, "state"); s != nil {
		if _, isObj := s.(map[string]any); isObj {
			if name, ok := strField(s, "name"); ok {
				state = WorkItemState{Name: name, Group: strOr(s, "group", "unstarted"), Color: strOr(s, "color", "#94a3b8")}
			}
		}
	}
	labels := []Label{}
	if arr, ok := mustArray(node, "labels"); ok {
		for _, l := range arr {
			if name, ok := strField(l, "name"); ok {
				labels = append(labels, Label{Name: name, Color: strOr(l, "color", "#94a3b8")})
			}
		}
	}
	var assignee *User
	if arr, ok := mustArray(node, "assignees"); ok {
		for _, a := range arr {
			if assignee = parseUser(a); assignee != nil {
				break
			}
		}
	}
	priorityStr, ok := strField(node, "priority")
	if !ok {
		priorityStr = "none"
	}
	priority, priorityLabel := priorityFromPlane(priorityStr)
	id, okID := strField(node, "id")
	title, okTitle := strField(node, "name")
	if !okID || !okTitle {
		return WorkItem{}, false
	}
	return WorkItem{
		ID:            id,
		URL:           WorkItemWebURL(base, workspace, identifier),
		Identifier:    identifier,
		Title:         title,
		Description:   plainText(node, "description_stripped", "description_html"),
		State:         state,
		Labels:        labels,
		Assignee:      assignee,
		CreatedAt:     strOr(node, "created_at", ""),
		Priority:      priority,
		PriorityLabel: priorityLabel,
	}, true
}

func mustArray(v any, key string) ([]any, bool) {
	value, _ := field(v, key)
	arr, ok := value.([]any)
	return arr, ok
}

// parseSearchHit parses a search hit ({id, name, sequence_id, project__identifier}).
func parseSearchHit(node any, base *url.URL, workspace string) (WorkItem, bool) {
	projectIdentifier, ok := strField(node, "project__identifier")
	if !ok {
		return WorkItem{}, false
	}
	return parseWorkItem(node, projectIdentifier, base, workspace)
}

func parseComment(node any) (Comment, bool) {
	body := plainText(node, "comment_stripped", "comment_html")
	if body == nil {
		return Comment{}, false
	}
	var user *User
	for _, key := range []string{"actor_detail", "actor"} {
		if v, _ := field(node, key); v != nil {
			if _, isObj := v.(map[string]any); isObj {
				if user = parseUser(v); user != nil {
					break
				}
			}
		}
	}
	return Comment{Body: *body, User: user, CreatedAt: strOr(node, "created_at", "")}, true
}

func parseProject(node any) (Project, bool) {
	if archived, _ := field(node, "archived_at"); archived != nil {
		return Project{}, false
	}
	id, ok1 := strField(node, "id")
	name, ok2 := strField(node, "name")
	identifier, ok3 := strField(node, "identifier")
	if !ok1 || !ok2 || !ok3 {
		return Project{}, false
	}
	return Project{ID: id, Name: name, Identifier: identifier}, true
}

// =============================================================================
// HTTP client
// =============================================================================

// transport is a variable so tests can intercept requests.
var transport http.RoundTripper = http.DefaultTransport

type client struct {
	http   *http.Client
	config config
}

func newClient(cfg config) *client {
	return &client{
		http: &http.Client{
			Transport: transport,
			Timeout:   30 * time.Second,
			// No redirects: a redirect to another host would forward the X-API-Key header.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		config: cfg,
	}
}

type param struct{ key, value string }

// url builds an API URL with query pairs in order (form-urlencoded).
func (c *client) url(segments []string, query ...param) string {
	u := apiURL(c.config.baseURL, c.config.workspaceSlug, segments...)
	if len(query) > 0 {
		pairs := make([]string, len(query))
		for i, p := range query {
			pairs[i] = url.QueryEscape(p.key) + "=" + url.QueryEscape(p.value)
		}
		u.RawQuery = strings.Join(pairs, "&")
	}
	return u.String()
}

func statusText(code int) string {
	text := http.StatusText(code)
	if text == "" {
		text = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, text)
}

func (c *client) get(ctx context.Context, rawURL string) (any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("Plane API request failed: %v", err)
	}
	req.Header.Set("X-API-Key", c.config.apiKey)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Plane API request failed: %v", err)
	}
	defer resp.Body.Close()

	status := resp.StatusCode
	if status >= 300 && status <= 399 {
		return nil, errors.New("Plane API redirected the request. Check the Plane base URL.")
	}
	if status < 200 || status > 299 {
		switch status {
		case 401:
			return nil, errors.New("Plane API key is invalid. Update it in Settings → Integrations.")
		case 429:
			return nil, errors.New("Plane API rate limit reached (60 requests per minute). Try again in a minute.")
		case 403:
			return nil, errors.New("Plane API key has no access to this workspace or project.")
		case 404:
			return nil, errors.New("Plane resource not found. Check the workspace slug, project, and base URL.")
		}
		body, _ := io.ReadAll(resp.Body)
		text := []rune(string(body))
		if len(text) > 300 {
			text = text[:300]
		}
		return nil, fmt.Errorf("Plane API error (%s): %s", statusText(status), string(text))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse Plane response: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("Failed to parse Plane response: %v", err)
	}
	return value, nil
}

func (c *client) parseItem(node any, projectIdentifier string) (WorkItem, bool) {
	return parseWorkItem(node, projectIdentifier, c.config.baseURL, c.config.workspaceSlug)
}

func (c *client) listProjects(ctx context.Context) ([]Project, error) {
	value, err := c.get(ctx, c.url([]string{"projects"}, param{"per_page", "100"}))
	if err != nil {
		return nil, err
	}
	out := []Project{}
	for _, node := range resultsArray(value) {
		if p, ok := parseProject(node); ok {
			out = append(out, p)
		}
	}
	return out, nil
}

func (c *client) getProject(ctx context.Context, projectID string) (Project, error) {
	if _, err := requireID(projectID, "project"); err != nil {
		return Project{}, err
	}
	value, err := c.get(ctx, c.url([]string{"projects", projectID}))
	if err != nil {
		return Project{}, err
	}
	p, ok := parseProject(value)
	if !ok {
		return Project{}, errors.New("Unexpected Plane project response")
	}
	return p, nil
}

// listProjectWorkItems lists the active (not completed/cancelled) work items of one project.
func (c *client) listProjectWorkItems(ctx context.Context, project Project) ([]WorkItem, error) {
	if _, err := requireID(project.ID, "project"); err != nil {
		return nil, err
	}
	value, err := c.get(ctx, c.url([]string{"projects", project.ID, "work-items"},
		param{"expand", "state,labels,assignees"}, param{"order_by", "-updated_at"}, param{"per_page", "100"}))
	if err != nil {
		return nil, err
	}
	items := []WorkItem{}
	for _, node := range resultsArray(value) {
		item, ok := c.parseItem(node, project.Identifier)
		if !ok {
			continue
		}
		for _, g := range activeStateGroups {
			if item.State.Group == g {
				items = append(items, item)
				break
			}
		}
	}
	return items, nil
}

func (c *client) listWorkItems(ctx context.Context) ([]WorkItem, error) {
	var projectList []Project
	if c.config.planeProjectID != "" {
		p, err := c.getProject(ctx, c.config.planeProjectID)
		if err != nil {
			return nil, err
		}
		projectList = []Project{p}
	} else {
		all, err := c.listProjects(ctx)
		if err != nil {
			return nil, err
		}
		if len(all) > maxUnfilteredProjects {
			all = all[:maxUnfilteredProjects]
		}
		projectList = all
	}

	type result struct {
		items []WorkItem
		err   error
	}
	results := make([]result, len(projectList))
	var wg sync.WaitGroup
	for i, p := range projectList {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, err := c.listProjectWorkItems(ctx, p)
			results[i] = result{items, err}
		}()
	}
	wg.Wait()

	items := []WorkItem{}
	var firstErr error
	for _, r := range results {
		if r.err != nil {
			log.Printf("Failed to list Plane work items for a project: %v", r.err)
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		items = append(items, r.items...)
	}
	if firstErr != nil && len(items) == 0 {
		return nil, firstErr
	}
	return items, nil
}

func (c *client) search(ctx context.Context, query string) ([]WorkItem, error) {
	params := []param{{"search", query}, {"limit", "50"}}
	if c.config.planeProjectID != "" {
		params = append(params, param{"project_id", c.config.planeProjectID})
	}
	value, err := c.get(ctx, c.url([]string{"work-items", "search"}, params...))
	if err != nil {
		return nil, err
	}
	hits, ok := mustArray(value, "issues")
	if !ok {
		hits = resultsArray(value)
	}
	items := []WorkItem{}
	for _, node := range hits {
		if item, ok := parseSearchHit(node, c.config.baseURL, c.config.workspaceSlug); ok {
			items = append(items, item)
		}
	}
	return items, nil
}

func (c *client) getWorkItem(ctx context.Context, input string) (WorkItemDetail, error) {
	identifier, ok := ParseIdentifier(input)
	if !ok {
		return WorkItemDetail{}, fmt.Errorf("Invalid Plane work item identifier: %s", input)
	}
	projectIdentifier := identifier[:strings.LastIndex(identifier, "-")]
	value, err := c.get(ctx, c.url([]string{"work-items", identifier}, param{"expand", "state,labels,assignees"}))
	if err != nil {
		return WorkItemDetail{}, err
	}
	item, ok := c.parseItem(value, projectIdentifier)
	if !ok {
		return WorkItemDetail{}, errors.New("Unexpected Plane work item response")
	}
	projectID, ok := strField(value, "project")
	if !ok {
		return WorkItemDetail{}, errors.New("Plane work item has no project")
	}
	if _, err := requireID(projectID, "project"); err != nil {
		return WorkItemDetail{}, err
	}
	if _, err := requireID(item.ID, "work item"); err != nil {
		return WorkItemDetail{}, err
	}
	commentsValue, err := c.get(ctx, c.url([]string{"projects", projectID, "work-items", item.ID, "comments"},
		param{"expand", "actor"}, param{"per_page", "100"}))
	if err != nil {
		return WorkItemDetail{}, err
	}
	comments := []Comment{}
	for _, node := range resultsArray(commentsValue) {
		if c, ok := parseComment(node); ok {
			comments = append(comments, c)
		}
	}
	// The v1 comment list returns newest first; show them oldest first.
	slices.SortStableFunc(comments, func(a, b Comment) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
	return WorkItemDetail{WorkItem: item, Comments: comments}, nil
}
