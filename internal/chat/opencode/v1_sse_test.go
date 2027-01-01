package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

func v1TestSubscriberOn(t *testing.T, rt *core.Runtime, opencodeSessionID, workingDir, jeanSessionID string) *v1Subscriber {
	t.Helper()
	sub := newV1Subscriber(context.Background(), rt, jeanSessionID, "wt-"+jeanSessionID, "run-"+jeanSessionID, "")
	unsubscribe := v1Subscribe(opencodeSessionID, workingDir, sub)
	t.Cleanup(unsubscribe)
	return sub
}

func payloads(t *testing.T, log *eventLog, name string) []string {
	t.Helper()
	var out []string
	for _, p := range log.named(name) {
		out = append(out, string(p))
	}
	return out
}

func TestStopAfterStreamedOutputKeepsThePartialReply(t *testing.T) {
	resp := v1CancelledResponseFromSSE("oc-1", []model.ContentBlock{
		model.ThinkingBlock("plan"), model.TextBlock("Partial "), model.ToolUseBlock("call-1"), model.TextBlock("reply"),
	}, []model.ToolCall{{ID: "call-1", Name: "read", Input: model.Value("{}")}})
	if !resp.Cancelled || resp.Content != "Partial reply" || len(resp.ContentBlocks) != 4 || len(resp.ToolCalls) != 1 || resp.SessionID != "oc-1" {
		t.Errorf("got %+v", resp)
	}
	empty := v1CancelledResponseFromSSE("oc-1", nil, nil)
	if empty.Content != "" || len(empty.ContentBlocks) != 0 || !empty.Cancelled {
		t.Errorf("got %+v", empty)
	}
}

func TestTurnStartedGateReturnsFalseForUnknownSessionQuickly(t *testing.T) {
	v1ResetForTest(t)
	start := time.Now()
	if v1WaitTurnStarted("ses_does_not_exist", 120*time.Millisecond) {
		t.Error("an unknown session never starts")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the gate must time out")
	}
	v1MarkSteered("ses_does_not_exist") // a no-op, must not panic
}

