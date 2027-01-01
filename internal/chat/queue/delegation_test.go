package queue

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/projects"
)

// Delegation tests. Leads wait for input, so their queued updates stay
// visible instead of being sent.

func (e *env) lead(id string) *model.SessionMetadata {
	e.session(id, func(m *model.SessionMetadata) {
		m.WaitingForInput = true
		m.WaitingForInputType = ptr("question")
	})
	return e.metadata(id)
}

func (e *env) child(id string) { e.session(id, func(m *model.SessionMetadata) { m.Name = "Child" }) }

func ptr[T any](v T) *T { return &v }

func (e *env) startRun(id string) *store.RunLogWriter {
	e.t.Helper()
	w, err := store.StartRun(e.rt, store.StartRunArgs{SessionID: id, WorktreeID: "wt", SessionName: "Child", Order: 1,
		UserMessageID: "user-1", UserMessage: "fix it", ExecutionMode: ptr("build")})
	must(e.t, err)
	must(e.t, w.WriteLine(`{"type":"assistant","message":{"content":[{"type":"text","text":"Fixed the bug."}]}}`))
	e.t.Cleanup(func() { _ = w.Close() })
	return w
}

func (e *env) completedRun(id string) { must(e.t, e.startRun(id).Complete("asst-1", nil, nil)) }

func (e *env) waitFor(id string, kind *string) {
	must(e.t, store.WithExistingMetadataMut(e.rt, id, func(m *model.SessionMetadata) {
		m.WaitingForInput, m.WaitingForInputType = kind != nil, kind
	}))
}

func (e *env) link(id string) *model.SessionDelegation { return e.metadata(id).DelegatedBy }

func (e *env) messages(id string) []string {
	var out []string
	for _, v := range e.metadata(id).QueuedMessages {
		s, _ := getStr(object(v), "message")
		out = append(out, s)
	}
	return out
}

func block(id, status, body string) string {
	return fmt.Sprintf("[Jean session update]\nsession: %s\nworktree: wt\nname: Child\nstatus: %s\n---\n%s", id, status, body)
}

func update(blocks ...string) string { return strings.Join(blocks, "\n\n") + "\n\n" + updateFooter }

func (e *env) arm(origin, target string) error {
	return Arm(e.rt, e.metadata(origin), target, false, "")
}

func (e *env) startupSweep() {
	var links []DelegationLink
	must(e.t, store.ScanAllMetadata(e.rt, func(m *model.SessionMetadata) {
		if m.DelegatedBy != nil {
			links = append(links, DelegationLink{SessionID: m.ID, Link: *m.DelegatedBy})
		}
	}))
	ReportArmedLinksOnStartup(e.rt, links)
}

func TestArmRecordsTheLinkWithTheNextHop(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("child")
	must(t, e.arm("root", "child"))
	l := e.link("child")
	if l.OriginSessionID != "root" || l.OriginWorktreeID != "wt" || l.Hop != 1 || !l.Armed || l.Outcome != nil {
		t.Fatalf("link = %+v", l)
	}
	e.child("grandchild")
	must(t, e.arm("child", "grandchild"))
	must(t, e.arm("child", "grandchild"))
	if l := e.link("grandchild"); l.Hop != 2 || !l.Armed {
		t.Fatalf("grandchild = %+v", l)
	}
}

func TestArmRejectsAFourthHopAndIgnoresItself(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	for _, id := range []string{"a", "b", "c", "d"} {
		e.child(id)
	}
	must(t, e.arm("root", "a"))
	must(t, e.arm("a", "b"))
	must(t, e.arm("b", "c"))
	err := e.arm("c", "d")
	if err == nil || err.Error() != "Delegation depth limit reached: this session is already 3 hops from the session that started the chain, so it cannot send work to another session." {
		t.Fatalf("err = %v", err)
	}
	if e.link("d") != nil {
		t.Fatal("d linked")
	}
	must(t, e.arm("c", "c"))
	if e.link("c").Hop != 3 {
		t.Fatal("self-send changed the link")
	}
}

func TestHopCountsOnlyWhileTheCallerIsArmed(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("a")
	e.child("b")
	must(t, e.arm("root", "a"))
	must(t, e.arm("a", "root"))
	if e.link("root").Hop != 2 {
		t.Fatal("ping-pong hop")
	}
	e.completedRun("a")
	reportRunEnd(e.rt, "a", nil)
	if e.link("a").Armed {
		t.Fatal("a still armed")
	}
	must(t, e.arm("a", "b"))
	if e.link("b").Hop != 1 {
		t.Fatalf("b hop = %d", e.link("b").Hop)
	}
}

