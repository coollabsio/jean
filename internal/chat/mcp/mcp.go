// Package mcp holds the MCP server types shared by chat and the CLI packages
// (server info and health status), the external-server cache, and MCP
// sign-in preparation.
//
// Leaf package: it must not import chat backends or CLI packages. They
// install the calls it needs from init(): RegisterRefresher,
// RegisterLoginBinary, SetServerLister.
package mcp

import "encoding/json"

// ServerInfo describes one MCP server (camelCase JSON).
type ServerInfo struct {
	Name   string          `json:"name"`
	Config json.RawMessage `json:"config"`
	Scope  string          `json:"scope"` // "user", "local", "project"
	// Disabled is true when the config has "disabled": true.
	Disabled bool `json:"disabled"`
	// Backend is the backend the server belongs to ("claude", "codex", ...).
	Backend string `json:"backend"`
}

// HealthStatus is an MCP server's health (camelCase values).
type HealthStatus string

const (
	Connected           HealthStatus = "connected"
	Authenticated       HealthStatus = "authenticated"
	NeedsAuthentication HealthStatus = "needsAuthentication"
	CouldNotConnect     HealthStatus = "couldNotConnect"
	Disabled            HealthStatus = "disabled"
	Unknown             HealthStatus = "unknown"
)

// HealthResult is the health of each MCP server.
type HealthResult struct {
	Statuses map[string]HealthStatus `json:"statuses"`
}
