package linear

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

func TestRewriteImageURLsReplacesMarkdownAndHTMLImages(t *testing.T) {
	markdown := `Before ![shot](https://uploads.linear.app/a.png) after <img alt="diagram" src="https://uploads.linear.app/b.jpg" />`
	got := rewriteImageURLs(markdown, map[string]string{
		"https://uploads.linear.app/a.png": "/tmp/linear/a.png",
		"https://uploads.linear.app/b.jpg": "/tmp/linear/b.jpg",
	})
	want := `Before ![shot](</tmp/linear/a.png>) after <img alt="diagram" src="/tmp/linear/b.jpg" />`
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestExtractImageURLsOnlyReturnsTrustedLinearImages(t *testing.T) {
	markdown := "![one](https://uploads.linear.app/a.png)\n" +
		"<img src=\"https://uploads.linear.app/b.jpg\" />\n" +
		"![skip](https://example.com/not-linear.png)\n" +
		"![skip](https://workspace.linear.app/not-upload.png)\n" +
		"![skip](http://uploads.linear.app/insecure.png)\n"
	got := extractImageURLs(markdown)
	want := []string{"https://uploads.linear.app/a.png", "https://uploads.linear.app/b.jpg"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestBranchNameAndIdentifierNumber(t *testing.T) {
	if got := GenerateBranchName("ENG-123", "Fix the login bug"); got != "linear-eng-123-fix-the-login-bug" {
		t.Fatalf("branch = %q", got)
	}
	if ParseIdentifierNumber("ENG-123") != 123 || ParseIdentifierNumber("ENG") != 0 {
		t.Fatal("ParseIdentifierNumber")
	}
}

// --- fake Linear -------------------------------------------------------------

type fakeLinear struct {
	t        *testing.T
	mu       sync.Mutex
	requests []recorded
	graphql  func(query string, vars map[string]any) (int, string)
	images   map[string]string // path -> content type
}

type recorded struct {
	host, path, auth string
	query            string
	vars             map[string]any
}

// rewrite sends every request to the fake server, keeping the original host
// for assertions, so real Linear URLs (api.linear.app, uploads.linear.app)
// can be served locally.
type rewrite struct{ target *url.URL }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-Original-Host", req.URL.Host)
	clone.URL.Scheme = r.target.Scheme
	clone.URL.Host = r.target.Host
	clone.Host = r.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func newFakeLinear(t *testing.T) *fakeLinear {
	f := &fakeLinear{t: t, images: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{host: r.Header.Get("X-Original-Host"), path: r.URL.Path, auth: r.Header.Get("Authorization")}
		if r.Method == http.MethodPost {
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			data, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(data, &body); err != nil {
				t.Errorf("bad graphql body: %s", data)
			}
			rec.query, rec.vars = body.Query, body.Variables
			f.mu.Lock()
			f.requests = append(f.requests, rec)
			f.mu.Unlock()
			status, out := f.graphql(body.Query, body.Variables)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, out)
			return
		}
		f.mu.Lock()
		f.requests = append(f.requests, rec)
		f.mu.Unlock()
		ct, ok := f.images[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", ct)
		_, _ = io.WriteString(w, "image-bytes")
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	oldTransport := transport
	transport = rewrite{target}
	t.Cleanup(func() { transport = oldTransport })
	return f
}

func (f *fakeLinear) all() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.requests...)
}

func newRuntime(t *testing.T, project projects.Project) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if project.ID != "" {
		data := &projects.ProjectsData{Projects: []projects.Project{project}}
		if err := projects.SaveProjectsData(rt, data); err != nil {
			t.Fatal(err)
		}
	}
	return rt
}

func ptr(s string) *string { return &s }

func jeanProject() projects.Project {
	return projects.Project{ID: "p1", Name: "Jean", Path: "/nonexistent/jean", DefaultBranch: "main", LinearAPIKey: ptr("lin_secret"), LinearTeamID: ptr("team-1")}
}

const issueNode = `{"id":"i1","identifier":"ENG-7","title":"Crash","description":null,
	"state":{"name":"Todo","type":"unstarted","color":"#fff"},"labels":{"nodes":[{"name":"bug","color":"#f00"},{"name":"broken"}]},
	"assignee":null,"createdAt":"2026-01-01","url":"https://linear.app/x/issue/ENG-7","priority":2,"priorityLabel":"High"}`

func dispatch(t *testing.T, rt *core.Runtime, name string, args any) (json.RawMessage, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	return core.Dispatch(context.Background(), rt, name, raw)
}

func TestListIssuesFiltersByTeamAndShapesJSON(t *testing.T) {
	f := newFakeLinear(t)
	f.graphql = func(string, map[string]any) (int, string) {
		// The second node lacks required fields and is dropped, like Rust's filter_map.
		return 200, `{"data":{"issues":{"nodes":[` + issueNode + `,{"id":"broken"}]}}}`
	}
	rt := newRuntime(t, jeanProject())

	out, err := dispatch(t, rt, "list_linear_issues", map[string]any{"project_id": "p1"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"issues":[{"id":"i1","identifier":"ENG-7","title":"Crash","description":null,"state":{"name":"Todo","type":"unstarted","color":"#fff"},"labels":[{"name":"bug","color":"#f00"}],"assignee":null,"createdAt":"2026-01-01","url":"https://linear.app/x/issue/ENG-7","priority":2,"priorityLabel":"High"}]}`
	if string(out) != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
	reqs := f.all()
	if len(reqs) != 1 || reqs[0].host != "api.linear.app" || reqs[0].path != "/graphql" {
		t.Fatalf("requests = %+v", reqs)
	}
	if reqs[0].auth != "lin_secret" || reqs[0].vars["teamId"] != "team-1" ||
		!strings.Contains(reqs[0].query, "team: { id: { eq: $teamId } }") || !strings.Contains(reqs[0].query, "($teamId: ID!)") {
		t.Fatalf("request = %+v", reqs[0])
	}
}

func TestSearchWithoutTeamOmitsTeamFilter(t *testing.T) {
	f := newFakeLinear(t)
	f.graphql = func(string, map[string]any) (int, string) {
		return 200, `{"data":{"issueSearch":{"nodes":[]}}}`
	}
	p := jeanProject()
	p.LinearTeamID = ptr("")
	rt := newRuntime(t, p)
	issues, err := SearchIssues(context.Background(), rt, "p1", "login")
	if err != nil || len(issues) != 0 {
		t.Fatalf("issues=%v err=%v", issues, err)
	}
	r := f.all()[0]
	if strings.Contains(r.query, "teamId") || r.vars["query"] != "login" || len(r.vars) != 1 {
		t.Fatalf("request = %+v", r)
	}
}

func TestAPIErrors(t *testing.T) {
	f := newFakeLinear(t)
	rt := newRuntime(t, jeanProject())
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{401, `nope`, "Linear API key is invalid. Update it in project settings."},
		{500, `boom`, "Linear API error (500 Internal Server Error): boom"},
		{200, `{"errors": [{"message": "bad"}], "data": null}`, `Linear GraphQL errors: [{"message":"bad"}]`},
		{200, `{"data":{}}`, "Unexpected Linear API response format"},
	}
	for _, c := range cases {
		f.graphql = func(string, map[string]any) (int, string) { return c.status, c.body }
		_, err := ListTeams(context.Background(), rt, "p1")
		if err == nil || err.Error() != c.want {
			t.Errorf("status %d: err = %v, want %q", c.status, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "lin_secret") {
			t.Errorf("error leaks the API key: %v", err)
		}
	}
}

func TestConfigFallsBackToGlobalKeyAndReportsMissingKey(t *testing.T) {
	f := newFakeLinear(t)
	f.graphql = func(string, map[string]any) (int, string) {
		return 200, `{"data":{"teams":{"nodes":[{"id":"t1","name":"Eng","key":"ENG"}]}}}`
	}
	p := jeanProject()
	p.LinearAPIKey = nil
	rt := newRuntime(t, p)

	if _, err := ListTeams(context.Background(), rt, "p1"); err == nil ||
		err.Error() != "No Linear API key configured. Add one in Settings → Integrations, or override per-project." {
		t.Fatalf("err = %v", err)
	}
	if _, err := ListTeams(context.Background(), rt, "nope"); err == nil || err.Error() != "Project not found: nope" {
		t.Fatalf("err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(`{"linear_api_key":"global-key"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	teams, err := ListTeams(context.Background(), rt, "p1")
	if err != nil || len(teams) != 1 || teams[0].Key != "ENG" {
		t.Fatalf("teams=%v err=%v", teams, err)
	}
	if got := f.all()[0].auth; got != "global-key" {
		t.Fatalf("auth = %q", got)
	}
}

func TestGetIssueByNumberReturnsNullWhenMissing(t *testing.T) {
	f := newFakeLinear(t)
	f.graphql = func(string, map[string]any) (int, string) { return 200, `{"data":{"issues":{"nodes":[]}}}` }
	rt := newRuntime(t, jeanProject())
	out, err := dispatch(t, rt, "get_linear_issue_by_number", map[string]any{"projectId": "p1", "issueNumber": 12})
	if err != nil || string(out) != "null" {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if v := f.all()[0].vars["number"]; v != float64(12) {
		t.Fatalf("number var = %v", v)
	}
	if _, err := dispatch(t, rt, "get_linear_issue_by_number", map[string]any{"projectId": "p1"}); err == nil ||
		err.Error() != "Missing field: issue_number" {
		t.Fatalf("err = %v", err)
	}
}

func TestIssueContextLifecycle(t *testing.T) {
	f := newFakeLinear(t)
	f.images["/shot.png"] = "image/png"
	f.graphql = func(query string, vars map[string]any) (int, string) {
		if vars["id"] != "i1" {
			t.Errorf("vars = %v", vars)
		}
		return 200, `{"data":{"issue":{"id":"i1","identifier":"ENG-7","title":"Crash: on save",
			"description":"See ![shot](https://uploads.linear.app/shot.png) and ![x](https://uploads.linear.app/missing.png)",
			"state":{"name":"Todo","type":"unstarted","color":"#fff"},"labels":{"nodes":[{"name":"bug","color":"#f00"}]},
			"assignee":{"name":"Ana B","displayName":"ana"},"createdAt":"2026-01-01","url":"https://linear.app/x/issue/ENG-7",
			"priority":1,"priorityLabel":"Urgent",
			"comments":{"nodes":[{"body":"same ![shot](https://uploads.linear.app/shot.png)","user":null,"createdAt":"2026-01-02"},{"body":"hi","user":{"name":"Bo","displayName":"bo"},"createdAt":"2026-01-03"}]}}}}`
	}
	rt := newRuntime(t, jeanProject())
	ctx := context.Background()

	loaded, err := LoadIssueContext(ctx, rt, "s1", "p1", "i1")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Identifier != "ENG-7" || loaded.Title != "Crash: on save" || loaded.CommentCount != 2 ||
		loaded.ProjectName != "Jean" || loaded.URL == nil || *loaded.URL != "https://linear.app/x/issue/ENG-7" {
		t.Fatalf("loaded = %+v", loaded)
	}

	dir := filepath.Join(rt.DataDir, "git-context")
	file := filepath.Join(dir, "Jean-linear-eng-7.md")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	imgDir := filepath.Join(dir, "linear-context-images", "Jean", "eng-7")
	entries, _ := os.ReadDir(imgDir)
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".png") {
		t.Fatalf("cached images = %v", entries)
	}
	cached := filepath.Join(imgDir, entries[0].Name())
	for _, want := range []string{
		"# Linear Issue ENG-7: Crash: on save\n\n- **Status**: Todo\n- **Priority**: Urgent\n- **Labels**: bug\n- **Assignee**: ana\n- **URL**: https://linear.app/x/issue/ENG-7\n",
		"See ![shot](<" + cached + ">) and ![x](https://uploads.linear.app/missing.png)",
		"### Unknown (2026-01-02)\n\nsame ![shot](<" + cached + ">)",
		"### bo (2026-01-03)\n\nhi\n\n---\n\n",
		"*Investigate this issue and propose a solution.*\n",
	} {
		if !strings.Contains(string(content), want) {
			t.Errorf("context file lacks %q:\n%s", want, content)
		}
	}
	// One download for the shared image, one failed attempt for the missing one.
	var imageGets []string
	for _, r := range f.all() {
		if r.host == "uploads.linear.app" {
			imageGets = append(imageGets, r.path)
			if r.auth != "lin_secret" {
				t.Errorf("image request auth = %q", r.auth)
			}
		}
	}
	if strings.Join(imageGets, ",") != "/shot.png,/missing.png" {
		t.Fatalf("image requests = %v", imageGets)
	}

	refs, err := github.LoadContextReferences(rt)
	if err != nil {
		t.Fatal(err)
	}
	if got := refs.Linear["Jean-ENG-7"].Sessions; len(got) != 1 || got[0] != "s1" {
		t.Fatalf("linear refs = %+v", refs.Linear)
	}

	// The worktree also references it; listing for the session plus worktree dedupes.
	if err := AddReference(rt, "Jean", "ENG-7", "w1"); err != nil {
		t.Fatal(err)
	}
	out, err := dispatch(t, rt, "list_loaded_linear_issue_contexts", map[string]any{"sessionId": "s1", "worktreeId": "w1", "projectId": "p1"})
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"identifier":"ENG-7","title":"Crash: on save","commentCount":2,"projectName":"Jean","url":"https://linear.app/x/issue/ENG-7"}]`
	if string(out) != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}
	contents, err := GetIssueContextContents(rt, "s1", nil, "p1")
	if err != nil || len(contents) != 1 || contents[0].Content != string(content) || contents[0].Title != "Crash: on save" {
		t.Fatalf("contents=%+v err=%v", contents, err)
	}
	ids, _ := SessionIdentifiers(rt, "w1", "Jean")
	if len(ids) != 1 || ids[0] != "ENG-7" {
		t.Fatalf("identifiers = %v", ids)
	}

	// Removing one session keeps the file while the worktree still uses it.
	if _, err := dispatch(t, rt, "remove_linear_issue_context", map[string]any{"sessionId": "s1", "projectId": "p1", "identifier": "ENG-7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("file removed too early: %v", err)
	}
	if err := RemoveIssueContext(rt, "w1", "p1", "ENG-7"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("file still exists: %v", err)
	}
	refs, _ = github.LoadContextReferences(rt)
	if e := refs.Linear["Jean-ENG-7"]; len(e.Sessions) != 0 || e.OrphanedAt == nil {
		t.Fatalf("entry = %+v", e)
	}
}

func TestDownloadRejectsNonImagesAndUntrustedURLs(t *testing.T) {
	f := newFakeLinear(t)
	f.images["/page.png"] = "text/html"
	dir := t.TempDir()
	if _, err := downloadContextImage(context.Background(), "k", "https://uploads.linear.app/page.png", dir); err == nil ||
		err.Error() != "Linear image URL returned non-image content type: text/html" {
		t.Fatalf("err = %v", err)
	}
	if _, err := downloadContextImage(context.Background(), "k", "https://evil.example/a.png", dir); err == nil ||
		!strings.HasPrefix(err.Error(), "Refusing untrusted Linear image URL") {
		t.Fatalf("err = %v", err)
	}
	if len(f.all()) != 1 {
		t.Fatalf("untrusted URL was requested: %+v", f.all())
	}
}

func TestContextToDetailFormatsWithPlaceholders(t *testing.T) {
	detail := ContextToDetail(IssueContext{ID: "i", Identifier: "ENG-1", Title: "T", Comments: nil})
	md := FormatIssueContextMarkdown(detail)
	if !strings.HasPrefix(md, "# Linear Issue ENG-1: T\n\n- **Status**: Unknown\n- **Priority**: No priority\n- **URL**: \n") ||
		!strings.Contains(md, "*No description provided.*") {
		t.Fatalf("markdown = %q", md)
	}
	data, _ := json.Marshal(detail)
	if !strings.Contains(string(data), `"labels":[]`) || !strings.Contains(string(data), `"comments":[]`) {
		t.Fatalf("json = %s", data)
	}
}
