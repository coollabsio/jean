package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	origin = "git@gitlab.example.com:group/sub/repo.git"
	enc    = "group%2Fsub%2Frepo"
)

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertEqual[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func assertPaths(t *testing.T, f *fixture, want ...string) {
	t.Helper()
	if got := f.apiPaths(); !slices.Equal(got, want) {
		t.Fatalf("glab api calls:\ngot  %q\nwant %q", got, want)
	}
}

func ptr[T any](v T) *T { return &v }

const issuesJSON = `[
 {"iid":7,"title":"Bug","description":"desc","state":"opened","labels":["bug"],"created_at":"2026-01-01T00:00:00Z","author":{"username":"alice"},"web_url":"https://gitlab.example.com/group/sub/repo/-/issues/7"},
 {"iid":8,"title":"Old","description":null,"state":"closed","labels":[],"created_at":"2026-01-02T00:00:00Z","author":null}
]`

func TestListIssuesMapsIssuesAndUsesRepoWideTotal(t *testing.T) {
	f := newFixture(t, origin).
		on("issues_statistics", `{"statistics":{"counts":{"all":42,"closed":10,"opened":32}}}`).
		on("/issues?", issuesJSON)

	got, err := ListIssues(t.Context(), f.rt, f.repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got), `{"issues":[`+
		`{"number":7,"title":"Bug","body":"desc","state":"OPEN","labels":[{"name":"bug","color":"8b949e"}],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"alice"}},`+
		`{"number":8,"title":"Old","body":null,"state":"CLOSED","labels":[],"createdAt":"2026-01-02T00:00:00Z","author":{"login":"unknown"}}`+
		`],"totalCount":32}`)
	assertPaths(t, f,
		"GET projects/"+enc+"/issues?per_page=100&order_by=created_at&sort=desc&state=opened",
		"GET projects/"+enc+"/issues_statistics",
	)
	for _, c := range f.calls() {
		assertEqual(t, c.GitLabHost, "gitlab.example.com")
		if resolved, _ := filepath.EvalSymlinks(f.repo); c.Dir != f.repo && c.Dir != resolved {
			t.Fatalf("glab ran in %q, want %q", c.Dir, f.repo)
		}
	}
}

func TestListIssuesAllStateFallsBackToPageLength(t *testing.T) {
	f := newFixture(t, origin).
		fail("issues_statistics", "HTTP 403").
		on("/issues?", issuesJSON)

	got, err := ListIssues(t.Context(), f.rt, f.repo, ptr("all"))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got.TotalCount, 2)
	assertEqual(t, f.apiPaths()[0], "GET projects/"+enc+"/issues?per_page=100&order_by=created_at&sort=desc")
}

func TestListIssuesClosedUsesClosedCount(t *testing.T) {
	f := newFixture(t, origin).
		on("issues_statistics", `{"statistics":{"counts":{"all":42,"closed":10,"opened":32}}}`).
		on("/issues?", `[]`)

	got, err := ListIssues(t.Context(), f.rt, f.repo, ptr("closed"))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got), `{"issues":[],"totalCount":10}`)
	assertEqual(t, f.apiPaths()[0], "GET projects/"+enc+"/issues?per_page=100&order_by=created_at&sort=desc&state=closed")
}

func TestGetIssueDetailKeepsOnlyUserNotes(t *testing.T) {
	f := newFixture(t, origin).
		on("/notes?", `[
		 {"body":"changed the description","system":true,"author":{"username":"bot"},"created_at":"t0"},
		 {"body":"   ","author":{"username":"bob"},"created_at":"t1"},
		 {"body":"looks good","author":{"username":"bob"},"created_at":"t2"}
		]`).
		on("/issues/7", `{"iid":7,"title":"Bug","description":"desc","state":"opened","labels":["bug"],"created_at":"t","author":{"username":"alice"},"web_url":"https://x/7"}`)

	got, err := GetIssueDetail(t.Context(), f.rt, f.repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got), `{"number":7,"title":"Bug","body":"desc","state":"OPEN",`+
		`"labels":[{"name":"bug","color":"8b949e"}],"createdAt":"t","author":{"login":"alice"},"url":"https://x/7",`+
		`"comments":[{"body":"looks good","author":{"login":"bob"},"createdAt":"t2"}]}`)
	assertPaths(t, f,
		"GET projects/"+enc+"/issues/7",
		"GET projects/"+enc+"/issues/7/notes?per_page=100&sort=asc&order_by=created_at",
	)
}

