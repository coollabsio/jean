package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

const (
	token  = "orb_secret_token_123"
	ws     = "0190a000-0000-7000-8000-000000000001"
	ws2    = "0190a000-0000-7000-8000-000000000002"
	projA  = "0190a000-0000-7000-8000-0000000000a1"
	projB  = "0190a000-0000-7000-8000-0000000000b1"
	todo   = "0190a000-0000-7000-8000-000000000501"
	done   = "0190a000-0000-7000-8000-000000000502"
	bug    = "0190a000-0000-7000-8000-000000000601"
	ana    = "0190a000-0000-7000-8000-000000000701"
	taskID = "0190a000-0000-7000-8000-000000000901"
)

func ptr(s string) *string { return &s }

// fakeOrbit records requests and answers them with handle.
type fakeOrbit struct {
	url    string
	mu     sync.Mutex
	reqs   []*http.Request
	handle func(w http.ResponseWriter, r *http.Request)
}

func (f *fakeOrbit) requests() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.reqs...)
}

// paths lists "path?query" of every request after the API prefix.
func (f *fakeOrbit) paths() []string {
	var out []string
	for _, r := range f.requests() {
		p := strings.TrimPrefix(r.URL.Path, "/api/public/v1")
		if r.URL.RawQuery != "" {
			p += "?" + r.URL.RawQuery
		}
		out = append(out, p)
	}
	return out
}