func TestSecondOriginIsRefusedWhileArmedAndAllowedAfterReport(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.lead("other")
	e.child("child")
	must(t, e.arm("root", "child"))
	err := e.arm("other", "child")
	if err == nil || err.Error() != "Session child is already working for another session; wait for its result or use a different session." {
		t.Fatalf("err = %v", err)
	}
	if l := e.link("child"); l.OriginSessionID != "root" || !l.Armed {
		t.Fatalf("link = %+v", l)
	}
	e.completedRun("child")
	reportRunEnd(e.rt, "child", nil)
	if len(e.messages("root")) != 1 {
		t.Fatal("root got no update")
	}
	must(t, e.arm("other", "child"))
	if l := e.link("child"); l.OriginSessionID != "other" || !l.Armed || l.Outcome != nil {
		t.Fatalf("link = %+v", l)
	}
	e.completedRun("child")
	reportRunEnd(e.rt, "child", nil)
	if len(e.messages("other")) != 1 || len(e.messages("root")) != 1 {
		t.Fatal("update went to the wrong lead")
	}
}

func TestArmedRunEndEnqueuesOneUpdateWithRecapRulesAndDisarms(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("child")
	must(t, e.arm("root", "child"))
	e.completedRun("child")
	reportRunEnd(e.rt, "child", nil)
	reportRunEnd(e.rt, "child", nil)

	q := e.metadata("root").QueuedMessages
	if len(q) != 1 {
		t.Fatalf("queue = %s", q)
	}
	var m map[string]json.RawMessage
	must(t, json.Unmarshal(q[0], &m))
	if s, _ := getStr(object(q[0]), "message"); s != update(block("child", "done", "Fixed the bug.")) {
		t.Fatalf("message = %q", s)
	}
	if id, _ := queuedID(q[0]); id == "" {
		t.Fatal("no id")
	}
	for _, key := range []string{"pendingImages", "pendingFiles", "pendingSkills", "pendingTextFiles"} {
		if string(m[key]) != "[]" {
			t.Fatalf("%s = %s", key, m[key])
		}
	}
	req, err := sendRequest(e.rt, q[0], "")
	must(t, err)
	if req.IncludeRecap != nil && !*req.IncludeRecap {
		t.Fatal("update turn has no recap rules")
	}
	if req.ParallelExecutionPrompt == nil {
		t.Fatal("update turn cannot propose next steps")
	}
	l := e.link("child")
	if l.Armed || l.Outcome.Status != model.DelegationDone || l.Outcome.ReportedAt == nil {
		t.Fatalf("link = %+v", l)
	}
}

func TestSiblingsReportInOneUpdateWhenTheLastOneEnds(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("a")
	e.child("b")
	must(t, e.arm("root", "a"))
	must(t, e.arm("root", "b"))
	e.completedRun("a")
	reportRunEnd(e.rt, "a", nil)
	if len(e.messages("root")) != 0 || e.link("a").Outcome.ReportedAt != nil {
		t.Fatal("update not held for b")
	}
	w := e.startRun("b")
	must(t, w.Cancel(ptr("asst-1"), nil))
	reportRunEnd(e.rt, "b", ptr("claude exited with status 1"))

	want := update(block("a", "done", "Fixed the bug."), block("b", "failed", "Error: claude exited with status 1\n\nFixed the bug."))
	if got := e.messages("root"); !slices.Equal(got, []string{want}) {
		t.Fatalf("got %q", got)
	}
	e.completedRun("a")
	reportRunEnd(e.rt, "a", nil)
	if len(e.messages("root")) != 1 {
		t.Fatal("unarmed child reported again")
	}
}

