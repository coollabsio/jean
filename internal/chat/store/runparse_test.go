package store

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// A load of a long running log continues the last parse. Each load must give
// what a parse of the whole log gives.
func TestRunningLogParseContinues(t *testing.T) {
	rt := newRuntime(t)
	run := model.RunEntry{RunID: "r1", UserMessageID: "u1", UserMessage: "q", StartedAt: 1,
		Status: model.RunRunning, AssistantMessageID: core.Ptr("a1"), Backend: core.Ptr(model.BackendClaude)}
	saveRuns(t, rt, "s1", model.BackendClaude, run)
	path, err := RunLogPath(rt, "s1", "r1")
	must(t, err)

	tool := func(id, name string) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":%q,"name":%q,"input":{}}]}}`, id, name)
	}
	result := func(id, text string) string {
		return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":%q}]}}`, id, text)
	}
	last := assistantLine("the end")
	log := ""
	for i, chunk := range []string{
		tool("m", "Monitor") + "\n" + tool("t1", "Bash") + "\n" + result("t1", strings.Repeat("x", claudeParseMinBytes)) + "\n",
		result("m", "event 1") + "\n" + tool("t2", "Bash") + "\n",
		result("t2", "late") + "\n" + result("m", "event 2") + "\n" + last[:20],
		last[20:],
		"\n" + assistantLine("!") + "\n",
	} {
		log += chunk
		must(t, os.WriteFile(path, []byte(log), 0o644))
		got := lastAssistant(t, rt)
		want, err := ParseRunToMessage(strings.Split(log, "\n"), &run)
		must(t, err)
		model.CapToolOutputs(want.ToolCalls)
		if got.Content != want.Content || !reflect.DeepEqual(got.ToolCalls, want.ToolCalls) || !reflect.DeepEqual(got.ContentBlocks, want.ContentBlocks) {
			t.Fatalf("load %d differs from a full parse", i)
		}
		if claudeParses[path] == nil {
			t.Fatalf("load %d did not keep the parse", i)
		}
	}

	// A log written again from its start is parsed again.
	writeRunLog(t, rt, "s1", "r1", assistantLine("new"))
	if got := lastAssistant(t, rt); got.Content != "new" || len(got.ToolCalls) != 0 {
		t.Fatalf("message after a rewrite = %+v", got)
	}
	if claudeParses[path] != nil {
		t.Fatal("kept the parse of a small log")
	}
}
