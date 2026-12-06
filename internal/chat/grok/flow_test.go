package grok

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const fakeAgentEnv = "JEAN_TEST_FAKE_GROK"

// TestMain lets the test binary act as Jean's detached host (it relaunches
// itself with HostArg) and as the fake `grok` CLI.
func TestMain(m *testing.M) {
	if os.Getenv(fakeAgentEnv) != "" {
		fakeGrok(os.Args[1:])
		os.Exit(0)
	}
	if handled, err := core.RunHostMode(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeGrok is the `grok` CLI: `--version`, a headless one-shot
// (`--prompt-file`), or `agent stdio` speaking enough ACP. Every argv and
// received line goes to $JEAN_TEST_FAKE_GROK_LOG. $JEAN_TEST_FAKE_GROK_MODE
// picks the prompt behavior: "" (text, an approved shell tool run through a
// Jean terminal, usage), "hang" (partial text, then wait for
// session/cancel), "fail" (a JSON-RPC rate-limit error), "plan" (plan text
// after a rejected edit and a refused file write).
func fakeGrok(args []string) {
	logFile, _ := os.OpenFile(os.Getenv("JEAN_TEST_FAKE_GROK_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	record := func(line string) {
		if logFile != nil {
			logFile.WriteString(line + "\n")
		}
	}
	record("ARGV " + strings.Join(args, " "))
	if slices.Contains(args, "--version") {
		fmt.Println("grok 1.0.0")
		return
	}
	if slices.Contains(args, "--prompt-file") {
		fmt.Println(`{"stopReason":"end_turn","structuredOutput":{"title":"x"}}`)
		return
	}
	mode := os.Getenv("JEAN_TEST_FAKE_GROK_MODE")
	out := bufio.NewWriter(os.Stdout)
	var outMu sync.Mutex
	send := func(v any) {
		data, _ := json.Marshal(v)
		outMu.Lock()
		out.Write(append(data, '\n'))
		out.Flush()
		outMu.Unlock()
	}
	update := func(u map[string]any) {
		send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "grok-1", "update": u}})
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<24)
	next := func() map[string]any {
		for in.Scan() {
			record(in.Text())
			var msg map[string]any
			if json.Unmarshal(in.Bytes(), &msg) == nil {
				return msg
			}
		}
		os.Exit(0)
		return nil
	}
	// call sends a client request and returns its response, answering
	// interjections on the way.
	var promptID any
	cancelled := false
	call := func(id int, method string, params map[string]any) map[string]any {
		send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		for {
			msg := next()
			if n, ok := msg["id"].(float64); ok && int(n) == id && msg["method"] == nil {
				return msg
			}
		}
	}
	cwd := ""
	for {
		msg := next()
		id := msg["id"]
		params, _ := msg["params"].(map[string]any)
		switch msg["method"] {
		case "initialize":
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"authMethods": []any{map[string]any{"id": "cached_token"}}}})
		case "authenticate", "_x.ai/interject":
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		case "session/new":
			cwd, _ = params["cwd"].(string)
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "grok-1"}})
		case "session/load":
			cwd, _ = params["cwd"].(string)
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		case "session/cancel":
			if promptID != nil && !cancelled {
				cancelled = true
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": " (stopped)"}})
				send(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]any{"stopReason": "cancelled"}})
			}
		case "session/prompt":
			promptID, cancelled = id, false
			switch mode {
			case "hang":
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "partial"}})
				continue
			case "fail":
				send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": 429, "message": "Rate limit exceeded"}})
				continue
			case "plan":
				permission := call(900, "session/request_permission", map[string]any{
					"toolCall": map[string]any{"kind": "edit", "title": "Edit main.go"},
					"options":  []any{map[string]any{"kind": "allow_once", "optionId": "yes"}, map[string]any{"kind": "reject_once", "optionId": "no"}},
				})
				record(fmt.Sprintf("PERMISSION %v", permission["result"]))
				write := call(901, "fs/write_text_file", map[string]any{"path": filepath.Join(cwd, "x.txt"), "content": "x"})
				record(fmt.Sprintf("WRITE %v", write["error"]))
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "# Cache Implementation Plan\n\n## Steps\n\n1. Add an LRU cache in front of the user lookup in internal/users/lookup.go\n2. Invalidate entries when a user is renamed or deleted\n3. Add tests that cover hits, misses, and invalidation\n4. Measure the hit rate on the staging dataset and report it\n"}})
				send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				continue
			}
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Hello"}})
			update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "echo hi", "kind": "execute", "rawInput": map[string]any{"command": "echo hi"}})
			permission := call(900, "session/request_permission", map[string]any{
				"toolCall": map[string]any{"kind": "execute", "title": "echo hi"},
				"options":  []any{map[string]any{"kind": "allow_once", "optionId": "yes"}, map[string]any{"kind": "reject_once", "optionId": "no"}},
			})
			record(fmt.Sprintf("PERMISSION %v", permission["result"]))
			created := call(901, "terminal/create", map[string]any{"command": "echo hi", "cwd": cwd})
			terminalID, _ := created["result"].(map[string]any)["terminalId"].(string)
			call(902, "terminal/wait_for_exit", map[string]any{"terminalId": terminalID})
			output := call(903, "terminal/output", map[string]any{"terminalId": terminalID})
			call(904, "terminal/release", map[string]any{"terminalId": terminalID})
			text, _ := output["result"].(map[string]any)["output"].(string)
			update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "kind": "execute", "title": "echo hi", "status": "completed", "rawOutput": map[string]any{"output": text}})
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Done."}})
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn", "_meta": map[string]any{"inputTokens": 5, "outputTokens": 2}}})
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readFileQuiet(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

type harness struct {
	rt       *core.Runtime
	cliPath  string
	agentLog string
	mu       sync.Mutex
	events   []string
}

// newHarness puts a fake `grok` (this test binary) first on PATH, points
// HOME at a temp dir (Grok's config.toml), and records every event. Its data
// dir is short so the host socket path stays under the sun_path limit.
func newHarness(t *testing.T) *harness {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI scripts need a Unix shell")
	}
	dataDir, err := os.MkdirTemp("", "jg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dataDir) })
	rt, err := core.NewRuntime(dataDir, "")
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	h := &harness{rt: rt, cliPath: filepath.Join(bin, "grok"), agentLog: filepath.Join(t.TempDir(), "agent.log")}
	writeFile(t, h.cliPath, "#!/bin/sh\n"+fakeAgentEnv+"=1 exec '"+exe+"' \"$@\"\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("JEAN_TEST_FAKE_GROK_LOG", h.agentLog)
	t.Setenv("JEAN_TEST_FAKE_GROK_MODE", "")
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		h.mu.Lock()
		h.events = append(h.events, event+" "+string(payload))
		h.mu.Unlock()
	})
	t.Cleanup(unsubscribe)
	return h
}

