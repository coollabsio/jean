package window

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
)

// fakeMain records what the guard does to the main window and the app.
type fakeMain struct {
	hidden, shown, quits atomic.Int32
}

func newTestGuard(f *fakeMain) *quitGuard {
	return &quitGuard{
		busy:     registry.HasNonsurvivableRunningSessions,
		hide:     func() { f.hidden.Add(1) },
		show:     func() { f.shown.Add(1) },
		quit:     func() { f.quits.Add(1) },
		interval: 5 * time.Millisecond,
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

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestQuitProceedsWithoutSessionsThatWouldDie(t *testing.T) {
	f := &fakeMain{}
	g := newTestGuard(f)
	if g.deferQuit() {
		t.Fatal("quit deferred with no running session")
	}
	startTurn(t, "survivable", true)
	if g.deferQuit() {
		t.Fatal("quit deferred for a session that survives Jean")
	}
	if f.hidden.Load() != 0 {
		t.Fatal("window hidden although the quit proceeds")
	}
}

func TestQuitHidesUntilTheSessionEndsThenQuits(t *testing.T) {
	f := &fakeMain{}
	g := newTestGuard(f)
	end := startTurn(t, "nonsurvivable", false)

	if !g.deferQuit() {
		t.Fatal("quit not deferred while a session would die")
	}
	// A second quit while waiting hides again and still quits only once.
	if !g.deferQuit() {
		t.Fatal("second quit not deferred")
	}
	if f.hidden.Load() != 2 {
		t.Fatalf("hidden %d times, want 2", f.hidden.Load())
	}
	time.Sleep(30 * time.Millisecond)
	if f.quits.Load() != 0 {
		t.Fatal("quit while the session still runs")
	}

	end()
	eventually(t, "quit after the session ended", func() bool { return f.quits.Load() == 1 })
	time.Sleep(30 * time.Millisecond)
	if f.quits.Load() != 1 {
		t.Fatalf("quit %d times, want 1", f.quits.Load())
	}
	// With the session gone, a later quit proceeds at once.
	if g.deferQuit() {
		t.Fatal("quit deferred after the session ended")
	}
}

func TestReopenShowsTheWindowAndCancelsTheWaitingQuit(t *testing.T) {
	f := &fakeMain{}
	g := newTestGuard(f)
	end := startTurn(t, "nonsurvivable", false)

	g.deferQuit()
	g.reopen()
	if f.shown.Load() != 1 {
		t.Fatalf("shown %d times, want 1", f.shown.Load())
	}
	end()
	time.Sleep(30 * time.Millisecond)
	if f.quits.Load() != 0 {
		t.Fatal("quit after the window was reopened")
	}

	// A new quit after reopening waits again.
	end = startTurn(t, "again", false)
	if !g.deferQuit() {
		t.Fatal("quit after reopen not deferred")
	}
	end()
	eventually(t, "quit after the second session ended", func() bool { return f.quits.Load() == 1 })
}
