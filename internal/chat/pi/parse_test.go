package pi

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
)

func blocksOf(t *testing.T, r *response) []string {
	t.Helper()
	out := make([]string, len(r.contentBlocks))
	for i, b := range r.contentBlocks {
		data, err := model.MarshalCompact(b)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = string(data)
	}
	return out
}

func wantBlocks(t *testing.T, r *response, want ...string) {
	t.Helper()
	if got := blocksOf(t, r); !reflect.DeepEqual(got, want) {
		t.Fatalf("content blocks\n got %q\nwant %q", got, want)
	}
}

func wantUsage(t *testing.T, r *response, input, output, cacheRead, cacheWrite uint64) {
	t.Helper()
	u := r.usage
	if u == nil {
		t.Fatal("no usage")
	}
	if u.InputTokens != input || u.OutputTokens != output || u.CacheReadInputTokens != cacheRead || u.CacheCreationInputTokens != cacheWrite {
		t.Fatalf("usage = %+v", *u)
	}
}

func TestParsesJSONModeMessageUpdateDeltas(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","version":3,"id":"pi-json-mode-session","timestamp":"2026-06-08T08:43:06.173Z","cwd":"/tmp/project"}
{"type":"message_start","message":{"role":"assistant","content":[],"usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0}}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Hello","partial":{"role":"assistant","content":[{"type":"text","text":"Hello"}]}}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"!","partial":{"role":"assistant","content":[{"type":"text","text":"Hello!"}]}}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Hello!"}],"usage":{"input":2531,"output":11,"cacheRead":1,"cacheWrite":2}}}
{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"Hello!"}],"usage":{"input":2531,"output":11,"cacheRead":1,"cacheWrite":2}},"toolResults":[]}
`)
	if r.sessionID != "pi-json-mode-session" || r.content != "Hello!" {
		t.Fatalf("session %q content %q", r.sessionID, r.content)
	}
	wantBlocks(t, r, `{"type":"text","text":"Hello!"}`)
	wantUsage(t, r, 2531, 11, 1, 2)
}

func TestDoesNotDuplicateFinalAssistantSnapshotAfterDeltas(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","version":3,"id":"pi-final-snapshot-session","timestamp":"2026-06-08T08:43:06.173Z","cwd":"/tmp/project"}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Hey! "}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"What can I help with?"}}
{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"Hey! What can I help with?"}],"usage":{"input":10,"output":6,"cacheRead":0,"cacheWrite":0}}}
`)
	if r.content != "Hey! What can I help with?" {
		t.Fatalf("content %q", r.content)
	}
	wantBlocks(t, r, `{"type":"text","text":"Hey! What can I help with?"}`)
}

func TestDoesNotDuplicateSyntheticWholeTurnSnapshotAfterTool(t *testing.T) {
	r := parseJSONStream(`
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Investigating."}}
{"type":"tool_execution_start","toolCallId":"call_1","toolName":"bash","args":{"command":"ls"}}
{"type":"tool_execution_end","toolCallId":"call_1","result":{"stdout":"ok"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Done."}}
{"type":"result"}
{"type":"assistant","message":{"content":[{"type":"text","text":"Investigating."},{"type":"tool_use","id":"call_1","name":"Bash","input":{"command":"ls"}},{"type":"text","text":"Done."}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call_1","content":"ok"}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Investigating.Done."}]}}
`)
	if r.content != "Investigating.Done." || len(r.toolCalls) != 1 {
		t.Fatalf("content %q tools %d", r.content, len(r.toolCalls))
	}
	wantBlocks(t, r, `{"type":"text","text":"Investigating."}`, `{"type":"tool_use","tool_call_id":"call_1"}`, `{"type":"text","text":"Done."}`)
}

