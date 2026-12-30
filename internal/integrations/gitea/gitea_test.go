package gitea

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
)

const origin = "git@gitea.example.com:owner/repo.git"

func assertEqual[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertRequests(t *testing.T, f *fixture, want ...string) {
	t.Helper()
	if got := f.requests(); !slices.Equal(got, want) {
		t.Fatalf("tea api requests:\ngot  %q\nwant %q", got, want)
	}
}

const issuesJSON = `[
 {"number":2,"title":"Second","body":"b","state":"open","labels":[{"name":"bug","color":"ee0701"}],"created_at":"2026-01-02T00:00:00Z","user":{"login":"alice"},"html_url":"https://gitea.example.com/owner/repo/issues/2","pull_request":null},
 {"number":1,"title":"First","body":null,"state":"closed","labels":[],"created_at":"2026-01-01T00:00:00Z","user":null}
]`

func TestGitHubIssueCommandsRouteGiteaProjectsToTeaAPI(t *testing.T) {
	f := newFixture(t, origin).
		withTeaLogins("logins:\n  - name: other\n    url: https://other.example\n  - name: work\n    url: https://gitea.example.com\n").
		on("/issues?", 200, issuesJSON, "X-Total-Count", "42")

	got, err := github.ListIssues(f.rt, f.repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, got), `{"issues":[`+
		`{"number":2,"title":"Second","body":"b","state":"OPEN","labels":[{"name":"bug","color":"ee0701"}],"createdAt":"2026-01-02T00:00:00Z","author":{"login":"alice"}},`+
		`{"number":1,"title":"First","body":null,"state":"CLOSED","labels":[],"createdAt":"2026-01-01T00:00:00Z","author":{"login":"unknown"}}`+
		`],"totalCount":42}`)
	calls := f.calls()
	assertEqual(t, strings.Join(calls[0].Args, " "), "api -i --login work -X GET /repos/owner/repo/issues?limit=100&state=open&type=issues")
	assertEqual(t, calls[0].Dir != "", true)
}

func TestSearchesUseTheIssueSearchOverAllStates(t *testing.T) {
	f := newFixture(t, origin).
		on("type=issues", 200, issuesJSON).
		on("type=pulls", 200, `[{"number":9,"title":"WIP: fix","state":"closed","created_at":"c","user":{"login":"bob"},"pull_request":{"merged":true}}]`)

	issues, err := github.SearchIssues(f.rt, f.repo, "crash & burn")
	if err != nil || len(issues) != 2 {
		t.Fatalf("%v %v", issues, err)
	}
	prs, err := github.SearchPRs(f.rt, f.repo, "fix")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, prs[0].State, "MERGED")
	assertEqual(t, prs[0].IsDraft, true)
	assertRequests(t, f,
		"GET /repos/owner/repo/issues?limit=100&q=crash+%26+burn&state=all&type=issues",
		"GET /repos/owner/repo/issues?limit=100&q=fix&state=all&type=pulls")
}

func TestSubPathInstallsUseTheLastTwoPathSegments(t *testing.T) {
	f := newFixture(t, "https://example.com/git/team/app.git").
		withTeaLogins("logins:\n  - name: corp\n    url: https://example.com/git\n").
		on("/labels", 200, `[{"name":"b","color":""},{"name":"A","color":"#00ff00"}]`)

	labels, err := github.ListLabels(f.rt, f.repo)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, mustJSON(t, labels), `[{"name":"A","color":"00ff00"},{"name":"b","color":"8b949e"}]`)
	assertEqual(t, strings.Join(f.calls()[0].Args, " "), "api -i --login corp -X GET /repos/team/app/labels?limit=100")
}

const pullJSON = `{"number":3,"title":"Add hello","body":"desc","state":"open","draft":false,"merged":false,"mergeable":true,
 "head":{"ref":"feature","sha":"abc123","repo_id":1},"base":{"ref":"main","repo_id":1},"created_at":"c","user":{"login":"alice"},
 "labels":[],"html_url":"https://gitea.example.com/owner/repo/pulls/3","additions":4,"deletions":1,"requested_reviewers":[{"login":"carol"}]}`

