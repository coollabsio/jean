package sentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Port of jean-core/src/projects/sentry_issues.rs: Sentry issues of the
// Sentry projects assigned to a Jean project, and Sentry issue context files.

const (
	defaultBaseURL           = "https://sentry.io"
	errOrgMembershipDisabled = "Sentry organization membership is disabled because the organization is over its member limit."
)

// =============================================================================
// Types
// =============================================================================

// Project is SentryProject.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// Organization is SentryOrganization. Its region links are read from the API
// but never serialized.
type Organization struct {
	ID    string             `json:"id"`
	Name  string             `json:"name"`
	Slug  string             `json:"slug"`
	links *organizationLinks // nil when the API sent none
}

type organizationLinks struct {
	RegionURL string `json:"regionUrl"`
}

// UnmarshalJSON also reads the unexported links.regionUrl.
func (o *Organization) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID    string             `json:"id"`
		Name  string             `json:"name"`
		Slug  string             `json:"slug"`
		Links *organizationLinks `json:"links"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*o = Organization{ID: raw.ID, Name: raw.Name, Slug: raw.Slug, links: raw.Links}
	return nil
}

// ProjectMapping is SentryProjectMapping: a Sentry project with its organization.
type ProjectMapping struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Slug         string       `json:"slug"`
	Organization Organization `json:"organization"`
}

// Issue is SentryIssue.
type Issue struct {
	ID        string  `json:"id"`
	ShortID   string  `json:"shortId"`
	Title     string  `json:"title"`
	Culprit   string  `json:"culprit"`
	Permalink string  `json:"permalink"`
	Level     string  `json:"level"`
	Status    string  `json:"status"`
	Count     string  `json:"count"`
	UserCount uint64  `json:"userCount"`
	FirstSeen string  `json:"firstSeen"`
	LastSeen  string  `json:"lastSeen"`
	Project   Project `json:"project"`
}

// IssueContext is SentryIssueContext: an issue rendered as context markdown.
// The frontend passes it as sentryContext when it creates a worktree.
type IssueContext struct {
	ID        string `json:"id"`
	ShortID   string `json:"shortId"`
	Title     string `json:"title"`
	Permalink string `json:"permalink"`
	Content   string `json:"content"`
}

// =============================================================================
// Config
// =============================================================================

type config struct {
	authToken   string
	links       []projects.SentryProjectLink
	projectName string
	baseURL     string
}

// authToken is the project's token, else the global one. projectID may be empty.
func authToken(rt *core.Runtime, projectID string) (string, error) {
	if projectID != "" {
		data, err := projects.LoadProjectsData(rt)
		if err != nil {
			return "", err
		}
		project := data.FindProject(projectID)
		if project == nil {
			return "", fmt.Errorf("Project not found: %s", projectID)
		}
		if t := project.SentryAuthToken; t != nil && strings.TrimSpace(*t) != "" {
			return *t, nil
		}
	}
	prefs, err := preferences.Read(rt)
	if err != nil {
		return "", err
	}
	if t := prefs.SentryAuthToken; t != nil && strings.TrimSpace(*t) != "" {
		return *t, nil
	}
	return "", errors.New("No Sentry auth token configured. Add one in Settings → Integrations, or override per-project.")
}

func getConfig(ctx context.Context, rt *core.Runtime, projectID string) (config, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return config{}, err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return config{}, fmt.Errorf("Project not found: %s", projectID)
	}
	links := project.EffectiveSentryLinks()
	if len(links) == 0 {
		return config{}, errors.New("No Sentry project configured. Add it in project settings.")
	}
	orgSlug := links[0].OrganizationSlug
	projectName := project.Name
	storedBaseURL := ""
	if project.SentryBaseURL != nil {
		if u, err := validateBaseURL(*project.SentryBaseURL); err == nil {
			storedBaseURL = u
		}
	}
	token, err := authToken(rt, projectID)
	if err != nil {
		return config{}, err
	}

	baseURL := storedBaseURL
	if baseURL == "" {
		var toPersist string
		baseURL, toPersist = pickRegionHost(resolveBaseURLForOrg(ctx, token, orgSlug))
		if toPersist != "" {
			cacheRegionHost(rt, projectID, orgSlug, token, toPersist)
		}
	}
	return config{authToken: token, links: links, projectName: projectName, baseURL: baseURL}, nil
}

// cacheRegionHost stores a resolved region host on the project. It reloads
// first: saving the snapshot from before the network request could overwrite
// project changes made meanwhile, and a changed org or token makes the host stale.
func cacheRegionHost(rt *core.Runtime, projectID, orgSlug, token, host string) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return
	}
	project := data.FindProject(projectID)
	if project == nil || project.SentryOrganizationSlug == nil || *project.SentryOrganizationSlug != orgSlug {
		return
	}
	if current, err := authToken(rt, projectID); err != nil || current != token {
		return
	}
	project.SentryBaseURL = &host
	if err := projects.SaveProjectsData(rt, data); err != nil {
		log.Printf("Failed to cache Sentry region host: %v", err)
	}
}

// =============================================================================
// HTTP
// =============================================================================

// transport is a variable so tests can serve sentry.io URLs locally.
var transport http.RoundTripper = http.DefaultTransport

func statusText(code int) string {
	text := http.StatusText(code)
	if text == "" {
		text = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, text)
}

func get(ctx context.Context, token string, u *url.URL, requiredScope string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("Sentry API request failed: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("Sentry API request failed: %v", err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, errors.New(errorMessage(resp.StatusCode, string(body), requiredScope))
	}
	if readErr != nil {
		return nil, fmt.Errorf("Failed to parse Sentry response: %v", readErr)
	}
	if !json.Valid(body) {
		var v any
		err := json.Unmarshal(body, &v)
		return nil, fmt.Errorf("Failed to parse Sentry response: %v", err)
	}
	return body, nil
}

func isDisabledOrgMembership(status int, body string) bool {
	if status != 401 && status != 403 {
		return false
	}
	lower := strings.ToLower(body)
	return strings.Contains(lower, "member-disabled-over-limit") || strings.Contains(lower, "organization over member limit")
}

func errorMessage(status int, body, requiredScope string) string {
	if isDisabledOrgMembership(status, body) {
		return errOrgMembershipDisabled
	}
	switch status {
	case 401, 403:
		return fmt.Sprintf("Sentry auth token is invalid or missing the %s scope. Update it in Settings → Integrations.", requiredScope)
	case 404:
		return "Sentry resource not found (organization, project, or issue). Check the slugs in project settings."
	}
	return fmt.Sprintf("Sentry API error (%s): %s", statusText(status), body)
}

// apiURL is <base>/api/0/<segments>/ with each segment percent-encoded and
// "." and ".." segments skipped, as rust-url's path_segments_mut does.
func apiURL(baseURL string, segments ...string) (*url.URL, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("Invalid Sentry API URL: %v", err)
	}
	if u.Opaque != "" || u.Host == "" {
		return nil, errors.New("Invalid Sentry API URL")
	}
	escaped := "/api/0"
	for _, s := range segments {
		if s == "." || s == ".." {
			continue
		}
		escaped += "/" + url.PathEscape(s)
	}
	escaped += "/"
	out := &url.URL{Scheme: u.Scheme, User: u.User, Host: u.Host}
	out.Path, _ = url.PathUnescape(escaped)
	out.RawPath = escaped
	return out, nil
}

// validateBaseURL accepts only https://sentry.io or https://<region>.sentry.io
// with no credentials, port, path, query or fragment.
func validateBaseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("Invalid Sentry region URL: %v", err)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", errors.New("Invalid Sentry region URL: missing host")
	}
	isSentryHost := host == "sentry.io" || strings.HasSuffix(host, ".sentry.io")
	port := u.Port()
	if !strings.EqualFold(u.Scheme, "https") || !isSentryHost || u.User != nil || (port != "" && port != "443") ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", errors.New("Invalid Sentry region URL")
	}
	return "https://" + host, nil
}

func projectsURL(org Organization) (*url.URL, error) {
	base := defaultBaseURL
	if org.links != nil {
		validated, err := validateBaseURL(org.links.RegionURL)
		if err != nil {
			return nil, err
		}
		base = validated
	}
	return apiURL(base, "organizations", org.Slug, "projects")
}

func fetchOrganizations(ctx context.Context, token string) ([]Organization, error) {
	u, err := apiURL(defaultBaseURL, "organizations")
	if err != nil {
		return nil, err
	}
	body, err := get(ctx, token, u, "org:read")
	if err != nil {
		return nil, err
	}
	var orgs []Organization
	if err := json.Unmarshal(body, &orgs); err != nil {
		return nil, fmt.Errorf("Unexpected Sentry organizations response: %v", err)
	}
	return orgs, nil
}

// resolveBaseURLForOrg resolves the org's region API host (issue IDs are region-scoped).
func resolveBaseURLForOrg(ctx context.Context, token, orgSlug string) (string, error) {
	orgs, err := fetchOrganizations(ctx, token)
	if err != nil {
		return "", err
	}
	return resolveBaseURL(orgs, orgSlug)
}

func resolveBaseURL(orgs []Organization, orgSlug string) (string, error) {
	for _, org := range orgs {
		if org.Slug != orgSlug {
			continue
		}
		if org.links == nil {
			return "", fmt.Errorf("Sentry organization %s has no region URL", orgSlug)
		}
		return validateBaseURL(org.links.RegionURL)
	}
	return "", fmt.Errorf("Sentry organization %s was not found", orgSlug)
}

// pickRegionHost returns the host to use and the host to cache. Only a
// resolved host is cached, so the default fallback is never mistaken for a
// resolved region.
func pickRegionHost(host string, err error) (use, persist string) {
	if err != nil {
		return defaultBaseURL, ""
	}
	return host, host
}

// =============================================================================
// Context markdown
// =============================================================================

func lookup(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func str(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func formatLatestEvent(event any) string {
	var b strings.Builder
	if msg, ok := str(lookup(event, "message")); ok && msg != "" {
		b.WriteString("## Latest Event\n\n")
		b.WriteString(msg)
		b.WriteString("\n\n")
	}
	if tags, ok := lookup(event, "tags").([]any); ok {
		var pairs []string
		for _, tag := range tags {
			k, ok1 := str(lookup(tag, "key"))
			v, ok2 := str(lookup(tag, "value"))
			if ok1 && ok2 {
				pairs = append(pairs, k+"="+v)
			}
		}
		if len(pairs) > 0 {
			b.WriteString("## Tags\n\n")
			b.WriteString(strings.Join(pairs, ", "))
			b.WriteString("\n\n")
		}
	}
	entries, ok := lookup(event, "entries").([]any)
	if !ok {
		return b.String()
	}
	for _, entry := range entries {
		if t, _ := str(lookup(entry, "type")); t != "exception" {
			continue
		}
		values, ok := lookup(entry, "data", "values").([]any)
		if !ok {
			continue
		}
		for _, exception := range values {
			excType, ok := str(lookup(exception, "type"))
			if !ok {
				excType = "Exception"
			}
			excValue, _ := str(lookup(exception, "value"))
			fmt.Fprintf(&b, "## %s\n\n%s\n\n", excType, excValue)

			frames, ok := lookup(exception, "stacktrace", "frames").([]any)
			if !ok || len(frames) == 0 {
				continue
			}
			b.WriteString("### Stack Trace\n\n```text\n")
			if len(frames) > 30 {
				frames = frames[len(frames)-30:]
			}
			for _, frame := range frames {
				filename, ok := str(lookup(frame, "filename"))
				if !ok {
					filename = "<unknown>"
				}
				function, ok := str(lookup(frame, "function"))
				if !ok {
					function = "<unknown>"
				}
				if line, ok := u64(lookup(frame, "lineNo")); ok {
					fmt.Fprintf(&b, "%s:%d in %s\n", filename, line, function)
				} else {
					fmt.Fprintf(&b, "%s in %s\n", filename, function)
				}
				if contextLine, ok := str(lookup(frame, "contextLine")); ok && strings.TrimSpace(contextLine) != "" {
					fmt.Fprintf(&b, "  %s\n", contextLine)
				}
			}
			b.WriteString("```\n\n")
		}
	}
	return b.String()
}

