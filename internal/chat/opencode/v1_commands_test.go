package opencode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func oneShotFake(t *testing.T) *v1Fake {
	t.Helper()
	fake := newV1Fake(t)
	fake.json("POST /session", 200, `{"id":"ses_os"}`)
	rules := toValue(map[string]any{"id": "ses_os", "permission": oneShotPermissionRules()})
	fake.json("PATCH /session/ses_os", 200, string(rules))
	return fake
}

func TestOneShotJoinsTextAndStripsFences(t *testing.T) {
	fake := oneShotFake(t)
	fake.json("POST /session/ses_os/message", 200, `{"info":{},"parts":[{"type":"reasoning","text":"x"},{"type":"text","text":"`+"```json"+`"},{"type":"text","text":"{\"a\":1}\n`+"```"+`"}]}`)
	got, err := oneShotV1(context.Background(), fake.server(), "Summarize", "anthropic/claude", nil, ".", "high")
	if err != nil || got != `{"a":1}` {
		t.Fatalf("got %q %v", got, err)
	}
	msg := fake.recorded("POST", "/session/ses_os/message")[0]
	if msg.Body["agent"] != "plan" || msg.Body["reasoning_effort"] != "high" || msg.Body["format"] != nil || msg.Dir != "." {
		t.Errorf("payload %+v", msg)
	}
	if patch := fake.recorded("PATCH", "/session/ses_os"); len(patch) != 1 || !v1JSONEqual(patch[0].Body["permission"], mustJSON(t, string(toValue(oneShotPermissionRules())))) {
		t.Errorf("one-shot permissions %+v", patch)
	}
	if created := fake.recorded("POST", "/session")[0]; created.Body["title"] != "Jean one-shot" {
		t.Errorf("create %v", created.Body)
	}

	fake.json("POST /session/ses_os/message", 200, `{"parts":[{"type":"text","text":"  "}]}`)
	if _, err := oneShotV1(context.Background(), fake.server(), "p", "a/b", nil, ".", ""); err == nil || err.Error() != "Empty response from OpenCode" {
		t.Errorf("empty: %v", err)
	}
	fake.json("POST /session/ses_os/message", 429, `slow down`)
	if _, err := oneShotV1(context.Background(), fake.server(), "p", "a/b", nil, ".", ""); err == nil || err.Error() != "OpenCode one-shot failed: status=429 Too Many Requests, body=slow down" {
		t.Errorf("status: %v", err)
	}
}