func reply(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	// A redirect status would send a redirect-following client here.
	w.Header().Set("Location", "http://evil.example/")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func newFake(t *testing.T, handle func(w http.ResponseWriter, r *http.Request)) *fakeOrbit {
	t.Helper()
	resetLookupCache()
	f := &fakeOrbit{handle: handle}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.reqs = append(f.reqs, r.Clone(context.Background()))
		f.mu.Unlock()
		f.handle(w, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeOrbit) client(t *testing.T, projectIDs ...string) *client {
	t.Helper()
	base, err := ParseBaseURL(f.url + "/api/public/v1/")
	if err != nil {
		t.Fatal(err)
	}
	return newClient(config{token: token, baseURL: base, projectIDs: projectIDs})
}

func taskJSON(id, project, status, ident, updated string, extra string) string {
	return fmt.Sprintf(`{"id":%q,"project_id":%q,"number":1,"status_id":%q,"title":"Task %s","description":"",`+
		`"priority":"high","assignee_ids":[],"label_ids":[],"created_at":"2026-12-01T10:00:00Z","updated_at":%q,`+
		`"completed_at":null,"identifier":%q,"url":"https://app.orbit.so/tasks/%s?workspace=%s"%s}`,
		id, project, status, ident, updated, ident, id, ws, extra)
}

func uuid(n int) string { return fmt.Sprintf("0190a000-0000-7000-8000-%012d", n) }

// lookupRoutes answers /me, statuses, labels and members; it returns false
// for other paths.
func lookupRoutes(w http.ResponseWriter, r *http.Request) bool {
	p := strings.TrimPrefix(r.URL.Path, "/api/public/v1")
	switch {
	case p == "/me":
		reply(w, 200, `{"token":{"id":"t"},"workspace":{"id":"`+ws+`","name":"Acme"},"workspaces":[{"id":"`+ws+`","name":"Acme"}]}`)
	case strings.HasSuffix(p, "/statuses"):
		reply(w, 200, `{"items":[{"id":"`+todo+`","name":"Todo","color":"#111","category":"started"},{"id":"`+done+`","name":"Done","color":"#0f0","category":"completed"}],"next_cursor":null}`)
	case strings.HasSuffix(p, "/labels"):
		reply(w, 200, `{"items":[{"id":"`+bug+`","name":"bug","color":"#f00"}],"next_cursor":null}`)
	case p == "/workspaces/"+ws+"/members":
		reply(w, 200, `{"items":[{"user_id":"`+ana+`","display_name":"Ana"}],"next_cursor":null}`)
	default:
		return false
	}
	return true
}

// ---- URLs and identifiers ---------------------------------------------------

func TestBaseURLNormalization(t *testing.T) {
	for in, want := range map[string]string{
		"":                        "https://app.orbit.so",
		" https://app.orbit.so/ ": "https://app.orbit.so",
		"HTTPS://Orbit.Example.com:443/api/public/v1/": "https://orbit.example.com",
		"https://10.0.0.5:8080/orbit/api?x=1#y":        "https://10.0.0.5:8080/orbit",
		"http://localhost:80/":                         "http://localhost",
		"http://127.0.0.1:3000/api":                    "http://127.0.0.1:3000",
		"http://[::1]:3000":                            "http://[::1]:3000",
		"http://orbit.localhost":                       "http://orbit.localhost",
	} {
		if got, err := NormalizeInstanceURL(in); err != nil || got != want {
			t.Errorf("NormalizeInstanceURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"ftp://orbit.example.com", "file:///etc/passwd", "orbit.example.com", "https://user:pass@orbit.example.com", "https://user@orbit.example.com", "http://orbit.example.com", "http://10.0.0.5:8080", "http://orbit.local", "http://localhost.example.com"} {
		if _, err := ParseBaseURL(in); err == nil {
			t.Errorf("ParseBaseURL(%q) accepted", in)
		}
	}
}

// A canonical instance URL that ends in /api must keep its path when it is
// parsed again (stored project setting, task instanceUrl).
func TestCanonicalInstanceURLKeepsAPIPath(t *testing.T) {
	const ws, task = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	stored, err := normalizeSettings(projects.OrbitProjectSettings{BaseURL: ptr("https://host.example/api/api/public/v1")})
	if err != nil || stored == nil || *stored.BaseURL != "https://host.example/api" {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	p := projects.Project{Orbit: &projects.OrbitProjectSettings{APIToken: ptr("orb"), BaseURL: stored.BaseURL}}
	cfg, err := resolveConfig(&p, &preferences.AppPreferences{})
	if err != nil || cfg.baseURL.String() != "https://host.example/api" {
		t.Fatalf("cfg = %+v, %v", cfg, err)
	}
	if got := apiURL(cfg.baseURL, nil, "me"); got != "https://host.example/api/api/public/v1/me" {
		t.Fatalf("apiURL = %q", got)
	}
	link, ok := TaskLink(TaskDetail{Task: Task{ID: task, WorkspaceID: ws, InstanceURL: newClient(cfg).instanceURL()}})
	if !ok || link.InstanceURL != "https://host.example/api" {
		t.Fatalf("link = %+v, %v", link, ok)
	}
}

func TestBranchNameAndIdentifier(t *testing.T) {
	if got := GenerateBranchName("ENG-12", "Fix the Login bug!"); got != "orbit-eng-12-fix-the-login-bug" {
		t.Fatalf("branch = %q", got)
	}
	if got, ok := ParseIdentifier(" eng-12 "); !ok || got != "ENG-12" {
		t.Fatalf("ParseIdentifier = %q %v", got, ok)
	}
	for _, in := range []string{"ENG", "ENG-0", "../x-1", "EN G-1", "ENG-1/../x"} {
		if _, ok := ParseIdentifier(in); ok {
			t.Errorf("ParseIdentifier(%q) accepted", in)
		}
	}
}

// ---- Task lists -------------------------------------------------------------

func TestListTasksMapsLookupsAndDropsClosedTasks(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		reply(w, 200, `{"items":[`+
			taskJSON(uuid(1), projA, todo, "ENG-1", "2026-12-02T10:00:00Z", `,"label_ids":["`+bug+`"],"assignee_ids":["`+ana+`"],"description":"Steps","priority":"urgent"`)+`,`+
			taskJSON(uuid(2), projA, done, "ENG-2", "2026-12-03T10:00:00Z", "")+
			`],"next_cursor":"orbit-c2"}`)
	})
	page, err := f.client(t).listTasks(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor == nil || *page.NextCursor != "orbit-c2" || len(page.Items) != 1 {
		t.Fatalf("page = %+v", page)
	}
	got, _ := json.Marshal(page.Items[0])
	want := `{"id":"` + uuid(1) + `","identifier":"ENG-1","title":"Task ENG-1","description":"Steps",` +
		`"state":{"name":"Todo","type":"started","color":"#111"},"labels":[{"name":"bug","color":"#f00"}],` +
		`"assignee":{"name":"Ana","displayName":"Ana"},"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-02T10:00:00Z",` +
		`"url":"https://app.orbit.so/tasks/` + uuid(1) + `?workspace=` + ws + `","priority":1,"priorityLabel":"Urgent",` +
		`"projectId":"` + projA + `","workspaceId":"` + ws + `","instanceUrl":"` + f.url + `"}`
	if string(got) != want {
		t.Fatalf("task\n got %s\nwant %s", got, want)
	}
	reqs := f.requests()
	for _, r := range reqs {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Fatalf("authorization = %q on %s", r.Header.Get("Authorization"), r.URL)
		}
	}
	if paths := f.paths(); !contains(paths, "/workspaces/"+ws+"/tasks?limit=50&order=desc&sort=updated_at") {
		t.Fatalf("paths = %v", paths)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestListTasksCombinesCursorsOfSeveralProjects(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		q := r.URL.Query()
		switch q.Get("project_id") + "|" + q.Get("cursor") {
		case projA + "|":
			reply(w, 200, `{"items":[`+taskJSON(uuid(1), projA, todo, "A-1", "2026-12-01T10:00:00Z", "")+`],"next_cursor":"a-page-2"}`)
		case projB + "|":
			reply(w, 200, `{"items":[`+taskJSON(uuid(2), projB, todo, "B-1", "2026-12-05T10:00:00Z", "")+`],"next_cursor":null}`)
		case projA + "|a-page-2":
			reply(w, 200, `{"items":[`+taskJSON(uuid(3), projA, todo, "A-2", "2026-11-01T10:00:00Z", "")+`],"next_cursor":null}`)
		default:
			reply(w, 400, `{"title":"Bad Request","detail":"unexpected `+q.Encode()+`"}`)
		}
	})
	c := f.client(t, projA, projB)
	first, err := c.listTasks(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || first.Items[0].Identifier != "B-1" || first.Items[1].Identifier != "A-1" {
		t.Fatalf("first page = %+v", first.Items)
	}
	if first.NextCursor == nil {
		t.Fatal("first page must have a next cursor")
	}
	if decoded, err := decodeCursor(*first.NextCursor); err != nil || !reflect.DeepEqual(decoded, projectCursor{projA: "a-page-2"}) {
		t.Fatalf("cursor = %v, %v", decoded, err)
	}

	before := len(f.requests())
	second, err := c.listTasks(context.Background(), *first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 1 || second.Items[0].Identifier != "A-2" || second.NextCursor != nil {
		t.Fatalf("second page = %+v", second)
	}
	var taskReqs []string
	for _, p := range f.paths()[before:] {
		if strings.Contains(p, "/tasks?") {
			taskReqs = append(taskReqs, p)
		}
	}
	if want := []string{"/workspaces/" + ws + "/tasks?cursor=a-page-2&limit=50&order=desc&project_id=" + projA + "&sort=updated_at"}; !reflect.DeepEqual(taskReqs, want) {
		t.Fatalf("second page requests = %v", taskReqs)
	}

	if _, err := c.listTasks(context.Background(), "not-base64!"); err == nil || err.Error() != "Invalid Orbit task cursor" {
		t.Fatalf("bad cursor err = %v", err)
	}
}

func TestListTasksSkipsInaccessibleProjectsAndFailsOnlyWhenAllFail(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		if r.URL.Query().Get("project_id") == projA {
			reply(w, 200, `{"items":[`+taskJSON(uuid(1), projA, todo, "A-1", "2026-12-01T10:00:00Z", "")+`],"next_cursor":null}`)
			return
		}
		reply(w, 404, `{"type":"about:blank","title":"Not Found","status":404,"code":"not_found"}`)
	})
	page, err := f.client(t, projA, projB).listTasks(context.Background(), "")
	if err != nil || len(page.Items) != 1 || page.NextCursor != nil {
		t.Fatalf("page = %+v err = %v", page, err)
	}
	_, err = f.client(t, projB).listTasks(context.Background(), "")
	if err == nil || err.Error() != "Orbit API token has no access to this workspace or project." {
		t.Fatalf("err = %v", err)
	}
}

func TestListTasksRetriesTransientlyFailedProjectOnNextPage(t *testing.T) {
	var bDown sync.Mutex
	bFails := true
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		q := r.URL.Query()
		switch q.Get("project_id") + "|" + q.Get("cursor") {
		case projA + "|":
			reply(w, 200, `{"items":[`+taskJSON(uuid(1), projA, todo, "A-1", "2026-12-01T10:00:00Z", "")+`],"next_cursor":null}`)
		case projB + "|b-page-2":
			bDown.Lock()
			fails := bFails
			bDown.Unlock()
			if fails {
				reply(w, 503, `{"title":"Unavailable"}`)
				return
			}
			reply(w, 200, `{"items":[`+taskJSON(uuid(2), projB, todo, "B-2", "2026-12-05T10:00:00Z", "")+`],"next_cursor":null}`)
		default:
			reply(w, 400, `{"title":"Bad Request","detail":"unexpected `+q.Encode()+`"}`)
		}
	})
	c := f.client(t, projA, projB)
	cursor := *encodeCursor(projectCursor{projA: "", projB: "b-page-2"})
	page, err := c.listTasks(context.Background(), cursor)
	if err != nil || len(page.Items) != 1 || page.Items[0].Identifier != "A-1" || page.NextCursor == nil {
		t.Fatalf("page = %+v err = %v", page, err)
	}
	if decoded, err := decodeCursor(*page.NextCursor); err != nil || !reflect.DeepEqual(decoded, projectCursor{projB: "b-page-2"}) {
		t.Fatalf("cursor = %v, %v", decoded, err)
	}
	// Still down: only B is left, so the error reaches the caller.
	if _, err := c.listTasks(context.Background(), *page.NextCursor); err == nil {
		t.Fatal("want error while B is down")
	}
	bDown.Lock()
	bFails = false
	bDown.Unlock()
	page, err = c.listTasks(context.Background(), *page.NextCursor)
	if err != nil || len(page.Items) != 1 || page.Items[0].Identifier != "B-2" || page.NextCursor != nil {
		t.Fatalf("retried page = %+v err = %v", page, err)
	}
}

func TestFailedLookupsFallBackToUnknownStatusAndNoAssignee(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/tasks"):
			reply(w, 200, `{"items":[`+taskJSON(uuid(1), projA, todo, "A-1", "2026-12-01T10:00:00Z", `,"assignee_ids":["`+ana+`"],"label_ids":["`+bug+`"]`)+`],"next_cursor":null}`)
		default:
			reply(w, 500, `{"title":"Internal Server Error","status":500}`)
		}
	})
	c := f.client(t)
	c.config.workspaceID = ws
	page, err := c.listTasks(context.Background(), "")
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("page = %+v err = %v", page, err)
	}
	got := page.Items[0]
	if got.State != (Status{Name: "Unknown", Category: "unstarted", Color: "#94a3b8"}) || got.Assignee != nil || len(got.Labels) != 0 {
		t.Fatalf("task = %+v", got)
	}
}

