package queue

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

func pendingFor(sessionID string) []PendingWakeupEntry {
	var out []PendingWakeupEntry
	for _, p := range listPendingWakeups() {
		if p.SessionID == sessionID {
			out = append(out, p)
		}
	}
	return out
}

func TestScheduleWakeupClampsPersistsAndReplaces(t *testing.T) {
	e := newEnv(t)
	e.session("w1", nil)
	q := backend.QueueService()

	must(t, q.ScheduleWakeup(e.rt, "w1", "wt", "t1", json.RawMessage(`{"delaySeconds":5,"prompt":"tick","reason":"loop"}`)))
	w := e.metadata("w1").ScheduledWakeup
	if w == nil || w.DelaySeconds != 60 || w.FireAtUnix != w.ScheduledAtUnix+60 || w.Prompt != "tick" || w.Reason != "loop" || w.ToolCallID != "t1" {
		t.Fatalf("wakeup = %+v", w)
	}
	must(t, q.ScheduleWakeup(e.rt, "w1", "wt", "t2", json.RawMessage(`{"delaySeconds":100000,"prompt":"tock"}`)))
	pending := pendingFor("w1")
	if len(pending) != 1 || pending[0].Wakeup.ToolCallID != "t2" || pending[0].Wakeup.DelaySeconds != 3600 {
		t.Fatalf("pending = %+v", pending)
	}
	scheduled := e.named(eventWakeupScheduled)
	if len(scheduled) != 2 {
		t.Fatalf("scheduled events = %d", len(scheduled))
	}
	want := fmt.Sprintf(`{"session_id":"w1","worktree_id":"wt","wakeup":{"fire_at_unix":%d,"scheduled_at_unix":%d,"delay_seconds":3600,"prompt":"tock","reason":"","tool_call_id":"t2"}}`,
		pending[0].Wakeup.FireAtUnix, pending[0].Wakeup.ScheduledAtUnix)
	if string(scheduled[1]) != want {
		t.Fatalf("event\n got %s\nwant %s", scheduled[1], want)
	}

	for input, wantErr := range map[string]string{
		`{"prompt":"x"}`:                     "ScheduleWakeup: missing delaySeconds",
		`{"delaySeconds":60.5,"prompt":"x"}`: "ScheduleWakeup: missing delaySeconds",
		`{"delaySeconds":-1,"prompt":"x"}`:   "ScheduleWakeup: missing delaySeconds",
		`{"delaySeconds":60,"prompt":null}`:  "ScheduleWakeup: missing prompt",
		`{"delaySeconds":60,"prompt":" "}`:   "ScheduleWakeup: prompt is empty",
	} {
		if err := q.ScheduleWakeup(e.rt, "w1", "wt", "t3", json.RawMessage(input)); err == nil || err.Error() != wantErr {
			t.Errorf("%s: err = %v", input, err)
		}
	}
	if err := q.ScheduleWakeup(e.rt, "missing-session", "wt", "t", json.RawMessage(`{"delaySeconds":60,"prompt":"x"}`)); err == nil {
		t.Fatal("scheduled on a missing session")
	}
}

func TestCancelAndGetScheduledWakeupCommands(t *testing.T) {
	e := newEnv(t)
	e.session("w2", nil)
	if out := e.mustCall("native", "get_scheduled_wakeup", `{"sessionId":"w2"}`); string(out) != "null" {
		t.Fatalf("get = %s", out)
	}
	must(t, backend.QueueService().ScheduleWakeup(e.rt, "w2", "wt", "t1", json.RawMessage(`{"delaySeconds":120,"prompt":"p"}`)))
	var got model.ScheduledWakeup
	must(t, json.Unmarshal(e.mustCall("ws:1", "get_scheduled_wakeup", `{"session_id":"w2"}`), &got))
	if got.ToolCallID != "t1" {
		t.Fatalf("get = %+v", got)
	}

	if out := e.mustCall("native", "cancel_session_wakeup", `{"sessionId":"w2"}`); string(out) != "true" {
		t.Fatalf("cancel = %s", out)
	}
	if out := e.mustCall("native", "cancel_session_wakeup", `{"sessionId":"w2"}`); string(out) != "false" {
		t.Fatalf("second cancel = %s", out)
	}
	cancelled := e.named(eventWakeupCancelled)
	if len(cancelled) != 1 || string(cancelled[0]) != `{"session_id":"w2","worktree_id":"wt","tool_call_id":"t1"}` {
		t.Fatalf("cancelled = %s", cancelled)
	}
	if len(pendingFor("w2")) != 0 || e.metadata("w2").ScheduledWakeup != nil {
		t.Fatal("wakeup survived the cancel")
	}
	if _, err := e.call("native", "cancel_session_wakeup", `{}`); err == nil || err.Error() != "Missing field: session_id" {
		t.Fatalf("err = %v", err)
	}
}

