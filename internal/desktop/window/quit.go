package window

import (
	"sync/atomic"

	"github.com/egoist/mygo"
)

// quitGuard keeps Jean running while a quit would kill a running session.
// The quit hides the main window instead; a Dock click shows it again. Like
// Jean 1.0 (ExitRequested), Jean does not quit later on its own: the user
// quits again once those sessions end.
type quitGuard struct {
	busy func() bool // a running session would die with Jean
	hide func()
	show func()
}

// deferQuit reports whether a quit must not happen now. If so, it hides the
// main window.
func (g *quitGuard) deferQuit() bool {
	if !g.busy() {
		return false
	}
	g.hide()
	return true
}

// reopen shows the main window.
func (g *quitGuard) reopen() { g.show() }

var mainQuitGuard atomic.Pointer[quitGuard]

// GuardQuit stops every quit while busy reports true: Cmd+Q, the Quit menu
// item, SIGINT and SIGTERM, and the page's window_destroy after its quit
// confirmation. A quit the OS forces (logout, shutdown) is not deferred. A
// Dock click shows the main window. Call it once, before App.Run.
func GuardQuit(busy func() bool) {
	g := &quitGuard{busy: busy, hide: hideMain, show: showMain}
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