func TestGetIssueDetailSurvivesNotesFailure(t *testing.T) {
	f := newFixture(t, origin).
		fail("/notes?", "HTTP 500").
		on("/issues/7", `{"iid":7,"state":"opened"}`)

	got, err := GetIssueDetail(t.Context(), f.rt, f.repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mustJSON(t, got), `"comments":[]`) {
		t.Fatalf("comments not empty array: %s", mustJSON(t, got))
	}
}

func TestGetIssueByNumber(t *testing.T) {
	f := newFixture(t, origin).on("/issues/9", `{"iid":9,"title":"T","state":"locked"}`)
	got, err := GetIssueByNumber(t.Context(), f.rt, f.repo, 9)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got.State, "LOCKED")
	assertEqual(t, got.Number, 9)
}

func TestSearchEncodesQuery(t *testing.T) {
	f := newFixture(t, origin).
		on("/merge_requests?", `[]`).
		on("/issues?", `[]`)

	issues, err := SearchIssues(t.Context(), f.rt, f.repo, "fix a/b&é")
	if err != nil {
		t.Fatal(err)
	}
	mrs, err := SearchMRs(t.Context(), f.rt, f.repo, "x y")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, issues), `[]`)
	assertEqual(t, mustJSON(t, mrs), `[]`)
	assertPaths(t, f,
		"GET projects/"+enc+"/issues?per_page=100&search=fix%20a%2Fb%26%C3%A9",
		"GET projects/"+enc+"/merge_requests?per_page=100&search=x%20y",
	)
}

func TestListLabelsSortsAndNormalizesColor(t *testing.T) {
	f := newFixture(t, origin).on("/labels?", `[
	 {"name":"bug","color":"#d73a4a"},
	 {"name":"Alpha","color":""},
	 {"name":"beta","color":"##00ff00"}
	]`)
	got, err := ListLabels(t.Context(), f.rt, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got),
		`[{"name":"Alpha","color":"8b949e"},{"name":"beta","color":"00ff00"},{"name":"bug","color":"d73a4a"}]`)
	assertPaths(t, f, "GET projects/"+enc+"/labels?per_page=100")
}

const mrJSON = `{"iid":3,"title":"Feat","description":"body","state":"opened","source_branch":"feat","target_branch":"main",` +
	`"draft":false,"work_in_progress":true,"created_at":"t","author":{"username":"carol"},"labels":["x"],"web_url":"https://x/mr/3"}`

func TestListMRsMapsDraftAndState(t *testing.T) {
	f := newFixture(t, origin).on("/merge_requests?", `[`+mrJSON+`]`)
	got, err := ListMRs(t.Context(), f.rt, f.repo, ptr("merged"))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got), `[{"number":3,"title":"Feat","body":"body","state":"OPEN","headRefName":"feat",`+
		`"baseRefName":"main","isDraft":true,"createdAt":"t","author":{"login":"carol"},"labels":[{"name":"x","color":"8b949e"}]}]`)
	assertPaths(t, f, "GET projects/"+enc+"/merge_requests?per_page=100&order_by=created_at&sort=desc&state=merged")
}

func TestGetMRByNumber(t *testing.T) {
	f := newFixture(t, origin).on("/merge_requests/3", mrJSON)
	got, err := GetMRByNumber(t.Context(), f.rt, f.repo, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got.HeadRefName, "feat")
	assertPaths(t, f, "GET projects/"+enc+"/merge_requests/3")
}

func TestGetMRDetailShape(t *testing.T) {
	f := newFixture(t, origin).
		on("/notes?", `[{"body":"hi","author":{"username":"dan"},"created_at":"t1"}]`).
		on("/merge_requests/3", mrJSON)
	got, err := GetMRDetail(t.Context(), f.rt, f.repo, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got), `{"number":3,"title":"Feat","body":"body","state":"OPEN","headRefName":"feat",`+
		`"baseRefName":"main","isDraft":true,"createdAt":"t","author":{"login":"carol"},"url":"https://x/mr/3",`+
		`"labels":[{"name":"x","color":"8b949e"}],"comments":[{"body":"hi","author":{"login":"dan"},"createdAt":"t1"}],`+
		`"reviews":[],"additions":0,"deletions":0,"reviewDecision":"","reviewRequests":[],"statusCheckRollup":[]}`)
	assertPaths(t, f,
		"GET projects/"+enc+"/merge_requests/3",
		"GET projects/"+enc+"/merge_requests/3/notes?per_page=100&sort=asc&order_by=created_at",
	)
}

