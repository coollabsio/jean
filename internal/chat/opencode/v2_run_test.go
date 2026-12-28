package opencode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
)

func v2Req(rt any) turnRequest {
	return turnRequest{SessionID: "jean-1", WorktreeID: "wt-1", RunID: "run-1", WorkingDir: "/repo", Prompt: "hi", Model: "anthropic/claude", ExecutionMode: "plan"}
}

func payloadField(t *testing.T, raw json.RawMessage, key string) any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m[key]
}

func TestRunTurnV2StreamsATurnToItsEnd(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.onPrompt = scriptTurn("session.execution.succeeded",
		ev("session.reasoning.delta", map[string]any{"assistantMessageID": "a", "ordinal": 0, "delta": "think"}),
		ev("session.tool.input.started", map[string]any{"id": "call_1", "name": "read"}),
		ev("session.tool.called", map[string]any{"id": "call_1", "input": map[string]any{"filePath": "a.txt"}}),
		ev("session.tool.success", map[string]any{"id": "call_1", "content": []any{map[string]any{"type": "text", "text": "data"}}}),
		ev("session.text.delta", map[string]any{"assistantMessageID": "b", "ordinal": 0, "delta": "The plan"}),
		ev("session.step.ended", map[string]any{"tokens": map[string]any{"input": 5, "output": 7}, "cost": 0.25}),
	)
	req := v2Req(rt)
	req.SystemPrompt = "  be brief  "
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cancelled || resp.Content != "The plan" || resp.SessionID != "ses_1" {
		t.Fatalf("response %+v", resp)
	}
	if resp.Usage == nil || resp.Usage.OutputTokens != 7 || resp.Usage.CostUSD == nil || *resp.Usage.CostUSD != 0.25 {
		t.Fatalf("usage %+v", resp.Usage)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "Read" || string(resp.ToolCalls[0].Input) != `{"file_path":"a.txt"}` {
		t.Fatalf("tool calls %+v", resp.ToolCalls)
	}
	// The session was created with the plan agent, model and rules.
	create := fake.got("POST /api/session")[0]
	if create["agent"] != "plan" || create["model"].(map[string]any)["providerID"] != "anthropic" {
		t.Fatalf("create body %v", create)
	}
	if rules := create["permissions"].([]any); rules[0].(map[string]any)["effect"] != "deny" {
		t.Fatalf("rules %v", rules)
	}
	if got := fake.got("PUT /api/experimental/session/ses_1/instructions/entries/jean"); len(got) != 1 || got[0]["value"] != "be brief" {
		t.Fatalf("instructions %v", got)
	}
	if prompt := fake.got("POST /api/session/ses_1/prompt")[0]; prompt["text"] != "hi" || prompt["delivery"] != "steer" {
		t.Fatalf("prompt %v", prompt)
	}
	if chunks := events.named("chat:chunk"); len(chunks) != 1 || string(chunks[0]) != `{"session_id":"jean-1","worktree_id":"wt-1","content":"The plan","run_id":"run-1"}` {
		t.Fatalf("chunks %s", chunks)
	}
	if got := events.named("chat:tool_block"); len(got) != 1 {
		t.Fatalf("tool_block %s", got)
	}
	if got := events.named("chat:tool_result"); len(got) != 1 || string(got[0]) != `{"session_id":"jean-1","worktree_id":"wt-1","tool_use_id":"call_1","output":"data"}` {
		t.Fatalf("tool_result %s", got)
	}
	if done := events.named("chat:done"); len(done) != 1 || string(done[0]) != `{"session_id":"jean-1","worktree_id":"wt-1","waiting_for_plan":true}` {
		t.Fatalf("done %s", done)
	}
	if fake.authBad != 0 {
		t.Fatalf("%d requests without auth", fake.authBad)
	}
}

// A chat turn has no time limit by default (#1017): 0 must not end it.
func TestRunTurnV2WithoutATimeLimitRunsToItsEnd(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	v2TurnTimeout = 0
	fake.onPrompt = scriptTurn("session.execution.succeeded",
		ev("session.text.delta", map[string]any{"assistantMessageID": "b", "ordinal": 0, "delta": "done"}),
	)
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err != nil || resp.Cancelled || resp.Content != "done" {
		t.Fatalf("response %+v err %v", resp, err)
	}
}

func TestRunTurnV2FailedTurnEmitsTheError(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.onPrompt = scriptTurn("session.execution.failed")
	_, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt))
	if err == nil || err.Error() != "Insufficient balance" {
		t.Fatalf("err %v", err)
	}
	if got := events.named("chat:error"); len(got) != 1 || payloadField(t, got[0], "error") != "Insufficient balance" {
		t.Fatalf("errors %s", got)
	}
}

