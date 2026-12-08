// Command jean is the Jean desktop app: a MyGo window that loads the React
// frontend and talks to the Go core in-process. `jean --headless` runs the web
// access server only, like cmd/jean-server.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/app"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/logging"

	// Desktop-only commands (RegisterLocal): never linked into jean-server.
	"github.com/coollabsio/jean/internal/desktop"
	_ "github.com/coollabsio/jean/internal/desktop/browser"
	_ "github.com/coollabsio/jean/internal/desktop/sshtunnel"
	"github.com/coollabsio/jean/internal/desktop/window"
)

// Jean is the one service the page calls. Every command goes through the same
// registry as the WebSocket server, so desktop and web access stay identical.
type Jean struct{ rt *core.Runtime }

// Invoke runs a core command for the desktop window.
func (j *Jean) Invoke(ctx context.Context, command string, args json.RawMessage) (json.RawMessage, error) {
	return core.Dispatch(core.WithLocal(core.WithClient(ctx, "native")), j.rt, command, args)
}

func main() {
	if slices.Contains(os.Args[1:], "--list-commands") {
		// Every command this binary links, desktop-only ones included.
		fmt.Println(strings.Join(core.Commands(), "\n"))
		return
	}
	if handled, err := core.RunHostMode(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if app.HandleInfoFlags(os.Args[1:]) {
		return
	}
	if os.Getenv("MYGO_GENERATE") != "" {
		// `mygo build` and `mygo generate` run the app once to write the
		// TypeScript client. Only the bindings matter: never start the
		// server, the start hooks or anything that touches the data dir.
		mygo.Bind(&Jean{})
		mygo.BindWindowControls()
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}
	// JEAN_HEADLESS also selects server mode.
	cli, err := app.ParseCLIArgs(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if cli.Headless {
		if err := app.RunHeadless(cli); err != nil {
			fmt.Fprintf(os.Stderr, "Jean server failed: %v\n", err)
			os.Exit(1)
		}
		return
	}
	window.ApplyLinuxWebKitEnv()
	window.ApplyWindowsWebView2Env()
	window.MigrateLinuxWebKitData()
	app.Init()
	rt, err := core.RuntimeFromEnvironment()
	if err != nil {
		log.Fatal(err)
	}
	if err := logging.ToFile(rt.LogDir); err != nil {
		log.Printf("Logging to stderr only: %v", err)
	}
	mygo.Bind(&Jean{rt: rt})
	mygo.BindWindowControls()
	// Core events reach the page through the same channel as the window's.
	rt.Subscribe(window.Broadcast)
	window.InstallMenu()
	if err := window.HandlePageScheme(); err != nil {
		log.Fatal(err)
	}
	if err := window.HandleAssetScheme(rt); err != nil {
		log.Fatal(err)
	}

	core.RunStartHooks(rt)
	go desktop.AutoStartWebAccess(rt)
	// A quit waits, with the window hidden, while it would kill a session.
	window.GuardQuit(registry.HasNonsurvivableRunningSessions)
	mygo.App.OnQuit(func() { core.RunStopHooks(rt) })
	mygo.App.WhenReady(func() {
		// Once, before MyGo restores the window: the size and position the
		// Tauri app saved.
		window.MigrateWindowState()
		window.Install(rt, mygo.NewWindow(window.Options()))
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