func TestViewOpenMRForBranch(t *testing.T) {
	f := newFixture(t, origin).on("source_branch=feat%2Fx", `[`+mrJSON+`]`).on("source_branch=", `[]`)
	got, err := ViewOpenMRForBranch(t.Context(), f.rt, f.repo, "feat/x")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || *got != (MRBrief{Number: 3, URL: "https://x/mr/3", Title: "Feat"}) {
		t.Fatalf("got %+v", got)
	}
	assertEqual(t, f.apiPaths()[0],
		"GET projects/"+enc+"/merge_requests?state=opened&source_branch=feat%2Fx&order_by=updated_at&sort=desc&per_page=1")

	none, err := ViewOpenMRForBranch(t.Context(), f.rt, f.repo, "other")
	if err != nil || none != nil {
		t.Fatalf("got %+v, %v; want nil, nil", none, err)
	}
}

func TestViewOpenMRForBranchIgnoresMRWithoutURL(t *testing.T) {
	f := newFixture(t, origin).on("source_branch=", `[{"iid":1,"title":"t"}]`)
	got, err := ViewOpenMRForBranch(t.Context(), f.rt, f.repo, "b")
	if err != nil || got != nil {
		t.Fatalf("got %+v, %v; want nil, nil", got, err)
	}
}

func TestGetMRBrief(t *testing.T) {
	f := newFixture(t, origin).on("/merge_requests/3", mrJSON).on("/merge_requests/4", `{"iid":4}`)
	got, err := GetMRBrief(t.Context(), f.rt, f.repo, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got, MRBrief{Number: 3, URL: "https://x/mr/3", Title: "Feat"})
	_, err = GetMRBrief(t.Context(), f.rt, f.repo, 4)
	assertEqual(t, err.Error(), "MR !4 did not return a valid URL")
}

func TestCreateMRSendsParamsAsRawFields(t *testing.T) {
	f := newFixture(t, origin).on("--method POST", `{"iid":12,"web_url":"https://x/mr/12"}`)
	body := "Line one\nLine & two=\n" + strings.Repeat("x", 10_000)
	got, err := CreateMR(t.Context(), f.rt, f.repo, "feat", "main", "Add thing", body)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got, CreatedMR{Number: 12, URL: "https://x/mr/12"})
	want := []string{"api", "--method", "POST", "projects/" + enc + "/merge_requests",
		"--raw-field", "source_branch=feat",
		"--raw-field", "target_branch=main",
		"--raw-field", "title=Add thing",
		"--raw-field", "description=" + body,
	}
	if got := f.calls()[0].Args; !slices.Equal(got, want) {
		t.Fatalf("argv:\ngot  %q\nwant %q", got, want)
	}
}

func TestMergeMRAppliesProjectDefaultsAndHeadSHA(t *testing.T) {
	f := newFixture(t, origin).
		on("--method PUT", `{}`).
		on("/merge_requests/3", `{"state":"opened","detailed_merge_status":"mergeable","diff_refs":{"head_sha":"cafef00d"}}`).
		on("projects/"+enc, `{"squash_option":"default_off","remove_source_branch_after_merge":true}`)

	if err := MergeMR(t.Context(), f.rt, f.repo, 3); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	want := []string{"api", "--method", "PUT", "projects/" + enc + "/merge_requests/3/merge",
		"--raw-field", "squash=true",
		"--raw-field", "should_remove_source_branch=true",
		"--raw-field", "sha=cafef00d",
	}
	if got := calls[len(calls)-1].Args; !slices.Equal(got, want) {
		t.Fatalf("merge argv:\ngot  %q\nwant %q", got, want)
	}
	assertPaths(t, f,
		"GET projects/"+enc+"/merge_requests/3",
		"GET projects/"+enc,
		"PUT projects/"+enc+"/merge_requests/3/merge",
	)
}

func TestMergeMRFallsBackWhenSettingsUnreadable(t *testing.T) {
	f := newFixture(t, origin).
		on("--method PUT", `{}`).
		on("/merge_requests/3", `{"state":"opened"}`).
		fail("projects/"+enc, "HTTP 403")

	if err := MergeMR(t.Context(), f.rt, f.repo, 3); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	want := []string{"api", "--method", "PUT", "projects/" + enc + "/merge_requests/3/merge",
		"--raw-field", "squash=false", "--raw-field", "should_remove_source_branch=false"}
	if got := calls[len(calls)-1].Args; !slices.Equal(got, want) {
		t.Fatalf("merge argv:\ngot  %q\nwant %q", got, want)
	}
}

func TestMergeMRRejectsBlockedMRWithoutMerging(t *testing.T) {
	f := newFixture(t, origin).on("/merge_requests/3", `{"state":"opened","draft":true}`)
	err := MergeMR(t.Context(), f.rt, f.repo, 3)
	assertEqual(t, err.Error(), "Merge request is a draft; mark it ready before merging")
	assertPaths(t, f, "GET projects/"+enc+"/merge_requests/3")
}

