package kiro

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/acpwire"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	kirocli "github.com/coollabsio/jean/internal/cli/kiro"
	"github.com/coollabsio/jean/internal/core"
)

// The test binary doubles as a fake `kiro-cli acp`: the script installed as
// the managed Kiro binary re-executes it with JEAN_FAKE_KIRO=1. It records
// its arguments, environment and every message it receives in
// JEAN_FAKE_KIRO_RECORD, and plays the scenario in JEAN_FAKE_KIRO_SCENARIO.
func TestMain(m *testing.M) {
	if os.Getenv("JEAN_FAKE_KIRO") == "1" {
		runFakeKiro()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runFakeKiro() {
	record, err := os.OpenFile(os.Getenv("JEAN_FAKE_KIRO_RECORD"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		os.Exit(3)
	}
	cwd, _ := os.Getwd()
	header, _ := json.Marshal(map[string]any{
		"args": os.Args[1:], "cwd": cwd, "session": os.Getenv("JEAN_SESSION_ID"),
		"worktree": os.Getenv("JEAN_WORKTREE_ID"), "depth": os.Getenv("JEAN_MCP_DEPTH"),
	})
	fmt.Fprintf(record, "%s\n", header)
	scenario := os.Getenv("JEAN_FAKE_KIRO_SCENARIO")
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 64<<20)
	read := func() map[string]any {
		for in.Scan() {
			fmt.Fprintf(record, "%s\n", in.Bytes())
			var msg map[string]any
			if json.Unmarshal(in.Bytes(), &msg) == nil {
				return msg
			}
		}
		os.Exit(0)
		return nil
	}
	send := func(v any) {
		data, _ := json.Marshal(v)
		os.Stdout.Write(append(data, '\n'))
	}
	reply := func(id, result any) { send(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}) }
	values := func(vs ...string) []any {
		out := []any{}
		for _, v := range vs {
			out = append(out, map[string]any{"value": v})
		}
		return out
	}
	config := []any{
		map[string]any{"id": "mode", "category": "mode", "type": "select", "currentValue": "vibe", "options": values("plan", "vibe", "autonomous")},
		map[string]any{"id": "model", "category": "model", "type": "select", "currentValue": "auto", "options": values("auto", "claude-sonnet-4.6")},
		map[string]any{"id": "effortLevel", "type": "select", "currentValue": "high", "options": values("low", "high")},
	}
	for {
		msg := read()
		id := msg["id"]
		params, _ := msg["params"].(map[string]any)
		switch msg["method"] {
		case "initialize":
			reply(id, map[string]any{"protocolVersion": 1,
				"authMethods": []any{map[string]any{"id": "kiro-cli", "name": "Kiro CLI"}},
				"agentCapabilities": map[string]any{
					"loadSession":        true,
					"promptCapabilities": map[string]any{"image": true, "embeddedContext": true},
				}})
		case "authenticate":
			reply(id, map[string]any{})
		case "session/new", "session/load":
			// A client method Jean does not offer must be rejected.
			send(map[string]any{"jsonrpc": "2.0", "id": "fs-1", "method": "fs/read_text_file", "params": map[string]any{}})
			read()
			if msg["method"] == "session/load" {
				reply(id, map[string]any{"configOptions": config})
			} else {
				reply(id, map[string]any{"sessionId": "kiro-1", "configOptions": config})
			}
		case "session/set_config_option":
			for _, option := range config {
				if option.(map[string]any)["id"] == params["configId"] {
					option.(map[string]any)["currentValue"] = params["value"]
				}
			}
			reply(id, map[string]any{"configOptions": config})
		case "session/prompt":
			sessionID := params["sessionId"]
			update := func(sid any, u map[string]any) {
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
			}
			update("other-session", map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "ignored"}})
			update(sessionID, map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Thinking"}})
			update(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Hello "}})
			if scenario == "cancel" {
				for {
					if m := read(); m["method"] == "session/cancel" {
						break
					}
				}
				reply(id, map[string]any{"stopReason": "cancelled"})
				continue
			}
			update(sessionID, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Run ls", "kind": "execute", "rawInput": map[string]any{"command": "ls"}})
			if scenario == "permission" {
				permission := func(rpcID int, sid any) {
					send(map[string]any{"jsonrpc": "2.0", "id": rpcID, "method": "session/request_permission", "params": map[string]any{
						"sessionId": sid,
						"toolCall":  map[string]any{"toolCallId": "t1", "title": "Run ls", "kind": "execute"},
						"options": []any{
							map[string]any{"kind": "allow_once", "optionId": "once"},
							map[string]any{"kind": "allow_always", "optionId": "always"},
							map[string]any{"kind": "reject_once", "optionId": "deny"},
						},
					}})
					read()
				}
				permission(76, "other-session")
				permission(77, sessionID)
			}
			update(sessionID, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed", "rawOutput": "a.txt"})
			update(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "world "}})
			reply(id, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 10, "outputTokens": 5}})
		}
	}
}

