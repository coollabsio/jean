package orbit

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

// Orbit tasks through the Orbit public API (<instance>/api/public/v1). An
// API token is bound to one workspace and a set of approved projects. Task
// JSON has the shape of a Linear issue, so the frontend shares the issue list
// UI; the extra fields (projectId, workspaceId, instanceUrl) identify a task
// across Orbit instances and workspaces.

// =============================================================================
// Types (frontend contract: src/types/orbit.ts)
// =============================================================================

// Status is the task state. Category is the Orbit status category:
// unstarted, started, completed, cancelled, duplicate.
type Status struct {
	Name     string `json:"name"`
	Category string `json:"type"`
	Color    string `json:"color"`
}

// Label is an Orbit label.
type Label struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// User is a workspace member or a service account.
type User struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// Task is OrbitTask. Priority uses Linear's scale (0 none, 1 urgent, 2 high,
// 3 medium, 4 low).
type Task struct {
	ID            string  `json:"id"`
	Identifier    string  `json:"identifier"`
	Title         string  `json:"title"`
	Description   *string `json:"description,omitempty"`
	State         Status  `json:"state"`
	Labels        []Label `json:"labels"`
	Assignee      *User   `json:"assignee,omitempty"`
	CreatedAt     string  `json:"createdAt"`
	UpdatedAt     string  `json:"updatedAt"`
	URL           string  `json:"url"`
	Priority      uint32  `json:"priority"`
	PriorityLabel string  `json:"priorityLabel"`
	ProjectID     string  `json:"projectId"`
	WorkspaceID   string  `json:"workspaceId"`
	InstanceURL   string  `json:"instanceUrl"`
}

// MarshalJSON writes missing labels as [], not null.
func (t Task) MarshalJSON() ([]byte, error) {
	type plain Task
	p := plain(t)
	if p.Labels == nil {
		p.Labels = []Label{}
	}
	return json.Marshal(p)
}

// Comment is an Orbit task comment.
type Comment struct {
	Body      string `json:"body"`
	User      *User  `json:"user,omitempty"`
	CreatedAt string `json:"createdAt"`
}

// TaskDetail is a task with its comments, oldest first. The frontend passes it
// back as orbitContext when it creates a worktree from a task.
type TaskDetail struct {
	Task
	Comments []Comment `json:"comments"`
}

// MarshalJSON writes missing lists as [], not null. Task's MarshalJSON would
// otherwise be promoted and drop the comments.
func (d TaskDetail) MarshalJSON() ([]byte, error) {
	type plainTask Task
	p := struct {
		plainTask
		Comments []Comment `json:"comments"`
	}{plainTask(d.Task), d.Comments}
	if p.Labels == nil {
		p.Labels = []Label{}
	}
	if p.Comments == nil {
		p.Comments = []Comment{}
	}
	return json.Marshal(p)
}

// TaskPage is one page of tasks. NextCursor is null on the last page.
type TaskPage struct {
	Items      []Task  `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// Workspace is an Orbit workspace.
type Workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Project is an Orbit project the token can use. Key prefixes task
// identifiers ("ENG").
type Project struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Key   string `json:"key"`
	Color string `json:"color"`
}

// LoadedTaskContext is LoadedOrbitTaskContext.
type LoadedTaskContext struct {
	TaskID       string  `json:"taskId"`
	Identifier   string  `json:"identifier"`
	Title        string  `json:"title"`
	CommentCount int     `json:"commentCount"`
	ProjectName  string  `json:"projectName"`
	URL          *string `json:"url,omitempty"`
	WorkspaceID  string  `json:"workspaceId"`
	InstanceURL  string  `json:"instanceUrl"`
}

// TaskContextContent is OrbitTaskContextContent.
// WorkspaceID and InstanceURL scope TaskID: the same task ID can be loaded from
// several workspaces or instances.
type TaskContextContent struct {
	TaskID      string `json:"taskId"`
	Identifier  string `json:"identifier"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	WorkspaceID string `json:"workspaceId"`
	InstanceURL string `json:"instanceUrl"`
}