func TestMergeMRMapsHTTPErrors(t *testing.T) {
	f := newFixture(t, origin).
		fail("--method PUT", "HTTP 405 Method Not Allowed").
		on("/merge_requests/3", `{"state":"opened"}`).
		on("projects/"+enc, `{}`)
	err := MergeMR(t.Context(), f.rt, f.repo, 3)
	assertEqual(t, err.Error(), "Merge request is not mergeable (draft, closed, or already merged)")
}

func TestFetchMRStatusRawPrefersRicherFields(t *testing.T) {
	f := newFixture(t, origin).
		on("/merge_requests/1", `{"state":"opened","draft":false,"work_in_progress":true,"merge_status":"can_be_merged",`+
			`"detailed_merge_status":"ci_must_pass","pipeline":{"status":"failed"},"head_pipeline":{"status":"running"},`+
			`"sha":"","diff_refs":{"head_sha":"bbb"},"target_branch":"main"}`).
		on("/merge_requests/2", `{"state":"merged","merge_status":"can_be_merged","pipeline":{"status":"success"},"head_pipeline":null,"sha":"aaa"}`)

	one, err := FetchMRStatusRaw(t.Context(), f.rt, f.repo, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, one.State, "opened")
	assertEqual(t, one.IsDraft, true)
	assertEqual(t, *one.PipelineStatus, "running")
	assertEqual(t, *one.MergeStatus, "ci_must_pass")
	assertEqual(t, *one.SHA, "bbb")
	assertEqual(t, one.TargetBranch, "main")

	two, err := FetchMRStatusRaw(t.Context(), f.rt, f.repo, 2)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, *two.PipelineStatus, "success")
	assertEqual(t, *two.MergeStatus, "can_be_merged")
	assertEqual(t, *two.SHA, "aaa")
}

func TestGetMRReviewCommentsMapsDiffNotes(t *testing.T) {
	f := newFixture(t, origin).on("/discussions?", `[
	 {"notes":[
	   {"body":"inline","author":{"username":"eve"},"created_at":"t1","position":{"new_path":"a.go","old_path":"old.go","new_line":10,"old_line":9}},
	   {"body":"reply","author":{"username":"bob"},"created_at":"t2","resolved":true,"position":{"old_path":"old.go","old_line":4}}
	 ]},
	 {"notes":[
	   {"body":"general","author":{"username":"eve"},"created_at":"t3"},
	   {"body":"system","system":true,"position":{"new_path":"a.go","new_line":1}}
	 ]}
	]`)
	got, err := GetMRReviewComments(t.Context(), f.rt, f.repo, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got), `[`+
		`{"author":{"login":"eve"},"body":"inline","createdAt":"t1","diffHunk":"","path":"a.go","startLine":null,"line":10,"isOutdated":false,"isResolved":true},`+
		`{"author":{"login":"bob"},"body":"reply","createdAt":"t2","diffHunk":"","path":"old.go","startLine":null,"line":4,"isOutdated":false,"isResolved":true}`+
		`]`)
	assertPaths(t, f, "GET projects/"+enc+"/merge_requests/3/discussions?per_page=100")
}

func TestOpenMRWebArgs(t *testing.T) {
	f := newFixture(t, origin).on("mr create", "  https://x/new\n")
	// Push to a local path that does not exist, so the push fails fast
	// without the network.
	git(t, f.repo, "config", "remote.origin.pushurl", filepath.Join(t.TempDir(), "missing"))

	got, err := OpenMRWeb(t.Context(), f.rt, f.repo, true, "develop")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got, "https://x/new")
	if _, err := OpenMRWeb(t.Context(), f.rt, f.repo, false, "  "); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	for i, want := range [][]string{
		{"mr", "create", "--fill", "--web", "--target-branch", "develop", "--draft"},
		{"mr", "create", "--fill", "--web"},
	} {
		if !slices.Equal(calls[i].Args, want) {
			t.Fatalf("call %d argv:\ngot  %q\nwant %q", i, calls[i].Args, want)
		}
		assertEqual(t, calls[i].GitLabHost, "gitlab.example.com")
	}
}

func TestOpenMRWebErrors(t *testing.T) {
	f := newFixture(t, origin).fail("mr create", "boom")
	git(t, f.repo, "config", "remote.origin.pushurl", filepath.Join(t.TempDir(), "missing"))
	_, err := OpenMRWeb(t.Context(), f.rt, f.repo, false, "")
	assertEqual(t, err.Error(), "Failed to open merge request: boom")

	f.rules = nil
	f.fail("mr create", "To authenticate, run glab auth login")
	_, err = OpenMRWeb(t.Context(), f.rt, f.repo, false, "")
	assertEqual(t, err.Error(), "GitLab CLI not authenticated. Run 'glab auth login' first.")
}

