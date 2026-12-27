package autofix

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func testSettings(enabled bool) projects.ProjectAutoFixSettings {
	return projects.ProjectAutoFixSettings{
		Enabled: enabled, IntervalMinutes: 15, IssueLimit: 1, MaxParallelWorktrees: 1,
		PlanningBackend: "claude", YoloBackend: "claude",
		ActiveHoursStart: 20, ActiveHoursEnd: 8,
	}
}

func testProject(id string, settings *projects.ProjectAutoFixSettings, isFolder bool) projects.Project {
	return projects.Project{ID: id, Name: id, Path: "/tmp/" + id, DefaultBranch: "main", IsFolder: isFolder, AutoFixSettings: settings}
}

func testWorktree(id string, issue *uint32, origin projects.WorktreeOrigin, archivedAt *uint64) projects.Worktree {
	w := projects.Worktree{ID: id, ProjectID: "project", Name: id, Path: "/tmp/" + id, Branch: id, IssueNumber: issue, ArchivedAt: archivedAt}
	if origin != "" {
		w.Origin = &origin
	}
	return w
}

func u32(n uint32) *uint32 { return &n }
func u64(n uint64) *uint64 { return &n }
func str(s string) *string { return &s }

func issues(spec ...any) []github.OpenIssue {
	var out []github.OpenIssue
	for i := 0; i < len(spec); i += 2 {
		out = append(out, github.OpenIssue{Number: uint32(spec[i].(int)), Labels: spec[i+1].([]string), TrustedAuthor: true})
	}
	return out
}

func TestDetectsAnyProjectWithAutoFixEnabled(t *testing.T) {
	off, on := testSettings(false), testSettings(true)
	if anyProjectHasAutoFixEnabled(nil) {
		t.Fatal("empty")
	}
	if anyProjectHasAutoFixEnabled([]projects.Project{testProject("none", nil, false), testProject("off", &off, false)}) {
		t.Fatal("disabled")
	}
	// Folders are skipped by the scan, so they must not keep the gate open.
	if anyProjectHasAutoFixEnabled([]projects.Project{testProject("folder", &on, true)}) {
		t.Fatal("folder")
	}
	if !anyProjectHasAutoFixEnabled([]projects.Project{testProject("off", &off, false), testProject("on", &on, false)}) {
		t.Fatal("enabled")
	}
}

func TestSkipsHandledIssuesAndRespectsLimit(t *testing.T) {
	list := issues(1, []string{}, 2, []string{}, 3, []string{}, 4, []string{})
	got := selectIssueNumbersToStart(list, map[uint32]bool{2: true, 4: true}, nil, nil, 2)
	if !slices.Equal(got, []uint32{1, 3}) {
		t.Fatalf("got %v", got)
	}
}

func TestSkipsIssuesWithExcludedLabelsCaseInsensitively(t *testing.T) {
	list := issues(1, []string{"bug"}, 2, []string{"wontfix"}, 3, []string{"Do Not Fix"})
	got := selectIssueNumbersToStart(list, nil, nil, []string{"WONTFIX", "do not fix"}, 3)
	if !slices.Equal(got, []uint32{1}) {
		t.Fatalf("got %v", got)
	}
}

func TestSkipsIssuesWhenEmojiLabelDiffersOnlyByVariationSelector(t *testing.T) {
	list := issues(1, []string{"bug"}, 2, []string{"🤖️ mr robot skip"})
	got := selectIssueNumbersToStart(list, nil, nil, []string{"🤖 mr robot skip"}, 2)
	if !slices.Equal(got, []uint32{1}) {
		t.Fatalf("got %v", got)
	}
}

func TestIncludedLabelsUnionThenExcludedLabelsRemoveMatches(t *testing.T) {
	list := issues(1, []string{"bug"}, 2, []string{"enhancement"}, 3, []string{"bug", "wontfix"}, 4, []string{"question"})
	got := selectIssueNumbersToStart(list, nil, []string{"BUG", "enhancement"}, []string{"wontfix"}, 10)
	if !slices.Equal(got, []uint32{1, 2}) {
		t.Fatalf("got %v", got)
	}
}

