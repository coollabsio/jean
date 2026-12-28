package antigravity

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func decode(t *testing.T, line string) any {
	t.Helper()
	v, ok := parseLine(line)
	if !ok {
		t.Fatalf("invalid JSON %s", line)
	}
	return v
}

func TestModeArgs(t *testing.T) {
	if !slices.Contains(modeArgs("plan"), "--sandbox") || slices.Contains(modeArgs("plan"), "--dangerously-skip-permissions") {
		t.Errorf("plan: %v", modeArgs("plan"))
	}
	for _, mode := range []string{"build", ""} {
		got := modeArgs(mode)
		if !slices.Contains(got, "--sandbox") || !slices.Contains(got, "--dangerously-skip-permissions") || !slices.Contains(got, "accept-edits") {
			t.Errorf("%q: %v", mode, got)
		}
	}
	if got := modeArgs("yolo"); slices.Contains(got, "--sandbox") || !slices.Contains(got, "--dangerously-skip-permissions") {
		t.Errorf("yolo: %v", got)
	}
}

func TestParsesOfficialStream(t *testing.T) {
	r := &response{}
	if r.merge(decode(t, `{"event":"init","conversation_id":"c1"}`)) {
		t.Fatal("init is not terminal")
	}
	if r.merge(decode(t, `{"event":"step_update","step_update":{"conversation_id":"c1","step_type":"agent_response","text_delta":"hello","usage":{"input_tokens":3,"output_tokens":2}}}`)) {
		t.Fatal("step_update is not terminal")
	}
	if !r.merge(decode(t, `{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"hello"}}`)) {
		t.Fatal("result is terminal")
	}
	if r.sessionID != "c1" || r.content != "hello" || r.usage == nil || r.usage.OutputTokens != 2 || r.usage.InputTokens != 3 {
		t.Fatalf("got %+v usage %+v", r, r.usage)
	}
	if len(r.blocks) != 1 {
		t.Fatalf("result response must not duplicate streamed text: %+v", r.blocks)
	}
}

func TestStripsBackendPrefix(t *testing.T) {
	if m, ok := cliModel("antigravity/gemini-3.1-pro-high"); !ok || m != "gemini-3.1-pro-high" {
		t.Errorf("got %q %v", m, ok)
	}
	for _, m := range []string{"antigravity/auto", "default", "", "antigravity/"} {
		if _, ok := cliModel(m); ok {
			t.Errorf("%q passes --model", m)
		}
	}
}

func TestEffortPassesEveryAgyLevelAndOmitsAdaptive(t *testing.T) {
	for _, level := range []string{"low", "medium", "high", "xhigh", "max"} {
		if got, ok := cliEffort(level); !ok || got != level {
			t.Errorf("%s: %q %v", level, got, ok)
		}
	}
	for _, level := range []string{"adaptive", "ultracode", ""} {
		if _, ok := cliEffort(level); ok {
			t.Errorf("%q passes --effort", level)
		}
	}
}

func TestModelEffort(t *testing.T) {
	for _, id := range []string{"gemini-4-neon-low", "gemini-4-neon-medium", "gemini-4-neon-high", "gemini-pro-orchestrator", "gemini-pro-orchestrator-neon"} {
		if args := appendModelArgs(nil, "antigravity/"+id, "max"); !slices.Equal(args, []string{"--model", id}) {
			t.Errorf("fixed effort: %q", args)
		}
	}
	if args := appendModelArgs(nil, "gemini-4-neon", "medium"); !slices.Equal(args, []string{"--model", "gemini-4-neon", "--effort", "medium"}) {
		t.Errorf("adjustable effort: %q", args)
	}
}