func TestGetMRDiff(t *testing.T) {
	f := newFixture(t, origin).on("mr diff 5", "diff --git a/x b/x\n").fail("mr diff 6", "nope")
	got, err := GetMRDiff(t.Context(), f.rt, f.repo, 5)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got, "diff --git a/x b/x\n")
	got, err = GetMRDiff(t.Context(), f.rt, f.repo, 6)
	if err != nil || got != "" {
		t.Fatalf("got %q, %v; want empty, nil", got, err)
	}
}

func TestGlabFailuresMapToRustErrors(t *testing.T) {
	for _, tc := range []struct{ stderr, want string }{
		{"HTTP 401 Unauthorized", "GitLab CLI not authenticated. Run 'glab auth login' first."},
		{"Token is invalid", "GitLab CLI not authenticated. Run 'glab auth login' first."},
		{"HTTP 404 Not Found", "Not found. Is this a GitLab repository?"},
		{"HTTP 500 boom", "glab api failed: HTTP 500 boom"},
	} {
		f := newFixture(t, origin).fail("/labels", tc.stderr)
		_, err := ListLabels(t.Context(), f.rt, f.repo)
		assertEqual(t, err.Error(), tc.want)
	}
}

func TestParseErrorKeepsRustPrefix(t *testing.T) {
	f := newFixture(t, origin).on("/labels", `not json`)
	_, err := ListLabels(t.Context(), f.rt, f.repo)
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to parse glab labels: ") {
		t.Fatalf("got %v", err)
	}
}

func TestRemoteErrors(t *testing.T) {
	f := newFixture(t, "")
	_, err := ListMRs(t.Context(), f.rt, f.repo, nil)
	assertEqual(t, err.Error(), "No origin remote found for this repository")

	f = newFixture(t, "/srv/repos/thing")
	_, err = ListMRs(t.Context(), f.rt, f.repo, nil)
	assertEqual(t, err.Error(), "Could not parse project path from remote: /srv/repos/thing")
	if calls := f.calls(); len(calls) != 0 {
		t.Fatalf("glab ran: %+v", calls)
	}
}

func TestJeanJSONHostOverridesOriginHost(t *testing.T) {
	f := newFixture(t, origin).on("/labels", `[]`)
	config := `{"scripts":{"setup":null,"teardown":null,"run":null},"provider":{"git":"gitlab","host":"https://deploy@code.acme.io/"}}`
	if err := os.WriteFile(filepath.Join(f.repo, "jean.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ListLabels(t.Context(), f.rt, f.repo); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, f.calls()[0].GitLabHost, "code.acme.io")
}

func TestHostWithoutOriginUsesProviderDefault(t *testing.T) {
	f := newFixture(t, "").on("mr diff", "d")
	if _, err := GetMRDiff(t.Context(), f.rt, f.repo, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.repo, "jean.json"), []byte(`{"provider":{"git":"gitlab"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := GetMRDiff(t.Context(), f.rt, f.repo, 1); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	assertEqual(t, calls[0].GitLabHost, "github.com")
	assertEqual(t, calls[1].GitLabHost, "gitlab.com")
}

func TestCanceledContextRunsNothing(t *testing.T) {
	f := newFixture(t, origin).on("", `[]`)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ListLabels(ctx, f.rt, f.repo); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if _, err := GetMRDiff(ctx, f.rt, f.repo, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Fatalf("glab ran: %+v", calls)
	}
}

func TestMappedResultsEncodeEmptyListsAsArrays(t *testing.T) {
	f := newFixture(t, origin).
		fail("issues_statistics", "HTTP 403").
		on("/notes?", `[]`).
		on("/issues/9", `{"iid":9,"state":"opened"}`).
		on("/issues?", `[{"iid":9,"state":"opened"}]`)

	list, err := ListIssues(t.Context(), f.rt, f.repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, list), `{"issues":[{"number":9,"title":"","body":null,"state":"OPEN","labels":[],`+
		`"createdAt":"","author":{"login":"unknown"}}],"totalCount":1}`)

	detail, err := GetIssueDetail(t.Context(), f.rt, f.repo, 9)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, detail), `{"number":9,"title":"","body":null,"state":"OPEN","labels":[],`+
		`"createdAt":"","author":{"login":"unknown"},"url":"","comments":[]}`)
}
