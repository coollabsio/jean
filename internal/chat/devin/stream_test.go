package devin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
)

func notification(t *testing.T, update string) any {
	t.Helper()
	return mustParse(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"devin-test","update":`+update+`}}`)
}

func applyUpdate(t *testing.T, r *response, update string) {
	t.Helper()
	if item, ok := parseStreamItem(notification(t, update)); ok {
		r.apply(item)
	}
}

func startTool(t *testing.T, r *response) {
	applyUpdate(t, r, `{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read","rawInput":{"path":"a.txt"}}`)
}

func TestParsesAgentMessageChunkFromACPSessionUpdate(t *testing.T) {
	item, ok := parseStreamItem(notification(t, `{"sessionUpdate":"agent_message_chunk","content":[{"type":"text","text":"hello"}]}`))
	if !ok || item.kind != itemText || item.text != "hello" {
		t.Fatalf("item %+v ok %v", item, ok)
	}
}

func TestIgnoresNonterminalToolUpdatesAndUnrelatedMessages(t *testing.T) {
	if _, ok := parseStreamItem(notification(t, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"in_progress"}`)); ok {
		t.Fatal("parsed a status-only, non-terminal update")
	}
	unrelated := mustParse(t, `{"method":"other","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"ignore"}}}}`)
	if _, ok := parseStreamItem(unrelated); ok {
		t.Fatal("parsed a message that is not session/update")
	}
}

func TestMapsJeanExecutionModesToDevinPermissionModes(t *testing.T) {
	for mode, want := range map[string]string{"plan": "plan", "build": "accept-edits", "yolo": "bypass", "": "accept-edits", "supervised": "plan"} {
		if got := permissionMode(mode); got != want {
			t.Errorf("%q: got %q, want %q", mode, got, want)
		}
	}
}

func TestOutputSurvivesStatusOnlyUpdatesAndPartialMetadata(t *testing.T) {
	r := &response{sessionID: "devin-test"}
	startTool(t, r)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"file contents"}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","title":"Read file","rawInput":{"path":"b.txt"}}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","status":"in_progress"}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","status":"completed"}`)
	tool := r.toolCalls[0]
	if tool.Output == nil || *tool.Output != "file contents" || tool.Name != "Read file" || string(tool.Input) != `{"path":"b.txt"}` {
		t.Fatalf("tool %+v", tool)
	}
}

func TestFailedToolsKeepTheirErrorAndOutput(t *testing.T) {
	r := &response{}
	startTool(t, r)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"Permission denied","status":"failed"}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","title":"Read denied file"}`)
	tool := r.toolCalls[0]
	if tool.IsError == nil || !*tool.IsError || tool.Output == nil || *tool.Output != "Permission denied" {
		t.Fatalf("tool %+v", tool)
	}
}

func TestPreservesOrderAndDeduplicatesToolBlocks(t *testing.T) {
	r := &response{}
	r.apply(streamItem{kind: itemText, text: "Before "})
	r.apply(streamItem{kind: itemText, text: "tool"})
	startTool(t, r)
	startTool(t, r)
	r.apply(streamItem{kind: itemThinking, text: "Check output"})
	r.apply(streamItem{kind: itemText, text: "After tool"})
	if len(r.toolCalls) != 1 {
		t.Fatalf("tool calls %d", len(r.toolCalls))
	}
	want := []model.ContentBlock{
		model.TextBlock("Before tool"), model.ToolUseBlock("tool-1"),
		model.ThinkingBlock("Check output"), model.TextBlock("After tool"),
	}
	if len(r.contentBlocks) != len(want) {
		t.Fatalf("blocks %+v", r.contentBlocks)
	}
	for i := range want {
		if r.contentBlocks[i] != want[i] {
			t.Fatalf("block %d: %+v, want %+v", i, r.contentBlocks[i], want[i])
		}
	}
}

func TestRecoversPartialCancelledHistoryWithoutFinalResult(t *testing.T) {
	var run model.RunEntry
	if err := json.Unmarshal([]byte(`{"run_id":"run-1","user_message_id":"user-1","user_message":"Read a file","started_at":100,"status":"cancelled","cancelled":true}`), &run); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		encode(notification(t, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Partial answer"}}`)),
		encode(notification(t, `{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read"}`)),
		encode(notification(t, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"partial output"}`)),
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
	if message.ID != "assistant-run-1" || message.Timestamp != 100 || message.Backend == nil || *message.Backend != model.BackendDevin {
		t.Fatalf("message %+v", message)
	}
}

func TestHistoryReadsResultUsageAndFallsBackForLegacyLogs(t *testing.T) {
	run := model.RunEntry{RunID: "run-2", StartedAt: 5}
	lines := []string{
		`{"session_id":"devin-1","subtype":"init","type":"system"}`,
		encode(notification(t, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" done "}}`)),
		`{"cancelled":false,"session_id":"devin-1","type":"result","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":2,"input_tokens":10,"output_tokens":5}}`,
	}
	message, err := parseRunToMessage(lines, &run)
	if err != nil {
		t.Fatal(err)
	}
	if message.Content != "done" || message.Usage == nil || message.Usage.InputTokens != 10 || message.Usage.CacheReadInputTokens != 2 {
		t.Fatalf("message %+v usage %+v", message, message.Usage)
	}
	// Older runs wrote Claude-shaped assistant records.
	legacy := []string{`{"type":"assistant","message":{"content":[{"type":"text","text":"legacy reply"}]}}`}
	message, err = parseRunToMessage(legacy, &run)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message.Content, "legacy reply") {
		t.Fatalf("legacy message %+v", message)
	}
}

func channelReader() (chan lineResult, *acpReader) {
	lines := make(chan lineResult, 8)
	return lines, &acpReader{lines: lines, cancelled: newFlag()}
}