func TestParsesDocumentedNestedToolInfo(t *testing.T) {
	r := &response{}
	r.merge(decode(t, `{"event":"step_update","step_update":{"step_index":4,"step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"npm test"},"output":"passed"}}}`))
	if len(r.toolCalls) != 1 {
		t.Fatalf("tools %+v", r.toolCalls)
	}
	tool := r.toolCalls[0]
	if tool.ID != "4" || tool.Name != "run_command" || string(tool.Input) != `{"CommandLine":"npm test"}` || tool.Output == nil || *tool.Output != "passed" {
		t.Fatalf("tool %+v input %s", tool, tool.Input)
	}
	// A later update of the same step fills the output, it adds no tool.
	r.merge(decode(t, `{"event":"step_update","step_update":{"step_index":4,"step_type":"tool","output":{"exit":0}}}`))
	if len(r.toolCalls) != 1 || *r.toolCalls[0].Output != `{"exit":0}` || len(r.blocks) != 1 {
		t.Fatalf("update: %+v", r.toolCalls)
	}
}

func TestParsesDocumentedSubagentInfoAsAgentActivity(t *testing.T) {
	r := &response{}
	r.merge(decode(t, `{"event":"step_update","step_update":{"step_index":5,"step_type":"tool","tool_name":"spawn_subagents","subagent_info":{"subagents":[{"type_name":"reviewer","role":"Review the change","conversation_id":"agent-1","log_uri":"file:///tmp/agent-1.log","workspace_uris":["file:///repo"]}]}}}`))
	tool := r.toolCalls[0]
	var input struct {
		Prompt      string                       `json:"prompt"`
		Receivers   []string                     `json:"receiver_thread_ids"`
		AgentStates map[string]map[string]string `json:"agents_states"`
	}
	if err := tool.Input.Decode(&input); err != nil {
		t.Fatal(err)
	}
	if tool.Name != "SpawnAgent" || input.Receivers[0] != "agent-1" || input.Prompt != "Review the change" || input.AgentStates["agent-1"]["status"] != "running" {
		t.Fatalf("tool %s %s", tool.Name, tool.Input)
	}
	r.merge(decode(t, `{"event":"result","result":{"status":"SUCCESS"}}`))
	if !strings.Contains(string(r.toolCalls[0].Input), `"agents_states":{"agent-1":{"message":null,"status":"completed"}}`) {
		t.Fatalf("result must complete sub-agents: %s", r.toolCalls[0].Input)
	}
}

func TestPreservesTerminalErrorAndCancellationStates(t *testing.T) {
	failed := &response{}
	if !failed.merge(decode(t, `{"event":"result","result":{"status":"WAITING","error":"question needs input"}}`)) || failed.terminalError != "question needs input" {
		t.Fatalf("failed %+v", failed)
	}
	noMessage := &response{}
	noMessage.merge(decode(t, `{"event":"result","status":"ERROR"}`))
	if noMessage.terminalError != "Antigravity did not complete the turn" {
		t.Fatalf("flat result: %+v", noMessage)
	}
	cancelled := &response{}
	if !cancelled.merge(decode(t, `{"event":"result","result":{"status":"INTERRUPTED"}}`)) || !cancelled.cancelled {
		t.Fatalf("cancelled %+v", cancelled)
	}
}

func TestDetectsHeadlessPermissionDenials(t *testing.T) {
	r := &response{diagnostics: []string{"Tool command(git) was soft-denied by permission policy"}}
	if _, ok := r.permissionDiagnostic(); !ok {
		t.Fatal("soft-denied not detected")
	}
}

func TestExitWithoutResultSurfacesTheLastDiagnostics(t *testing.T) {
	if strings.Contains(exitWithoutResultError(nil), "\n\n") {
		t.Fatal("no diagnostics adds no tail")
	}
	var lines []string
	for n := 1; n <= 8; n++ {
		lines = append(lines, fmt.Sprintf("line %d", n))
	}
	message := exitWithoutResultError(lines)
	if !strings.HasSuffix(message, "line 4\nline 5\nline 6\nline 7\nline 8") || strings.Contains(message, "line 3") {
		t.Fatal(message)
	}
}

