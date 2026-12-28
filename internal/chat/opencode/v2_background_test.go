package opencode

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// shortIdleLimit shortens the wait for background work that never reports.
func shortIdleLimit(t *testing.T, limit time.Duration) {
	t.Helper()
	prevLimit, prevPoll := v2BackgroundIdleLimit, v2ActivePollInterval
	v2BackgroundIdleLimit, v2ActivePollInterval = limit, 20*time.Millisecond
	t.Cleanup(func() { v2BackgroundIdleLimit, v2ActivePollInterval = prevLimit, prevPoll })
}

// of sets the session of events.
func of(session string, events ...map[string]any) []map[string]any {
	for _, e := range events {
		e["data"].(map[string]any)["sessionID"] = session
	}
	return events
}

func (f *fakeV2) setActive(session string, running bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active[session] = running
}

func callByID(t *testing.T, calls []model.ToolCall, id string) model.ToolCall {
	t.Helper()
	i := slices.IndexFunc(calls, func(c model.ToolCall) bool { return c.ID == id })
	if i < 0 {
		t.Fatalf("no call %s in %+v", id, calls)
	}
	return calls[i]
}

func output(c model.ToolCall) string {
	if c.Output == nil {
		return ""
	}
	return *c.Output
}

func TestRunTurnV2WaitsForTheReportOfABackgroundShell(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		scriptTurn("session.execution.succeeded", shellLaunch("call_s", "sh_1")...)(f, session, id, body)
		time.Sleep(100 * time.Millisecond)
		f.emit(append(shellReport(session, "sh_1", 2, "tests failed"), ev("session.execution.succeeded", map[string]any{"sessionID": session}))...)
	}
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err != nil {
		t.Fatal(err)
	}
	call := callByID(t, resp.ToolCalls, "call_s")
	if output(call) != "tests failed" || call.IsError == nil {
		t.Fatalf("call %+v", call)
	}
}

// The progress of a foreground shell says "running" too: the turn must not
// wait for a report of it.
func TestRunTurnV2DoesNotWaitForAForegroundShell(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	running := map[string]any{"shellID": "sh_1", "status": "running"}
	fake.onPrompt = scriptTurn("session.execution.succeeded",
		ev("session.tool.input.started", map[string]any{"id": "call_s", "name": "shell"}),
		ev("session.tool.called", map[string]any{"id": "call_s", "input": map[string]any{"command": "ls"}}),
		ev("session.tool.progress", map[string]any{"id": "call_s", "metadata": running}),
		ev("session.tool.success", map[string]any{"id": "call_s",
			"content": []any{map[string]any{"type": "text", "text": "a.go"}}, "metadata": map[string]any{"shellID": "sh_1", "status": "completed"}}))
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err != nil || output(callByID(t, resp.ToolCalls, "call_s")) != "a.go" {
		t.Fatalf("response %+v err %v", resp, err)
	}
}

// A dev server never reports. The turn ends once no session of it has run for
// the idle limit, and the shell stays alive.
func TestRunTurnV2EndsAfterTheIdleLimitWithAShellStillRunning(t *testing.T) {
	rt, events := newTestRuntime(t)
	shortIdleLimit(t, 200*time.Millisecond)
	fake := newFakeV2(t)
	endedWhileActive := false
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		f.setActive("ses_a", true)
		scriptTurn("session.execution.succeeded", append(shellLaunch("call_s", "sh_1"), agentLaunch("call_a", "ses_a")...)...)(f, session, id, body)
		time.Sleep(500 * time.Millisecond)
		endedWhileActive = len(events.named("chat:done")) > 0
		f.setActive("ses_a", false)
		f.emit(append(agentReport(session, "ses_a", "completed", "audited"), ev("session.execution.succeeded", map[string]any{"sessionID": session}))...)
	}
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err != nil {
		t.Fatal(err)
	}
	if endedWhileActive {
		t.Fatal("ended while a subagent ran")
	}
	if len(events.named("chat:done")) != 1 || output(callByID(t, resp.ToolCalls, "call_s")) != "The command runs in the background" {
		t.Fatalf("response %+v", resp)
	}
	if len(fake.shellStops) != 0 || fake.saw("POST /api/session/ses_1/interrupt") {
		t.Fatalf("a successful turn stopped work: shells %v", fake.shellStops)
	}
}

