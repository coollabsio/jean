package opencode

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

func rulesJSON(mode string) any {
	v, _ := parseJSON(toValue(permissionRulesForMode(mode)))
	return v
}

func TestPermissionPolicyRequiresConfirmationFromTheServer(t *testing.T) {
	rules := permissionRulesForMode("supervised")
	if err := v1VerifyPermissionRulesApplied(map[string]any{"permission": rulesJSON("supervised")}, rules); err != nil {
		t.Errorf("echoed rules: %v", err)
	}
	// Older servers ignore `permission`; HTTP success alone must not pass.
	for _, resp := range []any{
		map[string]any{"id": "legacy-session"},
		map[string]any{"permission": nil},
		map[string]any{"permission": rulesJSON("yolo")},
	} {
		if err := v1VerifyPermissionRulesApplied(resp, rules); err == nil {
			t.Errorf("%v passed", resp)
		}
	}
}

func TestPermissionPolicyAcceptsRulesMergedOntoResumedSession(t *testing.T) {
	previous, _ := rulesJSON("yolo").([]any)
	requested, _ := rulesJSON("plan").([]any)
	rules := permissionRulesForMode("plan")
	merged := append(append([]any{}, previous...), requested...)
	if err := v1VerifyPermissionRulesApplied(map[string]any{"permission": merged}, rules); err != nil {
		t.Errorf("merged: %v", err)
	}
	// An unchanged older ruleset means the PATCH was ignored.
	ignored := append(append([]any{}, requested...), previous...)
	err := v1VerifyPermissionRulesApplied(map[string]any{"permission": ignored}, rules)
	if err == nil || err.Error() != "OpenCode returned permission rules that do not end with the requested policy. Update OpenCode before using this permission policy." {
		t.Errorf("ignored: %v", err)
	}
}

func TestExtractErrorMessage(t *testing.T) {
	cases := []struct {
		name, body, want string
		ok               bool
	}{
		{"credits message from the response body",
			`{"info":{"error":{"name":"APIError","data":{"message":"Insufficient balance. Manage your billing here: ...","responseBody":"{\"type\":\"error\",\"error\":{\"type\":\"CreditsError\",\"message\":\"Insufficient balance.\"}}"}}},"parts":[]}`,
			"Insufficient balance.", true},
		{"data message", `{"info":{"error":{"name":"ContextOverflowError","data":{"message":"Session too large to compact"}}},"parts":[]}`,
			"Session too large to compact", true},
		{"top-level message of custom providers", `{"info":{"error":{"name":"UnknownError","message":"Connection refused to http://127.0.0.1:11434"}},"parts":[]}`,
			"Connection refused to http://127.0.0.1:11434", true},
		{"plain response body", `{"info":{"error":{"name":"APIError","data":{"message":"request failed","responseBody":"model 'foo' not found","isRetryable":false}}}}`,
			"model 'foo' not found", true},
		{"name only", `{"info":{"error":{"name":"MessageAbortedError","data":{"message":"  "}}}}`, "MessageAbortedError", true},
		{"no error", `{"info":{},"parts":[{"type":"text","text":"hello"}]}`, "", false},
	}
	for _, c := range cases {
		body, err := parseJSON([]byte(c.body))
		if err != nil {
			t.Fatal(err)
		}
		got, ok := v1ExtractErrorMessage(body)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q %v", c.name, got, ok)
		}
	}
	if got, ok := v1FormatErrorObject("  provider offline "); got != "provider offline" || !ok {
		t.Errorf("string error %q", got)
	}
}

func TestResolveSelectedModelPreservesExplicitProviderWithoutCatalogLookup(t *testing.T) {
	provider, m, err := v1ResolveSelectedModel(context.Background(), time.Second, "http://127.0.0.1:1", "", "custom/gpt-4")
	if err != nil || provider != "custom" || m != "gpt-4" {
		t.Errorf("got %q %q %v", provider, m, err)
	}
}