func TestDeadProcess(t *testing.T) {
	if _, err := finalizeDeadProcess(&response{}); err == nil || !strings.Contains(err.Error(), "exited before it produced a result") || strings.Contains(err.Error(), "\n\n") {
		t.Fatalf("empty: %v", err)
	}
	if _, err := finalizeDeadProcess(&response{diagnostics: []string{"auth failed"}}); err == nil || !strings.Contains(err.Error(), "auth failed") {
		t.Fatalf("diagnostics: %v", err)
	}
	if r, err := finalizeDeadProcess(&response{cancelled: true}); err != nil || !r.cancelled {
		t.Fatalf("cancelled: %v", err)
	}
	if r, err := finalizeDeadProcess(&response{content: "  hello  "}); err != nil || r.content != "hello" {
		t.Fatalf("content: %v", err)
	}
	if _, err := finalizeDeadProcess(&response{toolCalls: []model.ToolCall{{ID: "t1"}}}); err != nil {
		t.Fatalf("tool: %v", err)
	}
	if _, err := finalizeDeadProcess(&response{terminalError: "question needs input", content: "partial"}); err == nil || err.Error() != "question needs input" {
		t.Fatalf("terminal: %v", err)
	}
	denied := &response{diagnostics: []string{"Tool command(git) was soft-denied by permission policy"}}
	if _, err := finalizeDeadProcess(denied); err == nil || !strings.HasPrefix(err.Error(), "Antigravity permission denied:") {
		t.Fatalf("denied: %v", err)
	}
}

func TestParseRunToMessage(t *testing.T) {
	ended := uint64(20)
	m := "gemini"
	run := &model.RunEntry{RunID: "r1", StartedAt: 10, EndedAt: &ended, Model: &m, Usage: &model.UsageData{InputTokens: 9}}
	msg, err := parseRunToMessage([]string{
		`{"_run_meta":true}`,
		`not json`,
		`{"event":"step_update","step_update":{"step_type":"agent_response","text":" hi "}}`,
		`{"event":"step_update","step_update":{"step_type":"tool","tool_call_id":"t1","tool_name":"grep"}}`,
		`{"event":"result","result":{"status":"CANCELED"}}`,
	}, run)
	if err != nil {
		t.Fatal(err)
	}
	if msg.ID != "assistant-r1" || msg.Content != "hi" || msg.Timestamp != 20 || !msg.Cancelled || len(msg.ToolCalls) != 1 || msg.Usage.InputTokens != 9 || *msg.Model != "gemini" || msg.Role != model.RoleAssistant {
		t.Fatalf("%+v", msg)
	}
}

// fakeAgy puts an agy script on PATH that records its args (NUL-separated)
// in $AGY_ARGS and runs body.
func fakeAgy(t *testing.T, body string) (rt *core.Runtime, argsFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake CLI")
	}
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	argsFile = filepath.Join(t.TempDir(), "args")
	t.Setenv("AGY_ARGS", argsFile)
	script := "#!/bin/sh\nprintf '%s\\0' \"$@\" > \"$AGY_ARGS\"\n" + body
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt, argsFile
}

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
}

type recorded struct {
	name    string
	payload map[string]any
}

func record(rt *core.Runtime) func() []recorded {
	var mu sync.Mutex
	var events []recorded
	rt.Subscribe(func(event string, payload json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(payload, &p)
		mu.Lock()
		events = append(events, recorded{event, p})
		mu.Unlock()
	})
	return func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(events)
	}
}

func names(events []recorded) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.name)
	}
	return out
}

const streamScript = `cat <<'EOF'
{"event":"init","conversation_id":"conv-1"}
{"event":"step_update","step_update":{"step_type":"thinking","text_delta":"hmm"}}
{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"Plan: "}}
{"event":"step_update","step_update":{"step_type":"tool","tool_call_id":"t1","tool_info":{"name":"run_command","parameters":{"CommandLine":"ls"},"output":"a.txt"}}}
{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"do it"}}
{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","usage":{"input_tokens":5,"output_tokens":7}}}
EOF
`