func TestRunTurnV2CancelInterruptsAndKeepsThePartialReply(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	ctx, cancel := context.WithCancel(context.Background())
	fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
		scriptTurn("", ev("session.text.delta", map[string]any{"assistantMessageID": "a", "ordinal": 0, "delta": "partial"}))(f, session, id, body)
		time.Sleep(50 * time.Millisecond)
		cancel()
	}
	resp, err := runTurnV2(ctx, rt, fake.opencodeServer(), v2Req(rt))
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Cancelled || resp.Content != "partial" || resp.Usage != nil {
		t.Fatalf("response %+v", resp)
	}
	if !fake.saw("POST /api/session/ses_1/interrupt") {
		t.Fatal("no interrupt sent")
	}
	if len(events.named("chat:done")) != 0 {
		t.Fatal("chat:done on cancel")
	}
}

func TestRunTurnV2ReusesOrReplacesTheResumedSession(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.onPrompt = scriptTurn("session.execution.succeeded")
	req := v2Req(rt)
	req.ExistingSessionID = "ses_old"
	resp, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), req)
	if err != nil || resp.SessionID != "ses_old" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	if got := fake.got("POST /api/session/ses_old/agent"); len(got) != 1 || got[0]["agent"] != "plan" {
		t.Fatalf("agent %v", got)
	}
	if !fake.saw("PATCH /api/session/ses_old") || !fake.saw("POST /api/session/ses_old/model") {
		t.Fatal("model or rules not set on the resumed session")
	}

	// A 1.x id, or a session deleted on the server: a new session.
	fake.status["POST /api/session/ses_gone/agent"] = 404
	req.ExistingSessionID = "ses_gone"
	resp, err = runTurnV2(context.Background(), rt, fake.opencodeServer(), req)
	if err != nil || resp.SessionID != "ses_1" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
}

func TestRunTurnV2SendsTheSystemPromptInlineWhenInstructionsFail(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.status["PUT /api/experimental/session/ses_1/instructions/entries/jean"] = 404
	fake.onPrompt = scriptTurn("session.execution.succeeded")
	req := v2Req(rt)
	req.SystemPrompt = "rules"
	if _, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), req); err != nil {
		t.Fatal(err)
	}
	if prompt := fake.got("POST /api/session/ses_1/prompt")[0]; prompt["text"] != "rules\n\nhi" {
		t.Fatalf("prompt %v", prompt)
	}
}

func TestRunTurnV2PermissionsAskTheUserUnlessYolo(t *testing.T) {
	asked := ev("permission.asked", map[string]any{"id": "per_1", "action": "shell", "resources": []any{"ls"}})
	delete(asked, "location")

	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.onPrompt = scriptTurn("session.execution.succeeded", asked)
	if _, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), v2Req(rt)); err != nil {
		t.Fatal(err)
	}
	got := events.named("chat:opencode_permission_request")
	want := `{"session_id":"jean-1","worktree_id":"wt-1","request":{"request_id":"per_1","opencode_session_id":"ses_1","permission":"shell","patterns":["ls"],"always":[],"working_dir":"/repo","api_version":"v2"}}`
	if len(got) != 1 || string(got[0]) != want {
		t.Fatalf("permission events %s", got)
	}

	asked = ev("permission.asked", map[string]any{"id": "per_2", "action": "shell"})
	rt, events = newTestRuntime(t)
	fake = newFakeV2(t)
	fake.onPrompt = scriptTurn("session.execution.succeeded", asked)
	req := v2Req(rt)
	req.ExecutionMode = "yolo"
	if _, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), req); err != nil {
		t.Fatal(err)
	}
	if len(events.named("chat:opencode_permission_request")) != 0 {
		t.Fatal("yolo asked the user")
	}
	if reply := fake.got("POST /api/session/ses_1/permission/per_2/reply"); len(reply) != 1 || reply[0]["decision"] != "always" {
		t.Fatalf("reply %v", reply)
	}
}

