package opencode

import (
	"context"
	"testing"
	"time"
)

// OpenCode 2.x ends the execution while background subagents still work, and
// starts a new one for each report. All of that is one Jean turn.
func TestRunTurnV2WaitsForBackgroundSubagents(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	early := false
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		launch := append(agentLaunch("call_a", "ses_a"), agentLaunch("call_b", "ses_b")...)
		launch = append(launch, ev("session.text.delta", map[string]any{"assistantMessageID": "m1", "ordinal": 0, "delta": "Launched"}))
		scriptTurn("session.execution.succeeded", launch...)(f, session, id, body)
		time.Sleep(100 * time.Millisecond)
		early = len(events.named("chat:done")) > 0
		end := ev("session.execution.succeeded", map[string]any{"sessionID": session})
		f.emit(append(agentReport(session, "ses_a", "completed", "A is fixed"), end)...)
		f.emit(agentReport(session, "ses_b", "error", "Subagent failed")...)
		f.emit(ev("session.text.delta", map[string]any{"sessionID": session, "assistantMessageID": "m2", "ordinal": 0, "delta": "All checked"}), end)
	}
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err != nil {
		t.Fatal(err)
	}
	if early {
		t.Fatal("the turn ended while subagents worked")
	}
	if resp.Content != "Launched\n\nAll checked" || len(resp.ToolCalls) != 2 {
		t.Fatalf("response %+v", resp)
	}
	a, b := resp.ToolCalls[0], resp.ToolCalls[1]
	if a.Name != "Task" || string(a.Input) != `{"description":"Audit","prompt":"Audit it","subagent_type":"explore"}` {
		t.Fatalf("call %s %s", a.Name, a.Input)
	}
	if a.Output == nil || *a.Output != "A is fixed" || a.IsError != nil {
		t.Fatalf("first report %+v", a)
	}
	if b.Output == nil || *b.Output != "Subagent failed" || b.IsError == nil {
		t.Fatalf("second report %+v", b)
	}
	// Only the reports are results: a launch leaves the agent running.
	if got := events.named("chat:tool_result"); len(got) != 2 {
		t.Fatalf("tool results %s", got)
	}
}

// The server does not stop the subagents of an interrupted session, and the
// report of a stopped one wakes the session again.
func TestRunTurnV2CancelStopsBackgroundSubagents(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.parents["ses_child"] = "ses_1"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		scriptTurn("session.execution.succeeded", agentLaunch("call_a", "ses_child")...)(f, session, id, body)
		time.Sleep(50 * time.Millisecond)
		cancel()
	}
	resp, err := runTurnV2(ctx, rt, fake.opencodeServer(), v2Req(rt))
	if err != nil || !resp.Cancelled {
		t.Fatalf("response %+v err %v", resp, err)
	}
	if n := len(fake.got("POST /api/session/ses_child/interrupt")); n != 1 {
		t.Fatalf("%d subagent interrupts", n)
	}
	if n := len(fake.got("POST /api/session/ses_1/interrupt")); n != 2 {
		t.Fatalf("%d session interrupts, want one more after the report", n)
	}
}

func TestV2ResyncKeepsATurnWithRunningSubagentsOpen(t *testing.T) {
	launched := `{"id":"msg_a","type":"assistant","content":[{"type":"tool","id":"call_a","name":"subagent","state":{"status":"completed",
		"input":{"agent":"explore"},"content":[{"type":"text","text":"working in the background"}],"metadata":{"sessionID":"ses_a","status":"running"}}}]},
		{"id":"msg_p","type":"user","text":"go"}]`
	waiting := mustJSON(t, `[{"id":"msg_i","type":"idle","outcome":"succeeded"},`+launched).([]any)
	turn := newV2TurnState("ses_root")
	turn.expectDelivery("msg_p")
	turn.resync(waiting)
	turn.resyncBackground(waiting)
	if turn.currentOutcome().known() {
		t.Fatal("ended with a running subagent")
	}

	// The report and the start of the next execution fell in a stream gap.
	report := `{"id":"msg_r","type":"synthetic","text":"<subagent sessionID=\"ses_a\">\nfixed\n</subagent>",
		"metadata":{"source":"subagent","childID":"ses_a","state":"completed"}},{"id":"msg_i","type":"idle","outcome":"succeeded"},`
	working := mustJSON(t, `[`+report+launched).([]any)
	turn.resync(working)
	turn.resyncBackground(working)
	if turn.currentOutcome().known() {
		t.Fatal("ended while the session works on the report")
	}

	ended := mustJSON(t, `[{"id":"msg_i2","type":"idle","outcome":"succeeded"},`+report+launched).([]any)
	turn.resync(ended)
	turn.resyncBackground(ended)
	if got := turn.currentOutcome(); got.kind != v2Succeeded {
		t.Fatalf("outcome %+v", got)
	}
	_, rebuilt, ok := v2TurnFromHistory(ended, "msg_p")
	if !ok || len(rebuilt.toolCalls) != 1 || rebuilt.toolCalls[0].Output == nil || *rebuilt.toolCalls[0].Output != "fixed" {
		t.Fatalf("rebuilt %+v", rebuilt)
	}
}
