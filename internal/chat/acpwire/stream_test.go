package acpwire

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
)

func notification(t *testing.T, update string) any {
	t.Helper()
	return mustParse(t, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"devin-test","update":`+update+`}}`)
}

func applyUpdate(t *testing.T, r *Response, update string) {
	t.Helper()
	if item, ok := ParseStreamItem(notification(t, update)); ok {
		r.Apply(item)
	}
}

func startTool(t *testing.T, r *Response) {
	applyUpdate(t, r, `{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read","rawInput":{"path":"a.txt"}}`)
}

func channelReader() (chan Line, *Reader) {
	lines := make(chan Line, 8)
	return lines, &Reader{Lines: lines, Cancelled: registry.NewCancelFlag(context.Background()), Label: "Devin"}
}

func TestParsesAgentMessageChunkFromACPSessionUpdate(t *testing.T) {
	item, ok := ParseStreamItem(notification(t, `{"sessionUpdate":"agent_message_chunk","content":[{"type":"text","text":"hello"}]}`))
	if !ok || item.Kind != ItemText || item.Text != "hello" {
		t.Fatalf("item %+v ok %v", item, ok)
	}
}

func TestIgnoresNonterminalToolUpdatesAndUnrelatedMessages(t *testing.T) {
	if _, ok := ParseStreamItem(notification(t, `{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"in_progress"}`)); ok {
		t.Fatal("parsed a status-only, non-terminal update")
	}
	unrelated := mustParse(t, `{"method":"other","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"text":"ignore"}}}}`)
	if _, ok := ParseStreamItem(unrelated); ok {
		t.Fatal("parsed a message that is not session/update")
	}
}

func TestOutputSurvivesStatusOnlyUpdatesAndPartialMetadata(t *testing.T) {
	r := &Response{SessionID: "devin-test"}
	startTool(t, r)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"file contents"}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","title":"Read file","rawInput":{"path":"b.txt"}}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","status":"in_progress"}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","status":"completed"}`)
	tool := r.ToolCalls[0]
	if tool.Output == nil || *tool.Output != "file contents" || tool.Name != "Read file" || string(tool.Input) != `{"path":"b.txt"}` {
		t.Fatalf("tool %+v", tool)
	}
}

func TestFailedToolsKeepTheirErrorAndOutput(t *testing.T) {
	r := &Response{}
	startTool(t, r)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"Permission denied","status":"failed"}`)
	applyUpdate(t, r, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","title":"Read denied file"}`)
	tool := r.ToolCalls[0]
	if tool.IsError == nil || !*tool.IsError || tool.Output == nil || *tool.Output != "Permission denied" {
		t.Fatalf("tool %+v", tool)
	}
}

func TestPreservesOrderAndDeduplicatesToolBlocks(t *testing.T) {
	r := &Response{}
	r.Apply(StreamItem{Kind: ItemText, Text: "Before "})
	r.Apply(StreamItem{Kind: ItemText, Text: "tool"})
	startTool(t, r)
	startTool(t, r)
	r.Apply(StreamItem{Kind: ItemThinking, Text: "Check"})
	r.Apply(StreamItem{Kind: ItemThinking, Text: " output"})
	r.Apply(StreamItem{Kind: ItemText, Text: "After tool"})
	if len(r.ToolCalls) != 1 {
		t.Fatalf("tool calls %d", len(r.ToolCalls))
	}
	want := []model.ContentBlock{
		model.TextBlock("Before tool"), model.ToolUseBlock("tool-1"),
		model.ThinkingBlock("Check output"), model.TextBlock("After tool"),
	}
	if len(r.ContentBlocks) != len(want) {
		t.Fatalf("blocks %+v", r.ContentBlocks)
	}
	for i := range want {
		if r.ContentBlocks[i] != want[i] {
			t.Fatalf("block %d: %+v, want %+v", i, r.ContentBlocks[i], want[i])
		}
	}
}

