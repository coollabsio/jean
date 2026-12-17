package backend

import (
	"bufio"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// tricky is the string the golden cases embed: HTML characters, U+2028/9,
// escapes, a control character, non-ASCII.
const tricky = "a<b>&c\u2028d\u2029\"e\\f\n\t\a é 🎉"

// readGolden returns testdata/events.golden (the payloads earlier Jean
// versions sent) by case name.
func readGolden(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open("testdata/events.golden")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	golden := map[string]string{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		name, payload, ok := strings.Cut(scanner.Text(), "\t")
		if !ok {
			t.Fatalf("bad golden line %q", scanner.Text())
		}
		golden[name] = payload
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return golden
}

func ptr[T any](v T) *T { return &v }

func toolInput(t *testing.T) model.Value {
	t.Helper()
	v, err := model.RawValue([]byte(`{"b":1,"a":[true,null,"x<y>"],"c":{"z":1.5,"y":-2}}`))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEventPayloadsMatchGolden(t *testing.T) {
	const s, w = "sess-1", "wt-1"
	payloads := map[string]any{
		"chunk":              ChunkEvent{SessionID: s, WorktreeID: w, Content: tricky, RunID: ptr("run-1")},
		"chunk_no_run":       ChunkEvent{SessionID: s, WorktreeID: w, Content: "hi"},
		"tool_use":           ToolUseEvent{SessionID: s, WorktreeID: w, ID: "toolu_1", Name: "Bash", Input: toolInput(t), ParentToolUseID: ptr("toolu_0")},
		"tool_use_no_parent": ToolUseEvent{SessionID: s, WorktreeID: w, ID: "toolu_2", Name: "Read", Input: model.Value("null")},
		"tool_block":         ToolBlockEvent{SessionID: s, WorktreeID: w, ToolCallID: "toolu_1"},
		"thinking":           ThinkingEvent{SessionID: s, WorktreeID: w, Content: tricky},
		"tool_result_error":  ToolResultEvent{SessionID: s, WorktreeID: w, ToolUseID: "toolu_1", Output: tricky, IsError: ptr(true)},
		"tool_result":        ToolResultEvent{SessionID: s, WorktreeID: w, ToolUseID: "toolu_1", Output: "ok"},
		"error":              ErrorEvent{SessionID: s, WorktreeID: w, Error: tricky},
		"done":               DoneEvent{SessionID: s, WorktreeID: w, WaitingForPlan: true},
		"cancelled":          CancelledEvent{SessionID: s, WorktreeID: w, EmittedAtMs: 1733500000123, RunID: ptr("run-1"), StatusVersion: ptr(uint64(42))},
		"cancelled_bare":     CancelledEvent{SessionID: s, WorktreeID: w},
		"user_turn": UserTurnEvent{SessionID: s, WorktreeID: w, RunID: "run-1", UserMessageID: "msg-1",
			UserTurn: model.TurnPersisted, Failed: true, EmittedAtMs: 1733500000123, StatusVersion: ^uint64(0)},
		"codex_goal":          CodexGoalEvent{SessionID: s, WorktreeID: w, Goal: ptr(tricky)},
		"codex_goal_cleared":  CodexGoalEvent{SessionID: s, WorktreeID: w},
		"run_done":            RunDoneEvent{RunID: "run-1", SessionID: s, StatusVersion: ptr(uint64(9)), WaitingForPlan: true, WorktreeID: w},
		"run_done_no_version": RunDoneEvent{RunID: "run-1", SessionID: s, WorktreeID: w},
		"steered":             SteeredEvent{SessionID: s, Text: tricky, WorktreeID: w},
	}
	golden := readGolden(t)
	for name, want := range golden {
		payload, ok := payloads[name]
		if !ok {
			t.Errorf("golden case %s has no Go payload", name)
			continue
		}
		got, err := model.MarshalCompact(payload)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != want {
			t.Errorf("%s:\n go:   %s\n want: %s", name, got, want)
		}
	}
	for name := range payloads {
		if _, ok := golden[name]; !ok {
			t.Errorf("Go payload %s has no golden case; add it to testdata/events.golden", name)
		}
	}
}

type emitted struct {
	event   string
	payload json.RawMessage
}

func recordEvents(t *testing.T) (*core.Runtime, func() []emitted) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []emitted
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		mu.Lock()
		got = append(got, emitted{event, append(json.RawMessage(nil), payload...)})
		mu.Unlock()
	})
	t.Cleanup(unsubscribe)
	return rt, func() []emitted {
		mu.Lock()
		defer mu.Unlock()
		return append([]emitted(nil), got...)
	}
}

func decodeJSON(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	return v
}

// The emitter sends each event under the name and with the payload clients
// already decode.
func TestEventsEmitNamesAndPayloads(t *testing.T) {
	rt, events := recordEvents(t)
	e := NewEvents(rt, "sess-1", "wt-1")
	e.Chunk(tricky, "run-1")
	e.Chunk("hi", "")
	e.ToolUse("toolu_1", "Bash", toolInput(t), "toolu_0")
	e.ToolBlock("toolu_1")
	e.Thinking(tricky)
	e.ToolResult("toolu_1", tricky, ptr(true))
	e.ToolResult("toolu_1", "ok", nil)
	e.Error(tricky)
	e.Done(true)
	e.Steered(tricky)

	golden := readGolden(t)
	want := []struct{ event, golden string }{
		{"chat:chunk", "chunk"}, {"chat:chunk", "chunk_no_run"}, {"chat:tool_use", "tool_use"},
		{"chat:tool_block", "tool_block"}, {"chat:thinking", "thinking"},
		{"chat:tool_result", "tool_result_error"}, {"chat:tool_result", "tool_result"},
		{"chat:error", "error"}, {"chat:done", "done"}, {"chat:steered", "steered"},
	}
	got := events()
	if len(got) != len(want) {
		t.Fatalf("emitted %d events, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].event != w.event {
			t.Errorf("event %d = %s, want %s", i, got[i].event, w.event)
		}
		if g, r := decodeJSON(t, got[i].payload), decodeJSON(t, []byte(golden[w.golden])); !reflect.DeepEqual(g, r) {
			t.Errorf("%s payload = %s, want %s", w.event, got[i].payload, golden[w.golden])
		}
	}
}