func TestAChildThatNeedsTheUserReportsAtOnce(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	for _, id := range []string{"a", "b", "c"} {
		e.child(id)
		must(t, e.arm("root", id))
	}
	e.completedRun("a")
	reportRunEnd(e.rt, "a", nil)
	e.completedRun("b")
	e.waitFor("b", ptr("plan"))
	reportRunEnd(e.rt, "b", nil)
	if got := e.messages("root"); !slices.Equal(got, []string{update(block("a", "done", "Fixed the bug."), block("b", "waiting_plan", "Fixed the bug."))}) {
		t.Fatalf("got %q", got)
	}
	if !e.link("b").Armed || !e.link("c").Armed {
		t.Fatal("waiting child or working sibling disarmed")
	}
	e.completedRun("c")
	reportRunEnd(e.rt, "c", nil)
	if got := e.messages("root")[1]; got != update(block("c", "done", "Fixed the bug.")) {
		t.Fatalf("c update = %q", got)
	}
	e.waitFor("b", nil)
	e.completedRun("b")
	reportRunEnd(e.rt, "b", nil)
	if e.link("b").Armed || len(e.messages("root")) != 3 || e.messages("root")[2] != update(block("b", "done", "Fixed the bug.")) {
		t.Fatalf("final = %q", e.messages("root"))
	}
}

func TestQuestionCancelledCrashedAndUnarmedRuns(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("q")
	must(t, e.arm("root", "q"))
	e.completedRun("q")
	e.waitFor("q", ptr("question"))
	reportRunEnd(e.rt, "q", nil)
	if !strings.Contains(e.messages("root")[0], "\nstatus: question\n") || !e.link("q").Armed {
		t.Fatal("question not reported")
	}

	e.child("cancelled")
	must(t, e.arm("root", "cancelled"))
	must(t, e.startRun("cancelled").Cancel(ptr("asst-1"), nil))
	reportRunEnd(e.rt, "cancelled", nil)
	e.child("crashed")
	must(t, e.arm("root", "crashed"))
	must(t, e.startRun("crashed").Crash())
	reportRunEnd(e.rt, "crashed", nil)
	got := e.messages("root")
	if len(got) != 3 || !strings.Contains(got[1], "status: cancelled\n") ||
		!strings.Contains(got[2], "status: failed\n---\nError: the run crashed before finishing\n\nFixed the bug.") {
		t.Fatalf("got %q", got)
	}

	e.child("typed")
	e.completedRun("typed")
	reportRunEnd(e.rt, "typed", nil)
	if len(e.messages("root")) != 3 {
		t.Fatal("unarmed run reported")
	}
}

func TestLiveRunKeepsTheLinkAndReportsNothing(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("busy")
	must(t, e.arm("root", "busy"))
	e.startRun("busy")
	reportRunEnd(e.rt, "busy", ptr("Session already has an active request"))
	if len(e.messages("root")) != 0 || !e.link("busy").Armed || e.link("busy").Outcome != nil {
		t.Fatal("live run reported")
	}
}

func TestArchivedOrMissingLeadDropsTheUpdate(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("child")
	must(t, e.arm("root", "child"))
	e.completedRun("child")
	must(t, store.WithExistingMetadataMut(e.rt, "root", func(m *model.SessionMetadata) { m.ArchivedAt = ptr(uint64(5)) }))
	reportRunEnd(e.rt, "child", nil)
	if len(e.messages("root")) != 0 || e.link("child").Armed || e.link("child").Outcome.ReportedAt == nil {
		t.Fatal("archived lead got an update")
	}

	e.child("orphan")
	must(t, e.arm("child", "orphan"))
	must(t, store.DeleteSessionData(e.rt, "child"))
	e.completedRun("orphan")
	reportRunEnd(e.rt, "orphan", nil)
	if e.link("orphan").Armed {
		t.Fatal("link to a missing lead still armed")
	}
}

func TestAnotherLeadGetsItsPendingOutcomeBeforeTheLinkMoves(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.lead("other")
	e.child("a")
	e.child("b")
	must(t, e.arm("root", "a"))
	must(t, e.arm("root", "b"))
	e.completedRun("a")
	reportRunEnd(e.rt, "a", nil)
	must(t, e.arm("other", "a"))
	if got := e.messages("root"); !slices.Equal(got, []string{update(block("a", "done", "Fixed the bug."))}) {
		t.Fatalf("got %q", got)
	}
	if l := e.link("a"); l.OriginSessionID != "other" || l.Outcome != nil {
		t.Fatalf("link = %+v", l)
	}
}

