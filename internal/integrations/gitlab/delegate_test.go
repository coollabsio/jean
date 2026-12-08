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

func TestDelegateFetchMRStatusMapsRawStatus(t *testing.T) {
	f := newFixture(t, origin).
		on("/merge_requests/1", `{"state":"opened","draft":true,"detailed_merge_status":"ci_must_pass",`+
			`"head_pipeline":{"status":"running"},"sha":"aaa","target_branch":"main"}`)

	got, err := github.GitLab(delegate{}).FetchMRStatus(f.rt, f.repo, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, got.State, "opened")
	assertEqual(t, got.IsDraft, true)
	assertEqual(t, *got.PipelineStatus, "running")
	assertEqual(t, *got.MergeStatus, "ci_must_pass")
	assertEqual(t, got.TargetBranch, "main")
}