func TestTurnStartedGateOpensOnFirstStreamedPart(t *testing.T) {
	v1ResetForTest(t)
	sub := v1TestSubscriber(t, "ses_live", "/tmp/w", "jean-live")
	go func() {
		time.Sleep(60 * time.Millisecond)
		v1ProcessEvent(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_live","partID":"p","field":"text","delta":"x"}}}`)
	}()
	if !v1WaitTurnStarted("ses_live", 3*time.Second) {
		t.Fatal("the turn started")
	}
	v1MarkSteered("ses_live")
	if !sub.steered.Load() {
		t.Error("mark steered sets the flag")
	}
}

func TestResolveSubscriberMapsChildToParentRoot(t *testing.T) {
	sub := newV1Subscriber(context.Background(), nil, "jean-1", "wt-1", "run-1", "")
	subscribers := map[string]v1SubscriberEntry{"ses_parent": {workingDir: "/tmp/project", sub: sub}}
	parents := map[string]string{"ses_child": "ses_parent", "ses_grandchild": "ses_child"}
	root, entry, ok := v1ResolveSubscriber(subscribers, parents, "ses_grandchild")
	if !ok || root != "ses_parent" || entry.sub != sub {
		t.Errorf("got %q %v", root, ok)
	}
	if _, _, ok := v1ResolveSubscriber(subscribers, map[string]string{"ses_orphan": "ses_unsubscribed"}, "ses_orphan"); ok {
		t.Error("a lineage without a subscriber resolves to nothing")
	}
	if _, _, ok := v1ResolveSubscriber(subscribers, nil, "ses_unknown"); ok {
		t.Error("an unknown session resolves to nothing")
	}
	// A cycle must end.
	if _, _, ok := v1ResolveSubscriber(subscribers, map[string]string{"a": "b", "b": "a"}, "a"); ok {
		t.Error("a cycle resolves to nothing")
	}
}

func TestPruneSessionParentDescendantsRemovesFullClosure(t *testing.T) {
	parents := map[string]string{
		"ses_child":                "ses_root",
		"ses_grandchild":           "ses_child",
		"ses_great_grandchild":     "ses_grandchild",
		"ses_other_child":          "ses_root",
		"ses_unrelated_child":      "ses_other_root",
		"ses_unrelated_grandchild": "ses_unrelated_child",
	}
	removed := v1PruneDescendants(parents, "ses_root")
	for _, id := range []string{"ses_root", "ses_child", "ses_grandchild", "ses_great_grandchild", "ses_other_child"} {
		if !removed[id] {
			t.Errorf("%s not reported removed", id)
		}
		if _, ok := parents[id]; ok {
			t.Errorf("%s still in parents", id)
		}
	}
	if parents["ses_unrelated_child"] != "ses_other_root" || parents["ses_unrelated_grandchild"] != "ses_unrelated_child" {
		t.Errorf("unrelated tree changed: %v", parents)
	}
}

func TestUnsubscribePrunesMultiLevelLineageAndDirectories(t *testing.T) {
	v1ResetForTest(t)
	sub := newV1Subscriber(context.Background(), nil, "jean-drop", "wt-drop", "run-drop", "")
	unsubscribe := v1Subscribe("ses_drop_root", "/tmp/root", sub)
	v1RememberParent("ses_child", "ses_drop_root")
	v1RememberParent("ses_grandchild", "ses_child")
	v1RememberParent("ses_keep_child", "ses_keep_root")
	for id, dir := range map[string]string{"ses_drop_root": "/tmp/root", "ses_child": "/tmp/child", "ses_grandchild": "/tmp/grand", "ses_keep_child": "/tmp/keep"} {
		v1RememberDirectory(id, dir)
	}
	unsubscribe()

	if v1LookupSubscriber("ses_drop_root") != nil {
		t.Error("subscriber still registered")
	}
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	if _, ok := v1sse.parents["ses_child"]; ok {
		t.Errorf("parents %v", v1sse.parents)
	}
	if _, ok := v1sse.parents["ses_grandchild"]; ok {
		t.Errorf("parents %v", v1sse.parents)
	}
	if v1sse.parents["ses_keep_child"] != "ses_keep_root" {
		t.Errorf("unrelated lineage removed: %v", v1sse.parents)
	}
	for _, id := range []string{"ses_drop_root", "ses_child", "ses_grandchild"} {
		if _, ok := v1sse.dirs[id]; ok {
			t.Errorf("directory of %s kept", id)
		}
	}
	if v1sse.dirs["ses_keep_child"] != "/tmp/keep" {
		t.Errorf("unrelated directory removed: %v", v1sse.dirs)
	}
}

func TestChildSessionErrorSurfacesOnParentSubscriber(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	sub := v1TestSubscriberOn(t, rt, "ses_parent", "/tmp/wt", "jean-parent")
	v1RememberParent("ses_child", "ses_parent")

	errValue := map[string]any{"name": "APIError", "data": map[string]any{"message": "5-hour usage limit reached."}}
	if !v1SurfaceError("ses_child", errValue) {
		t.Fatal("a child error surfaces on the parent")
	}
	if !sub.forceAborted() {
		t.Error("the parent POST must be force-aborted")
	}
	// A second error while the first is pending does not emit again.
	v1SurfaceError("ses_child", errValue)
	if msg, _ := sub.takeUpstreamError(); msg != "5-hour usage limit reached." {
		t.Errorf("upstream error %q", msg)
	}
	got := payloads(t, log, "chat:error")
	want := `{"session_id":"jean-parent","worktree_id":"wt-jean-parent","error":"5-hour usage limit reached."}`
	if len(got) != 1 || got[0] != want {
		t.Errorf("chat:error %v", got)
	}
}

func TestProcessEventRecordsParentAndSurfacesChildSessionError(t *testing.T) {
	v1ResetForTest(t)
	sub := v1TestSubscriber(t, "ses_root", "/tmp/proj", "jean-2")

	created := `{"directory":"/tmp/child-work","payload":{"type":"session.created","properties":{"sessionID":"ses_sub","info":{"id":"ses_sub","parentID":"ses_root","title":"explore"}}}}`
	if v1ProcessEvent(created) {
		t.Error("session.created emits nothing")
	}
	v1sse.mu.Lock()
	parent := v1sse.parents["ses_sub"]
	v1sse.mu.Unlock()
	if parent != "ses_root" {
		t.Errorf("parent %q", parent)
	}
	if dir, _ := v1LookupDirectory("ses_sub"); dir != "/tmp/child-work" {
		t.Errorf("child directory %q", dir)
	}

	errEvent := `{"directory":"/tmp/child-work","payload":{"type":"session.error","properties":{"sessionID":"ses_sub","error":{"name":"APIError","data":{"message":"provider offline"}}}}}`
	if !v1ProcessEvent(errEvent) {
		t.Error("a child session.error counts as emitted")
	}
	if !sub.forceAborted() {
		t.Error("force abort")
	}
	if msg, _ := sub.takeUpstreamError(); msg != "provider offline" {
		t.Errorf("upstream error %q", msg)
	}
	if dir, _ := v1LookupDirectory("ses_sub"); dir != "/tmp/child-work" {
		t.Errorf("child directory after error %q", dir)
	}
}

func TestProcessEventEmitsBackendRetryForChildRetryStatus(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	v1TestSubscriberOn(t, rt, "ses_root", "/tmp/proj", "jean-3")
	v1RememberParent("ses_sub", "ses_root")

	busy := `{"payload":{"type":"session.status","properties":{"sessionID":"ses_root","status":{"type":"busy"}}}}`
	unknown := `{"payload":{"type":"session.status","properties":{"sessionID":"ses_other","status":{"type":"retry","attempt":1,"message":"x","next":0}}}}`
	if v1ProcessEvent(busy) || v1ProcessEvent(unknown) {
		t.Error("busy and unknown sessions emit nothing")
	}
	if len(log.named("chat:backend_retry")) != 0 {
		t.Fatal("no retry event yet")
	}

	next := time.Now().UnixMilli() + 30_000
	retry := fmt.Sprintf(`{"payload":{"type":"session.status","properties":{"sessionID":"ses_sub","status":{"type":"retry","attempt":2,"message":"Rate limit exceeded","next":%d}}}}`, next)
	if !v1ProcessEvent(retry) {
		t.Error("a retry counts as emitted")
	}
	events := log.named("chat:backend_retry")
	if len(events) != 1 {
		t.Fatalf("events %v", events)
	}
	var event struct {
		SessionID  string `json:"session_id"`
		WorktreeID string `json:"worktree_id"`
		Backend    string `json:"backend"`
		Attempt    uint64 `json:"attempt"`
		DelayMs    uint64 `json:"delay_ms"`
		Reason     string `json:"reason"`
	}
	if err := json.Unmarshal(events[0], &event); err != nil {
		t.Fatal(err)
	}
	if event.SessionID != "jean-3" || event.WorktreeID != "wt-jean-3" || event.Backend != "opencode" || event.Attempt != 2 || event.Reason != "Rate limit exceeded" {
		t.Errorf("event %s", events[0])
	}
	if event.DelayMs < 25_000 || event.DelayMs > 30_000 {
		t.Errorf("delay_ms %d", event.DelayMs)
	}
}

func TestParsePermissionRequestNormalizesV1AndV2(t *testing.T) {
	proj := "/proj"
	v1, _ := parseJSON([]byte(`{"id":"per_1","sessionID":"ses_a","permission":"external_directory","patterns":["/tmp/**"],"always":["/tmp/**"],"metadata":{"filepath":"/tmp/x"},"tool":{"messageID":"msg_1","callID":"call_1"}}`))
	req, ok := v1ParsePermissionRequest("permission.asked", v1, &proj)
	if !ok {
		t.Fatal("v1 parse")
	}
	data, _ := json.Marshal(req)
	want := `{"request_id":"per_1","opencode_session_id":"ses_a","permission":"external_directory","patterns":["/tmp/**"],"always":["/tmp/**"],"metadata":{"filepath":"/tmp/x"},"tool_call_id":"call_1","working_dir":"/proj","api_version":"v1"}`
	if string(data) != want {
		t.Errorf("v1 request %s", data)
	}

	v2, _ := parseJSON([]byte(`{"id":"per_2","sessionID":"ses_b","action":"external_directory","resources":["/var/tmp/*"],"source":{"type":"tool","messageID":"m2","callID":"c2"},"metadata":null}`))
	req, ok = v1ParsePermissionRequest("permission.v2.asked", v2, &proj)
	if !ok {
		t.Fatal("v2 parse")
	}
	data, _ = json.Marshal(req)
	// `save` missing: always falls back to the resources; null metadata is omitted.
	want = `{"request_id":"per_2","opencode_session_id":"ses_b","permission":"external_directory","patterns":["/var/tmp/*"],"always":["/var/tmp/*"],"tool_call_id":"c2","working_dir":"/proj","api_version":"v2"}`
	if string(data) != want {
		t.Errorf("v2 request %s", data)
	}

	missing, _ := parseJSON([]byte(`{"id":"per_3"}`))
	if _, ok := v1ParsePermissionRequest("permission.asked", missing, nil); ok {
		t.Error("a request without sessionID is rejected")
	}
}

func TestProcessEventEmitsPermissionAskedForPrimarySession(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	v1TestSubscriberOn(t, rt, "ses_perm", "/tmp/proj", "jean-perm")

	event := `{"directory":"/tmp/child","payload":{"type":"permission.asked","properties":{"id":"per_x","sessionID":"ses_perm","permission":"external_directory","patterns":["/tmp/**"],"always":["/tmp/**"],"metadata":{},"tool":{"messageID":"m","callID":"c"}}}}`
	if !v1ProcessEvent(event) {
		t.Error("permission.asked counts as emitted")
	}
	got := payloads(t, log, "chat:opencode_permission_request")
	// The event directory (a child's) wins over the subscriber's.
	want := `{"session_id":"jean-perm","worktree_id":"wt-jean-perm","request":{"request_id":"per_x","opencode_session_id":"ses_perm","permission":"external_directory","patterns":["/tmp/**"],"always":["/tmp/**"],"metadata":{},"tool_call_id":"c","working_dir":"/tmp/child","api_version":"v1"}}`
	if len(got) != 1 || got[0] != want {
		t.Errorf("events %v", got)
	}

	replied := `{"payload":{"type":"permission.replied","properties":{"sessionID":"ses_perm","requestID":"per_x","reply":"once"}}}`
	if v1ProcessEvent(replied) {
		t.Error("permission.replied emits no output")
	}
	got = payloads(t, log, "chat:opencode_permission_replied")
	if len(got) != 1 || got[0] != `{"session_id":"jean-perm","worktree_id":"wt-jean-perm","request_id":"per_x","reply":"once"}` {
		t.Errorf("replied %v", got)
	}
}

func TestYoloPermissionAskIsApprovedWithoutAsking(t *testing.T) {
	fake := newV1Fake(t)
	useServer(t, fake.server())
	fake.json("POST /permission/per_y/reply", 200, `true`)
	rt, log := newTestRuntime(t)
	sub := newV1Subscriber(context.Background(), rt, "jean-y", "wt-y", "run-y", "yolo")
	t.Cleanup(v1Subscribe("ses_y", "/tmp/proj", sub))

	v1ProcessEvent(`{"payload":{"type":"permission.asked","properties":{"id":"per_y","sessionID":"ses_y","permission":"bash","patterns":["rm"]}}}`)
	reqs := fake.recorded("POST", "/permission/per_y/reply")
	if len(reqs) != 1 || reqs[0].Body["reply"] != "always" || reqs[0].Dir != "/tmp/proj" {
		t.Errorf("reply %+v", reqs)
	}
	if n := len(log.named("chat:opencode_permission_request")); n != 0 {
		t.Errorf("yolo must not ask the user, got %d requests", n)
	}
}

func TestSSEProviderErrorForceAbortsWithoutLookingLikeACancel(t *testing.T) {
	v1ResetForTest(t)
	sub := v1TestSubscriber(t, "ses_primary", "/tmp/x", "jean-3")
	if !v1ProcessEvent(`{"type":"session.error","properties":{"sessionID":"ses_primary","error":"quota exceeded"}}`) {
		t.Error("session.error counts as emitted")
	}
	if !sub.forceAborted() {
		t.Error("a provider error sets force abort")
	}
	if sub.cancelled() {
		t.Error("a provider error is not a user cancel")
	}
	if msg, _ := sub.takeUpstreamError(); msg != "quota exceeded" {
		t.Errorf("upstream error %q", msg)
	}
	if _, ok := sub.takeUpstreamError(); ok {
		t.Error("take clears the error")
	}
}

func TestMessageUpdatedErrorSurfacesOnlyForAssistant(t *testing.T) {
	v1ResetForTest(t)
	sub := v1TestSubscriber(t, "ses_m", "/tmp/x", "jean-m")
	if v1ProcessEvent(`{"payload":{"type":"message.updated","properties":{"info":{"role":"user","sessionID":"ses_m","error":"nope"}}}}`) {
		t.Error("a user message error is ignored")
	}
	if v1ProcessEvent(`{"payload":{"type":"message.updated","properties":{"info":{"role":"assistant","sessionID":"ses_m","error":null}}}}`) {
		t.Error("a null error has no message")
	}
	if !v1ProcessEvent(`{"payload":{"type":"message.updated","properties":{"info":{"role":"assistant","sessionID":"ses_m","error":{"name":"UnknownError"}}}}}`) {
		t.Error("an assistant error surfaces")
	}
	if msg, _ := sub.takeUpstreamError(); msg != "UnknownError" {
		t.Errorf("message %q", msg)
	}
}

// partEvent is a message.part.updated event for ses_s.
func partEvent(part string) string {
	return `{"payload":{"type":"message.part.updated","properties":{"part":` + part + `}}}`
}

func deltaEvent(partID, field, delta string) string {
	return fmt.Sprintf(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_s","partID":%q,"field":%q,"delta":%q}}}`, partID, field, delta)
}

func TestStreamedPartsEmitOnlyUnseenText(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	sub := v1TestSubscriberOn(t, rt, "ses_s", "/tmp/s", "jean-s")

	// The first snapshot only starts tracking.
	v1ProcessEvent(partEvent(`{"id":"p1","sessionID":"ses_s","type":"text","text":"Hi"}`))
	v1ProcessEvent(deltaEvent("p1", "text", " there"))
	// A snapshot that is already covered emits nothing, a longer one the rest.
	v1ProcessEvent(partEvent(`{"id":"p1","sessionID":"ses_s","type":"text","text":"Hi th"}`))
	v1ProcessEvent(partEvent(`{"id":"p1","sessionID":"ses_s","type":"text","text":"Hi there!"}`))
	// A delta for an untracked part starts a text block.
	v1ProcessEvent(deltaEvent("p2", "text", "new"))
	v1ProcessEvent(partEvent(`{"id":"r1","sessionID":"ses_s","type":"reasoning","text":""}`))
	v1ProcessEvent(deltaEvent("r1", "text", "think"))
	// Parts of other sessions are not routed.
	v1ProcessEvent(`{"payload":{"type":"message.part.updated","properties":{"part":{"id":"x","sessionID":"ses_other","type":"text","text":"no"}}}}`)

	want := []string{
		`{"session_id":"jean-s","worktree_id":"wt-jean-s","content":" there","run_id":"run-jean-s"}`,
		`{"session_id":"jean-s","worktree_id":"wt-jean-s","content":"!","run_id":"run-jean-s"}`,
		`{"session_id":"jean-s","worktree_id":"wt-jean-s","content":"new","run_id":"run-jean-s"}`,
	}
	got := payloads(t, log, "chat:chunk")
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("chunks\n got %v\nwant %v", got, want)
	}
	if got := payloads(t, log, "chat:thinking"); len(got) != 1 || got[0] != `{"session_id":"jean-s","worktree_id":"wt-jean-s","content":"think"}` {
		t.Errorf("thinking %v", got)
	}
	blocks, _ := sub.takeAccumulated()
	wantBlocks := []model.ContentBlock{model.TextBlock("Hi there!"), model.TextBlock("new"), model.ThinkingBlock("think")}
	if fmt.Sprint(blocks) != fmt.Sprint(wantBlocks) {
		t.Errorf("blocks %v", blocks)
	}
	if !sub.streamedAny.Load() || !sub.turnStarted.Load() {
		t.Error("streaming flags")
	}
}

func TestUserMessagePartsAreNotReplyBlocks(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	sub := v1TestSubscriberOn(t, rt, "ses_s", "/tmp/s", "jean-s")

	// OpenCode 1.x sends the user message, then its prompt text part.
	v1ProcessEvent(`{"payload":{"type":"message.updated","properties":{"info":{"id":"msg_u","role":"user","sessionID":"ses_s"}}}}`)
	v1ProcessEvent(partEvent(`{"id":"pu","messageID":"msg_u","sessionID":"ses_s","type":"text","text":"my prompt"}`))
	v1ProcessEvent(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_s","messageID":"msg_u","partID":"pu2","field":"text","delta":"more prompt"}}}`)
	if sub.turnStarted.Load() {
		t.Error("a user part does not start the turn")
	}

	v1ProcessEvent(`{"payload":{"type":"message.updated","properties":{"info":{"id":"msg_a","role":"assistant","sessionID":"ses_s"}}}}`)
	v1ProcessEvent(partEvent(`{"id":"r1","messageID":"msg_a","sessionID":"ses_s","type":"reasoning","text":""}`))
	v1ProcessEvent(deltaEvent("r1", "text", "think"))
	v1ProcessEvent(partEvent(`{"id":"pa","messageID":"msg_a","sessionID":"ses_s","type":"text","text":""}`))
	v1ProcessEvent(deltaEvent("pa", "text", "reply"))

	blocks, _ := sub.takeAccumulated()
	want := []model.ContentBlock{model.ThinkingBlock("think"), model.TextBlock("reply")}
	if fmt.Sprint(blocks) != fmt.Sprint(want) {
		t.Errorf("blocks %v, want %v", blocks, want)
	}
	if got := payloads(t, log, "chat:chunk"); len(got) != 1 {
		t.Errorf("chunks %v", got)
	}
}

func TestUnseenSuffixNeverSplitsACharacter(t *testing.T) {
	if got := v1UnseenSuffix("héllo", 2); got != "" {
		t.Errorf("mid-rune offset gives %q", got)
	}
	if got := v1UnseenSuffix("héllo", 3); got != "llo" {
		t.Errorf("got %q", got)
	}
	if got := v1UnseenSuffix("abc", 5); got != "" {
		t.Errorf("stale offset gives %q", got)
	}
}

func TestStreamedToolPartsEmitUseOnceAndEachNewOutput(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	sub := v1TestSubscriberOn(t, rt, "ses_s", "/tmp/s", "jean-s")

	v1ProcessEvent(partEvent(`{"id":"t1","sessionID":"ses_s","type":"tool","tool":"read","callID":"call-1","state":{"status":"pending","input":{}}}`))
	v1ProcessEvent(partEvent(`{"id":"t1","sessionID":"ses_s","type":"tool","tool":"read","callID":"call-1","state":{"status":"running","input":{"filePath":"/a.go","limit":10}}}`))
	v1ProcessEvent(partEvent(`{"id":"t1","sessionID":"ses_s","type":"tool","tool":"read","callID":"call-1","state":{"status":"running","input":{"filePath":"/a.go","limit":10}}}`))
	v1ProcessEvent(deltaEvent("t1", "state.output", "par"))
	v1ProcessEvent(partEvent(`{"id":"t1","sessionID":"ses_s","type":"tool","tool":"read","callID":"call-1","state":{"status":"completed","input":{"filePath":"/a.go","limit":10},"output":"done"}}`))
	v1ProcessEvent(partEvent(`{"id":"t1","sessionID":"ses_s","type":"tool","tool":"read","callID":"call-1","state":{"status":"completed","input":{"filePath":"/a.go","limit":10},"output":"done"}}`))

	wantUse := []string{
		`{"session_id":"jean-s","worktree_id":"wt-jean-s","id":"call-1","name":"Read","input":{}}`,
		`{"session_id":"jean-s","worktree_id":"wt-jean-s","id":"call-1","name":"Read","input":{"file_path":"/a.go","limit":10}}`,
	}
	if got := payloads(t, log, "chat:tool_use"); fmt.Sprint(got) != fmt.Sprint(wantUse) {
		t.Errorf("tool_use %v", got)
	}
	if got := payloads(t, log, "chat:tool_block"); len(got) != 2 || got[0] != `{"session_id":"jean-s","worktree_id":"wt-jean-s","tool_call_id":"call-1"}` {
		t.Errorf("tool_block %v", got)
	}
	wantResult := []string{
		`{"session_id":"jean-s","worktree_id":"wt-jean-s","tool_use_id":"call-1","output":"par"}`,
		`{"session_id":"jean-s","worktree_id":"wt-jean-s","tool_use_id":"call-1","output":"done"}`,
	}
	if got := payloads(t, log, "chat:tool_result"); fmt.Sprint(got) != fmt.Sprint(wantResult) {
		t.Errorf("tool_result %v", got)
	}
	blocks, calls := sub.takeAccumulated()
	if len(blocks) != 1 || blocks[0] != model.ToolUseBlock("call-1") {
		t.Errorf("blocks %v", blocks)
	}
	if len(calls) != 1 || string(calls[0].Input) != `{"file_path":"/a.go","limit":10}` || calls[0].Output == nil || *calls[0].Output != "done" || calls[0].Name != "Read" {
		t.Errorf("calls %+v", calls)
	}
}

func TestQuestionToolInputIsFetchedFromTheQuestionAPI(t *testing.T) {
	fake := newV1Fake(t)
	useServer(t, fake.server())
	fake.json("GET /question", 200, `[{"id":"que_1","tool":{"callID":"call-q"},"questions":[{"question":"Pick","options":[{"label":"A"}]}]}]`)
	rt, log := newTestRuntime(t)
	v1TestSubscriberOn(t, rt, "ses_s", "/tmp/q", "jean-s")

	v1ProcessEvent(partEvent(`{"id":"t1","sessionID":"ses_s","type":"tool","tool":"question","callID":"call-q","state":{"status":"running","input":0}}`))
	got := payloads(t, log, "chat:tool_use")
	want := `{"session_id":"jean-s","worktree_id":"wt-jean-s","id":"call-q","name":"question","input":{"questions":[{"options":[{"label":"A"}],"question":"Pick"}]}}`
	if len(got) != 1 || got[0] != want {
		t.Errorf("tool_use %v", got)
	}
	if reqs := fake.recorded("GET", "/question"); len(reqs) != 1 || reqs[0].Dir != "/tmp/q" {
		t.Errorf("question requests %+v", reqs)
	}
}

func TestCancelledSubscriberIgnoresParts(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sub := newV1Subscriber(ctx, rt, "jean-c", "wt-c", "run-c", "")
	t.Cleanup(v1Subscribe("ses_s", "/tmp/c", sub))
	if v1ProcessEvent(deltaEvent("p", "text", "late")) {
		t.Error("a cancelled turn emits nothing")
	}
	if len(log.all()) != 0 || sub.turnStarted.Load() {
		t.Error("a cancelled turn records nothing")
	}
}

func TestSessionIdleMarksOnlyThePrimarySession(t *testing.T) {
	v1ResetForTest(t)
	sub := v1TestSubscriber(t, "ses_root", "/tmp/i", "jean-i")
	v1RememberParent("ses_child", "ses_root")
	v1ProcessEvent(`{"payload":{"type":"session.idle","properties":{"sessionID":"ses_child"}}}`)
	if sub.sessionIdle.Load() {
		t.Error("a child going idle does not end the parent")
	}
	v1ProcessEvent(`{"payload":{"type":"session.idle","properties":{"info":{"id":"ses_root"}}}}`)
	if !sub.sessionIdle.Load() {
		t.Error("the primary going idle is recorded")
	}
	// Any streamed part makes the session busy again.
	v1ProcessEvent(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_root","partID":"p","field":"text","delta":"x"}}}`)
	if sub.sessionIdle.Load() {
		t.Error("streaming clears idle")
	}
}

func TestSSEReconnectDelayBacksOff(t *testing.T) {
	want := []time.Duration{250 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second}
	for n, w := range want {
		if got := v1SSEReconnectDelay(n); got != w {
			t.Errorf("delay(%d) = %v, want %v", n, got, w)
		}
	}
}

func TestListenerStreamsEventsAndStopsWithoutSubscribers(t *testing.T) {
	fake := newV1Fake(t)
	rt, log := newTestRuntime(t)
	dir := t.TempDir()
	sub := newV1Subscriber(context.Background(), rt, "jean-l", "wt-l", "run-l", "")
	unsubscribe := v1Subscribe("ses_s", dir, sub)
	v1EnsureListener(fake.srv.URL, dir)
	if !v1WaitForSSEConnection(context.Background(), 3*time.Second, dir) {
		t.Fatal("listener did not connect")
	}
	fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_s","partID":"p","field":"text","delta":"streamed"}}}`)
	// One event over two data lines with CRLF endings, written in pieces
	// that split a character.
	fake.sendRaw("data:{\"payload\":{\"type\":\"message.part.delta\",\r\n")
	fake.sendRaw("data: \"properties\":{\"sessionID\":\"ses_s\",\"partID\":\"p\",\"field\":\"text\",\"delta\":\"d\xc3")
	fake.sendRaw("\xa9lta\"}}}\r\n\r\n")
	waitFor(t, "chunks", func() bool { return len(log.named("chat:chunk")) == 2 })
	chunks := payloads(t, log, "chat:chunk")
	if chunks[1] != `{"session_id":"jean-l","worktree_id":"wt-l","content":"délta","run_id":"run-l"}` {
		t.Errorf("chunks %v", chunks)
	}

	unsubscribe()
	done := make(chan struct{})
	go func() { v1sse.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("listener kept running without subscribers")
	}
	if v1SSEConnected(dir) {
		t.Error("a stopped listener is not connected")
	}
}

func TestListenerCoolsDownAfterShortLivedStreams(t *testing.T) {
	fake := newV1Fake(t)
	// A stream that closes at once with no events.
	fake.handle("GET /event", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
	})
	dir := t.TempDir()
	sub := newV1Subscriber(context.Background(), nil, "jean-cd", "wt", "run", "")
	t.Cleanup(v1Subscribe("ses_cd", dir, sub))
	v1EnsureListener(fake.srv.URL, dir)
	waitFor(t, "cooldown", func() bool {
		v1sse.mu.Lock()
		defer v1sse.mu.Unlock()
		st := v1sse.listeners[dir]
		return !st.running && st.inCooldownLocked()
	})
	// In cooldown no listener starts; the POST response is used.
	v1EnsureListener(fake.srv.URL, dir)
	v1sse.mu.Lock()
	running := v1sse.listeners[dir].running
	v1sse.mu.Unlock()
	if running {
		t.Error("a listener in cooldown must not restart")
	}
}

// The steered-run idle wait has no time limit (#1017). Without the
// session.idle event it ends when the server reports the session idle, or
// when the server stays unreachable.
func TestSteeredIdleWaitEndsOnServerStatusOrLostServer(t *testing.T) {
	prevPoll, prevFail := v1IdlePollInterval, v1IdlePollFailLimit
	v1IdlePollInterval, v1IdlePollFailLimit = 20*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { v1IdlePollInterval, v1IdlePollFailLimit = prevPoll, prevFail })

	fake := newV1Fake(t)
	var busy atomic.Bool
	busy.Store(true)
	fake.handle("GET /session/status", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("directory") != "/tmp/w" {
			t.Errorf("directory %q", r.URL.RawQuery)
		}
		body := `{"ses_other":{"type":"busy"}}`
		if busy.Load() {
			body = `{"ses_1":{"type":"busy"},"ses_other":{"type":"busy"}}`
		}
		fmt.Fprint(w, body)
	})
	sub := newV1Subscriber(context.Background(), nil, "jean-1", "wt-1", "run-1", "")
	go func() { time.Sleep(150 * time.Millisecond); busy.Store(false) }()
	start := time.Now()
	v1WaitForSessionIdle(sub, fake.srv.URL, "/tmp/w", "ses_1")
	if d := time.Since(start); d < 150*time.Millisecond {
		t.Fatalf("returned while busy after %v", d)
	}

	fake.srv.Close()
	start = time.Now()
	v1WaitForSessionIdle(sub, fake.srv.URL, "/tmp/w", "ses_1")
	if d := time.Since(start); d < 300*time.Millisecond || d > 3*time.Second {
		t.Fatalf("unreachable server: returned after %v", d)
	}
}

func TestProcessEventReportsCompaction(t *testing.T) {
	v1ResetForTest(t)
	rt, log := newTestRuntime(t)
	v1TestSubscriberOn(t, rt, "ses_root", "/tmp/proj", "jean-4")

	v1ProcessEvent(`{"payload":{"type":"message.updated","properties":{"info":{"id":"msg_u","role":"user","sessionID":"ses_root"}}}}`)
	part := `{"payload":{"type":"message.part.updated","properties":{"part":{"id":"prt_c","messageID":"msg_u","sessionID":"ses_root","type":"compaction","auto":true}}}}`
	v1ProcessEvent(part)
	v1ProcessEvent(part)
	v1ProcessEvent(`{"payload":{"type":"session.compacted","properties":{"sessionID":"ses_other"}}}`)
	if got := log.named("chat:compacting"); len(got) != 1 || !strings.Contains(string(got[0]), `"active":true`) {
		t.Fatalf("start %s", got)
	}
	v1ProcessEvent(`{"payload":{"type":"session.compacted","properties":{"sessionID":"ses_root"}}}`)
	if got := log.named("chat:compacting"); len(got) != 2 || !strings.Contains(string(got[1]), `"active":false`) {
		t.Fatalf("end %s", got)
	}
}
