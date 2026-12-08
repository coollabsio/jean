package desktop

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/server"
)

// Web Access hosted by the desktop app: start_http_server and stop_http_server.

// ServerStatus is the status of the Web Access server.
type ServerStatus = server.Status

type portArgs struct {
	Port *uint16 `json:"port"`
}

// httpMu serializes start and stop. The running server itself is
// server.Current(), shared with get_http_server_status.
var httpMu sync.Mutex

func init() {
	core.Command("start_http_server", func(ctx context.Context, rt *core.Runtime, a portArgs) (ServerStatus, error) {
		if !core.IsLocal(ctx) {
			// A WebSocket client is talking to the running server already.
			return server.CurrentStatus(), nil
		}
		return startHTTPServer(ctx, rt, a.Port)
	})
	desktopCommand("stop_http_server", "Cannot stop HTTP server from a WebSocket connection",
		func(context.Context, *core.Runtime, struct{}) (any, error) {
			return nil, stopHTTPServer()
		})
}

// AutoStartWebAccess starts Web Access at desktop launch when the
// http_server_auto_start preference is on. A failure is only logged. The
// headless server starts its own server and must not call it.
func AutoStartWebAccess(rt *core.Runtime) {
	prefs, err := preferences.Load(rt)
	if err != nil {
		log.Printf("Failed to load preferences for HTTP server auto-start: %v", err)
		return
	}
	if !prefs.HTTPServerAutoStart {
		return
	}
	if _, err := startHTTPServer(context.Background(), rt, nil); err != nil {
		log.Printf("Failed to auto-start HTTP server: %v", err)
	}
}

func startHTTPServer(ctx context.Context, rt *core.Runtime, port *uint16) (ServerStatus, error) {
	// Desktop-hosted Web Access can open local Finder/editor/terminal for clients.
	platform.SetAllowNativeOpen(true)

	prefs, err := preferences.Load(rt)
	if err != nil {
		return ServerStatus{}, err
	}
	actualPort := prefs.HTTPServerPort
	if port != nil {
		actualPort = *port
	}
	token := ""
	if prefs.HTTPServerToken != nil {
		token = *prefs.HTTPServerToken
	}
	if token == "" {
		token = server.GenerateToken()
		prefs.HTTPServerToken = &token
		if err := preferences.Save(ctx, rt, prefs); err != nil {
			return ServerStatus{}, err
		}
	}

	httpMu.Lock()
	defer httpMu.Unlock()
	if server.Current() != nil {
		return ServerStatus{}, errors.New("HTTP server is already running")
	}
	bindHost := preferences.ResolveHTTPBindHost(prefs)
	srv, err := server.Start(rt, server.Config{
		Host:          bindHost,
		Port:          int(actualPort),
		Token:         token,
		TokenRequired: prefs.HTTPServerTokenRequired,
		AppVersion:    native.Version(),
	})
	if err != nil {
		return ServerStatus{}, err
	}
	status := srv.Status()
	log.Printf("HTTP server started: %s (bind_host: %s, localhost_only: %t)", *status.URL, bindHost, *status.LocalhostOnly)
	return status, nil
}

func stopHTTPServer() error {
	httpMu.Lock()
	defer httpMu.Unlock()
	srv := server.Current()
	if srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("HTTP server shutdown: %v", err)
	}
	log.Print("HTTP server stopped")
	return nil
}