func TestActiveWindow(t *testing.T) {
	cases := []struct {
		start, end, hour uint8
		want             bool
	}{
		{8, 17, 8, true}, {8, 17, 12, true}, {8, 17, 17, false}, {8, 17, 7, false}, {8, 17, 20, false},
		{20, 8, 22, true}, {20, 8, 2, true}, {20, 8, 20, true}, {20, 8, 8, false}, {20, 8, 12, false},
		{0, 0, 0, true}, {9, 9, 23, true},
	}
	for _, c := range cases {
		if got := withinActiveWindow(c.start, c.end, c.hour); got != c.want {
			t.Errorf("window %d-%d at %d = %v", c.start, c.end, c.hour, got)
		}
	}
	s := testSettings(true)
	if !activeNow(&s) {
		t.Fatal("active hours off must always be active")
	}
}

func TestSeparatesUsageLimitsFromLoginErrors(t *testing.T) {
	for _, e := range []string{
		"You have hit your usage limit", "quota exceeded", "Rate limit reached", "out of tokens",
		"You've hit your session limit", "Too Many Requests",
	} {
		if !isBackendQuotaError(e) || isBackendAuthError(e) {
			t.Errorf("%q is not only a usage limit", e)
		}
	}
	for _, e := range []string{
		"Codex token expired", "not authenticated", "AuthRequired", "Not logged in · Please run /login",
		"session expired", "/login isn't available in this environment",
	} {
		if !isBackendAuthError(e) || isBackendQuotaError(e) {
			t.Errorf("%q is not only a login error", e)
		}
	}
	if e := "worktree path already exists"; isBackendAuthError(e) || isBackendQuotaError(e) {
		t.Error("unrelated error detected")
	}
}

func TestDefaultModelsCoverAllAutoFixBackends(t *testing.T) {
	for backend, want := range map[string]string{
		"claude": "claude-opus-5-5", "codex": "gpt-6.3-astra", "opencode": "opencode/gpt-6.1-sol",
		"grok": "grok/grok-4.6", "antigravity": "antigravity/auto", "muse": "muse/default",
		"cursor": "cursor/auto", "pi": "pi/sonnet", "commandcode": "commandcode/default",
	} {
		if got := defaultModelForBackend(backend); got != want {
			t.Errorf("%s: %s, want %s", backend, got, want)
		}
	}
	// The auto-fix defaults must match the app's selected-model defaults.
	d := preferences.Default()
	if d.SelectedCodexModel != defaultModelForBackend("codex") || d.SelectedOpencodeModel != defaultModelForBackend("opencode") {
		t.Errorf("codex/opencode defaults drifted from preferences: %s %s", d.SelectedCodexModel, d.SelectedOpencodeModel)
	}
}

func TestSelectsOnlyOpenAutoFixWorktreesWithClosedIssuesAsInactive(t *testing.T) {
	worktrees := []projects.Worktree{
		testWorktree("auto-open", u32(1), projects.OriginAutoFix, nil),
		testWorktree("auto-closed", u32(2), projects.OriginAutoFix, nil),
		testWorktree("manual-closed", u32(2), projects.OriginManual, nil),
		testWorktree("archived-auto-closed", u32(2), projects.OriginAutoFix, u64(123)),
		testWorktree("auto-no-issue", nil, projects.OriginAutoFix, nil),
	}
	got := closedIssueWorktreeIDs(worktrees, map[uint32]bool{1: true, 3: true})
	if !slices.Equal(got, []string{"auto-closed"}) {
		t.Fatalf("got %v", got)
	}
}

func TestSelectsAutoFixWorktreesWhoseIssueIsNoLongerLabelEligibleAsInactive(t *testing.T) {
	list := issues(1, []string{"bug"}, 2, []string{"🤖 mr robot skip"}, 3, []string{"enhancement"})
	worktrees := []projects.Worktree{
		testWorktree("auto-eligible", u32(1), projects.OriginAutoFix, nil),
		testWorktree("auto-excluded", u32(2), projects.OriginAutoFix, nil),
		testWorktree("manual-excluded", u32(2), projects.OriginManual, nil),
		testWorktree("archived-auto-excluded", u32(2), projects.OriginAutoFix, u64(123)),
		testWorktree("auto-not-included", u32(3), projects.OriginAutoFix, nil),
	}
	got := ineligibleIssueWorktreeIDs(worktrees, list, []string{"bug", "🤖 mr robot skip"}, []string{"🤖 mr robot skip"})
	if !slices.Equal(got, []string{"auto-excluded", "auto-not-included"}) {
		t.Fatalf("got %v", got)
	}
}

