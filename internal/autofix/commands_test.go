package autofix

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// The four commands through core.Dispatch, as a WebSocket client calls them.

// newCommandRuntime is newTestRuntime with fresh process-wide Mr. Robot state.
func newCommandRuntime(t *testing.T) *core.Runtime {
	robot = newState()
	return newTestRuntime(t)
}

func invoke(t *testing.T, rt *core.Runtime, command, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, command, json.RawMessage(args))
	return string(out), err
}

func recordInvalidations(rt *core.Runtime) func() []string {
	var mu sync.Mutex
	var got []string
	rt.Subscribe(func(event string, payload json.RawMessage) {
		if event == "cache:invalidate" {
			mu.Lock()
			got = append(got, string(payload))
			mu.Unlock()
		}
	})
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, got...) }
}

func TestCommandsRequireProjectID(t *testing.T) {
	rt := newCommandRuntime(t)
	for _, command := range []string{"get_auto_fix_status", "request_auto_fix_scan", "preview_auto_fix_issues", "clear_auto_fix_failures"} {
		for _, args := range []string{`{}`, `{"projectId":null}`, `{"project_id":5}`, ``} {
			if _, err := invoke(t, rt, command, args); err == nil || err.Error() != "Missing field: project_id" {
				t.Errorf("%s %s: %v", command, args, err)
			}
		}
	}
}

func TestCommandErrors(t *testing.T) {
	rt := newCommandRuntime(t)
	off := testSettings(false)
	on := testSettings(true)
	hour := uint8(time.Now().Hour())
	closedHours := testSettings(true)
	closedHours.ActiveHoursEnabled = true
	closedHours.ActiveHoursStart = (hour + 1) % 24
	closedHours.ActiveHoursEnd = (hour + 2) % 24
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{
		testProject("bare", nil, false), testProject("off", &off, false),
		testProject("closed", &closedHours, false), testProject("on", &on, false),
	}})
	cases := []struct{ command, project, want string }{
		{"get_auto_fix_status", "missing", "Project not found"},
		{"preview_auto_fix_issues", "missing", "Project not found"},
		{"preview_auto_fix_issues", "bare", "Configure Mr. Robot first"},
		{"request_auto_fix_scan", "missing", "Configure Mr. Robot first"},
		{"request_auto_fix_scan", "bare", "Configure Mr. Robot first"},
		{"request_auto_fix_scan", "off", "Mr. Robot is off"},
		{"request_auto_fix_scan", "closed", "Outside active hours on the Jean server"},
	}
	for _, c := range cases {
		if _, err := invoke(t, rt, c.command, `{"project_id":"`+c.project+`"}`); err == nil || err.Error() != c.want {
			t.Errorf("%s %s: %v, want %q", c.command, c.project, err, c.want)
		}
	}

	out, err := invoke(t, rt, "get_auto_fix_status", `{"projectId":"closed"}`)
	if err != nil {
		t.Fatal(err)
	}
	var st status
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.ActiveNow {
		t.Fatalf("closed hours reported active: %s (%v)", out, err)
	}
	out, _ = invoke(t, rt, "get_auto_fix_status", `{"projectId":"bare"}`)
	if json.Unmarshal([]byte(out), &st) != nil || st.ActiveNow {
		t.Fatalf("project without settings reported active: %s", out)
	}
}

func TestRequestScanAndClearFailures(t *testing.T) {
	rt := newCommandRuntime(t)
	on := testSettings(true)
	project := testProject("cmd-on", &on, false)
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}})
	invalidations := recordInvalidations(rt)

	robot.mu.Lock()
	robot.project("cmd-on").nextScanAt = core.NowSecs() + 600
	robot.mu.Unlock()
	if out, err := invoke(t, rt, "request_auto_fix_scan", `{"projectId":"cmd-on"}`); err != nil || out != "null" {
		t.Fatalf("%s %v", out, err)
	}
	if !robot.beginScanIfDue("cmd-on", &on) {
		t.Fatal("requested scan not due")
	}
	if _, err := invoke(t, rt, "request_auto_fix_scan", `{"projectId":"cmd-on"}`); err == nil || err.Error() != "A scan is already running" {
		t.Fatalf("got %v", err)
	}
	robot.endScan("cmd-on")

	robot.recordIssueFailure("cmd-on", 4, "boom")
	if out, err := invoke(t, rt, "clear_auto_fix_failures", `{"projectId":"cmd-on"}`); err != nil || out != "null" {
		t.Fatalf("%s %v", out, err)
	}
	out, err := invoke(t, rt, "get_auto_fix_status", `{"projectId":"cmd-on"}`)
	if err != nil {
		t.Fatal(err)
	}
	var st status
	if err := json.Unmarshal([]byte(out), &st); err != nil || len(st.FailedIssues) != 0 || !st.ActiveNow ||
		st.Activity[0].Message != "Failed issues cleared for retry" || st.LastScanAt == nil || st.NextScanAt == nil {
		t.Fatalf("status %s (%v)", out, err)
	}
	if got := invalidations(); len(got) != 2 || got[0] != `{"keys":["projects"]}` || got[1] != got[0] {
		t.Fatalf("invalidations %v", got)
	}
}