func TestCancelledEventCarriesRunAndVersionWhenKnown(t *testing.T) {
	rt, events := recordEvents(t)
	e := NewEvents(rt, "sess-1", "wt-1")
	e.Cancelled(ptr("run-1"), ptr(uint64(42)))
	e.Cancelled(nil, nil)
	got := events()
	if len(got) != 2 || got[0].event != EventCancelled {
		t.Fatalf("events = %+v", got)
	}
	var full, bare map[string]any
	_ = json.Unmarshal(got[0].payload, &full)
	_ = json.Unmarshal(got[1].payload, &bare)
	if full["run_id"] != "run-1" || full["status_version"] != float64(42) || full["emitted_at_ms"].(float64) <= 0 {
		t.Errorf("full cancelled = %v", full)
	}
	if _, ok := bare["run_id"]; ok {
		t.Errorf("bare cancelled has run_id: %v", bare)
	}
	if _, ok := bare["status_version"]; ok {
		t.Errorf("bare cancelled has status_version: %v", bare)
	}
}

func TestPersistCodexGoalStoresAndAnnounces(t *testing.T) {
	rt, events := recordEvents(t)
	if err := store.WithSessionsMut(rt, "wt-1", func(s *model.WorktreeSessions) error {
		session := model.NewSession("Session", 1, model.BackendCodex)
		session.ID = "sess-1"
		s.Sessions = append(s.Sessions, session)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	goal := func() *string {
		sessions, err := store.LoadSessions(rt, "wt-1")
		if err != nil {
			t.Fatal(err)
		}
		return sessions.FindSession("sess-1").CodexGoal
	}

	if err := PersistCodexGoal(rt, "wt-1", "sess-1", ptr("ship it")); err != nil {
		t.Fatal(err)
	}
	if g := goal(); g == nil || *g != "ship it" {
		t.Fatalf("goal after set = %v", g)
	}
	if err := PersistCodexGoal(rt, "wt-1", "sess-1", nil); err != nil {
		t.Fatal(err)
	}
	if g := goal(); g != nil {
		t.Fatalf("goal after clear = %q", *g)
	}

	got := events()
	var goals []emitted
	for _, e := range got {
		if e.event == EventCodexGoal {
			goals = append(goals, e)
		}
	}
	if len(goals) != 2 {
		t.Fatalf("codex goal events = %+v", got)
	}
	if string(goals[0].payload) != `{"session_id":"sess-1","worktree_id":"wt-1","goal":"ship it"}` ||
		string(goals[1].payload) != `{"session_id":"sess-1","worktree_id":"wt-1","goal":null}` {
		t.Errorf("payloads = %s, %s", goals[0].payload, goals[1].payload)
	}
}

func TestToolResultEventCapsLongOutput(t *testing.T) {
	rt, events := recordEvents(t)
	big := strings.Repeat("x", 1<<20)
	NewEvents(rt, "sess-1", "wt-1").ToolResult("toolu_1", big, nil)
	got := events()
	if len(got) != 1 {
		t.Fatalf("emitted %d events", len(got))
	}
	var ev ToolResultEvent
	if err := json.Unmarshal(got[0].payload, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Output != model.CapToolOutput(big) || len(ev.Output) >= len(big) {
		t.Fatalf("output length = %d, want the capped output", len(ev.Output))
	}
}

// A live shell result carries only a preview; the full output stays in the
// live reply, where get_tool_call_output finds it while the run streams.
func TestToolResultEventSendsAPreviewOfLongShellOutput(t *testing.T) {
	rt, events := recordEvents(t)
	store.BeginLiveReply("sess-1", "r1")
	t.Cleanup(func() { store.EndLiveReply("sess-1", "r1") })
	e := NewEvents(rt, "sess-1", "wt-1")
	long := "HEAD" + strings.Repeat("x", 40<<10) + "TAIL"
	e.ToolUse("toolu_1", "Bash", model.Value(`{}`), "")
	e.ToolResult("toolu_1", long, nil)
	e.ToolUse("toolu_2", "Agent", model.Value(`{}`), "")
	e.ToolResult("toolu_2", long, nil)

	var shell, agent ToolResultEvent
	for _, ev := range events() {
		if ev.event != EventToolResult {
			continue
		}
		var got ToolResultEvent
		if err := json.Unmarshal(ev.payload, &got); err != nil {
			t.Fatal(err)
		}
		if got.ToolUseID == "toolu_1" {
			shell = got
		} else {
			agent = got
		}
	}
	if len(shell.Output) > 3<<10 || !strings.HasSuffix(shell.Output, "TAIL") || shell.FullOutputLength == nil || *shell.FullOutputLength != len(long) {
		t.Fatalf("shell event: %d bytes, full %v", len(shell.Output), shell.FullOutputLength)
	}
	if agent.Output != long || agent.FullOutputLength != nil {
		t.Fatal("an agent report was cut; the client parses it")
	}
	if out, found, err := store.FindToolCallOutput(rt, "sess-1", "toolu_1"); err != nil || !found || out != long {
		t.Fatalf("full output while running: %d bytes, %v %v", len(out), found, err)
	}
}
