package antigravity

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"

	"github.com/coollabsio/jean/internal/chat/mcp"
)

// GetMCPServers mirrors antigravity_cli::mcp::get_mcp_servers: the workspace
// profile (<worktree>/.agents/mcp_config.json), the user profile
// (~/.gemini/config/mcp_config.json), then each installed plugin's profile
// (~/.gemini/config/plugins/<plugin>/mcp_config.json). The first definition
// of a name wins. worktreePath "" skips the workspace profile.
func GetMCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	seen := map[string]bool{}
	if worktreePath != "" {
		collectMCP(filepath.Join(worktreePath, ".agents", "mcp_config.json"), "project", &servers, seen)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return servers
	}
	config := filepath.Join(home, ".gemini", "config")
	collectMCP(filepath.Join(config, "mcp_config.json"), "user", &servers, seen)
	entries, _ := os.ReadDir(filepath.Join(config, "plugins"))
	pluginDirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		pluginDirs = append(pluginDirs, filepath.Join(config, "plugins", entry.Name()))
	}
	sort.Strings(pluginDirs)
	for _, dir := range pluginDirs {
		collectMCP(filepath.Join(dir, "mcp_config.json"), "plugin", &servers, seen)
	}
	return servers
}

func collectMCP(path, scope string, servers *[]mcp.ServerInfo, seen map[string]bool) {
	content, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var file struct {
		MCPServers json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(content, &file); err != nil {
		log.Printf("Failed to parse Antigravity MCP config at %s", path)
		return
	}
	var configured map[string]json.RawMessage
	if json.Unmarshal(file.MCPServers, &configured) != nil || configured == nil {
		return
	}
	names := make([]string, 0, len(configured))
	for name := range configured {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		config := configured[name]
		var flags struct {
			Disabled any `json:"disabled"`
		}
		_ = json.Unmarshal(config, &flags)
		disabled, _ := flags.Disabled.(bool)
		*servers = append(*servers, mcp.ServerInfo{Name: name, Config: config, Scope: scope, Disabled: disabled, Backend: "antigravity"})
	}
}