func TestRunStreamsAndFinishesPlanTurn(t *testing.T) {
	for _, detached := range []bool{true, false} {
		t.Run(fmt.Sprintf("detached=%v", detached), func(t *testing.T) {
			old := detachedRuns
			detachedRuns = detached
			t.Cleanup(func() { detachedRuns = old })
			rt, argsFile := fakeAgy(t, `cat > "$AGY_ARGS.stdin"`+"\n"+streamScript)
			events := record(rt)
			effort := model.EffortLevel("medium")
			var gotPID int
			req := &backend.TurnRequest{
				SessionID: "s1", WorktreeID: "w1", RunID: "r1",
				WorkingDir:    t.TempDir(),
				OutputFile:    filepath.Join(t.TempDir(), "r1.jsonl"),
				ResumeID:      "conv-0",
				Message:       "hello",
				SystemPrompt:  "be brief",
				Model:         "antigravity/gemini-3.1-pro-high",
				ExecutionMode: "plan",
				Effort:        &effort,
				OnPID:         func(pid int) { gotPID = pid },
			}
			result, err := antigravity{}.Run(context.Background(), rt, req)
			if err != nil {
				t.Fatal(err)
			}
			wantArgs := []string{"-p", "be brief\n\nhello", "--output-format", "stream-json", "--mode", "plan", "--sandbox", "--conversation", "conv-0", "--model", "gemini-3.1-pro-high"}
			if !detached {
				wantArgs[0], wantArgs[1] = "--input-format", "text"
				checkStdin(t, argsFile, "be brief\n\nhello")
			}
			if got := readArgs(t, argsFile); !slices.Equal(got, wantArgs) {
				t.Errorf("args %q", got)
			}
			if gotPID <= 0 {
				t.Error("OnPID not called")
			}
			if result.Content != "Plan: do it" || result.ResumeID != "conv-1" || result.Usage.OutputTokens != 7 || result.WaitingForPlan || result.Cancelled {
				t.Errorf("result %+v", result)
			}
			if len(result.ToolCalls) != 2 || result.ToolCalls[1].Name != "ExitPlanMode" || !strings.Contains(string(result.ToolCalls[1].Input), `"plan":"Plan: do it"`) {
				t.Errorf("tools %+v", result.ToolCalls)
			}
			log, _ := os.ReadFile(req.OutputFile)
			if !strings.Contains(string(log), `"conversation_id":"conv-1","status":"SUCCESS"`) {
				t.Errorf("run log %s", log)
			}
			got := events()
			want := []string{backend.EventThinking, backend.EventChunk, backend.EventToolUse, backend.EventToolResult, backend.EventChunk, backend.EventToolUse, backend.EventToolBlock, backend.EventDone}
			if !slices.Equal(names(got), want) {
				t.Fatalf("events %v", names(got))
			}
			if got[3].payload["tool_use_id"] != "t1" || got[3].payload["output"] != "a.txt" {
				t.Errorf("tool_result %v", got[3].payload)
			}
			if got[7].payload["waiting_for_plan"] != true || got[7].payload["session_id"] != "s1" {
				t.Errorf("done %v", got[7].payload)
			}
		})
	}
}

func checkStdin(t *testing.T, argsFile, want string) {
	t.Helper()
	got, err := os.ReadFile(argsFile + ".stdin")
	if err != nil || string(got) != want {
		t.Fatalf("stdin got %d bytes, want %d, err=%v", len(got), len(want), err)
	}
}

