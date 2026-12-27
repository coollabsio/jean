package autofix

import (
	"errors"
	"fmt"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

func startedCount(t *testing.T, rt *core.Runtime) uint32 {
	t.Helper()
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		t.Fatal(err)
	}
	return startedToday(data.FindProject("p"))
}

func waitForStart(t *testing.T, s *state) {
	t.Helper()
	waitFor(t, "the start to end", func() bool { return len(s.startingIssues("p")) == 0 })
}

// A start by the user ignores the capacity and the daily limit, but not the
// rules that keep unknown text away from the agent.
func TestStartIssueNow(t *testing.T) {
	rt := newCommandRuntime(t)
	writeFakeGh(t, rt, `[{"number":4,"labels":[]},{"number":5,"labels":[{"name":"hold"}]},{"number":6,"labels":[],"authorAssociation":"NONE"},{"number":7,"labels":[],"hasPR":true},{"number":8,"labels":[]},{"number":9,"labels":[]}]`)
	settings := testSettings(true)
	settings.ExcludedLabels = []string{"hold"}
	settings.MaxIssuesPerDay = 1
	settings.PlanningEffort = str("high")
	project := testProject("p", &settings, false)
	project.Path = t.TempDir()
	project.AutoFixSkippedIssues = []uint32{9}
	project.AutoFixDaily = &projects.AutoFixDaily{Day: today(), Started: 1}
	w := testWorktree("wt-8", u32(8), projects.OriginAutoFix, nil)
	w.ProjectID, w.Path = "p", t.TempDir()
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}, Worktrees: []projects.Worktree{w}})
	path := t.TempDir()
	installFakes(t, handlers{
		"create_worktree": func(rt *core.Runtime, _ map[string]any) (any, error) {
			created := projects.Worktree{ID: "wt-4", ProjectID: "p", Path: path, IssueNumber: u32(4)}
			_ = rt.Emit("worktree:created", projects.WorktreeCreatedEvent{Worktree: created})
			return created, nil
		},
	})
	start := func(issue int) error {
		_, err := invoke(t, rt, "start_auto_fix_issue", fmt.Sprintf(`{"projectId":"p","issueNumber":%d}`, issue))
		return err
	}
	for issue, want := range map[int]string{
		3: "The issue is not open",
		5: "The label or author rules do not allow this issue",
		6: "The label or author rules do not allow this issue",
		7: "The issue already has an open pull request",
		8: "The issue already has a worktree",
		9: "The issue is skipped. Allow it first",
	} {
		if err := start(issue); err == nil || err.Error() != want {
			t.Errorf("#%d: got %v, want %q", issue, err, want)
		}
	}
	if len(callsOf("create_worktree")) != 0 || startedCount(t, rt) != 1 {
		t.Fatalf("a refused issue started, count %d", startedCount(t, rt))
	}
	robot.recordIssueFailure("p", 4, "boom")
	if err := start(4); err != nil {
		t.Fatal(err)
	}
	waitForStart(t, robot)
	if got := callsOf("start_background_investigation"); len(got) != 1 || got[0]["effortLevel"] != "high" {
		t.Fatalf("investigations %v", got)
	}
	if startedCount(t, rt) != 2 || len(robot.status("p").FailedIssues) != 0 {
		t.Fatalf("count %d, status %+v", startedCount(t, rt), robot.status("p"))
	}
	robot.setQuotaPause("p", "claude", core.NowSecs()+60)
	if err := start(4); err == nil || err.Error() != "Waiting for the claude usage limit to reset" {
		t.Fatalf("got %v", err)
	}
}

// Two starts at the same time cannot exceed the daily limit or start an issue
// twice, and a failed start gives its place back.
func TestStartsReserveTheirPlaceInTheDailyLimit(t *testing.T) {
	rt := newTestRuntime(t)
	writeFakeGh(t, rt, `[{"number":1,"labels":[]},{"number":2,"labels":[]}]`)
	settings := testSettings(true)
	settings.MaxIssuesPerDay = 1
	project := testProject("p", &settings, false)
	project.Path = t.TempDir()
	project.AutoFixDaily = &projects.AutoFixDaily{Day: "2020-01-01", Started: 9}
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}})
	fail := make(chan struct{})
	installFakes(t, handlers{"create_worktree": func(*core.Runtime, map[string]any) (any, error) {
		<-fail
		return nil, errors.New("disk full")
	}})
	s := newState()
	begin := func(number uint32) error { return s.beginStart(t.Context(), rt, project, settings, number, false) }
	if err := begin(1); err != nil {
		t.Fatalf("the count of an earlier day blocks: %v", err)
	}
	if err := begin(1); err == nil {
		t.Fatal("started twice")
	}
	if err := begin(2); !errors.Is(err, errDailyLimit) {
		t.Fatalf("got %v", err)
	}
	if got := s.startingIssues("p"); len(got) != 1 {
		t.Fatalf("starting %v", got)
	}
	close(fail)
	waitForStart(t, s)
	if got := startedCount(t, rt); got != 0 {
		t.Fatalf("count %d after a failed start", got)
	}
}

func TestBuildUsesItsEffortAndAContinuedTurnKeepsIt(t *testing.T) {
	settings := testSettings(true)
	project := testProject("p", &settings, false)
	w := testWorktree("wt", u32(1), projects.OriginAutoFix, nil)
	if got := yoloRequest(newPendingYolo(&project, &settings, &w, "sess")); *got.EffortLevel != model.EffortMedium {
		t.Fatalf("default effort %v", *got.EffortLevel)
	}
	settings.YoloEffort = str("max")
	if got := yoloRequest(newPendingYolo(&project, &settings, &w, "sess")); *got.EffortLevel != model.EffortMax {
		t.Fatalf("effort %v", *got.EffortLevel)
	}
	got := replayRequest(&model.SessionMetadata{ID: "sess"}, &w, &model.RunEntry{EffortLevel: str("max"), ThinkingLevel: str("off")})
	if *got.EffortLevel != model.EffortMax || *got.ThinkingLevel != model.ThinkingOff {
		t.Fatalf("continued turn %+v", got)
	}
}
