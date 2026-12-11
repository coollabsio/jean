package gitlab

import (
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