func TestResolveSelectedModelUsesTheCatalog(t *testing.T) {
	fake := newV1Fake(t)
	fake.json("GET /provider", 200, `{"connected":["openai"],"all":[
		{"id":"zen","models":{"big-pickle":{},"alpha":{}}},
		{"id":"openai","models":{"gpt-5":{},"gpt-4.1":{}}}]}`)
	ctx := context.Background()
	// A bare id is looked up; connected providers first.
	if p, m, err := v1ResolveSelectedModel(ctx, time.Second, fake.srv.URL, "/w", " big-pickle "); err != nil || p != "zen" || m != "big-pickle" {
		t.Errorf("bare id: %q %q %v", p, m, err)
	}
	// No model: the first model (smallest key) of the first connected provider.
	if p, m, err := v1ResolveSelectedModel(ctx, time.Second, fake.srv.URL, "/w", ""); err != nil || p != "openai" || m != "gpt-4.1" {
		t.Errorf("default: %q %q %v", p, m, err)
	}
	if reqs := fake.recorded("GET", "/provider"); len(reqs) != 2 || reqs[0].Dir != "/w" {
		t.Errorf("requests %+v", reqs)
	}

	fake.json("GET /provider", 200, `{"connected":[],"all":[{"id":"x","models":{}}]}`)
	if _, _, err := v1ResolveSelectedModel(ctx, time.Second, fake.srv.URL, "/w", "nope"); err == nil || err.Error() != "No OpenCode models available. Authenticate a provider first." {
		t.Errorf("empty catalog: %v", err)
	}
	fake.json("GET /provider", 503, `down`)
	if _, _, err := v1ResolveSelectedModel(ctx, time.Second, fake.srv.URL, "/w", ""); err == nil || err.Error() != "OpenCode provider query failed: status=503 Service Unavailable, body=down" {
		t.Errorf("failed query: %v", err)
	}
}

func TestPostMessageTimesOutOnceWithoutRetry(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var hits atomic.Int32
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			defer conn.Close() // never answer
		}
	}()
	_, stopped, err := v1PostMessageCancellable(context.Background(), make(chan struct{}),
		"http://"+listener.Addr().String()+"/session/ses_test/message", "/tmp", map[string]any{"parts": []any{}},
		"jean-test", "ses_test", 300*time.Millisecond)
	if err == nil || stopped || !strings.HasPrefix(err.Error(), "Failed to send OpenCode message: ") {
		t.Fatalf("expected a timeout error, got %v %v", stopped, err)
	}
	time.Sleep(400 * time.Millisecond)
	if n := hits.Load(); n != 1 {
		t.Errorf("a timed-out message POST must be sent once, got %d", n)
	}
}

// A chat turn POST has no time limit (#1017): timeout 0 must wait for the
// reply, not end at once.
func TestPostMessageWithoutATimeLimitWaitsForTheReply(t *testing.T) {
	fake := newV1Fake(t)
	fake.handle("POST /session/s/message", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	result, stopped, err := v1PostMessageCancellable(context.Background(), make(chan struct{}),
		fake.srv.URL+"/session/s/message", "/tmp", map[string]any{}, "j", "s", 0)
	if err != nil || stopped || result.status != http.StatusOK || string(result.body) != `{"ok":true}` {
		t.Fatalf("result %+v stopped=%v err=%v", result, stopped, err)
	}
}

func TestPostMessageStopsAtOnceOnCancelOrForceAbort(t *testing.T) {
	block := make(chan struct{})
	srv := newBlockingServer(t, block)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	aborted := make(chan struct{})
	close(aborted)
	for name, c := range map[string]struct {
		ctx   context.Context
		force chan struct{}
	}{"cancel": {cancelled, make(chan struct{})}, "force abort": {context.Background(), aborted}} {
		start := time.Now()
		_, stopped, err := v1PostMessageCancellable(c.ctx, c.force, srv+"/session/s/message", "/tmp", map[string]any{}, "j", "s", time.Minute)
		if !stopped || err != nil || time.Since(start) > 200*time.Millisecond {
			t.Errorf("%s: stopped=%v err=%v after %v", name, stopped, err, time.Since(start))
		}
	}

	// A stop while the request is in flight ends the wait too.
	ctx, cancelLater := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancelLater() }()
	_, stopped, err := v1PostMessageCancellable(ctx, make(chan struct{}), srv+"/session/s/message", "/tmp", map[string]any{}, "j", "s", time.Minute)
	if !stopped || err != nil {
		t.Errorf("in flight: stopped=%v err=%v", stopped, err)
	}
	close(block)
}