func TestReaderChecksDeadlineAndCancellationBeforeWaiting(t *testing.T) {
	_, reader := channelReader()
	if _, err := reader.next(time.Now(), false); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err %v", err)
	}
	reader.cancelled.Cancel()
	if _, err := reader.next(time.Now().Add(time.Minute), true); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("err %v", err)
	}
}

func TestReaderDrainsCancelReplyAndReportsEOFAndReadErrors(t *testing.T) {
	lines, reader := channelReader()
	reader.cancelled.Cancel()
	lines <- lineResult{line: "not json"}
	lines <- lineResult{line: `{"id":1,"result":{"stopReason":"cancelled"}}`}
	deadline := time.Now().Add(5 * time.Second)
	if value, err := reader.next(deadline, false); value != nil || err != nil {
		t.Fatalf("not json: %v %v", value, err)
	}
	value, err := reader.next(deadline, false)
	if err != nil || !isString(pointer(value, "result", "stopReason"), "cancelled") {
		t.Fatalf("reply: %v %v", value, err)
	}
	lines <- lineResult{err: "pipe read error"}
	if _, err := reader.next(deadline, false); err == nil || err.Error() != "pipe read error" {
		t.Fatalf("err %v", err)
	}
	close(lines)
	if _, err := reader.next(deadline, false); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("err %v", err)
	}
}

func TestReadLinesSplitsTrimsAndStopsOnInvalidUTF8(t *testing.T) {
	done := make(chan struct{})
	defer close(done)
	lines := readLines(strings.NewReader("{\"a\":1}\r\nlast"), done)
	var got []string
	for result := range lines {
		got = append(got, result.line)
	}
	if strings.Join(got, "|") != `{"a":1}|last` {
		t.Fatalf("lines %q", got)
	}
	bad := readLines(strings.NewReader("\xff\nafter\n"), done)
	if result := <-bad; !strings.Contains(result.err, "valid UTF-8") {
		t.Fatalf("result %+v", result)
	}
	if _, open := <-bad; open {
		t.Fatal("reader kept going after a read error")
	}
}

func TestTerminalToolStartKeepsOutputAndFailedStatus(t *testing.T) {
	r := &response{}
	applyUpdate(t, r, `{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read","status":"failed","rawOutput":"File not found"}`)
	tool := r.toolCalls[0]
	if tool.Output == nil || *tool.Output != "File not found" || tool.IsError == nil || !*tool.IsError {
		t.Fatalf("tool %+v", tool)
	}
}

func TestLocalModelVariantUsesAdvertisedFamilyAndSeparateThinking(t *testing.T) {
	config := mustParse(t, `[{"id":"model","category":"model","type":"select","options":[{"value":"swe-2-high"},{"value":"other-medium"}]}]`)
	got, err := localModelSelections(config, "swe-2-medium")
	if err != nil || len(got) != 2 || got[0] != (selection{"model", "swe-2-high"}) || got[1] != (selection{"thought_level", "medium"}) {
		t.Fatalf("variant: %v %v", got, err)
	}
	got, err = localModelSelections(config, "swe-2-high")
	if err != nil || len(got) != 1 || got[0] != (selection{"model", "swe-2-high"}) {
		t.Fatalf("exact: %v %v", got, err)
	}
	if _, err := localModelSelections(config, "missing-medium"); err == nil {
		t.Fatal("accepted an unknown family")
	}
	if _, err := localModelSelections(config, "swe-2-unknown"); err == nil {
		t.Fatal("accepted an unknown level")
	}
}

func TestCloudWithoutModeControlsUsesRemoteDefaults(t *testing.T) {
	empty := mustParse(t, `{"result":{}}`)
	for _, mode := range []string{"plan", "build", "yolo"} {
		if _, _, ok, err := modeRequest(empty, model.DevinCloud, mode); ok || err != nil {
			t.Fatalf("%s: ok %v err %v", mode, ok, err)
		}
	}
	if _, _, _, err := modeRequest(empty, model.DevinLocal, "plan"); err == nil {
		t.Fatal("a local session ran without a mode control")
	}
}

func TestModeNegotiationUsesAdvertisedConfigOrLegacyModes(t *testing.T) {
	config := mustParse(t, `{"result":{"configOptions":[{"id":"permission","category":"mode","type":"select","options":[{"value":"plan"}]}]}}`)
	method, params, ok, err := modeRequest(config, model.DevinCloud, "plan")
	if err != nil || !ok || method != "session/set_config_option" {
		t.Fatalf("config: %q %v %v", method, ok, err)
	}
	assertJSON(t, params, `{"configId":"permission","value":"plan"}`)
	if _, _, _, err := modeRequest(config, model.DevinCloud, "yolo"); err == nil {
		t.Fatal("accepted a mode the selector does not offer")
	}
	legacy := mustParse(t, `{"result":{"modes":{"availableModes":[{"id":"plan"}]}}}`)
	method, params, ok, err = modeRequest(legacy, model.DevinCloud, "plan")
	if err != nil || !ok || method != "session/set_mode" {
		t.Fatalf("legacy: %q %v %v", method, ok, err)
	}
	assertJSON(t, params, `{"modeId":"plan"}`)
	if _, _, _, err := modeRequest(legacy, model.DevinCloud, "build"); err == nil {
		t.Fatal("accepted a legacy mode that is not offered")
	}
}

func TestDevinModelStripsPrefixAndDefault(t *testing.T) {
	for in, want := range map[string]string{"devin/swe-2": "swe-2", "swe-2": "swe-2", "devin/default": "", "default": "", "": "", "devin/": ""} {
		if got := devinModel(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
