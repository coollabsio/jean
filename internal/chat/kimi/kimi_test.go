package kimi

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
)

func mustDecode(t *testing.T, s string) any {
	t.Helper()
	v, ok := decodeLine(s)
	if !ok {
		t.Fatalf("invalid JSON %s", s)
	}
	return v
}

func TestMapsJeanExecutionModesToKimiACPModes(t *testing.T) {
	for in, want := range map[string]string{"plan": "plan", "build": "default", "supervised": "default", "auto": "auto", "yolo": "yolo", "": "default", "weird": "plan"} {
		if got := kimiMode(in); got != want {
			t.Errorf("kimiMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripsBackendPrefixAndUsesConfiguredDefault(t *testing.T) {
	for in, want := range map[string]string{"kimi/custom": "custom", "kimi/default": "", "": "", "k2": "k2", "default": ""} {
		if got := kimiModel(in); got != want {
			t.Errorf("kimiModel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMapsJeanEffortToKimiThinking(t *testing.T) {
	for in, want := range map[string]string{"off": "off", "high": "on", "": ""} {
		if got := kimiThinking(in); got != want {
			t.Errorf("kimiThinking(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsesAssistantAndThinkingChunks(t *testing.T) {
	assistant := mustDecode(t, `{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello"}}}}`)
	thought := mustDecode(t, `{"method":"session/update","params":{"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking"}}}}`)
	if item, ok := parseStreamItem(assistant); !ok || item.kind != itemText || item.text != "hello" {
		t.Fatalf("assistant = %+v", item)
	}
	if item, ok := parseStreamItem(thought); !ok || item.kind != itemThinking || item.text != "thinking" {
		t.Fatalf("thought = %+v", item)
	}
	list := mustDecode(t, `{"params":{"update":{"sessionUpdate":"agent_message_chunk","content":[{"content":{"text":"a"}},{"text":"b"},{"x":1}]}}}`)
	if item, _ := parseStreamItem(list); item.text != "a\nb" {
		t.Fatalf("list = %q", item.text)
	}
}

func TestParsesToolStartAndResult(t *testing.T) {
	start := mustDecode(t, `{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"1:call-1","title":"Read","rawInput":{"path":"README.md"}}}}`)
	result := mustDecode(t, `{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"1:call-1","status":"completed","rawOutput":"done"}}}`)
	item, ok := parseStreamItem(start)
	if !ok || item.kind != itemToolStart || item.id != "1:call-1" || item.name != "Read" || string(item.input) != `{"path":"README.md"}` {
		t.Fatalf("start = %+v", item)
	}
	item, ok = parseStreamItem(result)
	if !ok || item.kind != itemToolResult || item.id != "1:call-1" || item.output != "done" {
		t.Fatalf("result = %+v", item)
	}
	pending := mustDecode(t, `{"params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"x","status":"in_progress"}}}`)
	if _, ok := parseStreamItem(pending); ok {
		t.Fatal("in-progress update parsed")
	}
	fallback := mustDecode(t, `{"params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"x","status":"failed","content":[{"content":{"text":"boom"}}]}}}`)
	if item, _ := parseStreamItem(fallback); item.output != "boom" {
		t.Fatalf("content fallback = %q", item.output)
	}
	untitled := mustDecode(t, `{"params":{"update":{"sessionUpdate":"tool_call","toolCallId":"y"}}}`)
	if item, _ := parseStreamItem(untitled); item.name != "Tool" || string(item.input) != "null" {
		t.Fatalf("untitled = %+v", item)
	}
}

func TestInjectsJeanPlanToolFromKimiPlanText(t *testing.T) {
	response := &kimiResponse{
		Content:       "1. Inspect\n2. Implement",
		SessionID:     "session-1",
		ContentBlocks: []model.ContentBlock{model.TextBlock("1. Inspect\n2. Implement")},
	}
	tool, ok := injectSyntheticPlan(response)
	if !ok || tool.Name != "ExitPlanMode" || string(tool.Input) != `{"plan":"1. Inspect\n2. Implement","source":"kimi"}` {
		t.Fatalf("tool = %+v", tool)
	}
	if last := response.ContentBlocks[len(response.ContentBlocks)-1]; last.Type != model.BlockToolUse || last.ToolCallID != "kimi-plan" {
		t.Fatalf("blocks = %+v", response.ContentBlocks)
	}
	if _, again := injectSyntheticPlan(response); again {
		t.Fatal("plan injected twice")
	}
	if _, ok := injectSyntheticPlan(&kimiResponse{Content: "  "}); ok {
		t.Fatal("empty content got a plan")
	}
}

func TestSocketPathIsShortUnderAppData(t *testing.T) {
	appData := "/Users/heyandras/Library/Application Support/com.jean.desktop"
	path := socketPath(appData, "b1c8040f-8e62-48b7-b915-36c2bac0e1de", "1489571e-fdd5-45ed-a1b9-bf0ba4943924")
	if filepath.Dir(path) != filepath.Join(appData, "k") || len(path) >= 104 {
		t.Fatalf("path = %s", path)
	}
	if filepath.Base(path) != "sb1c8040f-r1489571e.sock" {
		t.Fatalf("name = %s", filepath.Base(path))
	}
	if got := filepath.Base(socketPath(appData, "--", "é")); got != "sx-rx.sock" {
		t.Fatalf("empty ids = %s", got)
	}
}

func TestDetachedHostMarkersRestoreSessionUsageAndCompletion(t *testing.T) {
	response := &kimiResponse{}
	if done, err := mergeHostLine(response, mustDecode(t, `{"type":"session","session_id":"kimi-session-1"}`)); done || err != nil {
		t.Fatalf("session marker: %v %v", done, err)
	}
	done, err := mergeHostLine(response, mustDecode(t, `{"type":"result","session_id":"kimi-session-1","usage":{"inputTokens":12,"outputTokens":4},"cancelled":false}`))
	if !done || err != nil {
		t.Fatalf("result marker: %v %v", done, err)
	}
	if response.SessionID != "kimi-session-1" || response.Usage.InputTokens != 12 || response.Usage.OutputTokens != 4 || response.Cancelled {
		t.Fatalf("response = %+v usage=%+v", response, response.Usage)
	}
	_, err = mergeHostLine(response, mustDecode(t, `{"type":"error","error":{"message":"rate limited","code":429}}`))
	if err == nil || err.Error() != `{"code":429,"message":"rate limited"}` {
		t.Fatalf("error marker: %v", err)
	}
	_, err = mergeHostLine(response, mustDecode(t, `{"type":"error"}`))
	if err == nil || err.Error() != "Kimi ACP host failed" {
		t.Fatalf("bare error marker: %v", err)
	}
}

func TestHostCommandAndPreparedMessage(t *testing.T) {
	message := "hi\n\"there\""
	if got := serializeHostCommand("prompt", &message); got != `{"message":"hi\n\"there\"","type":"prompt"}`+"\n" {
		t.Fatalf("prompt = %q", got)
	}
	if got := serializeHostCommand("abort", nil); got != `{"type":"abort"}`+"\n" {
		t.Fatalf("abort = %q", got)
	}
	if got := preparedMessage("msg", "  sys  "); got != "<system_instructions>\nsys\n</system_instructions>\n\nmsg" {
		t.Fatalf("prepared = %q", got)
	}
	if got := preparedMessage("msg", " \n"); got != "msg" {
		t.Fatalf("no system prompt = %q", got)
	}
}

func TestPromptBlocksInlineImages(t *testing.T) {
	dir := t.TempDir()
	image := filepath.Join(dir, "shot.JPG")
	writeFile(t, image, "img")
	message := "look [Image attached: " + image + " - Use the Read tool to view this image] please"
	blocks, err := promptBlocks(message)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(blocks)
	want := `[{"text":"look  please","type":"text"},{"data":"aW1n","mimeType":"image/jpeg","type":"image"}]`
	if string(got) != want {
		t.Fatalf("blocks = %s", got)
	}
	_, err = promptBlocks("[Image attached: " + filepath.Join(dir, "missing.png") + " - Use the Read tool to view this image]")
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to read Kimi image attachment") {
		t.Fatalf("missing image: %v", err)
	}
}

func TestResultMarkerShapes(t *testing.T) {
	ok := mustDecode(t, `{"id":5,"result":{"stopReason":"cancelled","usage":{"input_tokens":3}}}`)
	if got := jsonText(resultMarker("s", ok, true, false)); got != `{"cancelled":true,"session_id":"s","type":"result","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"input_tokens":3,"output_tokens":0}}` {
		t.Fatalf("result = %s", got)
	}
	failed := mustDecode(t, `{"id":5,"error":{"code":-1}}`)
	if got := jsonText(resultMarker("s", failed, true, false)); got != `{"error":{"code":-1},"session_id":"s","type":"error"}` {
		t.Fatalf("error = %s", got)
	}
	if got := jsonText(resultMarker("s", nil, false, false)); got != `{"error":"Kimi ACP exited before the turn completed","session_id":"s","type":"error"}` {
		t.Fatalf("exit = %s", got)
	}
	if got := jsonText(resultMarker("s", nil, false, true)); got != `{"cancelled":true,"session_id":"s","type":"result","usage":null}` {
		t.Fatalf("abort = %s", got)
	}
}

func TestParseRunToMessageRebuildsHistory(t *testing.T) {
	lines := []string{
		`{"type":"_run_meta"}`,
		`{"type":"session","session_id":"k1"}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_thought_chunk","content":{"text":"hmm"}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":" Hello "}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"t1","title":"Read","rawInput":{"path":"a"}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"t1","title":"Read again"}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","rawOutput":{"text":"out"}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"world "}}}}`,
		`not json`,
		`{"type":"result","session_id":"k1","usage":{"inputTokens":7},"cancelled":true}`,
	}
	ended := uint64(42)
	model_ := "kimi/k2"
	message, err := parseRunToMessage(lines, &model.RunEntry{RunID: "r1", StartedAt: 1, EndedAt: &ended, Model: &model_})
	if err != nil {
		t.Fatal(err)
	}
	if message.ID != "assistant-r1" || message.Content != "Hello world" || !message.Cancelled || message.Timestamp != 42 || message.Usage.InputTokens != 7 || *message.Model != "kimi/k2" {
		t.Fatalf("message = %+v", message)
	}
	if len(message.ToolCalls) != 1 || *message.ToolCalls[0].Output != "out" || message.ToolCalls[0].Name != "Read" {
		t.Fatalf("tools = %+v", message.ToolCalls)
	}
	blocks, _ := json.Marshal(message.ContentBlocks)
	if string(blocks) != `[{"type":"thinking","thinking":"hmm"},{"type":"text","text":" Hello "},{"type":"tool_use","tool_call_id":"t1"},{"type":"text","text":"world "}]` {
		t.Fatalf("blocks = %s", blocks)
	}
	if _, err := parseRunToMessage([]string{`{"type":"error","error":"boom"}`}, &model.RunEntry{RunID: "r"}); err == nil || err.Error() != `"boom"` {
		t.Fatalf("error run: %v", err)
	}
}