func TestSearchQueriesEachSelectedProjectIncludingClosedTasks(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		pid := r.URL.Query().Get("project_id")
		if r.URL.Query().Get("q") != "login" {
			reply(w, 400, `{"title":"no q"}`)
			return
		}
		reply(w, 200, `{"items":[`+taskJSON(uuid(len(pid)), pid, done, "X-1", "2026-12-01T10:00:00Z", "")+`],"next_cursor":"more"}`)
	})
	tasks, err := f.client(t, projA, projB).search(context.Background(), "login")
	if err != nil || len(tasks) != 2 || tasks[0].State.Category != "completed" {
		t.Fatalf("tasks = %+v err = %v", tasks, err)
	}
}

// ---- Task detail ------------------------------------------------------------

func TestGetTaskPaginatesCommentsOldestFirstWithServiceAccountAuthor(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/api/public/v1")
		switch p {
		case "/workspaces/" + ws + "/tasks/ENG-7":
			reply(w, 200, taskJSON(taskID, projA, todo, "ENG-7", "2026-12-01T10:00:00Z", ""))
		case "/workspaces/" + ws + "/tasks/" + taskID + "/comments":
			if r.URL.Query().Get("cursor") == "" {
				reply(w, 200, `{"items":[{"author_id":"`+ana+`","author_service_account":null,"body":"second","created_at":"2026-12-02T00:00:00Z"}],"next_cursor":"c2"}`)
			} else {
				reply(w, 200, `{"items":[{"author_id":"`+ana+`","author_service_account":{"id":"x","name":"Deploy Bot"},"body":"first","created_at":"2026-12-01T00:00:00Z"},`+
					`{"author_id":"`+uuid(99)+`","author_service_account":null,"body":"third","created_at":"2026-12-03T00:00:00Z"}],"next_cursor":null}`)
			}
		default:
			reply(w, 404, `{"title":"Not Found"}`)
		}
	})
	detail, err := f.client(t).getTask(context.Background(), "eng-7")
	if err != nil {
		t.Fatal(err)
	}
	want := []Comment{
		{Body: "first", User: &User{Name: "Deploy Bot", DisplayName: "Deploy Bot"}, CreatedAt: "2026-12-01T00:00:00Z"},
		{Body: "second", User: &User{Name: "Ana", DisplayName: "Ana"}, CreatedAt: "2026-12-02T00:00:00Z"},
		{Body: "third", CreatedAt: "2026-12-03T00:00:00Z"},
	}
	if detail.Identifier != "ENG-7" || !reflect.DeepEqual(detail.Comments, want) {
		t.Fatalf("detail = %+v comments = %+v", detail.Task, detail.Comments)
	}
	if _, err := f.client(t).getTask(context.Background(), "../me"); err == nil || err.Error() != "Invalid Orbit task ID or identifier" {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.client(t).getTask(context.Background(), "ENG-404"); err == nil || err.Error() != "Orbit task not found or the token cannot use it." {
		t.Fatalf("err = %v", err)
	}
}