func TestStripCodeFence(t *testing.T) {
	for in, want := range map[string]string{
		"```json\n{}\n```": "{}",
		"```\nplain\n```":  "plain",
		"```json\nopen":    "```json\nopen", // no closing fence keeps everything
		" text ```":        "text",
		"plain":            "plain",
	} {
		if got := v1StripCodeFence(in); got != want {
			t.Errorf("strip(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOneShotReturnsStructuredOutput(t *testing.T) {
	fake := oneShotFake(t)
	fake.json("POST /session/ses_os/message", 200, `{"info":{"structured":{"title":"T","body":"B"}},"parts":[]}`)
	schema := json.RawMessage(`{"type": "object", "properties": {"title": {"type": "string"}}}`)
	got, err := oneShotV1(context.Background(), fake.server(), "PR", "a/b", schema, "/repo", "")
	if err != nil || got != `{"body":"B","title":"T"}` {
		t.Fatalf("got %q %v", got, err)
	}
	msg := fake.recorded("POST", "/session/ses_os/message")[0]
	want := map[string]any{"type": "json_schema", "schema": map[string]any{"type": "object", "properties": map[string]any{"title": map[string]any{"type": "string"}}}}
	if !v1JSONEqual(msg.Body["format"], want) || msg.Body["reasoning_effort"] != nil {
		t.Errorf("payload %v", msg.Body)
	}

	fake.json("POST /session/ses_os/message", 200, `{"info":{"error":{"name":"StructuredOutputError","data":{"message":"no tool call"}}}}`)
	if _, err := oneShotV1(context.Background(), fake.server(), "PR", "a/b", schema, "/repo", ""); err == nil || err.Error() != "OpenCode StructuredOutputError: no tool call" {
		t.Errorf("structured error: %v", err)
	}
	if _, err := oneShotV1(context.Background(), fake.server(), "PR", "a/b", json.RawMessage(`{`), "/repo", ""); err == nil || !strings.HasPrefix(err.Error(), "Invalid JSON schema: ") {
		t.Errorf("bad schema: %v", err)
	}
}

func TestOneShotRetriesAsJSONTextWhenThinkingRejectsStructuredOutput(t *testing.T) {
	fake := oneShotFake(t)
	var calls atomic.Int32
	fake.handle("POST /session/ses_os/message", func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			io.WriteString(w, `{"info":{"error":{"name":"APIError","data":{"message":"[invalid_request_error] Thinking mode does not support this tool_choice"}}}}`)
			return
		}
		io.WriteString(w, `{"info":{},"parts":[{"type":"text","text":"{\"title\":\"T\"}"}]}`)
	})
	schema := json.RawMessage(`{"type":"object"}`)
	got, err := oneShotV1(context.Background(), fake.server(), "Generate a PR", "a/b", schema, "/repo", "")
	if err != nil || got != `{"title":"T"}` {
		t.Fatalf("got %q %v", got, err)
	}
	reqs := fake.recorded("POST", "/session/ses_os/message")
	if len(reqs) != 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	retry := reqs[1].Body
	if _, ok := retry["format"]; ok {
		t.Error("the retry drops the format")
	}
	text := retry["parts"].([]any)[0].(map[string]any)["text"].(string)
	if text != structuredOutputTextPrompt("Generate a PR", `{"type":"object"}`) {
		t.Errorf("retry prompt %q", text)
	}
}

func TestOneShotRetriesOnceWhenTheMessageCannotBeSent(t *testing.T) {
	fake := oneShotFake(t)
	prev := v1OneShotRetryDelay
	v1OneShotRetryDelay = 10 * time.Millisecond
	t.Cleanup(func() { v1OneShotRetryDelay = prev })
	var calls atomic.Int32
	fake.handle("POST /session/ses_os/message", func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			// Drop the connection without an answer.
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		io.WriteString(w, `{"parts":[{"type":"text","text":"ok"}]}`)
	})
	got, err := oneShotV1(context.Background(), fake.server(), "p", "a/b", nil, ".", "")
	if err != nil || got != "ok" || calls.Load() != 2 {
		t.Fatalf("got %q %v after %d calls", got, err, calls.Load())
	}
}

func TestReplyPermissionV1(t *testing.T) {
	fake := newV1Fake(t)
	fake.json("POST /permission/per 1/reply", 200, `true`)
	if err := replyPermissionV1(fake.server(), "/w", "per 1", "once", "  why not  ", "", "v1"); err != nil {
		t.Fatal(err)
	}
	reqs := fake.recorded("POST", "/permission/per 1/reply")
	if len(reqs) != 1 || reqs[0].Dir != "/w" || !v1JSONEqual(reqs[0].Body, map[string]any{"reply": "once", "message": "why not"}) {
		t.Errorf("request %+v", reqs)
	}

	// A v2 request goes to the v2 endpoint and falls back to v1 on 404.
	if err := replyPermissionV1(fake.server(), "/w", "per 1", "reject", " ", "ses_a", "V2"); err != nil {
		t.Fatal(err)
	}
	if v2 := fake.recorded("POST", "/api/session/ses_a/permission/per 1/reply"); len(v2) != 1 || !v1JSONEqual(v2[0].Body, map[string]any{"reply": "reject"}) {
		t.Errorf("v2 request %+v", v2)
	}
	if n := len(fake.recorded("POST", "/permission/per 1/reply")); n != 2 {
		t.Errorf("v1 fallback requests %d", n)
	}

	if err := replyPermissionV1(fake.server(), "/w", "per", "once", "", " ", "v2"); err == nil || err.Error() != "OpenCode v2 permission reply requires opencode_session_id" {
		t.Errorf("missing session: %v", err)
	}
	fake.json("POST /permission/bad/reply", 400, `nope`)
	if err := replyPermissionV1(fake.server(), "/w", "bad", "once", "", "", ""); err == nil || err.Error() != "OpenCode permission reply failed: status=400 Bad Request, body=nope" {
		t.Errorf("status: %v", err)
	}
	// A v2 failure other than 404 does not fall back.
	fake.json("POST /api/session/s/permission/x/reply", 500, `err`)
	if err := replyPermissionV1(fake.server(), "/w", "x", "once", "", "s", "v2"); err == nil || err.Error() != "OpenCode permission reply failed: status=500 Internal Server Error, body=err" {
		t.Errorf("v2 status: %v", err)
	}
	if n := len(fake.recorded("POST", "/permission/x/reply")); n != 0 {
		t.Errorf("no fallback after a 500, got %d", n)
	}
}

