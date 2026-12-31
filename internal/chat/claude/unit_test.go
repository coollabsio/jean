package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/jeanmcp"
)

func TestImplementModesDisallowPlanTools(t *testing.T) {
	want := []string{"--disallowedTools", "EnterPlanMode", "--disallowedTools", "ExitPlanMode"}
	for _, mode := range []string{"", "build", "yolo", "auto", "supervised"} {
		if got := disallowedToolsArgs(mode); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v", mode, got)
		}
	}
	if got := disallowedToolsArgs("plan"); len(got) != 0 {
		t.Errorf("plan: %v", got)
	}
}

func TestAutoCompactWindowAcceptsCLIFormsOnly(t *testing.T) {
	for _, ok := range []string{"auto", "200k", "1M", "500000"} {
		if !isValidAutoCompactWindow(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "k", "--model", "200 k", "1m", "Auto"} {
		if isValidAutoCompactWindow(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestSplitFastModel(t *testing.T) {
	for in, want := range map[string]struct {
		base string
		fast bool
	}{
		"opus-fast":                {"opus", true},
		"claude-opus-4-6[1m]-fast": {"claude-opus-4-6[1m]", true},
		"opus":                     {"opus", false},
		"claude-opus-4-6[1m]":      {"claude-opus-4-6[1m]", false},
		"claude-fable-5":           {"claude-fable-5", false},
	} {
		base, fast := splitFastModel(in)
		if base != want.base || fast != want.fast {
			t.Errorf("%s: %s %t", in, base, fast)
		}
	}
}

func TestPermissionModes(t *testing.T) {
	for mode, want := range map[string]string{
		"yolo": "bypassPermissions", "supervised": "default", "auto": "auto",
		"build": "acceptEdits", "plan": "plan", "": "acceptEdits",
	} {
		if got := claudePermissionMode(mode); got != want {
			t.Errorf("%q: %s", mode, got)
		}
	}
	if !claudeNeedsRootSandboxEnv("yolo", true) || claudeNeedsRootSandboxEnv("yolo", false) ||
		claudeNeedsRootSandboxEnv("build", true) || claudeNeedsRootSandboxEnv("", true) {
		t.Fatal("IS_SANDBOX only for root YOLO")
	}
}

func TestPermissionPromptToolRoutesSupervisedAndYoloChromeToJeanMCP(t *testing.T) {
	server := jeanmcp.CurrentMode().ServerName()
	config := `{"mcpServers":{"` + server + `":{}}}`
	tool := "mcp__" + server + "__claude_permission_prompt"

	args, env := permissionPromptArgs("supervised", false, config)
	if !reflect.DeepEqual(args, []string{"--permission-prompt-tool", tool}) || !slices.Contains(env, "MCP_TOOL_TIMEOUT=86400000") {
		t.Fatalf("supervised: %v %v", args, env)
	}
	args, env = permissionPromptArgs("yolo", true, config)
	if !reflect.DeepEqual(args, []string{"--permission-prompt-tool", tool}) || len(env) != 0 {
		t.Fatalf("yolo chrome: %v %v", args, env)
	}
	for _, c := range []struct {
		mode   string
		chrome bool
	}{{"yolo", false}, {"build", true}, {"auto", true}, {"plan", true}} {
		if args, _ := permissionPromptArgs(c.mode, c.chrome, config); len(args) != 0 {
			t.Errorf("%s chrome=%t must not add the tool", c.mode, c.chrome)
		}
	}
	// Without Jean MCP, Supervised keeps the after-turn approval card.
	if args, env := permissionPromptArgs("supervised", false, ""); len(args)+len(env) != 0 {
		t.Fatal("no Jean MCP must add nothing")
	}
	if _, ok := jeanPermissionPromptTool(`{"mcpServers":{"github":{}}}`); ok {
		t.Fatal("github only is not Jean MCP")
	}
}

func TestMergeClaudeSettings(t *testing.T) {
	profile, _ := parseLine(`{"env":{"ANTHROPIC_API_KEY":"secret"},"fastMode":false}`)
	merged := compactJSON(mergeClaudeSettings(profile, map[string]any{"fastMode": true, "ultracode": true}))
	if merged != `{"env":{"ANTHROPIC_API_KEY":"secret"},"fastMode":true,"ultracode":true}` {
		t.Fatal(merged)
	}
	notObject, _ := parseLine(`[1,2]`)
	if got := compactJSON(mergeClaudeSettings(notObject, map[string]any{"alwaysThinkingEnabled": false})); got != `{"alwaysThinkingEnabled":false}` {
		t.Fatal(got)
	}
}

func TestPrivateSettingsFileIsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix modes")
	}
	path := filepath.Join(t.TempDir(), "nested", "s.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("old-longer-content"), 0o644)
	if err := writePrivateSettingsFile(path, "{}"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(data) != "{}" || info.Mode().Perm() != 0o600 {
		t.Fatalf("%q %v", data, info.Mode())
	}
}

func TestHelpTextFlagDetectionMatchesWholeTokens(t *testing.T) {
	help := "  --system-prompt <prompt>  System prompt\n  --system-prompt-snapshot <on|off>  Record"
	if !helpTextMentionsFlag(help, "--system-prompt-snapshot") {
		t.Fatal("missed flag")
	}
	if helpTextMentionsFlag("  --system-prompt <prompt>  System prompt", "--system-prompt-snapshot") {
		t.Fatal("prefix matched")
	}
}

func TestProfileEnvReadsStringEntries(t *testing.T) {
	env, err := profileEnvFromSettings(`{"env":{"ANTHROPIC_BASE_URL":"https://api.minimax.io/anthropic","ANTHROPIC_AUTH_TOKEN":"secret","IGNORED_NON_STRING":123}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ANTHROPIC_AUTH_TOKEN=secret", "ANTHROPIC_BASE_URL=https://api.minimax.io/anthropic"}
	if !reflect.DeepEqual(env, want) {
		t.Fatal(env)
	}
}

func TestMCPConfigAutoAllowsServerAndWildcardTools(t *testing.T) {
	config := `{"mcpServers":{"jean-dev":{"type":"stdio","command":"jean"},"github":{"type":"stdio","command":"github-mcp"}}}`
	args, denied := appendMCPConfigArgs(nil, config, func() []string { t.Fatal("known servers only for external servers"); return nil })
	if len(denied) != 0 {
		t.Fatal(denied)
	}
	for _, want := range []string{"--mcp-config", config, "--strict-mcp-config", "mcp__jean-dev", "mcp__jean-dev__*", "mcp__github", "mcp__github__*"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %s in %v", want, args)
		}
	}
}

func TestExternalMCPServersDropStrictModeAndDenyDisabledServers(t *testing.T) {
	config := `{"mcpServers":{"github":{"type":"stdio","command":"github-mcp"},"claude.ai Gmail":{"jeanExternal":true,"target":"https://x"}}}`
	args, denied := appendMCPConfigArgs(nil, config, func() []string {
		return []string{"github", "notion", "claude.ai Gmail", "claude.ai Google Drive"}
	})
	if !reflect.DeepEqual(denied, []string{"notion", "claude.ai Google Drive"}) {
		t.Fatal(denied)
	}
	if slices.Contains(args, "--strict-mcp-config") {
		t.Fatal("strict with external servers")
	}
	i := slices.Index(args, "--mcp-config")
	if i < 0 || args[i+1] != `{"mcpServers":{"github":{"command":"github-mcp","type":"stdio"}}}` {
		t.Fatal(args)
	}
	if !slices.Contains(args, "mcp__claude_ai_Gmail__*") || !slices.Contains(args, "mcp__github__*") {
		t.Fatal(args)
	}
}

func TestOnlyExternalMCPServersSkipMCPConfigFlag(t *testing.T) {
	args, denied := appendMCPConfigArgs(nil, `{"mcpServers":{"claude.ai Gmail":{"jeanExternal":true}}}`, func() []string { return nil })
	if len(denied) != 0 || slices.Contains(args, "--mcp-config") || slices.Contains(args, "--strict-mcp-config") || !slices.Contains(args, "mcp__claude_ai_Gmail") {
		t.Fatal(args, denied)
	}
}

func TestStartupFailureMessage(t *testing.T) {
	if msg, _ := startupFailureMessage(true, false, "", []string{"claude: command not found"}); msg != "Claude CLI failed: claude: command not found" {
		t.Fatal(msg)
	}
	msg, ok := startupFailureMessage(true, false, "", nil)
	if !ok || !strings.Contains(msg, "produced no output") || !strings.Contains(msg, "WSL") {
		t.Fatal(msg)
	}
	for _, c := range []struct {
		failed, cancelled bool
		content           string
	}{{true, true, ""}, {true, false, "done"}, {false, false, ""}} {
		if _, ok := startupFailureMessage(c.failed, c.cancelled, c.content, nil); ok {
			t.Errorf("%+v must not fail", c)
		}
	}
}

func mustParse(t *testing.T, s string) any {
	t.Helper()
	v, ok := parseLine(s)
	if !ok {
		t.Fatalf("bad JSON %s", s)
	}
	return v
}

func TestAssistantAPIErrorText(t *testing.T) {
	auth := mustParse(t, `{"type":"assistant","error":"authentication_failed","parent_tool_use_id":null,"message":{"model":"<synthetic>","content":[{"type":"text","text":"Failed to authenticate: OAuth session expired and could not be refreshed"}]}}`)
	if got, _ := assistantAPIErrorText(auth); got != "Failed to authenticate: OAuth session expired and could not be refreshed" {
		t.Fatal(got)
	}
	if _, ok := assistantAPIErrorText(mustParse(t, `{"type":"assistant","message":{"content":[{"type":"text","text":"Hello"}]}}`)); ok {
		t.Fatal("normal message is no error")
	}
	if _, ok := assistantAPIErrorText(mustParse(t, `{"type":"assistant","error":"rate_limit","parent_tool_use_id":"toolu_1","message":{"content":[{"type":"text","text":"API Error"}]}}`)); ok {
		t.Fatal("subagent error is not the turn's")
	}
	if got, _ := assistantAPIErrorText(mustParse(t, `{"type":"assistant","error":"billing_error","message":{"content":[]}}`)); got != "Claude API error: billing_error" {
		t.Fatal(got)
	}
}

func TestResultErrorText(t *testing.T) {
	for line, want := range map[string]string{
		`{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate: OAuth session expired"}`: "Failed to authenticate: OAuth session expired",
		`{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["No conversation found"]}`:        "No conversation found",
		`{"type":"result","subtype":"error_max_turns","is_error":true}`:                                                  "Claude CLI failed: error_max_turns",
	} {
		if got, _ := resultErrorText(mustParse(t, line)); got != want {
			t.Errorf("%s: %s", line, got)
		}
	}
	if _, ok := resultErrorText(mustParse(t, `{"type":"result","subtype":"success","is_error":false,"result":"Done"}`)); ok {
		t.Fatal("success is no error")
	}
	notFound, _ := resultErrorText(mustParse(t, `{"type":"result","is_error":true,"errors":["No conversation found with session ID: 1234-abcd"]}`))
	if !isSessionNotFoundText(notFound) || isSessionNotFoundText("No conversation found") || isSessionNotFoundText("Hello") {
		t.Fatal("session-not-found detection")
	}
}

func TestAddResultUsageAccumulates(t *testing.T) {
	usage := addResultUsage(nil, mustParse(t, `{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100,"cache_creation_input_tokens":1}`), mustParse(t, `0.25`))
	usage = addResultUsage(usage, mustParse(t, `{"input_tokens":3,"output_tokens":2}`), mustParse(t, `0.5`))
	if usage.InputTokens != 13 || usage.OutputTokens != 7 || usage.CacheReadInputTokens != 100 || usage.CacheCreationInputTokens != 1 || usage.CostUSD == nil || *usage.CostUSD != 0.5 {
		t.Fatalf("%+v", usage)
	}
	if u := addResultUsage(usage, mustParse(t, `{"input_tokens":1}`), mustParse(t, `0`)); *u.CostUSD != 0.5 {
		t.Fatalf("a crashed CLI's 0 replaced the cost: %v", *u.CostUSD)
	}
	if u := addResultUsage(nil, mustParse(t, `{"input_tokens":1}`), mustParse(t, `0`)); u.CostUSD == nil || *u.CostUSD != 0 {
		t.Fatal("a reported cost of 0 is still a reported cost")
	}
	if u := addResultUsage(nil, mustParse(t, `{"input_tokens":1}`), nil); u.CostUSD != nil {
		t.Fatal("cost set without total_cost_usd")
	}
}

func TestRestoresSessionCost(t *testing.T) {
	for version, want := range map[string]bool{
		"2.1.276": false, "2.1.277": true, "2.1.300": true, "2.2.0": true, "3.0.0": true,
		"2.0.999": false, "1.9.999": false, "2.1.277-beta.1": true, "": false, "unknown": false,
	} {
		if got := restoresSessionCost(version); got != want {
			t.Errorf("%q = %t", version, got)
		}
	}
}

func TestCompactMetadataAcceptsSnakeCase(t *testing.T) {
	m, ok := compactMetadataFromSystemMessage(mustParse(t, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":170298}}`))
	if !ok || m.Trigger != "auto" || m.PreTokens != 170298 {
		t.Fatalf("%+v %t", m, ok)
	}
}

func TestStreamEventToolUseAndInputDeltas(t *testing.T) {
	tool, ok := streamEventToolUse(mustParse(t, `{"type":"stream_event","event":{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_question","name":"AskUserQuestion","input":{"questions":"[]"}}}}`))
	if !ok || tool.index != 2 || tool.id != "toolu_question" || tool.name != "AskUserQuestion" || strOr(tool.input, "questions", "") != "[]" {
		t.Fatalf("%+v", tool)
	}
	index, partial, ok := streamEventInputDelta(mustParse(t, `{"type":"stream_event","event":{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"questions\":"}}}`))
	if !ok || index != 2 || partial != `{"questions":` {
		t.Fatal(index, partial)
	}

	empty := map[string]any{}
	// The CLI sends input {} then an empty first delta.
	if _, ok := streamedToolInput(empty, ""); ok {
		t.Fatal("empty input is not finished")
	}
	if _, ok := streamedToolInput(empty, `{"questions": [{`); ok {
		t.Fatal("partial JSON is not finished")
	}
	if v, ok := streamedToolInput(empty, `{"questions": []}`); !ok || compactJSON(v) != `{"questions":[]}` {
		t.Fatal(v)
	}
	full := map[string]any{"plan": "Do it"}
	if v, ok := streamedToolInput(full, ""); !ok || compactJSON(v) != `{"plan":"Do it"}` {
		t.Fatal(v)
	}
}

func TestStructuredOutput(t *testing.T) {
	prefersResult := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"StructuredOutput","input":{"v":1}}]}}
{"type":"result","result":"done","structured_output":{"v":3}}`
	if v, _ := extractStructuredOutput(prefersResult); string(v) != `{"v":3}` {
		t.Fatal(string(v))
	}
	lastTool := `{"type":"assistant","message":{"content":[{"type":"text","text":"hi"},{"type":"tool_use","name":"StructuredOutput","input":{"v":1}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","is_error":true}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","name":"StructuredOutput","input":{"v":2}}]}}
{"type":"result","result":"done","structured_output":null}`
	if v, _ := extractStructuredOutput(lastTool); string(v) != `{"v":2}` {
		t.Fatal(string(v))
	}
	if _, ok := extractStructuredOutput(`{"type":"assistant","message":{"content":[{"type":"text","text":"hi"}]}}
{"type":"result","result":"hi"}`); ok {
		t.Fatal("no schema output")
	}
}

func TestOneShotReplyFallsBackToText(t *testing.T) {
	text := `{"type":"assistant","message":{"content":[{"type":"text","text":"  {\"session_name\":\"x\"}  "}]}}
{"type":"result","result":"ignored"}`
	if got, err := oneShotReply(text, false); err != nil || got != `{"session_name":"x"}` {
		t.Fatal(got, err)
	}
	if got, _ := oneShotReply(`{"type":"result","result":"only result"}`, false); got != "only result" {
		t.Fatal(got)
	}
	if _, err := oneShotReply(`{"type":"result","result":""}`, true); err == nil || err.Error() != "No structured output found in Claude response" {
		t.Fatal(err)
	}
}

func TestFormatCLIFailure(t *testing.T) {
	auth := `{"type":"system","subtype":"hook_response","output":"startup hook"}
{"type":"assistant","message":{"content":[{"type":"text","text":"Failed to authenticate. API Error: 401 Invalid authentication credentials"}]},"error":"authentication_failed"}
{"type":"result","is_error":true,"result":"Failed to authenticate. API Error: 401 Invalid authentication credentials"}`
	if got := formatCLIFailure("", auth); got != "Claude CLI failed: Failed to authenticate. API Error: 401 Invalid authentication credentials" {
		t.Fatal(got)
	}
	maxTurns := `{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the diff: two main features."}]}}
{"type":"result","subtype":"error_max_turns","is_error":true,"result":"Looking at the diff: two main features."}`
	if got := formatCLIFailure("", maxTurns); got != "Claude CLI failed: reached max turns before producing structured output" {
		t.Fatal(got)
	}
	if got := formatCLIFailure(strings.Repeat("é", 700), ""); got != "Claude CLI failed: "+strings.Repeat("é", 600)+"…" {
		t.Fatal(len(got))
	}
	if got := formatCLIFailure("", ""); got != "Claude CLI failed with no output" {
		t.Fatal(got)
	}
}

// Host state.

const (
	initialEcho = `{"type":"user","message":{"role":"user","content":"run tools"},"session_id":"s","parent_tool_use_id":null,"isReplay":true}`
	steerEcho   = `{"type":"user","message":{"role":"user","content":"also echo"},"session_id":"s","parent_tool_use_id":null,"isReplay":true}`
	toolResult  = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"A"}]},"session_id":"s"}`
	resultLine  = `{"type":"result","subtype":"success","usage":{"input_tokens":1}}`
)

func TestHostClosesStdinOnResultWithoutSteer(t *testing.T) {
	var s hostState
	if !s.onStdoutLine(initialEcho).drop {
		t.Fatal("initial echo kept")
	}
	d := s.onStdoutLine(resultLine)
	if !d.closeStdin || d.write != resultLine {
		t.Fatalf("%+v", d)
	}
}

func TestHostConsumedSteerEchoIsDroppedThenCloses(t *testing.T) {
	var s hostState
	s.onStdoutLine(initialEcho)
	line, err := s.acceptSteer("also echo")
	if err != nil || line != `{"message":{"content":"also echo","role":"user"},"type":"user"}` {
		t.Fatal(line, err)
	}
	if s.onStdoutLine(toolResult).closeStdin {
		t.Fatal("tool result closed stdin")
	}
	if !s.onStdoutLine(steerEcho).drop {
		t.Fatal("steer echo kept")
	}
	if !s.onStdoutLine(resultLine).closeStdin {
		t.Fatal("result after consumed steer must close")
	}
}

func TestHostPendingSteerKeepsStdinOpenUntilNextResult(t *testing.T) {
	var s hostState
	s.onStdoutLine(initialEcho)
	s.acceptSteer("also echo")
	if s.onStdoutLine(resultLine).closeStdin {
		t.Fatal("closed with a pending steer")
	}
	s.onStdoutLine(`{"type":"system","subtype":"init"}`)
	s.onStdoutLine(steerEcho)
	if !s.onStdoutLine(resultLine).closeStdin {
		t.Fatal("second result must close")
	}
}

func TestHostSteerAfterStdinClosedIsRejected(t *testing.T) {
	var s hostState
	s.onStdoutLine(initialEcho)
	s.onStdoutLine(resultLine)
	if _, err := s.acceptSteer("late"); err == nil {
		t.Fatal("late steer accepted")
	}
}

func TestHostToolResultsAndTextBlocksAreNotEchoes(t *testing.T) {
	var s hostState
	if d := s.onStdoutLine(toolResult); d.drop || d.write != toolResult {
		t.Fatalf("%+v", d)
	}
	if !s.onStdoutLine(`{"type":"user","isReplay":true,"message":{"content":[{"type":"text","text":"hi"}]}}`).drop {
		t.Fatal("block echo kept")
	}
	nonReplay := `{"type":"user","message":{"content":[{"type":"text","text":"monitor"}]}}`
	if d := s.onStdoutLine(nonReplay); d.drop {
		t.Fatal("non-replay dropped")
	}
	if d := s.onStdoutLine("not json"); d.drop || d.write != "not json" {
		t.Fatal("plain line dropped")
	}
}

func TestHostForceCloseAfterGrace(t *testing.T) {
	var s hostState
	s.onStdoutLine(initialEcho)
	s.acceptSteer("lost")
	s.onStdoutLine(resultLine)
	if s.shouldForceClose(time.Now()) {
		t.Fatal("closed before grace")
	}
	if !s.shouldForceClose(time.Now().Add(idleGrace)) {
		t.Fatal("not closed after grace")
	}
	if _, err := s.acceptSteer("late"); err == nil {
		t.Fatal("steer after force close")
	}
}

func TestHostKeepsStdinOpenWhileMonitorRuns(t *testing.T) {
	const (
		monitorUse = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"m1","name":"Monitor","input":{}}]}}`
		started    = `{"type":"system","subtype":"task_started","task_id":"k1","tool_use_id":"m1"}`
		ended      = `{"type":"system","subtype":"task_notification","task_id":"k1","tool_use_id":"m1","status":"completed"}`
	)
	var s hostState
	for _, line := range []string{initialEcho, monitorUse, started} {
		s.onStdoutLine(line)
	}
	if s.onStdoutLine(resultLine).closeStdin || s.shouldForceClose(time.Now().Add(time.Hour)) {
		t.Fatal("closed while the monitor runs")
	}
	s.onStdoutLine(ended)
	// No wake-up turn: the safety net must still end the run.
	s.onStdoutLine(`{"type":"keep_alive"}`)
	if s.shouldForceClose(time.Now()) || !s.shouldForceClose(time.Now().Add(idleGrace)) {
		t.Fatal("idle CLI must close after the grace only")
	}

	// A background shell is no Monitor and does not hold the run.
	var shell hostState
	shell.onStdoutLine(initialEcho)
	shell.onStdoutLine(started)
	if !shell.onStdoutLine(resultLine).closeStdin {
		t.Fatal("background shell held stdin open")
	}
}

func TestHostRejectedWriteRemovesPendingSteer(t *testing.T) {
	var s hostState
	s.onStdoutLine(initialEcho)
	s.acceptSteer("x")
	s.rejectLastSteer()
	if !s.onStdoutLine(resultLine).closeStdin {
		t.Fatal("rejected steer kept stdin open")
	}
}

func TestSteeredLineMatchesHistoryParsers(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal([]byte(steeredUserMessageLine("hi")), &v); err != nil || !reflect.DeepEqual(v, map[string]any{"type": "steered_user_message", "text": "hi"}) {
		t.Fatal(v, err)
	}
}

func TestAnnouncedSteerIsTakenOncePerSend(t *testing.T) {
	markSteerAnnounced("s-announce", "hi")
	markSteerAnnounced("s-announce", "hi")
	if takeAnnouncedSteer("s-announce", "other") || takeAnnouncedSteer("s-other", "hi") {
		t.Fatal("wrong steer taken")
	}
	if !takeAnnouncedSteer("s-announce", "hi") || !takeAnnouncedSteer("s-announce", "hi") || takeAnnouncedSteer("s-announce", "hi") {
		t.Fatal("each announce is taken once")
	}
}

func TestRespondDeliversAnswerOnceToOwningSession(t *testing.T) {
	answer := make(chan bool, 1)
	id := nextRPCID.Add(1)
	permMu.Lock()
	pending[id] = pendingPermission{sessionID: "session-a", answer: answer}
	permMu.Unlock()
	if respondPermission("session-b", id, true, false) == nil {
		t.Fatal("other session answered")
	}
	if err := respondPermission("session-a", id, true, false); err != nil {
		t.Fatal(err)
	}
	if !<-answer {
		t.Fatal("answer lost")
	}
	if respondPermission("session-a", id, true, false) == nil {
		t.Fatal("answered twice")
	}
}

func TestDeniedLiveIsTakenOnce(t *testing.T) {
	permMu.Lock()
	deniedLive["toolu_test"] = true
	permMu.Unlock()
	if !takeDeniedLive("toolu_test") || takeDeniedLive("toolu_test") {
		t.Fatal("taken once")
	}
}

func TestIsCLIAuthError(t *testing.T) {
	for _, e := range []string{"Not logged in · Please run /login", "Claude is not authenticated.", "/login isn't available in this environment"} {
		if !isCLIAuthError(e) {
			t.Errorf("%q", e)
		}
	}
	for _, e := range []string{"Claude AI usage limit reached", "API Error: 529 overloaded"} {
		if isCLIAuthError(e) {
			t.Errorf("%q", e)
		}
	}
}
