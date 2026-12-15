package copilot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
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
	copilotcli "github.com/coollabsio/jean/internal/cli/copilot"
	"github.com/coollabsio/jean/internal/core"
)

// The test binary doubles as a fake `copilot --acp --stdio`: the script
// installed as the managed Copilot binary re-executes it with
// JEAN_FAKE_COPILOT=1. It records its arguments, environment and every
// message it receives in JEAN_FAKE_COPILOT_RECORD, and plays the scenario in
// JEAN_FAKE_COPILOT_SCENARIO. Its replies follow copilot 1.0.124.
func TestMain(m *testing.M) {
	if os.Getenv("JEAN_FAKE_COPILOT") == "1" {
		runFakeCopilot()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runFakeCopilot() {
	record, err := os.OpenFile(os.Getenv("JEAN_FAKE_COPILOT_RECORD"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		os.Exit(3)
	}
	cwd, _ := os.Getwd()
	header, _ := json.Marshal(map[string]any{
		"args": os.Args[1:], "cwd": cwd, "session": os.Getenv("JEAN_SESSION_ID"),
		"worktree": os.Getenv("JEAN_WORKTREE_ID"), "depth": os.Getenv("JEAN_MCP_DEPTH"),
		"maxSubagents": os.Getenv("COPILOT_SUBAGENT_MAX_CONCURRENT"),
	})
	fmt.Fprintf(record, "%s\n", header)
	scenario := os.Getenv("JEAN_FAKE_COPILOT_SCENARIO")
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
			out = append(out, map[string]any{"value": v, "name": v})
		}
		return out
	}
	config := []any{
		map[string]any{"id": "mode", "category": "mode", "type": "select", "currentValue": modeAgent, "options": values(modeAgent, modePlan, "https://agentclientprotocol.com/protocol/session-modes#autopilot")},
		map[string]any{"id": "model", "category": "model", "type": "select", "currentValue": "claude-sonnet-5.5", "options": values("auto", "claude-sonnet-5.5", "gpt-6.1-terra")},
		map[string]any{"id": "reasoning_effort", "category": "thought_level", "type": "select", "currentValue": "medium", "options": values("low", "medium", "high", "xhigh", "max")},
		map[string]any{"id": "allow_all", "category": "permissions", "type": "select", "currentValue": "off", "options": values("off", "auto", "on")},
	}
	for {
		msg := read()
		id := msg["id"]
		params, _ := msg["params"].(map[string]any)
		switch msg["method"] {
		case "initialize":
			reply(id, map[string]any{"protocolVersion": 1,
				"authMethods": []any{map[string]any{"id": "copilot-login", "name": "Log in with Copilot CLI"}},
				"agentCapabilities": map[string]any{
					"loadSession":        true,
					"mcpCapabilities":    map[string]any{"http": true, "sse": true},
					"promptCapabilities": map[string]any{"image": true, "embeddedContext": true},
				}})
		case "session/new", "session/load":
			if scenario == "unauthenticated" {
				send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": "Authentication required"}})
				continue
			}
			if msg["method"] == "session/load" {
				reply(id, map[string]any{"configOptions": config})
			} else {
				reply(id, map[string]any{"sessionId": "copilot-1", "configOptions": config})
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
			update(sessionID, map[string]any{"sessionUpdate": "session_info_update", "title": "Do the task"})
			update(sessionID, map[string]any{"sessionUpdate": "usage_update", "used": 16337, "size": 200000})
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
				send(map[string]any{"jsonrpc": "2.0", "id": 77, "method": "session/request_permission", "params": map[string]any{
					"sessionId": sessionID,
					"toolCall":  map[string]any{"toolCallId": "t1", "title": "Run ls", "kind": "execute"},
					"options": []any{
						map[string]any{"kind": "allow_once", "optionId": "once"},
						map[string]any{"kind": "allow_always", "optionId": "always"},
						map[string]any{"kind": "reject_once", "optionId": "deny"},
					},
				}})
				read()
			}
			update(sessionID, map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed", "rawOutput": "a.txt"})
			update(sessionID, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "world "}})
			reply(id, map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 10, "outputTokens": 5, "totalTokens": 15}})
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
		t.Skip("the fake Copilot CLI is a shell script")
	}
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := copilotcli.BinaryPath(rt)
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(fmt.Sprintf("#!/bin/sh\nJEAN_FAKE_COPILOT=1 exec '%s' \"$@\"\n", self)), 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "record.jsonl")
	t.Setenv("JEAN_FAKE_COPILOT_RECORD", record)
	t.Setenv("JEAN_FAKE_COPILOT_SCENARIO", scenario)
	// Jean may run these tests itself: start from a clean Jean environment.
	t.Setenv("JEAN_MCP_DEPTH", "")
	t.Setenv("JEAN_SESSION_ID", "")
	t.Setenv("JEAN_WORKTREE_ID", "")
	t.Setenv("COPILOT_SUBAGENT_MAX_CONCURRENT", "")

	copilot := model.BackendCopilot
	writer, err := store.StartRun(rt, store.StartRunArgs{
		SessionID: "s1", WorktreeID: "w1", SessionName: "Copilot", UserMessageID: "u1", UserMessage: "hi", Backend: &copilot,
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

func (h *harness) runErr(t *testing.T) (*backend.TurnResult, error) {
	t.Helper()
	impl, err := backend.Lookup(model.BackendCopilot)
	if err != nil {
		t.Fatal(err)
	}
	return impl.Run(context.Background(), h.rt, h.req)
}

func (h *harness) run(t *testing.T) *backend.TurnResult {
	t.Helper()
	result, err := h.runErr(t)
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

// settings lists the configId=value pairs Jean set, in order, with the ACP
// mode URI shortened to its fragment.
func settings(messages []map[string]any) string {
	var out []string
	for _, m := range messages {
		if m["method"] == "session/set_config_option" {
			p := m["params"].(map[string]any)
			value := fmt.Sprint(p["value"])
			if _, fragment, ok := strings.Cut(value, "#"); ok {
				value = fragment
			}
			out = append(out, fmt.Sprintf("%v=%s", p["configId"], value))
		}
	}
	return strings.Join(out, " ")
}

func TestTurnStreamsPersistsAndConfiguresSession(t *testing.T) {
	h := newHarness(t, "ok")
	h.req.Model = "copilot/gpt-6.1-terra"
	high := model.EffortHigh
	h.req.Effort = &high
	h.req.MCPConfig = `{"mcpServers":{"jean":{"command":"/bin/jean-mcp","args":["--stdio"]}}}`
	var pids []int
	h.req.OnPID = func(pid int) { pids = append(pids, pid) }
	// Above Copilot's maximum: Jean sends 256.
	if err := os.WriteFile(filepath.Join(h.rt.DataDir, "preferences.json"), []byte(`{"copilot_max_concurrent_subagents":300}`), 0o644); err != nil {
		t.Fatal(err)
	}

	result := h.run(t)

	if result.Cancelled || result.ResumeID != "copilot-1" || result.Content != "Hello world" {
		t.Fatalf("result %+v", result)
	}
	if result.Usage == nil || result.Usage.InputTokens != 10 || result.Usage.OutputTokens != 5 {
		t.Fatalf("usage %+v", result.Usage)
	}
	if len(result.ToolCalls) != 1 || *result.ToolCalls[0].Output != "a.txt" {
		t.Fatalf("tools %+v", result.ToolCalls)
	}
	if len(pids) != 1 || pids[0] <= 0 {
		t.Fatalf("pids %v", pids)
	}

	header, messages := h.received(t)
	if got := fmt.Sprint(header["args"]); got != "[--acp --stdio]" {
		t.Fatalf("args %s", got)
	}
	if header["session"] != "s1" || header["worktree"] != "w1" || header["depth"] != "1" || header["maxSubagents"] != "256" {
		t.Fatalf("env %v", header)
	}
	if cwd, _ := filepath.EvalSymlinks(h.req.WorkingDir); header["cwd"] != cwd {
		t.Fatalf("cwd %v, want %s", header["cwd"], cwd)
	}
	// Jean never calls authenticate: it would open `copilot login`.
	want := "initialize session/new session/set_config_option session/set_config_option session/set_config_option session/set_config_option session/prompt"
	if got := strings.Join(methods(messages), " "); got != want {
		t.Fatalf("messages %s", got)
	}
	newSession, _ := json.Marshal(messages[1]["params"])
	if !strings.Contains(string(newSession), `{"args":["--stdio"],"command":"/bin/jean-mcp","env":[],"name":"jean"}`) {
		t.Fatalf("session/new %s", newSession)
	}
	if got := settings(messages); got != "mode=agent allow_all=off model=gpt-6.1-terra reasoning_effort=high" {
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
	message, err := parseRunToMessage(lines, &model.RunEntry{RunID: h.req.RunID})
	if err != nil || message.Content != "Hello world" || len(message.ToolCalls) != 1 || *message.Backend != model.BackendCopilot {
		t.Fatalf("history %+v %v", message, err)
	}

	metadata, err := store.LoadMetadata(h.rt, "s1")
	if err != nil {
		t.Fatal(err)
	}
	run := acpwire.FindRun(metadata, h.req.RunID)
	if metadata.CopilotSessionID == nil || *metadata.CopilotSessionID != "copilot-1" || run.CopilotSessionID == nil || *run.CopilotSessionID != "copilot-1" {
		t.Fatalf("session ids %v %v", metadata.CopilotSessionID, run.CopilotSessionID)
	}
	if run.Model == nil || *run.Model != "copilot/gpt-6.1-terra" {
		t.Fatalf("model %v", run.Model)
	}
	h.mu.Lock()
	events := strings.Join(h.events, "\n")
	h.mu.Unlock()
	if !strings.Contains(events, `chat:chunk {"session_id":"s1","worktree_id":"w1","content":"Hello "}`) {
		t.Fatalf("events:\n%s", events)
	}
	if registry.IsSessionActivelyManaged("s1") {
		t.Fatal("the turn left its cancel flag registered")
	}
}

func TestExecutionModesSetModeAndAllowAll(t *testing.T) {
	for _, c := range []struct{ mode, settings, answer string }{
		{"build", "mode=agent allow_all=off", ""},
		{"yolo", "mode=agent allow_all=on", `{"outcome":{"optionId":"once","outcome":"selected"}}`},
		{"plan", "mode=plan allow_all=off", `{"outcome":{"optionId":"deny","outcome":"selected"}}`},
	} {
		t.Run(c.mode, func(t *testing.T) {
			scenario := "permission"
			if c.answer == "" {
				scenario = "ok"
			}
			h := newHarness(t, scenario)
			h.req.ExecutionMode = c.mode
			h.req.Model = "copilot/auto"
			if result := h.run(t); result.Content != "Hello world" {
				t.Fatalf("result %+v", result)
			}
			header, messages := h.received(t)
			if header["maxSubagents"] != "" {
				t.Fatalf("unset limit sent %v", header["maxSubagents"])
			}
			if got := settings(messages); got != c.settings+" model=auto" {
				t.Fatalf("settings %s", got)
			}
			if c.answer == "" {
				return
			}
			for _, m := range messages {
				if id, ok := m["id"].(float64); ok && id == 77 && m["method"] == nil {
					if data, _ := json.Marshal(m["result"]); string(data) != c.answer {
						t.Fatalf("answer %s", data)
					}
					return
				}
			}
			t.Fatal("no permission answer")
		})
	}
}

func TestResumeLoadsTheSavedSession(t *testing.T) {
	h := newHarness(t, "ok")
	h.req.ResumeID = "copilot-old"
	result := h.run(t)
	if result.ResumeID != "copilot-old" || result.Content != "Hello world" {
		t.Fatalf("result %+v", result)
	}
	_, messages := h.received(t)
	load, _ := json.Marshal(messages[1])
	for _, want := range []string{`"method":"session/load"`, `"sessionId":"copilot-old"`, `"mcpServers":[`} {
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
	if !result.Cancelled || result.ResumeID != "copilot-1" {
		t.Fatalf("result %+v", result)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("cancel took %v", elapsed)
	}
	_, messages := h.received(t)
	if got := methods(messages); got[len(got)-1] != "session/cancel" {
		t.Fatalf("messages %v", got)
	}
}

func TestAuthErrorsPointToCopilotLogin(t *testing.T) {
	h := newHarness(t, "unauthenticated")
	_, err := h.runErr(t)
	if err == nil || !strings.Contains(err.Error(), "Authentication required") || !strings.Contains(err.Error(), "run `copilot login`") {
		t.Fatalf("err %v", err)
	}
	if withLoginHint(errors.New("Copilot ACP closed")).Error() != "Copilot ACP closed" {
		t.Fatal("hint added to an unrelated error")
	}
}

func TestMissingCLIIsReported(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	impl, _ := backend.Lookup(model.BackendCopilot)
	if _, err := impl.Run(context.Background(), rt, &backend.TurnRequest{SessionID: "s"}); err == nil || err.Error() != "Copilot CLI not installed" {
		t.Fatalf("err %v", err)
	}
}