func TestParsesNativeMessageJSONL(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","version":3,"id":"019ea639-cda3-7de3-9a29-2b8ff0e154db","timestamp":"2026-06-08T07:54:26.595Z","cwd":"/tmp/project"}
{"type":"message","id":"user-1","message":{"role":"user","content":[{"type":"text","text":"hello"}],"timestamp":1780905266609}}
{"type":"message","id":"assistant-1","message":{"role":"assistant","content":[{"type":"text","text":"Hello! How can I help with the project?","textSignature":"sig"}],"usage":{"input":4135,"output":17,"cacheRead":3,"cacheWrite":5}}}
`)
	if r.sessionID != "019ea639-cda3-7de3-9a29-2b8ff0e154db" || r.content != "Hello! How can I help with the project?" {
		t.Fatalf("session %q content %q", r.sessionID, r.content)
	}
	wantBlocks(t, r, `{"type":"text","text":"Hello! How can I help with the project?"}`)
	wantUsage(t, r, 4135, 17, 3, 5)
}

func TestParsesTopLevelAssistantMessageContent(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","version":3,"id":"pi-top-level-assistant","timestamp":"2026-06-11T16:42:26.954Z","cwd":"/tmp/project"}
{"type":"assistant","message":{"content":[{"type":"text","text":"1"}],"usage":{"input":3446,"output":5,"cacheRead":0,"cacheWrite":0}}}
`)
	if r.sessionID != "pi-top-level-assistant" || r.content != "1" {
		t.Fatalf("session %q content %q", r.sessionID, r.content)
	}
	wantBlocks(t, r, `{"type":"text","text":"1"}`)
	wantUsage(t, r, 3446, 5, 0, 0)
}

func TestParsesNativeToolCallsThinkingAndResults(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","version":3,"id":"pi-session-tools","timestamp":"2026-06-08T07:54:26.595Z","cwd":"/tmp/project"}
{"type":"message","id":"assistant-1","parentId":null,"message":{"role":"assistant","content":[{"type":"thinking","thinking":"Need inspect file."},{"type":"toolCall","id":"call_123","name":"read","arguments":{"path":"README.md"}}],"usage":{"input":10,"output":2,"cacheRead":0,"cacheWrite":0}}}
{"type":"message","id":"tool-1","parentId":"assistant-1","message":{"role":"toolResult","toolCallId":"call_123","toolName":"read","content":[{"type":"text","text":"file contents"}],"isError":false}}
{"type":"message","id":"assistant-2","parentId":"tool-1","message":{"role":"assistant","content":[{"type":"text","text":"Done."}],"usage":{"input":11,"output":3,"cacheRead":1,"cacheWrite":2}}}
`)
	if r.content != "Done." || len(r.toolCalls) != 1 {
		t.Fatalf("content %q tools %d", r.content, len(r.toolCalls))
	}
	tool := r.toolCalls[0]
	if tool.ID != "call_123" || tool.Name != "Read" || string(tool.Input) != `{"path":"README.md"}` || tool.Output == nil || *tool.Output != "file contents" {
		t.Fatalf("tool = %+v", tool)
	}
	wantBlocks(t, r, `{"type":"thinking","thinking":"Need inspect file."}`, `{"type":"tool_use","tool_call_id":"call_123"}`, `{"type":"text","text":"Done."}`)
	wantUsage(t, r, 11, 3, 1, 2)
}

func TestParsesTextToolAndUsageEvents(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","session_id":"pi-session-1"}
{"type":"message_update","role":"assistant","delta":{"type":"text_delta","text":"hello "}}
{"type":"tool_execution_start","id":"tool-1","name":"read","input":{"path":"README.md"}}
{"type":"tool_execution_end","id":"tool-1","output":"ok"}
{"type":"message_update","role":"assistant","delta":{"type":"text_delta","text":"world"}}
{"type":"agent_end","usage":{"input_tokens":10,"output_tokens":20}}
`)
	if r.sessionID != "pi-session-1" || r.content != "hello world" || len(r.toolCalls) != 1 {
		t.Fatalf("session %q content %q tools %d", r.sessionID, r.content, len(r.toolCalls))
	}
	if tool := r.toolCalls[0]; tool.ID != "tool-1" || tool.Name != "Read" || *tool.Output != "ok" {
		t.Fatalf("tool = %+v", tool)
	}
	wantBlocks(t, r, `{"type":"text","text":"hello "}`, `{"type":"tool_use","tool_call_id":"tool-1"}`, `{"type":"text","text":"world"}`)
	wantUsage(t, r, 10, 20, 0, 0)
}