func TestStartupSweepHoldsForLiveRunsAndConverges(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("finished")
	must(t, e.arm("root", "finished"))
	e.completedRun("finished")
	e.child("running")
	must(t, e.arm("root", "running"))
	w := e.startRun("running")
	e.child("typed")
	e.completedRun("typed")

	e.startupSweep()
	e.startupSweep()
	if len(e.messages("root")) != 0 || e.link("finished").Armed || e.link("finished").Outcome.ReportedAt != nil ||
		!e.link("running").Armed || e.link("typed") != nil {
		t.Fatal("sweep did not hold for the running child")
	}
	must(t, w.Complete("asst-1", nil, nil))
	reportRunEnd(e.rt, "running", nil)
	if got := e.messages("root"); !slices.Equal(got, []string{update(block("finished", "done", "Fixed the bug."), block("running", "done", "Fixed the bug."))}) {
		t.Fatalf("got %q", got)
	}
}

func TestStartupSweepSendsOutcomesRecordedBeforeACrash(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	for _, id := range []string{"a", "b"} {
		e.child(id)
		must(t, e.arm("root", id))
		e.completedRun(id)
	}
	for _, id := range []string{"a", "b"} {
		must(t, store.WithExistingMetadataMut(e.rt, id, func(m *model.SessionMetadata) { recordRunEnd(m, nil, "Fixed the bug.", false) }))
	}
	e.startupSweep()
	e.startupSweep()
	if got := e.messages("root"); !slices.Equal(got, []string{update(block("a", "done", "Fixed the bug."), block("b", "done", "Fixed the bug."))}) {
		t.Fatalf("got %q", got)
	}
}

func TestReplyIsTruncatedToTheLimit(t *testing.T) {
	m := model.NewSessionMetadata("child", "wt", "Child", 1)
	m.DelegatedBy = &model.SessionDelegation{OriginSessionID: "root", OriginWorktreeID: "wt", Hop: 1, Armed: true, CreatedAt: 1}
	if _, _, ok := recordRunEnd(&m, nil, truncate(strings.Repeat("é", replyChars+10), replyChars), false); !ok {
		t.Fatal("not recorded")
	}
	text := updateText([]*model.SessionMetadata{&m})
	_, body, _ := strings.Cut(text, "---\n")
	if !strings.HasPrefix(body, strings.Repeat("é", replyChars)+fmt.Sprintf("…\n[Cut: first %d of %d characters. %s]\n\n", replyChars, replyChars+10, fullReplyHint)+updateFooter) {
		t.Fatalf("body = %q", body[:40])
	}
}

func TestALongReplyKeepsTheFinalAnswer(t *testing.T) {
	notes, answer := strings.Repeat("n", 15), "The answer."
	m := &model.ChatMessage{Content: notes + answer, ContentBlocks: []model.ContentBlock{
		model.TextBlock(notes), model.ToolUseBlock("t1"), model.ThinkingBlock("hm"), model.TextBlock("The "), model.TextBlock("answer."),
	}}
	if got := reportText(m, 100); got != notes+answer {
		t.Errorf("a reply below the limit must stay complete, got %q", got)
	}
	if got := reportText(m, 20); !strings.HasPrefix(got, answer+"\n[Progress notes left out.") {
		t.Errorf("long reply = %q", got)
	}
	if got := reportText(m, 5); !strings.HasPrefix(got, "The a…\n[Cut: first 5 of 11 characters.") {
		t.Errorf("long answer = %q", got)
	}
	// The run ended on a tool call: there is no final answer to prefer.
	m.ContentBlocks = m.ContentBlocks[:2]
	if got := reportText(m, 20); !strings.HasPrefix(got, notes+"The a…\n[Cut: first 20 of 26") {
		t.Errorf("no final answer = %q", got)
	}
}

func TestStoppingALeadSettlesItsWorkingChildrenWithoutAnUpdate(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	for _, id := range []string{"finished", "working", "asking", "grandchild"} {
		e.child(id)
	}
	must(t, e.arm("root", "finished"))
	must(t, e.arm("root", "working"))
	must(t, e.arm("working", "grandchild"))
	e.completedRun("finished")
	reportRunEnd(e.rt, "finished", nil) // held: "working" still works
	must(t, e.arm("root", "asking"))
	e.waitFor("asking", ptr("question"))

	must(t, CancelChildren(e.rt, "root"))

	for _, id := range []string{"working", "grandchild"} {
		if l := e.link(id); l.Armed || l.Outcome == nil || l.Outcome.Status != model.DelegationCancelled || l.Outcome.ReportedAt == nil {
			t.Errorf("%s link = %+v", id, l)
		}
	}
	if !e.link("asking").Armed {
		t.Error("a child that waits for the user must keep its link")
	}
	// The end of the stopped run, and a restart, must not wake the lead for
	// the stopped children.
	reportRunEnd(e.rt, "working", nil)
	e.startupSweep()
	if got := e.messages("root"); !slices.Equal(got, []string{update(block("asking", "question", ""))}) {
		t.Fatalf("stopped lead got %q", got)
	}
}