// The first report of an agent whose own background work still runs has the
// metadata state "completed"; only its tag says "running".
func TestRunTurnV2WaitsForTheFinalReportOfANestedAgent(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	early := false
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		scriptTurn("session.execution.succeeded", agentLaunch("call_a", "ses_a")...)(f, session, id, body)
		end := ev("session.execution.succeeded", map[string]any{"sessionID": session})
		f.emit(append(report(session, "msg_first", map[string]any{
			"text":     "<subagent sessionID=\"ses_a\" state=\"running\" description=\"Audit\">\nwaiting\nBackground work still running: x\n</subagent>",
			"metadata": map[string]any{"source": "subagent", "childID": "ses_a", "state": "completed"},
		}), end)...)
		time.Sleep(300 * time.Millisecond)
		early = len(events.named("chat:done")) > 0
		f.emit(append(agentReport(session, "ses_a", "completed", "all fixed"), end)...)
	}
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err != nil {
		t.Fatal(err)
	}
	if early || output(callByID(t, resp.ToolCalls, "call_a")) != "all fixed" {
		t.Fatalf("early %v response %+v", early, resp)
	}
}

func toolItem(id, name string, state map[string]any) map[string]any {
	return map[string]any{"type": "tool", "id": id, "name": name, "state": state}
}

func assistantWith(items ...map[string]any) map[string]any {
	content := make([]any, len(items))
	for i, item := range items {
		content[i] = item
	}
	return map[string]any{"type": "assistant", "content": content}
}

func done(text string) map[string]any {
	return map[string]any{"status": "completed", "input": map[string]any{}, "content": []any{map[string]any{"type": "text", "text": text}}}
}

// backgroundLaunch is the history state of a call that left a subagent
// ("sessionID") or shell ("shellID") running.
func backgroundLaunch(key, id string) map[string]any {
	state := done("working in the background")
	state["metadata"] = map[string]any{key: id, "status": "running"}
	return state
}

// Child tool calls stream under the call that started the subagent, and the
// saved reply has all of them, nested ones included.
func TestRunTurnV2ShowsAndSavesTheToolCallsOfSubagents(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	failed := map[string]any{"status": "error", "input": map[string]any{}, "error": map[string]any{"message": "no such file"}}
	fake.histories["ses_a"] = []any{assistantWith(
		toolItem("child_read", "read", failed),
		toolItem("child_agent", "subagent", done("nested done")),
		map[string]any{"type": "text", "text": "child text"},
	)}
	fake.histories["ses_a"][0].(map[string]any)["content"].([]any)[1].(map[string]any)["state"].(map[string]any)["metadata"] = map[string]any{"sessionID": "ses_b", "status": "completed"}
	fake.histories["ses_b"] = []any{assistantWith(toolItem("grand_grep", "grep", done("match")))}
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		scriptTurn("", agentLaunch("call_a", "ses_a")...)(f, session, id, body)
		f.emit(of("ses_a",
			ev("session.tool.input.started", map[string]any{"id": "child_read", "name": "read"}),
			ev("session.tool.called", map[string]any{"id": "child_read", "input": map[string]any{}}),
			ev("session.text.delta", map[string]any{"assistantMessageID": "c", "ordinal": 0, "delta": "child text"}))...)
		end := ev("session.execution.succeeded", map[string]any{"sessionID": session})
		f.emit(end)
		f.emit(append(agentReport(session, "ses_a", "completed", "audited"), end)...)
	}
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err != nil {
		t.Fatal(err)
	}
	live := events.named("chat:tool_use")
	if len(live) != 2 || payloadField(t, live[1], "id") != "child_read" || payloadField(t, live[1], "parent_tool_use_id") != "call_a" {
		t.Fatalf("live calls %s", live)
	}
	if len(events.named("chat:tool_block")) != 1 || resp.Content != "" {
		t.Fatalf("a child call or text is part of the reply: %q", resp.Content)
	}

	path := filepath.Join(t.TempDir(), "run.jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendSyntheticReply(path, resp.Content, resp.ContentBlocks, resp.ToolCalls, "", true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	message, err := store.ParseRunToMessage(splitLines(string(data)), &model.RunEntry{})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"call_a": "", "child_read": "call_a", "child_agent": "call_a", "grand_grep": "child_agent"} {
		call, parent := callByID(t, message.ToolCalls, id), ""
		if call.ParentToolUseID != nil {
			parent = *call.ParentToolUseID
		}
		if parent != want {
			t.Fatalf("parent of %s is %q, want %q", id, parent, want)
		}
	}
	read := callByID(t, message.ToolCalls, "child_read")
	if output(read) != "no such file" || read.IsError == nil || message.Content != "" {
		t.Fatalf("saved %+v content %q", read, message.Content)
	}
}