func TestAttachedFailure(t *testing.T) {
	old := detachedRuns
	detachedRuns = false
	t.Cleanup(func() { detachedRuns = old })
	for _, tc := range []struct{ out, want string }{
		{`{"event":"result","result":{"status":"ERROR","error":"invalid model selection"}}`, "invalid model selection"},
		{"", "exited before it completed"},
	} {
		rt, args := fakeAgy(t, `cat > "$AGY_ARGS.stdin"`+"\necho '"+tc.out+"'\nexit 2\n")
		req := &backend.TurnRequest{SessionID: "attached", WorkingDir: t.TempDir(), OutputFile: filepath.Join(t.TempDir(), "run.jsonl"), SystemPrompt: "context", Message: strings.Repeat("💡\n", 20000)}
		_, err := antigravity{}.Run(context.Background(), rt, req)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("error %v, want %q", err, tc.want)
		}
		checkStdin(t, args, "context\n\n"+req.Message)
		if slices.Contains(readArgs(t, args), "-p") {
			t.Error("prompt in command line")
		}
	}
}

func TestRunFailsWhenCLIExitsWithoutResult(t *testing.T) {
	for _, detached := range []bool{true, false} {
		t.Run(fmt.Sprintf("detached=%v", detached), func(t *testing.T) {
			oldDetached, oldGrace := detachedRuns, exitGrace
			detachedRuns, exitGrace = detached, 50*time.Millisecond
			t.Cleanup(func() { detachedRuns, exitGrace = oldDetached, oldGrace })
			rt, _ := fakeAgy(t, "echo 'Error: not signed in'\n")
			events := record(rt)
			req := &backend.TurnRequest{SessionID: "s2", WorktreeID: "w", WorkingDir: t.TempDir(), OutputFile: filepath.Join(t.TempDir(), "r.jsonl"), Message: "x"}
			_, err := antigravity{}.Run(context.Background(), rt, req)
			if err == nil || !strings.Contains(err.Error(), "exited before it produced a result") || !strings.HasSuffix(err.Error(), "Error: not signed in") {
				t.Fatalf("err %v", err)
			}
			if len(events()) != 0 {
				t.Errorf("events %v", names(events()))
			}
		})
	}
}

func TestRunWithoutCLI(t *testing.T) {
	rt, _ := fakeAgy(t, "")
	t.Setenv("PATH", t.TempDir())
	_, err := antigravity{}.Run(context.Background(), rt, &backend.TurnRequest{})
	if err == nil || err.Error() != "Antigravity CLI not installed" {
		t.Fatalf("err %v", err)
	}
}