func TestCoalescesTextDeltasAroundInlineCode(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","session_id":"pi-session-inline-code"}
{"type":"tool_execution_start","toolCallId":"write-1","toolName":"write","args":{"file_path":"tmp/test.txt"}}
{"type":"tool_execution_end","toolCallId":"write-1","toolName":"write","result":{"content":[{"type":"text","text":"ok"}]}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Created ` + "`" + `"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"tmp/test.txt"}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"` + "`" + `."}}
`)
	if r.content != "Created `tmp/test.txt`." {
		t.Fatalf("content %q", r.content)
	}
	wantBlocks(t, r, `{"type":"tool_use","tool_call_id":"write-1"}`, "{\"type\":\"text\",\"text\":\"Created `tmp/test.txt`.\"}")
}

func TestParsesDocumentedToolExecutionEvents(t *testing.T) {
	r := parseJSONStream(`
{"type":"session","session_id":"pi-session-docs"}
{"type":"tool_execution_start","toolCallId":"call_abc123","toolName":"bash","args":{"command":"ls"}}
{"type":"tool_execution_end","toolCallId":"call_abc123","toolName":"bash","result":{"stdout":"README.md\n","stderr":"","exitCode":0},"isError":false}
`)
	if len(r.toolCalls) != 1 {
		t.Fatalf("tools %d", len(r.toolCalls))
	}
	tool := r.toolCalls[0]
	// Compact JSON with sorted keys.
	if tool.ID != "call_abc123" || tool.Name != "Bash" || string(tool.Input) != `{"command":"ls"}` ||
		*tool.Output != `{"exitCode":0,"stderr":"","stdout":"README.md\n"}` {
		t.Fatalf("tool = %+v output %q", tool, *tool.Output)
	}
	wantBlocks(t, r, `{"type":"tool_use","tool_call_id":"call_abc123"}`)
}

func TestParsesToolResultContentBlocksAsPlainOutput(t *testing.T) {
	r := parseJSONStream(`
{"type":"tool_execution_start","toolCallId":"call_write","toolName":"write","args":{"path":"tmp/a.txt","content":"hi"}}
{"type":"tool_execution_end","toolCallId":"call_write","toolName":"write","result":{"content":[{"type":"text","text":"Successfully wrote 2 bytes to tmp/a.txt"}]},"isError":false}
`)
	if tool := r.toolCalls[0]; tool.Name != "Write" || *tool.Output != "Successfully wrote 2 bytes to tmp/a.txt" {
		t.Fatalf("tool = %+v", tool)
	}
}

func TestToolOutputFallbacks(t *testing.T) {
	cases := map[string]string{
		`{"type":"tool_result","id":"t","result":null}`:                       "null",
		`{"type":"tool_result","id":"t","result":{"text":"plain"}}`:           "plain",
		`{"type":"tool_result","id":"t","result":{"content":[]}}`:             `{"content":[]}`,
		`{"type":"tool_result","id":"t","partialResult":"partial"}`:           "partial",
		`{"type":"tool_result","id":"t","content":"c","output":"o"}`:          "o",
		`{"type":"tool_result","id":"t"}`:                                     "",
		`{"type":"tool_result","id":"t","result":{"b":1.5,"a":"<x>","c":10}}`: `{"a":"<x>","b":1.5,"c":10}`,
	}
	for line, want := range cases {
		r := parseJSONStream(`{"type":"tool_call","id":"t","name":"x"}` + "\n" + line)
		if got := *r.toolCalls[0].Output; got != want {
			t.Errorf("%s: output %q, want %q", line, got, want)
		}
	}
}

func TestUsageFromNullUsageIsZero(t *testing.T) {
	r := parseJSONStream(`{"type":"agent_end","usage":{"input_tokens":3}}` + "\n" + `{"type":"result","usage":null}`)
	wantUsage(t, r, 0, 0, 0, 0)
}

func TestParsesRunLogToChatMessageWithToolCalls(t *testing.T) {
	m, id := "pi/sonnet", "assistant-pi"
	ended := uint64(2)
	run := &model.RunEntry{RunID: "run-pi", StartedAt: 1, EndedAt: &ended, AssistantMessageID: &id, Model: &m}
	msg, err := parseRunToMessage([]string{
		`{"type":"session","session_id":"pi-session-docs"}`,
		`{"type":"tool_execution_start","toolCallId":"call_abc123","toolName":"bash","args":{"command":"ls"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Done"}}`,
		`{"type":"tool_execution_end","toolCallId":"call_abc123","toolName":"bash","result":"README.md\n","isError":false}`,
	}, run)
	if err != nil {
		t.Fatal(err)
	}
	if msg.ID != "assistant-pi" || msg.Content != "Done" || msg.Timestamp != 2 || msg.Role != model.RoleAssistant ||
		len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "Bash" || *msg.Model != "pi/sonnet" {
		t.Fatalf("message = %+v", msg)
	}
	wantBlocks(t, &response{contentBlocks: msg.ContentBlocks}, `{"type":"tool_use","tool_call_id":"call_abc123"}`, `{"type":"text","text":"Done"}`)

	empty, _ := parseRunToMessage(nil, &model.RunEntry{RunID: "r2", StartedAt: 5})
	if empty.ID != "assistant-r2" || empty.Timestamp != 5 || empty.ToolCalls == nil {
		t.Fatalf("empty message = %+v", empty)
	}
}

