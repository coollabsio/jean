package autofix

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

func pending(projectID, sessionID string) pendingYolo {
	return pendingYolo{projectID: projectID, projectName: projectID, worktreeID: "wt-" + sessionID, worktreePath: "/tmp/wt", sessionID: sessionID, backend: "claude"}
}

func TestYoloClaimPreventsDuplicateStarts(t *testing.T) {
	s := newState()
	s.queueYolo(pending("p", "session-1"))
	if !s.claimYolo("session-1") {
		t.Fatal("first claim failed")
	}
	if s.claimYolo("session-1") {
		t.Fatal("second claim succeeded")
	}
	s.releaseYolo("session-1")
	s.requeueYolo(pending("p", "session-1"))
	if !s.claimYolo("session-1") {
		t.Fatal("claim after release failed")
	}
}

func TestClearsPendingYoloEntriesForStoppedProject(t *testing.T) {
	s := newState()
	s.queueYolo(pending("project-1", "session-1"))
	s.queueYolo(pending("project-2", "session-2"))
	s.clearPendingForProject("project-1")
	if _, ok := s.pendingYolo("session-1"); ok {
		t.Fatal("stopped project's entry kept")
	}
	if _, ok := s.pendingYolo("session-2"); !ok {
		t.Fatal("other project's entry dropped")
	}
}

func TestQueueYoloSkipsDuplicatesAndInFlightSessions(t *testing.T) {
	s := newState()
	if !s.queueYolo(pending("p", "queue-a")) || s.queueYolo(pending("p", "queue-a")) {
		t.Fatal("duplicate queued")
	}
	s.queueYolo(pending("p", "queue-b"))
	s.claimYolo("queue-b")
	if s.queueYolo(pending("p", "queue-b")) {
		t.Fatal("in-flight session queued again")
	}
	if got := s.status("p").PendingYoloSessions; got != 1 {
		t.Fatalf("pending = %d", got)
	}
}

func TestIssueGivesUpAfterMaxAttemptsAndClearResets(t *testing.T) {
	s := newState()
	for attempt := uint32(1); attempt < maxAttempts; attempt++ {
		s.recordIssueFailure("p", 42, "git failed")
		if s.gaveUpIssues("p")[42] {
			t.Fatalf("attempt %d gave up", attempt)
		}
	}
	s.recordIssueFailure("p", 42, "git failed again")
	if !s.gaveUpIssues("p")[42] {
		t.Fatal("did not give up")
	}
	st := s.status("p")
	if len(st.FailedIssues) != 1 || st.FailedIssues[0].Attempts != maxAttempts ||
		st.FailedIssues[0].Error != "git failed again" || !st.FailedIssues[0].GaveUp {
		t.Fatalf("status %+v", st.FailedIssues)
	}
	s.clearFailures("p")
	if len(s.gaveUpIssues("p")) != 0 || len(s.status("p").FailedIssues) != 0 {
		t.Fatal("clear kept failures")
	}
	if got := s.status("p").Activity[0].Message; got != "Failed issues cleared for retry" {
		t.Fatalf("activity %q", got)
	}
}

func TestSuccessfulStartClearsIssueFailure(t *testing.T) {
	s := newState()
	s.recordIssueFailure("p", 7, "timeout")
	s.clearIssueFailure("p", 7)
	if len(s.status("p").FailedIssues) != 0 {
		t.Fatal("failure kept")
	}
}

func TestScanRequestRespectsBackoffAndScanGuard(t *testing.T) {
	s := newState()
	settings := testSettings(true)
	s.mu.Lock()
	s.project("p").nextScanAt = core.NowSecs() + 600
	s.mu.Unlock()
	if s.beginScanIfDue("p", &settings) {
		t.Fatal("due before next scan")
	}
	if err := s.requestScan("p"); err != nil {
		t.Fatal(err)
	}
	if !s.beginScanIfDue("p", &settings) {
		t.Fatal("requested scan not due")
	}
	if err := s.requestScan("p"); err == nil || err.Error() != "A scan is already running" {
		t.Fatalf("got %v", err)
	}
	s.endScan("p")
	if err := s.requestScan("p"); err != nil {
		t.Fatal(err)
	}
	s.deferForRateLimit("p", core.NowSecs()+600)
	if err := s.requestScan("p"); err == nil || err.Error() != "Waiting for the GitHub rate limit to reset" {
		t.Fatalf("got %v", err)
	}
	if s.beginScanIfDue("p", &settings) {
		t.Fatal("due while rate limited")
	}
}

