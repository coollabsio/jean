package muse

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

const testSession = "sess-a"

func turnRequest(t *testing.T, outputFile string) *backend.TurnRequest {
	effort := model.EffortHigh
	return &backend.TurnRequest{
		SessionID:     testSession,
		WorktreeID:    "wt-1",
		WorkingDir:    t.TempDir(),
		RunID:         strings.TrimSuffix(filepath.Base(outputFile), ".jsonl"),
		OutputFile:    outputFile,
		Message:       "hello msp",
		Model:         "muse/muse-spark-1.2",
		ExecutionMode: "build",
		Effort:        &effort,
		SystemPrompt:  "You are Jean.",
		JeanMCPEntry:  json.RawMessage(`{"jean":{"type":"stdio","command":"/opt/jean","args":["--jean-mcp-stdio"],"env":{"JEAN_MCP_TOKEN":"t"}}}`),
	}
}

func runTurn(t *testing.T, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	t.Helper()
	impl, err := backend.Lookup(model.BackendMuse)
	if err != nil {
		t.Fatal(err)
	}
	return impl.Run(context.Background(), rt, req)
}

func runLogTypes(t *testing.T, path string) (types []string, lines []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines = strings.Split(strings.TrimSpace(string(data)), "\n")
	for _, line := range lines {
		if markerType, ok := getStr(mustDecode(t, line), "type"); ok {
			types = append(types, markerType)
		}
	}
	return types, lines
}

func chunks(events *eventLog) string {
	var b strings.Builder
	for _, e := range events.named("chat:chunk") {
		b.WriteString(e["content"].(string))
	}
	return b.String()
}