func TestAnswerQuestionV1(t *testing.T) {
	fake := newV1Fake(t)
	fake.json("GET /question", 200, `[{"id":"que_0","tool":{"callID":"other"}},{"id":"que_1","tool":{"callID":"call-q"}}]`)
	fake.json("POST /question/que_1/reply", 200, `true`)
	if err := answerQuestionV1(fake.server(), "/w", "call-q", [][]string{{"A"}, nil}); err != nil {
		t.Fatal(err)
	}
	reqs := fake.recorded("POST", "/question/que_1/reply")
	if len(reqs) != 1 || reqs[0].Dir != "/w" || !v1JSONEqual(reqs[0].Body, map[string]any{"answers": []any{[]any{"A"}, []any{}}}) {
		t.Errorf("reply %+v", reqs)
	}
	if err := answerQuestionV1(fake.server(), "/w", "missing", nil); err == nil || err.Error() != "No pending OpenCode question found for tool_call_id=missing" {
		t.Errorf("missing: %v", err)
	}
	fake.json("GET /question", 500, `down`)
	if err := answerQuestionV1(fake.server(), "/w", "call-q", nil); err == nil || err.Error() != "OpenCode question list failed: status=500 Internal Server Error, body=down" {
		t.Errorf("list: %v", err)
	}
}

func TestAbortV1(t *testing.T) {
	fake := newV1Fake(t)
	fake.json("POST /session/ses_1/abort", 200, `true`)
	abortV1(fake.server(), "ses_1", "/w")
	abortV1(fake.server(), "ses_1", "")
	reqs := fake.recorded("POST", "/session/ses_1/abort")
	if len(reqs) != 2 || reqs[0].Dir != "/w" {
		t.Fatalf("requests %+v", reqs)
	}
	// No working dir sends no directory query.
	fake.handle("POST /session/ses_2/abort", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
	})
	abortV1(fake.server(), "ses_2", "")
	// A path-like id stays one escaped path segment.
	abortV1(fake.server(), "../permission/x", "/w")
	reqs = fake.recorded("POST", "/session/../permission/x/abort")
	if len(reqs) != 1 || reqs[0].RawPath != "/session/..%2Fpermission%2Fx/abort" {
		t.Errorf("escaped request %+v", reqs)
	}
}

func TestSteerV1RequiresARunningTurn(t *testing.T) {
	fake := newV1Fake(t)
	prev := v1SteerTurnStartWait
	v1SteerTurnStartWait = 50 * time.Millisecond
	t.Cleanup(func() { v1SteerTurnStartWait = prev })
	err := steerV1(fake.server(), "jean-1", "ses_1", "/w", "hi")
	if err == nil || err.Error() != "OpenCode turn not yet active for session jean-1; cannot steer" {
		t.Fatalf("err %v", err)
	}
	if n := len(fake.recorded("POST", "/session/ses_1/prompt_async")); n != 0 {
		t.Error("no steer before the turn starts")
	}

	sub := v1TestSubscriber(t, "ses_1", "/w", "jean-1")
	sub.turnStarted.Store(true)
	fake.json("POST /session/ses_1/prompt_async", 409, `busy`)
	err = steerV1(fake.server(), "jean-1", "ses_1", "/w", "hi")
	if err == nil || err.Error() != "OpenCode steer failed: status=409 Conflict, body=busy" {
		t.Errorf("status: %v", err)
	}
	if sub.steered.Load() {
		t.Error("a failed steer does not mark the turn steered")
	}
}
