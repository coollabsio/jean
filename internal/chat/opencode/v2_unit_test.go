package opencode

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
)

// Unit tests for the 2.x client, stream, turn, and steer helpers.

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	v, err := parseJSON([]byte(s))
	if err != nil {
		t.Fatalf("bad JSON %s: %v", s, err)
	}
	return v
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	return string(toValue(v))
}

func TestV2ParseResponseUnwrapsTheDataEnvelope(t *testing.T) {
	data, err := parseV2Response(200, `{"data":{"id":"ses_1"}}`)
	if err != nil || jsonOf(t, data) != `{"id":"ses_1"}` {
		t.Fatalf("got %v, %v", data, err)
	}
	if data, err := parseV2Response(204, ""); err != nil || data != nil {
		t.Fatalf("204: got %v, %v", data, err)
	}
}

func TestV2ParseResponseReportsTaggedErrors(t *testing.T) {
	_, err := parseV2Response(404, `{"_tag":"SessionNotFoundError","sessionID":"ses_x","message":"Session not found: ses_x"}`)
	if err == nil || err.Error() != "status=404, SessionNotFoundError: Session not found: ses_x" {
		t.Fatalf("got %v", err)
	}
	if _, err := parseV2Response(405, ""); err == nil || err.Error() != "status=405, " {
		t.Fatalf("got %v", err)
	}
}

func TestV2FilePartsBecomeAttachments(t *testing.T) {
	parts := []map[string]any{
		{"type": "text", "text": "What is in the image?"},
		{"type": "file", "mime": "image/png", "url": "data:image/png;base64,AAAA", "filename": "a.png"},
	}
	got := jsonOf(t, v2PromptBody(parts, "steer"))
	want := `{"delivery":"steer","files":[{"name":"a.png","uri":"data:image/png;base64,AAAA"}],"text":"What is in the image?"}`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	if got := jsonOf(t, v2PromptBody(parts[:1], "queue")); got != `{"delivery":"queue","text":"What is in the image?"}` {
		t.Fatalf("got %s", got)
	}
}