// Orbit API JSON (snake_case).

type apiPage[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

type apiTask struct {
	ID          string   `json:"id"`
	ProjectID   string   `json:"project_id"`
	StatusID    string   `json:"status_id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Priority    string   `json:"priority"`
	AssigneeIDs []string `json:"assignee_ids"`
	LabelIDs    []string `json:"label_ids"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	CompletedAt *string  `json:"completed_at"`
	Identifier  string   `json:"identifier"`
	URL         string   `json:"url"`
}

type apiStatus struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Category string `json:"category"`
}

type apiLabel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type apiMember struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
}

type apiComment struct {
	AuthorID             string `json:"author_id"`
	AuthorServiceAccount *struct {
		Name string `json:"name"`
	} `json:"author_service_account"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

type apiProject struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Key   string `json:"key"`
	Color string `json:"color"`
}

type apiMe struct {
	Workspace  *Workspace  `json:"workspace"`
	Workspaces []Workspace `json:"workspaces"`
}

type apiProblem struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// =============================================================================
// Validation and URLs
// =============================================================================

// CloudURL is the Orbit instance used when no base URL is configured.
const CloudURL = "https://app.orbit.so"

const (
	pageSize       = 50
	lookupPageSize = 100
	maxLookupPages = 10
	maxComments    = 500
	lookupTTL      = 5 * time.Minute
	maxErrorText   = 300
)

var (
	uuidRe       = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	identifierRe = regexp.MustCompile(`^([A-Za-z0-9]{1,16})-([0-9]{1,18})$`)
)

func isUUID(s string) bool { return uuidRe.MatchString(s) }

// ParseIdentifier normalizes a task identifier ("eng-12" -> "ENG-12").
func ParseIdentifier(input string) (string, bool) {
	m := identifierRe.FindStringSubmatch(strings.TrimSpace(input))
	if m == nil {
		return "", false
	}
	n, err := strconv.ParseUint(m[2], 10, 64)
	if err != nil || n == 0 {
		return "", false
	}
	return fmt.Sprintf("%s-%d", strings.ToUpper(m[1]), n), true
}

// ParseBaseURL parses an Orbit URL that the user entered; empty means Orbit
// Cloud. It accepts only https URLs (http only for loopback hosts, so the
// bearer token never crosses the network in plaintext) without credentials,
// lowercases the host, drops a default port and strips a trailing
// /api/public/v1 or /api, so users can paste the app URL or the API URL. The
// result has no trailing slash.
func ParseBaseURL(raw string) (*url.URL, error) { return parseURL(raw, true) }

// parseInstanceURL parses a canonical instance URL (a stored project setting
// or a task's instanceUrl). It does not strip API suffixes again, so an
// instance served under a path such as /api keeps its path.
func parseInstanceURL(raw string) (*url.URL, error) { return parseURL(raw, false) }

func parseURL(raw string, stripAPI bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = CloudURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return nil, errors.New("Orbit base URL is not a valid URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("Orbit base URL must start with http:// or https://")
	}
	if u.Opaque != "" || u.Hostname() == "" {
		return nil, errors.New("Orbit base URL must include a host")
	}
	if u.User != nil {
		return nil, errors.New("Orbit base URL must not contain credentials")
	}
	host := strings.ToLower(u.Hostname())
	if scheme == "http" && !isLoopbackHost(host) {
		return nil, errors.New("Orbit base URL must use https:// (http:// is allowed only for localhost)")
	}
	if port := u.Port(); port != "" && !(scheme == "http" && port == "80" || scheme == "https" && port == "443") {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	p := strings.TrimRight(u.EscapedPath(), "/")
	if stripAPI {
		if s, ok := strings.CutSuffix(p, "/api/public/v1"); ok {
			p = s
		} else if s, ok := strings.CutSuffix(p, "/api"); ok {
			p = s
		}
	}
	out := &url.URL{Scheme: scheme, Host: host}
	setEscapedPath(out, strings.TrimRight(p, "/"))
	return out, nil
}

// isLoopbackHost reports whether host is localhost, a *.localhost name or a
// loopback IP address.
func isLoopbackHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NormalizeInstanceURL is the normalized instance URL of a user-entered URL,
// as tasks and worktree links carry it ("https://app.orbit.so").
func NormalizeInstanceURL(raw string) (string, error) {
	u, err := ParseBaseURL(raw)
	if err != nil {
		return "", err
	}
	return u.String(), nil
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

// apiURL is <instance>/api/public/v1/<segments> with each segment
// percent-encoded. "." and ".." segments are skipped.
func apiURL(base *url.URL, query url.Values, segments ...string) string {
	p := base.EscapedPath() + "/api/public/v1"
	for _, s := range segments {
		if s == "." || s == ".." {
			continue
		}
		p += "/" + url.PathEscape(s)
	}
	out := *base
	setEscapedPath(&out, p)
	out.RawQuery = query.Encode()
	return out.String()
}

// GenerateBranchName returns "orbit-<identifier lowercased>-<title slug>".
func GenerateBranchName(identifier, title string) string {
	return fmt.Sprintf("orbit-%s-%s", strings.ToLower(identifier), github.SlugifyIssueTitle(title))
}

// TaskLink is the worktree link of a task, or false when the task does not
// carry a valid instance URL, workspace ID and task ID.
func TaskLink(detail TaskDetail) (projects.OrbitTaskLink, bool) {
	u, err := parseInstanceURL(detail.InstanceURL)
	if err != nil || detail.InstanceURL == "" || !isUUID(detail.WorkspaceID) || !isUUID(detail.ID) {
		return projects.OrbitTaskLink{}, false
	}
	return projects.OrbitTaskLink{
		InstanceURL: u.String(),
		WorkspaceID: strings.ToLower(detail.WorkspaceID),
		TaskID:      strings.ToLower(detail.ID),
		Identifier:  detail.Identifier,
		URL:         detail.URL,
	}, true
}

// =============================================================================
// Config
// =============================================================================

// config is the Orbit config resolved from project settings, then global
// preferences.
type config struct {
	token       string
	baseURL     *url.URL
	workspaceID string   // empty: the token's workspace (GET /me)
	projectIDs  []string // empty: every project the token can use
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
	var settings projects.OrbitProjectSettings
	if project.Orbit != nil {
		settings = *project.Orbit
	}
	token := nonEmpty(settings.APIToken, prefs.OrbitAPIToken)
	if token == "" {
		return config{}, errors.New("No Orbit API token configured. Add one in Settings → Integrations.")
	}
	// The project setting is stored canonical (normalizeSettings); the global
	// preference is stored as the user entered it.
	var base *url.URL
	var err error
	if b := nonEmpty(settings.BaseURL); b != "" {
		base, err = parseInstanceURL(b)
	} else {
		base, err = ParseBaseURL(nonEmpty(prefs.OrbitBaseURL))
	}
	if err != nil {
		return config{}, err
	}
	workspaceID := nonEmpty(settings.WorkspaceID)
	if workspaceID != "" && !isUUID(workspaceID) {
		return config{}, errors.New("Invalid Orbit workspace ID")
	}
	projectIDs, err := normalizeProjectIDs(settings.ProjectIDs)
	if err != nil {
		return config{}, err
	}
	return config{token: token, baseURL: base, workspaceID: strings.ToLower(workspaceID), projectIDs: projectIDs}, nil
}

// normalizeProjectIDs trims, lowercases and dedupes project IDs, dropping
// blanks. It rejects IDs that are not UUIDs.
func normalizeProjectIDs(ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		id = strings.ToLower(strings.TrimSpace(id))
		if id == "" || slices.Contains(out, id) {
			continue
		}
		if !isUUID(id) {
			return nil, errors.New("Invalid Orbit project ID")
		}
		out = append(out, id)
	}
	return out, nil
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
			// No redirects: a redirect to another host would forward the bearer token.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		config: cfg,
	}
}

func (c *client) instanceURL() string { return c.config.baseURL.String() }

const (
	errNoAccess     = "Orbit API token has no access to this workspace or project."
	errTaskNotFound = "Orbit task not found or the token cannot use it."
)

// accessError is a 403 or 404: the token cannot use the resource. Other
// failures (network, 429, 5xx) are transient.
type accessError struct{ msg string }

func (e accessError) Error() string { return e.msg }

func isAccessError(err error) bool {
	var e accessError
	return errors.As(err, &e)
}

// redact removes the token from a message, in case a server echoes it.
func (c *client) redact(msg string) string {
	if c.config.token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, c.config.token, "[redacted]")
}

// get fetches one API resource into out. notFound is the message for a 404.
func (c *client) get(ctx context.Context, notFound string, query url.Values, out any, segments ...string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL(c.config.baseURL, query, segments...), nil)
	if err != nil {
		return fmt.Errorf("Could not connect to Orbit at %s: %v", c.instanceURL(), err)
	}
	req.Header.Set("Authorization", "Bearer "+c.config.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return errors.New(c.redact(fmt.Sprintf("Could not connect to Orbit at %s: %v", c.instanceURL(), err)))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return fmt.Errorf("Could not connect to Orbit at %s: %v", c.instanceURL(), err)
	}
	status := resp.StatusCode
	switch {
	case status >= 200 && status <= 299:
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("Failed to parse Orbit response: %v", err)
		}
		return nil
	case status >= 300 && status <= 399:
		return errors.New("Orbit API redirected the request. Check the Orbit base URL.")
	case status == http.StatusUnauthorized:
		return errors.New("Orbit API token is invalid or expired. Update it in Settings → Integrations.")
	case status == http.StatusForbidden:
		return accessError{errNoAccess}
	case status == http.StatusNotFound:
		return accessError{notFound}
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("Orbit rate limit reached. Try again in %d s.", retryAfterSeconds(resp.Header.Get("Retry-After"), time.Now()))
	}
	return errors.New(c.redact(fmt.Sprintf("Orbit API error (%d): %s", status, problemDetail(status, body))))
}

// problemDetail is the problem+json detail (else title), else a short plain
// body, else the status text. It is cut to maxErrorText characters.
func problemDetail(status int, body []byte) string {
	var p apiProblem
	text := ""
	if json.Unmarshal(body, &p) == nil {
		text = strings.TrimSpace(p.Detail)
		if text == "" {
			text = strings.TrimSpace(p.Title)
		}
	} else if t := strings.TrimSpace(string(body)); len([]rune(t)) <= maxErrorText {
		text = t
	}
	if text == "" {
		text = http.StatusText(status)
	}
	if r := []rune(text); len(r) > maxErrorText {
		text = string(r[:maxErrorText])
	}
	return text
}

// retryAfterSeconds parses Retry-After (seconds or an HTTP date); 60 when
// missing or not valid.
func retryAfterSeconds(value string, now time.Time) int64 {
	value = strings.TrimSpace(value)
	if n, err := strconv.ParseInt(value, 10, 64); err == nil && n >= 0 {
		return min(n, 24*60*60)
	}
	if at, err := http.ParseTime(value); err == nil && at.After(now) {
		return int64(at.Sub(now).Round(time.Second) / time.Second)
	}
	return 60
}

// listAll pages through a list endpoint (limit=100) for at most maxPages pages.
func listAll[T any](ctx context.Context, c *client, notFound string, maxPages int, segments ...string) ([]T, error) {
	var all []T
	var cursor *string
	for range maxPages {
		q := url.Values{"limit": {strconv.Itoa(lookupPageSize)}}
		if cursor != nil {
			q.Set("cursor", *cursor)
		}
		var page apiPage[T]
		if err := c.get(ctx, notFound, q, &page, segments...); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return all, nil
}

func (c *client) me(ctx context.Context) (apiMe, error) {
	var me apiMe
	err := c.get(ctx, errNoAccess, nil, &me, "me")
	return me, err
}

// workspace is the configured workspace, else the token's workspace.
func (c *client) workspace(ctx context.Context) (string, error) {
	if c.config.workspaceID != "" {
		return c.config.workspaceID, nil
	}
	me, err := c.me(ctx)
	if err != nil {
		return "", err
	}
	if me.Workspace == nil || !isUUID(me.Workspace.ID) {
		return "", errors.New("Orbit did not return the token's workspace")
	}
	return strings.ToLower(me.Workspace.ID), nil
}

// =============================================================================
// Lookups (statuses, labels, members), cached per instance, token and scope
// =============================================================================

type cacheEntry struct {
	at    time.Time
	value any
}

var lookupCache = struct {
	sync.Mutex
	m map[string]cacheEntry
}{m: map[string]cacheEntry{}}

func resetLookupCache() {
	lookupCache.Lock()
	lookupCache.m = map[string]cacheEntry{}
	lookupCache.Unlock()
}

// cached returns the value under key if younger than lookupTTL, else calls
// fetch and stores a successful result. Failures are not cached.
func cached[T any](key string, fetch func() (T, error)) (T, error) {
	lookupCache.Lock()
	e, ok := lookupCache.m[key]
	lookupCache.Unlock()
	if ok && time.Since(e.at) < lookupTTL {
		return e.value.(T), nil
	}
	v, err := fetch()
	if err != nil {
		return v, err
	}
	lookupCache.Lock()
	lookupCache.m[key] = cacheEntry{at: time.Now(), value: v}
	lookupCache.Unlock()
	return v, nil
}

// cacheKey scopes cached lookups by instance and token (hashed), so one
// token never sees another token's lookups.
func (c *client) cacheKey(parts ...string) string {
	sum := sha256.Sum256([]byte(c.config.token))
	return strings.Join(append([]string{c.instanceURL(), hex.EncodeToString(sum[:8])}, parts...), "|")
}

// lookups map IDs to statuses, labels and member names. Orbit IDs are UUIDs,
// so one map serves every project.
type lookups struct {
	statuses map[string]apiStatus
	labels   map[string]apiLabel
	members  map[string]string
}

// loadLookups fetches members and each project's statuses and labels in
// parallel. A failed lookup is logged and leaves its map empty.
func (c *client) loadLookups(ctx context.Context, workspaceID string, projectIDs []string) lookups {
	l := lookups{statuses: map[string]apiStatus{}, labels: map[string]apiLabel{}, members: map[string]string{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	wg.Go(func() {
		members, err := cached(c.cacheKey("members", workspaceID), func() ([]apiMember, error) {
			return listAll[apiMember](ctx, c, errNoAccess, maxLookupPages, "workspaces", workspaceID, "members")
		})
		if err != nil {
			log.Printf("Orbit: failed to list workspace members: %v", err)
		}
		mu.Lock()
		for _, m := range members {
			l.members[strings.ToLower(m.UserID)] = m.DisplayName
		}
		mu.Unlock()
	})
	for _, pid := range projectIDs {
		if !isUUID(pid) {
			continue
		}
		wg.Go(func() {
			statuses, err := cached(c.cacheKey("statuses", workspaceID, pid), func() ([]apiStatus, error) {
				return listAll[apiStatus](ctx, c, errNoAccess, maxLookupPages, "workspaces", workspaceID, "projects", pid, "statuses")
			})
			if err != nil {
				log.Printf("Orbit: failed to list statuses of project %s: %v", pid, err)
			}
			labels, err := cached(c.cacheKey("labels", workspaceID, pid), func() ([]apiLabel, error) {
				return listAll[apiLabel](ctx, c, errNoAccess, maxLookupPages, "workspaces", workspaceID, "projects", pid, "labels")
			})
			if err != nil {
				log.Printf("Orbit: failed to list labels of project %s: %v", pid, err)
			}
			mu.Lock()
			for _, s := range statuses {
				l.statuses[strings.ToLower(s.ID)] = s
			}
			for _, lb := range labels {
				l.labels[strings.ToLower(lb.ID)] = lb
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	return l
}

const defaultColor = "#94a3b8"

func priorityFromOrbit(priority string) (uint32, string) {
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

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// task maps an API task; unknown statuses, labels and members fall back to
// "Unknown", no label and no assignee.
func (l lookups) task(t apiTask, workspaceID, instanceURL string) Task {
	state := Status{Name: "Unknown", Category: "unstarted", Color: defaultColor}
	if s, ok := l.statuses[strings.ToLower(t.StatusID)]; ok {
		state = Status{Name: s.Name, Category: orDefault(s.Category, "unstarted"), Color: orDefault(s.Color, defaultColor)}
	} else if t.CompletedAt != nil {
		state.Category = "completed"
	}
	labels := []Label{}
	for _, id := range t.LabelIDs {
		if lb, ok := l.labels[strings.ToLower(id)]; ok {
			labels = append(labels, Label{Name: lb.Name, Color: orDefault(lb.Color, defaultColor)})
		}
	}
	var assignee *User
	for _, id := range t.AssigneeIDs {
		if name, ok := l.members[strings.ToLower(id)]; ok && name != "" {
			assignee = &User{Name: name, DisplayName: name}
			break
		}
	}
	var description *string
	if d := strings.TrimSpace(t.Description); d != "" {
		description = &d
	}
	priority, priorityLabel := priorityFromOrbit(t.Priority)
	return Task{
		ID:            t.ID,
		Identifier:    t.Identifier,
		Title:         t.Title,
		Description:   description,
		State:         state,
		Labels:        labels,
		Assignee:      assignee,
		CreatedAt:     t.CreatedAt,
		UpdatedAt:     t.UpdatedAt,
		URL:           t.URL,
		Priority:      priority,
		PriorityLabel: priorityLabel,
		ProjectID:     t.ProjectID,
		WorkspaceID:   workspaceID,
		InstanceURL:   instanceURL,
	}
}

func (l lookups) comment(cm apiComment) Comment {
	var user *User
	if cm.AuthorServiceAccount != nil && cm.AuthorServiceAccount.Name != "" {
		user = &User{Name: cm.AuthorServiceAccount.Name, DisplayName: cm.AuthorServiceAccount.Name}
	} else if name, ok := l.members[strings.ToLower(cm.AuthorID)]; ok && name != "" {
		user = &User{Name: name, DisplayName: name}
	}
	return Comment{Body: cm.Body, User: user, CreatedAt: cm.CreatedAt}
}

func isOpen(t Task) bool {
	switch t.State.Category {
	case "completed", "cancelled", "duplicate":
		return false
	}
	return true
}

// sortNewestFirst sorts by updatedAt, newest first.
func sortNewestFirst(tasks []Task) {
	at := func(s string) time.Time {
		t, _ := time.Parse(time.RFC3339Nano, s)
		return t
	}
	slices.SortStableFunc(tasks, func(a, b Task) int { return at(b.UpdatedAt).Compare(at(a.UpdatedAt)) })
}

// =============================================================================
// Tasks
// =============================================================================

// projectCursor is the opaque list_orbit_tasks cursor when several projects
// are selected: base64url JSON of project ID -> Orbit cursor ("" = first
// page). Finished and inaccessible projects are omitted; a project that
// failed transiently keeps its input cursor, so the next call retries it.
type projectCursor map[string]string

func encodeCursor(c projectCursor) *string {
	if len(c) == 0 {
		return nil
	}
	data, _ := json.Marshal(c)
	s := base64.RawURLEncoding.EncodeToString(data)
	return &s
}

func decodeCursor(s string) (projectCursor, error) {
	data, err := base64.RawURLEncoding.DecodeString(s)
	var c projectCursor
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	if err != nil {
		return nil, errors.New("Invalid Orbit task cursor")
	}
	return c, nil
}

type projectPage struct {
	projectID string
	tasks     []apiTask
	next      *string
	err       error
}

// fetchTasks requests one page of tasks per project ID in parallel ("" means
// no project filter). cursors gives each project's Orbit cursor.
func (c *client) fetchTasks(ctx context.Context, workspaceID string, projectIDs []string, cursors projectCursor, extra url.Values) []projectPage {
	pages := make([]projectPage, len(projectIDs))
	var wg sync.WaitGroup
	for i, pid := range projectIDs {
		wg.Go(func() {
			q := url.Values{"sort": {"updated_at"}, "order": {"desc"}, "limit": {strconv.Itoa(pageSize)}}
			for k, v := range extra {
				q[k] = v
			}
			if pid != "" {
				q.Set("project_id", pid)
			}
			if cur := cursors[pid]; cur != "" {
				q.Set("cursor", cur)
			}
			var page apiPage[apiTask]
			err := c.get(ctx, errNoAccess, q, &page, "workspaces", workspaceID, "tasks")
			pages[i] = projectPage{projectID: pid, tasks: page.Items, next: page.NextCursor, err: err}
		})
	}
	wg.Wait()
	return pages
}

// mergePages maps the tasks of every successful page. A failed project is
// logged and skipped; when every project failed, the first error is returned.
func (c *client) mergePages(ctx context.Context, workspaceID string, pages []projectPage) ([]Task, error) {
	var raw []apiTask
	var firstErr error
	failed := 0
	for _, p := range pages {
		if p.err != nil {
			failed++
			log.Printf("Orbit: skipping project %q: %v", p.projectID, p.err)
			if firstErr == nil {
				firstErr = p.err
			}
			continue
		}
		raw = append(raw, p.tasks...)
	}
	if len(pages) > 0 && failed == len(pages) {
		return nil, firstErr
	}
	var projectIDs []string
	for _, t := range raw {
		if pid := strings.ToLower(t.ProjectID); !slices.Contains(projectIDs, pid) {
			projectIDs = append(projectIDs, pid)
		}
	}
	l := c.loadLookups(ctx, workspaceID, projectIDs)
	tasks := make([]Task, 0, len(raw))
	for _, t := range raw {
		tasks = append(tasks, l.task(t, workspaceID, c.instanceURL()))
	}
	sortNewestFirst(tasks)
	return tasks, nil
}

func (c *client) listTasks(ctx context.Context, cursor string) (TaskPage, error) {
	workspaceID, err := c.workspace(ctx)
	if err != nil {
		return TaskPage{}, err
	}
	var projectIDs []string
	cursors := projectCursor{}
	if len(c.config.projectIDs) == 0 {
		// No project filter: one request, Orbit's cursor as is.
		projectIDs = []string{""}
		cursors[""] = cursor
	} else if cursor == "" {
		projectIDs = c.config.projectIDs
	} else {
		decoded, err := decodeCursor(cursor)
		if err != nil {
			return TaskPage{}, err
		}
		for _, pid := range c.config.projectIDs {
			if cur, ok := decoded[pid]; ok {
				projectIDs = append(projectIDs, pid)
				cursors[pid] = cur
			}
		}
		if len(projectIDs) == 0 {
			return TaskPage{Items: []Task{}}, nil
		}
	}
	pages := c.fetchTasks(ctx, workspaceID, projectIDs, cursors, nil)
	tasks, err := c.mergePages(ctx, workspaceID, pages)
	if err != nil {
		return TaskPage{}, err
	}
	open := tasks[:0]
	for _, t := range tasks {
		if isOpen(t) {
			open = append(open, t)
		}
	}
	var next *string
	if len(c.config.projectIDs) == 0 {
		if p := pages[0]; p.next != nil && *p.next != "" {
			next = p.next
		}
	} else {
		nextCursors := projectCursor{}
		for _, p := range pages {
			switch {
			case p.err != nil && !isAccessError(p.err):
				nextCursors[p.projectID] = cursors[p.projectID]
			case p.err == nil && p.next != nil && *p.next != "":
				nextCursors[p.projectID] = *p.next
			}
		}
		next = encodeCursor(nextCursors)
	}
	return TaskPage{Items: open, NextCursor: next}, nil
}

func (c *client) search(ctx context.Context, query string) ([]Task, error) {
	workspaceID, err := c.workspace(ctx)
	if err != nil {
		return nil, err
	}
	projectIDs := c.config.projectIDs
	if len(projectIDs) == 0 {
		projectIDs = []string{""}
	}
	pages := c.fetchTasks(ctx, workspaceID, projectIDs, nil, url.Values{"q": {query}})
	return c.mergePages(ctx, workspaceID, pages)
}

func (c *client) getTask(ctx context.Context, input string) (TaskDetail, error) {
	ref := strings.TrimSpace(input)
	if isUUID(ref) {
		ref = strings.ToLower(ref)
	} else if ident, ok := ParseIdentifier(ref); ok {
		ref = ident
	} else {
		return TaskDetail{}, errors.New("Invalid Orbit task ID or identifier")
	}
	workspaceID, err := c.workspace(ctx)
	if err != nil {
		return TaskDetail{}, err
	}
	var raw apiTask
	if err := c.get(ctx, errTaskNotFound, nil, &raw, "workspaces", workspaceID, "tasks", ref); err != nil {
		return TaskDetail{}, err
	}
	if !isUUID(raw.ID) {
		return TaskDetail{}, errors.New("Unexpected Orbit task response")
	}
	comments, err := listAll[apiComment](ctx, c, errTaskNotFound, maxComments/lookupPageSize, "workspaces", workspaceID, "tasks", raw.ID, "comments")
	if err != nil {
		return TaskDetail{}, err
	}
	l := c.loadLookups(ctx, workspaceID, []string{strings.ToLower(raw.ProjectID)})
	out := make([]Comment, 0, len(comments))
	for _, cm := range comments {
		out = append(out, l.comment(cm))
	}
	slices.SortStableFunc(out, func(a, b Comment) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
	return TaskDetail{Task: l.task(raw, workspaceID, c.instanceURL()), Comments: out}, nil
}

func (c *client) listWorkspaces(ctx context.Context) ([]Workspace, error) {
	me, err := c.me(ctx)
	if err != nil {
		return nil, err
	}
	out := []Workspace{}
	for _, w := range me.Workspaces {
		out = append(out, Workspace{ID: w.ID, Name: w.Name})
	}
	if len(out) == 0 && me.Workspace != nil {
		out = append(out, *me.Workspace)
	}
	return out, nil
}

func (c *client) listProjects(ctx context.Context, workspaceID string) ([]Project, error) {
	if workspaceID == "" {
		ws, err := c.workspace(ctx)
		if err != nil {
			return nil, err
		}
		workspaceID = ws
	} else if !isUUID(workspaceID) {
		return nil, errors.New("Invalid Orbit workspace ID")
	}
	raw, err := listAll[apiProject](ctx, c, errNoAccess, maxLookupPages, "workspaces", workspaceID, "projects")
	if err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(raw))
	for _, p := range raw {
		out = append(out, Project(p))
	}
	return out, nil
}
