package muse

import (
	"encoding/json"
	"log"
	"os"
	"sort"

	"github.com/coollabsio/jean/internal/chat/mcp"
)

// GetMCPServers mirrors muse_cli::mcp::get_mcp_servers: the mcp_servers
// object of Muse's settings.json, all user scope. Muse has no project
// config, so worktreePath is unused.
func GetMCPServers(worktreePath string) []mcp.ServerInfo {
	if path := SettingsPath(); path != "" {
		return collectMCP(path, "user")
	}
	return []mcp.ServerInfo{}
}

func collectMCP(path, scope string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	content, err := os.ReadFile(path)
	if err != nil {
		return servers
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(content, &settings); err != nil {
		log.Printf("Failed to parse Muse settings at %s", path)
		return servers
	}
	var configured map[string]json.RawMessage
	if json.Unmarshal(settings["mcp_servers"], &configured) != nil {
		return servers
	}
	names := make([]string, 0, len(configured))
	for name := range configured {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		config := configured[name]
		var flags map[string]any
		_ = json.Unmarshal(config, &flags)
		enabled, isBool := flags["enabled"].(bool)
		servers = append(servers, mcp.ServerInfo{Name: name, Config: config, Scope: scope, Disabled: isBool && !enabled, Backend: "muse"})
	}
	return servers
}