func TestV2SSEDecodesEventsSplitAcrossChunks(t *testing.T) {
	var d v2SSEDecoder
	event := "data: {\"type\":\"session.text.delta\",\"data\":{\"delta\":\"é\"}}\n\n"
	split := strings.Index(event, "é") + 1 // inside the two-byte "é"
	if got := d.push([]byte(event[:split])); len(got) != 0 {
		t.Fatalf("early event: %q", got)
	}
	got := d.push([]byte(event[split:]))
	if want := []string{`{"type":"session.text.delta","data":{"delta":"é"}}`}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestV2SSEJoinsMultiLineDataAndIgnoresOtherFields(t *testing.T) {
	var d v2SSEDecoder
	got := d.push([]byte("event: message\r\nid: 1\r\ndata: a\r\ndata: b\r\n\r\ndata: c\n\n"))
	if want := []string{"a\nb", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestV2ATurnClosesOnlyWithoutPendingSteers(t *testing.T) {
	unregister := v2RegisterTurn("ses_steer_test")
	v2ActiveTurns.Lock()
	v2ActiveTurns.pending["ses_steer_test"] = append(v2ActiveTurns.pending["ses_steer_test"], "msg_s")
	v2ActiveTurns.Unlock()
	if got := v2CloseUnlessSteered("ses_steer_test"); !reflect.DeepEqual(got, []string{"msg_s"}) {
		t.Fatalf("got %v", got)
	}
	v2ActiveTurns.Lock()
	_, open := v2ActiveTurns.pending["ses_steer_test"]
	v2ActiveTurns.Unlock()
	if !open {
		t.Fatal("turn closed with a pending steer")
	}
	if got := v2CloseUnlessSteered("ses_steer_test"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	v2ActiveTurns.Lock()
	_, open = v2ActiveTurns.pending["ses_steer_test"]
	v2ActiveTurns.Unlock()
	if open {
		t.Fatal("turn still registered")
	}
	unregister()
	if got := v2TakeSteers("ses_steer_test"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestV2AnswersFillFieldsByPositionAndType(t *testing.T) {
	// Field shapes recorded from OpenCode 2.3.0.
	form := mustJSON(t, `{"fields":[
		{"key":"q0","type":"string","options":[{"value":"Red"},{"value":"Blue"}],"custom":true},
		{"key":"q1","type":"multiselect","options":[{"value":"A"},{"value":"B"}]},
		{"key":"q2","type":"string"}]}`)
	got := jsonOf(t, v2FormAnswer(form, [][]string{{"Blue"}, {"A", "B"}}))
	if want := `{"q0":"Blue","q1":["A","B"],"q2":""}`; got != want {
		t.Fatalf("got %s", got)
	}
}

func TestV2PermissionRulesUseTheV2Shape(t *testing.T) {
	got := jsonOf(t, v2PermissionRules(permissionRulesForMode("yolo")))
	want := `[{"action":"*","effect":"allow","resource":"*"},{"action":"external_directory","effect":"allow","resource":"*"}]`
	if got != want {
		t.Fatalf("got %s", got)
	}
	if plan := v2PermissionRules(permissionRulesForMode("plan")); plan[0] != (v2PermissionRule{Action: "*", Resource: "*", Effect: "deny"}) {
		t.Fatalf("plan[0] = %+v", plan[0])
	}
}

func TestV2ModelCarriesProviderAndVariant(t *testing.T) {
	got := jsonOf(t, v2Model("opencode/big-pickle", "high"))
	if want := `{"id":"big-pickle","providerID":"opencode","variant":"high"}`; got != want {
		t.Fatalf("got %s", got)
	}
	if v2Model("", "") != nil {
		t.Fatal("model without a name")
	}
}

func TestV2SelectModelUsesOnlyVariantsOfTheModel(t *testing.T) {
	fake := newFakeV2(t)
	fake.models = []any{
		mustJSON(t, `{"id":"flash","providerID":"other","variants":[{"id":"medium"}]}`),
		mustJSON(t, `{"id":"flash","providerID":"opencode","variants":[{"id":"low"},{"id":"high"},{"id":"max"}]}`),
		mustJSON(t, `{"id":"plain","providerID":"opencode","variants":[]}`),
	}
	client := newV2Client(fake.opencodeServer(), 5*time.Second)
	for name, want := range map[string]string{
		"opencode/flash":    `{"id":"flash","providerID":"opencode","variant":"high"}`,
		"opencode/plain":    `{"id":"plain","providerID":"opencode"}`,
		"opencode/unlisted": `{"id":"unlisted","providerID":"opencode","variant":"medium"}`,
	} {
		if got := jsonOf(t, v2SelectModel(client, name, "medium", "/repo")); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
}

// turn tests

func tev(t *testing.T, kind, data string) any {
	t.Helper()
	return mustJSON(t, `{"type":"`+kind+`","location":{"directory":"/repo"},"data":`+data+`}`)
}

func recordedToolTurn(t *testing.T) []any {
	// A tool turn recorded from OpenCode 2.3.0 (ids shortened).
	return []any{
		tev(t, "session.inbox.enqueued", `{"sessionID":"ses_root","inboxID":"msg_p"}`),
		tev(t, "session.execution.started", `{"sessionID":"ses_root"}`),
		tev(t, "session.inbox.delivered", `{"sessionID":"ses_root","inboxID":"msg_p"}`),
		tev(t, "session.reasoning.started", `{"sessionID":"ses_root","assistantMessageID":"msg_a1","ordinal":0}`),
		tev(t, "session.reasoning.delta", `{"sessionID":"ses_root","assistantMessageID":"msg_a1","ordinal":0,"delta":"Read it."}`),
		tev(t, "session.tool.input.started", `{"sessionID":"ses_root","assistantMessageID":"msg_a1","id":"call_1","name":"read"}`),
		tev(t, "session.reasoning.ended", `{"sessionID":"ses_root","assistantMessageID":"msg_a1","ordinal":0,"text":"Read it."}`),
		tev(t, "session.tool.called", `{"sessionID":"ses_root","assistantMessageID":"msg_a1","id":"call_1","input":{"path":"a.txt"}}`),
		tev(t, "session.tool.success", `{"sessionID":"ses_root","assistantMessageID":"msg_a1","id":"call_1","content":[{"type":"text","text":"1: hello"}]}`),
		tev(t, "session.step.ended", `{"sessionID":"ses_root","assistantMessageID":"msg_a1","tokens":{"input":316,"output":14,"reasoning":20,"cache":{"read":4864,"write":0}}}`),
		tev(t, "session.text.started", `{"sessionID":"ses_root","assistantMessageID":"msg_a2","ordinal":0}`),
		tev(t, "session.text.delta", `{"sessionID":"ses_root","assistantMessageID":"msg_a2","ordinal":0,"delta":"hel"}`),
		tev(t, "session.text.ended", `{"sessionID":"ses_root","assistantMessageID":"msg_a2","ordinal":0,"text":"hello"}`),
		tev(t, "session.step.ended", `{"sessionID":"ses_root","assistantMessageID":"msg_a2","tokens":{"input":3636,"output":3,"reasoning":0,"cache":{"read":1792,"write":0}}}`),
		tev(t, "session.execution.succeeded", `{"sessionID":"ses_root"}`),
	}
}

func TestV2BuildsAToolTurnFromRecordedEvents(t *testing.T) {
	turn := newV2TurnState("ses_root")
	turn.expectDelivery("msg_p")
	var emits []v2Emit
	for _, e := range recordedToolTurn(t) {
		emits = append(emits, turn.apply(e)...)
	}
	want := []v2Emit{
		{kind: v2EmitThinking, text: "Read it."},
		{kind: v2EmitToolUse, id: "call_1", name: "Read", input: model.Value(`{"file_path":"a.txt"}`)},
		{kind: v2EmitToolResult, id: "call_1", output: "1: hello"},
		{kind: v2EmitChunk, text: "hel"},
		{kind: v2EmitChunk, text: "lo"},
	}
	if !reflect.DeepEqual(emits, want) {
		t.Fatalf("emits\n got %+v\nwant %+v", emits, want)
	}
	if got := turn.currentOutcome(); got.kind != v2Succeeded {
		t.Fatalf("outcome %+v", got)
	}
	result := turn.finish()
	if result.content != "hello" {
		t.Fatalf("content %q", result.content)
	}
	wantBlocks := []model.ContentBlock{model.ThinkingBlock("Read it."), model.ToolUseBlock("call_1"), model.TextBlock("hello")}
	if !reflect.DeepEqual(result.contentBlocks, wantBlocks) {
		t.Fatalf("blocks %+v", result.contentBlocks)
	}
	if out := result.toolCalls[0].Output; out == nil || *out != "1: hello" {
		t.Fatalf("output %v", out)
	}
	u := result.usage
	if u == nil || u.InputTokens != 3636 || u.OutputTokens != 3 || u.CacheReadInputTokens != 1792 {
		t.Fatalf("usage %+v", u)
	}
}

func TestV2AnEndEventBeforeThePromptIsDeliveredDoesNotEndTheTurn(t *testing.T) {
	turn := newV2TurnState("ses_root")
	turn.expectDelivery("msg_p")
	turn.apply(tev(t, "session.execution.succeeded", `{"sessionID":"ses_root"}`))
	if turn.currentOutcome().known() {
		t.Fatal("ended before delivery")
	}
	turn.apply(tev(t, "session.execution.started", `{"sessionID":"ses_root"}`))
	turn.apply(tev(t, "session.inbox.delivered", `{"sessionID":"ses_root","inboxID":"msg_p"}`))
	if turn.currentOutcome().known() {
		t.Fatal("ended while running")
	}
	turn.apply(tev(t, "session.execution.failed", `{"sessionID":"ses_root","error":{"type":"api","message":"Insufficient balance"}}`))
	if got := turn.currentOutcome(); got != (v2Outcome{kind: v2Failed, error: "Insufficient balance"}) {
		t.Fatalf("outcome %+v", got)
	}
}

func TestV2SubagentPermissionsReachTheTurnButTheirTextDoesNot(t *testing.T) {
	turn := newV2TurnState("ses_root")
	turn.apply(tev(t, "session.created", `{"sessionID":"ses_child","parentID":"ses_root"}`))
	if got := turn.apply(tev(t, "session.text.delta", `{"sessionID":"ses_child","assistantMessageID":"m","ordinal":0,"delta":"child"}`)); len(got) != 0 {
		t.Fatalf("child text emitted: %+v", got)
	}
	asked := turn.apply(tev(t, "permission.asked", `{"id":"per_1","sessionID":"ses_child","action":"shell",
		"resources":["echo hi"],"save":["echo *"],"source":{"type":"tool","messageID":"m","id":"call_9"}}`))
	dir, call := "/repo", "call_9"
	want := []v2Emit{{kind: v2EmitPermissionAsked, request: model.OpenCodePermissionRequest{
		RequestID: "per_1", OpencodeSessionID: "ses_child", Permission: "shell",
		Patterns: []string{"echo hi"}, Always: []string{"echo *"}, ToolCallID: &call, WorkingDir: &dir, APIVersion: "v2",
	}}}
	if !reflect.DeepEqual(asked, want) {
		t.Fatalf("asked\n got %+v\nwant %+v", asked, want)
	}
	if got := turn.apply(tev(t, "permission.asked", `{"id":"per_2","sessionID":"ses_other","action":"shell"}`)); len(got) != 0 {
		t.Fatalf("foreign permission: %+v", got)
	}
}

func TestV2ResyncEndsATurnWhoseEndEventsWereMissed(t *testing.T) {
	turn := newV2TurnState("ses_root")
	turn.expectDelivery("msg_p")
	// Newest first, as returned by GET /api/session/{id}/message.
	turn.resync(mustJSON(t, `[{"id":"msg_a","type":"assistant"},{"id":"msg_p","type":"user","text":"hi"},
		{"id":"msg_i0","type":"idle","outcome":"succeeded"}]`).([]any))
	if turn.currentOutcome().known() {
		t.Fatal("older idle item ended the turn")
	}
	turn.resync(mustJSON(t, `[{"id":"msg_i1","type":"idle","outcome":"failed"},
		{"id":"msg_a","type":"assistant","error":{"type":"api","message":"Insufficient balance"}},
		{"id":"msg_p","type":"user","text":"hi"}]`).([]any))
	if got := turn.currentOutcome(); got != (v2Outcome{kind: v2Failed, error: "Insufficient balance"}) {
		t.Fatalf("outcome %+v", got)
	}
}

func TestV2ASteerDeliveredAfterTheEndExtendsTheTurn(t *testing.T) {
	turn := newV2TurnState("ses_root")
	root := func(kind, extra string) any {
		return tev(t, kind, `{"sessionID":"ses_root"`+extra+`}`)
	}
	turn.expectDelivery("msg_p")
	turn.apply(root("session.execution.started", ""))
	turn.apply(root("session.inbox.delivered", `,"inboxID":"msg_p"`))
	turn.expectDelivery("msg_s")
	turn.apply(root("session.execution.succeeded", ""))
	if turn.currentOutcome().known() {
		t.Fatal("steer not delivered yet")
	}
	turn.apply(root("session.execution.started", ""))
	turn.apply(root("session.inbox.delivered", `,"inboxID":"msg_s"`))
	if turn.currentOutcome().known() {
		t.Fatal("second execution still running")
	}
	turn.apply(root("session.execution.succeeded", ""))
	if turn.currentOutcome().kind != v2Succeeded {
		t.Fatal("turn did not end")
	}
}

func TestV2QuestionFormsAreToldApart(t *testing.T) {
	turn := newV2TurnState("ses_root")
	form := func(kind string) any {
		return tev(t, "form.created", `{"form":{"id":"frm_1","sessionID":"ses_root","metadata":{"kind":"`+kind+`"}}}`)
	}
	if got := turn.apply(form("question")); !reflect.DeepEqual(got, []v2Emit{{kind: v2EmitFormCreated, sessionID: "ses_root", formID: "frm_1", question: true}}) {
		t.Fatalf("got %+v", got)
	}
	if got := turn.apply(form("mcp")); len(got) != 1 || got[0].kind != v2EmitFormCreated || got[0].question {
		t.Fatalf("got %+v", got)
	}
}

func TestV2DeliveryClearsAnEndEventOfAnEarlierExecution(t *testing.T) {
	turn := newV2TurnState("ses_root")
	turn.expectDelivery("msg_p")
	turn.apply(tev(t, "session.execution.succeeded", `{"sessionID":"ses_root"}`))
	turn.apply(tev(t, "session.inbox.delivered", `{"sessionID":"ses_root","inboxID":"msg_p"}`))
	if turn.currentOutcome().known() {
		t.Fatal("earlier end event ended the turn")
	}
}

func TestV2TextEndedReplacesTextWithALostDelta(t *testing.T) {
	turn := newV2TurnState("ses_root")
	part := func(kind, extra string) any {
		return tev(t, kind, `{"sessionID":"ses_root","assistantMessageID":"m","ordinal":0,`+extra+`}`)
	}
	turn.apply(part("session.text.delta", `"delta":"Hel"`))
	// The "lo, wor" delta was lost.
	turn.apply(part("session.text.delta", `"delta":"ld"`))
	turn.apply(part("session.text.ended", `"text":"Hello, world"`))
	if got := turn.finish().content; got != "Hello, world" {
		t.Fatalf("content %q", got)
	}
}

func TestV2FailedToolsCarryTheError(t *testing.T) {
	turn := newV2TurnState("ses_root")
	turn.apply(tev(t, "session.tool.input.started", `{"sessionID":"ses_root","id":"c","name":"shell"}`))
	turn.apply(tev(t, "session.tool.called", `{"sessionID":"ses_root","id":"c","input":{"command":"false"}}`))
	got := turn.apply(tev(t, "session.tool.failed", `{"sessionID":"ses_root","id":"c","error":{"type":"tool","message":"exit 1"}}`))
	if !reflect.DeepEqual(got, []v2Emit{{kind: v2EmitToolResult, id: "c", output: "exit 1"}}) {
		t.Fatalf("got %+v", got)
	}
	result := turn.finish()
	if result.toolCalls[0].Name != "Bash" || result.toolCalls[0].IsError == nil || !*result.toolCalls[0].IsError {
		t.Fatalf("tool call %+v", result.toolCalls[0])
	}
}

func TestV2RebuildsATurnThatRanWhileJeanWasClosed(t *testing.T) {
	// Newest first; item shapes from the OpenCode 2.3.0 API schema.
	history := mustJSON(t, `[
		{"id":"msg_idle","type":"idle","outcome":"succeeded"},
		{"id":"msg_a2","type":"assistant","content":[{"type":"text","text":"done"}],"tokens":{"input":10,"output":2,"cache":{"read":5,"write":0}}},
		{"id":"msg_a1","type":"assistant","content":[
			{"type":"reasoning","text":"look first"},
			{"type":"tool","id":"call_1","name":"read","state":{"status":"completed","input":{"path":"/a.txt"},"content":[{"type":"text","text":"1: hi"}]},"time":{"created":1}},
			{"type":"tool","id":"call_2","name":"shell","state":{"status":"error","input":{"command":"false"},"error":{"message":"exit 1"}},"time":{"created":2}}]},
		{"id":"msg_prompt","type":"user","text":"go"},
		{"id":"msg_old","type":"assistant","content":[{"type":"text","text":"earlier turn"}]}]`).([]any)
	outcome, result, ok := v2TurnFromHistory(history, "msg_prompt")
	if !ok || outcome.kind != v2Succeeded {
		t.Fatalf("outcome %+v ok=%v", outcome, ok)
	}
	if result.content != "done" {
		t.Fatalf("content %q", result.content)
	}
	wantBlocks := []model.ContentBlock{model.ThinkingBlock("look first"), model.ToolUseBlock("call_1"), model.ToolUseBlock("call_2"), model.TextBlock("done")}
	if !reflect.DeepEqual(result.contentBlocks, wantBlocks) {
		t.Fatalf("blocks %+v", result.contentBlocks)
	}
	first, second := result.toolCalls[0], result.toolCalls[1]
	var input map[string]any
	_ = json.Unmarshal(first.Input, &input)
	if *first.Output != "1: hi" || input["file_path"] != "/a.txt" || first.Name != "Read" {
		t.Fatalf("first %+v", first)
	}
	if *second.Output != "exit 1" || second.IsError == nil || !*second.IsError {
		t.Fatalf("second %+v", second)
	}
	if result.usage.InputTokens != 10 {
		t.Fatalf("usage %+v", result.usage)
	}
}

func TestV2ATurnIsRebuiltOnlyAfterTheSessionIsIdle(t *testing.T) {
	running := mustJSON(t, `[{"id":"msg_a1","type":"assistant","content":[{"type":"text","text":"part"}]},{"id":"msg_prompt","type":"user","text":"go"}]`).([]any)
	if _, _, ok := v2TurnFromHistory(running, "msg_prompt"); ok {
		t.Fatal("rebuilt a running turn")
	}
	// An idle item older than the prompt belongs to an earlier turn.
	queued := mustJSON(t, `[{"id":"msg_prompt","type":"user","text":"go"},{"id":"msg_idle","type":"idle","outcome":"succeeded"}]`).([]any)
	if _, _, ok := v2TurnFromHistory(queued, "msg_prompt"); ok {
		t.Fatal("rebuilt a queued turn")
	}
	failed := mustJSON(t, `[{"id":"msg_idle","type":"idle","outcome":"failed"},
		{"id":"msg_a1","type":"assistant","content":[],"error":{"message":"quota"}},
		{"id":"msg_prompt","type":"user","text":"go"}]`).([]any)
	if outcome, _, _ := v2TurnFromHistory(failed, "msg_prompt"); outcome != (v2Outcome{kind: v2Failed, error: "quota"}) {
		t.Fatalf("outcome %+v", outcome)
	}
}

func TestV2ReportsCompactionOfTheRootOnly(t *testing.T) {
	turn := newV2TurnState("ses_root")
	for _, c := range []struct {
		kind, session string
		want          []v2Emit
	}{
		{"started", "ses_root", []v2Emit{{kind: v2EmitCompacting, active: true}}},
		{"ended", "ses_root", []v2Emit{{kind: v2EmitCompacting}}},
		{"failed", "ses_root", []v2Emit{{kind: v2EmitCompacting}}},
		{"started", "ses_sub", nil},
	} {
		got := turn.apply(mustJSON(t, `{"type":"session.compaction.`+c.kind+`","data":{"sessionID":"`+c.session+`","reason":"auto"}}`))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s: %+v", c.kind, c.session, got)
		}
	}
}