func TestListPRsMergedKeepsOnlyMergedClosedPRs(t *testing.T) {
	f := newFixture(t, origin).
		on("/pulls?", 200, `[{"number":5,"title":"m","state":"closed","merged":true,"head":{"ref":"a"},"base":{"ref":"main"}},`+
			`{"number":4,"title":"c","state":"closed","merged":false,"head":{"ref":"b"},"base":{"ref":"main"}}]`)

	prs, err := github.ListPRs(f.rt, f.repo, core.Ptr("merged"))
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, len(prs), 1)
	assertEqual(t, prs[0].Number, uint32(5))
	assertEqual(t, prs[0].State, "MERGED")
	assertRequests(t, f, "GET /repos/owner/repo/pulls?limit=100&state=closed")
}

func TestPRDetailMapsReviewsAndDecision(t *testing.T) {
	f := newFixture(t, origin).
		on("/pulls/3/reviews", 200, `[
 {"id":1,"user":{"login":"bob"},"state":"REQUEST_CHANGES","body":"no","submitted_at":"s1"},
 {"id":2,"user":{"login":"bob"},"state":"APPROVED","body":"ok now","submitted_at":"s2"},
 {"id":3,"user":{"login":"dan"},"state":"REQUEST_REVIEW"},
 {"id":4,"user":{"login":"eve"},"state":"COMMENT","body":"nit","submitted_at":"s3"}]`).
		on("/issues/3/comments", 200, `[{"body":"hi","user":{"login":"x"},"created_at":"c1"},{"body":"  ","user":{"login":"y"}}]`).
		on("/pulls/3", 200, pullJSON)

	d, err := github.GetPR(f.rt, f.repo, 3, "")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, d.HeadRefName, "feature")
	assertEqual(t, d.URL, "https://gitea.example.com/owner/repo/pulls/3")
	assertEqual(t, d.Additions, uint32(4))
	assertEqual(t, d.ReviewDecision, "APPROVED") // bob's latest verdict
	assertEqual(t, mustJSON(t, d.Reviews), `[{"body":"no","state":"CHANGES_REQUESTED","author":{"login":"bob"},"submittedAt":"s1"},`+
		`{"body":"ok now","state":"APPROVED","author":{"login":"bob"},"submittedAt":"s2"},`+
		`{"body":"nit","state":"COMMENTED","author":{"login":"eve"},"submittedAt":"s3"}]`)
	assertEqual(t, mustJSON(t, d.Comments), `[{"body":"hi","author":{"login":"x"},"createdAt":"c1"}]`)
	assertEqual(t, *d.ReviewRequests[0].Login, "carol")
}

func TestReviewCommentsUseTheChangedSideLine(t *testing.T) {
	f := newFixture(t, origin).
		on("/reviews/7/comments", 200, `[
 {"body":"new side","user":{"login":"a"},"path":"x.go","position":12,"original_position":0,"diff_hunk":"@@","resolver":{"login":"b"}},
 {"body":"old side","user":{"login":"a"},"path":"y.go","position":0,"original_position":5}]`).
		on("/pulls/3/reviews", 200, `[{"id":6,"state":"APPROVED","comments_count":0},{"id":7,"state":"COMMENT","comments_count":2}]`)

	got, err := github.GetPRReviewComments(f.rt, f.repo, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, len(got), 2)
	assertEqual(t, *got[0].Line, uint32(12))
	assertEqual(t, got[0].IsResolved, true)
	assertEqual(t, *got[1].Line, uint32(5))
	assertEqual(t, got[1].IsResolved, false)
	assertRequests(t, f, "GET /repos/owner/repo/pulls/3/reviews", "GET /repos/owner/repo/pulls/3/reviews/7/comments")
}

