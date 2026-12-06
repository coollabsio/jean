package mcpserver

import (
	"context"
	"log"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/preferences"
)

func init() {
	core.RegisterHostMode(StdioArg, RunStdioServer)
	jeanmcp.SetSocketStatus(SocketStatus)
	core.OnStart(startup)
	core.OnStop(func(*core.Runtime) { stopSocket() })
	// Rust: schedule_jean_mcp_socket_sync after every save_preferences. It
	// reloads from disk so that the newest save wins.
	preferences.OnAfterSave(func(_ context.Context, rt *core.Runtime, _ preferences.AppPreferences) {
		go func() {
			prefs, err := preferences.Load(rt)
			if err != nil {
				log.Printf("Failed to load preferences for Jean MCP socket sync: %v", err)
				return
			}
			if err := SyncSocket(rt, prefs); err != nil {
				log.Printf("Failed to sync Jean MCP proxy socket: %v", err)
			}
		}()
	})
}

// startup is the Jean MCP part of Rust's start_runtime_services: start the
// socket, then (off the startup path) write the Jean MCP entries into the
// CLI configs and repair agent-browser. Those two rewrite the same CLI config
// files, so they run one after the other in one goroutine.
func startup(rt *core.Runtime) {
	prefs, err := preferences.Load(rt)
	if err != nil {
		log.Printf("Failed to load preferences for Jean MCP: %v", err)
		prefs = preferences.Default()
	}
	if err := SyncSocket(rt, prefs); err != nil {
		log.Printf("Failed to start Jean MCP proxy socket: %v", err)
	}
	go func() {
		if _, err := jeanmcp.InstallJeanMCPConfig(context.Background(), rt, nil, nil); err != nil {
			log.Printf("Failed to activate required Jean MCP configs: %v", err)
		}
		agentbrowser.Startup(rt, prefs.AgentBrowserEnabled)
	}()
}
