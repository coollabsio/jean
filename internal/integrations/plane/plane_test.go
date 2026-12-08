package plane

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func cloud(t *testing.T) *url.URL {
	t.Helper()
	u, err := ParseBaseURL("")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func decode(t *testing.T, s string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func ptr(s string) *string { return &s }

func TestParseIdentifierNormalizesValidIdentifiers(t *testing.T) {
	for in, want := range map[string]string{"proj-12": "PROJ-12", "  WEB2-7 ": "WEB2-7"} {
		if got, ok := ParseIdentifier(in); !ok || got != want {
			t.Errorf("ParseIdentifier(%q) = %q, %v", in, got, ok)
		}
	}
}

func TestParseIdentifierRejectsUnsafeOrMalformedInput(t *testing.T) {
	for _, in := range []string{"", "PROJ", "PROJ-", "-12", "PROJ-0", "PROJ-+1", "PROJ-1a", "../x-1", "PR/OJ-1", "PROJ-1/../x", "ABCDEFGHIJKLM-1", "PR OJ-1"} {
		if got, ok := ParseIdentifier(in); ok {
			t.Errorf("ParseIdentifier(%q) = %q", in, got)
		}
	}
}

func TestBaseURLDefaultsToCloudAndStripsAPISuffix(t *testing.T) {
	if got := cloud(t).String(); got != "https://api.plane.so/" {
		t.Fatalf("cloud = %q", got)
	}
	for in, want := range map[string]string{
		" https://plane.example.com/api/v1/ ":       "https://plane.example.com/",
		"http://10.0.0.5:8080/plane/api?x=1#y":      "http://10.0.0.5:8080/plane",
		"HTTPS://Plane.Example.com:443/self/api/v1": "https://plane.example.com/self",
	} {
		u, err := ParseBaseURL(in)
		if err != nil || u.String() != want {
			t.Errorf("ParseBaseURL(%q) = %v, %v; want %q", in, u, err, want)
		}
	}
}

func TestBaseURLRejectsOtherSchemesAndCredentials(t *testing.T) {
	for _, in := range []string{"ftp://plane.example.com", "file:///etc/passwd", "javascript:alert(1)", "plane.example.com", "https://user:pass@plane.example.com"} {
		if _, err := ParseBaseURL(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

func TestAPIURLsEncodeSegmentsAndKeepBasePath(t *testing.T) {
	base, _ := ParseBaseURL("https://pm.example.com/plane")
	if got := apiURL(base, "my-team", "work-items", "PROJ-1").String(); got != "https://pm.example.com/plane/api/v1/workspaces/my-team/work-items/PROJ-1/" {
		t.Errorf("got %q", got)
	}
	if got := apiURL(cloud(t), "a b", "projects").String(); got != "https://api.plane.so/api/v1/workspaces/a%20b/projects/" {
		t.Errorf("got %q", got)
	}
	if got := apiURL(cloud(t), "acme", "..", "x/y").String(); got != "https://api.plane.so/api/v1/workspaces/acme/x%2Fy/" {
		t.Errorf("dot segments and slashes: got %q", got)
	}
}

func TestWebURLUsesAppHostOnCloudAndSameHostWhenSelfHosted(t *testing.T) {
	if got := WorkItemWebURL(cloud(t), "acme", "PROJ-3"); got != "https://app.plane.so/acme/browse/PROJ-3" {
		t.Errorf("got %q", got)
	}
	base, _ := ParseBaseURL("https://plane.example.com")
	if got := WorkItemWebURL(base, "acme", "PROJ-3"); got != "https://plane.example.com/acme/browse/PROJ-3" {
		t.Errorf("got %q", got)
	}
}

func TestBranchNameUsesPlanePrefix(t *testing.T) {
	if got := GenerateBranchName("PROJ-12", "Fix login bug"); got != "plane-proj-12-"+github.SlugifyIssueTitle("Fix login bug") {
		t.Fatalf("got %q", got)
	}
}

func TestParseWorkItemReadsExpandedFields(t *testing.T) {
	node := decode(t, `{
		"id": "0f1e2d3c-aaaa-bbbb-cccc-000000000001", "sequence_id": 42, "name": "Crash on save",
		"description_html": "<p>Steps &amp; more</p><p>line 2</p>", "description_stripped": "",
		"priority": "high", "created_at": "2026-11-01T10:00:00Z",
		"state": { "name": "In Progress", "group": "started", "color": "#f59e0b" },
		"labels": [{ "name": "bug", "color": "#ff0000" }],
		"assignees": [{ "display_name": "ana", "first_name": "Ana", "last_name": "B" }]
	}`)
	item, ok := parseWorkItem(node, "proj", cloud(t), "acme")
	want := WorkItem{
		ID: "0f1e2d3c-aaaa-bbbb-cccc-000000000001", Identifier: "PROJ-42", Title: "Crash on save",
		Description: ptr("Steps & more\nline 2"),
		State:       WorkItemState{Name: "In Progress", Group: "started", Color: "#f59e0b"},
		Labels:      []Label{{Name: "bug", Color: "#ff0000"}},
		Assignee:    &User{Name: "Ana B", DisplayName: "ana"},
		CreatedAt:   "2026-11-01T10:00:00Z", URL: "https://app.plane.so/acme/browse/PROJ-42",
		Priority: 2, PriorityLabel: "High",
	}
	if !ok || !reflect.DeepEqual(item, want) {
		t.Fatalf("got  %+v\nwant %+v", item, want)
	}
}

func TestParseWorkItemToleratesUnexpandedIDs(t *testing.T) {
	node := decode(t, `{"id": "abc", "sequence_id": 1, "name": "T", "state": "a-state-uuid", "labels": ["l1"], "assignees": ["u1"], "priority": "none"}`)
	item, ok := parseWorkItem(node, "PROJ", cloud(t), "acme")
	if !ok || item.State != unknownState() || len(item.Labels) != 0 || item.Assignee != nil ||
		item.Priority != 0 || item.PriorityLabel != "No priority" || item.Description != nil {
		t.Fatalf("item = %+v", item)
	}
}

func TestWorkItemDetailRoundTripsThroughFrontendJSON(t *testing.T) {
	item, _ := parseWorkItem(decode(t, `{"id": "abc", "sequence_id": 1, "name": "T"}`), "PROJ", cloud(t), "acme")
	detail := WorkItemDetail{WorkItem: item}
	data, err := json.Marshal(detail)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"abc","identifier":"PROJ-1","title":"T","description":null,"state":{"name":"Unknown","type":"unstarted","color":"#94a3b8"},"labels":[],"assignee":null,"createdAt":"","url":"https://app.plane.so/acme/browse/PROJ-1","priority":0,"priorityLabel":"No priority","comments":[]}`
	if string(data) != want {
		t.Fatalf("got  %s\nwant %s", data, want)
	}
	var back WorkItemDetail
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Identifier != "PROJ-1" || back.State.Group != "unstarted" || back.PriorityLabel != "No priority" {
		t.Fatalf("back = %+v", back)
	}
}

func TestMarkdownContextRoundTripsTitleCommentsAndURL(t *testing.T) {
	item, _ := parseWorkItem(decode(t, `{"id": "abc", "sequence_id": 9, "name": "Add: export", "description_stripped": "Desc"}`), "PROJ", cloud(t), "acme")
	c1, _ := parseComment(decode(t, `{"comment_html": "<p>first</p>", "actor_detail": {"display_name": "ana"}}`))
	c2, _ := parseComment(decode(t, `{"comment_stripped": "second", "actor": {"display_name": "bo"}}`))
	md := FormatWorkItemMarkdown(WorkItemDetail{WorkItem: item, Comments: []Comment{c1, c2}})
	if !strings.HasPrefix(md, "# Plane Work Item PROJ-9: Add: export\n") || !strings.Contains(md, "### ana ()\n\nfirst") {
		t.Fatalf("markdown = %q", md)
	}
	got := loadedContextFromMarkdown(md, "PROJ-9", "Jean")
	want := LoadedWorkItemContext{Identifier: "PROJ-9", Title: "Add: export", CommentCount: 2, ProjectName: "Jean", URL: ptr("https://app.plane.so/acme/browse/PROJ-9")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func project(plane *projects.PlaneProjectSettings) projects.Project {
	return projects.Project{ID: "p1", Name: "Jean", Path: "/nonexistent/jean", DefaultBranch: "main", Plane: plane}
}

func TestConfigPrefersProjectValuesAndFallsBackToGlobal(t *testing.T) {
	prefs := preferences.Default()
	prefs.PlaneAPIKey, prefs.PlaneWorkspaceSlug, prefs.PlaneBaseURL = ptr("global-key"), ptr("global-ws"), ptr("https://plane.example.com")
	p := project(nil)
	cfg, err := resolveConfig(&p, &prefs)
	if err != nil || cfg.apiKey != "global-key" || cfg.workspaceSlug != "global-ws" || cfg.baseURL.String() != "https://plane.example.com/" || cfg.planeProjectID != "" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
	p = project(&projects.PlaneProjectSettings{APIKey: ptr("project-key"), WorkspaceSlug: ptr(" "), ProjectID: ptr("0f1e2d3c-aaaa")})
	cfg, err = resolveConfig(&p, &prefs)
	if err != nil || cfg.apiKey != "project-key" || cfg.workspaceSlug != "global-ws" || cfg.planeProjectID != "0f1e2d3c-aaaa" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
}

func TestConfigReportsMissingAndInvalidSettings(t *testing.T) {
	prefs := preferences.Default()
	p := project(nil)
	if _, err := resolveConfig(&p, &prefs); err == nil || !strings.Contains(err.Error(), "No Plane API key") {
		t.Fatalf("err = %v", err)
	}
	prefs.PlaneAPIKey = ptr("k")
	if _, err := resolveConfig(&p, &prefs); err == nil || !strings.Contains(err.Error(), "No Plane workspace slug") {
		t.Fatalf("err = %v", err)
	}
	prefs.PlaneWorkspaceSlug = ptr("../admin")
	if _, err := resolveConfig(&p, &prefs); err == nil {
		t.Fatal("accepted ../admin")
	}
	prefs.PlaneWorkspaceSlug, prefs.PlaneBaseURL = ptr("acme"), ptr("ftp://x")
	if _, err := resolveConfig(&p, &prefs); err == nil {
		t.Fatal("accepted ftp base URL")
	}
}

func TestNormalizeSettingsDropsEmptyValuesAndValidates(t *testing.T) {
	if got, err := normalizeSettings(projects.PlaneProjectSettings{APIKey: ptr("  ")}); got != nil || err != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := normalizeSettings(projects.PlaneProjectSettings{ProjectID: ptr("../x")}); err == nil {
		t.Fatal("accepted ../x")
	}
	if _, err := normalizeSettings(projects.PlaneProjectSettings{BaseURL: ptr("javascript:alert(1)")}); err == nil {
		t.Fatal("accepted javascript URL")
	}
}

// ---- Mocked HTTP ------------------------------------------------------------

type route struct {
	status int
	body   string
}

type mockPlane struct {
	base     *url.URL
	mu       sync.Mutex
	requests []*http.Request
}

func (m *mockPlane) all() []*http.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*http.Request(nil), m.requests...)
}

// newMock serves canned responses keyed by request path and records requests.
// Every response carries a Location header pointing elsewhere, so a redirect
// status would send the client away if it followed redirects.
func newMock(t *testing.T, routes map[string]route) *mockPlane {
	m := &mockPlane{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.requests = append(m.requests, r.Clone(context.Background()))
		m.mu.Unlock()
		rt, ok := routes[r.URL.Path]
		if !ok {
			rt = route{404, "{}"}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "http://evil.example/")
		w.WriteHeader(rt.status)
		_, _ = io.WriteString(w, rt.body)
	}))
	t.Cleanup(srv.Close)
	m.base, _ = ParseBaseURL(srv.URL)
	return m
}

func testClient(m *mockPlane, projectID string) *client {
	return newClient(config{apiKey: "secret-key", workspaceSlug: "acme", baseURL: m.base, planeProjectID: projectID})
}

const pid = "aaaaaaaa-0000-0000-0000-000000000001"

func TestListWorkItemsSendsKeyAndKeepsOnlyActiveItems(t *testing.T) {
	m := newMock(t, map[string]route{
		"/api/v1/workspaces/acme/projects/" + pid + "/": {200, `{"id": "` + pid + `", "name": "Web", "identifier": "WEB"}`},
		"/api/v1/workspaces/acme/projects/" + pid + "/work-items/": {200, `{"results": [
			{"id": "b1", "sequence_id": 1, "name": "Open", "state": {"name": "Todo", "group": "unstarted", "color": "#000"}},
			{"id": "b2", "sequence_id": 2, "name": "Done", "state": {"name": "Done", "group": "completed", "color": "#0f0"}}
		], "next_cursor": "100:1:0"}`},
	})
	items, err := testClient(m, pid).listWorkItems(context.Background())
	if err != nil || len(items) != 1 || items[0].Identifier != "WEB-1" {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	reqs := m.all()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if reqs[1].Header.Get("X-API-Key") != "secret-key" || reqs[1].Header.Get("Accept") != "application/json" {
		t.Fatalf("headers = %v", reqs[1].Header)
	}
	if q := reqs[1].URL.RawQuery; q != "expand=state%2Clabels%2Cassignees&order_by=-updated_at&per_page=100" {
		t.Fatalf("query = %q", q)
	}
}

func TestListWorkItemsWithoutProjectFilterReadsAllProjects(t *testing.T) {
	m := newMock(t, map[string]route{
		"/api/v1/workspaces/acme/projects/": {200, `{"results": [
			{"id": "` + pid + `", "name": "Web", "identifier": "WEB"},
			{"id": "aaaaaaaa-0000-0000-0000-000000000002", "name": "Old", "identifier": "OLD", "archived_at": "2026-01-01"}
		]}`},
		"/api/v1/workspaces/acme/projects/" + pid + "/work-items/": {200, `[{"id": "b1", "sequence_id": 5, "name": "Open"}]`},
	})
	items, err := testClient(m, "").listWorkItems(context.Background())
	if err != nil || len(items) != 1 || items[0].Identifier != "WEB-5" {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if n := len(m.all()); n != 2 {
		t.Fatalf("requests = %d, archived project should be skipped", n)
	}
}

func TestListWorkItemsReturnsFirstErrorOnlyWhenNothingLoaded(t *testing.T) {
	m := newMock(t, map[string]route{
		"/api/v1/workspaces/acme/projects/":                        {200, `{"results": [{"id": "` + pid + `", "name": "Web", "identifier": "WEB"}]}`},
		"/api/v1/workspaces/acme/projects/" + pid + "/work-items/": {403, `{}`},
	})
	_, err := testClient(m, "").listWorkItems(context.Background())
	if err == nil || err.Error() != "Plane API key has no access to this workspace or project." {
		t.Fatalf("err = %v", err)
	}
}

func TestGetWorkItemResolvesIdentifierAndFetchesComments(t *testing.T) {
	m := newMock(t, map[string]route{
		"/api/v1/workspaces/acme/work-items/WEB-7/": {200, `{"id": "bbbbbbbb-0000-0000-0000-000000000007", "sequence_id": 7, "name": "Bug", "project": "` + pid + `"}`},
		"/api/v1/workspaces/acme/projects/" + pid + "/work-items/bbbbbbbb-0000-0000-0000-000000000007/comments/": {200, `{"next_cursor": "100:1:0", "results": [
			{"comment_html": "<p>Fixed &amp; deployed</p>", "created_at": "2026-11-03T09:00:00Z", "actor": {"display_name": "bo"}},
			{"comment_html": "<p></p>", "created_at": "2026-11-02T12:00:00Z"},
			{"comment_html": "<p>Repro attached</p>", "created_at": "2026-11-02T10:00:00Z", "actor": {"display_name": "ana", "first_name": "", "last_name": ""}}
		]}`},
	})
	detail, err := testClient(m, "").getWorkItem(context.Background(), "web-7")
	if err != nil {
		t.Fatal(err)
	}
	want := []Comment{
		{Body: "Repro attached", User: &User{Name: "ana", DisplayName: "ana"}, CreatedAt: "2026-11-02T10:00:00Z"},
		{Body: "Fixed & deployed", User: &User{Name: "bo", DisplayName: "bo"}, CreatedAt: "2026-11-03T09:00:00Z"},
	}
	if detail.Identifier != "WEB-7" || !reflect.DeepEqual(detail.Comments, want) {
		t.Fatalf("detail = %+v", detail)
	}
	if q := m.all()[1].URL.RawQuery; !strings.Contains(q, "expand=actor") {
		t.Fatalf("comment query = %q", q)
	}
}

func TestGetWorkItemRejectsBadIdentifierWithoutARequest(t *testing.T) {
	m := newMock(t, nil)
	_, err := testClient(m, "").getWorkItem(context.Background(), "../../projects")
	if err == nil || !strings.Contains(err.Error(), "Invalid Plane work item identifier") || len(m.all()) != 0 {
		t.Fatalf("err=%v requests=%d", err, len(m.all()))
	}
}

func TestSearchMapsHitsToWorkItems(t *testing.T) {
	m := newMock(t, map[string]route{
		"/api/v1/workspaces/acme/work-items/search/": {200, `{"issues": [{"id": "c1", "name": "Login", "sequence_id": 3, "project__identifier": "WEB"}]}`},
	})
	items, err := testClient(m, pid).search(context.Background(), "login")
	if err != nil || len(items) != 1 || items[0].Identifier != "WEB-3" || items[0].Title != "Login" {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if q := m.all()[0].URL.RawQuery; q != "search=login&limit=50&project_id="+pid {
		t.Fatalf("query = %q", q)
	}
}

func TestErrorsNeverContainTheAPIKeyAndRedirectsAreNotFollowed(t *testing.T) {
	m := newMock(t, map[string]route{
		"/api/v1/workspaces/acme/projects/":          {401, `{"detail": "bad"}`},
		"/api/v1/workspaces/acme/work-items/search/": {302, `{}`},
	})
	c := testClient(m, "")
	_, err := c.listProjects(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Plane API key is invalid") || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("err = %v", err)
	}
	_, err = c.search(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "redirected") {
		t.Fatalf("err = %v", err)
	}
	if n := len(m.all()); n != 2 {
		t.Fatalf("requests = %d", n)
	}
}

func TestOtherErrorsAreTruncated(t *testing.T) {
	m := newMock(t, map[string]route{"/api/v1/workspaces/acme/projects/": {500, strings.Repeat("é", 400)}})
	_, err := testClient(m, "").listProjects(context.Background())
	if err == nil || err.Error() != "Plane API error (500 Internal Server Error): "+strings.Repeat("é", 300) {
		t.Fatalf("err = %v", err)
	}
}

// ---- Commands end to end ----------------------------------------------------

func TestWorkItemContextLifecycleThroughDispatch(t *testing.T) {
	m := newMock(t, map[string]route{
		"/api/v1/workspaces/acme/work-items/WEB-7/":                                                              {200, `{"id": "bbbbbbbb-0000-0000-0000-000000000007", "sequence_id": 7, "name": "Bug", "project": "` + pid + `", "description_stripped": "Broken"}`},
		"/api/v1/workspaces/acme/projects/" + pid + "/work-items/bbbbbbbb-0000-0000-0000-000000000007/comments/": {200, `{"results": [{"comment_stripped": "hi", "created_at": "2026-11-02", "actor": {"display_name": "ana"}}]}`},
	})
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	p := project(&projects.PlaneProjectSettings{APIKey: ptr("secret-key"), WorkspaceSlug: ptr("acme"), BaseURL: ptr(m.base.String())})
	if err := projects.SaveProjectsData(rt, &projects.ProjectsData{Projects: []projects.Project{p}}); err != nil {
		t.Fatal(err)
	}
	call := func(name string, args map[string]any) (string, error) {
		raw, _ := json.Marshal(args)
		out, err := core.Dispatch(context.Background(), rt, name, raw)
		return string(out), err
	}

	out, err := call("load_plane_work_item_context", map[string]any{"session_id": "s1", "project_id": "p1", "identifier": "web-7"})
	webURL := strings.TrimSuffix(m.base.String(), "/") + "/acme/browse/WEB-7"
	if want := `{"identifier":"WEB-7","title":"Bug","commentCount":1,"projectName":"Jean","url":"` + webURL + `"}`; err != nil || out != want {
		t.Fatalf("load: %s, %v\nwant %s", out, err, want)
	}
	file := filepath.Join(rt.DataDir, "git-context", "Jean-plane-web-7.md")
	content, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(content), "## Description\n\nBroken\n\n## Comments\n\n### ana (2026-11-02)\n\nhi") {
		t.Fatalf("content=%q err=%v", content, err)
	}

	if got := ContextPaths(rt, "other", "s1"); !reflect.DeepEqual(got, []string{file}) {
		t.Fatalf("paths via worktree = %v", got)
	}
	out, err = call("list_loaded_plane_work_item_contexts", map[string]any{"sessionId": "s1", "projectId": "p1"})
	if err != nil || !strings.HasPrefix(out, `[{"identifier":"WEB-7","title":"Bug","commentCount":1`) {
		t.Fatalf("list: %s, %v", out, err)
	}
	out, err = call("get_plane_work_item_context_contents", map[string]any{"sessionId": "s1", "projectId": "p1"})
	var contents []WorkItemContextContent
	_ = json.Unmarshal([]byte(out), &contents)
	if err != nil || len(contents) != 1 || contents[0].Content != string(content) {
		t.Fatalf("contents: %s, %v", out, err)
	}

	if _, err := call("remove_plane_work_item_context", map[string]any{"sessionId": "s1", "projectId": "p1", "identifier": "WEB-7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("file still exists: %v", err)
	}
	refs, _ := github.LoadContextReferences(rt)
	if _, ok := refs.Plane["Jean::WEB-7"]; ok {
		t.Fatalf("plane refs = %+v", refs.Plane)
	}
	if _, err := call("remove_plane_work_item_context", map[string]any{"sessionId": "s1", "projectId": "p1", "identifier": "../x"}); err == nil ||
		err.Error() != "Invalid Plane work item identifier: ../x" {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateProjectPlaneSettingsSavesAndInvalidatesProjects(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	if err := projects.SaveProjectsData(rt, &projects.ProjectsData{Projects: []projects.Project{project(nil)}}); err != nil {
		t.Fatal(err)
	}
	var events bytes.Buffer
	rt.Subscribe(func(event string, payload json.RawMessage) { events.WriteString(event + " " + string(payload) + "\n") })

	raw := []byte(`{"project_id":"p1","settings":{"api_key":" k ","workspace_slug":"acme","base_url":""}}`)
	out, err := core.Dispatch(context.Background(), rt, "update_project_plane_settings", raw)
	if err != nil || !strings.Contains(string(out), `"plane":{"api_key":"k","workspace_slug":"acme"}`) {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if events.String() != "cache:invalidate {\"keys\":[\"projects\"]}\n" {
		t.Fatalf("events = %q", events.String())
	}
	data, _ := projects.LoadProjectsData(rt)
	if s := data.FindProject("p1").Plane; s == nil || *s.APIKey != "k" || s.BaseURL != nil {
		t.Fatalf("stored = %+v", s)
	}

	_, err = core.Dispatch(context.Background(), rt, "update_project_plane_settings", []byte(`{"projectId":"p1","settings":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	data, _ = projects.LoadProjectsData(rt)
	if data.FindProject("p1").Plane != nil {
		t.Fatal("empty settings should clear the override")
	}
	_, err = core.Dispatch(context.Background(), rt, "update_project_plane_settings", []byte(`{"projectId":"p1"}`))
	if err == nil || err.Error() != "Missing field: settings" {
		t.Fatalf("err = %v", err)
	}
}