func TestReplyIncludesThePlanOfAPlanTool(t *testing.T) {
	input, err := model.NewValue(map[string]any{"plan": "1. Do it"})
	must(t, err)
	call := []model.ToolCall{{Name: "ExitPlanMode", Input: input}}
	for content, want := range map[string]string{"": "1. Do it", "Intro": "Intro\n\n1. Do it", "All: 1. Do it": "All: 1. Do it"} {
		if got := reportText(&model.ChatMessage{Content: content, ToolCalls: call}, replyChars); got != want {
			t.Errorf("reportText(%q) = %q, want %q", content, got, want)
		}
	}
}

func TestSubSessionWorktreesListsOpenWorktreesWithChildren(t *testing.T) {
	e := newEnv(t)
	archived := uint64(5)
	worktree := func(id string, archivedAt *uint64) projects.Worktree {
		return projects.Worktree{ID: id, ProjectID: "project", Name: id, Path: e.path, Branch: id, CreatedAt: 1, ArchivedAt: archivedAt}
	}
	must(t, projects.SaveProjectsData(e.rt, &projects.ProjectsData{Worktrees: []projects.Worktree{
		worktree("wt", nil), worktree("other", nil), worktree("closed", &archived), worktree("unrelated", nil),
	}}))
	e.lead("lead")
	for id, worktree := range map[string]string{"a": "wt", "b": "other", "c": "other", "d": "closed", "e": "unrelated"} {
		e.session(id, func(m *model.SessionMetadata) { m.WorktreeID = worktree })
		if id != "e" {
			must(t, e.arm("lead", id))
		}
	}
	got, err := subSessionWorktrees(e.rt, "lead")
	must(t, err)
	ids := []string{}
	for _, w := range got {
		ids = append(ids, w.ID)
	}
	if !slices.Equal(ids, []string{"wt", "other"}) {
		t.Fatalf("worktrees = %v", ids)
	}
}