func TestFireDueEmitsAndClearsOnlyTheMatchingWakeup(t *testing.T) {
	e := newEnv(t)
	e.session("due", nil)
	e.session("replaced", nil)
	e.session("later", nil)
	e.session("lost", nil)
	past := model.ScheduledWakeup{FireAtUnix: 1, ScheduledAtUnix: 0, DelaySeconds: 60, Prompt: "wake", ToolCallID: "t-due"}
	must(t, scheduleWakeup(e.rt, "due", "wt", past))
	must(t, scheduleWakeup(e.rt, "later", "wt", model.ScheduledWakeup{FireAtUnix: core.NowSecs() + 3600, Prompt: "later", ToolCallID: "t-later"}))
	must(t, scheduleWakeup(e.rt, "lost", "gone-worktree", model.ScheduledWakeup{FireAtUnix: 2, Prompt: "x", ToolCallID: "t-lost"}))
	// A newer wakeup on disk than the one in the schedule stays.
	must(t, scheduleWakeup(e.rt, "replaced", "wt", model.ScheduledWakeup{FireAtUnix: 1, Prompt: "old", ToolCallID: "t-old"}))
	e.session("replaced", func(m *model.SessionMetadata) {
		m.ScheduledWakeup = &model.ScheduledWakeup{FireAtUnix: 99, Prompt: "new", ToolCallID: "t-new"}
	})

	fireDue(e.rt)

	fired := e.named(eventWakeupFired)
	want := fmt.Sprintf(`{"session_id":"due","worktree_id":"wt","worktree_path":%q,"prompt":"wake","tool_call_id":"t-due","execution_mode":"plan"}`, e.path)
	if len(fired) != 2 || string(fired[0]) != want {
		t.Fatalf("fired = %s", fired)
	}
	if e.metadata("due").ScheduledWakeup != nil || e.metadata("lost").ScheduledWakeup != nil {
		t.Fatal("fired wakeup still persisted")
	}
	if w := e.metadata("replaced").ScheduledWakeup; w == nil || w.ToolCallID != "t-new" {
		t.Fatalf("newer wakeup cleared: %+v", w)
	}
	if len(pendingFor("later")) != 1 || len(pendingFor("due")) != 0 {
		t.Fatal("schedule after fire is wrong")
	}
	_, _ = cancelWakeup(e.rt, "later")
}

func TestRestoreWakeupsKeepsANewerSchedule(t *testing.T) {
	e := newEnv(t)
	e.session("r1", nil)
	must(t, scheduleWakeup(e.rt, "r1", "wt", model.ScheduledWakeup{FireAtUnix: core.NowSecs() + 600, Prompt: "fresh", ToolCallID: "fresh"}))
	restored := RestoreWakeups([]PersistedWakeup{
		{SessionID: "r1", WorktreeID: "wt", Wakeup: model.ScheduledWakeup{FireAtUnix: 5, ToolCallID: "stale"}},
		{SessionID: "r2", WorktreeID: "wt", Wakeup: model.ScheduledWakeup{FireAtUnix: 7, ToolCallID: "disk"}},
	})
	if restored != 1 || pendingFor("r1")[0].Wakeup.ToolCallID != "fresh" || pendingFor("r2")[0].Wakeup.ToolCallID != "disk" {
		t.Fatalf("restored %d: %+v %+v", restored, pendingFor("r1"), pendingFor("r2"))
	}
	_, _ = cancelWakeup(e.rt, "r1")
	schedule.Lock()
	removeSessionLocked("r2")
	schedule.Unlock()
}