func TestParsesSessionIDFromRPCGetStateResponse(t *testing.T) {
	r := parseJSONStream(`
{"id":"jean-get-state","type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-rpc-session-123","messageCount":0}}
{"type":"message_update","role":"assistant","delta":{"type":"text_delta","text":"remembered"}}
{"type":"agent_end","messages":[]}
`)
	if r.sessionID != "pi-rpc-session-123" || r.content != "remembered" {
		t.Fatalf("session %q content %q", r.sessionID, r.content)
	}
	if id, ok := lineSessionID([]byte(`{"type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-rpc-session-456"}}`)); !ok || id != "pi-rpc-session-456" {
		t.Fatalf("lineSessionID = %q %v", id, ok)
	}
	// A null session_id hides the later keys.
	if _, ok := lineSessionID([]byte(`{"type":"result","session_id":null,"sessionId":"x"}`)); ok {
		t.Fatal("null session_id must not fall through")
	}
}

func TestRunEndsAtAgentSettledNotAgentEnd(t *testing.T) {
	// Issue #966: PI 1.6 sequence for a retried 503.
	for _, line := range []string{
		`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"503 upstream connect error"}}`,
		`{"type":"agent_end","messages":[],"willRetry":true}`,
		`{"type":"agent_end","messages":[],"willRetry":false}`,
	} {
		if lineEndsRun([]byte(line), true) {
			t.Errorf("%s ended the run", line)
		}
	}
	if !lineEndsRun([]byte(`{"type":"agent_settled","aborted":false}`), true) {
		t.Error("agent_settled did not end the run")
	}
}

func TestRunEndsAtAgentEndForPIWithoutAgentSettled(t *testing.T) {
	if !lineEndsRun([]byte(`{"type":"agent_end","messages":[]}`), false) ||
		!lineEndsRun([]byte(`{"type":"agent_end","messages":[],"willRetry":false}`), false) {
		t.Error("agent_end did not end the run")
	}
	if lineEndsRun([]byte(`{"type":"agent_end","messages":[],"willRetry":true}`), false) {
		t.Error("retrying agent_end ended the run")
	}
}

func TestTailerStopsOnlyAtHostResultMarker(t *testing.T) {
	if !lineIsHostResult(`{"type":"result","session_id":"s"}`) {
		t.Error("result marker not detected")
	}
	if lineIsHostResult(`{"type":"agent_end","messages":[]}`) || lineIsHostResult(`{"type":"agent_settled","aborted":false}`) {
		t.Error("PI event taken for the result marker")
	}
}