func u64(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(n.String(), 10, 64)
	return u, err == nil
}

func formatIssueContext(issue Issue, event any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Sentry Issue %s: %s\n\n- **Level**: %s\n- **Status**: %s\n- **Events**: %s\n- **Users**: %d\n- **First seen**: %s\n- **Last seen**: %s\n- **URL**: %s\n",
		issue.ShortID, issue.Title, issue.Level, issue.Status, issue.Count, issue.UserCount, issue.FirstSeen, issue.LastSeen, issue.Permalink)
	if issue.Culprit != "" {
		fmt.Fprintf(&b, "- **Culprit**: %s\n", issue.Culprit)
	}
	b.WriteString("\n---\n\n")
	b.WriteString(formatLatestEvent(event))
	b.WriteString("---\n\n*Investigate this Sentry issue and propose a solution.*\n")
	return b.String()
}

// GenerateBranchName mirrors generate_branch_name_from_sentry_issue:
// "sentry-<short id lowercased>-<title slug>".
func GenerateBranchName(shortID, title string) string {
	return fmt.Sprintf("sentry-%s-%s", strings.ToLower(shortID), github.SlugifyIssueTitle(title))
}

// =============================================================================
// API
// =============================================================================

func fetchProjects(ctx context.Context, token string) ([]ProjectMapping, error) {
	orgs, err := fetchOrganizations(ctx, token)
	if err != nil {
		return nil, err
	}
	mappings := []ProjectMapping{}
	for _, org := range orgs {
		u, err := projectsURL(org)
		if err != nil {
			return nil, err
		}
		u.RawQuery = "limit=100"
		body, err := get(ctx, token, u, "org:read")
		if err != nil {
			if err.Error() == errOrgMembershipDisabled {
				return nil, fmt.Errorf("Sentry organization '%s' is over its member limit, so its projects cannot be read.", org.Slug)
			}
			return nil, err
		}
		var list []Project
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, fmt.Errorf("Unexpected Sentry projects response: %v", err)
		}
		for _, p := range list {
			mappings = append(mappings, ProjectMapping{ID: p.ID, Name: p.Name, Slug: p.Slug, Organization: org})
		}
	}
	return mappings, nil
}

