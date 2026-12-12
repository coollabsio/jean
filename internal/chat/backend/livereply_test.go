package backend

import (
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// A client that reconnects mid-turn loads the running message: for a backend
// whose reply reaches the run log only at the end, it must carry what
// streamed so far (#1021).
func TestRunningMessageCarriesTheLiveReply(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	const sid = "s1"
	m := model.NewSessionMetadata(sid, "wt", "Session", 0)
	m.Backend = model.BackendOpencode
	m.Runs = []model.RunEntry{{
		RunID: "r1", UserMessageID: "u1", UserMessage: "do task B", StartedAt: 1,
		Status: model.RunRunning, Backend: core.Ptr(model.BackendOpencode),
	}}
	if err := store.SaveMetadata(rt, &m); err != nil {
		t.Fatal(err)
	}
	running := func() model.ChatMessage {
		t.Helper()
		loaded, err := store.LoadSessionMessagesWindow(rt, sid, core.Ptr(10), nil)
		if err != nil {
			t.Fatal(err)
		}
		return loaded.Messages[len(loaded.Messages)-1]
	}

	events := NewEvents(rt, sid, "wt")
	events.Chunk("ignored: no live record yet", "r1")

	store.BeginLiveReply(sid, "r1")
	events.Thinking("plan ")
	events.Thinking("it")
	events.Chunk("Running ", "r1")
	events.Chunk("lint.", "r1")
	events.ToolUse("t1", "bash", model.Value(`{"command":"bun run lint"}`), "")
	events.ToolBlock("t1")
	events.ToolBlock("t1")
	events.ToolResult("t1", "ok", nil)
	events.Chunk("Lint passed.", "r1")

	msg := running()
	if msg.ID != "running-r1" || msg.Content != "Running lint.Lint passed." {
		t.Fatalf("running message = %q %q", msg.ID, msg.Content)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "bash" || msg.ToolCalls[0].Output == nil || *msg.ToolCalls[0].Output != "ok" {
		t.Fatalf("tool calls = %+v", msg.ToolCalls)
	}
	want := []model.ContentBlock{
		model.ThinkingBlock("plan it"), model.TextBlock("Running lint."),
		model.ToolUseBlock("t1"), model.TextBlock("Lint passed."),
	}
	if len(msg.ContentBlocks) != len(want) {
		t.Fatalf("blocks = %+v", msg.ContentBlocks)
	}
	for i := range want {
		if msg.ContentBlocks[i] != want[i] {
			t.Fatalf("block %d = %+v, want %+v", i, msg.ContentBlocks[i], want[i])
		}
	}

	// A newer run of the session owns the record: ending the old one keeps it.
	store.BeginLiveReply(sid, "r2")
	store.EndLiveReply(sid, "r1")
	events.Chunk("new", "r2")
	if got := running(); got.Content != "" {
		t.Fatalf("run r1 shows another run's reply: %q", got.Content)
	}
	store.EndLiveReply(sid, "r2")
}