// Interrupts do not cascade: a cancel stops every session and shell of the
// turn, at any depth.
func TestRunTurnV2CancelStopsNestedSessionsAndShells(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		scriptTurn("", append(shellLaunch("call_s", "sh_root"), agentLaunch("call_a", "ses_a")...)...)(f, session, id, body)
		f.emit(of("ses_a", append(shellLaunch("child_s", "sh_child"), agentLaunch("child_a", "ses_b")...)...)...)
		f.emit(ev("session.execution.succeeded", map[string]any{"sessionID": session}))
		time.Sleep(100 * time.Millisecond)
		cancel()
	}
	resp, err := runTurnV2(ctx, rt, fake.opencodeServer(), v2Req(rt))
	if err != nil || !resp.Cancelled {
		t.Fatalf("response %+v err %v", resp, err)
	}
	for _, session := range []string{"ses_1", "ses_a", "ses_b"} {
		if !fake.saw("POST /api/session/" + session + "/interrupt") {
			t.Fatalf("%s not interrupted", session)
		}
	}
	slices.Sort(fake.shellStops)
	if !slices.Equal(fake.shellStops, []string{"sh_child /repo", "sh_root /repo"}) {
		t.Fatalf("shell stops %v", fake.shellStops)
	}
}

// After a restart no event told Jean about nested work: the histories do.
func TestResumeTurnV2CancelStopsWorkFoundInHistory(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.history = []any{
		map[string]any{"id": "msg_i", "type": "idle", "outcome": "succeeded"},
		assistantWith(toolItem("call_a", "subagent", backgroundLaunch("sessionID", "ses_a"))),
		map[string]any{"id": "msg_p", "type": "user"},
	}
	fake.histories["ses_a"] = []any{assistantWith(
		toolItem("child_s", "shell", backgroundLaunch("shellID", "sh_child")),
		toolItem("child_a", "subagent", backgroundLaunch("sessionID", "ses_b")),
	)}
	fake.histories["ses_b"] = []any{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		fake.waitStreams(1)
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	req := v2Req(rt)
	req.ExistingSessionID = "ses_9"
	resp, err := resumeTurnV2(ctx, rt, fake.opencodeServer(), req, model.OpenCodeTurnRef{SessionID: "ses_9", PromptID: "msg_p"})
	if err != nil || !resp.Cancelled {
		t.Fatalf("response %+v err %v", resp, err)
	}
	if !fake.saw("POST /api/session/ses_a/interrupt") || !fake.saw("POST /api/session/ses_b/interrupt") ||
		!slices.Equal(fake.shellStops, []string{"sh_child /repo"}) {
		t.Fatalf("requests %v shells %v", fake.requests, fake.shellStops)
	}
}

// A reconnect must not take work of earlier turns, or an old report of a
// subagent session that was launched again, for the state of this turn.
func TestV2ResyncIgnoresOtherTurnsAndStaleReports(t *testing.T) {
	launch := assistantWith(toolItem("call_old", "shell", backgroundLaunch("shellID", "sh_old")))
	turn := newV2TurnState("ses_root")
	turn.expectDelivery("msg_p")
	turn.resyncBackground([]any{launch})
	if turn.hasRootBackground() {
		t.Fatal("adopted a launch from before the prompt")
	}

	stale := map[string]any{"type": "synthetic", "text": "old", "metadata": map[string]any{"source": "subagent", "childID": "ses_a", "state": "completed"}}
	turn.resyncBackground([]any{
		assistantWith(toolItem("call_2", "subagent", backgroundLaunch("sessionID", "ses_a"))),
		stale,
		assistantWith(toolItem("call_1", "subagent", backgroundLaunch("sessionID", "ses_a"))),
		map[string]any{"id": "msg_p", "type": "user"},
	})
	if !turn.hasRootBackground() {
		t.Fatal("an old report ended the wait for the new launch")
	}
}