func TestTaskDetailJSONAlwaysHasListsAndRoundTrips(t *testing.T) {
	d := TaskDetail{Task: Task{ID: taskID, Identifier: "ENG-7"}}
	out, _ := json.Marshal(d)
	if !strings.Contains(string(out), `"labels":[]`) || !strings.Contains(string(out), `"comments":[]`) {
		t.Fatalf("json = %s", out)
	}
	d.Comments = []Comment{{Body: "hi"}}
	out, _ = json.Marshal(d)
	var back TaskDetail
	if err := json.Unmarshal(out, &back); err != nil || back.ID != taskID || len(back.Comments) != 1 {
		t.Fatalf("back = %+v err = %v", back, err)
	}
}

// ---- Errors -----------------------------------------------------------------

func TestErrorsMapToMessagesWithoutTheToken(t *testing.T) {
	long := strings.Repeat("x", 400)
	cases := []struct {
		status  int
		header  string
		body    string
		want    string
		taskReq bool
	}{
		{401, "", `{"title":"Unauthorized","code":"unauthorized"}`, "Orbit API token is invalid or expired. Update it in Settings → Integrations.", false},
		{403, "", `{"title":"Forbidden","code":"insufficient_scope"}`, "Orbit API token has no access to this workspace or project.", false},
		{404, "", `{"title":"Not Found"}`, "Orbit API token has no access to this workspace or project.", false},
		{404, "", `{"title":"Not Found"}`, "Orbit task not found or the token cannot use it.", true},
		{429, "17", `{"title":"Too Many Requests"}`, "Orbit rate limit reached. Try again in 17 s.", false},
		{500, "", `{"title":"Internal Server Error","detail":"db down ` + token + `"}`, "Orbit API error (500): db down [redacted]", false},
		{502, "", long, "Orbit API error (502): Bad Gateway", false},
		{503, "", `{"title":"Unavailable","detail":"` + long + `"}`, "Orbit API error (503): " + long[:300], false},
		{302, "", ``, "Orbit API redirected the request. Check the Orbit base URL.", false},
	}
	for _, tc := range cases {
		f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
			if tc.header != "" {
				w.Header().Set("Retry-After", tc.header)
			}
			reply(w, tc.status, tc.body)
		})
		c := f.client(t)
		c.config.workspaceID = ws
		var err error
		if tc.taskReq {
			_, err = c.getTask(context.Background(), "ENG-1")
		} else {
			_, err = c.listTasks(context.Background(), "")
		}
		if err == nil || err.Error() != tc.want {
			t.Errorf("status %d: err = %v, want %q", tc.status, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), token) {
			t.Errorf("status %d: token leaked: %v", tc.status, err)
		}
		if n := len(f.requests()); n != 1 {
			t.Errorf("status %d: %d requests (redirect followed?)", tc.status, n)
		}
	}
}