func TestPRStatusMapsStateChecksAndMergeability(t *testing.T) {
	conflicting := strings.Replace(pullJSON, `"mergeable":true`, `"mergeable":false`, 1)
	f := newFixture(t, origin).
		on("/commits/abc123/status", 200, `{"state":"failure","total_count":2}`).
		on("/pulls/3/reviews", 200, `[{"user":{"login":"bob"},"state":"REQUEST_CHANGES"}]`).
		on("/pulls/3", 200, conflicting)

	s, err := github.GetPRStatus(f.rt, f.repo, 3, "u", "wt")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, s.State, github.PRStateOpen)
	assertEqual(t, *s.Mergeable, github.Conflicting)
	assertEqual(t, *s.CheckStatus, github.CheckFailure)
	assertEqual(t, *s.ReviewDecision, github.ReviewChangesRequested)
	assertEqual(t, s.DisplayStatus, github.DisplayReview)
	assertEqual(t, s.BaseBranch, "main")
}

func TestPRStatusOfAMergedWIPPR(t *testing.T) {
	merged := strings.NewReplacer(`"state":"open"`, `"state":"closed"`, `"merged":false`, `"merged":true`, `"title":"Add hello"`, `"title":"[WIP] Add hello"`).Replace(pullJSON)
	f := newFixture(t, origin).
		on("/commits/abc123/status", 200, `{"state":"","total_count":0}`).
		on("/pulls/3/reviews", 200, `[]`).
		on("/pulls/3", 200, merged)

	s, err := github.GetPRStatus(f.rt, f.repo, 3, "u", "wt")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, s.State, github.PRStateMerged)
	assertEqual(t, s.IsDraft, true)
	assertEqual(t, s.DisplayStatus, github.DisplayMerged)
	assertEqual(t, s.CheckStatus == nil, true)
	assertEqual(t, s.Mergeable == nil, true)
	assertEqual(t, *s.ReviewDecision, github.ReviewRequired) // carol was asked
}

func TestCreatePRSendsTheBodyAsJSONOnStdin(t *testing.T) {
	f := newFixture(t, origin).
		on("/pulls", 201, `{"number":11,"title":"T","html_url":"https://gitea.example.com/owner/repo/pulls/11"}`)
	body := strings.Repeat("long description ", 5000)

	got, err := github.ForgeFor(f.repo).CreatePR(t.Context(), f.rt, f.repo, "feature", "main", "T", body)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got, github.PRLink{Number: 11, URL: "https://gitea.example.com/owner/repo/pulls/11", Title: "T"})
	call := f.calls()[0]
	assertEqual(t, strings.Join(call.Args, " "), "api -i -X POST -d @- /repos/owner/repo/pulls")
	var sent map[string]string
	if err := json.Unmarshal([]byte(call.Stdin), &sent); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, sent["head"], "feature")
	assertEqual(t, sent["base"], "main")
	assertEqual(t, sent["body"], body)
}

func TestCreatePRForABranchWithAPRReports409(t *testing.T) {
	f := newFixture(t, origin).on("/pulls", 409, `{"message":"pull request already exists for these targets"}`)
	_, err := github.ForgeFor(f.repo).CreatePR(t.Context(), f.rt, f.repo, "feature", "main", "T", "B")
	if err == nil || !strings.Contains(err.Error(), "409") || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v", err)
	}
}

func TestMergePRUsesAnAllowedStyleAndPinsTheHead(t *testing.T) {
	f := newFixture(t, origin).
		on("/pulls/3/merge", 200, ``).
		on("/pulls/3", 200, pullJSON).
		on("/repos/owner/repo", 200, `{"default_merge_style":"merge","allow_merge_commits":false,"allow_squash_merge":true,"allow_rebase":true,"default_delete_branch_after_merge":true}`)

	if err := github.ForgeFor(f.repo).MergePR(t.Context(), f.rt, f.repo, 3); err != nil {
		t.Fatal(err)
	}
	assertRequests(t, f, "GET /repos/owner/repo/pulls/3", "GET /repos/owner/repo", "POST /repos/owner/repo/pulls/3/merge")
	var sent map[string]any
	if err := json.Unmarshal([]byte(f.calls()[2].Stdin), &sent); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, sent["Do"], any("squash"))
	assertEqual(t, sent["head_commit_id"], any("abc123"))
	assertEqual(t, sent["delete_branch_after_merge"], any(true))
}

