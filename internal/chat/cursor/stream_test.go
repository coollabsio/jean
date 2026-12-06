package cursor

import (
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// Ported from the test module of jean-core/src/chat/cursor.rs.

type parsed struct {
	resp    *response
	chunks  []string
	tools   [][2]string
	results [][2]string
}

func parse(t *testing.T, stream string) parsed {
	t.Helper()
	var out parsed
	resp, err := parseStream(strings.NewReader(stream), "", streamCallbacks{
		onChunk:      func(c string) { out.chunks = append(out.chunks, c) },
		onToolUse:    func(tool parsedToolCall) { out.tools = append(out.tools, [2]string{tool.id, tool.name}) },
		onToolResult: func(id, output string) { out.results = append(out.results, [2]string{id, output}) },
	})
	if err != nil {
		t.Fatalf("stream should parse: %v", err)
	}
	out.resp = resp
	return out
}

func mustLine(t *testing.T, line string) any {
	t.Helper()
	v, ok := parseJSONLine(line)
	if !ok {
		t.Fatalf("bad JSON %s", line)
	}
	return v
}

func hasTool(resp *response, name string) bool {
	for _, tool := range resp.toolCalls {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func planOf(tool model.ToolCall) string {
	plan, _ := stringAt(tool.Input.Any(), "plan")
	return plan
}

func TestExtractsChatIDFromMultipleShapes(t *testing.T) {
	if id, _ := extractChatID(mustLine(t, `{"chat_id":"chat-1"}`)); id != "chat-1" {
		t.Fatalf("got %q", id)
	}
	if id, _ := extractChatID(mustLine(t, `{"result":{"sessionId":"chat-2"}}`)); id != "chat-2" {
		t.Fatalf("got %q", id)
	}
}

func TestParseHandlesPartialTextAndToolEvents(t *testing.T) {
	out := parse(t, `
{"type":"assistant","text":"hello "}
{"type":"tool_call","id":"tool-1","name":"Read","input":{"file_path":"README.md"}}
{"type":"result","tool_use_id":"tool-1","output":"ok"}
{"type":"assistant","text":"world"}
{"type":"result","chat_id":"chat-123","usage":{"input_tokens":10,"output_tokens":20}}
`)
	r := out.resp
	if r.content != "hello world" || r.chatID != "chat-123" {
		t.Fatalf("content %q chat %q", r.content, r.chatID)
	}
	if len(r.toolCalls) != 1 || r.toolCalls[0].Name != "Read" || r.toolCalls[0].Output == nil || *r.toolCalls[0].Output != "ok" {
		t.Fatalf("tool calls %+v", r.toolCalls)
	}
	first := r.contentBlocks[0]
	if !(first.Type == model.BlockToolUse && first.ToolCallID == "tool-1") && !(first.Type == model.BlockText && first.Text == "hello world") {
		t.Fatalf("first block %+v", first)
	}
	if r.usage == nil || r.usage.OutputTokens != 20 {
		t.Fatalf("usage %+v", r.usage)
	}
}

func TestBuildModeStaysSandboxed(t *testing.T) {
	for in, want := range map[string]string{"build": "build", "": "build", "yolo": "yolo", "plan": "plan", "supervised": "plan"} {
		if got := effectiveExecutionMode(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestModeArgsMatchExecutionMode(t *testing.T) {
	cases := []struct {
		mode, sandbox string
		want          []string
	}{
		{"plan", "enabled", []string{"--mode", "plan", "--sandbox", "enabled"}},
		{"plan", "disabled", []string{"--mode", "plan", "--sandbox", "disabled"}},
		{"build", "enabled", []string{"--sandbox", "enabled"}},
		{"yolo", "enabled", []string{"--yolo", "--sandbox", "disabled", "--force"}},
	}
	for _, c := range cases {
		got, err := modeArgs(c.mode, c.sandbox)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s/%s: got %v %v", c.mode, c.sandbox, got, err)
		}
	}
}

func TestBuildFailsWithoutSandbox(t *testing.T) {
	_, err := modeArgs("build", "disabled")
	if err == nil || err.Error() != "Cursor Build needs the Cursor sandbox, which is not available on native Windows. Enable WSL or select Full access." {
		t.Fatalf("got %v", err)
	}
}

func TestCumulativePartialsAreDeduplicated(t *testing.T) {
	r := parse(t, `
{"type":"assistant","text":"Hi"}
{"type":"assistant","text":"Hi there"}
{"type":"assistant","message":{"content":[{"type":"text","text":"Hi there"}]}}
`).resp
	if r.content != "Hi there" || len(r.contentBlocks) != 1 {
		t.Fatalf("content %q blocks %d", r.content, len(r.contentBlocks))
	}
}

func TestNearDuplicateSnapshotsReplaceInsteadOfAppend(t *testing.T) {
	r := parse(t, `
{"type":"assistant","text":"Hello! What would you like me to help plan or implement?"}
{"type":"assistant","text":"Hello! What would you like me to help you plan or implement?"}
`).resp
	if r.content != "Hello! What would you like me to help you plan or implement?" || len(r.contentBlocks) != 1 {
		t.Fatalf("content %q blocks %d", r.content, len(r.contentBlocks))
	}
}

func TestContainedCleanSnapshotReplacesGarbledPrefix(t *testing.T) {
	existing := "I’m running as **Codex5.3 in this Cursor sessionI’m running as **Codex 5.3** in this Cursor session."
	suffix, ok := mergeStreamText(&existing, "I’m running as **Codex 5.3** in this Cursor session.")
	if existing != "I’m running as **Codex 5.3** in this Cursor session." || ok || suffix != "" {
		t.Fatalf("existing %q suffix %q %v", existing, suffix, ok)
	}
}

func TestParsePrefersCleanMessageSnapshotOverGarbledPartials(t *testing.T) {
	r := parse(t, `
{"type":"assistant","text":"I’m running as **Codex"}
{"type":"assistant","text":"5.3 in this Cursor sessionI’m running as **Codex 5.3** in this Cursor session."}
{"type":"assistant","message":{"content":[{"type":"text","text":"I’m running as **Codex 5.3** in this Cursor session."}]}}
`).resp
	if r.content != "I’m running as **Codex 5.3** in this Cursor session." || len(r.contentBlocks) != 1 {
		t.Fatalf("content %q blocks %d", r.content, len(r.contentBlocks))
	}
}

func TestPlanTextDoesNotSynthesizeExitPlanTool(t *testing.T) {
	r := parse(t, `
{"type":"assistant","message":{"content":[{"type":"text","text":"Plan:\n- Inspect code\n- Patch parser"}]}}
`).resp
	if hasTool(r, syntheticPlanToolName) || hasTool(r, "EnterPlanMode") {
		t.Fatalf("tool calls %+v", r.toolCalls)
	}
}

func TestMergeStreamTextHandlesMultibyteDelta(t *testing.T) {
	existing := "I"
	suffix, ok := mergeStreamText(&existing, "’ll")
	if existing != "I’ll" || !ok || suffix != "’ll" {
		t.Fatalf("existing %q suffix %q", existing, suffix)
	}
}

func TestOverlapHelpersReturnRuneBoundaryOffsets(t *testing.T) {
	if got := longestSuffixPrefixOverlap("Hello 🙂", "🙂 world"); got != len("🙂") {
		t.Errorf("overlap %d", got)
	}
	if got := commonPrefixLen("I’ll help", "I’ll plan"); got != len("I’ll ") {
		t.Errorf("prefix %d", got)
	}
	if got := commonSuffixLen("abc🙂xyz", "def🙂xyz", 0); got != len("🙂xyz") {
		t.Errorf("suffix %d", got)
	}
}

func TestParseHandlesMultibytePartialChunks(t *testing.T) {
	r := parse(t, `
{"type":"assistant","text":"I"}
{"type":"assistant","text":"’ll"}
{"type":"assistant","text":" help"}
`).resp
	if r.content != "I’ll help" || len(r.contentBlocks) != 1 {
		t.Fatalf("content %q blocks %d", r.content, len(r.contentBlocks))
	}
}

func TestParseEmitsLiveChunksForSnapshotOnlyAssistantMessages(t *testing.T) {
	out := parse(t, `
{"type":"assistant","message":{"content":[{"type":"text","text":"I’ll help plan the bird post."}]}}
`)
	if !reflect.DeepEqual(out.chunks, []string{"I’ll help plan the bird post."}) || out.resp.content != "I’ll help plan the bird post." || len(out.resp.contentBlocks) != 1 {
		t.Fatalf("%+v %+v", out.chunks, out.resp)
	}
}

func TestParseIgnoresNonAssistantEventsUntilSnapshotArrives(t *testing.T) {
	out := parse(t, `
{"type":"system","subtype":"init","session_id":"cursor-session"}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Plan mode instructions:\n- Read/analyze only; do not write, edit, or create files.\n\nUser request:\nPlan me a bird post"}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Plan:\n- Pick species\n- Draft outline"}]}}
`)
	if !reflect.DeepEqual(out.chunks, []string{"Plan:\n- Pick species\n- Draft outline"}) || len(out.tools) != 0 {
		t.Fatalf("chunks %q tools %v", out.chunks, out.tools)
	}
	if out.resp.content != "Plan:\n- Pick species\n- Draft outline" || hasTool(out.resp, "EnterPlanMode") || hasTool(out.resp, syntheticPlanToolName) {
		t.Fatalf("%+v", out.resp)
	}
	if out.resp.chatID != "cursor-session" {
		t.Fatalf("chat id %q", out.resp.chatID)
	}
}

func TestParseEmitsLiveChunksForResultOnlyText(t *testing.T) {
	out := parse(t, `
{"type":"system","subtype":"init","session_id":"cursor-session"}
{"type":"result","subtype":"success","result":"Plan:\n- Pick birds\n- Draft sections"}
`)
	if !reflect.DeepEqual(out.chunks, []string{"Plan:\n- Pick birds\n- Draft sections"}) || len(out.tools) != 0 {
		t.Fatalf("chunks %q tools %v", out.chunks, out.tools)
	}
	if out.resp.content != "Plan:\n- Pick birds\n- Draft sections" || hasTool(out.resp, syntheticPlanToolName) {
		t.Fatalf("%+v", out.resp)
	}
}

func TestParseEmitsLiveChunksForStructuredResultText(t *testing.T) {
	out := parse(t, `
{"type":"result","subtype":"success","result":{"text":"I’ll draft the bird post outline."}}
`)
	if !reflect.DeepEqual(out.chunks, []string{"I’ll draft the bird post outline."}) || out.resp.content != "I’ll draft the bird post outline." || len(out.resp.contentBlocks) != 1 {
		t.Fatalf("%q %+v", out.chunks, out.resp)
	}
}

func TestParseTreatsResultWithPlainIDAsFinalText(t *testing.T) {
	out := parse(t, `
{"type":"result","id":"final-response-1","result":"Bird outline incoming."}
`)
	if !reflect.DeepEqual(out.chunks, []string{"Bird outline incoming."}) || len(out.results) != 0 || out.resp.content != "Bird outline incoming." {
		t.Fatalf("%q %v %+v", out.chunks, out.results, out.resp)
	}
}

func TestParseExtractsTextFromResultMessageBlocks(t *testing.T) {
	out := parse(t, `
{"type":"result","result":{"message":{"content":[{"type":"text","text":"Plan:\n- Intro\n- Species\n- Migration"}]}}}
`)
	if !reflect.DeepEqual(out.chunks, []string{"Plan:\n- Intro\n- Species\n- Migration"}) || out.resp.content != "Plan:\n- Intro\n- Species\n- Migration" || hasTool(out.resp, syntheticPlanToolName) {
		t.Fatalf("%q %+v", out.chunks, out.resp)
	}
}

func TestParseExtractsToolUseBlocksFromResultMessageBlocks(t *testing.T) {
	out := parse(t, `
{"type":"result","result":{"message":{"content":[{"type":"text","text":"Planning now."},{"type":"tool_use","id":"tool-1","name":"Read","input":{"file_path":"birds.md"}}]}}}
`)
	if out.resp.content != "Planning now." || !reflect.DeepEqual(out.tools, [][2]string{{"tool-1", "Read"}}) {
		t.Fatalf("%+v %v", out.resp, out.tools)
	}
	found := false
	for _, b := range out.resp.contentBlocks {
		found = found || (b.Type == model.BlockToolUse && b.ToolCallID == "tool-1")
	}
	if !found {
		t.Fatalf("blocks %+v", out.resp.contentBlocks)
	}
}

func TestNormalizeCursorContentPrefersRepeatedPrefixSuffix(t *testing.T) {
	text := "In this session, I can see three user questions from you:\n\n1. Broken intro\n\nThat’s the full conversational content we’ve exchanged so farIn this session, I can see three user questions from you:\n\n1. Clean intro\n\nThat’s the full conversational content we’ve exchanged so far."
	want := "In this session, I can see three user questions from you:\n\n1. Clean intro\n\nThat’s the full conversational content we’ve exchanged so far."
	if got := store.NormalizeCursorContent(text); got != want {
		t.Fatalf("got %q", got)
	}
	for in, want := range map[string]string{"short": "short", "  trimmed  ": "trimmed", "a": "a"} {
		if got := store.NormalizeCursorContent(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestParsePrefersCleanMultilineSnapshotOverGarbledPartials(t *testing.T) {
	want := "In this session, I can see three user questions from you:\n\n1. You asked: **“what llm model are you using?”**\n   - I replied: **Codex 5.3**.\n\n2. You asked: **“are you sure in codex 5.3?”**\n   - I confirmed: **yes, Codex 5.3**.\n\n3. Now you asked about **what chat history I can see**.\n\nThat’s the full conversational content we’ve exchanged so far."
	r := parse(t, `
{"type":"assistant","text":"In this session, I can see three user questions from you:\n\n1. You asked **“what ll model are using?”"}
{"type":"assistant","text":"  \n - I repliedCodex53.\n\n2 sure in cod?”**  \n - I confirmed: **yes, Codex Now you asked about **what chat history I can see.  \n\nThat’s the full conversational content we’ve exchanged so far"}
{"type":"assistant","message":{"content":[{"type":"text","text":"In this session, I can see three user questions from you:\n\n1. You asked: **“what llm model are you using?”**\n   - I replied: **Codex 5.3**.\n\n2. You asked: **“are you sure in codex 5.3?”**\n   - I confirmed: **yes, Codex 5.3**.\n\n3. Now you asked about **what chat history I can see**.\n\nThat’s the full conversational content we’ve exchanged so far."}]}}
`).resp
	if r.content != want {
		t.Fatalf("got %q", r.content)
	}
}

func TestParseCapturesStructuredCreatePlanToolCalls(t *testing.T) {
	r := parse(t, `
{"type":"assistant","message":{"content":[{"type":"text","text":"I’ll draft a plan."}]}}
{"type":"tool_call","subtype":"started","call_id":"call_plan_1","tool_call":{"createPlanToolCall":{"args":{"plan":"# Plan: Birds\n\n- Pick angle\n- Draft outline"}}}}
{"type":"result","subtype":"success","result":"I’ll draft a plan."}
`).resp
	var tool *model.ToolCall
	for i := range r.toolCalls {
		if r.toolCalls[i].Name == syntheticPlanToolName {
			tool = &r.toolCalls[i]
		}
	}
	if tool == nil || tool.ID != "call_plan_1" || planOf(*tool) != "# Plan: Birds\n\n- Pick angle\n- Draft outline" {
		t.Fatalf("tool calls %+v", r.toolCalls)
	}
	// The input is the serde_json form: keys sorted.
	if string(tool.Input) != `{"plan":"# Plan: Birds\n\n- Pick angle\n- Draft outline","source":"cursor"}` {
		t.Fatalf("input %s", tool.Input)
	}
}

func TestParseCapturesInteractionQueryCreatePlanEvents(t *testing.T) {
	r := parse(t, `
{"type":"interaction_query","subtype":"request","query_type":"createPlanRequestQuery","query":{"id":0,"createPlanRequestQuery":{"args":{"plan":"# Plan: Birds\n\n- Observe\n- Write","toolCallId":"query_plan_1"}}}}
`).resp
	if len(r.toolCalls) != 1 || r.toolCalls[0].Name != syntheticPlanToolName || r.toolCalls[0].ID != "query_plan_1" || planOf(r.toolCalls[0]) != "# Plan: Birds\n\n- Observe\n- Write" {
		t.Fatalf("tool calls %+v", r.toolCalls)
	}
}

func TestParseDeduplicatesInteractionQueryWithSamePlan(t *testing.T) {
	r := parse(t, `
{"type":"tool_call","subtype":"started","call_id":"call_plan_1","tool_call":{"createPlanToolCall":{"args":{"plan":"# Plan: Birds\n\n- Pick angle\n- Draft outline"}}}}
{"type":"interaction_query","subtype":"request","query_type":"createPlanRequestQuery","query":{"id":0,"createPlanRequestQuery":{"args":{"plan":"# Plan: Birds\n\n- Pick angle\n- Draft outline","toolCallId":"query_plan_1"}}}}
`).resp
	plans, toolBlocks := 0, 0
	for _, tool := range r.toolCalls {
		if tool.Name == syntheticPlanToolName && planOf(tool) == "# Plan: Birds\n\n- Pick angle\n- Draft outline" {
			plans++
		}
	}
	for _, b := range r.contentBlocks {
		if b.Type == model.BlockToolUse {
			toolBlocks++
		}
	}
	if plans != 1 || toolBlocks != 1 {
		t.Fatalf("plans %d tool blocks %d", plans, toolBlocks)
	}
}

func TestLongestSuffixPrefixOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"hello wo", "wo rld", 2}, {"abc", "def", 0}, {"abcdef", "defgh", 3}, {"", "abc", 0}, {"abc", "", 0}, {"abc", "abc", 3}} {
		if got := longestSuffixPrefixOverlap(c.a, c.b); got != c.want {
			t.Errorf("%q %q: got %d", c.a, c.b, got)
		}
	}
}

func TestIsNearDuplicateSnapshot(t *testing.T) {
	if !isNearDuplicateSnapshot("Hello world, how are you today?", "Hello world, how are we today?") {
		t.Error("near duplicate")
	}
	for _, c := range [][2]string{{"abc", "xyz"}, {"", "hello"}, {"hello", ""}, {"abc", "abc"}} {
		if isNearDuplicateSnapshot(c[0], c[1]) {
			t.Errorf("%q %q", c[0], c[1])
		}
	}
}

func TestNormalizeCursorContentRemovesGarbledPrefix(t *testing.T) {
	clean := "In this session, I can see three user questions from you:\n\n1. Clean intro\n\nThat's the full conversational content."
	garbled := "In this session, I can see three user questions from you:\n\n1. Broken intro\n\nThat's the full conversational contentIn this session, I can see three user questions from you:\n\n1. Clean intro\n\nThat's the full conversational content."
	if got := store.NormalizeCursorContent(garbled); got != clean {
		t.Fatalf("got %q", got)
	}
}

func TestReconcileCursorText(t *testing.T) {
	if got, ok := reconcileCursorText("hello world", "hello world"); ok {
		t.Errorf("identical: %q", got)
	}
	if got, ok := reconcileCursorText("", "new content"); !ok || got != "new content" {
		t.Errorf("empty current: %q %v", got, ok)
	}
	if got, ok := reconcileCursorText("existing", ""); ok {
		t.Errorf("empty candidate: %q", got)
	}
	if got, ok := reconcileCursorText("Hello world", "Hello world, how are you doing today?"); !ok || got != "Hello world, how are you doing today?" {
		t.Errorf("contains: %q %v", got, ok)
	}
}

func TestMergeStreamText(t *testing.T) {
	cases := []struct {
		existing, incoming, wantExisting, wantSuffix string
		wantOK                                       bool
	}{
		{"hello ", "world", "hello world", "world", true},
		{"hello world", "hello world", "hello world", "", false},
		{"hello", "hello world", "hello world", " world", true},
		{"abc def", "def ghi", "abc def ghi", " ghi", true},
		{"", "", "", "", false},
		{"", "hello", "hello", "hello", true},
	}
	for _, c := range cases {
		existing := c.existing
		suffix, ok := mergeStreamText(&existing, c.incoming)
		if existing != c.wantExisting || suffix != c.wantSuffix || ok != c.wantOK {
			t.Errorf("%q + %q: existing %q suffix %q %v", c.existing, c.incoming, existing, suffix, ok)
		}
	}
}

func TestCommonPrefixAndSuffixLen(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"abcdef", "abcxyz", 3}, {"hello", "hello", 5}, {"abc", "xyz", 0}, {"", "abc", 0}} {
		if got := commonPrefixLen(c.a, c.b); got != c.want {
			t.Errorf("prefix %q %q: %d", c.a, c.b, got)
		}
	}
	if commonSuffixLen("abcxyz", "defxyz", 0) != 3 || commonSuffixLen("hello", "hello", 5) != 0 || commonSuffixLen("abc", "xyz", 0) != 0 {
		t.Error("suffix")
	}
}

func TestExtractUsageFromVariousShapes(t *testing.T) {
	u := extractUsage(mustLine(t, `{"usage":{"input_tokens":100,"output_tokens":50}}`))
	if u == nil || u.InputTokens != 100 || u.OutputTokens != 50 {
		t.Fatalf("%+v", u)
	}
	u = extractUsage(mustLine(t, `{"usage":{"inputTokens":200,"outputTokens":75,"cacheReadInputTokens":10}}`))
	if u == nil || u.InputTokens != 200 || u.CacheReadInputTokens != 10 {
		t.Fatalf("%+v", u)
	}
	if u := extractUsage(mustLine(t, `{"usage":{"input_tokens":0,"output_tokens":0}}`)); u != nil {
		t.Fatalf("%+v", u)
	}
	// as_u64: floats and negatives count as missing.
	if u := extractUsage(mustLine(t, `{"usage":{"input_tokens":1.5,"output_tokens":-3}}`)); u != nil {
		t.Fatalf("%+v", u)
	}
}

func TestExtractTextDeltaFromVariousPaths(t *testing.T) {
	for line, want := range map[string]string{`{"delta":"hello"}`: "hello", `{"text":"world"}`: "world", `{"content":"foo"}`: "foo", `{"unrelated":"bar"}`: ""} {
		if got, _ := extractTextDelta(mustLine(t, line)); got != want {
			t.Errorf("%s: got %q", line, got)
		}
	}
}

func TestExtractToolCallFromBlockHandlesFieldNames(t *testing.T) {
	tc, ok := extractToolCallFromBlock(mustLine(t, `{"type":"tool_use","id":"t1","name":"Read","input":{"path":"/tmp"}}`))
	if !ok || tc.id != "t1" || tc.name != "Read" {
		t.Fatalf("%+v", tc)
	}
	tc, ok = extractToolCallFromBlock(mustLine(t, `{"type":"tool_use","tool_call_id":"t2","toolName":"Write","args":{"data":"hi"}}`))
	if !ok || tc.id != "t2" || tc.name != "Write" {
		t.Fatalf("%+v", tc)
	}
	if _, ok := extractToolCallFromBlock(mustLine(t, `{"type":"text","text":"hello"}`)); ok {
		t.Fatal("text block is not a tool")
	}
}

func TestExtractToolResultEventHandlesShapes(t *testing.T) {
	id, out, ok := extractToolResultEvent(mustLine(t, `{"tool_use_id":"t1","output":"file contents"}`))
	if !ok || id != "t1" || out != "file contents" {
		t.Fatalf("%q %q", id, out)
	}
	id, out, ok = extractToolResultEvent(mustLine(t, `{"toolCallId":"t2","result":"success"}`))
	if !ok || id != "t2" || out != "success" {
		t.Fatalf("%q %q", id, out)
	}
}

func TestBuildMessage(t *testing.T) {
	cases := []struct{ mode, system, want string }{
		{"plan", "", "Add tests"},
		{"yolo", "", "<end_plan_mode/>\n\nAdd tests"},
		{"build", "", "<end_plan_mode/>\n\nAdd tests"},
		{"plan", "Always reply in French.", "<system_instructions>\nAlways reply in French.\n</system_instructions>\n\nAdd tests"},
		{"yolo", "Always reply in French.", "<system_instructions>\nAlways reply in French.\n</system_instructions>\n\n<end_plan_mode/>\n\nAdd tests"},
		{"plan", "   ", "Add tests"},
	}
	for _, c := range cases {
		if got := buildMessage("Add tests", c.mode, c.system); got != c.want {
			t.Errorf("%s/%q: got %q", c.mode, c.system, got)
		}
	}
}

// Cursor's native tool_call shape: the tool type key picks the Jean name,
// path becomes file_path, call ids stop at the first newline, and the
// completed event's result becomes the output (serde_json text).
func TestParseCursorNativeToolCalls(t *testing.T) {
	out := parse(t, `
{"type":"tool_call","subtype":"started","call_id":"call-1\nextra","tool_call":{"readToolCall":{"args":{"path":"README.md"}}}}
{"type":"tool_call","subtype":"completed","call_id":"call-1\nextra","tool_call":{"readToolCall":{"args":{"path":"README.md"},"result":{"success":{"content":"hi <b>","lines":2}}}}}
{"type":"tool_call","subtype":"completed","call_id":"call-2","tool_call":{"shellToolCall":{"args":{"command":"false"},"result":{"error":"exit 1"}}}}
{"type":"tool_call","subtype":"started","call_id":"call-3","tool_call":{"unknownToolCall":{"args":{}}}}
`)
	if !reflect.DeepEqual(out.tools, [][2]string{{"call-1", "Read"}, {"call-1", "Read"}, {"call-2", "Bash"}}) {
		t.Fatalf("tools %v", out.tools)
	}
	want := [][2]string{{"call-1", `{"content":"hi <b>","lines":2}`}, {"call-2", `Error: "exit 1"`}}
	if !reflect.DeepEqual(out.results, want) {
		t.Fatalf("results %q", out.results)
	}
	if string(out.resp.toolCalls[0].Input) != `{"file_path":"README.md"}` {
		t.Fatalf("input %s", out.resp.toolCalls[0].Input)
	}
}

func TestParseRejectsInvalidUTF8(t *testing.T) {
	_, err := parseStream(strings.NewReader("{\"type\":\"assistant\",\"text\":\"a\xff\"}\n"), "", streamCallbacks{})
	if err == nil || err.Error() != "Failed to read Cursor CLI output: stream did not contain valid UTF-8" {
		t.Fatalf("got %v", err)
	}
}
