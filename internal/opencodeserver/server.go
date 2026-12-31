package opencodeserver

import (
	"context"
	"fmt"
	"net/http"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
)

// API is the HTTP API generation of an OpenCode server. OpenCode 2.x replaced
// the 1.x API (bare paths) with a new API under /api/*.
type API int

const (
	APIV1 API = iota + 1
	APIV2
)

func (a API) String() string {
	switch a {
	case APIV1:
		return "1.x"
	case APIV2:
		return "2.x"
	}
	return fmt.Sprintf("API(%d)", int(a))
}

// Username is the HTTP Basic user of a 2.x server.
const Username = "opencode"

// Server is a running OpenCode server that Jean can talk to.
type Server struct {
	URL string
	API API
	// Password is the HTTP Basic password of a 2.x server, "" for none.
	Password string
}

// Authorize adds the credentials a 2.x server requires on every /api call.
// A 1.x server takes none.
func (s Server) Authorize(req *http.Request) {
	if s.API == APIV2 {
		req.SetBasicAuth(Username, s.Password)
	}
}

// String keeps the password out of logs.
func (s Server) String() string {
	password := "none"
	if s.Password != "" {
		password = "<redacted>"
	}
	return fmt.Sprintf("OpenCodeServer{url: %s, api: %s, password: %s}", s.URL, s.API, password)
}

// Status is the JSON payload of start_opencode_server and
// get_opencode_server_status.
type Status struct {
	Running  bool    `json:"running"`
	URL      *string `json:"url"`
	Port     *int    `json:"port"`
	Hostname *string `json:"hostname"`
	Managed  bool    `json:"managed"`
}

// servers is the process-wide manager. Tests swap it.
var servers = newManager()

// Acquire takes a reference on the shared server and starts it when needed.
// Pair every successful Acquire with a Release.
func Acquire(rt *core.Runtime) (Server, error) { return servers.acquire(rt) }

// Release gives back a reference from Acquire. When it was the last one, the
// server stops after the idle grace period, or at once when the
// keep_ai_servers_warm preference is off.
func Release(rt *core.Runtime) { servers.release(rt) }

// Current returns the running server without taking a reference.
func Current() (Server, bool) { return servers.current() }

func init() {
	core.Command("start_opencode_server", func(_ context.Context, rt *core.Runtime, _ struct{}) (Status, error) {
		m := servers
		server, err := m.ensureRunning(rt)
		if err != nil {
			return Status{}, err
		}
		port, hostname := m.port, m.hostname
		return Status{Running: true, URL: &server.URL, Port: &port, Hostname: &hostname, Managed: true}, nil
	})
	core.Command("stop_opencode_server", func(_ context.Context, _ *core.Runtime, _ struct{}) (any, error) {
		servers.stop()
		return nil, nil
	})
	core.Command("get_opencode_server_status", func(_ context.Context, _ *core.Runtime, _ struct{}) (Status, error) {
		return servers.status(), nil
	})
	core.Command("get_opencode_usage", func(ctx context.Context, rt *core.Runtime, _ struct{}) (*GoUsage, error) {
		return servers.cachedGoUsage(ctx, rt)
	})

	// The orphan cleanup runs off the startup path.
	core.OnStart(func(rt *core.Runtime) { go servers.cleanupOrphaned(rt) })
	core.OnStop(func(rt *core.Runtime) {
		// Keep the server while a chat runs (see the package doc).
		if len(registry.RunningSessions()) > 0 {
			return
		}
		servers.shutdown(rt)
	})
}
