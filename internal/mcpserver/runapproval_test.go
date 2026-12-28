package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	_ "github.com/coollabsio/jean/internal/chat/claude" // shows the approval card
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// runningIn is a session with a live run in the given mode.
func runningIn(mode string) func(*model.SessionMetadata) {
	return func(m *model.SessionMetadata) {
		m.Backend = model.BackendCodex
		m.Runs = []model.RunEntry{{RunID: "run-" + mode, Status: model.RunRunning, ExecutionMode: &mode}}
	}
}

// A session below yolo can edit jean.json, so the user decides.
func TestARunCommandNeedsTheUserBelowYolo(t *testing.T) {
	f := newFixture(t)
	for _, mode := range []string{"plan", "build", "yolo"} {
		f.addSession(t, mode, "wt-1", runningIn(mode))
	}
	f.addSession(t, "idle", "wt-1", inMode("build"))
	var started []any
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"get_run_environments": func(map[string]any) (any, error) { return map[string]any{"environments": started}, nil },
		"get_run_scripts":      ok([]any{"bun dev"}),
		"start_terminal": func(a map[string]any) (any, error) {
			started = []any{map[string]any{"terminalId": a["terminalId"], "command": a["command"]}}
			return nil, nil
		},
	})
	starts := func() (n int) {
		for _, c := range rec.commands() {
			if c == "start_terminal" {
				n++
			}
		}
		return n
	}
	cards := make(chan model.PermissionDeniedEvent, 10)
	f.rt.Subscribe(func(event string, payload json.RawMessage) {
		var e model.PermissionDeniedEvent
		if event == "chat:permission_denied" && json.Unmarshal(payload, &e) == nil {
			cards <- e
		}
	})
	answer := func(e model.PermissionDeniedEvent, approved bool) {
		t.Helper()
		args, _ := json.Marshal(map[string]any{"sessionId": e.SessionID, "rpcId": *e.Denials[0].RPCID, "approved": approved})
		if _, err := core.Dispatch(context.Background(), f.rt, "respond_claude_permission", args); err != nil {
			t.Fatal(err)
		}
	}
	const call = `{"worktreeId":"wt-1"}`

	// Without a run nobody can answer a card; an unverified caller has none.
	for _, source := range []string{"idle", unverifiedSource, "opencode-server"} {
		if terr := f.mustFail(t, source, "start_run_environment", call); !strings.Contains(terr.Message, "Run button") {
			t.Errorf("%s: %s", source, terr.Message)
		}
	}
	// No answer within one call: the card stays, and the next call uses it.
	wait := runApprovalWait
	t.Cleanup(func() { runApprovalWait = wait })
	runApprovalWait = 20 * time.Millisecond
	for range 2 {
		if terr := f.mustFail(t, "build", "start_run_environment", call); !strings.Contains(terr.Message, "has not answered yet") {
			t.Fatal(terr.Message)
		}
	}
	card := <-cards
	if len(cards) != 0 || starts() != 0 {
		t.Fatalf("%d more cards, %d starts before the answer", len(cards), starts())
	}
	if input := string(card.Denials[0].ToolInput); card.SessionID != "build" || !strings.Contains(input, "bun dev") {
		t.Errorf("card %s %s", card.SessionID, input)
	}
	runApprovalWait = 10 * time.Second
	answer(card, true)
	f.mustRun(t, "build", "start_run_environment", call)
	if starts() != 1 {
		t.Fatalf("%d starts after the approval, want 1", starts())
	}

	// One approval allows one start, and a denial allows none.
	go func() { answer(<-cards, false) }()
	if terr := f.mustFail(t, "build", "start_run_environment", call); !strings.Contains(terr.Message, "did not approve") {
		t.Error(terr.Message)
	}
	go func() { answer(<-cards, false) }()
	f.mustFail(t, "plan", "start_run_environment", call)
	if starts() != 1 {
		t.Errorf("%d starts, want 1", starts())
	}

	f.mustRun(t, "yolo", "start_run_environment", call)
	f.mustRun(t, "manual-prod", "start_run_environment", call)
	if starts() != 3 || len(cards) != 0 {
		t.Errorf("yolo and outside clients: %d starts, %d cards", starts(), len(cards))
	}
}
