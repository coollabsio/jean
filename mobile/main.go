// Command mobile is Jean's app for phones. It shows the same page as the
// desktop app, with every machine on it, but it has no local machine: phones
// cannot run git or the agent CLIs. Every machine is a remote Jean server
// (`jean --headless` or `jean-server`) that the page reaches over WebSocket.
//
// The app bundles Jean's frontend and answers the page's local commands with
// a phone core: Jean's command registry with the preferences module only
// (preferences, UI state, client id) and the pairing commands (pairing.go).
// See docs/developer/mobile-app.md.
package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"runtime"
	"strings"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/core"
	_ "github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/mobile/androidweb"
)

// Jean is the service the page calls, as in the desktop app (cmd/jean).
type Jean struct{ rt *core.Runtime }

// Invoke runs a command of the phone core.
func (j *Jean) Invoke(ctx context.Context, command string, args json.RawMessage) (json.RawMessage, error) {
	out, err := core.Dispatch(core.WithLocal(core.WithClient(ctx, "native")), j.rt, command, args)
	if err != nil && strings.HasPrefix(err.Error(), "Unknown command") {
		log.Printf("jean-mobile: the phone has no local machine for %s", command)
	}
	return out, err
}

type envelope struct {
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
}

// jeanEvent carries the phone core's events to the page, as on the desktop.
var jeanEvent = mygo.NewEvent[envelope]("jean:event")

func main() {
	if os.Getenv("MYGO_GENERATE") != "" {
		// `mygo build` runs the app once to write the bindings: touch no data.
		mygo.Bind(&Jean{})
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		log.Fatal(err)
	}
	rt, err := core.NewRuntime(dir, dir)
	if err != nil {
		log.Fatal(err)
	}
	mygo.Bind(&Jean{rt: rt})
	pair.mu.Lock()
	pair.rt = rt
	pair.mu.Unlock()
	// Before Run, to also get the link that starts the app.
	mygo.App.OnOpenURL(func(u string) { pair.offer(u) })
	watchPushToken(rt)
	watchPushOpened(rt)
	rt.Subscribe(func(event string, payload json.RawMessage) {
		if err := jeanEvent.Broadcast(envelope{Event: event, Payload: payload}); err != nil {
			log.Printf("jean-mobile: broadcast %s: %v", event, err)
		}
	})
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title: "Jean",
			URL:   "/",
			// Phones fill the screen; on desktops, where the app is tested,
			// this is a phone's size.
			Width:  390,
			Height: 844,
			// The launch screen's colour (mygo.json), so the web view shows no
			// white between the launch screen and the page's loader.
			BackgroundColor: "#0a0a0a",
			// The frontend's sign that it runs in the phone app, which has no
			// local machine (src/lib/mobile-shell.ts).
			Page: mygo.PageOptions{UserAgentSuffix: "JeanMobile/" + mygo.App.Version()},
		})
		pair.mu.Lock()
		pair.win = win
		pair.mu.Unlock()
		// iOS can stop the web content process to free memory in the background.
		// Android needs a new WebView after process loss.
		if runtime.GOOS == "ios" {
			page := win.Page()
			page.OnRenderProcessGone(func(reason string) {
				log.Printf("jean-mobile: web content process gone (%s), reloading", reason)
				page.Reload()
			})
		}
		// Android only: other systems lack the module (ErrUnsupported).
		if policy, err := androidweb.NewWebPolicy(); err == nil {
			if err := policy.AllowHTTP(win); err != nil {
				log.Printf("jean-mobile: http:// servers stay blocked: %v", err)
			}
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