func TestPreviewListsOpenIssuesWithReasons(t *testing.T) {
	rt := newCommandRuntime(t)
	writeFakeGh(t, rt, `[{"number":1,"labels":[{"name":"bug","color":"r"}]},{"number":2,"labels":[{"name":"hold","color":"r"}]}]`)
	on := testSettings(true)
	on.ExcludedLabels = []string{"HOLD"}
	project := testProject("preview", &on, false)
	project.Path = t.TempDir()
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}})
	out, err := invoke(t, rt, "preview_auto_fix_issues", `{"projectId":"preview"}`)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"issueNumber":1,"title":"","labels":["bug"],"reason":"Next scan candidate","selected":true,"canStart":true},{"issueNumber":2,"title":"","labels":["hold"],"reason":"Excluded label","selected":false,"canStart":false}]`
	if out != want {
		t.Fatalf("got  %s\nwant %s", out, want)
	}

	robot.deferForRateLimit("preview", core.NowSecs()+600)
	if _, err := invoke(t, rt, "preview_auto_fix_issues", `{"projectId":"preview"}`); err == nil || err.Error() != "Waiting for the GitHub rate limit to reset" {
		t.Fatalf("got %v", err)
	}
}

// The start hook subscribes to chat events and runs the loop until stop.
func TestStartRecordsSessionActivityUntilStop(t *testing.T) {
	rt := newCommandRuntime(t)
	off := testSettings(false)
	project := testProject("life", &off, false)
	w := testWorktree("wt-life", u32(9), projects.OriginAutoFix, nil)
	w.ProjectID = "life"
	w.Path = t.TempDir()
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}, Worktrees: []projects.Worktree{w}})
	addSession(t, rt, "wt-life", "sess-life", model.BackendClaude, nil)

	start(rt)
	_ = rt.Emit("chat:cancelled", map[string]any{"session_id": "sess-life", "worktree_id": "wt-life"})
	waitFor(t, "cancel activity", func() bool { return hasActivity(robot, "life", "Turn cancelled") })
	stop(rt)
	stop(rt) // idempotent
	_ = rt.Emit("chat:done", map[string]any{"session_id": "sess-life"})
	time.Sleep(50 * time.Millisecond)
	if hasActivity(robot, "life", "Turn completed") {
		t.Fatal("events handled after stop")
	}
}

func TestSkipIssueIsSavedAndStopsItsPlan(t *testing.T) {
	rt := newCommandRuntime(t)
	installFakes(t, nil)
	on := testSettings(true)
	project := testProject("p", &on, false)
	w := testWorktree("wt-s", u32(9), projects.OriginAutoFix, nil)
	w.ProjectID = "p"
	w.Path = t.TempDir()
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{project}, Worktrees: []projects.Worktree{w}})
	robot.queueYolo(pendingYolo{projectID: "p", worktreeID: "wt-s", sessionID: "sess-s"})
	skipped := func() []uint32 {
		data, err := projects.LoadProjectsData(rt)
		if err != nil {
			t.Fatal(err)
		}
		return data.FindProject("p").AutoFixSkippedIssues
	}
	for range 2 { // idempotent
		if _, err := invoke(t, rt, "set_auto_fix_issue_skipped", `{"projectId":"p","issueNumber":9,"skipped":true}`); err != nil {
			t.Fatal(err)
		}
	}
	if got := skipped(); len(got) != 1 || got[0] != 9 {
		t.Fatalf("skipped %v", got)
	}
	if _, ok := robot.pendingYolo("sess-s"); ok {
		t.Fatal("skipped issue's plan can still be approved")
	}
	if _, err := invoke(t, rt, "set_auto_fix_issue_skipped", `{"projectId":"p","issueNumber":9,"skipped":false}`); err != nil {
		t.Fatal(err)
	}
	if got := skipped(); len(got) != 0 {
		t.Fatalf("still skipped %v", got)
	}
	if _, err := invoke(t, rt, "set_auto_fix_issue_skipped", `{"projectId":"nope","issueNumber":9,"skipped":true}`); err == nil {
		t.Fatal("unknown project accepted")
	}
}
