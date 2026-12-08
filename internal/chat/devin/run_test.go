package devin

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
	devincli "github.com/coollabsio/jean/internal/cli/devin"
	"github.com/coollabsio/jean/internal/core"
)

// The test binary doubles as a fake `devin acp`: the script installed as the
// managed Devin binary re-executes it with JEAN_FAKE_DEVIN=1. It records its
// arguments, environment and every message it receives in
// JEAN_FAKE_DEVIN_RECORD, and plays the scenario in JEAN_FAKE_DEVIN_SCENARIO.
func TestMain(m *testing.M) {
	if os.Getenv("JEAN_FAKE_DEVIN") == "1" {
		runFakeDevin()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runFakeDevin() {
	record, err := os.OpenFile(os.Getenv("JEAN_FAKE_DEVIN_RECORD"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		os.Exit(3)
	}
	cwd, _ := os.Getwd()
	header, _ := json.Marshal(map[string]any{
		"args": os.Args[1:], "cwd": cwd, "session": os.Getenv("JEAN_SESSION_ID"),
		"worktree": os.Getenv("JEAN_WORKTREE_ID"), "depth": os.Getenv("JEAN_MCP_DEPTH"),
	})
	fmt.Fprintf(record, "%s\n", header)
	scenario := os.Getenv("JEAN_FAKE_DEVIN_SCENARIO")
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
	config := []any{
		map[string]any{"id": "mode", "category": "mode", "type": "select", "currentValue": "plan",
			"options": []any{map[string]any{"value": "plan"}, map[string]any{"value": "accept-edits"}, map[string]any{"value": "bypass"}}},
		map[string]any{"id": "model", "category": "model", "type": "select", "currentValue": "swe-2-high",
			"options": []any{map[string]any{"value": "swe-2-high"}, map[string]any{"value": "fast-1"}}},
		map[string]any{"id": "thought_level", "type": "select", "currentValue": "high",
			"options": []any{map[string]any{"value": "medium"}, map[string]any{"value": "high"}}},
	}
	for {
		msg := read()
		id := msg["id"]
		params, _ := msg["params"].(map[string]any)
		switch msg["method"] {
		case "initialize":
			reply(id, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
				"loadSession":        true,
				"promptCapabilities": map[string]any{"image": true, "embeddedContext": true},
			}})
		case "session/new", "session/load":
			// A client method Jean does not offer must be rejected.
			send(map[string]any{"jsonrpc": "2.0", "id": "fs-1", "method": "fs/read_text_file", "params": map[string]any{}})
			read()
			sessionID := "devin-1"
			if loaded, ok := params["sessionId"].(string); ok {
				sessionID = loaded
			}
			if scenario == "cloud" {
				reply(id, map[string]any{"sessionId": sessionID})
			} else {
				reply(id, map[string]any{"sessionId": sessionID, "configOptions": config})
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
			update(sessionID, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Read", "rawInput": map[string]any{"path": "a.txt"}})
			if scenario == "permission" {
				send(map[string]any{"jsonrpc": "2.0", "id": 77, "method": "session/request_permission", "params": map[string]any{
					"sessionId": sessionID,
					"toolCall":  map[string]any{"toolCallId": "t1", "title": "Read a.txt", "rawInput": map[string]any{"path": "a.txt"}},
					"options": []any{
						map[string]any{"kind": "allow_once", "optionId": "once"},
						map[string]any{"kind": "allow_always", "optionId": "always"},
						map[string]any{"kind": "reject_once", "optionId": "deny"},
					},
				}})
				read()
			}
			update(sessionID, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed", "rawOutput": "contents"})
			update(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "world "}})
			reply(id, map[string]any{"stopReason": "end_turn", "_meta": map[string]any{"usage": map[string]any{"inputTokens": 10, "outputTokens": 5}}})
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
		t.Skip("the fake Devin CLI is a shell script")
	}
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := devincli.BinaryPath(rt)
	mustWriteFile(t, script, fmt.Sprintf("#!/bin/sh\nJEAN_FAKE_DEVIN=1 exec '%s' \"$@\"\n", self))
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("JEAN_FAKE_DEVIN_RECORD", record)
	t.Setenv("JEAN_FAKE_DEVIN_SCENARIO", scenario)
	// Jean may run these tests itself: start from a clean Jean environment.
	t.Setenv("JEAN_MCP_DEPTH", "")
	t.Setenv("JEAN_SESSION_ID", "")
	t.Setenv("JEAN_WORKTREE_ID", "")

	devin := model.BackendDevin
	writer, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: "s1", WorktreeID: "w1", SessionName: "Devin", UserMessageID: "u1", UserMessage: "hi", Backend: &devin,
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

func (h *harness) run(t *testing.T) *backend.TurnResult {
	t.Helper()
	impl, err := backend.Lookup(model.BackendDevin)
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

func (h *harness) eventLines() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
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

func TestLocalTurnStreamsPersistsAndConfiguresSession(t *testing.T) {
	h := newHarness(t, "ok")
	h.req.Model = "devin/swe-2-medium"
	h.req.MCPConfig = `{"mcpServers":{"jean":{"command":"/bin/jean-mcp","args":["--stdio"]},"off":{"disabled":true}}}`
	h.req.Devin.ConfigOverrides = map[string]string{"model": "ignored-locally"}
	var pids []int
	h.req.OnPID = func(pid int) { pids = append(pids, pid) }

	result := h.run(t)

	if result.Cancelled || result.ResumeID != "devin-1" || result.Content != "Hello world" || result.PID != 0 {
		t.Fatalf("result %+v", result)
	}
	if result.Usage == nil || result.Usage.InputTokens != 10 || result.Usage.OutputTokens != 5 {
		t.Fatalf("usage %+v", result.Usage)
	}
	if len(result.ToolCalls) != 1 || *result.ToolCalls[0].Output != "contents" || len(result.ContentBlocks) != 4 {
		t.Fatalf("tools %+v blocks %+v", result.ToolCalls, result.ContentBlocks)
	}
	if len(pids) != 1 || pids[0] <= 0 {
		t.Fatalf("pids %v", pids)
	}

	header, messages := h.received(t)
	if got := fmt.Sprint(header["args"]); got != "[acp --model swe-2-medium]" {
		t.Fatalf("args %s", got)
	}
	if header["session"] != "s1" || header["worktree"] != "w1" || header["depth"] != "1" {
		t.Fatalf("env %v", header)
	}
	if cwd, _ := filepath.EvalSymlinks(h.req.WorkingDir); header["cwd"] != cwd {
		t.Fatalf("cwd %v, want %s", header["cwd"], cwd)
	}
	want := "initialize session/new response:fs-1 session/set_config_option session/set_config_option session/set_config_option session/prompt"
	if got := strings.Join(methods(messages), " "); got != want {
		t.Fatalf("messages %s", got)
	}
	if rejection := messages[2]["error"].(map[string]any); rejection["code"] != float64(-32601) {
		t.Fatalf("rejection %v", messages[2])
	}
	newSession := messages[1]["params"].(map[string]any)
	servers, _ := json.Marshal(newSession["mcpServers"])
	if !strings.Contains(string(servers), `"name":"agent-browser"`) || !strings.Contains(string(servers), `{"args":["--stdio"],"command":"/bin/jean-mcp","env":[],"name":"jean"}`) || strings.Contains(string(servers), `"off"`) {
		t.Fatalf("mcpServers %s", servers)
	}
	// Mode first, then the model family and the thinking level of the
	// variant; the cloud-only model override is ignored.
	var settings []string
	for _, m := range messages[3:6] {
		p := m["params"].(map[string]any)
		settings = append(settings, fmt.Sprintf("%v=%v", p["configId"], p["value"]))
	}
	if got := strings.Join(settings, " "); got != "mode=accept-edits model=swe-2-high thought_level=medium" {
		t.Fatalf("settings %s", got)
	}
	promptText := messages[6]["params"].(map[string]any)["prompt"].([]any)[0].(map[string]any)["text"]
	if promptText != "<system_instructions>\nBe brief.\n</system_instructions>\n\nDo the task" {
		t.Fatalf("prompt %q", promptText)
	}

	// The run log holds the init line, this session's updates, and the result.
	lines, err := store.ReadRunLog(h.rt, "s1", h.req.RunID)
	if err != nil {
		t.Fatal(err)
	}
	logText := strings.Join(lines, "\n")
	if !strings.Contains(logText, `{"session_id":"devin-1","subtype":"init","type":"system"}`) ||
		!strings.Contains(logText, `{"cancelled":false,"session_id":"devin-1","type":"result","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"input_tokens":10,"output_tokens":5}}`) ||
		strings.Contains(logText, "ignored") {
		t.Fatalf("run log:\n%s", logText)
	}
	message, err := parseRunToMessage(lines, &model.RunEntry{RunID: h.req.RunID})
	if err != nil || message.Content != "Hello world" || len(message.ToolCalls) != 1 {
		t.Fatalf("history %+v %v", message, err)
	}

	metadata, err := store.LoadMetadata(h.rt, "s1")
	if err != nil {
		t.Fatal(err)
	}
	run := acpwire.FindRun(metadata, h.req.RunID)
	if metadata.DevinSessionID == nil || *metadata.DevinSessionID != "devin-1" || run.DevinSessionID == nil || *run.DevinSessionID != "devin-1" {
		t.Fatalf("session ids %v %v", metadata.DevinSessionID, run.DevinSessionID)
	}
	if run.Model == nil || *run.Model != "devin/swe-2-high" || !strings.Contains(string(metadata.DevinConfigOptions), `"currentValue":"medium"`) {
		t.Fatalf("model %v config %s", run.Model, metadata.DevinConfigOptions)
	}

	events := strings.Join(h.eventLines(), "\n")
	for _, want := range []string{
		`chat:thinking {"session_id":"s1","worktree_id":"w1","content":"Thinking"}`,
		`chat:chunk {"session_id":"s1","worktree_id":"w1","content":"Hello "}`,
		`chat:tool_use {"session_id":"s1","worktree_id":"w1","id":"t1","name":"Read","input":{"path":"a.txt"}}`,
		`chat:tool_block {"session_id":"s1","worktree_id":"w1","tool_call_id":"t1"}`,
		`chat:tool_result {"session_id":"s1","worktree_id":"w1","tool_use_id":"t1","output":"contents","is_error":false}`,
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

func TestPermissionRequestsUseTheCodexApprovalUI(t *testing.T) {
	h := newHarness(t, "permission")
	impl, _ := backend.Capability[backend.CodexApprovalResponder](model.BackendDevin)
	h.rt.Subscribe(func(event string, payload json.RawMessage) {
		if event != "chat:codex_command_approval_request" {
			return
		}
		var request struct {
			Request struct {
				RPCID uint64 `json:"rpc_id"`
			} `json:"request"`
		}
		_ = json.Unmarshal(payload, &request)
		go func() {
			if handled, err := impl.RespondCodexApproval(h.rt, "s1", request.Request.RPCID, json.RawMessage(`{"decision":"accept"}`)); !handled || err != nil {
				t.Errorf("respond: handled %v err %v", handled, err)
			}
		}()
	})

	result := h.run(t)
	if result.Cancelled || result.Content != "Hello world" {
		t.Fatalf("result %+v", result)
	}
	_, messages := h.received(t)
	var answer map[string]any
	for _, m := range messages {
		if id, ok := m["id"].(float64); ok && id == 77 {
			answer = m
		}
	}
	if got, _ := json.Marshal(answer["result"]); string(got) != `{"outcome":{"optionId":"once","outcome":"selected"}}` {
		t.Fatalf("answer %s", got)
	}
	events := strings.Join(h.eventLines(), "\n")
	if !strings.Contains(events, `"available_decisions":["cancel","accept","decline"]`) ||
		!strings.Contains(events, `"additional_permissions":{"path":"a.txt"}`) ||
		!strings.Contains(events, `"command":"Read a.txt"`) ||
		!strings.Contains(events, "chat:devin_permission_resolved") {
		t.Fatalf("events:\n%s", events)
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
	if !result.Cancelled || result.ResumeID != "devin-1" {
		t.Fatalf("result %+v", result)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("cancel took %v", elapsed)
	}
	_, messages := h.received(t)
	if got := methods(messages); got[len(got)-1] != "session/cancel" {
		t.Fatalf("messages %v", got)
	}
	metadata, err := store.LoadMetadata(h.rt, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if metadata.DevinSessionID == nil || *metadata.DevinSessionID != "devin-1" {
		t.Fatalf("session id %v", metadata.DevinSessionID)
	}
}

func TestCloudTurnSendsNoHostPathsAndResumes(t *testing.T) {
	h := newHarness(t, "cloud")
	h.req.Devin.Location = model.DevinCloud
	h.req.ResumeID = "devin-old"
	h.req.Model = "devin/remote-model"
	h.req.ExecutionMode = "plan"
	h.req.MCPConfig = `{"mcpServers":{"jean":{"command":"/bin/jean-mcp"}}}`
	attachment := filepath.Join(h.req.WorkingDir, "notes.txt")
	mustWriteFile(t, attachment, "local notes")
	h.req.Message = "[File: notes.txt - Use the Read tool to view this file]"

	result := h.run(t)
	if result.ResumeID != "devin-old" || result.Content != "Hello world" {
		t.Fatalf("result %+v", result)
	}
	header, messages := h.received(t)
	if got := fmt.Sprint(header["args"]); got != "[acp --cloud]" || header["session"] != "" {
		t.Fatalf("header %v", header)
	}
	load, _ := json.Marshal(messages[1])
	if !strings.Contains(string(load), `"method":"session/load"`) || !strings.Contains(string(load), `"cwd":"/"`) ||
		!strings.Contains(string(load), `"mcpServers":[]`) || !strings.Contains(string(load), `"sessionId":"devin-old"`) {
		t.Fatalf("load %s", load)
	}
	// Without mode controls the cloud session keeps its remote defaults.
	if got := strings.Join(methods(messages), " "); got != "initialize session/load response:fs-1 session/prompt" {
		t.Fatalf("messages %s", got)
	}
	prompt, _ := json.Marshal(messages[3]["params"])
	if !strings.Contains(string(prompt), "Plan only.") || !strings.Contains(string(prompt), `"text":"local notes"`) {
		t.Fatalf("prompt %s", prompt)
	}
}

func TestFailedSessionLoadIsAnError(t *testing.T) {
	h := newHarness(t, "ok")
	h.req.Devin.ConfigOverrides = map[string]string{"speed": "fast"}
	impl, _ := backend.Lookup(model.BackendDevin)
	_, err := impl.Run(context.Background(), h.rt, h.req)
	if err == nil || err.Error() != "Devin does not expose the requested 'speed' setting." {
		t.Fatalf("err %v", err)
	}
	if registry.IsSessionActivelyManaged("s1") {
		t.Fatal("a failed turn left its cancel flag registered")
	}
}

func TestMissingCLIIsReported(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	impl, _ := backend.Lookup(model.BackendDevin)
	if _, err := impl.Run(context.Background(), rt, &backend.TurnRequest{SessionID: "s"}); err == nil || err.Error() != "Devin CLI not installed" {
		t.Fatalf("err %v", err)
	}
}