func (h *harness) eventLog() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.events, "\n")
}

// startRun creates the session's running run as send_chat_message does and
// returns its log path and id.
func (h *harness) startRun(t *testing.T, sessionID, mode string) (string, string) {
	t.Helper()
	b := model.BackendGrok
	m := mode
	writer, err := store.StartRun(h.rt, store.StartRunArgs{SessionID: sessionID, WorktreeID: "wt", SessionName: "S", UserMessageID: "u-" + sessionID, UserMessage: "go", ExecutionMode: &m, Backend: &b})
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	path, err := store.RunLogPath(h.rt, sessionID, writer.RunID())
	if err != nil {
		t.Fatal(err)
	}
	return path, writer.RunID()
}

// finishRun completes a run as the orchestrator does after a turn.
func (h *harness) finishRun(t *testing.T, sessionID, runID string) {
	t.Helper()
	writer, err := store.ResumeRunLogWriter(h.rt, sessionID, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := writer.Complete("a-"+runID, nil, nil); err != nil {
		t.Fatal(err)
	}
}

// request is a turn request whose OnPID stores the pid on the run, as the
// orchestrator's pid callback does.
func (h *harness) request(t *testing.T, sessionID, runID, output, mode string) *backend.TurnRequest {
	return &backend.TurnRequest{
		SessionID: sessionID, WorktreeID: "wt", WorkingDir: t.TempDir(), RunID: runID, OutputFile: output,
		Message: "go", ExecutionMode: mode,
		OnPID: func(pid int) {
			value := uint32(pid)
			_ = store.WithExistingMetadataMut(h.rt, sessionID, func(metadata *model.SessionMetadata) {
				metadata.FindRun(runID).PID = &value
			})
		},
	}
}

// retireOnCleanup stops the session's warm host when the test ends.
func (h *harness) retireOnCleanup(t *testing.T, sessionID string) {
	t.Cleanup(func() { retireHost(socketPath(h.rt.DataDir, sessionID)) })
}

func (h *harness) approveWhenAsked(t *testing.T, sessionID, option string) {
	go func() {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if requests, _ := acp.GetRequests(h.rt, sessionID); len(requests) > 0 {
				if err := acp.Respond(h.rt, sessionID, requests[0].RequestID, option); err != nil {
					t.Errorf("Respond: %v", err)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Error("no ACP approval request appeared")
	}()
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestDetachedHostTurnApprovesRunsTerminalAndStaysWarm(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	h := newHarness(t)
	h.retireOnCleanup(t, "sess-1")
	output, run1 := h.startRun(t, "sess-1", "supervised")
	h.approveWhenAsked(t, "sess-1", "yes")
	effort := model.EffortUltracode
	req := h.request(t, "sess-1", run1, output, "supervised")
	req.Model, req.Effort, req.SystemPrompt = "grok-4.6", &effort, "be brief"
	result, err := grokBackend{}.Run(context.Background(), h.rt, req)
	if err != nil {
		t.Fatal(err)
	}
	// The host does not persist JSON-RPC responses, so the prompt result's
	// usage never reaches the tail (as in Rust).
	if result.Content != "HelloDone." || result.ResumeID != "grok-1" || result.Cancelled || result.Usage != nil || result.PID == 0 {
		t.Fatalf("result = %+v", result)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].Output == nil || *result.ToolCalls[0].Output != "hi\n" {
		t.Fatalf("tools = %+v", result.ToolCalls)
	}
	agent := readFile(t, h.agentLog)
	for _, want := range []string{
		"ARGV --no-auto-update --no-plan --permission-mode default agent --no-leader --model grok-4.6 --reasoning-effort max stdio",
		`"method":"authenticate","params":{"_meta":{"headless":true},"methodId":"cached_token"}`,
		`"method":"initialize","params":{"clientCapabilities":{"terminal":true},"protocolVersion":1}`,
		`"method":"session/new","params":{"cwd":"` + req.WorkingDir + `","mcpServers":[]}`,
		"be brief\\n\\nYou are in BUILD MODE.",
		"PERMISSION map[outcome:map[optionId:yes outcome:selected]]",
		`"result":{"terminalId":"grok-terminal-1"}`,
		`"result":{"exitCode":0,"signal":null}`,
	} {
		if !strings.Contains(agent, want) {
			t.Errorf("agent log lacks %s\n%s", want, agent)
		}
	}
	events := h.eventLog()
	for _, want := range []string{
		`chat:tool_use {"session_id":"sess-1","worktree_id":"wt","id":"t1"`,
		`chat:tool_result {"session_id":"sess-1","worktree_id":"wt","tool_use_id":"t1","output":"hi\n"}`,
		`chat:acp_permissions_changed {"session_id":"sess-1","worktree_id":"wt"}`,
		`chat:done {"content":"` + strings.ReplaceAll(result.Content, "\n", `\n`) + `","session_id":"sess-1","waiting_for_plan":false,"worktree_id":"wt"}`,
	} {
		if !strings.Contains(events, want) {
			t.Errorf("events lack %s\n%s", want, events)
		}
	}
	if registry.IsSessionActivelyManaged("sess-1") {
		t.Fatal("process still registered after the turn")
	}
	if requests, _ := acp.GetRequests(h.rt, "sess-1"); len(requests) != 0 {
		t.Fatalf("approval still pending: %+v", requests)
	}
	// The run log rebuilds the same message.
	lines, err := store.ReadRunLog(h.rt, "sess-1", run1)
	if err != nil {
		t.Fatal(err)
	}
	message, err := parseGrokRunToMessage(lines, &model.RunEntry{RunID: run1})
	if err != nil || message.Content != result.Content || len(message.ToolCalls) != 1 {
		t.Fatalf("history = %+v, %v", message, err)
	}
	record, ok := readHostRecord(socketPath(h.rt.DataDir, "sess-1"))
	if !ok || !record.KeepWarm || record.SessionID != "grok-1" || int(record.PID) != result.PID {
		t.Fatalf("host record = %+v %v", record, ok)
	}
	if !platform.IsProcessAlive(result.PID) {
		t.Fatal("warm host exited after the turn")
	}

	// The follow-up turn reuses the warm host and writes to its own run log.
	h.finishRun(t, "sess-1", run1)
	output2, run2 := h.startRun(t, "sess-1", "supervised")
	h.approveWhenAsked(t, "sess-1", "yes")
	req2 := h.request(t, "sess-1", run2, output2, "supervised")
	req2.Model, req2.Effort, req2.SystemPrompt, req2.ResumeID, req2.WorkingDir = "grok-4.6", &effort, "be brief", "grok-1", req.WorkingDir
	result2, err := grokBackend{}.Run(context.Background(), h.rt, req2)
	if err != nil {
		t.Fatal(err)
	}
	if result2.PID != result.PID || result2.Content != result.Content {
		t.Fatalf("second turn = %+v (first pid %d)", result2, result.PID)
	}
	if n := strings.Count(readFile(t, h.agentLog), `"method":"initialize"`); n != 1 {
		t.Fatalf("Grok initialized %d times", n)
	}
	if log2 := readFile(t, output2); !strings.Contains(log2, "\n"+`{"session_id":"grok-1","type":"session"}`) || !strings.Contains(log2, `{"session_id":"grok-1","type":"result"}`) {
		t.Fatalf("second run log:\n%s", log2)
	}
}

func TestDetachedSteerAndAbortKeepTheHostWarm(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	h := newHarness(t)
	h.retireOnCleanup(t, "sess-2")
	t.Setenv("JEAN_TEST_FAKE_GROK_MODE", "hang")
	output, run := h.startRun(t, "sess-2", "yolo")
	type outcome struct {
		result *backend.TurnResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := grokBackend{}.Run(context.Background(), h.rt, h.request(t, "sess-2", run, output, "yolo"))
		done <- outcome{result, err}
	}()
	waitFor(t, "partial text", func() bool { return strings.Contains(readFileQuiet(output), "partial") })
	if err := (grokBackend{}).Steer(context.Background(), h.rt, backend.SteerRequest{WorktreeID: "wt", SessionID: "sess-2", Text: "  also tests  "}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "interjection", func() bool {
		return strings.Contains(readFileQuiet(h.agentLog), `"method":"_x.ai/interject","params":{"interjectionId":"jean-steer-host-`)
	})
	if agent := readFile(t, h.agentLog); !strings.Contains(agent, `"sessionId":"grok-1","text":"also tests"}`) {
		t.Fatalf("interjection:\n%s", agent)
	}
	if !strings.Contains(readFile(t, output), `{"text":"  also tests  ","type":"steered_user_message"}`) {
		t.Fatalf("steer not in run log:\n%s", readFile(t, output))
	}
	if !strings.Contains(h.eventLog(), `chat:steered`) {
		t.Fatal("no chat:steered")
	}
	if !abortHost(h.rt, "sess-2", run) {
		t.Fatal("abort not sent")
	}
	var got outcome
	select {
	case got = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("turn did not end after abort")
	}
	if got.err != nil || !got.result.Cancelled || got.result.Content != "partial (stopped)" {
		t.Fatalf("result = %+v, %v", got.result, got.err)
	}
	if !strings.Contains(readFile(t, h.agentLog), `"method":"session/cancel","params":{"sessionId":"grok-1"}`) {
		t.Fatal("session/cancel not sent")
	}
	if strings.Contains(h.eventLog(), "chat:done") {
		t.Fatal("cancelled turn emitted chat:done")
	}
	if !platform.IsProcessAlive(got.result.PID) {
		t.Fatal("abort killed the warm host")
	}
	// The run is still Running in metadata (the orchestrator finishes it),
	// but its process is gone.
	err := grokBackend{}.Steer(context.Background(), h.rt, backend.SteerRequest{SessionID: "sess-2", Text: "x"})
	if err == nil || err.Error() != "No active Grok turn for session: sess-2" {
		t.Fatalf("steer after the turn: %v", err)
	}
}

func TestDetachedPromptErrorSurfacesChatError(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	h := newHarness(t)
	h.retireOnCleanup(t, "sess-3")
	t.Setenv("JEAN_TEST_FAKE_GROK_MODE", "fail")
	output, run := h.startRun(t, "sess-3", "yolo")
	_, err := grokBackend{}.Run(context.Background(), h.rt, h.request(t, "sess-3", run, output, "yolo"))
	if err == nil || !strings.Contains(err.Error(), "rate limit") && !strings.Contains(err.Error(), "Rate limit") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(h.eventLog(), `chat:error {"session_id":"sess-3","worktree_id":"wt","error":`) || strings.Contains(h.eventLog(), "chat:done") {
		t.Fatalf("events:\n%s", h.eventLog())
	}
	log := readFile(t, output)
	if !strings.Contains(log, `"type":"error"`) || strings.Contains(log, `"type":"result"`) {
		t.Fatalf("run log needs exactly an error marker:\n%s", log)
	}
}

func TestAttachedPlanTurnRejectsEditsAndInjectsPlan(t *testing.T) {
	h := newHarness(t)
	t.Setenv("JEAN_TEST_FAKE_GROK_MODE", "plan")
	output, run := h.startRun(t, "sess-4", "plan")
	t.Cleanup(func() {
		connsMu.Lock()
		conn := conns["sess-4"]
		connsMu.Unlock()
		if conn != nil {
			dropConn("sess-4", conn)
		}
	})
	req := h.request(t, "sess-4", run, output, "plan")
	response, pid, err := executeAttached(h.rt, turn{TurnRequest: req, cliPath: h.cliPath, args: buildAgentArgs("", "plan", ""), prepared: buildMessage("go", "", "plan")})
	if err != nil {
		t.Fatal(err)
	}
	if pid == 0 || response.SessionID != "grok-1" || !strings.HasPrefix(response.Content, "# Cache Implementation Plan") {
		t.Fatalf("response = %+v", response)
	}
	last := response.ToolCalls[len(response.ToolCalls)-1]
	if last.ID != "grok-plan" || last.Name != "ExitPlanMode" {
		t.Fatalf("plan tool missing: %+v", response.ToolCalls)
	}
	agent := readFile(t, h.agentLog)
	for _, want := range []string{
		"ARGV --no-auto-update --no-plan --permission-mode default agent --leader stdio",
		"PERMISSION map[outcome:map[optionId:no outcome:selected]]",
		"WRITE map[code:-32000 message:File writes are disabled in plan mode]",
	} {
		if !strings.Contains(agent, want) {
			t.Errorf("agent log lacks %s\n%s", want, agent)
		}
	}
	if _, err := os.Stat(filepath.Join(req.WorkingDir, "x.txt")); err == nil {
		t.Fatal("plan mode wrote a file")
	}
	events := h.eventLog()
	if !strings.Contains(events, `"name":"ExitPlanMode"`) || !strings.Contains(events, `"waiting_for_plan":true`) {
		t.Fatalf("events:\n%s", events)
	}
	// The next turn reuses the live connection.
	h.finishRun(t, "sess-4", run)
	output2, run2 := h.startRun(t, "sess-4", "plan")
	req2 := h.request(t, "sess-4", run2, output2, "plan")
	req2.WorkingDir = req.WorkingDir
	_, pid2, err := executeAttached(h.rt, turn{TurnRequest: req2, cliPath: h.cliPath, args: buildAgentArgs("", "plan", ""), prepared: "again"})
	if err != nil || pid2 != pid {
		t.Fatalf("second turn pid %d (first %d), %v", pid2, pid, err)
	}
}

func TestAttachedSteerAndCancel(t *testing.T) {
	h := newHarness(t)
	t.Setenv("JEAN_TEST_FAKE_GROK_MODE", "hang")
	detachedHosts = false
	t.Cleanup(func() { detachedHosts = runtime.GOOS != "windows" })
	output, run := h.startRun(t, "sess-5", "yolo")
	done := make(chan *backend.TurnResult, 1)
	go func() {
		result, err := grokBackend{}.Run(context.Background(), h.rt, h.request(t, "sess-5", run, output, "yolo"))
		if err != nil {
			t.Error(err)
		}
		done <- result
	}()
	waitFor(t, "partial text", func() bool { return strings.Contains(h.eventLog(), "partial") })
	if err := (grokBackend{}).Steer(context.Background(), h.rt, backend.SteerRequest{WorktreeID: "wt", SessionID: "sess-5", Text: "more"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "interjection", func() bool {
		return strings.Contains(readFileQuiet(h.agentLog), `"interjectionId":"jean-steer-sess-5-`)
	})
	if _, err := registry.CancelProcess(h.rt, "sess-5", "wt"); err != nil {
		t.Fatal(err)
	}
	var result *backend.TurnResult
	select {
	case result = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("turn did not end after cancel")
	}
	if result == nil || !result.Cancelled {
		t.Fatalf("result = %+v", result)
	}
	connsMu.Lock()
	_, kept := conns["sess-5"]
	connsMu.Unlock()
	if _, ok := lookupSteerHandle("sess-5"); kept || ok {
		t.Fatal("cancelled connection kept")
	}
}

func TestResumeTailsAHostThatOutlivedJean(t *testing.T) {
	h := newHarness(t)
	output, run := h.startRun(t, "sess-6", "build")
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { platform.KillAndReap(sleeper) })
	writeFile(t, output, readFile(t, output)+
		`{"session_id":"grok-9","type":"session"}`+"\n"+
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"grok-9","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"recovered"}}}}`+"\n"+
		`{"session_id":"grok-9","type":"result"}`+"\n")
	pid := uint32(sleeper.Process.Pid)
	finished := make(chan struct{})
	outcome, err := grokBackend{}.Resume(context.Background(), h.rt, backend.ResumeRequest{
		SessionID: "sess-6", WorktreeID: "wt", Run: model.RunEntry{RunID: run, PID: &pid, Status: model.RunResumable},
		OutputFile: output, Done: func() { close(finished) },
	})
	if err != nil || outcome != backend.ResumeStarted {
		t.Fatalf("outcome = %v, %v", outcome, err)
	}
	select {
	case <-finished:
	case <-time.After(20 * time.Second):
		t.Fatal("resume never finished")
	}
	metadata, err := store.LoadMetadata(h.rt, "sess-6")
	if err != nil {
		t.Fatal(err)
	}
	stored := metadata.FindRun(run)
	if metadata.GrokSessionID == nil || *metadata.GrokSessionID != "grok-9" || stored.Status != model.RunCompleted || *stored.GrokSessionID != "grok-9" {
		t.Fatalf("metadata = %+v run = %+v", metadata.GrokSessionID, stored)
	}
	if !strings.Contains(h.eventLog(), `chat:done {"content":"recovered","session_id":"sess-6","waiting_for_plan":false,"worktree_id":"wt"}`) {
		t.Fatalf("events:\n%s", h.eventLog())
	}
	if registry.IsSessionActivelyManaged("sess-6") {
		t.Fatal("still registered")
	}
	if out, _ := (grokBackend{}).Resume(context.Background(), h.rt, backend.ResumeRequest{SessionID: "sess-6", Run: model.RunEntry{RunID: "x"}, Done: func() {}}); out != backend.ResumeSkipped {
		t.Fatalf("run without pid: %v", out)
	}
}

func TestOneShotUsesPromptFileAndStructuredOutput(t *testing.T) {
	h := newHarness(t)
	got, err := grokBackend{}.OneShot(context.Background(), h.rt, backend.OneShotRequest{Prompt: "Name it", Model: "claude-x", JSONSchema: `{"type":"object"}`, WorkingDir: t.TempDir(), Effort: "low"})
	if err != nil || got != `{"title":"x"}` {
		t.Fatalf("got %q, %v", got, err)
	}
	agent := readFile(t, h.agentLog)
	if !strings.Contains(agent, "--model grok-4.6 --json-schema {\"type\":\"object\"} --tools  --deny MCPTool(*)") || !strings.Contains(agent, "--effort low") {
		t.Fatalf("argv:\n%s", agent)
	}
	writeFile(t, h.cliPath, "#!/bin/sh\necho 'auth expired' >&2\nexit 3\n")
	if _, err := (grokBackend{}).OneShot(context.Background(), h.rt, backend.OneShotRequest{Prompt: "x"}); err == nil || err.Error() != "Grok one-shot request failed: auth expired" {
		t.Fatalf("failure: %v", err)
	}
}

func TestRunWithoutCLIReportsNotInstalled(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	t.Setenv("PATH", t.TempDir())
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"grok_cli_source":"jean"}`)
	if _, err := (grokBackend{}).Run(context.Background(), rt, &backend.TurnRequest{}); err == nil || err.Error() != "Grok CLI not installed" {
		t.Fatalf("Run: %v", err)
	}
	if _, err := (grokBackend{}).OneShot(context.Background(), rt, backend.OneShotRequest{}); err == nil || err.Error() != "Grok CLI not installed" {
		t.Fatalf("OneShot: %v", err)
	}
}

func TestSteerValidatesTheTurn(t *testing.T) {
	h := newHarness(t)
	err := grokBackend{}.Steer(context.Background(), h.rt, backend.SteerRequest{SessionID: "nope", Text: "x"})
	if err == nil || err.Error() != "No metadata found for session: nope" {
		t.Fatalf("missing session: %v", err)
	}
	h.startRun(t, "sess-7", "build")
	err = grokBackend{}.Steer(context.Background(), h.rt, backend.SteerRequest{SessionID: "sess-7", Text: "   "})
	if err == nil || err.Error() != "Cannot steer empty message into Grok turn" {
		t.Fatalf("empty text: %v", err)
	}
	err = grokBackend{}.Steer(context.Background(), h.rt, backend.SteerRequest{SessionID: "sess-7", Text: "x"})
	if err == nil || err.Error() != "No active Grok turn for session: sess-7" {
		t.Fatalf("no process: %v", err)
	}
}