func newBlockingServer(t *testing.T, block chan struct{}) string {
	t.Helper()
	fake := newV1Fake(t)
	fake.handle("POST /session/s/message", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	})
	return fake.srv.URL
}

// turnFake is a fake server set up for a turn on ses_1.
func turnFake(t *testing.T) (*v1Fake, *core.Runtime, *eventLog) {
	t.Helper()
	fake := newV1Fake(t)
	useServer(t, fake.server())
	fake.json("POST /session", 200, `{"id":"ses_1"}`)
	fake.handle("PATCH /session/ses_1", func(w http.ResponseWriter, r *http.Request) {
		// Echo the rules after an older ruleset, as a resumed session does.
		reqs := fake.recorded("PATCH", "/session/ses_1")
		body := reqs[len(reqs)-1].Body
		w.Header().Set("Content-Type", "application/json")
		data := toValue(map[string]any{"id": "ses_1", "permission": append(rulesAny("yolo"), body["permission"].([]any)...)})
		w.Write(data)
	})
	fake.json("POST /session/ses_1/abort", 200, `true`)
	rt, log := newTestRuntime(t)
	return fake, rt, log
}

func rulesAny(mode string) []any {
	v, _ := rulesJSON(mode).([]any)
	return v
}

func turnRequestFor(t *testing.T, mode string) turnRequest {
	return turnRequest{
		SessionID: "jean-1", WorktreeID: "wt-1", RunID: "run-1", WorkingDir: t.TempDir(),
		Model: "anthropic/claude-sonnet-4-6", ExecutionMode: mode, ReasoningEffort: "xhigh",
		Prompt: "Fix the bug", SystemPrompt: "  Be brief  ",
	}
}