func TestBuildTurnOfAYoloSessionAsksUntilTheUserSwitchesToYolo(t *testing.T) {
	asked := ev("permission.asked", map[string]any{"id": "per_1", "action": "shell"})
	for _, switched := range []bool{false, true} {
		rt, events := newTestRuntime(t)
		req := v2Req(rt)
		yolo := "yolo"
		if err := store.SaveMetadata(rt, &model.SessionMetadata{ID: req.SessionID, WorktreeID: req.WorktreeID, SelectedExecutionMode: &yolo}); err != nil {
			t.Fatal(err)
		}
		// Left over from an earlier yolo turn.
		registry.SetYoloAutoApprove(req.SessionID, true)
		t.Cleanup(func() { registry.SetYoloAutoApprove(req.SessionID, false) })
		req.ExecutionMode = "build"
		fake := newFakeV2(t)
		useServer(t, fake.opencodeServer())
		run := scriptTurn("session.execution.succeeded", asked)
		fake.onPrompt = func(f *fakeV2, session, id string, body map[string]any) {
			if switched {
				registry.SetYoloAutoApprove(req.SessionID, true)
			}
			run(f, session, id, body)
		}
		if _, err := executeTurn(context.Background(), rt, req); err != nil {
			t.Fatal(err)
		}
		if got := len(events.named("chat:opencode_permission_request")); got == 0 != switched {
			t.Errorf("switched=%v: %d permission requests", switched, got)
		}
	}
}

func TestRunTurnV2RecordsTheTurnForRecovery(t *testing.T) {
	rt, _ := newTestRuntime(t)
	backendName := model.BackendOpencode
	writer, err := store.StartRun(rt, store.StartRunArgs{SessionID: "jean-1", WorktreeID: "wt-1", SessionName: "S", UserMessageID: "u", UserMessage: "hi", Backend: &backendName})
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	fake := newFakeV2(t)
	fake.onPrompt = scriptTurn("session.execution.succeeded")
	req := v2Req(rt)
	req.RunID = writer.RunID()
	if _, err := runTurnV2(context.Background(), rt, fake.opencodeServer(), req); err != nil {
		t.Fatal(err)
	}
	meta, err := store.LoadMetadata(rt, "jean-1")
	if err != nil || meta == nil {
		t.Fatalf("metadata %v", err)
	}
	turn := meta.Runs[len(meta.Runs)-1].OpencodeTurn
	if turn == nil || turn.SessionID != "ses_1" || turn.PromptID != "msg_p1" {
		t.Fatalf("turn %+v", turn)
	}
}

func TestRunTurnV2SteerDeliveredAtTheEndExtendsTheTurn(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	server := fake.opencodeServer()
	steered := make(chan error, 1)
	fake.onPrompt = func(f *fakeV2, session, id string, _ map[string]any) {
		if id != "msg_p1" { // the steer
			scriptTurn("session.execution.succeeded",
				ev("session.text.delta", map[string]any{"assistantMessageID": "b", "ordinal": 0, "delta": "second"}))(f, session, id, nil)
			return
		}
		f.emit(ev("session.inbox.delivered", map[string]any{"sessionID": session, "inboxID": id}),
			ev("session.text.delta", map[string]any{"sessionID": session, "assistantMessageID": "a", "ordinal": 0, "delta": "first"}))
		// The turn registers for steering right after its prompt is queued.
		for v2TakeSteers(session) == nil {
			time.Sleep(time.Millisecond)
		}
		steered <- steerV2(server, session, "more")
	}
	resp, err := runTurnV2(context.Background(), rt, server, v2Req(rt))
	if err != nil {
		t.Fatal(err)
	}
	if err := <-steered; err != nil {
		t.Fatal(err)
	}
	if resp.Content != "first\n\nsecond" {
		t.Fatalf("content %q", resp.Content)
	}
	if err := steerV2(server, "ses_1", "late"); err == nil || err.Error() != "No running OpenCode 2.x turn for session ses_1" {
		t.Fatalf("steer after the turn: %v", err)
	}
}

