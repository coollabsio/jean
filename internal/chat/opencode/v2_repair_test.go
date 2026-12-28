package opencode

import (
	"os"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func splitLines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }

// oldRunLine is the reply a Jean without background-work support saved.
const oldRunLine = `{"type":"assistant","message":{"content":[{"type":"text","text":"Launched"},{"type":"tool_use","id":"call_a","name":"subagent","input":{}}]}}`

// savedRun records a finished OpenCode run with the given log line.
func savedRun(t *testing.T, rt *core.Runtime, sessionID, promptID, line string) string {
	t.Helper()
	backendName := model.BackendOpencode
	writer, err := store.StartRun(rt, store.StartRunArgs{SessionID: sessionID, WorktreeID: "wt-1", SessionName: "S", UserMessageID: "u-" + promptID, UserMessage: "go", Backend: &backendName})
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := writer.SetOpencodeTurn(model.OpenCodeTurnRef{SessionID: "ses_9", PromptID: promptID}); err != nil {
		t.Fatal(err)
	}
	path, err := store.RunLogPath(rt, sessionID, writer.RunID())
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.WriteString(line + "\n")
	_ = file.Close()
	if err := writer.Complete("assistant-"+promptID, nil, nil); err != nil {
		t.Fatal(err)
	}
	return path
}

// repairFake has the whole turn of msg_p, and a later turn of msg_p2.
func repairFake(t *testing.T) *fakeV2 {
	fake := newFakeV2(t)
	idle := map[string]any{"type": "idle", "outcome": "succeeded"}
	fake.history = []any{
		idle,
		map[string]any{"type": "assistant", "content": []any{map[string]any{"type": "text", "text": "Later turn"}}},
		map[string]any{"id": "msg_p2", "type": "user"},
		idle,
		map[string]any{"type": "assistant", "content": []any{map[string]any{"type": "text", "text": "All fixed"}}},
		map[string]any{"type": "synthetic", "text": "<subagent sessionID=\"ses_a\" state=\"completed\">\naudited\n</subagent>",
			"metadata": map[string]any{"source": "subagent", "childID": "ses_a", "state": "completed"}},
		idle,
		assistantWith(toolItem("call_a", "subagent", backgroundLaunch("sessionID", "ses_a"))),
		map[string]any{"id": "msg_p", "type": "user"},
	}
	fake.histories["ses_a"] = []any{assistantWith(toolItem("child_read", "read", done("file")))}
	useServer(t, fake.opencodeServer())
	return fake
}

func TestRepairHistoryRebuildsARunThatStoppedAtTheLaunch(t *testing.T) {
	rt, events := newTestRuntime(t)
	repairFake(t)
	savedRun(t, rt, "jean-repair", "msg_p", oldRunLine)
	savedRun(t, rt, "jean-repair", "msg_p2", `{"type":"assistant","message":{"content":[{"type":"text","text":"Later turn"}]}}`)

	openCode{}.RepairHistory(rt, "jean-repair")

	messages, err := store.LoadSessionMessages(rt, "jean-repair")
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 4 {
		t.Fatalf("messages %+v", messages)
	}
	reply := messages[1]
	if reply.ID != "assistant-msg_p" || reply.Content != "All fixed" {
		t.Fatalf("reply %s %q", reply.ID, reply.Content)
	}
	if output(callByID(t, reply.ToolCalls, "call_a")) != "audited" || output(callByID(t, reply.ToolCalls, "child_read")) != "file" {
		t.Fatalf("calls %+v", reply.ToolCalls)
	}
	if len(events.named("cache:invalidate")) != 1 {
		t.Fatalf("events %+v", events.events)
	}
}

func TestRepairHistoryLeavesTheRunWhenInDoubt(t *testing.T) {
	cases := map[string]struct {
		line  string
		setup func(*fakeV2)
	}{
		"history fails":            {setup: func(f *fakeV2) { f.status["GET /api/session/ses_9/message"] = 500 }},
		"subagent history fails":   {setup: func(f *fakeV2) { f.status["GET /api/session/ses_a/message"] = 500 }},
		"active list fails":        {setup: func(f *fakeV2) { f.status["GET /api/session/active"] = 500 }},
		"prompt not found":         {setup: func(f *fakeV2) { f.history = f.history[:len(f.history)-1] }},
		"a subagent still runs":    {setup: func(f *fakeV2) { f.active["ses_a"] = true }},
		"a logged call is missing": {line: strings.Replace(oldRunLine, `"call_a"`, `"call_gone"`, 1)},
		"steered run":              {line: oldRunLine + "\n" + `{"type":"steered_user_message","text":"also this"}`},
		"no subagent call":         {line: strings.Replace(oldRunLine, `"subagent"`, `"Task"`, 1)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rt, events := newTestRuntime(t)
			fake := repairFake(t)
			if c.setup != nil {
				c.setup(fake)
			}
			line := c.line
			if line == "" {
				line = oldRunLine
			}
			session := "jean-" + strings.ReplaceAll(name, " ", "-")
			path := savedRun(t, rt, session, "msg_p", line)
			before, _ := os.ReadFile(path)

			openCode{}.RepairHistory(rt, session)

			after, _ := os.ReadFile(path)
			if string(after) != string(before) || len(events.named("cache:invalidate")) != 0 {
				t.Fatalf("rewritten to %s", after)
			}
		})
	}
}

func TestRepairHistoryTriesARunAgainOnlyWhileItIsActive(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := repairFake(t)
	path := savedRun(t, rt, "jean-active", "msg_p", oldRunLine)
	fake.setActive("ses_a", true)
	openCode{}.RepairHistory(rt, "jean-active")
	fake.setActive("ses_a", false)
	openCode{}.RepairHistory(rt, "jean-active")
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "All fixed") {
		t.Fatalf("not repaired after the turn ended: %s", data)
	}
}

// A subagent session that an earlier turn used too keeps its calls there.
func TestRepairHistorySkipsSubagentCallsOfAnEarlierTurn(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := repairFake(t)
	at := func(message map[string]any, ms int) map[string]any {
		message["time"] = map[string]any{"created": ms}
		return message
	}
	at(fake.history[len(fake.history)-2].(map[string]any), 2000)
	fake.histories["ses_a"] = []any{
		at(assistantWith(toolItem("child_new", "read", done("new"))), 2100),
		at(assistantWith(toolItem("child_old", "read", done("old"))), 100),
	}
	path := savedRun(t, rt, "jean-since", "msg_p", oldRunLine)

	openCode{}.RepairHistory(rt, "jean-since")

	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "child_new") || strings.Contains(string(data), "child_old") {
		t.Fatalf("log %s", data)
	}
}

func TestRepairHistoryRetriesAfterAFailedRead(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := repairFake(t)
	path := savedRun(t, rt, "jean-retry", "msg_p", oldRunLine)
	fake.status["GET /api/session/ses_9/message"] = 500
	openCode{}.RepairHistory(rt, "jean-retry")
	delete(fake.status, "GET /api/session/ses_9/message")
	openCode{}.RepairHistory(rt, "jean-retry")
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "All fixed") {
		t.Fatalf("not repaired after the read worked: %s", data)
	}
}