func TestSerializesRPCCommandAsLFJSONL(t *testing.T) {
	msg := "Stop and inspect tests\n<now>"
	if got := rpcCommand("steer", &msg, "req-1"); got != `{"id":"req-1","message":"Stop and inspect tests\n<now>","type":"steer"}`+"\n" {
		t.Fatalf("steer line %q", got)
	}
	if got := rpcCommand("get_state", nil, "jean-get-state"); got != `{"id":"jean-get-state","type":"get_state"}`+"\n" {
		t.Fatalf("get_state line %q", got)
	}
	if got := rpcCommand("abort", nil, "abort-r1"); got != `{"id":"abort-r1","type":"abort"}`+"\n" {
		t.Fatalf("abort line %q", got)
	}
}

func TestAutoCompactionLineOnlyWhenSet(t *testing.T) {
	if autoCompactionLine(nil) != "" {
		t.Fatal("line without a preference")
	}
	off := false
	if got := autoCompactionLine(&off); got != `{"enabled":false,"type":"set_auto_compaction"}`+"\n" {
		t.Fatalf("line %q", got)
	}
}

func effort(e model.EffortLevel) *model.EffortLevel { return &e }

func hasPair(args []string, a, b string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == a && args[i+1] == b {
			return true
		}
	}
	return false
}

func TestRPCArgsAppendUserFlagsButKeepJeanModeAndModel(t *testing.T) {
	args := rpcArgs(&backend.TurnRequest{SessionID: "jean-session-123", Model: "pi/openai-codex/gpt-5.4", ExecutionMode: "build"}, false)
	jeanLen := len(args)
	extra, err := proc.BuildExtraArgs("--no-extensions --mode json --model other --skill ./my-skill", args, model.BackendPi)
	if err != nil {
		t.Fatal(err)
	}
	args = append(args, extra...)
	if got := args[jeanLen:]; !reflect.DeepEqual(got, []string{"--no-extensions", "--skill", "./my-skill"}) {
		t.Fatalf("user args %q", got)
	}
	if !hasPair(args, "--mode", "rpc") || strings.Count(strings.Join(args, " "), "--model") != 1 {
		t.Fatalf("args %q", args)
	}
}

func TestBuildsRPCArgsWithoutPromptArgv(t *testing.T) {
	args := rpcArgs(&backend.TurnRequest{
		SessionID: "jean-session-123", ResumeID: "pi-session-123", Model: "pi/openai-codex/gpt-5.4",
		ExecutionMode: "build", Effort: effort(model.EffortHigh), SystemPrompt: "System instructions", Message: "the prompt",
	}, false)
	want := []string{
		"--mode", "rpc", "--session", "pi-session-123", "--model", "openai-codex/gpt-5.4", "--thinking", "high",
		"--tools", "read,grep,find,ls,bash,edit,write", "--append-system-prompt", "System instructions",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args\n got %q\nwant %q", args, want)
	}
}

func TestPIOwnedPolicyKeepsNativeToolsExtensionsAndInstructions(t *testing.T) {
	args := rpcArgs(&backend.TurnRequest{SessionID: "s", Model: "pi/openai-codex/gpt-5.4", ExecutionMode: "plan", SystemPrompt: "Jean system instructions"}, true)
	if slices.Contains(args, "--tools") || slices.Contains(args, "--append-system-prompt") || !hasPair(args, "--model", "openai-codex/gpt-5.4") {
		t.Fatalf("args %q", args)
	}
}

func TestToolsForModesMatchPIBuiltinToolNames(t *testing.T) {
	if toolsForMode("plan") != "read,grep,find,ls" || toolsForMode("build") != "read,grep,find,ls,bash,edit,write" ||
		toolsForMode("yolo") != "read,grep,find,ls,bash,edit,write" {
		t.Fatal("tool allowlists changed")
	}
	// No mode is build; a blank system prompt adds no flag.
	if args := appendPolicyArgs(nil, "", "  ", false); !reflect.DeepEqual(args, []string{"--tools", "read,grep,find,ls,bash,edit,write"}) {
		t.Fatalf("args %q", args)
	}
}

