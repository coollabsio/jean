package autofix

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

type handlers = map[string]func(*core.Runtime, map[string]any) (any, error)

// pipelineFixture is a project with draft pull requests on and one worktree
// (wt, session sess) for issue 3 at the stage.
func pipelineFixture(t *testing.T, stage projects.AutoFixStage) *core.Runtime {
	t.Helper()
	rt := newTestRuntime(t)
	writeFakeGh(t, rt, `[{"number":3,"labels":[]}]`)
	settings := testSettings(true)
	settings.AutoYoloEnabled, settings.AutoPREnabled = true, true
	project := testProject("p", &settings, false)
	project.Path = t.TempDir()
	w := testWorktree("wt", u32(3), projects.OriginAutoFix, nil)
	w.ProjectID, w.Path = "p", t.TempDir()
	w.AutoFixRun = &projects.AutoFixRun{Stage: stage, SessionID: "sess"}
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}, Worktrees: []projects.Worktree{w}})
	addSession(t, rt, "wt", "sess", model.BackendClaude, nil)
	return rt
}

func currentRun(t *testing.T, rt *core.Runtime) projects.AutoFixRun {
	t.Helper()
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		t.Fatal(err)
	}
	return *data.FindWorktree("wt").AutoFixRun
}

// tick runs one scheduler step to its end.
func tick(t *testing.T, s *state, rt *core.Runtime) projects.AutoFixRun {
	t.Helper()
	s.advancePipelines(t.Context(), rt)
	waitFor(t, "the step to end", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.pipelines) == 0
	})
	return currentRun(t, rt)
}

func review(findings ...map[string]any) func(*core.Runtime, map[string]any) (any, error) {
	return func(*core.Runtime, map[string]any) (any, error) {
		return map[string]any{"findings": append([]map[string]any{}, findings...)}, nil
	}
}

func openPR(*core.Runtime, map[string]any) (any, error) {
	return map[string]any{"pr_number": 12, "pr_url": "https://github.com/acme/app/pull/12"}, nil
}

func TestPipelineFixesBlockingFindingsOnceThenOpensADraftPR(t *testing.T) {
	rt := pipelineFixture(t, projects.StageBuilding)
	installFakes(t, handlers{
		"run_review_with_ai":        review(map[string]any{"severity": "critical", "title": "Crash", "file": "a.go"}),
		"create_pr_with_ai_content": openPR,
	})
	sent := make(chan backend.SendRequest, 2)
	backend.SetSender(func(_ context.Context, rt *core.Runtime, req backend.SendRequest) (model.ChatMessage, error) {
		completeRun(t, rt, "wt", "sess", "fixed")
		sent <- req
		return model.ChatMessage{}, nil
	})
	t.Cleanup(func() { backend.SetSender(nil) })
	completeRun(t, rt, "wt", "sess", "built")

	// A new state per tick: each step starts from the saved stage, as after a
	// restart.
	if run := tick(t, newState(), rt); run.Stage != projects.StageReviewing {
		t.Fatalf("after the build: %+v", run)
	}
	s := newState()
	if run := tick(t, s, rt); run.Stage != projects.StageFixing || run.Runs != 1 {
		t.Fatalf("after the review: %+v", run)
	}
	req := <-sent
	if req.SessionID != "sess" || *req.ExecutionMode != "yolo" || !strings.Contains(req.Message, "1. Crash (a.go)") {
		t.Fatalf("fix prompt %+v", req)
	}
	waitFor(t, "the fix turn to end", func() bool { return !s.ownsSession("sess") })
	if run := tick(t, newState(), rt); run.Stage != projects.StageOpeningPR {
		t.Fatalf("after the fix: %+v", run)
	}
	s = newState()
	if run := tick(t, s, rt); run.Stage != projects.StageDone {
		t.Fatalf("after the pull request: %+v", run)
	}
	tick(t, s, rt)
	if reviews := callsOf("run_review_with_ai"); len(reviews) != 1 {
		t.Fatalf("%d reviews", len(reviews))
	}
	if prs := callsOf("create_pr_with_ai_content"); len(prs) != 1 || prs[0]["draft"] != true || prs[0]["sessionId"] != "sess" {
		t.Fatalf("pull requests %v", prs)
	}
	if !hasActivity(s, "p", "Draft pull request #12 opened") {
		t.Fatal("no activity")
	}
}