func TestInvestigationPromptReusesInvestigateIssuePrompt(t *testing.T) {
	custom := "Custom investigate {issueWord} prompt for {issueRefs}"
	if got := investigationPrompt(&custom, preferences.DefaultInvestigateIssuePrompt, u32(42)); got != "Custom investigate issue prompt for #42"+verdictPrompt {
		t.Fatalf("got %q", got)
	}
	blank := "  "
	got := investigationPrompt(&blank, preferences.DefaultInvestigateIssuePrompt, nil)
	if !strings.Contains(got, "Investigate the loaded GitHub issue (the loaded issue)") {
		t.Fatalf("default prompt not used: %.80q", got)
	}
}

func TestNormalizeClaudeProviderOnlyKeepsClaudeProfiles(t *testing.T) {
	if got := normalizeClaudeProvider("claude", str("OpenRouter")); got == nil || *got != "OpenRouter" {
		t.Fatalf("got %v", got)
	}
	for _, p := range []string{"  ", "__anthropic__", "__default__", "Anthropic", "DEFAULT"} {
		if got := normalizeClaudeProvider("claude", str(p)); got != nil {
			t.Errorf("%q kept as %q", p, *got)
		}
	}
	if normalizeClaudeProvider("codex", str("OpenRouter")) != nil {
		t.Error("non-claude provider kept")
	}
}

func testSession(totalRuns uint64, queued int, archived bool) model.Session {
	s := model.NewSession("Session 1", 0, model.BackendClaude)
	s.TotalRuns = totalRuns
	for range queued {
		s.QueuedMessages = append(s.QueuedMessages, model.Value{})
	}
	if archived {
		s.ArchivedAt = u64(1)
	}
	return s
}

func TestWorktreeNeedsInvestigation(t *testing.T) {
	cases := []struct {
		sessions []model.Session
		want     bool
	}{
		{nil, true},
		{[]model.Session{testSession(0, 0, false)}, true},
		// Archived sessions do not count as started work.
		{[]model.Session{testSession(3, 0, true)}, true},
		{[]model.Session{testSession(1, 0, false)}, false},
		{[]model.Session{testSession(0, 1, false)}, false},
		{[]model.Session{testSession(0, 0, false), testSession(2, 0, false)}, false},
	}
	for i, c := range cases {
		if got := worktreeNeedsInvestigation(c.sessions); got != c.want {
			t.Errorf("case %d: %v", i, got)
		}
	}
}

func TestStopActionCancelsOnlyRunningPlanTurns(t *testing.T) {
	plan := testSession(1, 0, false)
	plan.LastRunExecutionMode = str("plan")
	if investigationStopAction(&plan, true) != stopCancel {
		t.Error("running plan not cancelled")
	}
	if investigationStopAction(&plan, false) != stopNone {
		t.Error("finished plan stopped")
	}
	yolo := testSession(2, 0, false)
	yolo.LastRunExecutionMode = str("yolo")
	if investigationStopAction(&yolo, true) != stopNone {
		t.Error("running yolo stopped")
	}
}

func TestStopActionClearsOnlyNeverStartedInvestigationQueue(t *testing.T) {
	never := testSession(0, 1, false)
	ran := testSession(1, 1, false)
	empty := testSession(0, 0, false)
	if investigationStopAction(&never, false) != stopClearQueue {
		t.Error("unstarted queue kept")
	}
	// Session already ran: queued messages belong to the user.
	if investigationStopAction(&ran, false) != stopNone || investigationStopAction(&empty, false) != stopNone {
		t.Error("user queue cleared")
	}
}