func TestNetworkErrorNamesTheInstance(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.URL
	srv.Close()
	base, _ := ParseBaseURL(addr)
	c := newClient(config{token: token, baseURL: base, workspaceID: ws})
	_, err := c.listTasks(context.Background(), "")
	if err == nil || !strings.HasPrefix(err.Error(), "Could not connect to Orbit at "+addr+": ") || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
}

func TestConfigRequiresATokenAndFallsBackToGlobal(t *testing.T) {
	p := projects.Project{ID: "p1", Name: "Jean"}
	var none preferences.AppPreferences
	_, err := resolveConfig(&p, &none)
	if err == nil || err.Error() != "No Orbit API token configured. Add one in Settings → Integrations." {
		t.Fatalf("err = %v", err)
	}
	global := none
	global.OrbitAPIToken = ptr(" orb_global ")
	global.OrbitBaseURL = ptr("https://orbit.example.com/api")
	cfg, err := resolveConfig(&p, &global)
	if err != nil || cfg.token != "orb_global" || cfg.baseURL.String() != "https://orbit.example.com" || cfg.workspaceID != "" {
		t.Fatalf("cfg = %+v err = %v", cfg, err)
	}
	p.Orbit = &projects.OrbitProjectSettings{APIToken: ptr("orb_project"), WorkspaceID: ptr(strings.ToUpper(ws)), ProjectIDs: []string{projA, " ", projA}}
	cfg, err = resolveConfig(&p, &global)
	if err != nil || cfg.token != "orb_project" || cfg.workspaceID != ws || !reflect.DeepEqual(cfg.projectIDs, []string{projA}) {
		t.Fatalf("cfg = %+v err = %v", cfg, err)
	}
}

