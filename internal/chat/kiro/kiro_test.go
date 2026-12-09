package kiro

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/acpwire"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
)

func mustParse(t *testing.T, text string) any {
	t.Helper()
	v, ok := acpwire.ParseJSON(text)
	if !ok {
		t.Fatalf("invalid JSON %s", text)
	}
	return v
}

func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	if acpwire.Encode(got) != acpwire.Encode(mustParse(t, want)) {
		t.Fatalf("got %s, want %s", acpwire.Encode(got), want)
	}
}

// recordedLines is one short turn recorded from kiro-cli 2.33.0
// (`kiro-cli acp --agent-engine=v3`).
func recordedLines(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/kiro-acp-turn.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestReplaysRecordedTurnIntoTextThinkingToolsAndUsage(t *testing.T) {
	var r acpwire.Response
	var promptResult any
	for _, line := range recordedLines(t) {
		value := mustParse(t, line)
		if item, ok := acpwire.ParseStreamItem(value); ok {
			r.Apply(item)
		}
		if _, hasID := acpwire.Lookup(value, "id"); hasID {
			promptResult = value
		}
	}
	if promptResult == nil {
		t.Fatal("fixture has no session/prompt result")
	}
	wantText := `hello.txt was read successfully and contains "hello from fixture". missing.txt does not exist, so the read failed with an ENOENT error, as expected.`
	if r.Content != wantText {
		t.Fatalf("content %q", r.Content)
	}
	want := []model.ContentBlock{
		model.ThinkingBlock("Read hello.txt first, then missing.txt."),
		model.ToolUseBlock("toolu_read_hello"),
		model.ToolUseBlock("toolu_read_missing"),
		model.TextBlock(wantText),
	}
	if len(r.ContentBlocks) != len(want) {
		t.Fatalf("blocks %+v", r.ContentBlocks)
	}
	for i := range want {
		if r.ContentBlocks[i] != want[i] {
			t.Fatalf("block %d: %+v, want %+v", i, r.ContentBlocks[i], want[i])
		}
	}
	if len(r.ToolCalls) != 2 {
		t.Fatalf("tools %+v", r.ToolCalls)
	}
	hello := r.ToolCalls[0]
	if hello.Name != "Read File" || !strings.Contains(string(hello.Input), `"path":"/workspace/hello.txt"`) || hello.IsError != nil {
		t.Fatalf("hello %+v", hello)
	}
	// The ACP content text wins over the structured rawOutput object.
	if hello.Output == nil || !strings.HasPrefix(*hello.Output, `<file name="/workspace/hello.txt"`) || !strings.Contains(*hello.Output, "hello from fixture") {
		t.Fatalf("hello output %v", hello.Output)
	}
	missing := r.ToolCalls[1]
	if missing.IsError == nil || !*missing.IsError || missing.Output == nil || !strings.Contains(*missing.Output, "ENOENT") {
		t.Fatalf("missing %+v", missing)
	}
	usage := acpwire.UsageFromResult(promptResult)
	if usage == nil || *usage != (model.UsageData{InputTokens: 1200, OutputTokens: 48, CacheReadInputTokens: 900, CacheCreationInputTokens: 16}) {
		t.Fatalf("usage %+v", usage)
	}
	if acpwire.IsString(acpwire.Pointer(promptResult, "result", "stopReason"), "cancelled") {
		t.Fatal("the recorded turn was not cancelled")
	}
}

func TestIgnoresSessionInfoAndKiroExtensionNotifications(t *testing.T) {
	for _, line := range recordedLines(t) {
		value := mustParse(t, line)
		if acpwire.IsString(acpwire.Pointer(value, "params", "update", "sessionUpdate"), "session_info_update") {
			if _, ok := acpwire.ParseStreamItem(value); ok {
				t.Fatalf("parsed %s", line)
			}
		}
	}
	extension := mustParse(t, `{"jsonrpc":"2.0","method":"_kiro/sessions/changed","params":{"upserted":[]}}`)
	if _, ok := acpwire.ParseStreamItem(extension); ok {
		t.Fatal("parsed a Kiro extension notification")
	}
}

func TestHistoryReplaysRecordedTurnAsKiro(t *testing.T) {
	lines := append(recordedLines(t),
		`{"cancelled":false,"session_id":"sess_kiro_fixture","type":"result","usage":{"input_tokens":7,"output_tokens":3}}`)
	message, err := parseRunToMessage(lines, &model.RunEntry{RunID: "run-1", StartedAt: 100})
	if err != nil {
		t.Fatal(err)
	}
	if message.Backend == nil || *message.Backend != model.BackendKiro || message.ID != "assistant-run-1" || message.Cancelled {
		t.Fatalf("message %+v", message)
	}
	if len(message.ToolCalls) != 2 || !strings.HasPrefix(message.Content, "hello.txt was read") {
		t.Fatalf("message %+v", message)
	}
	if message.Usage == nil || message.Usage.InputTokens != 7 || message.Usage.OutputTokens != 3 {
		t.Fatalf("usage %+v", message.Usage)
	}
}

func TestHistoryRecoversPartialCancelledRunAndFallsBackForLegacyLogs(t *testing.T) {
	var run model.RunEntry
	if err := json.Unmarshal([]byte(`{"run_id":"run-1","user_message_id":"user-1","user_message":"Read a file","started_at":100,"status":"cancelled","cancelled":true}`), &run); err != nil {
		t.Fatal(err)
	}
	update := func(u string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"kiro-test","update":` + u + `}}`
	}
	lines := []string{
		`{"session_id":"kiro-test","subtype":"init","type":"system"}`,
		update(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Partial answer"}}`),
		update(`{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read"}`),
		update(`{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"partial output"}`),
		"{incomplete",
	}
	message, err := parseRunToMessage(lines, &run)
	if err != nil {
		t.Fatal(err)
	}
	if message.Content != "Partial answer" || !message.Cancelled || len(message.ContentBlocks) != 2 {
		t.Fatalf("message %+v", message)
	}
	if out := message.ToolCalls[0].Output; out == nil || *out != "partial output" {
		t.Fatalf("tool %+v", message.ToolCalls[0])
	}
	legacy := []string{`{"type":"assistant","message":{"content":[{"type":"text","text":"legacy reply"}]}}`}
	message, err = parseRunToMessage(legacy, &run)
	if err != nil || !strings.Contains(message.Content, "legacy reply") {
		t.Fatalf("legacy %+v %v", message, err)
	}
}

