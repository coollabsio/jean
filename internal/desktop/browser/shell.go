package browser

import (
	"context"
	"encoding/json"
	"math"
)

// shell opens browser pages in the desktop app. shell_mygo.go implements it
// with MyGo; tests replace it with a fake.
type shell interface {
	// open creates a hidden page for url over region b of the window whose
	// page made the call (ctx). ev receives what the page does.
	open(ctx context.Context, url string, b Bounds, ev pageEvents) (page, error)
}

// page is one browser tab's web page.
type page interface {
	navigate(url string) error
	back()
	forward()
	reload()
	stop()
	setBounds(b Bounds)
	setVisible(visible bool)
	focus()
	url() string
	// eval runs JavaScript and returns its result as JSON, with promises
	// awaited. It fails when the page navigates away before it answers.
	eval(ctx context.Context, js string) (json.RawMessage, error)
	close()
}

// pageEvents are the callbacks a page reports through. They may run on the
// UI thread, so they must not block on the page.
type pageEvents struct {
	loading   func(url string)
	loaded    func(url string)
	title     func(title string)
	newWindow func(rawURL string)
	// closed runs when the page's window closed without browser_close: its
	// parent closed, or the page called window.close().
	closed func()
}

// screenRect is a rectangle in screen DIPs.
type screenRect struct{ X, Y, Width, Height int }

// toScreen places b, in CSS pixels of a page zoomed by zoom whose page area
// starts at (originX, originY) on screen, in screen DIPs.
func toScreen(originX, originY int, zoom float64, b Bounds) screenRect {
	if zoom <= 0 {
		zoom = 1
	}
	px := func(v float64) int { return int(math.Round(v * zoom)) }
	return screenRect{
		X:      originX + px(b.X),
		Y:      originY + px(b.Y),
		Width:  max(px(b.Width), 1),
		Height: max(px(b.Height), 1),
	}
}