func TestResumeTurnV2RebuildsTheReplyFromHistory(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.history = mustJSON(t, `[{"id":"msg_idle","type":"idle","outcome":"succeeded"},
		{"id":"msg_a","type":"assistant","content":[{"type":"text","text":"done while closed"}]},
		{"id":"msg_p","type":"user","text":"go"}]`).([]any)
	req := v2Req(rt)
	req.ExistingSessionID = "ses_9"
	resp, err := resumeTurnV2(context.Background(), rt, fake.opencodeServer(), req, model.OpenCodeTurnRef{SessionID: "ses_9", PromptID: "msg_p"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cancelled || resp.Content != "done while closed" || resp.SessionID != "ses_9" {
		t.Fatalf("resp %+v", resp)
	}
	if len(events.named("chat:done")) != 0 {
		t.Fatal("resume emitted chat:done")
	}
}

func TestResumeTurnV2EndsALostTurnAsInterrupted(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.history = mustJSON(t, `[{"id":"msg_a","type":"assistant","content":[{"type":"text","text":"half"}]},{"id":"msg_p","type":"user"}]`).([]any)
	req := v2Req(rt)
	resp, err := resumeTurnV2(context.Background(), rt, fake.opencodeServer(), req, model.OpenCodeTurnRef{SessionID: "ses_9", PromptID: "msg_p"})
	if err != nil {
		t.Fatal(err)
	}
	// Interrupted, not cancelled by Jean: a normal (empty) reply.
	if resp.Cancelled || resp.Content != "" {
		t.Fatalf("resp %+v", resp)
	}
	if !fake.saw("POST /api/experimental/session/ses_9/wait") {
		t.Fatal("no idle probe")
	}
}

func TestResumeTurnV2ResurfacesPendingRequestsAndWaits(t *testing.T) {
	rt, events := newTestRuntime(t)
	fake := newFakeV2(t)
	fake.idle = false
	fake.history = mustJSON(t, `[{"id":"msg_a","type":"assistant","content":[{"type":"tool","id":"call_q","name":"question","state":{"input":{"questions":[]}}}]},{"id":"msg_p","type":"user"}]`).([]any)
	fake.perms = mustJSON(t, `[{"id":"per_1","sessionID":"ses_9","action":"edit"}]`).([]any)
	fake.forms = mustJSON(t, `[{"id":"frm_q","sessionID":"ses_9","metadata":{"kind":"question","tool":{"id":"call_q"}}},{"id":"frm_x","sessionID":"ses_9","metadata":{"kind":"mcp"}}]`).([]any)
	req := v2Req(rt)
	req.ExistingSessionID = "ses_9"
	go func() {
		fake.waitStreams(1)
		for len(events.named("chat:tool_use")) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		fake.emit(ev("session.execution.succeeded", map[string]any{"sessionID": "ses_9"}))
	}()
	resp, err := resumeTurnV2(context.Background(), rt, fake.opencodeServer(), req, model.OpenCodeTurnRef{SessionID: "ses_9", PromptID: "msg_p"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cancelled {
		t.Fatalf("resp %+v", resp)
	}
	if got := events.named("chat:opencode_permission_request"); len(got) != 1 {
		t.Fatalf("permissions %s", got)
	}
	if got := events.named("chat:tool_use"); len(got) != 1 || payloadField(t, got[0], "id") != "call_q" {
		t.Fatalf("tool use %s", got)
	}
	if !fake.saw("DELETE /api/session/ses_9/form/frm_x") || fake.saw("DELETE /api/session/ses_9/form/frm_q") {
		t.Fatal("wrong forms cancelled")
	}
}

func TestOneShotV2AsksForJSONAndDeletesTheSession(t *testing.T) {
	fake := newFakeV2(t)
	fake.onPrompt = scriptTurn("session.execution.succeeded",
		ev("permission.asked", map[string]any{"id": "per_1", "action": "shell"}),
		ev("session.text.delta", map[string]any{"assistantMessageID": "a", "ordinal": 0, "delta": `{"title":"x"}`}))
	text, err := oneShotV2(context.Background(), fake.opencodeServer(), "Name it", "opencode/big-pickle", `{"type":"object"}`, "/repo", "max")
	if err != nil || text != `{"title":"x"}` {
		t.Fatalf("text %q err %v", text, err)
	}
	create := fake.got("POST /api/session")[0]
	if create["agent"] != "plan" || create["model"].(map[string]any)["variant"] != "max" {
		t.Fatalf("create %v", create)
	}
	if rules, _ := create["permissions"].([]any); len(rules) == 0 || jsonOf(t, rules[0]) != `{"action":"*","effect":"deny","resource":"*"}` {
		t.Fatalf("one-shot permissions %v", create["permissions"])
	}
	if prompt := fake.got("POST /api/session/ses_1/prompt")[0]["text"].(string); !strings.Contains(prompt, "Return only the JSON object") {
		t.Fatalf("prompt %q", prompt)
	}
	if reply := fake.got("POST /api/session/ses_1/permission/per_1/reply"); len(reply) != 1 || reply[0]["decision"] != "reject" {
		t.Fatalf("reply %v", reply)
	}
	if !fake.saw("DELETE /api/session/ses_1") {
		t.Fatal("session not deleted")
	}

	fake.onPrompt = scriptTurn("session.execution.succeeded")
	if _, err := oneShotV2(context.Background(), fake.opencodeServer(), "p", "", "", "/repo", ""); err == nil || err.Error() != "Empty response from OpenCode" {
		t.Fatalf("err %v", err)
	}
}

func TestAnswerQuestionV2RepliesToTheToolForm(t *testing.T) {
	fake := newFakeV2(t)
	fake.forms = mustJSON(t, `[{"id":"frm_1","sessionID":"ses_1","metadata":{"tool":{"id":"call_q"}},"fields":[{"key":"q0","type":"multiselect"}]}]`).([]any)
	if err := answerQuestionV2(fake.opencodeServer(), "/repo", "call_q", [][]string{{"A"}}); err != nil {
		t.Fatal(err)
	}
	if got := fake.got("POST /api/session/ses_1/form/frm_1/reply"); len(got) != 1 || jsonOf(t, got[0]) != `{"answer":{"q0":["A"]}}` {
		t.Fatalf("reply %v", got)
	}
	if err := answerQuestionV2(fake.opencodeServer(), "/repo", "call_x", nil); err == nil || err.Error() != "No pending OpenCode question for tool call call_x" {
		t.Fatalf("err %v", err)
	}
}

func TestReplyPermissionV2AndInterruptEscapeIDs(t *testing.T) {
	fake := newFakeV2(t)
	if err := replyPermissionV2(fake.opencodeServer(), "ses_1", "../x", "once", ""); err != nil {
		t.Fatal(err)
	}
	if got := fake.got("POST /api/session/ses_1/permission/..%2Fx/reply"); len(got) != 1 || got[0]["decision"] != "once" || got[0]["message"] != nil {
		t.Fatalf("reply %v", got)
	}
	if err := interruptV2(fake.opencodeServer(), "ses_1"); err != nil || !fake.saw("POST /api/session/ses_1/interrupt") {
		t.Fatalf("interrupt %v", err)
	}
}