type harness struct {
	rt     *core.Runtime
	req    *backend.TurnRequest
	record string
	mu     sync.Mutex
	events []string
}

func newHarness(t *testing.T, scenario string) *harness {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake Kiro CLI is a shell script")
	}
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := kirocli.BinaryPath(rt)
	writeFile(t, script, fmt.Sprintf("#!/bin/sh\nJEAN_FAKE_KIRO=1 exec '%s' \"$@\"\n", self))
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("JEAN_FAKE_KIRO_RECORD", record)
	t.Setenv("JEAN_FAKE_KIRO_SCENARIO", scenario)
	// Jean may run these tests itself: start from a clean Jean environment.
	t.Setenv("JEAN_MCP_DEPTH", "")
	t.Setenv("JEAN_SESSION_ID", "")
	t.Setenv("JEAN_WORKTREE_ID", "")

	kiro := model.BackendKiro
	writer, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: "s1", WorktreeID: "w1", SessionName: "Kiro", UserMessageID: "u1", UserMessage: "hi", Backend: &kiro,
	})
	if err != nil {
		t.Fatal(err)
	}
	writer.Close()
	output, err := writer.OutputFilePath()
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{rt: rt, record: record, req: &backend.TurnRequest{
		SessionID: "s1", WorktreeID: "w1", WorkingDir: t.TempDir(), RunID: writer.RunID(),
		OutputFile: output, Message: "Do the task", ExecutionMode: "build", SystemPrompt: "Be brief.",
	}}
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		h.mu.Lock()
		h.events = append(h.events, event+" "+string(payload))
		h.mu.Unlock()
	})
	t.Cleanup(unsubscribe)
	return h
}

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) run(t *testing.T) *backend.TurnResult {
	t.Helper()
	impl, err := backend.Lookup(model.BackendKiro)
	if err != nil {
		t.Fatal(err)
	}
	result, err := impl.Run(context.Background(), h.rt, h.req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return result
}

// received returns the header and the messages the fake received.
func (h *harness) received(t *testing.T) (map[string]any, []map[string]any) {
	t.Helper()
	data, err := os.ReadFile(h.record)
	if err != nil {
		t.Fatal(err)
	}
	var header map[string]any
	var messages []map[string]any
	for i, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var v map[string]any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("record line %q: %v", line, err)
		}
		if i == 0 {
			header = v
		} else {
			messages = append(messages, v)
		}
	}
	return header, messages
}

func (h *harness) eventLines() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.events, "\n")
}

func methods(messages []map[string]any) []string {
	var out []string
	for _, m := range messages {
		if method, ok := m["method"].(string); ok {
			out = append(out, method)
		} else {
			out = append(out, fmt.Sprintf("response:%v", m["id"]))
		}
	}
	return out
}

// settings lists the configId=value pairs Jean set, in order.
func settings(messages []map[string]any) string {
	var out []string
	for _, m := range messages {
		if m["method"] == "session/set_config_option" {
			p := m["params"].(map[string]any)
			out = append(out, fmt.Sprintf("%v=%v", p["configId"], p["value"]))
		}
	}
	return strings.Join(out, " ")
}

// answer returns the result Jean sent for the agent request rpcID.
func answer(t *testing.T, messages []map[string]any, rpcID float64) string {
	t.Helper()
	for _, m := range messages {
		if id, ok := m["id"].(float64); ok && id == rpcID && m["method"] == nil {
			data, _ := json.Marshal(m["result"])
			return string(data)
		}
	}
	t.Fatalf("no answer to %v", rpcID)
	return ""
}