func TestRunTurnStreamsOverSSEAndPrefersTheRicherSSEBlocks(t *testing.T) {
	fake, rt, log := turnFake(t)
	fake.handle("POST /session/ses_1/message", func(w http.ResponseWriter, r *http.Request) {
		for _, e := range []string{
			`{"payload":{"type":"message.part.updated","properties":{"part":{"id":"r1","sessionID":"ses_1","type":"reasoning","text":""}}}}`,
			`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"r1","field":"text","delta":"Thinking"}}}`,
			`{"payload":{"type":"message.part.updated","properties":{"part":{"id":"t1","sessionID":"ses_1","type":"tool","tool":"bash","callID":"call-1","state":{"status":"completed","input":{"command":"ls"},"output":"a.go"}}}}}`,
			`{"payload":{"type":"message.part.updated","properties":{"part":{"id":"p1","sessionID":"ses_1","type":"text","text":""}}}}`,
			`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p1","field":"text","delta":"Fixed"}}}`,
		} {
			fake.send(e)
		}
		waitFor(t, "streamed chunk", func() bool { return len(log.named("chat:chunk")) == 1 })
		io.WriteString(w, `{"info":{},"parts":[
			{"type":"text","text":"Fix the bug"},
			{"type":"tool","tool":"bash","callID":"call-1","state":{"status":"completed","input":{"command":"ls"},"output":"a.go"}},
			{"type":"text","text":"Fixed"},
			{"type":"step-finish","tokens":{"input":100,"output":20,"cache":{"read":5,"write":7}},"cost":0.25}]}`)
	})

	resp, err := runTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cancelled || resp.SessionID != "ses_1" || resp.Content != "Fixed" {
		t.Errorf("response %+v", resp)
	}
	wantBlocks := []model.ContentBlock{model.ThinkingBlock("Thinking"), model.ToolUseBlock("call-1"), model.TextBlock("Fixed")}
	if fmt.Sprint(resp.ContentBlocks) != fmt.Sprint(wantBlocks) {
		t.Errorf("blocks %v", resp.ContentBlocks)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "Bash" || *resp.ToolCalls[0].Output != "a.go" {
		t.Errorf("tool calls %+v", resp.ToolCalls)
	}
	if resp.Usage == nil || resp.Usage.InputTokens != 100 || resp.Usage.OutputTokens != 20 || resp.Usage.CacheReadInputTokens != 5 ||
		resp.Usage.CacheCreationInputTokens != 7 || resp.Usage.CostUSD == nil || *resp.Usage.CostUSD != 0.25 {
		t.Errorf("usage %+v", resp.Usage)
	}

	// SSE streamed the turn, so the POST response emits nothing again.
	if got := payloads(t, log, "chat:chunk"); len(got) != 1 || got[0] != `{"session_id":"jean-1","worktree_id":"wt-1","content":"Fixed","run_id":"run-1"}` {
		t.Errorf("chunks %v", got)
	}
	if got := payloads(t, log, "chat:done"); len(got) != 1 || got[0] != `{"session_id":"jean-1","worktree_id":"wt-1","waiting_for_plan":false}` {
		t.Errorf("done %v", got)
	}

	msg := fake.recorded("POST", "/session/ses_1/message")[0]
	if msg.Body["agent"] != "build" || msg.Body["variant"] != "max" || msg.Body["system"] != "Be brief" {
		t.Errorf("message payload %v", msg.Body)
	}
	if m := msg.Body["model"].(map[string]any); m["providerID"] != "anthropic" || m["modelID"] != "claude-sonnet-4-6" {
		t.Errorf("model %v", m)
	}
	if created := fake.recorded("POST", "/session")[0]; created.Body["title"] != "Jean jean-1" {
		t.Errorf("create %v", created.Body)
	}
	if v1LookupSubscriber("ses_1") != nil {
		t.Error("the turn unsubscribes when it ends")
	}
}

func TestRunTurnReplaysThePostResponseWithoutSSE(t *testing.T) {
	fake, rt, log := turnFake(t)
	fake.eventStatus = http.StatusNotFound
	prev := v1SSEConnectWait
	v1SSEConnectWait = 100 * time.Millisecond
	t.Cleanup(func() { v1SSEConnectWait = prev })
	fake.json("POST /session/ses_1/message", 200, `{"info":{},"parts":[
		{"type":"text","text":"  Fix the bug "},
		{"type":"reasoning","text":"plan it"},
		{"type":"reasoning","text":" more"},
		{"type":"tool","tool":"write","id":"part-9","state":{"status":"error","input":{"filePath":"/x"},"error":"denied"}},
		{"type":"text","text":"Plan ready"},
		{"type":"text","text":"Step 2"}]}`)

	req := turnRequestFor(t, "plan")
	req.ExistingSessionID = "ses_1"
	resp, err := runTurnV1(context.Background(), rt, fake.server(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.recorded("POST", "/session")) != 0 {
		t.Error("an existing session is reused")
	}
	if resp.Content != "Plan ready\n\nStep 2" {
		t.Errorf("content %q", resp.Content)
	}
	wantBlocks := []model.ContentBlock{model.ThinkingBlock("plan it more"), model.ToolUseBlock("part-9"), model.TextBlock("Plan ready"), model.TextBlock("Step 2")}
	if fmt.Sprint(resp.ContentBlocks) != fmt.Sprint(wantBlocks) {
		t.Errorf("blocks %v", resp.ContentBlocks)
	}
	if got := payloads(t, log, "chat:chunk"); len(got) != 2 {
		t.Errorf("chunks %v", got)
	}
	if got := payloads(t, log, "chat:thinking"); len(got) != 2 {
		t.Errorf("thinking %v", got)
	}
	if got := payloads(t, log, "chat:tool_use"); len(got) != 1 || got[0] != `{"session_id":"jean-1","worktree_id":"wt-1","id":"part-9","name":"Write","input":{"file_path":"/x"}}` {
		t.Errorf("tool_use %v", got)
	}
	if got := payloads(t, log, "chat:tool_result"); len(got) != 1 || got[0] != `{"session_id":"jean-1","worktree_id":"wt-1","tool_use_id":"part-9","output":"denied"}` {
		t.Errorf("tool_result %v", got)
	}
	if got := payloads(t, log, "chat:done"); len(got) != 1 || got[0] != `{"session_id":"jean-1","worktree_id":"wt-1","waiting_for_plan":true}` {
		t.Errorf("done %v", got)
	}
	patch := fake.recorded("PATCH", "/session/ses_1")[0]
	if !v1JSONEqual(patch.Body["permission"], rulesJSON("plan")) || patch.Dir != req.WorkingDir {
		t.Errorf("patch %+v", patch)
	}
	if msg := fake.recorded("POST", "/session/ses_1/message")[0]; msg.Body["agent"] != "plan" {
		t.Errorf("agent %v", msg.Body["agent"])
	}
}

func TestRunTurnCancelKeepsStreamedOutputAndAbortsTheSession(t *testing.T) {
	fake, rt, log := turnFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	fake.handle("POST /session/ses_1/message", func(w http.ResponseWriter, r *http.Request) {
		fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p1","field":"text","delta":"Partial"}}}`)
		waitFor(t, "chunk", func() bool { return len(log.named("chat:chunk")) == 1 })
		cancel()
		<-r.Context().Done()
	})

	resp, err := runTurnV1(ctx, rt, fake.server(), turnRequestFor(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Cancelled || resp.Content != "Partial" || resp.SessionID != "ses_1" {
		t.Errorf("response %+v", resp)
	}
	waitFor(t, "abort", func() bool { return len(fake.recorded("POST", "/session/ses_1/abort")) == 1 })
	if len(log.named("chat:done")) != 0 {
		t.Error("a cancelled turn sends no chat:done")
	}
}

func TestRunTurnFailsWithTheProviderErrorSeenOnSSE(t *testing.T) {
	fake, rt, log := turnFake(t)
	fake.handle("POST /session/ses_1/message", func(w http.ResponseWriter, r *http.Request) {
		fake.send(`{"payload":{"type":"session.error","properties":{"sessionID":"ses_1","error":{"name":"APIError","data":{"message":"provider offline"}}}}}`)
		<-r.Context().Done()
	})
	_, err := runTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"))
	if err == nil || err.Error() != "provider offline" {
		t.Fatalf("err %v", err)
	}
	if got := payloads(t, log, "chat:error"); len(got) != 1 || got[0] != `{"session_id":"jean-1","worktree_id":"wt-1","error":"provider offline"}` {
		t.Errorf("chat:error %v", got)
	}
}

func TestRunTurnErrors(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(f *v1Fake)
		want    string
		emitted bool
	}{
		{"message status", func(f *v1Fake) { f.json("POST /session/ses_1/message", 500, `boom`) },
			"OpenCode message failed: status=500 Internal Server Error, body=boom", true},
		{"info.error in a 200", func(f *v1Fake) {
			f.json("POST /session/ses_1/message", 200, `{"info":{"error":{"name":"APIError","data":{"message":"Insufficient balance"}}},"parts":[]}`)
		}, "Insufficient balance", true},
		{"unparsable body", func(f *v1Fake) { f.json("POST /session/ses_1/message", 200, `{`) },
			"Failed to parse OpenCode message response: unexpected EOF", false},
		{"ignored permissions", func(f *v1Fake) { f.json("PATCH /session/ses_1", 200, `{"id":"ses_1"}`) },
			"OpenCode did not confirm the requested permission rules. Update OpenCode before using this permission policy.", false},
		{"permission status", func(f *v1Fake) { f.json("PATCH /session/ses_1", 400, `bad`) },
			"OpenCode permission policy was not applied: status=400 Bad Request, body=bad", false},
		{"session create", func(f *v1Fake) { f.json("POST /session", 500, `nope`) },
			"OpenCode session create failed: status=500 Internal Server Error, body=nope", false},
		{"session id", func(f *v1Fake) { f.json("POST /session", 200, `{}`) },
			"OpenCode session create response missing id", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake, rt, log := turnFake(t)
			fake.eventStatus = http.StatusNotFound
			prev := v1SSEConnectWait
			v1SSEConnectWait = 50 * time.Millisecond
			t.Cleanup(func() { v1SSEConnectWait = prev })
			c.setup(fake)
			_, err := runTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"))
			if err == nil || err.Error() != c.want {
				t.Fatalf("err %v, want %s", err, c.want)
			}
			if got := len(log.named("chat:error")); (got == 1) != c.emitted {
				t.Errorf("chat:error count %d", got)
			}
		})
	}
}

func TestRunTurnCancelledBeforeTheMessageSendsNothing(t *testing.T) {
	fake, rt, _ := turnFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	resp, err := runTurnV1(ctx, rt, fake.server(), turnRequestFor(t, "yolo"))
	if err != nil || !resp.Cancelled || resp.SessionID != "ses_1" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	if len(fake.recorded("POST", "/session/ses_1/message")) != 0 {
		t.Error("no message after a cancel")
	}
}

func TestSteeredTurnWaitsForSessionIdle(t *testing.T) {
	fake, rt, log := turnFake(t)
	fake.json("POST /session/ses_1/prompt_async", 204, ``)
	fake.handle("POST /session/ses_1/message", func(w http.ResponseWriter, r *http.Request) {
		fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p1","field":"text","delta":"First"}}}`)
		if err := steerV1(fake.server(), "jean-1", "ses_1", "/w", "also this"); err != nil {
			t.Errorf("steer: %v", err)
		}
		io.WriteString(w, `{"info":{},"parts":[{"type":"text","text":"First"}]}`)
		// The steered prompt streams after the original POST returned.
		go func() {
			time.Sleep(300 * time.Millisecond)
			fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p2","field":"text","delta":"Second"}}}`)
			waitFor(t, "second chunk", func() bool { return len(log.named("chat:chunk")) == 2 })
			fake.send(`{"payload":{"type":"session.idle","properties":{"sessionID":"ses_1"}}}`)
		}()
	})
	resp, err := runTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ContentBlock{model.TextBlock("First"), model.TextBlock("Second")}
	if fmt.Sprint(resp.ContentBlocks) != fmt.Sprint(want) {
		t.Errorf("blocks %v", resp.ContentBlocks)
	}
	steer := fake.recorded("POST", "/session/ses_1/prompt_async")
	if len(steer) != 1 || steer[0].Dir != "/w" || !v1JSONEqual(steer[0].Body, map[string]any{"parts": []any{map[string]any{"type": "text", "text": "also this"}}}) {
		t.Errorf("steer %+v", steer)
	}
}

// dropConnection closes the message POST without a response, as a proxy or
// a network failure does.
func dropConnection(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

// A dropped message POST does not end the turn: the server keeps running it,
// so Jean follows it on SSE and saves the whole reply (#1021).
func TestRunTurnFollowsTheTurnOnSSEWhenThePostDrops(t *testing.T) {
	fake, rt, log := turnFake(t)
	fake.handle("POST /session/ses_1/message", func(w http.ResponseWriter, r *http.Request) {
		fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p1","field":"text","delta":"Before"}}}`)
		waitFor(t, "first chunk", func() bool { return len(log.named("chat:chunk")) == 1 })
		dropConnection(t, w)
		go func() {
			time.Sleep(200 * time.Millisecond)
			fake.send(`{"payload":{"type":"message.part.delta","properties":{"sessionID":"ses_1","partID":"p2","field":"text","delta":"After"}}}`)
			waitFor(t, "second chunk", func() bool { return len(log.named("chat:chunk")) == 2 })
			fake.send(`{"payload":{"type":"session.idle","properties":{"sessionID":"ses_1"}}}`)
		}()
	})
	resp, err := runTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"))
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ContentBlock{model.TextBlock("Before"), model.TextBlock("After")}
	if resp.Cancelled || fmt.Sprint(resp.ContentBlocks) != fmt.Sprint(want) {
		t.Errorf("response %+v", resp)
	}
	if len(log.named("chat:done")) != 1 {
		t.Error("the followed turn ends with chat:done")
	}
	if len(fake.recorded("POST", "/session/ses_1/message")) != 1 {
		t.Error("the message is never sent twice")
	}
}

// A dropped POST the server never took (it stays idle, nothing streams)
// still fails the turn.
func TestRunTurnFailsWhenThePostDropsBeforeTheServerTookIt(t *testing.T) {
	prevPoll := v1IdlePollInterval
	v1IdlePollInterval = 20 * time.Millisecond
	t.Cleanup(func() { v1IdlePollInterval = prevPoll })
	fake, rt, log := turnFake(t)
	fake.json("GET /session/status", 200, `{}`)
	fake.handle("POST /session/ses_1/message", func(w http.ResponseWriter, r *http.Request) {
		dropConnection(t, w)
	})
	resp, err := runTurnV1(context.Background(), rt, fake.server(), turnRequestFor(t, "build"))
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to send OpenCode message") {
		t.Fatalf("err %v", err)
	}
	if resp.Content != "" || len(log.named("chat:done")) != 0 {
		t.Errorf("response %+v", resp)
	}
}
