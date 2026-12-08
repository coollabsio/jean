package kimi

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

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

const fakeAgentEnv = "JEAN_TEST_FAKE_KIMI_ACP"

// TestMain lets the test binary act as Jean's detached host (it relaunches
// itself with HostArg) and as the fake `kimi acp` agent.
func TestMain(m *testing.M) {
	if os.Getenv(fakeAgentEnv) != "" {
		fakeAgent()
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

// fakeAgent speaks just enough ACP: it records every request to
// $JEAN_TEST_FAKE_KIMI_LOG and answers a prompt with a thought, text, a
// tool call that needs approval, and usage. With $JEAN_TEST_FAKE_KIMI_HANG
// it never answers the prompt.
func fakeAgent() {
	logFile, _ := os.OpenFile(os.Getenv("JEAN_TEST_FAKE_KIMI_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	out := bufio.NewWriter(os.Stdout)
	send := func(v any) {
		data, _ := json.Marshal(v)
		out.Write(append(data, '\n'))
		out.Flush()
	}
	update := func(u map[string]any) {
		send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "kimi-1", "update": u}})
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<24)
	for in.Scan() {
		var msg map[string]any
		if json.Unmarshal(in.Bytes(), &msg) != nil {
			continue
		}
		if logFile != nil {
			logFile.Write(append(append([]byte{}, in.Bytes()...), '\n'))
		}
		id := msg["id"]
		switch msg["method"] {
		case "initialize":
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"authMethods": []any{map[string]any{"id": "kimi-login"}}}})
		case "authenticate", "session/set_config_option":
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		case "session/new":
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "kimi-1"}})
		case "session/resume":
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		case "session/prompt":
			if os.Getenv("JEAN_TEST_FAKE_KIMI_HANG") != "" {
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": "partial"}})
				continue
			}
			update(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"text": "pondering"}})
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": "1. Read"}})
			update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c1", "title": "Shell", "rawInput": map[string]any{"cmd": "ls"}})
			send(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "session/request_permission", "params": map[string]any{
				"toolCall": map[string]any{"kind": "execute", "title": "ls"},
				"options":  []any{map[string]any{"kind": "allow_once", "optionId": "yes"}, map[string]any{"kind": "reject_once", "optionId": "no"}},
			}})
			// The permission answer comes next; record it, then finish.
			for in.Scan() {
				if logFile != nil {
					logFile.Write(append(append([]byte{}, in.Bytes()...), '\n'))
				}
				if strings.Contains(in.Text(), `"id":900`) {
					break
				}
			}
			update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "status": "completed", "rawOutput": "a.txt"})
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"text": "\n2. Done"}})
			send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn", "_meta": map[string]any{"usage": map[string]any{"inputTokens": 5, "outputTokens": 2}}}})
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

type harness struct {
	rt       *core.Runtime
	agentLog string
	mu       sync.Mutex
	events   []string
}

// newHarness puts a fake `kimi` (this test binary as the agent) first on
// PATH and records every emitted event.
func newHarness(t *testing.T) *harness {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI scripts need a Unix shell")
	}
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "kimi"), "#!/bin/sh\n"+fakeAgentEnv+"=1 exec '"+exe+"' \"$@\"\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	h := &harness{rt: rt, agentLog: filepath.Join(t.TempDir(), "agent.log")}
	t.Setenv("JEAN_TEST_FAKE_KIMI_LOG", h.agentLog)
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