func TestMergePRRefusesBlockedPRsBeforeMerging(t *testing.T) {
	for name, c := range map[string]struct{ from, to, want string }{
		"draft":    {`"draft":false`, `"draft":true`, "draft"},
		"conflict": {`"mergeable":true`, `"mergeable":false`, "conflicts"},
		"closed":   {`"state":"open"`, `"state":"closed"`, "not open"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, origin).on("/pulls/3", 200, strings.Replace(pullJSON, c.from, c.to, 1))
			err := github.ForgeFor(f.repo).MergePR(t.Context(), f.rt, f.repo, 3)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v", err)
			}
			assertRequests(t, f, "GET /repos/owner/repo/pulls/3")
		})
	}
}

func TestFindOpenPRForBranchPagesAndSkipsForks(t *testing.T) {
	f := newFixture(t, origin).
		on("page=1", 200, `[{"number":1,"head":{"ref":"other","repo_id":1},"base":{"repo_id":1},"html_url":"u1"},`+
			`{"number":2,"head":{"ref":"feature","repo_id":9},"base":{"repo_id":1},"html_url":"u2"}]`, "X-Total-Count", "3").
		on("page=2", 200, `[{"number":3,"title":"Mine","head":{"ref":"feature","repo_id":1},"base":{"repo_id":1},"html_url":"u3"}]`, "X-Total-Count", "3")

	got, err := github.ForgeFor(f.repo).FindOpenPRForBranch(t.Context(), f.rt, f.repo, "feature")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, *got, github.PRLink{Number: 3, URL: "u3", Title: "Mine"})

	none, err := github.ForgeFor(f.repo).FindOpenPRForBranch(t.Context(), f.rt, f.repo, "missing")
	if err != nil || none != nil {
		t.Fatalf("%v %v", none, err)
	}
}

func TestTeaFailuresBecomeActionableErrors(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(*fixture)
		want  error
		text  string
	}{
		"401":        {func(f *fixture) { f.on("/issues/1", 401, `{"message":"token is required"}`) }, errNotAuthenticated, ""},
		"no login":   {func(f *fixture) { f.fail("/issues/1", "Error: no available login\n") }, errNotAuthenticated, ""},
		"tea < 0.12": {func(f *fixture) { f.fail("/issues/1", "Incorrect Usage: flag provided but not defined: -i\n") }, errTeaTooOld, ""},
		"tea 0.12":   {func(f *fixture) { f.fail("/issues/1", "Incorrect Usage: flag provided but not defined: -d\n") }, errTeaTooOld, ""},
		"404":        {func(f *fixture) { f.on("/issues/1", 404, `{"message":"The target couldn't be found."}`) }, nil, "not found"},
		"500":        {func(f *fixture) { f.on("/issues/1", 500, `{"message":"boom"}`) }, nil, "Gitea API error 500: boom"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, origin)
			c.setup(f)
			_, err := github.ForgeFor(f.repo).GetIssue(t.Context(), f.rt, f.repo, 1)
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if c.text != "" && (err == nil || !strings.Contains(err.Error(), c.text)) {
				t.Fatalf("err = %v, want it to contain %q", err, c.text)
			}
		})
	}
}

