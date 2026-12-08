package sentry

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
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func issue(id, lastSeen string) Issue {
	return Issue{ID: id, ShortID: id, Title: id, Level: "error", Status: "unresolved", Count: "1",
		FirstSeen: lastSeen, LastSeen: lastSeen, Project: Project{ID: "1", Name: "app", Slug: "app"}}
}

func TestMergesIssuesFromSeveralProjectsByNewestFirst(t *testing.T) {
	merged := mergeIssues([]Issue{issue("older", "2026-07-01T00:00:00Z"), issue("newer", "2026-07-02T00:00:00Z"), issue("newer", "2026-07-02T00:00:00Z")})
	if len(merged) != 2 || merged[0].ID != "newer" || merged[1].ID != "older" {
		t.Fatalf("merged = %+v", merged)
	}
}

func TestSeatLimitBlockIsNotReportedAsAMissingScope(t *testing.T) {
	body := `{"detail":{"code":"member-disabled-over-limit","message":"Organization over member limit"}}`
	if msg := errorMessage(401, body, "org:read"); msg != errOrgMembershipDisabled {
		t.Fatalf("msg = %q", msg)
	}
}

func TestInvalidTokenIsStillReportedAsAnAuthFailure(t *testing.T) {
	if msg := errorMessage(401, `{"detail":"Invalid token"}`, "org:read"); !strings.Contains(msg, "missing the org:read scope") {
		t.Fatalf("msg = %q", msg)
	}
	if msg := errorMessage(502, "bad gateway", "org:read"); msg != "Sentry API error (502 Bad Gateway): bad gateway" {
		t.Fatalf("msg = %q", msg)
	}
}

func TestOrganizationJSONOmitsRegionLinks(t *testing.T) {
	var org Organization
	if err := json.Unmarshal([]byte(`{"id":"9","name":"Jean","slug":"jean","links":{"regionUrl":"https://us.sentry.io"}}`), &org); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(ProjectMapping{ID: "1", Name: "Jean Desktop", Slug: "jean-desktop", Organization: org})
	if string(data) != `{"id":"1","name":"Jean Desktop","slug":"jean-desktop","organization":{"id":"9","name":"Jean","slug":"jean"}}` {
		t.Fatalf("json = %s", data)
	}
	u, err := projectsURL(org)
	if err != nil || u.String() != "https://us.sentry.io/api/0/organizations/jean/projects/" {
		t.Fatalf("projects url = %v, %v", u, err)
	}
}

func TestSentryAPIURLsIncludeTheRequiredTrailingSlash(t *testing.T) {
	u, err := apiURL(defaultBaseURL, "organizations")
	if err != nil || u.String() != "https://sentry.io/api/0/organizations/" {
		t.Fatalf("url = %v, %v", u, err)
	}
	u, _ = apiURL(defaultBaseURL, "issues", "..", "a/b")
	if u.String() != "https://sentry.io/api/0/issues/a%2Fb/" {
		t.Fatalf("url = %v", u)
	}
}