func TestRecoversPartialCancelledHistoryWithoutFinalResult(t *testing.T) {
	var run model.RunEntry
	if err := json.Unmarshal([]byte(`{"run_id":"run-1","user_message_id":"user-1","user_message":"Read a file","started_at":100,"status":"cancelled","cancelled":true}`), &run); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		Encode(notification(t, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Partial answer"}}`)),
		Encode(notification(t, `{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read"}`)),
		Encode(notification(t, `{"sessionUpdate":"tool_call_update","toolCallId":"tool-1","rawOutput":"partial output"}`)),
		"{incomplete",
	}
	message, err := ParseRunToMessage(lines, &run, model.BackendDevin)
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
		Encode(notification(t, `{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" done "}}`)),
		`{"cancelled":false,"session_id":"devin-1","type":"result","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":2,"input_tokens":10,"output_tokens":5}}`,
	}
	message, err := ParseRunToMessage(lines, &run, model.BackendDevin)
	if err != nil {
		t.Fatal(err)
	}
	if message.Content != "done" || message.Usage == nil || message.Usage.InputTokens != 10 || message.Usage.CacheReadInputTokens != 2 {
		t.Fatalf("message %+v usage %+v", message, message.Usage)
	}
	// Older runs wrote Claude-shaped assistant records.
	legacy := []string{`{"type":"assistant","message":{"content":[{"type":"text","text":"legacy reply"}]}}`}
	message, err = ParseRunToMessage(legacy, &run, model.BackendDevin)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message.Content, "legacy reply") {
		t.Fatalf("legacy message %+v", message)
	}
}

func TestReaderChecksDeadlineAndCancellationBeforeWaiting(t *testing.T) {
	_, reader := channelReader()
	if _, err := reader.Next(time.Now(), false); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err %v", err)
	}
	reader.Cancelled.Cancel()
	if _, err := reader.Next(time.Now().Add(time.Minute), true); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("err %v", err)
	}
}

// A prompt turn has no time limit (#1017): a silent agent keeps the turn
// open, and only the agent closing its output ends it.
func TestPromptWaitsThroughSilenceAndEndsWhenTheAgentStops(t *testing.T) {
	_, reader := channelReader()
	if value, err := reader.Next(time.Time{}, false); value != nil || err != nil {
		t.Fatalf("no deadline must not time out: %v %v", value, err)
	}

	newConn := func() (chan Line, *Conn) {
		lines, reader := channelReader()
		return lines, &Conn{Label: "Devin", Stdin: io.Discard, Reader: reader, Log: &bytes.Buffer{}, SessionID: "s"}
	}
	lines, conn := newConn()
	go func() {
		time.Sleep(3 * pollInterval)
		lines <- Line{Text: `{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`}
	}()
	var resp Response
	if err := conn.Prompt(nil, &resp); err != nil || resp.Cancelled {
		t.Fatalf("silent turn: err %v cancelled %v", err, resp.Cancelled)
	}

	lines, conn = newConn()
	go func() {
		time.Sleep(3 * pollInterval)
		close(lines)
	}()
	if err := conn.Prompt(nil, &Response{}); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("stopped agent: err %v", err)
	}
}

func TestReaderDrainsCancelReplyAndReportsEOFAndReadErrors(t *testing.T) {
	lines, reader := channelReader()
	reader.Cancelled.Cancel()
	lines <- Line{Text: "not json"}
	lines <- Line{Text: `{"id":1,"result":{"stopReason":"cancelled"}}`}
	deadline := time.Now().Add(5 * time.Second)
	if value, err := reader.Next(deadline, false); value != nil || err != nil {
		t.Fatalf("not json: %v %v", value, err)
	}
	value, err := reader.Next(deadline, false)
	if err != nil || !IsString(Pointer(value, "result", "stopReason"), "cancelled") {
		t.Fatalf("reply: %v %v", value, err)
	}
	lines <- Line{Err: "pipe read error"}
	if _, err := reader.Next(deadline, false); err == nil || err.Error() != "pipe read error" {
		t.Fatalf("err %v", err)
	}
	close(lines)
	if _, err := reader.Next(deadline, false); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("err %v", err)
	}
}

func TestReadLinesSplitsTrimsAndStopsOnInvalidUTF8(t *testing.T) {
	done := make(chan struct{})
	defer close(done)
	lines := ReadLines(strings.NewReader("{\"a\":1}\r\nlast"), done, "Devin")
	var got []string
	for result := range lines {
		got = append(got, result.Text)
	}
	if strings.Join(got, "|") != `{"a":1}|last` {
		t.Fatalf("lines %q", got)
	}
	bad := ReadLines(strings.NewReader("\xff\nafter\n"), done, "Devin")
	if result := <-bad; !strings.Contains(result.Err, "valid UTF-8") {
		t.Fatalf("result %+v", result)
	}
	if _, open := <-bad; open {
		t.Fatal("reader kept going after a read error")
	}
}

func TestTerminalToolStartKeepsOutputAndFailedStatus(t *testing.T) {
	r := &Response{}
	applyUpdate(t, r, `{"sessionUpdate":"tool_call","toolCallId":"tool-1","title":"Read","status":"failed","rawOutput":"File not found"}`)
	tool := r.ToolCalls[0]
	if tool.Output == nil || *tool.Output != "File not found" || tool.IsError == nil || !*tool.IsError {
		t.Fatalf("tool %+v", tool)
	}
}