func TestActivityIsNewestFirstBoundedAndProjectScoped(t *testing.T) {
	s := newState()
	for n := uint32(0); n < 35; n++ {
		s.recordActivity("activity-test", "event", &n)
	}
	st := s.status("activity-test")
	if len(st.Activity) != 30 || *st.Activity[0].IssueNumber != 34 || *st.Activity[29].IssueNumber != 5 {
		t.Fatalf("activity %d first %d", len(st.Activity), *st.Activity[0].IssueNumber)
	}
	if len(s.status("activity-other-project").Activity) != 0 {
		t.Fatal("activity leaked across projects")
	}
	var value map[string]any
	data, _ := json.Marshal(st)
	_ = json.Unmarshal(data, &value)
	if value["activity"].([]any)[0].(map[string]any)["issueNumber"] != float64(34) || value["scanning"] != false {
		t.Fatalf("json %s", data)
	}
}

func TestRateLimitDefersNextScan(t *testing.T) {
	s := newState()
	settings := testSettings(true)
	if !s.beginScanIfDue("p", &settings) || s.beginScanIfDue("p", &settings) {
		t.Fatal("scan guard")
	}
	s.endScan("p")
	until := core.NowSecs() + 600
	s.deferForRateLimit("p", until)
	st := s.status("p")
	if st.RateLimitedUntil == nil || *st.RateLimitedUntil != until || *st.NextScanAt < until {
		t.Fatalf("status %+v", st)
	}
}

func TestStatusJSONOfFreshProject(t *testing.T) {
	data, err := json.Marshal(newState().status("fresh"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"lastScanAt":null,"nextScanAt":null,"rateLimitedUntil":null,"quotaPausedUntil":null,"lastError":null,"failedIssues":[],"startingIssues":[],"pendingYoloSessions":0,"startedToday":0,"scanning":false,"activeNow":true,"lastScanSummary":null,"activity":[]}`
	if string(data) != want {
		t.Fatalf("got  %s\nwant %s", data, want)
	}
}

// Idle ticks skip projects.json only while it is unchanged since a load that
// found Mr. Robot off everywhere.
func TestScanGateSkipsOnlyUnchangedDisabledProjects(t *testing.T) {
	rt := newTestRuntime(t)
	off := testSettings(false)
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{testProject("p", &off, false)}})
	var gate scanGate
	if !gate.mayBeNeeded(rt) {
		t.Fatal("first tick must scan")
	}
	s := newState()
	gate.observe(s.scan(context.Background(), rt))
	if gate.mayBeNeeded(rt) {
		t.Fatal("unchanged disabled projects scanned again")
	}
	on := testSettings(true)
	on.IntervalMinutes = 60
	time.Sleep(10 * time.Millisecond) // a distinct mtime
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{testProject("p", &on, false)}})
	if !gate.mayBeNeeded(rt) {
		t.Fatal("changed projects.json skipped")
	}
}

func TestChangedSettingsMakeScanDue(t *testing.T) {
	s := newState()
	settings := testSettings(true)
	settings.IntervalMinutes = 30
	if !s.beginScanIfDue("p", &settings) {
		t.Fatal("first scan not due")
	}
	s.endScan("p")
	if s.beginScanIfDue("p", &settings) {
		t.Fatal("scanned again with unchanged settings")
	}
	settings.IntervalMinutes = 2
	if !s.beginScanIfDue("p", &settings) {
		t.Fatal("changed settings did not make the scan due")
	}
	st := s.status("p")
	if *st.NextScanAt != *st.LastScanAt+120 {
		t.Fatal("next scan did not use the new two-minute interval")
	}
	s.endScan("p")

	s.deferForRateLimit("p", core.NowSecs()+600)
	settings.IntervalMinutes = 5
	if s.beginScanIfDue("p", &settings) {
		t.Fatal("changed settings bypassed the rate limit")
	}
}

func TestScanFiltersAndLimitChangeDuringScan(t *testing.T) {
	for name, change := range map[string]func(*projects.ProjectAutoFixSettings){
		"include": func(s *projects.ProjectAutoFixSettings) { s.IncludedLabels = []string{"bug"} },
		"exclude": func(s *projects.ProjectAutoFixSettings) { s.ExcludedLabels = []string{"blocked"} },
		"limit":   func(s *projects.ProjectAutoFixSettings) { s.IssueLimit++ },
	} {
		t.Run(name, func(t *testing.T) {
			s := newState()
			settings := testSettings(true)
			if !s.beginScanIfDue("p", &settings) {
				t.Fatal("first scan not due")
			}
			change(&settings)
			if s.beginScanIfDue("p", &settings) {
				t.Fatal("started an overlapping scan")
			}
			s.endScan("p")
			if !s.beginScanIfDue("p", &settings) {
				t.Fatal("change during scan was lost")
			}
			s.endScan("p")
			if s.beginScanIfDue("p", &settings) {
				t.Fatal("same settings triggered an extra scan")
			}
		})
	}
}