// A real `muse serve --provider echo` transcript, replayed by the fake,
// through the real detached host and tailer.
func TestDetachedTurnReplaysRealTranscript(t *testing.T) {
	rt := newRuntime(t)
	record := fakeMuse(t, rt, "transcript")
	events := captureEvents(t, rt)
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"muse_cli_source":"jean","cli_extra_args":{"muse":"--log-level debug --disable-sandbox"}}`, 0o644)
	req := turnRequest(t, filepath.Join(t.TempDir(), "run-1.jsonl"))
	var pid int
	req.OnPID = func(p int) { pid = p }

	result, err := runTurn(t, rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "echo: hello msp" || result.ResumeID != "01a14f1f-c834-7492-baab-0dbc3634ef84" ||
		result.Cancelled || result.WaitingForPlan || result.Usage == nil || result.PID != 0 {
		t.Fatalf("result %+v", result)
	}
	if pid == 0 || registry.IsProcessRegistered(testSession, pid) {
		t.Fatalf("pid %d must be reported and unregistered", pid)
	}
	if got := chunks(events); got != "echo: hello msp" {
		t.Fatalf("chunks %q", got)
	}
	if done := events.named("chat:done"); len(done) != 1 || done[0]["waiting_for_plan"] != false || done[0]["session_id"] != testSession {
		t.Fatalf("done %v", done)
	}

	types, lines := runLogTypes(t, req.OutputFile)
	if strings.Join(types, ",") != "session,result" {
		t.Fatalf("host markers %v", types)
	}
	for _, line := range lines {
		// Server lines are rewritten in serde_json's form: sorted keys.
		if canonical, _ := model.RawValue([]byte(line)); string(canonical) != line {
			t.Fatalf("not canonical: %s", line)
		}
	}

	start, in := readRecords(t, record)
	argv := strings.Join(start.Argv, " ")
	if argv != `serve --trust-workspace --disable-request-user-input --model muse-spark-1.2 -c run.developer_prompt="You are Jean." --log-level debug` {
		t.Fatalf("argv %s", argv)
	}
	if start.Env["JEAN_SESSION_ID"] != testSession || start.Env["AGENT_BROWSER_SESSION"] != "jean-"+testSession ||
		start.Env["JEAN_WORKTREE_ID"] != "wt-1" || start.Env["JEAN_MCP_DEPTH"] == "" || start.Cwd != req.WorkingDir {
		t.Fatalf("env %v cwd %s", start.Env, start.Cwd)
	}
	sessionStart := findMethod(in, "session/start")
	if got := compact(sessionStart["params"]); !strings.Contains(got, `"approvalMode":"allowAll"`) ||
		!strings.Contains(got, `"config":{"mcpServers":{"jean":{"args":["--jean-mcp-stdio"],"command":"/opt/jean","env":{"JEAN_MCP_TOKEN":"t"},"mode":"optional","transport":"stdio"}}}`) ||
		!strings.Contains(got, `"permissionProfile":":ask-me"`) || !strings.Contains(got, `"workspaceRoot":"`+req.WorkingDir+`"`) {
		t.Fatalf("session/start %s", got)
	}
	turnStart := findMethod(in, "turn/start")
	if got := compact(turnStart["params"]); !strings.Contains(got, `"input":[{"text":"hello msp","type":"text"}]`) || !strings.Contains(got, `"reasoningEffort":"high"`) {
		t.Fatalf("turn/start %s", got)
	}
	if findMethod(in, "initialized") == nil {
		t.Fatal("initialized notification missing")
	}
}

func TestPlanModeResumesSessionAndWaitsForPlan(t *testing.T) {
	rt := newRuntime(t)
	record := fakeMuse(t, rt, "echo")
	events := captureEvents(t, rt)
	req := turnRequest(t, filepath.Join(t.TempDir(), "run-2.jsonl"))
	req.ExecutionMode = "plan"
	req.ResumeID = "old-session"
	req.Message = "make a plan"
	req.JeanMCPEntry = nil

	result, err := runTurn(t, rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "echo: make a plan" || result.ResumeID != "old-session" {
		t.Fatalf("result %+v", result)
	}
	names := []string{}
	for _, tool := range result.ToolCalls {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "read_file,ExitPlanMode" || *result.ToolCalls[0].Output != "# Jean" {
		t.Fatalf("tools %+v", result.ToolCalls)
	}
	if got := blocksJSON(t, result.ContentBlocks); got != `[{"type":"thinking","thinking":"thinking"},{"type":"tool_use","tool_call_id":"tool-1"},{"type":"text","text":"echo: make a plan"},{"type":"tool_use","tool_call_id":"muse-plan"}]` {
		t.Fatalf("blocks %s", got)
	}
	if done := events.named("chat:done"); len(done) != 1 || done[0]["waiting_for_plan"] != true {
		t.Fatalf("done %v", done)
	}
	if uses := events.named("chat:tool_use"); len(uses) != 2 || uses[1]["id"] != "muse-plan" {
		t.Fatalf("tool uses %v", uses)
	}
	if got := strings.Join(events.names(), ","); got != "chat:thinking,chat:tool_use,chat:tool_block,chat:tool_result,chat:chunk,chat:tool_use,chat:tool_block,chat:done" {
		t.Fatalf("event order %s", got)
	}

	start, in := readRecords(t, record)
	if strings.Contains(strings.Join(start.Argv, " "), "--disable-sandbox") {
		t.Fatalf("plan must keep the sandbox: %v", start.Argv)
	}
	if got := compact(findMethod(in, "session/resume")["params"]); !strings.Contains(got, `"excludeItems":true`) ||
		!strings.Contains(got, `"permissionProfile":":read-only"`) || !strings.Contains(got, `"sessionId":"old-session"`) ||
		strings.Contains(got, "approvalMode") || strings.Contains(got, "config") {
		t.Fatalf("session/resume %s", got)
	}
}

func TestBuildModeApprovesServerApprovals(t *testing.T) {
	rt := newRuntime(t)
	record := fakeMuse(t, rt, "approval")
	req := turnRequest(t, filepath.Join(t.TempDir(), "run-3.jsonl"))

	result, err := runTurn(t, rt, req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "echo: approved" {
		t.Fatalf("content %q", result.Content)
	}
	_, in := readRecords(t, record)
	if got := compact(findMethod(in, "approval/decide")["params"]); !strings.Contains(got, `"choiceId":"allow-once"`) ||
		!strings.Contains(got, `"requirementId":{"approvalId":"a1","sourceIndex":0}`) {
		t.Fatalf("approval/decide %s", got)
	}
}

func TestFailedTurnIsAnError(t *testing.T) {
	rt := newRuntime(t)
	fakeMuse(t, rt, "fail")
	events := captureEvents(t, rt)
	req := turnRequest(t, filepath.Join(t.TempDir(), "run-4.jsonl"))

	if _, err := runTurn(t, rt, req); err == nil || err.Error() != "quota exhausted" {
		t.Fatalf("err %v", err)
	}
	if len(events.named("chat:done")) != 0 {
		t.Fatal("a failed turn emits no chat:done")
	}
	if types, _ := runLogTypes(t, req.OutputFile); strings.Join(types, ",") != "session,error" {
		t.Fatalf("markers %v", types)
	}
}

func startHangingTurn(t *testing.T, rt *core.Runtime, record string, req *backend.TurnRequest) <-chan *backend.TurnResult {
	t.Helper()
	results := make(chan *backend.TurnResult, 1)
	go func() {
		result, err := runTurn(t, rt, req)
		if err != nil {
			t.Error(err)
		}
		results <- result
	}()
	waitFor(t, "turn/start", func() bool {
		data, _ := os.ReadFile(record)
		return strings.Contains(string(data), `"method":"turn/start"`)
	})
	return results
}

func TestAbortHostCancelsTheTurn(t *testing.T) {
	rt := newRuntime(t)
	record := fakeMuse(t, rt, "hang")
	events := captureEvents(t, rt)
	req := turnRequest(t, filepath.Join(t.TempDir(), "run-5.jsonl"))
	results := startHangingTurn(t, rt, record, req)

	if abortHost(rt, testSession, "run-5") {
		t.Fatal("the Muse host never keeps its process")
	}
	result := <-results
	if result == nil || !result.Cancelled {
		t.Fatalf("result %+v", result)
	}
	if len(events.named("chat:done")) != 0 {
		t.Fatal("a cancelled turn emits no chat:done")
	}
	_, in := readRecords(t, record)
	if got := compact(findMethod(in, "turn/cancel")); !strings.Contains(got, `"id":4611686018427387903`) || !strings.Contains(got, `"sessionId":"sess-new"`) {
		t.Fatalf("turn/cancel %s", got)
	}
	_, lines := runLogTypes(t, req.OutputFile)
	if last := lines[len(lines)-1]; last != `{"cancelled":true,"session_id":"sess-new","type":"result","usage":null}` {
		t.Fatalf("last line %s", last)
	}
}

// registry.CancelProcess reaches the Muse host through the aborter
// registered under the run's backend name.
func TestRegistryCancelSendsCancelToMuseHost(t *testing.T) {
	rt := newRuntime(t)
	muse := model.BackendMuse
	writer, err := store.StartRun(rt, store.StartRunArgs{SessionID: testSession, WorktreeID: "wt-1", SessionName: "s", UserMessageID: "u", UserMessage: "hi", Backend: &muse})
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	socket := socketPath(rt.DataDir, testSession, writer.RunID())
	writeFile(t, socket, "", 0o644)
	_ = os.Remove(socket)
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
		buf := make([]byte, 256)
		n, _ := conn.Read(buf)
		received <- string(buf[:n])
	}()
	sleeper := exec.Command("sleep", "30")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() }()
	if !registry.RegisterDetachedProcess(testSession, sleeper.Process.Pid) {
		t.Fatal("register failed")
	}

	if handled, err := registry.CancelProcess(rt, testSession, "wt-1"); !handled || err != nil {
		t.Fatalf("cancel %v %v", handled, err)
	}
	select {
	case line := <-received:
		if line != "{\"type\":\"cancel\"}\n" {
			t.Fatalf("host got %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel never reached the Muse host socket")
	}
}

func TestAttachedTurn(t *testing.T) {
	rt := newRuntime(t)
	record := fakeMuse(t, rt, "echo")
	events := captureEvents(t, rt)
	req := turnRequest(t, filepath.Join(t.TempDir(), "run-6.jsonl"))
	effort := "max"

	r, err := runAttached(rt, req, backend.NewEvents(rt, req.SessionID, req.WorktreeID), filepath.Join(rt.DataDir, "muse-cli", "muse"), effort)
	if err != nil {
		t.Fatal(err)
	}
	if r.content != "echo: hello msp" || r.sessionID != "sess-new" || r.cancelled || r.usage == nil || r.usage.CacheReadInputTokens != 3 {
		t.Fatalf("response %+v", r)
	}
	if registry.HasNonsurvivableRunningSessions() {
		t.Fatal("attached process must be unregistered")
	}
	if got := chunks(events); got != "echo: hello msp" {
		t.Fatalf("chunks %q", got)
	}
	start, in := readRecords(t, record)
	if start.Env["JEAN_SESSION_ID"] != testSession || !strings.Contains(compact(findMethod(in, "turn/start")), `"reasoningEffort":"max"`) {
		t.Fatalf("env %v", start.Env)
	}
}

func TestResumeTailsAFinishedHostRun(t *testing.T) {
	rt := newRuntime(t)
	events := captureEvents(t, rt)
	muse := model.BackendMuse
	writer, err := store.StartRun(rt, store.StartRunArgs{SessionID: testSession, WorktreeID: "wt-1", SessionName: "s", UserMessageID: "u", UserMessage: "hi", Backend: &muse, ExecutionMode: strPtr("build")})
	if err != nil {
		t.Fatal(err)
	}
	outputFile, _ := writer.OutputFilePath()
	for _, line := range append(append([]string{`{"session_id":"marker-session","type":"session"}`}, fixtureLines(t, "muse-msp-echo-transcript.jsonl")...),
		`{"cancelled":false,"session_id":"marker-session","type":"result","usage":{"inputTokens":12,"outputTokens":4}}`) {
		if err := writer.WriteLine(line); err != nil {
			t.Fatal(err)
		}
	}
	writer.Close()
	metadata, _ := store.LoadMetadata(rt, testSession)
	run := *metadata.FindRun(writer.RunID())
	resumer, err := backend.Capability[backend.Resumer](model.BackendMuse)
	if err != nil {
		t.Fatal(err)
	}

	if outcome, err := resumer.Resume(context.Background(), rt, backend.ResumeRequest{SessionID: testSession, WorktreeID: "wt-1", Run: run, OutputFile: outputFile, Done: func() {}}); outcome != backend.ResumeSkipped || err != nil {
		t.Fatalf("a run without pid is skipped: %v %v", outcome, err)
	}
	pid := uint32(os.Getpid())
	run.PID = &pid
	done := make(chan struct{})
	outcome, err := resumer.Resume(context.Background(), rt, backend.ResumeRequest{
		SessionID: testSession, WorktreeID: "wt-1", Run: run, OutputFile: outputFile, Done: func() { close(done) },
	})
	if outcome != backend.ResumeStarted || err != nil {
		t.Fatalf("resume %v %v", outcome, err)
	}
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("resumed run never ended")
	}
	metadata, _ = store.LoadMetadata(rt, testSession)
	resumed := metadata.FindRun(writer.RunID())
	// The live tailer, as Rust's TurnSink, ends with the parser's usage
	// (session/tokenUsage, turn/completed); history prefers the marker's.
	if resumed.Status != model.RunCompleted || resumed.AssistantMessageID == nil || resumed.MuseSessionID == nil ||
		*resumed.MuseSessionID != "marker-session" || resumed.Usage == nil || resumed.Usage.InputTokens != 0 ||
		metadata.MuseSessionID == nil || *metadata.MuseSessionID != "marker-session" {
		t.Fatalf("run %+v", resumed)
	}
	if registry.IsProcessRegistered(testSession, int(pid)) {
		t.Fatal("resumed run must be unregistered")
	}
	if got := chunks(events); got != "echo: hello msp" || len(events.named("chat:done")) != 1 {
		t.Fatalf("chunks %q done %v", got, events.named("chat:done"))
	}
	// History reads the same run through the registered parser.
	messages, err := store.LoadSessionMessages(rt, testSession)
	if err != nil {
		t.Fatal(err)
	}
	if last := messages[len(messages)-1]; last.Content != "echo: hello msp" || last.Usage == nil || last.Usage.InputTokens != 12 {
		t.Fatalf("history %+v", last)
	}
}

func TestOneShot(t *testing.T) {
	rt := newRuntime(t)
	record := fakeMuse(t, rt, "echo")
	exec := filepath.Join(t.TempDir(), "exec.jsonl")
	writeFile(t, exec, "noise\n"+`{"payload_type":"run.terminal.completed","payload":{"text":"Sure: {\"title\":\"x\"} done"}}`+"\n", 0o644)
	t.Setenv(fakeExecEnv, exec)
	dir := t.TempDir()

	got, err := backend.RunOneShot(context.Background(), rt, model.BackendMuse, backend.OneShotRequest{
		Prompt: "Name it", Model: "muse/spark", JSONSchema: `{"type":"object"}`, WorkingDir: dir,
	})
	if err != nil || got != `{"title":"x"}` {
		t.Fatalf("got %q err %v", got, err)
	}
	start, _ := readRecords(t, record)
	argv := start.Argv
	if strings.Join(argv[:6], " ") != "exec --json --permission-profile :read-only --model spark" || argv[6] != "--output-schema" ||
		argv[8] != "Name it\n\nReturn only one valid JSON object with no markdown. The object must match this JSON Schema exactly: {\"type\":\"object\"}" ||
		start.Cwd != dir {
		t.Fatalf("argv %q cwd %s", argv, start.Cwd)
	}
	if _, err := os.Stat(argv[7]); !os.IsNotExist(err) {
		t.Fatalf("schema file %s must be removed", argv[7])
	}

	// A provider override skips --output-schema (meta provider only).
	_ = os.Remove(record)
	t.Setenv("JEAN_MUSE_PROVIDER", "echo")
	if _, err := backend.RunOneShot(context.Background(), rt, model.BackendMuse, backend.OneShotRequest{Prompt: "p", JSONSchema: "{}"}); err != nil {
		t.Fatal(err)
	}
	start, _ = readRecords(t, record)
	if got := strings.Join(start.Argv[:6], " "); got != "exec --json --permission-profile :read-only --provider echo" || strings.Contains(strings.Join(start.Argv, " "), "--output-schema") {
		t.Fatalf("argv %q", start.Argv)
	}

	t.Setenv(fakeMuseEnv, "exec-fail")
	if _, err := backend.RunOneShot(context.Background(), rt, model.BackendMuse, backend.OneShotRequest{Prompt: "p"}); err == nil || err.Error() != "Muse one-shot request failed: provider down" {
		t.Fatalf("err %v", err)
	}
}

func TestListMuseModelsUsesServeCatalog(t *testing.T) {
	rt := newRuntime(t)
	record := fakeMuse(t, rt, "echo")
	t.Setenv("META_API_KEY", "key")

	out, err := core.Dispatch(context.Background(), rt, "list_muse_models", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"id":"muse/spark-2"`) || !strings.Contains(string(out), `"label":"Spark 2"`) {
		t.Fatalf("models %s", out)
	}
	start, in := readRecords(t, record)
	if findMethod(in, "model/list") == nil || start.Cwd != filepath.Clean(os.TempDir()) || strings.Contains(strings.Join(start.Argv, " "), "--disable-sandbox") {
		t.Fatalf("argv %v cwd %s", start.Argv, start.Cwd)
	}
}

func TestNotInstalled(t *testing.T) {
	rt := newRuntime(t)
	if _, err := runTurn(t, rt, turnRequest(t, filepath.Join(t.TempDir(), "r.jsonl"))); err == nil || err.Error() != "Muse Code CLI not installed" {
		t.Fatalf("run err %v", err)
	}
	if _, err := backend.RunOneShot(context.Background(), rt, model.BackendMuse, backend.OneShotRequest{Prompt: "p"}); err == nil || err.Error() != "Muse Code CLI not installed" {
		t.Fatalf("one-shot err %v", err)
	}
}