func TestResumeTailsLiveRunAndCompletesIt(t *testing.T) {
	rt, _ := fakeAgy(t, "")
	events := record(rt)
	writer, err := store.StartRun(rt, store.StartRunArgs{SessionID: "s3", WorktreeID: "w3", SessionName: "S", UserMessageID: "u", UserMessage: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	runID := writer.RunID()
	output, _ := writer.OutputFilePath()
	_ = writer.Close()
	f, _ := os.OpenFile(output, os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintln(f, `{"event":"step_update","step_update":{"step_type":"agent_response","text":"done"}}`)
	fmt.Fprintln(f, `{"event":"result","result":{"conversation_id":"conv-9","status":"SUCCESS","usage":{"output_tokens":3}}}`)
	f.Close()

	pid := uint32(os.Getpid()) // any live process
	mode := "build"
	finished := make(chan struct{})
	outcome, err := antigravity{}.Resume(context.Background(), rt, backend.ResumeRequest{
		SessionID: "s3", WorktreeID: "w3", OutputFile: output,
		Run:  model.RunEntry{RunID: runID, PID: &pid, ExecutionMode: &mode},
		Done: func() { close(finished) },
	})
	if err != nil || outcome != backend.ResumeStarted {
		t.Fatalf("outcome %v err %v", outcome, err)
	}
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("resume never finished")
	}
	metadata, err := store.LoadMetadata(rt, "s3")
	if err != nil {
		t.Fatal(err)
	}
	run := metadata.FindRun(runID)
	if run.Status != model.RunCompleted || *metadata.AntigravitySessionID != "conv-9" || *run.AntigravitySessionID != "conv-9" || run.Usage.OutputTokens != 3 {
		t.Fatalf("run %+v", run)
	}
	if got := names(events()); !slices.Contains(got, backend.EventChunk) || got[len(got)-1] != backend.EventDone {
		t.Fatalf("events %v", got)
	}

	dead := uint32(0)
	if outcome, _ := (antigravity{}).Resume(context.Background(), rt, backend.ResumeRequest{SessionID: "s3", Run: model.RunEntry{PID: &dead}}); outcome != backend.ResumeSkipped {
		t.Fatalf("dead pid outcome %v", outcome)
	}
}

func TestOneShotOrchestrator(t *testing.T) {
	rt, args := fakeAgy(t, `cat > "$AGY_ARGS.stdin"
echo '{"response":"ok"}'`)
	prompt := strings.Repeat("long handoff\n", 4000)
	got, err := antigravity{}.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: prompt, Model: "antigravity/gemini-pro-orchestrator-neon", Effort: "low"})
	if err != nil || got != "ok" {
		t.Fatalf("%q %v", got, err)
	}
	if flags := readArgs(t, args); !slices.Equal(flags, []string{"--input-format", "text", "--output-format", "json", "--mode", "plan", "--sandbox", "--model", "gemini-pro-orchestrator-neon"}) {
		t.Errorf("unexpected arguments (%d)", len(flags))
	}
	checkStdin(t, args, prompt)
}

func TestOneShot(t *testing.T) {
	rt, argsFile := fakeAgy(t, `echo '{"structured_output":{"slug":"x","a":1.5},"response":"ignored"}'`+"\n")
	got, err := antigravity{}.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "p", Model: "antigravity/auto", JSONSchema: `{"type":"object"}`, Effort: "max", WorkingDir: t.TempDir()})
	if err != nil || got != `{"a":1.5,"slug":"x"}` {
		t.Fatalf("got %q %v", got, err)
	}
	if args := readArgs(t, argsFile); !slices.Equal(args, []string{"--input-format", "text", "--output-format", "json", "--mode", "plan", "--sandbox", "--json-schema", `{"type":"object"}`, "--effort", "max"}) {
		t.Errorf("args %q", args)
	}

	for body, want := range map[string]string{
		`echo '{"response":"text"}'`:                                          "text",
		`echo '{"status":"ERROR","error":"invalid model selection"}'; exit 2`: "!invalid model selection",
		`echo 'oops' >&2; exit 2`:                                             "!Antigravity one-shot request failed: oops",
		`echo '{"x":1}'`:                                                      "!Antigravity JSON output did not contain structured_output or response",
		`echo 'not json'`:                                                     "!Failed to parse Antigravity JSON output: ",
		`echo '{"response":"a"} junk'`:                                        "!Failed to parse Antigravity JSON output: trailing characters",
	} {
		rt, _ := fakeAgy(t, body+"\n")
		got, err := antigravity{}.OneShot(context.Background(), rt, backend.OneShotRequest{Prompt: "p"})
		if wantErr, isErr := strings.CutPrefix(want, "!"); isErr {
			if err == nil || !strings.HasPrefix(err.Error(), wantErr) {
				t.Errorf("%s: err %v", body, err)
			}
		} else if err != nil || got != want {
			t.Errorf("%s: %q %v", body, got, err)
		}
	}
}

func TestRegisteredForRunLogs(t *testing.T) {
	impl, err := backend.Capability[backend.Resumer](model.BackendAntigravity)
	if err != nil || impl == nil {
		t.Fatalf("resumer: %v", err)
	}
	if _, err := backend.Capability[backend.OneShotter](model.BackendAntigravity); err != nil {
		t.Fatal(err)
	}
}
