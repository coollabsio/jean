package muse

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	cli "github.com/coollabsio/jean/internal/cli/muse"
)

func fixtureLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func mustDecode(t *testing.T, line string) any {
	t.Helper()
	v, ok := decodeLine(line)
	if !ok {
		t.Fatalf("bad JSON %s", line)
	}
	return v
}

func blocksJSON(t *testing.T, blocks []model.ContentBlock) string {
	t.Helper()
	data, err := model.MarshalCompact(blocks)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func strPtr(s string) *string { return &s }

var uuidV7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestCommandIDIsUUIDv7(t *testing.T) {
	if id := commandID(); !uuidV7.MatchString(id) {
		t.Fatalf("not a UUIDv7: %s", id)
	}
}

func TestRealEchoTranscriptFoldsIntoOneReply(t *testing.T) {
	r, err := parseLines(fixtureLines(t, "muse-msp-echo-transcript.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if r.content != "echo: hello msp" {
		t.Fatalf("content %q", r.content)
	}
	if got := blocksJSON(t, r.blocks); got != `[{"type":"text","text":"echo: hello msp"}]` {
		t.Fatalf("blocks %s", got)
	}
	if r.sessionID != "01a14f1f-c834-7492-baab-0dbc3634ef84" {
		t.Fatalf("session %q", r.sessionID)
	}
	if len(r.toolCalls) != 0 || r.cancelled {
		t.Fatalf("tools %v cancelled %v", r.toolCalls, r.cancelled)
	}
	if r.usage == nil || r.usage.InputTokens != 0 || r.usage.OutputTokens != 0 {
		t.Fatalf("usage from session/tokenUsage: %+v", r.usage)
	}
}

func TestRealEchoTranscriptReportsCompletedTurn(t *testing.T) {
	var outcomes []turnOutcome
	for _, line := range fixtureLines(t, "muse-msp-echo-transcript.jsonl") {
		if outcome, ok := parseTurnOutcome(mustDecode(t, line)); ok {
			outcomes = append(outcomes, outcome)
		}
	}
	if len(outcomes) != 1 || outcomes[0].kind != turnCompleted {
		t.Fatalf("outcomes %+v", outcomes)
	}
}

func sampleRun() *model.RunEntry {
	muse := model.BackendMuse
	return &model.RunEntry{
		RunID: "run-1", UserMessageID: "user-1", UserMessage: "hello msp",
		Model: strPtr("muse/default"), ExecutionMode: strPtr("build"), Backend: &muse,
		StartedAt: 1, EndedAt: func() *uint64 { v := uint64(2); return &v }(), Status: model.RunCompleted,
	}
}

func TestHistoryParseUsesHostMarkersOverServerLines(t *testing.T) {
	log := append([]string{`{"type":"session","session_id":"marker-session"}`}, fixtureLines(t, "muse-msp-echo-transcript.jsonl")...)
	log = append(log, `{"type":"result","session_id":"marker-session","usage":{"inputTokens":12,"outputTokens":4,"cachedTokens":3,"reasoningTokens":0},"cancelled":false}`)

	message, err := parseRunToMessage(log, sampleRun())
	if err != nil {
		t.Fatal(err)
	}
	if message.Content != "echo: hello msp" || message.ID != "assistant-run-1" || message.Timestamp != 2 {
		t.Fatalf("message %+v", message)
	}
	if u := message.Usage; u == nil || u.InputTokens != 12 || u.OutputTokens != 4 || u.CacheReadInputTokens != 3 {
		t.Fatalf("usage %+v", message.Usage)
	}
	if r, _ := parseLines(log); r.sessionID != "marker-session" {
		t.Fatalf("session %q", r.sessionID)
	}
}

func TestHistoryParseFailsOnHostErrorMarker(t *testing.T) {
	_, err := parseRunToMessage([]string{`{"type":"error","error":"Muse exited before the turn completed"}`}, sampleRun())
	if err == nil || err.Error() != "Muse exited before the turn completed" {
		t.Fatalf("err %v", err)
	}
}

func TestToolCallLifecycleBecomesOneToolCallWithOutput(t *testing.T) {
	lines := []string{
		`{"jsonrpc":"2.0","method":"item/started","params":{"sessionId":"s","viewCursor":"v","item":{"itemId":"tool-1","kind":"toolCall","status":"inProgress","revision":1,"turnId":"t","tool":"read_file","args":"{\"path\":\"README.md\"}","callId":"call_abc","displayLabel":{"active":"Reading README.md","done":"Read README.md","neutral":"Read"}}}}`,
		`{"jsonrpc":"2.0","method":"item/delta","params":{"sessionId":"s","viewCursor":"v","itemId":"tool-1","field":"output","delta":"# Jean\n"}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"sessionId":"s","viewCursor":"v","item":{"itemId":"tool-1","kind":"toolCall","status":"completed","revision":2,"turnId":"t","tool":"read_file","args":"{\"path\":\"README.md\"}","callId":"call_abc","visibleOutput":"# Jean\nA desktop app."}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"sessionId":"s","viewCursor":"v","item":{"itemId":"tool-2","kind":"toolCall","status":"failed","revision":1,"turnId":"t","tool":"shell","args":"not json at all","failureReason":"command refused"}}}`,
	}
	r, err := parseLines(lines)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.toolCalls) != 2 {
		t.Fatalf("tools %+v", r.toolCalls)
	}
	read, shell := r.toolCalls[0], r.toolCalls[1]
	if read.ID != "tool-1" || read.Name != "read_file" || string(read.Input) != `{"path":"README.md"}` ||
		read.Output == nil || *read.Output != "# Jean\nA desktop app." || read.IsError != nil {
		t.Fatalf("read %+v", read)
	}
	if string(shell.Input) != `{"raw":"not json at all"}` || shell.Output == nil || *shell.Output != "command refused" ||
		shell.IsError == nil || !*shell.IsError {
		t.Fatalf("shell %+v", shell)
	}
	if got := blocksJSON(t, r.blocks); got != `[{"type":"tool_use","tool_call_id":"tool-1"},{"type":"tool_use","tool_call_id":"tool-2"}]` {
		t.Fatalf("blocks %s", got)
	}
}

func TestToolOutputFallsBackToStreamedDeltas(t *testing.T) {
	r, _ := parseLines([]string{
		`{"method":"item/started","params":{"item":{"itemId":"t","kind":"toolCall","status":"inProgress","tool":"shell","args":null}}}`,
		`{"method":"item/delta","params":{"itemId":"t","field":"output","delta":"line 1\n"}}`,
		`{"method":"item/completed","params":{"item":{"itemId":"t","kind":"toolCall","status":"rejected"}}}`,
	})
	tool := r.toolCalls[0]
	if string(tool.Input) != "{}" || *tool.Output != "line 1\n" || tool.IsError == nil || !*tool.IsError {
		t.Fatalf("tool %+v", tool)
	}
}

func TestReasoningSummaryDeltasBecomeThinkingWithoutDuplication(t *testing.T) {
	parser := newStreamParser()
	var thinking []string
	for _, line := range []string{
		`{"method":"item/started","params":{"item":{"itemId":"r1","kind":"reasoning","status":"inProgress"}}}`,
		`{"method":"item/delta","params":{"itemId":"r1","field":"summary.0","delta":"Look at"}}`,
		`{"method":"item/delta","params":{"itemId":"r1","field":"summary.0","delta":" files"}}`,
		`{"method":"item/delta","params":{"itemId":"r1","field":"summary.1","delta":"Then edit"}}`,
		`{"method":"item/completed","params":{"item":{"itemId":"r1","kind":"reasoning","status":"completed","summary":["Look at files","Then edit"]}}}`,
	} {
		for _, item := range parser.parse(mustDecode(t, line)) {
			if item.kind != itemThinking {
				t.Fatalf("unexpected %+v", item)
			}
			thinking = append(thinking, item.text)
		}
	}
	if got := strings.Join(thinking, ""); got != "Look at files\nThen edit" {
		t.Fatalf("thinking %q", got)
	}
}

func TestAgentMessageCompletedWithoutDeltasEmitsFullText(t *testing.T) {
	items := newStreamParser().parse(mustDecode(t, `{"method":"item/completed","params":{"item":{"itemId":"m1","kind":"agentMessage","status":"completed","text":"Done."}}}`))
	if len(items) != 1 || items[0].kind != itemText || items[0].text != "Done." {
		t.Fatalf("items %+v", items)
	}
}

func TestCompletedTextThatDisagreesWithDeltasEmitsNothingMore(t *testing.T) {
	parser := newStreamParser()
	parser.parse(mustDecode(t, `{"method":"item/started","params":{"item":{"itemId":"m1","kind":"agentMessage","status":"inProgress"}}}`))
	parser.parse(mustDecode(t, `{"method":"item/delta","params":{"itemId":"m1","delta":"Hello"}}`))
	if items := parser.parse(mustDecode(t, `{"method":"item/completed","params":{"item":{"itemId":"m1","kind":"agentMessage","status":"completed","text":"Bye"}}}`)); len(items) != 0 {
		t.Fatalf("items %+v", items)
	}
}

func TestFailedTurnCarriesErrorMessage(t *testing.T) {
	cases := map[string]turnOutcome{
		`{"method":"turn/completed","params":{"terminal":"failed","error":{"kind":"provider","message":"quota exhausted","retryable":false}}}`: {kind: turnFailed, message: "quota exhausted"},
		`{"method":"turn/completed","params":{"terminal":"failed","reason":"no provider"}}`:                                                    {kind: turnFailed, message: "no provider"},
		`{"method":"turn/completed","params":{"terminal":"failed"}}`:                                                                           {kind: turnFailed, message: "Muse turn failed"},
		`{"method":"turn/completed","params":{"terminal":"cancelled"}}`:                                                                        {kind: turnCancelled},
		`{"method":"turn/completed","params":{}}`:                                                                                              {kind: turnCompleted},
	}
	for line, want := range cases {
		if got, ok := parseTurnOutcome(mustDecode(t, line)); !ok || got != want {
			t.Errorf("%s: got %+v", line, got)
		}
	}
	if _, ok := parseTurnOutcome(mustDecode(t, `{"method":"turn/completed"}`)); ok {
		t.Error("turn/completed without params is not an outcome")
	}
}

func TestApprovalDecisionFollowsMode(t *testing.T) {
	params := mustDecode(t, `{"sessionId":"s","approvalId":"a1","currentRequirementId":{"approvalId":"a1","sourceIndex":0},
		"availableChoices":[{"choiceId":"allow-once","decision":"approved","label":"Allow","scope":"once"},{"choiceId":"deny","decision":"denied","label":"Deny","scope":"once"}]}`)
	approve := approvalDecision(params, true)
	if approve["choiceId"] != "allow-once" || compact(approve["requirementId"]) != `{"approvalId":"a1","sourceIndex":0}` {
		t.Fatalf("approve %v", approve)
	}
	deny := approvalDecision(params, false)
	if deny["choiceId"] != "deny" || !uuidV7.MatchString(deny["commandId"].(string)) {
		t.Fatalf("deny %v", deny)
	}
	prefixOnly := mustDecode(t, `{"sessionId":"s","approvalId":"a","currentRequirementId":1,"availableChoices":[{"choiceId":"always","decision":"approvedForSession"}]}`)
	if got := approvalDecision(prefixOnly, true); got["choiceId"] != "always" {
		t.Fatalf("prefix match %v", got)
	}
	if got := approvalDecision(mustDecode(t, `{"availableChoices":[{"choiceId":"x","decision":"approved"}]}`), true); got != nil {
		t.Fatalf("missing ids must not decide: %v", got)
	}
}

// The client acknowledges approval/request, decides by mode, refuses
// user-input prompts, and skips garbage lines.
func TestClientAnswersServerRequests(t *testing.T) {
	serverOut := strings.Join([]string{
		`not json`,
		`{"jsonrpc":"2.0","id":"srv-1","method":"approval/request","params":{"sessionId":"s","approvalId":"a","currentRequirementId":"r","availableChoices":[{"choiceId":"no","decision":"denied"}]}}`,
		`{"jsonrpc":"2.0","id":7,"method":"userInput/request","params":{}}`,
		`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`,
	}, "\n") + "\n"
	var written strings.Builder
	client := newMSPClient(&written, strings.NewReader(serverOut), cli.ModeFor("plan"))
	var seen []string
	result, err := client.request("ping", map[string]any{}, func(v any) error { seen = append(seen, compact(v)); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if compact(result) != `{"id":1,"jsonrpc":"2.0","result":{"ok":true}}` || len(seen) != 2 {
		t.Fatalf("result %s seen %v", compact(result), seen)
	}
	lines := strings.Split(strings.TrimSpace(written.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("written %v", lines)
	}
	if lines[0] != `{"id":1,"jsonrpc":"2.0","method":"ping","params":{}}` ||
		lines[1] != `{"id":"srv-1","jsonrpc":"2.0","result":{}}` ||
		lines[3] != `{"error":{"code":-32601,"message":"Jean does not present Muse user-input prompts"},"id":7,"jsonrpc":"2.0"}` {
		t.Fatalf("written %v", lines)
	}
	decide := mustDecode(t, lines[2])
	if m, _ := getStr(decide, "method"); m != "approval/decide" || compact(mustGet(decide, "id")) != "2" {
		t.Fatalf("decide %s", lines[2])
	}
	if choice, _ := pointer(decide, "params", "choiceId"); choice != "no" {
		t.Fatalf("decide %s", lines[2])
	}
	if _, err := client.request("again", map[string]any{}, ignoreLines); err == nil || err.Error() != "Muse exited before responding to again" {
		t.Fatalf("eof err %v", err)
	}
}

func TestClientRequestErrorUsesServerMessage(t *testing.T) {
	client := newMSPClient(io.Discard, strings.NewReader(`{"id":1,"error":{"code":1,"message":"bad session"}}`), cli.ModeFor(""))
	if _, err := client.request("session/resume", map[string]any{}, ignoreLines); err == nil || err.Error() != "Muse session/resume failed: bad session" {
		t.Fatalf("err %v", err)
	}
}

func mustGet(v any, key string) any {
	field, _ := get(v, key)
	return field
}

func TestJeanMCPEntryConvertsToOptionalMSPStdioServer(t *testing.T) {
	entry := json.RawMessage(`{"jean": {"type": "stdio", "command": "/opt/jean", "args": ["--jean-mcp-stdio"], "env": {"JEAN_MCP_TOKEN": "t"}}, "broken": {"url": "x"}}`)
	got := compact(mspMCPServers(entry))
	if got != `{"jean":{"args":["--jean-mcp-stdio"],"command":"/opt/jean","env":{"JEAN_MCP_TOKEN":"t"},"mode":"optional","transport":"stdio"}}` {
		t.Fatalf("servers %s", got)
	}
	if mspMCPServers(json.RawMessage(`{}`)) != nil || mspMCPServers(nil) != nil {
		t.Fatal("empty entry must give no servers")
	}
}

func TestRealExecJSONYieldsTerminalTextAndJSONExtractionIsTolerant(t *testing.T) {
	text, err := execTerminalText(strings.Join(fixtureLines(t, "muse-exec-echo.jsonl"), "\n"))
	if err != nil || text != "echo: Return only one valid JSON object with no markdown." {
		t.Fatalf("text %q err %v", text, err)
	}
	if got, err := backend.ExtractJSONObject("Sure:\n```json\n{\"slug\":\"x\"}\n```", "Muse"); err != nil || got != `{"slug":"x"}` {
		t.Fatalf("extract %q %v", got, err)
	}
	if _, err := backend.ExtractJSONObject(text, "Muse"); err == nil {
		t.Fatal("plain text has no JSON object")
	}
	failed := `{"payload_type":"run.terminal.failed","payload":{"kind":"run_terminal","terminal":"failed","reason":"provider down"}}`
	if _, err := execTerminalText(failed); err == nil || err.Error() != "provider down" {
		t.Fatalf("failed err %v", err)
	}
	if _, err := execTerminalText(`{"payload_type":"run.terminal.failed","payload":{"error":{"code":5}}}`); err == nil || err.Error() != `{"code":5}` {
		t.Fatalf("object reason err %v", err)
	}
	if _, err := execTerminalText("garbage\n"); err == nil || err.Error() != "Muse exec produced no terminal record" {
		t.Fatalf("no terminal err %v", err)
	}
}

func TestInjectsJeanPlanToolFromMusePlanText(t *testing.T) {
	r := response{sessionID: "session-1", content: "1. Inspect\n2. Implement"}
	tool := injectSyntheticPlan(&r)
	if tool == nil || tool.Name != "ExitPlanMode" || string(tool.Input) != `{"plan":"1. Inspect\n2. Implement","source":"muse"}` {
		t.Fatalf("tool %+v", tool)
	}
	if injectSyntheticPlan(&r) != nil {
		t.Fatal("a second plan tool must not be injected")
	}
	if injectSyntheticPlan(&response{content: "  "}) != nil {
		t.Fatal("empty content has no plan")
	}
}

func TestSocketPathIsShortUnderAppData(t *testing.T) {
	appData := "/Users/heyandras/Library/Application Support/com.jean.desktop"
	path := socketPath(appData, "b1c8040f-8e62-48b7-b915-36c2bac0e1de", "1489571e-fdd5-45ed-a1b9-bf0ba4943924")
	if path != appData+"/m/sb1c8040f-r1489571e.sock" || len(path) >= 104 {
		t.Fatalf("path %s", path)
	}
	if got := socketPath("/d", "--", ""); got != "/d/m/sx-rx.sock" {
		t.Fatalf("fallback path %s", got)
	}
}

func TestHostArgsParseWithLeadingHostFlag(t *testing.T) {
	t.Setenv(developerPromptEnv, "You are Jean.")
	t.Setenv(mcpServersEnv, `{"jean":{"command":"/opt/jean"}}`)
	config, err := parseHostArgs([]string{
		HostArg, "--socket", "/tmp/s.sock", "--output", "/tmp/run.jsonl", "--cwd", "/tmp/repo",
		"--muse-cli", "/opt/muse", "--model", "muse/muse-spark-1.2", "--execution-mode", "build",
		"--muse-arg", "--socket", "--muse-arg", "-c", "--muse-arg", "run.x=1",
	})
	if err != nil {
		t.Fatal(err)
	}
	// User flags are values of --muse-arg, never host flags.
	if strings.Join(config.extraArgs, " ") != "--socket -c run.x=1" || config.socketPath != "/tmp/s.sock" ||
		config.outputFile != "/tmp/run.jsonl" || config.cwd != "/tmp/repo" || config.museCLI != "/opt/muse" ||
		config.model != "muse/muse-spark-1.2" || config.executionMode != "build" || config.existingSession != "" {
		t.Fatalf("config %+v", config)
	}
	if config.developerPrompt != "You are Jean." || compact(config.mcpServers) != `{"jean":{"command":"/opt/jean"}}` {
		t.Fatalf("env config %+v", config)
	}
	if _, err := parseHostArgs([]string{HostArg, "--socket", "/s"}); err == nil || err.Error() != "--output is required" {
		t.Fatalf("missing flag err %v", err)
	}
}

func TestServeArgsFollowModeTable(t *testing.T) {
	got := serveArgs(serveOptions{
		mode: cli.ModeFor("yolo"), model: "muse/spark", provider: "echo",
		developerPrompt: "  Use <tags> & \"quotes\"  ", extraArgs: []string{"--log-level", "debug"},
	})
	want := []string{"serve", "--trust-workspace", "--disable-request-user-input", "--provider", "echo",
		"--model", "spark", "--disable-sandbox", "-c", `run.developer_prompt="Use <tags> & \"quotes\""`, "--log-level", "debug"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("args\n%q\nwant\n%q", got, want)
	}
	if got := serveArgs(serveOptions{mode: cli.ModeFor("plan"), model: "muse/default"}); len(got) != 3 {
		t.Fatalf("plan args %q", got)
	}
}

func TestHostCommandLines(t *testing.T) {
	message := "hi\nthere"
	if got := hostCommandLine("prompt", &message); got != "{\"message\":\"hi\\nthere\",\"type\":\"prompt\"}\n" {
		t.Fatalf("prompt %q", got)
	}
	if got := hostCommandLine("cancel", nil); got != "{\"type\":\"cancel\"}\n" {
		t.Fatalf("cancel %q", got)
	}
}

func TestResultMarkers(t *testing.T) {
	completed := mustDecode(t, `{"method":"turn/completed","params":{"terminal":"completed","usage":{"inputTokens":1}}}`)
	cases := []struct {
		name      string
		completed any
		ended     bool
		err       error
		cancelled bool
		want      string
	}{
		{"completed", completed, true, nil, false, `{"cancelled":false,"session_id":"s","type":"result","usage":{"inputTokens":1}}`},
		{"cancelled before prompt", nil, false, nil, true, `{"cancelled":true,"session_id":"s","type":"result","usage":null}`},
		{"eof", nil, false, nil, false, `{"error":"Muse exited before the turn completed","session_id":"s","type":"error"}`},
		{"error", nil, false, io.ErrUnexpectedEOF, false, `{"error":"unexpected EOF","session_id":"s","type":"error"}`},
		{"failed", mustDecode(t, `{"method":"turn/completed","params":{"terminal":"failed","reason":"down"}}`), true, nil, false, `{"error":"down","session_id":"s","type":"error"}`},
		{"server cancelled", mustDecode(t, `{"method":"turn/completed","params":{"terminal":"cancelled"}}`), true, nil, false, `{"cancelled":true,"session_id":"s","type":"result","usage":null}`},
	}
	for _, c := range cases {
		if got := compact(resultMarker("s", c.completed, c.ended, c.err, c.cancelled)); got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
	}
}
