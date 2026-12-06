// Package mcp holds the MCP server types shared by chat and the CLI packages
// (chat/commands.rs McpServerInfo, McpHealthStatus, McpHealthResult), the
// external-server cache (chat/mcp_external.rs), and MCP sign-in preparation
// (chat/mcp_auth.rs).
//
// Leaf package: it must not import chat backends or CLI packages. They
// install the calls it needs from init(): RegisterRefresher,
// RegisterLoginBinary, SetServerLister.
package mcp

import "encoding/json"

// ServerInfo mirrors McpServerInfo (camelCase JSON).
type ServerInfo struct {
	Name   string          `json:"name"`
	Config json.RawMessage `json:"config"`
	Scope  string          `json:"scope"` // "user", "local", "project"
	// Disabled is true when the config has "disabled": true.
	Disabled bool `json:"disabled"`
	// Backend is the backend the server belongs to ("claude", "codex", ...).
	Backend string `json:"backend"`
}

// HealthStatus mirrors McpHealthStatus (camelCase unit variants).
type HealthStatus string

const (
	Connected           HealthStatus = "connected"
	Authenticated       HealthStatus = "authenticated"
	NeedsAuthentication HealthStatus = "needsAuthentication"
	CouldNotConnect     HealthStatus = "couldNotConnect"
	Disabled            HealthStatus = "disabled"
	Unknown             HealthStatus = "unknown"
)

// HealthResult mirrors McpHealthResult.
type HealthResult struct {
	Statuses map[string]HealthStatus `json:"statuses"`
}
