// Package window owns Jean's main desktop window: its options, the events the
// page needs about it, the close guard, the macOS menu, and the window and
// webview commands. It replaces src-tauri's tauri.conf.json window, the
// traffic_lights.rs and set_window_vibrancy commands, and the
// platform/linux_webkit.rs and windows_webview.rs helpers.
//
// Window events go to the page only (Broadcast), never to WebSocket clients:
// Tauri emitted them through the app handle, not the core event sink.
package window

import (
	"context"
	"encoding/json"
	"log"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/core"
)

// Page-only events. Names keep the Tauri ones where the frontend listened to
// a Tauri event (menu-*); the rest replace Tauri window listeners.
const (
	EventCloseRequested   = "window:close-requested"
	EventMaximizedChanged = "window:maximized-changed"
	EventScaleChanged     = "window:scale-changed"
)

// jeanEvent carries every core event, and the window's own, to the page.
// src/lib/native-bridge.ts unwraps it and calls the listeners of `event`.
var jeanEvent = mygo.NewEvent[envelope]("jean:event")

type envelope struct {
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
}

// Broadcast sends one event to the desktop page, as Tauri's app.emit did.
func Broadcast(event string, payload json.RawMessage) {
	if err := jeanEvent.Broadcast(envelope{Event: event, Payload: payload}); err != nil {
		log.Printf("window: broadcast %s: %v", event, err)
	}
}

func broadcastValue(event string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("window: encode %s: %v", event, err)
		return
	}
	Broadcast(event, data)
}

// Options are the main window's options, from src-tauri/tauri.conf.json:
// 1000x700 minimum (Tauri grew its 800x600 default to it), centered, state
// remembered (tauri-plugin-window-state).
//
//   - macOS: overlay title bar with hidden title (traffic lights over the page).
//   - Linux: no decorations; the page draws LinuxWindowControls and MyGo
//     resizes from the window edges.
//   - Windows: native frame, as Tauri's Overlay style is macOS-only.
func Options() mygo.WindowOptions {
	return optionsFor(runtime.GOOS)
}

func optionsFor(goos string) mygo.WindowOptions {
	o := mygo.WindowOptions{
		Title:     "Jean",
		URL:       "/",
		Width:     1000,
		Height:    700,
		MinWidth:  1000,
		MinHeight: 700,
		StateKey:  "main",
	}
	switch goos {
	case "darwin":
		o.TitleBarStyle = mygo.TitleBarHidden
	case "linux":
		o.Frameless = true
	}
	return o
}

// controller holds the state behind the main window's events.
type controller struct {
	emit       func(event string, payload any)
	closeGuard atomic.Bool
	maximized  changeTracker[bool]
	scale      changeTracker[float64]
}

// onClose keeps the window open while the page guards closing and asks the
// page instead, which shows the quit confirmation or calls window_destroy.
func (c *controller) onClose(e *mygo.CloseEvent) {
	if !c.closeGuard.Load() {
		return
	}
	e.PreventDefault()
	c.emit(EventCloseRequested, nil)
}

func (c *controller) maximizedNow(maximized bool) {
	if c.maximized.update(maximized) {
		c.emit(EventMaximizedChanged, map[string]bool{"maximized": maximized})
	}
}

// scaleNow reports the scale of the display the window is on. Tauri's
// onScaleChanged fired when the window moved to a display of another scale.
func (c *controller) scaleNow(scale float64) {
	if scale <= 0 {
		return
	}
	if c.scale.update(scale) {
		c.emit(EventScaleChanged, map[string]float64{"scaleFactor": scale})
	}
}

// changeTracker reports whether a value differs from the last one it saw.
// The first value only records the baseline.
type changeTracker[T comparable] struct {
	mu   sync.Mutex
	last T
	seen bool
}

func (t *changeTracker[T]) update(v T) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	changed := t.seen && t.last != v
	t.last, t.seen = v, true
	return changed
}

var (
	mainWindow atomic.Pointer[mygo.Window]
	mainCtl    atomic.Pointer[controller]
)

// Install wires the main window: close guard, maximize and display-scale
// events, renderer recovery, traffic-light layout, and the saved vibrancy.
// Call it once, from App.WhenReady, with the window from Options.
func Install(rt *core.Runtime, win *mygo.Window) {
	c := &controller{emit: broadcastValue}
	mainWindow.Store(win)
	mainCtl.Store(c)

	win.OnClose(c.onClose)
	stateChanged := func() { c.maximizedNow(win.IsMaximized()) }
	win.OnMaximize(stateChanged)
	win.OnUnmaximize(stateChanged)
	displayChanged := func() { c.scaleNow(mygo.Screen.DisplayMatching(win.Bounds()).ScaleFactor) }
	win.OnResize(func() {
		stateChanged()
		displayChanged()
		reapplyTrafficLights(win)
	})
	win.OnMove(displayChanged)
	mygo.Screen.OnDisplaysChanged(displayChanged)
	stateChanged()
	displayChanged()

	page := win.Page()
	// A reloaded page registers its close guard again; until then the
	// window closes as usual.
	page.OnDidNavigate(func(string) { c.closeGuard.Store(false) })
	page.OnRenderProcessGone(func(reason string) {
		switch processGoneRecovery(reason) {
		case recoveryRelaunch:
			log.Printf("window: web view browser process exited, relaunching Jean")
			mygo.App.Relaunch()
		case recoveryReload:
			log.Printf("window: web content process gone (%s), reloading", reason)
			page.Reload()
		}
	})

	installFileDrop(win)
	go applySavedVibrancy(rt, win)
}

// target is the window a command acts on: the calling page's, else the main one.
func target(ctx context.Context) *mygo.Window {
	if w := mygo.CallerWindow(ctx); w != nil {
		return w
	}
	return mainWindow.Load()
}

// applySavedVibrancy applies the window_vibrancy preference at startup, as
// src-tauri's setup did. The default is off so text stays sharp.
func applySavedVibrancy(rt *core.Runtime, win *mygo.Window) {
	raw, err := core.Dispatch(context.Background(), rt, "load_preferences", nil)
	if err != nil {
		log.Printf("window: load preferences for vibrancy: %v", err)
		return
	}
	var prefs struct {
		WindowVibrancy bool `json:"window_vibrancy"`
	}
	if err := json.Unmarshal(raw, &prefs); err != nil {
		log.Printf("window: decode preferences for vibrancy: %v", err)
		return
	}
	setVibrancy(win, prefs.WindowVibrancy)
}

// setVibrancy puts the sidebar material behind the page on macOS; other
// platforms keep an opaque window, as in Rust.
func setVibrancy(win *mygo.Window, enabled bool) {
	if runtime.GOOS != "darwin" || win == nil {
		return
	}
	if enabled {
		win.SetVibrancy(mygo.VibrancySidebar)
	} else {
		win.SetVibrancy(mygo.VibrancyNone)
	}
}

type recovery int

const (
	recoveryNone recovery = iota
	recoveryReload
	recoveryRelaunch
)

// processGoneRecovery mirrors windows_webview.rs process_failed_recovery
// (issue #575): a dead browser process needs a new Jean, a dead or hung
// renderer a reload.
func processGoneRecovery(reason string) recovery {
	switch reason {
	case "browser-exited":
		return recoveryRelaunch
	case "crashed", "unresponsive", "terminated", "exceeded memory limit":
		return recoveryReload
	}
	return recoveryNone
}