func TestRPCArgsDoNotResumeWithJeanSessionID(t *testing.T) {
	id := "a8200218-d1ae-47c2-b69e-9943c5b6baa6"
	if args := rpcArgs(&backend.TurnRequest{SessionID: id, ResumeID: id, ExecutionMode: "plan"}, false); slices.Contains(args, "--session") {
		t.Fatalf("args %q", args)
	}
	if args := rpcArgs(&backend.TurnRequest{SessionID: "s", ResumeID: "   "}, false); slices.Contains(args, "--session") {
		t.Fatalf("blank resume id: args %q", args)
	}
}

func TestSocketPathLivesUnderAppDataWithShortName(t *testing.T) {
	appData := "/Users/heyandras/Library/Application Support/com.jean.desktop"
	path := socketPath(appData, "b1c8040f-8e62-48b7-b915-36c2bac0e1de", "1489571e-fdd5-45ed-a1b9-bf0ba4943924")
	if path != filepath.Join(appData, "r", "pb1c8040f1489571e.sock") || len(path) >= 104 {
		t.Fatalf("socket path %q", path)
	}
}

func TestMapsEffortLevelsToPIThinkingLevels(t *testing.T) {
	cases := map[model.EffortLevel]string{
		model.EffortOff: "off", model.EffortMinimal: "minimal", model.EffortLow: "low", model.EffortMedium: "medium",
		model.EffortHigh: "high", model.EffortXhigh: "xhigh", model.EffortMax: "xhigh", model.EffortUltracode: "xhigh",
		"custom": "custom",
	}
	for e, want := range cases {
		if got, ok := thinkingLevel(effort(e)); !ok || got != want {
			t.Errorf("%s -> %q %v, want %q", e, got, ok, want)
		}
	}
	if _, ok := thinkingLevel(effort(model.EffortAdaptive)); ok {
		t.Error("adaptive sets --thinking")
	}
	if _, ok := thinkingLevel(nil); ok {
		t.Error("no effort sets --thinking")
	}
}

func TestHistoryKeepsSteeredUserMessagesInOrder(t *testing.T) {
	r := parseJSONStream(strings.Join([]string{
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Working"}}`,
		`{"type":"steered_user_message","text":"also run tests"}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Done"}}`,
	}, "\n"))
	wantBlocks(t, r, `{"type":"text","text":"Working"}`, `{"type":"user_input","text":"also run tests"}`, `{"type":"text","text":"Done"}`)
}

// The live stream merges each line once: a long session costs O(n).
func TestStreamMergesEachLineOnce(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 20000; i++ {
		b.WriteString(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"x"}}` + "\n")
	}
	r, err := parseStream(nil, strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.content) != 20000 || len(r.contentBlocks) != 1 {
		t.Fatalf("content %d blocks %d", len(r.content), len(r.contentBlocks))
	}
}

func TestParseStreamRejectsInvalidUTF8(t *testing.T) {
	_, err := parseStream(nil, strings.NewReader("{\"type\":\"x\"}\n\"ab\xff\"\n"))
	if err == nil || err.Error() != "Failed to read PI output: invalid utf-8 sequence of 1 bytes from index 3" {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamReportsCompaction(t *testing.T) {
	rt, rec := newRuntime(t)
	_, err := parseStream(newStreamer(backend.NewEvents(rt, "s1", "w1"), "r1"), strings.NewReader(
		`{"type":"compaction_start","reason":"threshold"}`+"\n"+
			`{"type":"compaction_end","reason":"threshold","aborted":false,"willRetry":false}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := rec.payloads(backend.EventCompacting)
	if len(got) != 2 || !strings.Contains(got[0], `"active":true`) || !strings.Contains(got[1], `"active":false`) {
		t.Fatalf("%q", got)
	}
}