// ---- Context files and commands ---------------------------------------------

func newRuntime(t *testing.T, settings *projects.OrbitProjectSettings) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	p := projects.Project{ID: "p1", Name: "Jean", Path: "/tmp/jean", DefaultBranch: "main", Orbit: settings}
	if err := projects.SaveProjectsData(rt, &projects.ProjectsData{Projects: []projects.Project{p}}); err != nil {
		t.Fatal(err)
	}
	return rt
}

func dispatch(t *testing.T, rt *core.Runtime, name string, args map[string]any) (string, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	out, err := core.Dispatch(context.Background(), rt, name, raw)
	return string(out), err
}

func detailIn(workspaceID, instance string) TaskDetail {
	desc := "Broken login"
	return TaskDetail{
		Task: Task{ID: taskID, Identifier: "eng-7", Title: "Login\nfails", Description: &desc,
			State: Status{Name: "Todo", Category: "started"}, PriorityLabel: "High",
			URL: instance + "/tasks/" + taskID, WorkspaceID: workspaceID, InstanceURL: instance},
		Comments: []Comment{{Body: "Seen on prod", User: &User{Name: "Ana", DisplayName: "Ana"}, CreatedAt: "2026-12-01T00:00:00Z"}},
	}
}

func TestContextFilesAreScopedPerWorkspaceAndRoundTrip(t *testing.T) {
	rt := newRuntime(t, &projects.OrbitProjectSettings{APIToken: ptr(token)})
	p1, err := WriteTaskContext(rt, "Jean", detailIn(ws, "HTTPS://App.Orbit.so/"), "wt1")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := WriteTaskContext(rt, "Jean", detailIn(ws2, "https://app.orbit.so"), "wt1")
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 || !strings.Contains(filepath.Base(p1), "Jean-orbit-") || !strings.Contains(filepath.Base(p2), "Jean-orbit-") {
		t.Fatalf("paths = %s, %s", p1, p2)
	}
	content, _ := os.ReadFile(p1)
	if strings.Contains(string(content), token) {
		t.Fatal("token written to the context file")
	}
	if !strings.HasPrefix(string(content), "# Orbit Task ENG-7: Login fails\n\n- **Status**: Todo\n- **Priority**: High\n") ||
		!strings.Contains(string(content), "## Description\n\nBroken login\n\n## Comments\n\n### Ana (2026-12-01T00:00:00Z)\n\nSeen on prod") {
		t.Fatalf("content = %q", content)
	}

	out, err := dispatch(t, rt, "list_loaded_orbit_task_contexts", map[string]any{"session_id": "s1", "worktree_id": "wt1", "project_id": "p1"})
	if err != nil {
		t.Fatal(err)
	}
	var loaded []LoadedTaskContext
	_ = json.Unmarshal([]byte(out), &loaded)
	if len(loaded) != 2 {
		t.Fatalf("loaded = %s", out)
	}
	workspaces := map[string]LoadedTaskContext{}
	for _, l := range loaded {
		workspaces[l.WorkspaceID] = l
	}
	l := workspaces[ws]
	if l.TaskID != taskID || l.Identifier != "ENG-7" || l.Title != "Login fails" || l.CommentCount != 1 ||
		l.InstanceURL != "https://app.orbit.so" || l.URL == nil || l.ProjectName != "Jean" || workspaces[ws2].TaskID != taskID {
		t.Fatalf("loaded = %+v", loaded)
	}
	if !strings.Contains(out, `"workspaceId":"`+ws+`","instanceUrl":"https://app.orbit.so"`) {
		t.Fatalf("json = %s", out)
	}

	out, err = dispatch(t, rt, "get_orbit_task_context_contents", map[string]any{"sessionId": "s1", "worktreeId": "wt1", "projectId": "p1"})
	var contents []TaskContextContent
	_ = json.Unmarshal([]byte(out), &contents)
	if err != nil || len(contents) != 2 || contents[0].TaskID != taskID || contents[0].Identifier != "ENG-7" {
		t.Fatalf("contents = %s err = %v", out, err)
	}
	for _, c := range contents {
		l, ok := workspaces[c.WorkspaceID]
		if !ok || c.InstanceURL != l.InstanceURL || !strings.Contains(c.Content, c.WorkspaceID) {
			t.Fatalf("content scope = %+v", c)
		}
	}
	if contents[0].WorkspaceID == contents[1].WorkspaceID {
		t.Fatalf("contents share a workspace: %s", out)
	}
	if got := ContextPaths(rt, "s1", "wt1"); len(got) != 2 {
		t.Fatalf("paths = %v", got)
	}
	if got := ContextPaths(rt, "s1", "other"); len(got) != 0 {
		t.Fatalf("unrelated session sees %v", got)
	}
	out, _ = dispatch(t, rt, "list_loaded_orbit_task_contexts", map[string]any{"sessionId": "s1", "projectId": "p1"})
	if out != "[]" {
		t.Fatalf("session without worktree = %s", out)
	}
	refs, _ := github.LoadContextReferences(rt)
	if len(refs.Orbit) != 2 {
		t.Fatalf("orbit refs = %+v", refs.Orbit)
	}
}