// startRun creates the session and its running run, as send_chat_message does.
// It returns the run log path and the run id.
func (h *harness) startRun(t *testing.T, sessionID, mode string) (string, string) {
	t.Helper()
	b := model.BackendKimi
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

// approveWhenAsked answers the first pending ACP approval with option.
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

func TestDetachedHostTurnStreamsApprovesAndFinishesPlan(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	h := newHarness(t)
	output, run1 := h.startRun(t, "sess-1", "supervised")
	h.approveWhenAsked(t, "sess-1", "yes")
	effort := model.EffortLevel("high")
	var gotPID int
	result, err := kimiBackend{}.Run(context.Background(), h.rt, &backend.TurnRequest{
		SessionID: "sess-1", WorktreeID: "wt", WorkingDir: t.TempDir(), RunID: run1, OutputFile: output,
		Message: "go", Model: "kimi/k2-test", ExecutionMode: "supervised", Effort: &effort, SystemPrompt: "be brief",
		OnPID: func(pid int) { gotPID = pid },
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "1. Read\n2. Done" || result.ResumeID != "kimi-1" || result.Cancelled || result.Usage.InputTokens != 5 || result.PID != gotPID || gotPID == 0 {
		t.Fatalf("result = %+v", result)
	}
	if len(result.ToolCalls) != 1 || *result.ToolCalls[0].Output != "a.txt" {
		t.Fatalf("tools = %+v", result.ToolCalls)
	}
	agent := readFile(t, h.agentLog)
	for _, want := range []string{
		`"method":"authenticate","params":{"_meta":{"headless":true},"methodId":"kimi-login"}`,
		`"params":{"configId":"mode","sessionId":"kimi-1","value":"default"}`,
		`"params":{"configId":"model","sessionId":"kimi-1","value":"k2-test"}`,
		`"params":{"configId":"thinking","sessionId":"kimi-1","value":"on"}`,
		`"text":"<system_instructions>\nbe brief\n</system_instructions>\n\ngo"`,
		`{"id":900,"jsonrpc":"2.0","result":{"outcome":{"optionId":"yes","outcome":"selected"}}}`,
	} {
		if !strings.Contains(agent, want) && !strings.Contains(agent, strings.NewReplacer(`<`, "<", `>`, ">").Replace(want)) {
			t.Errorf("agent log lacks %s\n%s", want, agent)
		}
	}
	events := h.eventLog()
	for _, want := range []string{
		`chat:thinking {"session_id":"sess-1","worktree_id":"wt","content":"pondering"}`,
		`chat:tool_use {"session_id":"sess-1","worktree_id":"wt","id":"c1","name":"Shell","input":{"cmd":"ls"}}`,
		`chat:tool_result {"session_id":"sess-1","worktree_id":"wt","tool_use_id":"c1","output":"a.txt"}`,
		`chat:acp_permissions_changed {"session_id":"sess-1","worktree_id":"wt"}`,
		`chat:done {"session_id":"sess-1","worktree_id":"wt","waiting_for_plan":false}`,
	} {
		if !strings.Contains(events, want) {
			t.Errorf("events lack %s\n%s", want, events)
		}
	}
	if registry.IsSessionActivelyManaged("sess-1") {
		t.Fatal("process still registered after the turn")
	}
	// The run log rebuilds the same message.
	lines, err := store.ReadRunLog(h.rt, "sess-1", run1)
	if err != nil {
		t.Fatal(err)
	}
	message, err := parseRunToMessage(lines, &model.RunEntry{RunID: run1})
	if err != nil || message.Content != result.Content || len(message.ToolCalls) != 1 {
		t.Fatalf("history = %+v, %v", message, err)
	}
	if requests, _ := acp.GetRequests(h.rt, "sess-1"); len(requests) != 0 {
		t.Fatalf("approval still pending: %+v", requests)
	}
}

func TestAttachedTurnAutoApprovesInYoloAndInjectsPlan(t *testing.T) {
	h := newHarness(t)
	output, _ := h.startRun(t, "sess-2", "plan")
	cliPath := filepath.Join(filepath.SplitList(os.Getenv("PATH"))[0], "kimi")
	response, pid, err := executeAttached(h.rt, turn{TurnRequest: &backend.TurnRequest{
		SessionID: "sess-2", WorktreeID: "wt", WorkingDir: t.TempDir(), OutputFile: output, Message: "go", ExecutionMode: "plan", ResumeID: "old",
	}, cliPath: cliPath})
	if err != nil {
		t.Fatal(err)
	}
	if pid == 0 || response.Content != "1. Read\n2. Done" || response.SessionID != "old" {
		t.Fatalf("response = %+v", response)
	}
	agent := readFile(t, h.agentLog)
	if !strings.Contains(agent, `"method":"session/resume","params":{"cwd":`) || !strings.Contains(agent, `"sessionId":"old"`) {
		t.Fatalf("resume not requested:\n%s", agent)
	}
	// Plan mode rejects the shell permission.
	if !strings.Contains(agent, `"optionId":"no"`) {
		t.Fatalf("plan mode did not reject:\n%s", agent)
	}
	finishResponse(h.rt, "sess-2", "wt", "plan", response)
	if response.ToolCalls[len(response.ToolCalls)-1].ID != "kimi-plan" {
		t.Fatalf("plan tool missing: %+v", response.ToolCalls)
	}
	if !strings.Contains(h.eventLog(), `chat:done {"session_id":"sess-2","worktree_id":"wt","waiting_for_plan":true}`) {
		t.Fatalf("events:\n%s", h.eventLog())
	}
}

func TestResumeTailsAHostThatOutlivedJean(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	h := newHarness(t)
	output, run3 := h.startRun(t, "sess-3", "build")
	pid, socket, err := spawnHost(h.rt, hostOptions{sessionID: "sess-3", worktreeID: "wt", workingDir: t.TempDir(), outputFile: output, cliPath: filepath.Join(filepath.SplitList(os.Getenv("PATH"))[0], "kimi"), executionMode: "yolo"})
	if err != nil {
		t.Fatal(err)
	}
	prompt := "go"
	if err := sendHostCommand(socket, serializeHostCommand("prompt", &prompt)); err != nil {
		t.Fatal(err)
	}
	uint32PID := uint32(pid)
	run := model.RunEntry{RunID: run3, PID: &uint32PID, Status: model.RunResumable}
	done := make(chan struct{})
	outcome, err := kimiBackend{}.Resume(context.Background(), h.rt, backend.ResumeRequest{SessionID: "sess-3", WorktreeID: "wt", Run: run, OutputFile: output, Done: func() { close(done) }})
	if err != nil || outcome != backend.ResumeStarted {
		t.Fatalf("outcome = %v, %v", outcome, err)
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("resume never finished")
	}
	metadata, err := store.LoadMetadata(h.rt, "sess-3")
	if err != nil {
		t.Fatal(err)
	}
	stored := metadata.FindRun(run3)
	if *metadata.KimiSessionID != "kimi-1" || stored.Status != model.RunCompleted || *stored.KimiSessionID != "kimi-1" || stored.Usage.OutputTokens != 2 {
		t.Fatalf("metadata = %+v run=%+v", metadata.KimiSessionID, stored)
	}
	if out, _ := (kimiBackend{}).Resume(context.Background(), h.rt, backend.ResumeRequest{SessionID: "sess-3", Run: model.RunEntry{RunID: "x"}, Done: func() {}}); out != backend.ResumeSkipped {
		t.Fatalf("run without pid: %v", out)
	}
}

func TestAbortHostEndsTheTurnAsCancelled(t *testing.T) {
	if !detachedHosts {
		t.Skip("detached hosts are Unix only")
	}
	h := newHarness(t)
	t.Setenv("JEAN_TEST_FAKE_KIMI_HANG", "1")
	output, run4 := h.startRun(t, "sess-4", "build")
	go func() {
		// Abort once the partial text is on disk; the next agent line (none
		// here) or the abort check ends the host loop, so kill the agent via
		// the registry like cancel_chat_message does.
		deadline := time.Now().Add(20 * time.Second)
		for !strings.Contains(readFileQuiet(output), "partial") && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		abortHost(h.rt, "sess-4", run4)
		_, _ = registry.CancelProcess(h.rt, "sess-4", "wt")
	}()
	result, err := kimiBackend{}.Run(context.Background(), h.rt, &backend.TurnRequest{
		SessionID: "sess-4", WorktreeID: "wt", WorkingDir: t.TempDir(), OutputFile: output, Message: "go",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Cancelled || result.Content != "partial" {
		t.Fatalf("result = %+v", result)
	}
}

func TestOneShotReturnsTheJSONObject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI scripts need a Unix shell")
	}
	rt, _ := core.NewRuntime(t.TempDir(), "")
	bin := t.TempDir()
	argsFile := filepath.Join(bin, "args")
	writeFile(t, filepath.Join(bin, "kimi"), "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n---\\n' \"$a\" >> '"+argsFile+"'; done\necho 'Sure: {\"title\":\"x\"} done'\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	got, err := kimiBackend{}.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "Name it", Model: "kimi/k2", JSONSchema: `{"type":"object"}`, WorkingDir: bin})
	if err != nil || got != `{"title":"x"}` {
		t.Fatalf("got %q, %v", got, err)
	}
	args := readFile(t, argsFile)
	want := "-p\n---\nName it\n\nReturn only one valid JSON object with no markdown. The object must match this JSON Schema exactly: {\"type\":\"object\"}\n---\n--model\n---\nk2\n---\n"
	if !strings.HasSuffix(args, want) { // CLI detection may run --version first
		t.Fatalf("args = %q", args)
	}
	writeFile(t, filepath.Join(bin, "kimi"), "#!/bin/sh\necho 'auth expired' >&2\nexit 3\n")
	if _, err := (kimiBackend{}).OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "x"}); err == nil || err.Error() != "Kimi one-shot request failed: auth expired" {
		t.Fatalf("failure: %v", err)
	}
}

func TestRunWithoutCLIReportsNotInstalled(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	t.Setenv("PATH", t.TempDir())
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"kimi_cli_source":"jean"}`)
	if _, err := (kimiBackend{}).Run(context.Background(), rt, &backend.TurnRequest{}); err == nil || err.Error() != "Kimi Code CLI not installed" {
		t.Fatalf("Run: %v", err)
	}
	if _, err := (kimiBackend{}).OneShot(context.Background(), rt, backend.OneShotRequest{}); err == nil || err.Error() != "Kimi Code CLI not installed" {
		t.Fatalf("OneShot: %v", err)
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
