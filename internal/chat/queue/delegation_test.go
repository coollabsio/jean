package queue

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// Ported from chat/delegation.rs tests. Leads wait for input, so their
// queued updates stay visible instead of being sent.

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

func (e *env) arm(origin, target string) error { return Arm(e.rt, e.metadata(origin), target) }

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

func TestArmedRunEndEnqueuesOneUpdateWithoutRecapAndDisarms(t *testing.T) {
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
	req, err := sendRequest(e.rt, q[0])
	must(t, err)
	if req.IncludeRecap == nil || *req.IncludeRecap {
		t.Fatal("update turn includes the recap")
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
		must(t, store.WithExistingMetadataMut(e.rt, id, func(m *model.SessionMetadata) { recordRunEnd(m, nil, "Fixed the bug.") }))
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
	if _, _, ok := recordRunEnd(&m, nil, truncate(strings.Repeat("é", replyChars+10), replyChars)); !ok {
		t.Fatal("not recorded")
	}
	text := updateText([]*model.SessionMetadata{&m})
	_, body, _ := strings.Cut(text, "---\n")
	if !strings.HasPrefix(body, strings.Repeat("é", replyChars)+"…\n\n"+updateFooter) {
		t.Fatalf("body = %q", body[:40])
	}
}