func TestWriteTaskContextRejectsUnscopedOrUnsafeDetails(t *testing.T) {
	rt := newRuntime(t, nil)
	for name, d := range map[string]TaskDetail{
		"no workspace":   detailIn("", "https://app.orbit.so"),
		"bad instance":   detailIn(ws, "file:///etc"),
		"bad task id":    func() TaskDetail { d := detailIn(ws, "https://app.orbit.so"); d.ID = "../x"; return d }(),
		"bad identifier": func() TaskDetail { d := detailIn(ws, "https://app.orbit.so"); d.Identifier = "../x-1"; return d }(),
	} {
		if _, err := WriteTaskContext(rt, "Jean", d, "s1"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCommandsReadThroughDispatch(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/api/public/v1")
		switch p {
		case "/workspaces/" + ws + "/projects":
			reply(w, 200, `{"items":[{"id":"`+projA+`","name":"Engineering","key":"ENG","color":"#123","version":1}],"next_cursor":null}`)
		case "/workspaces/" + ws + "/tasks":
			reply(w, 200, `{"items":[`+taskJSON(uuid(1), projA, todo, "ENG-1", "2026-12-01T10:00:00Z", "")+`],"next_cursor":null}`)
		default:
			reply(w, 404, `{"title":"Not Found"}`)
		}
	})
	rt := newRuntime(t, &projects.OrbitProjectSettings{APIToken: ptr(token), BaseURL: ptr(f.url)})
	out, err := dispatch(t, rt, "list_orbit_workspaces", map[string]any{"projectId": "p1"})
	if err != nil || out != `[{"id":"`+ws+`","name":"Acme"}]` {
		t.Fatalf("workspaces = %s %v", out, err)
	}
	out, err = dispatch(t, rt, "list_orbit_projects", map[string]any{"projectId": "p1"})
	if err != nil || out != `[{"id":"`+projA+`","name":"Engineering","key":"ENG","color":"#123"}]` {
		t.Fatalf("projects = %s %v", out, err)
	}
	out, err = dispatch(t, rt, "list_orbit_tasks", map[string]any{"projectId": "p1", "cursor": nil})
	if err != nil || !strings.HasPrefix(out, `{"items":[{"id":"`+uuid(1)+`"`) || !strings.HasSuffix(out, `],"nextCursor":null}`) {
		t.Fatalf("tasks = %s %v", out, err)
	}
	if _, err := dispatch(t, rt, "get_orbit_task", map[string]any{"projectId": "p1"}); err == nil || err.Error() != "Missing field: task_id" {
		t.Fatalf("err = %v", err)
	}
	out, err = dispatch(t, rt, "search_orbit_tasks", map[string]any{"projectId": "p1", "query": "  "})
	if err != nil || out != "[]" {
		t.Fatalf("empty search = %s %v", out, err)
	}
}

func TestUpdateProjectOrbitSettingsNormalizesAndInvalidates(t *testing.T) {
	rt := newRuntime(t, nil)
	var events bytes.Buffer
	rt.Subscribe(func(event string, payload json.RawMessage) { events.WriteString(event + " " + string(payload) + "\n") })
	out, err := dispatch(t, rt, "update_project_orbit_settings", map[string]any{"projectId": "p1", "settings": map[string]any{
		"api_token": " orb_x ", "base_url": "HTTPS://Orbit.Example.com/api/public/v1/", "workspace_id": "", "project_ids": []string{strings.ToUpper(projA), projA, ""},
	}})
	if err != nil || !strings.Contains(out, `"orbit":{"api_token":"orb_x","base_url":"https://orbit.example.com","project_ids":["`+projA+`"]}`) {
		t.Fatalf("out = %s err = %v", out, err)
	}
	if events.String() != "cache:invalidate {\"keys\":[\"projects\"]}\n" {
		t.Fatalf("events = %q", events.String())
	}
	if _, err := dispatch(t, rt, "update_project_orbit_settings", map[string]any{"projectId": "p1", "settings": map[string]any{"project_ids": []string{"../x"}}}); err == nil {
		t.Fatal("bad project id accepted")
	}
	if _, err := dispatch(t, rt, "update_project_orbit_settings", map[string]any{"projectId": "p1", "settings": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	data, _ := projects.LoadProjectsData(rt)
	if data.FindProject("p1").Orbit != nil {
		t.Fatal("empty settings should clear the override")
	}
}

func TestContextFileOfAProjectNameWithSeparatorsStaysInTheContextsDir(t *testing.T) {
	rt := newRuntime(t, &projects.OrbitProjectSettings{APIToken: ptr(token)})
	for _, name := range []string{"Team/API", `Team\API`, "a::b"} {
		path, err := WriteTaskContext(rt, name, detailIn(ws, "https://app.orbit.so"), "wt-"+name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if filepath.Dir(path) != github.ContextsDir(rt) || !IsContextFile(path) {
			t.Fatalf("%s: path = %s", name, path)
		}
		if got := ContextPaths(rt, "none", "wt-"+name); !reflect.DeepEqual(got, []string{path}) {
			t.Fatalf("%s: ContextPaths = %v", name, got)
		}
	}
}

func TestLoadedContextsSurviveAProjectRename(t *testing.T) {
	rt := newRuntime(t, &projects.OrbitProjectSettings{APIToken: ptr(token)})
	path, err := WriteTaskContext(rt, "Jean", detailIn(ws, "https://app.orbit.so"), "wt1")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := projects.LoadProjectsData(rt)
	data.FindProject("p1").Name = "Renamed"
	if err := projects.SaveProjectsData(rt, data); err != nil {
		t.Fatal(err)
	}
	loaded, err := ListLoadedTaskContexts(rt, "s1", ptr("wt1"), "p1")
	if err != nil || len(loaded) != 1 || loaded[0].Identifier != "ENG-7" || loaded[0].ProjectName != "Renamed" {
		t.Fatalf("loaded = %+v err = %v", loaded, err)
	}
	contents, err := GetTaskContextContents(rt, "s1", ptr("wt1"), "p1")
	if err != nil || len(contents) != 1 {
		t.Fatalf("contents = %+v err = %v", contents, err)
	}
	if got := ContextPaths(rt, "s1", "wt1"); !reflect.DeepEqual(got, []string{path}) {
		t.Fatalf("paths = %v", got)
	}
}