func TestPipelineSkipsTheFixRoundWithoutBlockingFindings(t *testing.T) {
	rt := pipelineFixture(t, projects.StageReviewing)
	installFakes(t, handlers{"run_review_with_ai": review(map[string]any{"severity": "suggestion", "title": "Rename"})})
	if run := tick(t, newState(), rt); run.Stage != projects.StageOpeningPR {
		t.Fatalf("got %+v", run)
	}
}

func TestPipelineStopsWithAReason(t *testing.T) {
	fail := func(text string) func(*core.Runtime, map[string]any) (any, error) {
		return func(*core.Runtime, map[string]any) (any, error) { return nil, errors.New(text) }
	}
	for name, c := range map[string]struct {
		stage   projects.AutoFixStage
		prepare func(t *testing.T, rt *core.Runtime)
		fakes   handlers
		want    string
	}{
		"turn never started": {projects.StageBuilding, nil, nil, "the turn did not start"},
		"empty build":        {projects.StageReviewing, nil, handlers{"run_review_with_ai": fail("No changes to review")}, errNoChanges.Error()},
		"push failed":        {projects.StageOpeningPR, nil, handlers{"create_pr_with_ai_content": fail("push rejected")}, "push rejected"},
		"issue closed": {projects.StageOpeningPR, func(t *testing.T, rt *core.Runtime) {
			writeFakeGh(t, rt, `[]`)
		}, nil, "the issue is closed"},
		"issue no longer trusted": {projects.StageReviewing, func(t *testing.T, rt *core.Runtime) {
			writeFakeGh(t, rt, `[{"number":3,"labels":[],"authorAssociation":"NONE"}]`)
		}, nil, "the text or labels of the issue changed"},
		"another pull request": {projects.StageOpeningPR, func(t *testing.T, rt *core.Runtime) {
			writeFakeGh(t, rt, `[{"number":3,"labels":[],"hasPR":true}]`)
		}, nil, "the issue already has an open pull request"},
	} {
		t.Run(name, func(t *testing.T) {
			rt := pipelineFixture(t, c.stage)
			installFakes(t, c.fakes)
			if c.prepare != nil {
				c.prepare(t, rt)
			}
			if run := tick(t, newState(), rt); run.Stage != projects.StageStopped || run.Message != c.want {
				t.Fatalf("got %+v", run)
			}
			if c.fakes["create_pr_with_ai_content"] == nil && len(callsOf("create_pr_with_ai_content")) != 0 {
				t.Fatal("opened a pull request")
			}
		})
	}
}

// A usage limit during the review keeps the stage, so the review runs again
// after the pause.
func TestPipelineKeepsItsStageDuringAUsageLimit(t *testing.T) {
	rt := pipelineFixture(t, projects.StageReviewing)
	limited := true
	installFakes(t, handlers{"run_review_with_ai": func(*core.Runtime, map[string]any) (any, error) {
		if limited {
			return nil, errors.New("Claude AI usage limit reached")
		}
		return map[string]any{"findings": []any{}}, nil
	}})
	s := newState()
	if run := tick(t, s, rt); run.Stage != projects.StageReviewing || !s.isQuotaPaused("p") {
		t.Fatalf("got %+v", run)
	}
	tick(t, s, rt)
	if got := len(callsOf("run_review_with_ai")); got != 1 {
		t.Fatalf("%d reviews while paused", got)
	}
	limited = false
	s.clearFailures("p")
	if run := tick(t, s, rt); run.Stage != projects.StageOpeningPR {
		t.Fatalf("after the pause: %+v", run)
	}
}

func TestPipelineWaitsWhileItsSettingIsOffAndUsesASlotWhileOn(t *testing.T) {
	rt := pipelineFixture(t, projects.StageReviewing)
	completeRun(t, rt, "wt", "sess", "built")
	installFakes(t, handlers{"run_review_with_ai": review()})
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		t.Fatal(err)
	}
	s, settings := newState(), data.Projects[0].AutoFixSettings
	live := []*projects.Worktree{&data.Worktrees[0]}
	if got := s.projectCapacity(rt, settings, live, issueState{}); got.slots != 0 {
		t.Fatalf("free slot during the review: %+v", got)
	}
	settings.AutoPREnabled = false
	saveProjects(t, rt, data)
	if run := tick(t, s, rt); run.Stage != projects.StageReviewing || len(callsOf("run_review_with_ai")) != 0 {
		t.Fatalf("ran while off: %+v", run)
	}
	if got := s.projectCapacity(rt, settings, live, issueState{}); got.slots != 1 {
		t.Fatalf("no free slot while off: %+v", got)
	}
}