func TestPreviewMatchesSchedulerSelectionAndExplainsExclusions(t *testing.T) {
	settings := testSettings(true)
	settings.MaxParallelWorktrees = 10
	settings.IncludedLabels = []string{"bug"}
	settings.ExcludedLabels = []string{"hold"}
	list := issues(1, []string{"BUG"}, 2, []string{"bug", "hold"}, 3, []string{"feature"},
		4, []string{"bug"}, 5, []string{"bug"}, 6, []string{"bug"}, 7, []string{"bug"})
	worktrees := []projects.Worktree{testWorktree("normal", u32(4), projects.OriginManual, nil)}
	preview := buildIssuePreview(list, worktrees, &settings,
		issueState{starting: map[uint32]bool{5: true}, gaveUp: map[uint32]bool{6: true}}, capacity{slots: 8})
	var selected []uint32
	var reasons []string
	for _, p := range preview {
		if p.Selected {
			selected = append(selected, p.IssueNumber)
		}
		reasons = append(reasons, p.Reason)
	}
	want := selectIssueNumbersToStart(list, map[uint32]bool{4: true, 5: true, 6: true}, settings.IncludedLabels, settings.ExcludedLabels, 1)
	if !slices.Equal(selected, want) {
		t.Fatalf("selected %v, scheduler %v", selected, want)
	}
	if !slices.Equal(reasons, []string{
		"Next scan candidate", "Excluded label", "No included label", "Worktree already exists",
		"Starting", "Retry required", "Waiting for a later scan",
	}) {
		t.Fatalf("reasons %v", reasons)
	}
}

func TestUntrustedAuthorNeedsAnIncludedLabel(t *testing.T) {
	outsider := github.OpenIssue{Number: 1, Labels: []string{"bug"}}
	robot := []projects.Worktree{testWorktree("robot", u32(1), projects.OriginAutoFix, nil)}
	settings := testSettings(true)
	got := buildIssuePreview([]github.OpenIssue{outsider}, nil, &settings, issueState{}, capacity{slots: 1})[0]
	if got.Selected || got.Reason != "Author not trusted" {
		t.Fatalf("no required label: %+v", got)
	}
	if !inactiveWorktreeIDs(robot, []github.OpenIssue{outsider}, &settings, nil)["robot"] {
		t.Fatal("existing worktree of an untrusted issue stays active")
	}
	settings.IncludedLabels = []string{"bug"}
	if got := buildIssuePreview([]github.OpenIssue{outsider}, nil, &settings, issueState{}, capacity{slots: 1})[0]; got.Selected || got.Reason != "A maintainer must add the label again" {
		t.Fatalf("label not confirmed: %+v", got)
	}
	outsider.ConfirmedLabels = []string{"Bug"}
	if got := buildIssuePreview([]github.OpenIssue{outsider}, nil, &settings, issueState{}, capacity{slots: 1})[0]; !got.Selected {
		t.Fatalf("required label: %+v", got)
	}
}

func TestSkippedIssueNeverStartsAndReleasesItsWorktree(t *testing.T) {
	settings := testSettings(true)
	list := issues(1, []string{}, 2, []string{})
	skipped := issueState{skipped: map[uint32]bool{1: true}}
	preview := buildIssuePreview(list, nil, &settings, skipped, capacity{slots: 1})
	if preview[0].Reason != "Skipped" || preview[0].Selected || !preview[1].Selected {
		t.Fatalf("got %+v", preview)
	}
	robot := []projects.Worktree{testWorktree("robot", u32(1), projects.OriginAutoFix, nil)}
	if !inactiveWorktreeIDs(robot, list, &settings, skipped.skipped)["robot"] {
		t.Fatal("skipped issue's worktree stays active")
	}
}

func TestPreviewExplainsWhyNothingStarts(t *testing.T) {
	settings := testSettings(true)
	for want, room := range map[string]capacity{"Waiting for capacity": {}, "Waiting for your review": {reviewFull: true}} {
		if got := buildIssuePreview(issues(1, []string{}), nil, &settings, issueState{}, room)[0]; got.Reason != want || got.Selected {
			t.Fatalf("got %+v, want %s", got, want)
		}
	}
}