func TestAMissingIssueIsAnEmptyLookup(t *testing.T) {
	f := newFixture(t, origin).on("/issues/1", 404, `{"message":"The target couldn't be found."}`)
	got, err := github.ListIssuesByNumber(f.rt, f.repo, 1)
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestCompareURLEscapesBranchSegments(t *testing.T) {
	assertEqual(t, compareURL("https://codeberg.org/o/r/", "main", "feat/a b"), "https://codeberg.org/o/r/compare/main...feat/a%20b")
}

// "&" in a branch must not reach `cmd /c start` unescaped on Windows.
func TestCompareURLEscapesAmpersand(t *testing.T) {
	assertEqual(t, compareURL("https://codeberg.org/o/r", "main", "feat&calc"), "https://codeberg.org/o/r/compare/main...feat%26calc")
}

// With tea logins for other hosts only, tea would use its default login and
// talk to the wrong server, so the call must fail as not authenticated.
func TestNoTeaLoginForTheHostIsNotAuthenticated(t *testing.T) {
	f := newFixture(t, origin).
		withTeaLogins("logins:\n  - name: other\n    url: https://other.example\n    default: true\n").
		on("/issues?", 200, issuesJSON)

	if _, err := github.ListIssues(f.rt, f.repo, nil); !errors.Is(err, errNotAuthenticated) && (err == nil || !strings.Contains(err.Error(), "not authenticated")) {
		t.Fatalf("want not-authenticated error, got %v", err)
	}
	if n := len(f.calls()); n != 0 {
		t.Fatalf("tea api ran %d times; want 0", n)
	}
}

func TestGetPRHeadUsesHeadRepoCloneURLs(t *testing.T) {
	same := `{"number":3,"head":{"ref":"feature","repo_id":1},"base":{"ref":"main","repo_id":1}}`
	fork := `{"number":4,"head":{"ref":"fix","repo_id":9,"repo":{"id":9,"name":"repo","full_name":"contrib/repo","owner":{"login":"contrib"},"clone_url":"https://gitea.example.com/contrib/repo.git","ssh_url":"git@gitea.example.com:contrib/repo.git"}},"base":{"ref":"main","repo_id":1}}`
	f := newFixture(t, origin).
		on("/pulls/3", 200, same).
		on("/pulls/4", 200, fork)

	head, err := github.ForgeFor(f.repo).GetPRHead(t.Context(), f.rt, f.repo, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, head, github.PRHead{Branch: "feature"})

	head, err = github.ForgeFor(f.repo).GetPRHead(t.Context(), f.rt, f.repo, 4)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, head, github.PRHead{
		Branch: "fix", IsFork: true, Owner: "contrib", Repo: "repo",
		HTTPSURL: "https://gitea.example.com/contrib/repo.git",
		SSHURL:   "git@gitea.example.com:contrib/repo.git",
	})
}

func TestGetPRHeadReportsADeletedFork(t *testing.T) {
	f := newFixture(t, origin).
		on("/pulls/4", 200, `{"number":4,"head":{"ref":"fix","repo_id":9,"repo":null},"base":{"ref":"main","repo_id":1}}`)

	_, err := github.ForgeFor(f.repo).GetPRHead(t.Context(), f.rt, f.repo, 4)
	if err == nil || !strings.Contains(err.Error(), "Fork repository for PR #4 is not available") {
		t.Fatalf("err = %v", err)
	}
}

func TestAddCommentPostsIssueAndPRCommentsAsJSON(t *testing.T) {
	f := newFixture(t, origin).
		on("/issues/4/comments", 201, `{}`).
		on("/issues/5/comments", 201, `{}`)
	body := "Looks good\nLine & two=\n" + strings.Repeat("x", 10000)
	if err := github.AddComment(f.rt, f.repo, "issue", 4, body, ""); err != nil {
		t.Fatal(err)
	}
	if err := github.AddComment(f.rt, f.repo, "pr", 5, body, ""); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	assertEqual(t, len(calls), 2)
	assertEqual(t, strings.Join(calls[0].Args, " "), "api -i -X POST -d @- /repos/owner/repo/issues/4/comments")
	assertEqual(t, strings.Join(calls[1].Args, " "), "api -i -X POST -d @- /repos/owner/repo/issues/5/comments")
	for _, call := range calls {
		var sent map[string]string
		if err := json.Unmarshal([]byte(call.Stdin), &sent); err != nil {
			t.Fatal(err)
		}
		assertEqual(t, sent["body"], body)
	}
}