func TestMapsJeanExecutionModesToKiroModes(t *testing.T) {
	for mode, want := range map[string]string{"plan": "plan", "build": "vibe", "yolo": "autonomous", "supervised": "vibe", "": "vibe"} {
		if got := permissionMode(mode); got != want {
			t.Errorf("%q: got %q, want %q", mode, got, want)
		}
	}
}

func TestSelectedAgentOverridesExecutionModeForTheModeSelector(t *testing.T) {
	for _, c := range []struct{ agent, mode, want string }{
		{"semantic_reviewer", "build", "semantic_reviewer"},
		{"code-reviewer", "plan", "code-reviewer"},
		{"  bug-fix  ", "yolo", "bug-fix"},
		{"", "plan", "plan"},
		{"", "yolo", "autonomous"},
		{"   ", "build", "vibe"},
		{"default", "plan", "plan"},
		{"", "", "vibe"},
	} {
		if got := resolvedMode(c.agent, c.mode); got != c.want {
			t.Errorf("%q/%q: got %q, want %q", c.agent, c.mode, got, c.want)
		}
	}
}

func TestKiroModelStripsNamespaceAndDropsSentinels(t *testing.T) {
	for in, want := range map[string]string{"kiro/auto": "auto", "kiro/claude-sonnet-4.6": "claude-sonnet-4.6", "auto": "auto", "kiro/default": "", "default": "", "": "", "kiro/": ""} {
		if got := kiroModel(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestSelectionsSkipDefaultModelAndUnsentEfforts(t *testing.T) {
	effort := func(e model.EffortLevel) *model.EffortLevel { return &e }
	cases := []struct {
		model  string
		effort *model.EffortLevel
		want   []selection
	}{
		{"kiro/auto", effort(model.EffortHigh), []selection{{"mode", "vibe"}, {"model", "auto"}, {"effortLevel", "high"}}},
		{"default", nil, []selection{{"mode", "vibe"}}},
		{"", effort(model.EffortOff), []selection{{"mode", "vibe"}}},
		{"", effort(model.EffortAdaptive), []selection{{"mode", "vibe"}}},
	}
	for _, c := range cases {
		got := selections("vibe", c.model, c.effort)
		if len(got) != len(c.want) {
			t.Fatalf("%q: got %v, want %v", c.model, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%q: got %v, want %v", c.model, got, c.want)
			}
		}
	}
}

func TestSessionLoadResendsClientInputsWithSelectedMode(t *testing.T) {
	init := mustParse(t, `{"result":{"agentCapabilities":{"loadSession":true}}}`)
	servers := []any{map[string]any{"name": "jean", "command": "/bin/jean-mcp", "args": []any{}, "env": []any{}}}
	method, params, err := sessionRequest(init, "sess_saved", "/repo", servers, resolvedMode("semantic_reviewer", "plan"))
	if err != nil || method != "session/load" {
		t.Fatalf("method %q err %v", method, err)
	}
	assertJSON(t, params, `{
		"sessionId":"sess_saved","cwd":"/repo","additionalDirectories":[],
		"mcpServers":[{"name":"jean","command":"/bin/jean-mcp","args":[],"env":[]}],
		"_meta":{"kiro":{"modeId":"semantic_reviewer"}}
	}`)
	method, params, err = sessionRequest(mustParse(t, `{}`), "", "/repo", []any{}, "vibe")
	if err != nil || method != "session/new" {
		t.Fatalf("method %q err %v", method, err)
	}
	assertJSON(t, params, `{"cwd":"/repo","mcpServers":[],"additionalDirectories":[],"_meta":{"kiro":{"modeId":"vibe"}}}`)
	_, _, err = sessionRequest(mustParse(t, `{"result":{"agentCapabilities":{}}}`), "sess_saved", "/repo", []any{}, "vibe")
	if err == nil || err.Error() != "Kiro ACP cannot load the saved session. Start a new chat session." {
		t.Fatalf("err %v", err)
	}
}

func TestReaderReportsKiroDeadlineEOFAndKeepsDeliveringAfterCancel(t *testing.T) {
	lines := make(chan acpwire.Line, 4)
	reader := &acpwire.Reader{Lines: lines, Cancelled: registry.NewCancelFlag(context.Background()), Label: label}
	if _, err := reader.Next(time.Now(), false); err == nil || err.Error() != "Kiro ACP response timed out" {
		t.Fatalf("err %v", err)
	}
	// After session/cancel the prompt loop must still drain the cancelled
	// stopReason reply.
	reader.Cancelled.Cancel()
	if _, err := reader.Next(time.Now().Add(time.Minute), true); err == nil || err.Error() != "Kiro request cancelled" {
		t.Fatalf("err %v", err)
	}
	lines <- acpwire.Line{Text: "not json"}
	lines <- acpwire.Line{Text: `{"id":5,"result":{"stopReason":"cancelled"}}`}
	deadline := time.Now().Add(5 * time.Second)
	if value, err := reader.Next(deadline, false); value != nil || err != nil {
		t.Fatalf("not json: %v %v", value, err)
	}
	if value, err := reader.Next(deadline, false); err != nil || !acpwire.IsString(acpwire.Pointer(value, "result", "stopReason"), "cancelled") {
		t.Fatalf("reply: %v %v", value, err)
	}
	close(lines)
	if _, err := reader.Next(deadline, false); err == nil || err.Error() != "Kiro ACP exited before responding" {
		t.Fatalf("err %v", err)
	}
}
