package window

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
)

// quitGuard keeps Jean running while a quit would kill a running session.
// The quit hides the main window instead and finishes once those sessions
// end. Reopening the window (Dock click) cancels it. Jean 1.0 did the same
// on ExitRequested, but never quit afterwards.
type quitGuard struct {
	busy     func() bool // a running session would die with Jean
	hide     func()
	show     func()
	quit     func() // quits past the page's close guard
	interval time.Duration

	mu      sync.Mutex
	pending bool // a quit waits for the sessions to end
	waiting bool // a goroutine polls busy
}

// deferQuit reports whether a quit must wait. If so, it hides the main
// window and quits once busy reports false, unless the window is reopened
// first.
func (g *quitGuard) deferQuit() bool {
	if !g.busy() {
		return false
	}
	g.mu.Lock()
	g.pending = true
	start := !g.waiting
	g.waiting = true
	g.mu.Unlock()
	g.hide()
	if start {
		go g.wait()
	}
	return true
}

func (g *quitGuard) wait() {
	ticker := time.NewTicker(g.interval)
	defer ticker.Stop()
	for range ticker.C {
		g.mu.Lock()
		if !g.pending {
			g.waiting = false
			g.mu.Unlock()
			return
		}
		if g.busy() {
			g.mu.Unlock()
			continue
		}
		g.pending, g.waiting = false, false
		g.mu.Unlock()
		g.quit()
		return
	}
}

// reopen shows the main window and cancels a waiting quit.
func (g *quitGuard) reopen() {
	g.mu.Lock()
	g.pending = false
	g.mu.Unlock()
	g.show()
}

var mainQuitGuard atomic.Pointer[quitGuard]

// GuardQuit defers every quit while busy reports true: Cmd+Q, the Quit menu
// item, SIGINT and SIGTERM, and the page's window_destroy after its quit
// confirmation. A quit the OS forces (logout, shutdown) is not deferred. A
// Dock click shows the main window. Call it once, before App.Run.
func GuardQuit(busy func() bool) {
	g := &quitGuard{
		busy:     busy,
		hide:     hideMain,
		show:     showMain,
		quit:     quitPastCloseGuard,
		interval: time.Second,
	}
	mainQuitGuard.Store(g)
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if !e.SessionEnding && g.deferQuit() {
			e.PreventDefault()
		}
	})
	mygo.App.OnActivate(func(bool) { g.reopen() })
}

func hideMain() {
	if w := mainWindow.Load(); w != nil {
		w.Hide()
	}
}

func showMain() {
	if w := mainWindow.Load(); w != nil {
		w.Show()
		w.Focus()
	}
}

// quitPastCloseGuard finishes a deferred quit. The user already confirmed
// it, so the hidden page is not asked again.
func quitPastCloseGuard() {
	if c := mainCtl.Load(); c != nil {
		c.closeGuard.Store(false)
	}
	mygo.App.Quit()
}
