package acp

import (
	"encoding/json"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func outcome(t *testing.T, mode string, params map[string]any, scope *Scope) map[string]any {
	t.Helper()
	result, err := Decide(scope, mode, params)
	if err != nil {
		t.Fatal(err)
	}
	return result["outcome"].(map[string]any)
}

func TestRestrictedPoliciesNeverAutoApproveShellOrUnknownActions(t *testing.T) {
	for _, mode := range []string{"supervised", "build", "auto", "plan"} {
		for _, kind := range []string{"execute", "fetch", "other", ""} {
			if AutomaticallyAllowed(mode, decode(t, `{"toolCall":{"kind":"`+kind+`","title":"Edit file"}}`)) {
				t.Fatalf("%s/%s auto-approved", mode, kind)
			}
		}
	}
	if !AutomaticallyAllowed("build", decode(t, `{"toolCall":{"kind":"edit"}}`)) {
		t.Fatal("build must auto-approve edits")
	}
	if AutomaticallyAllowed("supervised", decode(t, `{"toolCall":{"kind":"edit"}}`)) {
		t.Fatal("supervised must not auto-approve edits")
	}
	if AutomaticallyAllowed("build", decode(t, `{}`)) {
		t.Fatal("no tool call must ask")
	}
}

func TestOnlyOfferedOnceOrRejectOptionsCanBeSelected(t *testing.T) {
	options := []any{
		decode(t, `{"kind":"allow_once","optionId":"allow"}`),
		decode(t, `{"kind":"allow_always","optionId":"all"}`),
		decode(t, `{"kind":"reject_once","optionId":"deny"}`),
	}
	for option, want := range map[string]bool{"allow": true, "deny": true, "all": false, "forged": false} {
		if got := allowedReply(options, option); got != want {
			t.Errorf("allowedReply(%q) = %v", option, got)
		}
	}
}

func TestApprovalRoundTripValidatesChoiceAndEmitsResolution(t *testing.T) {
	var mu sync.Mutex
	var events []map[string]any
	scope := &Scope{
		Backend: model.BackendGrok,
		Emit: func(line []byte) error {
			event := decode(t, string(line))
			mu.Lock()
			events = append(events, event)
			mu.Unlock()
			if event["type"] == RequestEventType {
				id := event["request"].(map[string]any)["request_id"].(string)
				if Reply(id, "forged") == nil {
					t.Error("forged option accepted")
				}
				return Reply(id, "allow")
			}
			return nil
		},
		Cancelled: func() bool { return false },
	}
	params := decode(t, `{"toolCall":{"kind":"execute","title":"git status"},"options":[{"kind":"allow_once","optionId":"allow"},{"kind":"reject_once","optionId":"deny"}]}`)
	if got := outcome(t, "build", params, scope)["optionId"]; got != "allow" {
		t.Fatalf("optionId = %v", got)
	}
	if len(events) != 2 || events[1]["type"] != ResolvedEventType {
		t.Fatalf("events = %v", events)
	}
	request := events[0]["request"].(map[string]any)
	if request["backend"] != "grok" || request["title"] != "git status" || request["kind"] != "execute" || request["run_id"] != "" {
		t.Fatalf("request = %v", request)
	}
	if err := Reply(request["request_id"].(string), "allow"); err == nil || err.Error() != "ACP approval is no longer pending" {
		t.Fatalf("reply after resolution: %v", err)
	}
}

func TestMissingModeAutoAcceptsEditsAndPlanRejectsThem(t *testing.T) {
	edit := decode(t, `{"toolCall":{"kind":"edit"},"options":[{"kind":"allow_once","optionId":"edit"},{"kind":"reject_once","optionId":"deny"}]}`)
	if got := outcome(t, "", edit, nil)["optionId"]; got != "edit" {
		t.Fatalf("missing mode: %v", got)
	}
	if got := outcome(t, "plan", edit, nil)["optionId"]; got != "deny" {
		t.Fatalf("plan: %v", got)
	}
}

func TestEditOnlyAndFullAccessSelectOnlyNativeOfferedOptions(t *testing.T) {
	edit := decode(t, `{"toolCall":{"kind":"edit"},"options":[{"kind":"allow_once","optionId":"edit"}]}`)
	if got := outcome(t, "build", edit, nil)["optionId"]; got != "edit" {
		t.Fatalf("build: %v", got)
	}
	if got := outcome(t, "supervised", edit, nil)["outcome"]; got != "cancelled" {
		t.Fatalf("supervised without scope: %v", got)
	}
	panicking := &Scope{Backend: model.BackendGrok, Emit: func([]byte) error {
		t.Fatal("An unusable approval request must not be emitted")
		return nil
	}, Cancelled: func() bool { return false }}
	always := decode(t, `{"options":[{"kind":"allow_always","optionId":"all"}]}`)
	if got := outcome(t, "supervised", always, panicking)["outcome"]; got != "cancelled" {
		t.Fatalf("supervised broad: %v", got)
	}
	if got := outcome(t, "yolo", always, panicking)["optionId"]; got != "all" {
		t.Fatalf("yolo: %v", got)
	}
	if got := outcome(t, "build", always, panicking)["outcome"]; got != "cancelled" {
		t.Fatalf("build always: %v", got)
	}
}

func TestMissingApprovalSurfaceAndCancellationFailClosed(t *testing.T) {
	params := decode(t, `{"options":[{"kind":"allow_once","optionId":"allow"}]}`)
	if got := outcome(t, "supervised", params, nil)["outcome"]; got != "cancelled" {
		t.Fatalf("no scope: %v", got)
	}
	var requestID string
	scope := &Scope{Backend: model.BackendGrok, Emit: func(line []byte) error {
		event := decode(t, string(line))
		if event["type"] == RequestEventType {
			requestID = event["request"].(map[string]any)["request_id"].(string)
		}
		return nil
	}, Cancelled: func() bool { return true }}
	if got := outcome(t, "supervised", params, scope)["outcome"]; got != "cancelled" {
		t.Fatalf("cancelled: %v", got)
	}
	if requestID == "" || Reply(requestID, "allow") == nil {
		t.Fatal("a cancelled request must no longer accept replies")
	}
}

func TestEmittedLinesHaveSortedKeys(t *testing.T) {
	var lines []string
	scope := &Scope{Backend: model.BackendKimi, Emit: func(line []byte) error {
		lines = append(lines, string(line))
		return nil
	}, Cancelled: func() bool { return true }}
	params := decode(t, `{"toolCall":{"kind":"execute","title":"ls"},"options":[{"optionId":"a","kind":"allow_once","name":"Allow"}]}`)
	outcome(t, "supervised", params, scope)
	if !strings.HasPrefix(lines[0], `{"request":{"backend":"kimi","kind":"execute","options":[{"kind":"allow_once","name":"Allow","optionId":"a"}],"request_id":"`) ||
		!strings.HasSuffix(lines[0], `","run_id":"","title":"ls"},"type":"jean_acp_permission_request"}`) {
		t.Fatalf("request line = %s", lines[0])
	}
	if !strings.HasPrefix(lines[1], `{"request_id":"`) || !strings.HasSuffix(lines[1], `","type":"jean_acp_permission_resolved"}`) {
		t.Fatalf("resolved line = %s", lines[1])
	}
}

// --- metadata-backed paths ---

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func seedSession(t *testing.T, rt *core.Runtime, sessionID string, runs ...model.RunEntry) {
	t.Helper()
	err := store.WithMetadataMut(rt, sessionID, "wt", "S", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, runs...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func run(id string, b model.Backend, status model.RunStatus) model.RunEntry {
	return model.RunEntry{RunID: id, Backend: &b, Status: status, UserMessageID: "u-" + id}
}

func requestLine(id string, b string) map[string]any {
	return map[string]any{"type": RequestEventType, "request": map[string]any{
		"request_id": id, "backend": b, "run_id": "", "title": "git push", "kind": "execute",
		"options": []any{map[string]any{"kind": "allow_once", "optionId": "ok"}, map[string]any{"kind": "allow_always", "optionId": "all"}},
	}}
}

func TestHandleLogEventMirrorsRequestsIntoMetadata(t *testing.T) {
	rt := newRuntime(t)
	seedSession(t, rt, "s1", run("r1", model.BackendGrok, model.RunCompleted), run("r2", model.BackendGrok, model.RunRunning))
	var changed atomic.Int32
	defer rt.Subscribe(func(event string, payload json.RawMessage) {
		if event == EventPermissionsChanged && string(payload) == `{"session_id":"s1","worktree_id":"wt"}` {
			changed.Add(1)
		}
	})()

	// A request of an older run is dropped when a newer run records one.
	for _, step := range []struct {
		runID string
		line  map[string]any
	}{{"r1", requestLine("old", "grok")}, {"r2", requestLine("q1", "grok")}, {"r2", requestLine("q1", "grok")}} {
		handled, err := HandleLogEvent(rt, "s1", "wt", step.runID, step.line)
		if err != nil || !handled {
			t.Fatalf("handled=%v err=%v", handled, err)
		}
	}
	if handled, _ := HandleLogEvent(rt, "s1", "wt", "r2", map[string]any{"type": "agent_message_chunk"}); handled {
		t.Fatal("ordinary line handled")
	}
	requests, err := GetRequests(rt, "s1")
	if err != nil || len(requests) != 1 || requests[0].RequestID != "q1" || requests[0].RunID != "r2" {
		t.Fatalf("requests = %+v, %v", requests, err)
	}
	if _, err := HandleLogEvent(rt, "s1", "wt", "r2", map[string]any{"type": ResolvedEventType, "request_id": "q1"}); err != nil {
		t.Fatal(err)
	}
	if requests, _ := GetRequests(rt, "s1"); len(requests) != 0 {
		t.Fatalf("resolved request still listed: %+v", requests)
	}
	if _, err := HandleLogEvent(rt, "s1", "wt", "r2", map[string]any{"type": ResolvedEventType}); err == nil || err.Error() != "Missing ACP request id" {
		t.Fatalf("missing id: %v", err)
	}
	if changed.Load() != 4 {
		t.Fatalf("chat:acp_permissions_changed emitted %d times", changed.Load())
	}
}

func TestGetRequestsHidesRequestsOfFinishedOrOtherBackendRuns(t *testing.T) {
	rt := newRuntime(t)
	seedSession(t, rt, "s1", run("r1", model.BackendKimi, model.RunResumable))
	if _, err := HandleLogEvent(rt, "s1", "wt", "r1", requestLine("k", "grok")); err != nil {
		t.Fatal(err)
	}
	if requests, _ := GetRequests(rt, "s1"); len(requests) != 0 {
		t.Fatalf("request of another backend listed: %+v", requests)
	}
	if _, err := GetRequests(rt, "missing"); err == nil || err.Error() != "Session not found" {
		t.Fatalf("missing session: %v", err)
	}
}

func TestRespondSendsPermissionReplyToTheRunsHost(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	rt := newRuntime(t)
	seedSession(t, rt, "s1", run("r1", model.BackendGrok, model.RunRunning))
	if _, err := HandleLogEvent(rt, "s1", "wt", "r1", requestLine("q1", "grok")); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "h.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 512)
		n, _ := conn.Read(buf)
		received <- string(buf[:n])
	}()
	var gotArgs []string
	RegisterHostSender(model.BackendGrok, func(appDataDir, sessionID, runID, line string) error {
		gotArgs = []string{appDataDir, sessionID, runID}
		conn, err := net.Dial("unix", socket)
		if err != nil {
			return err
		}
		defer conn.Close()
		_, err = conn.Write([]byte(line))
		return err
	})
	t.Cleanup(func() {
		hostSendersMu.Lock()
		delete(hostSenders, model.BackendGrok)
		hostSendersMu.Unlock()
	})

	for option, want := range map[string]string{"all": "Invalid ACP approval option", "forged": "Invalid ACP approval option"} {
		if err := Respond(rt, "s1", "q1", option); err == nil || err.Error() != want {
			t.Fatalf("Respond(%s) = %v", option, err)
		}
	}
	if err := Respond(rt, "s1", "nope", "ok"); err == nil || err.Error() != "ACP approval is no longer pending" {
		t.Fatalf("unknown request: %v", err)
	}
	if err := Respond(rt, "s1", "q1", "ok"); err != nil {
		t.Fatal(err)
	}
	if got := <-received; got != `{"option_id":"ok","request_id":"q1","type":"permission_reply"}`+"\n" {
		t.Fatalf("host got %q", got)
	}
	if gotArgs[0] != rt.DataDir || gotArgs[1] != "s1" || gotArgs[2] != "r1" {
		t.Fatalf("sender args = %v", gotArgs)
	}
}

func TestRespondWithoutLiveRunFails(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	rt := newRuntime(t)
	seedSession(t, rt, "s1", run("r1", model.BackendKimi, model.RunCompleted))
	RegisterHostSender(model.BackendKimi, func(string, string, string, string) error { return nil })
	t.Cleanup(func() {
		hostSendersMu.Lock()
		delete(hostSenders, model.BackendKimi)
		hostSendersMu.Unlock()
	})
	if _, err := HandleLogEvent(rt, "s1", "wt", "r1", requestLine("q1", "kimi")); err != nil {
		t.Fatal(err)
	}
	if err := Respond(rt, "s1", "q1", "ok"); err == nil || err.Error() != "No running ACP turn" {
		t.Fatalf("finished run: %v", err)
	}
}

// Kiro has no detached host: Respond must reach the request waiting in this
// process on every OS, and fail when none waits.
func TestRespondRepliesInProcessForBackendsWithoutHost(t *testing.T) {
	rt := newRuntime(t)
	seedSession(t, rt, "s1", run("r1", model.BackendKiro, model.RunRunning))
	running := atomic.Bool{}
	running.Store(true)
	scope := AttachedScope(rt, "s1", "wt", filepath.Join(rt.DataDir, "r1.jsonl"), model.BackendKiro, running.Load)
	done := make(chan map[string]any)
	params := decode(t, `{"toolCall":{"kind":"execute","title":"ls"},"options":[{"kind":"allow_once","optionId":"ok"},{"kind":"reject_once","optionId":"no"}]}`)
	go func() {
		result, _ := Decide(scope, "build", params)
		done <- result
	}()
	var requests []model.AcpPermissionRequest
	for len(requests) == 0 {
		requests, _ = GetRequests(rt, "s1")
	}
	if err := Respond(rt, "s1", requests[0].RequestID, "no"); err != nil {
		t.Fatal(err)
	}
	if got := (<-done)["outcome"].(map[string]any)["optionId"]; got != "no" {
		t.Fatalf("optionId = %v", got)
	}
	if _, err := HandleLogEvent(rt, "s1", "wt", "r1", requestLine("q2", "kiro")); err != nil {
		t.Fatal(err)
	}
	if err := Respond(rt, "s1", "q2", "ok"); err == nil || err.Error() != "ACP approval is no longer pending" {
		t.Fatalf("no waiter: %v", err)
	}
}

func TestAttachedScopeRecordsIntoMetadata(t *testing.T) {
	rt := newRuntime(t)
	seedSession(t, rt, "s1", run("r9", model.BackendGrok, model.RunRunning))
	running := atomic.Bool{}
	running.Store(true)
	scope := AttachedScope(rt, "s1", "wt", filepath.Join(rt.DataDir, "r9.jsonl"), model.BackendGrok, running.Load)
	done := make(chan map[string]any)
	params := decode(t, `{"toolCall":{"kind":"execute","title":"rm"},"options":[{"kind":"allow_once","optionId":"ok"}]}`)
	go func() {
		result, _ := Decide(scope, "supervised", params)
		done <- result
	}()
	var requests []model.AcpPermissionRequest
	for len(requests) == 0 {
		requests, _ = GetRequests(rt, "s1")
	}
	if requests[0].RunID != "r9" {
		t.Fatalf("run id = %q", requests[0].RunID)
	}
	if err := Reply(requests[0].RequestID, "ok"); err != nil {
		t.Fatal(err)
	}
	if got := (<-done)["outcome"].(map[string]any)["optionId"]; got != "ok" {
		t.Fatalf("optionId = %v", got)
	}
	if requests, _ := GetRequests(rt, "s1"); len(requests) != 0 {
		t.Fatalf("resolved request still listed: %+v", requests)
	}
}
