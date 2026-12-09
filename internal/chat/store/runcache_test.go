package store

import (
	"os"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

func assistantLine(text string) string {
	return `{"type":"assistant","message":{"content":[{"type":"text","text":"` + text + `"}]}}`
}

func lastAssistant(t *testing.T, rt *core.Runtime) model.ChatMessage {
	t.Helper()
	msgs, err := LoadSessionMessages(rt, "s1")
	must(t, err)
	return msgs[len(msgs)-1]
}

func TestFinishedRunHistoryFollowsLogAndRunChanges(t *testing.T) {
	rt := newRuntime(t)
	run := model.RunEntry{RunID: "r1", UserMessageID: "u1", UserMessage: "q", StartedAt: 1, EndedAt: core.Ptr(uint64(2)),
		Status: model.RunCompleted, AssistantMessageID: core.Ptr("a1"), Backend: core.Ptr(model.BackendClaude)}
	saveRuns(t, rt, "s1", model.BackendClaude, run)
	writeRunLog(t, rt, "s1", "r1", assistantLine("first"))
	if got := lastAssistant(t, rt).Content; got != "first" {
		t.Fatalf("content = %q", got)
	}

	// A caller that edits its copy does not change the next load.
	msgs, err := LoadSessionMessages(rt, "s1")
	must(t, err)
	msgs[1].ContentBlocks[0].Text = "edited"
	if got := lastAssistant(t, rt).ContentBlocks[0].Text; got != "first" {
		t.Fatalf("block text = %q", got)
	}

	writeRunLog(t, rt, "s1", "r1", assistantLine("second, longer"))
	if got := lastAssistant(t, rt).Content; got != "second, longer" {
		t.Fatalf("content after log change = %q", got)
	}

	run.Status, run.Cancelled = model.RunCancelled, true
	saveRuns(t, rt, "s1", model.BackendClaude, run)
	if got := lastAssistant(t, rt); !got.Cancelled {
		t.Fatalf("message after run change = %+v", got)
	}
}

func TestClaudeHistorySkipsStreamEventsButKeepsTheirTimestamps(t *testing.T) {
	stream := `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"x"}}}`
	msg, err := ParseRunToMessage([]string{stream, assistantLine("Hi"), stream}, &model.RunEntry{RunID: "r1"})
	must(t, err)
	if msg.Content != "Hi" || len(msg.ContentBlocks) != 1 {
		t.Fatalf("message = %+v", msg)
	}
	if !isClaudeStreamEventLine(stream) || isClaudeStreamEventLine(`{"type":"stream_event","timestamp":"2026-01-01T00:00:00Z"}`) {
		t.Fatal("stream event detection")
	}
}

func TestRunMessageCacheEvictsLeastRecentlyUsed(t *testing.T) {
	rt := newRuntime(t)
	writeRunLog(t, rt, "s1", "r1", "{}")
	path, err := RunLogPath(rt, "s1", "r1")
	must(t, err)
	info := statFile(t, path)
	msg := model.ChatMessage{Content: "x"}
	c := newRunMessageCache(3 * messageCost(&msg))
	for _, p := range []string{"a", "b", "c"} {
		c.put(p, info, "f", msg)
	}
	c.get("a", info, "f") // b is now the least recently used
	c.put("d", info, "f", msg)
	if _, ok := c.get("b", info, "f"); ok {
		t.Fatal("b should be evicted")
	}
	for _, p := range []string{"a", "c", "d"} {
		if _, ok := c.get(p, info, "f"); !ok {
			t.Fatalf("%s should be cached", p)
		}
	}
	if _, ok := c.get("a", info, "other run entry"); ok {
		t.Fatal("a changed run entry must miss")
	}
}

func statFile(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	return info
}

func TestHistoryLoadCapsToolOutputAndLeavesTheLog(t *testing.T) {
	rt := newRuntime(t)
	run := model.RunEntry{RunID: "r1", UserMessageID: "u1", UserMessage: "q", StartedAt: 1, EndedAt: core.Ptr(uint64(2)),
		Status: model.RunCompleted, AssistantMessageID: core.Ptr("a1"), Backend: core.Ptr(model.BackendClaude)}
	saveRuns(t, rt, "s1", model.BackendClaude, run)
	big := strings.Repeat("x", 1<<20)
	log := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"cat big"}}]}}` + "\n" +
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"` + big + `"}]}}`
	writeRunLog(t, rt, "s1", "r1", log)
	path, err := RunLogPath(rt, "s1", "r1")
	must(t, err)
	before := statFile(t, path).Size()

	// The second load reads the parsed-run cache.
	for range 2 {
		msg := lastAssistant(t, rt)
		if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Output == nil {
			t.Fatalf("tool calls = %+v", msg.ToolCalls)
		}
		out := *msg.ToolCalls[0].Output
		if len(out) >= len(big) || !strings.Contains(out, "bytes truncated]") {
			t.Fatalf("output length = %d, want a capped output with a marker", len(out))
		}
	}
	if after := statFile(t, path).Size(); after != before || before < int64(len(big)) {
		t.Fatalf("run log size %d -> %d", before, after)
	}
}