func TestTurnStreamsPersistsAndConfiguresSession(t *testing.T) {
	h := newHarness(t, "ok")
	h.req.Model = "kiro/claude-sonnet-4.6"
	medium := model.EffortMedium
	h.req.Effort = &medium
	h.req.MCPConfig = `{"mcpServers":{"jean":{"command":"/bin/jean-mcp","args":["--stdio"]},"off":{"disabled":true}}}`
	var pids []int
	h.req.OnPID = func(pid int) { pids = append(pids, pid) }

	result := h.run(t)

	if result.Cancelled || result.ResumeID != "kiro-1" || result.Content != "Hello world" {
		t.Fatalf("result %+v", result)
	}
	if result.Usage == nil || result.Usage.InputTokens != 10 || result.Usage.OutputTokens != 5 {
		t.Fatalf("usage %+v", result.Usage)
	}
	if len(result.ToolCalls) != 1 || *result.ToolCalls[0].Output != "a.txt" || len(result.ContentBlocks) != 4 {
		t.Fatalf("tools %+v blocks %+v", result.ToolCalls, result.ContentBlocks)
	}
	if len(pids) != 1 || pids[0] <= 0 {
		t.Fatalf("pids %v", pids)
	}

	header, messages := h.received(t)
	if got := fmt.Sprint(header["args"]); got != "[acp --agent-engine=v3 --auth-method=cli]" {
		t.Fatalf("args %s", got)
	}
	if header["session"] != "s1" || header["worktree"] != "w1" || header["depth"] != "1" {
		t.Fatalf("env %v", header)
	}
	if cwd, _ := filepath.EvalSymlinks(h.req.WorkingDir); header["cwd"] != cwd {
		t.Fatalf("cwd %v, want %s", header["cwd"], cwd)
	}
	want := "initialize authenticate session/new response:fs-1 session/set_config_option session/set_config_option session/prompt"
	if got := strings.Join(methods(messages), " "); got != want {
		t.Fatalf("messages %s", got)
	}
	auth, _ := json.Marshal(messages[1]["params"])
	if string(auth) != `{"_meta":{"headless":true},"methodId":"kiro-cli"}` {
		t.Fatalf("authenticate %s", auth)
	}
	if rejection := messages[3]["error"].(map[string]any); rejection["code"] != float64(-32601) {
		t.Fatalf("rejection %v", messages[3])
	}
	newSession, _ := json.Marshal(messages[2]["params"])
	for _, want := range []string{`"_meta":{"kiro":{"modeId":"vibe"}}`, `"additionalDirectories":[]`, `"name":"agent-browser"`,
		`{"args":["--stdio"],"command":"/bin/jean-mcp","env":[],"name":"jean"}`} {
		if !strings.Contains(string(newSession), want) {
			t.Fatalf("session/new %s lacks %s", newSession, want)
		}
	}
	// The unoffered effort "medium" is skipped, not fatal.
	if got := settings(messages); got != "mode=vibe model=claude-sonnet-4.6" {
		t.Fatalf("settings %s", got)
	}
	promptText := messages[6]["params"].(map[string]any)["prompt"].([]any)[0].(map[string]any)["text"]
	if promptText != "<system_instructions>\nBe brief.\n</system_instructions>\n\nDo the task" {
		t.Fatalf("prompt %q", promptText)
	}

	lines, err := store.ReadRunLog(h.rt, "s1", h.req.RunID)
	if err != nil {
		t.Fatal(err)
	}
	logText := strings.Join(lines, "\n")
	if !strings.Contains(logText, `{"session_id":"kiro-1","subtype":"init","type":"system"}`) ||
		!strings.Contains(logText, `{"cancelled":false,"session_id":"kiro-1","type":"result","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"input_tokens":10,"output_tokens":5}}`) ||
		strings.Contains(logText, "ignored") {
		t.Fatalf("run log:\n%s", logText)
	}
	message, err := parseRunToMessage(lines, &model.RunEntry{RunID: h.req.RunID})
	if err != nil || message.Content != "Hello world" || len(message.ToolCalls) != 1 || *message.Backend != model.BackendKiro {
		t.Fatalf("history %+v %v", message, err)
	}

	metadata, err := store.LoadMetadata(h.rt, "s1")
	if err != nil {
		t.Fatal(err)
	}
	run := acpwire.FindRun(metadata, h.req.RunID)
	if metadata.KiroSessionID == nil || *metadata.KiroSessionID != "kiro-1" || run.KiroSessionID == nil || *run.KiroSessionID != "kiro-1" {
		t.Fatalf("session ids %v %v", metadata.KiroSessionID, run.KiroSessionID)
	}
	if run.Model == nil || *run.Model != "kiro/claude-sonnet-4.6" {
		t.Fatalf("model %v", run.Model)
	}

	events := h.eventLines()
	for _, want := range []string{
		`chat:thinking {"session_id":"s1","worktree_id":"w1","content":"Thinking"}`,
		`chat:chunk {"session_id":"s1","worktree_id":"w1","content":"Hello "}`,
		`chat:tool_use {"session_id":"s1","worktree_id":"w1","id":"t1","name":"Run ls","input":{"command":"ls"}}`,
		`chat:tool_block {"session_id":"s1","worktree_id":"w1","tool_call_id":"t1"}`,
		`chat:tool_result {"session_id":"s1","worktree_id":"w1","tool_use_id":"t1","output":"a.txt","is_error":false}`,
		`cache:invalidate {"keys":["session","sessions"]}`,
	} {
		if !strings.Contains(events, want) {
			t.Errorf("missing event %s in\n%s", want, events)
		}
	}
	if strings.Contains(events, "ignored") {
		t.Fatalf("emitted another session's update:\n%s", events)
	}
	if registry.IsSessionActivelyManaged("s1") {
		t.Fatal("the turn left its cancel flag registered")
	}
}

