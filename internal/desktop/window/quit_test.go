package window

import (
	"context"
	"testing"

	"github.com/coollabsio/jean/internal/chat/registry"
)

// fakeMain records what the guard does to the main window.
type fakeMain struct{ hidden, shown int }

func newTestGuard(f *fakeMain) *quitGuard {
	return &quitGuard{
		busy: registry.HasNonsurvivableRunningSessions,
		hide: func() { f.hidden++ },
		show: func() { f.shown++ },
	}
}

// startTurn registers a running OpenCode turn, which dies with Jean unless
// marked survivable.
func startTurn(t *testing.T, id string, survivable bool) func() {
	t.Helper()
	registry.RegisterCancelFlag(id, registry.NewCancelFlag(context.Background()))
	if survivable {
		registry.MarkCancelFlagSurvivable(id)
	}
	end := func() { registry.CleanupSessionRegistrations(id) }
	t.Cleanup(end)
	return end
}

func TestQuitProceedsWithoutSessionsThatWouldDie(t *testing.T) {
	f := &fakeMain{}
	g := newTestGuard(f)
	if g.deferQuit() {
		t.Fatal("quit stopped with no running session")
	}
	startTurn(t, "survivable", true)
	if g.deferQuit() {
		t.Fatal("quit stopped for a session that survives Jean")
	}
	if f.hidden != 0 {
		t.Fatal("window hidden although the quit proceeds")
	}
}

func TestQuitHidesWhileASessionWouldDieAndDoesNotQuitLater(t *testing.T) {
	f := &fakeMain{}
	g := newTestGuard(f)
	end := startTurn(t, "nonsurvivable", false)

	if !g.deferQuit() {
		t.Fatal("quit not stopped while a session would die")
	}
	if !g.deferQuit() {
		t.Fatal("second quit not stopped")
	}
	if f.hidden != 2 {
		t.Fatalf("hidden %d times, want 2", f.hidden)
	}
	// The guard has no quit to finish: once the session ends, the next quit
	// the user starts goes ahead.
	end()
	if g.deferQuit() {
		t.Fatal("quit stopped after the session ended")
	}
}

func TestReopenShowsTheWindow(t *testing.T) {
	f := &fakeMain{}
	g := newTestGuard(f)
	startTurn(t, "nonsurvivable", false)

	g.deferQuit()
	g.reopen()
	if f.shown != 1 {
		t.Fatalf("shown %d times, want 1", f.shown)
	}
}