// A lead can limit a child's run below the child's saved mode. The turns
// Jean starts to continue that run keep the limit.
func TestContinuationKeepsTheLimitOfTheLastRun(t *testing.T) {
	run := func(mode string) []model.RunEntry { return []model.RunEntry{{ExecutionMode: &mode}} }
	link := &model.SessionDelegation{OriginSessionID: "root"}
	cases := map[string]struct {
		m    model.SessionMetadata
		want string
	}{
		"limited run":        {model.SessionMetadata{DelegatedBy: link, SelectedExecutionMode: ptr("yolo"), Runs: run("plan")}, "plan"},
		"no saved mode":      {model.SessionMetadata{DelegatedBy: link, Runs: run("build")}, "build"},
		"saved mode lower":   {model.SessionMetadata{DelegatedBy: link, SelectedExecutionMode: ptr("plan"), Runs: run("yolo")}, ""},
		"same mode":          {model.SessionMetadata{DelegatedBy: link, SelectedExecutionMode: ptr("yolo"), Runs: run("yolo")}, ""},
		"not delegated":      {model.SessionMetadata{SelectedExecutionMode: ptr("yolo"), Runs: run("plan")}, ""},
		"mode not supported": {model.SessionMetadata{DelegatedBy: link, Backend: model.BackendPi, SelectedExecutionMode: ptr("yolo"), Runs: run("auto")}, "plan"},
	}
	for name, c := range cases {
		if got := continuationMode(&c.m); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestUpdateToALimitedLeadCarriesTheLimit(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.lead("middle")
	e.child("child")
	must(t, e.arm("root", "middle"))
	must(t, store.WithExistingMetadataMut(e.rt, "middle", func(m *model.SessionMetadata) {
		m.SelectedExecutionMode = ptr("yolo")
		m.Runs = []model.RunEntry{{RunID: "r1", Status: model.RunCompleted, ExecutionMode: ptr("plan")}}
	}))
	must(t, e.arm("middle", "child"))
	e.completedRun("child")
	reportRunEnd(e.rt, "child", nil)
	queued := e.metadata("middle").QueuedMessages
	if len(queued) != 1 {
		t.Fatalf("queued = %v", queued)
	}
	if mode, _ := getStr(object(queued[0]), "executionMode"); mode != "plan" {
		t.Fatalf("update runs in %q, want plan", mode)
	}
}

func TestAChildReportsAfterItsOwnChildrenDid(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("child")
	e.child("grandchild")
	must(t, e.arm("root", "child"))
	must(t, e.arm("child", "grandchild"))
	e.completedRun("child")
	reportRunEnd(e.rt, "child", nil)
	if l := e.link("child"); !l.Armed || l.Outcome != nil || len(e.messages("root")) != 0 {
		t.Fatalf("child reported while its own child works: %+v", l)
	}

	// The grandchild's update is in the child's queue, not yet in a run.
	e.waitFor("child", ptr("question"))
	e.completedRun("grandchild")
	reportRunEnd(e.rt, "grandchild", nil)
	waitIdle(t)
	e.waitFor("child", nil)
	if got := e.messages("child"); len(got) != 1 {
		t.Fatalf("child queue = %q", got)
	}
	reportRunEnd(e.rt, "child", nil)
	if !e.link("child").Armed {
		t.Fatal("child reported before it read the update")
	}

	must(t, store.WithExistingMetadataMut(e.rt, "child", func(m *model.SessionMetadata) { m.QueuedMessages = nil }))
	reportRunEnd(e.rt, "child", nil)
	if got := e.messages("root"); e.link("child").Armed || len(got) != 1 {
		t.Fatalf("root got %q", got)
	}
}

func TestStoppingALeadReachesChildrenOfAWaitingChildAndEndsOnACycle(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	e.child("asking")
	e.child("grandchild")
	must(t, e.arm("root", "asking"))
	must(t, e.arm("asking", "grandchild"))
	must(t, e.arm("grandchild", "root"))
	e.waitFor("asking", ptr("question"))
	stops := StopCount("root")
	must(t, CancelChildren(e.rt, "root"))
	if l := e.link("grandchild"); l.Armed || !l.Stopped {
		t.Errorf("grandchild link = %+v", l)
	}
	if !e.link("asking").Armed {
		t.Error("the waiting child lost its link")
	}
	if StopCount("root") == stops {
		t.Error("the stop was not counted")
	}
}

func TestAStoppedChildHoldsItsQueueUntilSendNow(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.lead("root")
	e.session("stopped", func(m *model.SessionMetadata) {
		m.QueuedMessages = []model.Value{queued(t, "q1", "next")}
	})
	must(t, e.arm("root", "stopped"))
	must(t, CancelChildren(e.rt, "root"))

	startDrain(e.rt, "wt", e.path, "stopped", false)
	waitIdle(t)
	if len(sender.sent()) != 0 {
		t.Fatal("a stopped child started its next prompt")
	}
	e.mustCall("native", "move_queued_message_front", args("stopped", `"messageId":"q1"`))
	eventually(t, "the prompt to be sent", func() bool { return len(sender.sent()) == 1 })
	waitIdle(t)
	if e.link("stopped").Stopped {
		t.Fatal("still marked as stopped")
	}
}

func TestTheNoteComesOnceWithTheLastResult(t *testing.T) {
	e := newEnv(t)
	e.lead("root")
	for _, id := range []string{"a", "b"} {
		e.child(id)
		must(t, Arm(e.rt, e.metadata("root"), id, false, "Review all."))
	}
	// A child that needs the user reports before the last result.
	e.completedRun("a")
	e.waitFor("a", ptr("question"))
	reportRunEnd(e.rt, "a", nil)
	if got := e.messages("root"); len(got) != 1 || strings.Contains(got[0], "Review all.") {
		t.Fatalf("early note: %q", got)
	}
	e.waitFor("a", nil)
	for _, id := range []string{"a", "b"} {
		e.completedRun(id)
		reportRunEnd(e.rt, id, nil)
	}
	got := e.messages("root")
	if last := got[len(got)-1]; strings.Count(strings.Join(got, ""), "Review all.") != 1 || !strings.HasSuffix(last, updateFooter+"\n\nReview all.") {
		t.Fatalf("got %q", got)
	}
}