func TestPermissionRequestsFollowTheExecutionMode(t *testing.T) {
	for _, c := range []struct{ mode, kiroMode, answer string }{
		{"yolo", "autonomous", `{"outcome":{"optionId":"once","outcome":"selected"}}`},
		{"plan", "plan", `{"outcome":{"optionId":"deny","outcome":"selected"}}`},
	} {
		t.Run(c.mode, func(t *testing.T) {
			h := newHarness(t, "permission")
			h.req.ExecutionMode = c.mode
			result := h.run(t)
			if result.Cancelled || result.Content != "Hello world" {
				t.Fatalf("result %+v", result)
			}
			_, messages := h.received(t)
			if got := settings(messages); got != "mode="+c.kiroMode {
				t.Fatalf("settings %s", got)
			}
			// A request for another ACP session is cancelled.
			if got := answer(t, messages, 76); got != `{"outcome":{"outcome":"cancelled"}}` {
				t.Fatalf("other session %s", got)
			}
			if got := answer(t, messages, 77); got != c.answer {
				t.Fatalf("answer %s", got)
			}
		})
	}
}

func TestSelectedAgentRidesTheModeSelectorAndUnofferedValuesAreSkipped(t *testing.T) {
	h := newHarness(t, "ok")
	writeFile(t, filepath.Join(h.rt.DataDir, "preferences.json"), `{"selected_kiro_agent":"code-reviewer"}`)
	h.run(t)
	_, messages := h.received(t)
	newSession, _ := json.Marshal(messages[2]["params"])
	if !strings.Contains(string(newSession), `"_meta":{"kiro":{"modeId":"code-reviewer"}}`) {
		t.Fatalf("session/new %s", newSession)
	}
	// The fake does not offer the agent: Kiro keeps its own mode.
	if got := settings(messages); got != "" {
		t.Fatalf("settings %s", got)
	}
}

func TestResumeLoadsTheSavedSession(t *testing.T) {
	h := newHarness(t, "ok")
	h.req.ResumeID = "kiro-old"
	result := h.run(t)
	if result.ResumeID != "kiro-old" || result.Content != "Hello world" {
		t.Fatalf("result %+v", result)
	}
	_, messages := h.received(t)
	load, _ := json.Marshal(messages[2])
	for _, want := range []string{`"method":"session/load"`, `"sessionId":"kiro-old"`, `"additionalDirectories":[]`, `"mcpServers":[`} {
		if !strings.Contains(string(load), want) {
			t.Fatalf("load %s lacks %s", load, want)
		}
	}
}

func TestCancelSendsSessionCancelAndReportsCancelled(t *testing.T) {
	h := newHarness(t, "cancel")
	var once sync.Once
	h.rt.Subscribe(func(event string, _ json.RawMessage) {
		if event == "chat:chunk" {
			once.Do(func() { go registry.CancelProcess(h.rt, "s1", "w1") })
		}
	})
	start := time.Now()
	result := h.run(t)
	if !result.Cancelled || result.ResumeID != "kiro-1" {
		t.Fatalf("result %+v", result)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("cancel took %v", elapsed)
	}
	_, messages := h.received(t)
	if got := methods(messages); got[len(got)-1] != "session/cancel" {
		t.Fatalf("messages %v", got)
	}
	lines, err := store.ReadRunLog(h.rt, "s1", h.req.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(lines, "\n"), `"cancelled":true`) {
		t.Fatalf("run log %v", lines)
	}
}

func TestMissingCLIIsReported(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	impl, _ := backend.Lookup(model.BackendKiro)
	if _, err := impl.Run(context.Background(), rt, &backend.TurnRequest{SessionID: "s"}); err == nil || err.Error() != "Kiro CLI not installed" {
		t.Fatalf("err %v", err)
	}
}