// TestAuthToken mirrors test_sentry_auth_token: the projects the token can read.
func TestAuthToken(ctx context.Context, token string) ([]ProjectMapping, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("Enter a Sentry auth token first.")
	}
	return fetchProjects(ctx, token)
}

// ListProjects mirrors list_sentry_projects.
func ListProjects(ctx context.Context, rt *core.Runtime, projectID string) ([]ProjectMapping, error) {
	token, err := authToken(rt, projectID)
	if err != nil {
		return nil, err
	}
	return fetchProjects(ctx, token)
}

func unresolvedIssueQuery(query *string) string {
	if query != nil {
		if q := strings.TrimSpace(*query); q != "" {
			return "is:unresolved " + q
		}
	}
	return "is:unresolved"
}

// mergeIssues sorts newest first (then by ID) and drops repeated IDs.
func mergeIssues(issues []Issue) []Issue {
	slices.SortStableFunc(issues, func(a, b Issue) int {
		if c := strings.Compare(b.LastSeen, a.LastSeen); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	seen := map[string]bool{}
	out := []Issue{}
	for _, issue := range issues {
		if !seen[issue.ID] {
			seen[issue.ID] = true
			out = append(out, issue)
		}
	}
	return out
}

// regionHostsForOrgs maps each org slug to its region host, falling back to
// sentry.io when regions cannot be resolved.
func regionHostsForOrgs(ctx context.Context, token string, orgSlugs []string) map[string]string {
	orgs, err := fetchOrganizations(ctx, token)
	if err != nil {
		log.Printf("Failed to resolve Sentry regions: %v", err)
		orgs = nil
	}
	hosts := map[string]string{}
	for _, slug := range orgSlugs {
		host, err := resolveBaseURL(orgs, slug)
		if err != nil {
			host = defaultBaseURL
		}
		hosts[slug] = host
	}
	return hosts
}

func orgSlugs(links []projects.SentryProjectLink) []string {
	slugs := make([]string, len(links))
	for i, l := range links {
		slugs[i] = l.OrganizationSlug
	}
	return slugs
}

func fetchLinkedProjectIssues(ctx context.Context, token, baseURL string, link projects.SentryProjectLink, query string) ([]Issue, error) {
	u, err := apiURL(baseURL, "projects", link.OrganizationSlug, link.ProjectSlug, "issues")
	if err != nil {
		return nil, err
	}
	u.RawQuery = "query=" + url.QueryEscape(query) + "&limit=100&sort=date"
	body, err := get(ctx, token, u, "event:read")
	if err != nil {
		return nil, err
	}
	var issues []Issue
	if err := json.Unmarshal(body, &issues); err != nil {
		return nil, fmt.Errorf("Unexpected Sentry issue response: %v", err)
	}
	return issues, nil
}

// ListIssues mirrors list_sentry_issues: unresolved issues of every assigned
// Sentry project, newest first. It fails only when no project loaded.
func ListIssues(ctx context.Context, rt *core.Runtime, projectID string, query *string) ([]Issue, error) {
	cfg, err := getConfig(ctx, rt, projectID)
	if err != nil {
		return nil, err
	}
	sentryQuery := unresolvedIssueQuery(query)
	hosts := regionHostsForOrgs(ctx, cfg.authToken, orgSlugs(cfg.links))
	var issues []Issue
	var firstErr error
	for _, link := range cfg.links {
		base, ok := hosts[link.OrganizationSlug]
		if !ok {
			base = cfg.baseURL
		}
		batch, err := fetchLinkedProjectIssues(ctx, cfg.authToken, base, link, sentryQuery)
		if err != nil {
			log.Printf("Failed to load Sentry issues for %s/%s: %v", link.OrganizationSlug, link.ProjectSlug, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		issues = append(issues, batch...)
	}
	if len(issues) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return mergeIssues(issues), nil
}

// GetIssue mirrors get_sentry_issue: the issue and its latest event rendered
// as context markdown. It tries each assigned org's region in turn.
func GetIssue(ctx context.Context, rt *core.Runtime, projectID, issueID string) (IssueContext, error) {
	cfg, err := getConfig(ctx, rt, projectID)
	if err != nil {
		return IssueContext{}, err
	}
	slugs := orgSlugs(cfg.links)
	hosts := regionHostsForOrgs(ctx, cfg.authToken, slugs)
	var baseURLs []string
	for _, slug := range slugs {
		if host, ok := hosts[slug]; ok && !slices.Contains(baseURLs, host) {
			baseURLs = append(baseURLs, host)
		}
	}
	if len(baseURLs) == 0 {
		baseURLs = []string{cfg.baseURL}
	}

	var lastErr error
	var loadedBase string
	var issueBody json.RawMessage
	for _, base := range baseURLs {
		u, err := apiURL(base, "issues", issueID)
		if err != nil {
			return IssueContext{}, err
		}
		body, err := get(ctx, cfg.authToken, u, "event:read")
		if err != nil {
			lastErr = err
			continue
		}
		loadedBase, issueBody = base, body
		break
	}
	if issueBody == nil {
		if lastErr == nil {
			lastErr = errors.New("Sentry issue was not found.")
		}
		return IssueContext{}, lastErr
	}
	var issue Issue
	if err := json.Unmarshal(issueBody, &issue); err != nil {
		return IssueContext{}, fmt.Errorf("Unexpected Sentry issue response: %v", err)
	}
	u, err := apiURL(loadedBase, "issues", issueID, "events", "latest")
	if err != nil {
		return IssueContext{}, err
	}
	eventBody, err := get(ctx, cfg.authToken, u, "event:read")
	if err != nil {
		return IssueContext{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(eventBody))
	dec.UseNumber()
	var event any
	_ = dec.Decode(&event)

	return IssueContext{
		ID:        issue.ID,
		ShortID:   issue.ShortID,
		Title:     issue.Title,
		Permalink: issue.Permalink,
		Content:   formatIssueContext(issue, event),
	}, nil
}