// Only a ready plan starts. A plan that waits for the user frees its slot, and
// starts after the user's answer made it ready.
func TestOnlyAReadyPlanIsApproved(t *testing.T) {
	rt := pipelineFixture(t, projects.StageDone)
	installFakes(t, nil)
	wait := func() {
		if err := store.WithSessionsMut(rt, "wt", func(ws *model.WorktreeSessions) error {
			session := ws.FindSession("sess")
			session.WaitingForInput, session.WaitingForInputType, session.PendingPlanMessageID = true, str("plan"), str("m")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	sent := make(chan backend.SendRequest, 1)
	backend.SetSender(func(_ context.Context, _ *core.Runtime, req backend.SendRequest) (model.ChatMessage, error) {
		sent <- req
		return model.ChatMessage{}, nil
	})
	t.Cleanup(func() { backend.SetSender(nil) })

	completeRun(t, rt, "wt", "sess", "What is missing: steps.\nMR_ROBOT_VERDICT: needs-info")
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		t.Fatal(err)
	}
	project, live := &data.Projects[0], []*projects.Worktree{&data.Worktrees[0]}
	s := newState()
	s.queueYolo(newPendingYolo(project, project.AutoFixSettings, live[0], "sess"))
	s.tryStartYolo(t.Context(), rt, "sess") // an answer without a plan to approve
	if len(s.pendingSessionIDs()) != 0 || !hasActivity(s, "p", "Waits for you: the issue needs more information") {
		t.Fatalf("activity %+v", s.status("p").Activity)
	}
	if held := s.heldPlans(rt, data, "p"); len(held) != 1 || held[0].IssueNumber != *live[0].IssueNumber || held[0].Verdict != verdictNeedInfo {
		t.Fatalf("held plans: %+v", held)
	}
	if held := s.heldPlans(rt, data, "other"); len(held) != 0 {
		t.Fatalf("held plans of another project: %+v", held)
	}
	wait()
	s.recoverWorktrees(t.Context(), rt, project, project.AutoFixSettings, live, nil, nil)
	if len(s.pendingSessionIDs()) != 0 {
		t.Fatal("queued a plan that is not ready")
	}
	if got := s.projectCapacity(rt, project.AutoFixSettings, live, issueState{}); got.slots != 1 {
		t.Fatalf("held plan uses a slot: %+v", got)
	}

	completeRun(t, rt, "wt", "sess", "New plan.\nMR_ROBOT_VERDICT: ready")
	if held := s.heldPlans(rt, data, "p"); len(held) != 0 {
		t.Fatalf("still held after the answer: %+v", held)
	}
	wait()
	s.recoverWorktrees(t.Context(), rt, project, project.AutoFixSettings, live, nil, nil)
	s.tryStartYolo(t.Context(), rt, "sess")
	<-sent
	waitFor(t, "the start to end", func() bool { return !s.ownsSession("sess") })
	if run := currentRun(t, rt); run.Stage != projects.StageBuilding || run.SessionID != "sess" || run.Runs != 2 {
		t.Fatalf("pipeline not started: %+v", run)
	}
}

// The issue can change between the scan and the start.
func TestStartChecksTheIssueAgain(t *testing.T) {
	rt := pipelineFixture(t, projects.StageDone)
	installFakes(t, nil)
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		t.Fatal(err)
	}
	s := newState()
	for _, list := range []string{`[]`, `[{"number":4,"labels":[],"authorAssociation":"NONE"}]`, `[{"number":4,"labels":[],"hasPR":true}]`} {
		writeFakeGh(t, rt, list)
		s.startIssue(t.Context(), rt, data.Projects[0], *data.Projects[0].AutoFixSettings, startingKey{"p", 4})
	}
	if len(callsOf("create_worktree")) != 0 || len(s.status("p").FailedIssues) != 0 {
		t.Fatalf("status %+v", s.status("p"))
	}
	if !hasActivity(s, "p", "Not started: "+errNotEligible.Error()) {
		t.Fatal("no activity")
	}
}