func TestAcceptsOnlyHTTPSSentryRegionHosts(t *testing.T) {
	for in, want := range map[string]string{"https://de.sentry.io": "https://de.sentry.io", "https://sentry.io/": "https://sentry.io"} {
		if got, err := validateBaseURL(in); err != nil || got != want {
			t.Errorf("validateBaseURL(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"http://de.sentry.io", "https://evil-sentry.io", "https://sentry.io.attacker.example", "https://user@sentry.io", "https://sentry.io:8443", "https://sentry.io/redirect", "https://sentry.io/?x", "https://sentry.io/#f"} {
		if _, err := validateBaseURL(in); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

func TestResolvesTheOrganizationsRegionBaseURL(t *testing.T) {
	var orgs []Organization
	_ = json.Unmarshal([]byte(`[{"id":"1","name":"Alpha","slug":"alpha"},{"id":"2","name":"Beta","slug":"beta","links":{"regionUrl":"https://eu.sentry.io"}}]`), &orgs)
	if got, err := resolveBaseURL(orgs, "beta"); err != nil || got != "https://eu.sentry.io" {
		t.Fatalf("beta = %q, %v", got, err)
	}
	if _, err := resolveBaseURL(orgs, "alpha"); err == nil {
		t.Fatal("org without region links resolved")
	}
	if _, err := resolveBaseURL(orgs, "missing"); err == nil {
		t.Fatal("missing org resolved")
	}
}

func TestPickRegionHost(t *testing.T) {
	if use, persist := pickRegionHost("", errOf("org not found")); use != defaultBaseURL || persist != "" {
		t.Fatalf("error case = %q, %q", use, persist)
	}
	if use, persist := pickRegionHost("https://eu.sentry.io", nil); use != "https://eu.sentry.io" || persist != "https://eu.sentry.io" {
		t.Fatalf("ok case = %q, %q", use, persist)
	}
}

type stringErr string

func (e stringErr) Error() string { return string(e) }
func errOf(s string) error        { return stringErr(s) }

func TestGeneratesReadableSentryBranchName(t *testing.T) {
	if got := GenerateBranchName("JEAN-42", "Cannot save preferences!"); got != "sentry-jean-42-cannot-save-preferences" {
		t.Fatalf("got %q", got)
	}
}

func TestFormatsLatestExceptionAndStackTrace(t *testing.T) {
	is := Issue{ID: "123", ShortID: "JEAN-42", Title: "TypeError", Culprit: "render", Permalink: "https://acme.sentry.io/issues/123/",
		Level: "error", Status: "unresolved", Count: "17", UserCount: 3, FirstSeen: "2026-07-01", LastSeen: "2026-07-14"}
	dec := json.NewDecoder(strings.NewReader(`{"message":"boom","tags":[{"key":"os","value":"mac"},{"key":"x"}],"entries":[{"type":"exception","data":{"values":[{"type":"TypeError","value":"undefined is not an object","stacktrace":{"frames":[{"filename":"src/App.tsx","function":"render","lineNo":42,"contextLine":"return state.value"},{"function":"f"}]}}]}}]}`))
	dec.UseNumber()
	var event any
	_ = dec.Decode(&event)
	want := "# Sentry Issue JEAN-42: TypeError\n\n- **Level**: error\n- **Status**: unresolved\n- **Events**: 17\n- **Users**: 3\n- **First seen**: 2026-07-01\n- **Last seen**: 2026-07-14\n- **URL**: https://acme.sentry.io/issues/123/\n- **Culprit**: render\n\n---\n\n" +
		"## Latest Event\n\nboom\n\n## Tags\n\nos=mac\n\n## TypeError\n\nundefined is not an object\n\n### Stack Trace\n\n```text\nsrc/App.tsx:42 in render\n  return state.value\n<unknown> in f\n```\n\n" +
		"---\n\n*Investigate this Sentry issue and propose a solution.*\n"
	if got := formatIssueContext(is, event); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// ---- fake Sentry ------------------------------------------------------------

type fakeSentry struct {
	mu       sync.Mutex
	routes   map[string]func(r *http.Request) (int, string) // "host path" -> handler
	requests []string                                       // "host path?query auth"
}

type rewrite struct{ target *url.URL }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-Original-Host", req.URL.Host)
	clone.URL.Scheme, clone.URL.Host, clone.Host = r.target.Scheme, r.target.Host, r.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func newFakeSentry(t *testing.T) *fakeSentry {
	f := &fakeSentry{routes: map[string]func(*http.Request) (int, string){}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-Original-Host") + " " + r.URL.EscapedPath()
		f.mu.Lock()
		f.requests = append(f.requests, key+"?"+r.URL.RawQuery+" "+r.Header.Get("Authorization"))
		h := f.routes[key]
		f.mu.Unlock()
		if h == nil {
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"detail":"not found"}`)
			return
		}
		status, body := h(r)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	old := transport
	transport = rewrite{target}
	t.Cleanup(func() { transport = old })
	return f
}

func (f *fakeSentry) on(hostPath string, status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[hostPath] = func(*http.Request) (int, string) { return status, body }
}

func (f *fakeSentry) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func ptr(s string) *string { return &s }

func newRuntime(t *testing.T, ps ...projects.Project) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := projects.SaveProjectsData(rt, &projects.ProjectsData{Projects: ps}); err != nil {
		t.Fatal(err)
	}
	return rt
}

func monorepo() projects.Project {
	return projects.Project{ID: "p1", Name: "monorepo", Path: "/nonexistent/monorepo", DefaultBranch: "main",
		SentryAuthToken: ptr("sntrys_secret"), SentryOrganizationSlug: ptr("acme"), SentryProjectSlug: ptr("web"),
		SentryProjects: []projects.SentryProjectLink{{OrganizationSlug: "acme", ProjectSlug: "web"}, {OrganizationSlug: "beta", ProjectSlug: "api"}}}
}

const orgsBody = `[{"id":"1","name":"Acme","slug":"acme","links":{"regionUrl":"https://eu.sentry.io"}},{"id":"2","name":"Beta","slug":"beta"}]`

func issueJSON(id, lastSeen string) string {
	return `{"id":"` + id + `","shortId":"WEB-` + id + `","title":"T` + id + `","permalink":"https://acme.sentry.io/issues/` + id + `/","level":"error","status":"unresolved","count":"3","userCount":2,"firstSeen":"2026-01-01","lastSeen":"` + lastSeen + `","project":{"id":"1","name":"web","slug":"web"}}`
}

func TestAuthTokenListsProjectsOnEachOrgRegion(t *testing.T) {
	f := newFakeSentry(t)
	f.on("sentry.io /api/0/organizations/", 200, orgsBody)
	f.on("eu.sentry.io /api/0/organizations/acme/projects/", 200, `[{"id":"10","name":"Web","slug":"web"}]`)
	f.on("sentry.io /api/0/organizations/beta/projects/", 200, `[]`)
	rt := newRuntime(t)
	raw, _ := json.Marshal(map[string]string{"auth_token": "  tok  "})
	out, err := core.Dispatch(context.Background(), rt, "test_sentry_auth_token", raw)
	if err != nil || string(out) != `[{"id":"10","name":"Web","slug":"web","organization":{"id":"1","name":"Acme","slug":"acme"}}]` {
		t.Fatalf("out=%s err=%v", out, err)
	}
	reqs := f.all()
	if len(reqs) != 3 || reqs[0] != "sentry.io /api/0/organizations/? Bearer tok" || reqs[1] != "eu.sentry.io /api/0/organizations/acme/projects/?limit=100 Bearer tok" {
		t.Fatalf("requests = %q", reqs)
	}
	if _, err := TestAuthToken(context.Background(), " "); err == nil || err.Error() != "Enter a Sentry auth token first." {
		t.Fatalf("err = %v", err)
	}
}

func TestOverMemberLimitOrgNamesTheOrganization(t *testing.T) {
	f := newFakeSentry(t)
	f.on("sentry.io /api/0/organizations/", 200, orgsBody)
	f.on("eu.sentry.io /api/0/organizations/acme/projects/", 403, `{"detail":{"code":"member-disabled-over-limit"}}`)
	_, err := TestAuthToken(context.Background(), "tok")
	if err == nil || err.Error() != "Sentry organization 'acme' is over its member limit, so its projects cannot be read." {
		t.Fatalf("err = %v", err)
	}
}

func TestListIssuesMergesLinkedProjectsAndCachesRegion(t *testing.T) {
	f := newFakeSentry(t)
	f.on("sentry.io /api/0/organizations/", 200, orgsBody)
	f.on("eu.sentry.io /api/0/projects/acme/web/issues/", 200, "["+issueJSON("1", "2026-02-01")+","+issueJSON("2", "2026-03-01")+"]")
	f.on("sentry.io /api/0/projects/beta/api/issues/", 500, `oops`)
	rt := newRuntime(t, monorepo())

	raw, _ := json.Marshal(map[string]any{"projectId": "p1", "query": " crash "})
	out, err := core.Dispatch(context.Background(), rt, "list_sentry_issues", raw)
	if err != nil {
		t.Fatal(err)
	}
	var issues []Issue
	_ = json.Unmarshal(out, &issues)
	if len(issues) != 2 || issues[0].ID != "2" || issues[1].ID != "1" {
		t.Fatalf("issues = %s", out)
	}
	var sawQuery bool
	for _, r := range f.all() {
		if strings.HasPrefix(r, "eu.sentry.io /api/0/projects/acme/web/issues/?query=is%3Aunresolved+crash&limit=100&sort=date ") {
			sawQuery = true
		}
	}
	if !sawQuery {
		t.Fatalf("requests = %q", f.all())
	}
	data, _ := projects.LoadProjectsData(rt)
	if u := data.FindProject("p1").SentryBaseURL; u == nil || *u != "https://eu.sentry.io" {
		t.Fatalf("cached region = %v", u)
	}

	// Every linked project failing returns the first error.
	f.on("eu.sentry.io /api/0/projects/acme/web/issues/", 401, `{}`)
	_, err = ListIssues(context.Background(), rt, "p1", nil)
	if err == nil || !strings.Contains(err.Error(), "missing the event:read scope") {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigErrors(t *testing.T) {
	p := monorepo()
	p.SentryProjects, p.SentryOrganizationSlug, p.SentryProjectSlug = nil, nil, nil
	rt := newRuntime(t, p)
	if _, err := ListIssues(context.Background(), rt, "p1", nil); err == nil || err.Error() != "No Sentry project configured. Add it in project settings." {
		t.Fatalf("err = %v", err)
	}
	p = monorepo()
	p.SentryAuthToken = ptr("  ")
	rt = newRuntime(t, p)
	if _, err := ListProjects(context.Background(), rt, "p1"); err == nil ||
		err.Error() != "No Sentry auth token configured. Add one in Settings → Integrations, or override per-project." {
		t.Fatalf("err = %v", err)
	}
}

func TestIssueContextLifecycle(t *testing.T) {
	f := newFakeSentry(t)
	f.on("sentry.io /api/0/organizations/", 200, orgsBody)
	// The issue lives in the second org's region; the first region 404s.
	f.on("sentry.io /api/0/issues/77/", 200, issueJSON("77", "2026-03-01"))
	f.on("sentry.io /api/0/issues/77/events/latest/", 200, `{"message":"boom"}`)
	p := monorepo()
	p.SentryBaseURL = ptr("https://eu.sentry.io")
	rt := newRuntime(t, p)
	ctx := context.Background()

	got, err := LoadIssueContext(ctx, rt, "s1", "p1", "77")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "77" || got.ShortID != "WEB-77" || got.Permalink != "https://acme.sentry.io/issues/77/" || !strings.Contains(got.Content, "## Latest Event\n\nboom") {
		t.Fatalf("context = %+v", got)
	}
	file := filepath.Join(rt.DataDir, "git-context", "monorepo-sentry-77.md")
	if data, err := os.ReadFile(file); err != nil || string(data) != got.Content {
		t.Fatalf("file = %q, %v", data, err)
	}
	refs, _ := github.LoadContextReferences(rt)
	if e := refs.Sentry["monorepo::77"]; len(e.Sessions) != 1 || e.Sessions[0] != "s1" {
		t.Fatalf("sentry refs = %+v", refs.Sentry)
	}

	contents, err := GetIssueContextContents(ctx, rt, "w1", ptr("s1"), "p1")
	if err != nil || len(contents) != 1 || contents[0].ShortID != "WEB-77" || contents[0].Title != "T77" ||
		contents[0].Permalink != "https://acme.sentry.io/issues/77/" || contents[0].Content != got.Content {
		t.Fatalf("contents = %+v, %v", contents, err)
	}

	raw, _ := json.Marshal(map[string]string{"sessionId": "s1", "projectId": "p1", "issueId": "77"})
	if out, err := core.Dispatch(ctx, rt, "remove_sentry_issue_context", raw); err != nil || string(out) != "null" {
		t.Fatalf("remove: %s, %v", out, err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("file still exists: %v", err)
	}
	if keys, _ := SessionRefs(rt, "s1"); len(keys) != 0 {
		t.Fatalf("refs = %v", keys)
	}
}

func TestSavingPreferencesClearsInheritedRegionCaches(t *testing.T) {
	inherits := projects.Project{ID: "a", Name: "a", Path: "/x/a", SentryBaseURL: ptr("https://eu.sentry.io")}
	own := projects.Project{ID: "b", Name: "b", Path: "/x/b", SentryAuthToken: ptr("own"), SentryBaseURL: ptr("https://us.sentry.io")}
	rt := newRuntime(t, inherits, own)
	ctx := context.Background()

	prefs := preferences.Default()
	prefs.SentryAuthToken = ptr("global")
	if err := preferences.Save(ctx, rt, prefs); err != nil {
		t.Fatal(err)
	}
	data, _ := projects.LoadProjectsData(rt)
	if data.FindProject("a").SentryBaseURL != nil || data.FindProject("b").SentryBaseURL == nil {
		t.Fatalf("after token change: a=%v b=%v", data.FindProject("a").SentryBaseURL, data.FindProject("b").SentryBaseURL)
	}

	// An unchanged token leaves a cache in place.
	data.FindProject("a").SentryBaseURL = ptr("https://eu.sentry.io")
	if err := projects.SaveProjectsData(rt, data); err != nil {
		t.Fatal(err)
	}
	if err := preferences.Save(ctx, rt, prefs); err != nil {
		t.Fatal(err)
	}
	data, _ = projects.LoadProjectsData(rt)
	if data.FindProject("a").SentryBaseURL == nil {
		t.Fatal("unchanged token cleared the cache")
	}
}
