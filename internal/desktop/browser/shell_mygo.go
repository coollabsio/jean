package browser

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
)

// mygoShell shows each tab's page in a frameless child window kept over the
// tab's placeholder. MyGo places web views (Window.NewWebView) only in
// windows of native UI, not over a page such as Jean's main window, so a
// child window is the closest it has to Tauri's child webviews. It follows
// the main window as it moves; under Wayland, whose compositor places
// windows itself, it cannot.
type mygoShell struct{}

func (mygoShell) open(ctx context.Context, rawURL string, b Bounds, ev pageEvents) (page, error) {
	parent := mygo.CallerWindow(ctx)
	if parent == nil || parent.Page() == nil {
		return nil, errors.New("main window not found")
	}
	p := &mygoPage{parent: parent, css: b}
	r := p.screen()
	p.win = mygo.NewWindow(mygo.WindowOptions{
		Parent:            parent,
		Hidden:            true,
		Frameless:         true,
		SkipTaskbar:       true,
		DisableShadow:     true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Position:          &mygo.Point{X: r.X, Y: r.Y},
		Width:             r.Width,
		Height:            r.Height,
		UseContentSize:    true,
		// Any site loads here: it calls no Go method, hears no Jean event,
		// and opens no window of its own.
		Page: mygo.PageOptions{Untrusted: true},
	})
	pg := p.win.Page()
	pg.OnDidNavigate(ev.loading)
	pg.OnDidFinishLoad(func() {
		ev.loaded(pg.URL())
		// MyGo reports no empty title; a page without one clears the last.
		go func() {
			if raw, err := p.evalTimeout("document.title || ''"); err == nil {
				var title string
				if json.Unmarshal(raw, &title) == nil {
					ev.title(title)
				}
			}
		}()
	})
	pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) { ev.title(e.Title) })
	// An untrusted page with no listener stays on its origin.
	pg.OnWillNavigate(func(*mygo.NavigateEvent) {})
	pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		ev.newWindow(req.URL)
		return nil
	})
	offMove := parent.OnMove(p.place)
	offResize := parent.OnResize(p.place)
	p.win.OnClosed(func() {
		offMove()
		offResize()
		if !p.closing.Load() {
			ev.closed()
		}
	})
	if err := pg.LoadURL(rawURL); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

type mygoPage struct {
	parent  *mygo.Window
	win     *mygo.Window
	closing atomic.Bool

	mu  sync.Mutex
	css Bounds
}

// screen is where the page goes on screen.
func (p *mygoPage) screen() screenRect {
	p.mu.Lock()
	b := p.css
	p.mu.Unlock()
	c := p.parent.ContentBounds()
	return toScreen(c.X, c.Y, p.parent.Page().ZoomFactor(), b)
}

func (p *mygoPage) place() { p.win.SetContentBounds(mygo.Rectangle(p.screen())) }

func (p *mygoPage) navigate(u string) error { return p.win.Page().LoadURL(u) }
func (p *mygoPage) back()                   { p.win.Page().GoBack() }
func (p *mygoPage) forward()                { p.win.Page().GoForward() }
func (p *mygoPage) reload()                 { p.win.Page().Reload() }
func (p *mygoPage) stop()                   { p.win.Page().Stop() }
func (p *mygoPage) focus()                  { p.win.Focus() }
func (p *mygoPage) url() string             { return p.win.Page().URL() }

func (p *mygoPage) setBounds(b Bounds) {
	p.mu.Lock()
	p.css = b
	p.mu.Unlock()
	p.place()
}

// setVisible shows the page without taking the keyboard from Jean, as
// Tauri's webview.show() did.
func (p *mygoPage) setVisible(visible bool) {
	if visible {
		p.win.ShowInactive()
	} else {
		p.win.Hide()
	}
}

func (p *mygoPage) eval(ctx context.Context, js string) (json.RawMessage, error) {
	v, err := p.win.Page().EvalContext(ctx, js)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func (p *mygoPage) evalTimeout(js string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.eval(ctx, js)
}

func (p *mygoPage) close() {
	p.closing.Store(true)
	p.win.Close()
}
