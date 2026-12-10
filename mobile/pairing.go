package main

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/ui"

	"github.com/coollabsio/jean/internal/core"
)

// Pairing links (`jean://pair?url=…&token=…`) add a machine. They come from
// the QR code in Jean › Settings › Web Access, through the scanner or a deep
// link. The app only passes them on: the page reads the link
// (src/lib/pairing-link.ts) and fills the Machines dialog, where the user
// checks the machine and connects. So a link from someone else cannot connect
// the app by itself.

const (
	pairLinkPrefix = "jean://pair?"
	// pairLinkEvent tells the page that a link waits; it then takes it.
	pairLinkEvent = "mobile:pair-link"

	scanHint      = "Point the camera at the QR code in Jean › Settings › Web Access."
	scanWrongHint = "This QR code is not from Jean. Scan the one in Jean › Settings › Web Access."
)

// pairing keeps the last link until the page takes it: a deep link that
// starts the app comes before the page can listen.
type pairing struct {
	mu   sync.Mutex
	rt   *core.Runtime
	win  *mygo.Window
	link string
}

var pair pairing

func isPairLink(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), pairLinkPrefix)
}

// offer keeps a pairing link for the page. Other text is ignored.
func (p *pairing) offer(link string) bool {
	if !isPairLink(link) {
		return false
	}
	p.mu.Lock()
	p.link = strings.TrimSpace(link)
	rt := p.rt
	p.mu.Unlock()
	if rt != nil {
		_ = rt.Emit(pairLinkEvent, nil)
	}
	return true
}

func (p *pairing) take() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	link := p.link
	p.link = ""
	return link
}

func init() {
	core.Command("take_mobile_pair_link", func(context.Context, *core.Runtime, struct{}) (string, error) {
		return pair.take(), nil
	})
	core.Command("scan_mobile_pair_code", func(ctx context.Context, _ *core.Runtime, _ struct{}) (string, error) {
		return pair.scan(ctx)
	})
}

// scan shows the camera over the page until it sees a pairing code, and
// returns that link: empty when the user closes the camera.
func (p *pairing) scan(ctx context.Context) (string, error) {
	if runtime.GOOS != "ios" && runtime.GOOS != "android" {
		return "", errors.New("QR code scan needs the phone camera")
	}
	p.mu.Lock()
	win := p.win
	p.mu.Unlock()
	if win == nil {
		return "", errors.New("the app window is not open yet")
	}
	result := make(chan string, 1)

	// The view and OnCode run on the main thread, so they share these.
	var cam *camera.Camera
	hint, done := scanHint, false
	scan := mygo.NewWindow(mygo.WindowOptions{
		Title:  "Scan QR code",
		Hidden: true,
		Content: ui.View(func(c *ui.Context) {
			ui.Box(c).Fill().Background(ui.RGB(0, 0, 0)).Children(func() {
				if cam != nil {
					ui.WebView(c, cam).Fill()
				}
				ui.Text(c, hint).Absolute().Left(16).Right(16).Bottom(32).Wrap().
					TextAlign(ui.Center).Padding(10, 14).Radius(12).
					Background(ui.RGBA(0, 0, 0, 0.6)).TextColor(ui.RGB(255, 255, 255))
			})
		}),
	})
	c, err := camera.New(scan, camera.Options{OnCode: func(code camera.Code) {
		if done {
			return
		}
		if !isPairLink(code.Text) {
			hint = scanWrongHint
			scan.Update(func() {})
			return
		}
		done = true
		result <- strings.TrimSpace(code.Text)
		scan.Pop()
	}})
	if err != nil {
		scan.Close()
		return "", err
	}
	scan.OnClosed(func() {
		c.Destroy()
		select {
		case result <- "":
		default:
		}
	})
	scan.Update(func() { cam = c })
	win.Push(scan)
	select {
	case link := <-result:
		return link, nil
	case <-ctx.Done():
		scan.Close()
		return "", ctx.Err()
	}
}