func TestPreviewJSONShape(t *testing.T) {
	settings := testSettings(true)
	data, err := json.Marshal(buildIssuePreview([]github.OpenIssue{{Number: 3, Title: "Crash", TrustedAuthor: true}}, nil, &settings, issueState{}, capacity{slots: 1}))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != `[{"issueNumber":3,"title":"Crash","labels":[],"reason":"Next scan candidate","selected":true,"canStart":true}]` {
		t.Fatalf("got %s", got)
	}
}

// Mr. Robot's own pull request also links the issue: it must not stop the
// worktree.
func TestOpenPRStopsANewStartOnly(t *testing.T) {
	settings := testSettings(true)
	issue := []github.OpenIssue{{Number: 1, Labels: []string{}, TrustedAuthor: true, HasOpenPR: true}}
	if got := buildIssuePreview(issue, nil, &settings, issueState{}, capacity{slots: 1})[0]; got.Selected || got.Reason != "Open PR exists" {
		t.Fatalf("got %+v", got)
	}
	robot := []projects.Worktree{testWorktree("robot", u32(1), projects.OriginAutoFix, nil)}
	if inactiveWorktreeIDs(robot, issue, &settings, nil)["robot"] {
		t.Fatal("own pull request made the worktree inactive")
	}
}

func TestParseVerdictTakesTheLastOne(t *testing.T) {
	for text, want := range map[string]planVerdict{
		"plan\nMR_ROBOT_VERDICT: ready":                               verdictReady,
		"MR_ROBOT_VERDICT: ready\nplan\nMR_ROBOT_VERDICT: needs-info": verdictNeedInfo,
		`{"plan":"x\nMR_ROBOT_VERDICT: too-large"}`:                   verdictTooLarge,
		"MR_ROBOT_VERDICT: maybe":                                     verdictMissing,
		"ready":                                                       verdictMissing,
	} {
		if got := parseVerdict(text); got != want {
			t.Errorf("%q: got %q", text, got)
		}
	}
}

func TestFixPromptListsOnlyBlockingFindingsOfThisChange(t *testing.T) {
	yes, no := true, false
	prompt, n := fixPrompt([]reviewFinding{
		{Severity: "critical", Title: "Crash", File: "a.go", Line: u32(3), Suggestion: str("Check nil")},
		{Severity: "warning", Blocking: &yes, Title: "Leak", File: "b.go"},
		{Severity: "critical", IntroducedByDiff: &no, Title: "Old bug", File: "c.go"},
		{Severity: "suggestion", Title: "Rename", File: "d.go"},
	})
	if n != 2 || !strings.Contains(prompt, "1. Crash (a.go:3)") || !strings.Contains(prompt, "Suggestion: Check nil") ||
		!strings.Contains(prompt, "2. Leak (b.go)") || strings.Contains(prompt, "Old bug") || strings.Contains(prompt, "Rename") {
		t.Fatalf("%d findings in %s", n, prompt)
	}
}

func TestStartOrderIsPriorityLabelThenOldest(t *testing.T) {
	list := issues(9, []string{}, 8, []string{"P2"}, 7, []string{"p1", "p2"}, 6, []string{"P1"}, 2, []string{})
	var got []uint32
	for _, issue := range startOrder(list, []string{"P1", "P2"}) {
		got = append(got, issue.Number)
	}
	if !slices.Equal(got, []uint32{6, 7, 8, 2, 9}) || list[0].Number != 9 {
		t.Fatalf("got %v", got)
	}
}

func TestDailyLimitBoundsTheFreeSlots(t *testing.T) {
	settings := testSettings(true)
	settings.MaxParallelWorktrees = 5
	settings.MaxIssuesPerDay = 3
	if got := newCapacity(&settings, 0, 0, 1); got != (capacity{slots: 2}) {
		t.Fatalf("one started: %+v", got)
	}
	full := newCapacity(&settings, 0, 0, 3)
	if full != (capacity{dayFull: true}) {
		t.Fatalf("all started: %+v", full)
	}
	if got := buildIssuePreview(issues(1, []string{}), nil, &settings, issueState{}, full)[0]; got.Reason != "Daily limit reached" || got.Selected || !got.CanStart {
		t.Fatalf("got %+v", got)
	}
}
