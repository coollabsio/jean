package gitlab

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/integrations/github"
)

func TestGitHubCommandsRouteGitLabProjectsToGlab(t *testing.T) {
	f := newFixture(t, origin).
		on("issues_statistics", `{"statistics":{"counts":{"all":1,"closed":0,"opened":1}}}`).
		on("/issues?", issuesJSON)

	got, err := github.ListIssues(f.rt, f.repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, len(got.Issues), 2)
	assertEqual(t, got.Issues[0].State, "OPEN")
	assertEqual(t, got.TotalCount, 1)
	assertEqual(t, len(f.apiPaths()), 2)
}

func TestGetPRStatusMapsMRStatus(t *testing.T) {
	f := newFixture(t, origin).
		on("/merge_requests/1", `{"state":"opened","draft":true,"detailed_merge_status":"ci_must_pass",`+
			`"head_pipeline":{"status":"running"},"sha":"aaa","target_branch":"main"}`).
		on("/merge_requests/2", `{"state":"locked","detailed_merge_status":"conflict",`+
			`"head_pipeline":{"status":"failed"},"target_branch":"develop"}`)

	got, err := github.GetPRStatus(f.rt, f.repo, 1, "https://gitlab.example.com/group/sub/repo/-/merge_requests/1", "wt")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got.State, github.PRStateOpen)
	assertEqual(t, got.IsDraft, true)
	assertEqual(t, got.DisplayStatus, github.DisplayDraft)
	assertEqual(t, *got.CheckStatus, github.CheckPending)
	assertEqual(t, *got.Mergeable, github.Unknown)
	assertEqual(t, got.BaseBranch, "main")
	assertEqual(t, got.ReviewDecision == nil, true)

	got, err = github.GetPRStatus(f.rt, f.repo, 2, "", "wt")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got.State, github.PRStateOpen) // locked is open
	assertEqual(t, *got.CheckStatus, github.CheckFailure)
	assertEqual(t, *got.Mergeable, github.Conflicting)
}

func TestGitLabStatusMapping(t *testing.T) {
	if c := pipelineCheckStatus("manual"); c == nil || *c != github.CheckPending {
		t.Errorf("manual: %v", c)
	}
	if pipelineCheckStatus("canceled") != nil {
		t.Error("canceled must be unknown")
	}
	if mergeableStatus("conflict") != github.Conflicting || mergeableStatus("can_be_merged") != github.Mergeable || mergeableStatus("checking") != github.Unknown {
		t.Error("merge status mapping")
	}
}

func TestGetMRHeadLooksUpForkCloneURLs(t *testing.T) {
	f := newFixture(t, origin).
		on("/merge_requests/7", `{"iid":7,"source_branch":"fix","source_project_id":10,"target_project_id":10}`).
		on("/merge_requests/8", `{"iid":8,"source_branch":"feat","source_project_id":55,"target_project_id":10}`).
		on("projects/55", `{"path_with_namespace":"contrib/sub/repo","http_url_to_repo":"https://gitlab.example.com/contrib/sub/repo.git","ssh_url_to_repo":"git@gitlab.example.com:contrib/sub/repo.git"}`)

	head, err := github.ForgeFor(f.repo).GetPRHead(t.Context(), f.rt, f.repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, head, github.PRHead{Branch: "fix"})

	head, err = github.ForgeFor(f.repo).GetPRHead(t.Context(), f.rt, f.repo, 8)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, head, github.PRHead{
		Branch: "feat", IsFork: true, Owner: "contrib/sub", Repo: "repo",
		HTTPSURL: "https://gitlab.example.com/contrib/sub/repo.git",
		SSHURL:   "git@gitlab.example.com:contrib/sub/repo.git",
	})
	assertPaths(t, f,
		"GET projects/"+enc+"/merge_requests/7",
		"GET projects/"+enc+"/merge_requests/8",
		"GET projects/55",
	)
}

func TestGetMRHeadReportsAMissingForkProject(t *testing.T) {
	f := newFixture(t, origin).
		on("/merge_requests/8", `{"iid":8,"source_branch":"feat","source_project_id":55,"target_project_id":10}`).
		fail("projects/55", "HTTP 404 Not Found")

	_, err := github.ForgeFor(f.repo).GetPRHead(t.Context(), f.rt, f.repo, 8)
	if err == nil || !strings.Contains(err.Error(), "Fork repository for MR !8 is not available") {
		t.Fatalf("err = %v", err)
	}
}

func TestAddCommentSendsIssueAndMRNAJsonBodyOnStdin(t *testing.T) {
	f := newFixture(t, origin).on("--method POST", `{}`)
	body := "Looks good\nLine & two=\n" + strings.Repeat("x", 10000)
	if err := github.AddComment(f.rt, f.repo, "issue", 7, body, ""); err != nil {
		t.Fatal(err)
	}
	if err := github.AddComment(f.rt, f.repo, "pr", 8, body, ""); err != nil {
		t.Fatal(err)
	}
	calls := f.calls()
	wantPaths := []string{
		"POST projects/" + enc + "/issues/7/notes",
		"POST projects/" + enc + "/merge_requests/8/notes",
	}
	for i, call := range calls {
		assertEqual(t, strings.Join(call.Args, " "), "api --method POST "+strings.TrimPrefix(wantPaths[i], "POST ")+" --header Content-Type: application/json --input -")
		var sent map[string]string
		if err := json.Unmarshal([]byte(call.Stdin), &sent); err != nil {
			t.Fatal(err)
		}
		assertEqual(t, sent["body"], body)
	}
}
