package kimi

import (
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/coollabsio/jean/internal/chat/mcp"
)

// Port of jean-core/src/kimi_cli/mcp.rs: Kimi Code MCP discovery reads the
// project .kimi-code/mcp.json before the user ~/.kimi-code/mcp.json; the
// first definition of a name wins.

// GetMCPServers lists the MCP servers Kimi Code loads for worktreePath (""
// for none).
func GetMCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	seen := map[string]bool{}
	if worktreePath != "" {
		collect(filepath.Join(worktreePath, ".kimi-code", "mcp.json"), "project", &servers, seen)
	}
	if home, err := os.UserHomeDir(); err == nil {
		collect(filepath.Join(home, ".kimi-code", "mcp.json"), "user", &servers, seen)
	}
	return servers
}

func collect(path, scope string, servers *[]mcp.ServerInfo, seen map[string]bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	value, err := decodeJSON(data)
	if err != nil {
		log.Printf("Failed to parse Kimi MCP config at %s", path)
		return
	}
	configuredValue, _ := lookup(value, "mcpServers")
	configured, ok := configuredValue.(map[string]any)
	if !ok {
		return
	}
	names := make([]string, 0, len(configured))
	for name := range configured {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		config := configured[name]
		disabledValue, _ := lookup(config, "disabled")
		disabled, _ := disabledValue.(bool)
		*servers = append(*servers, mcp.ServerInfo{
			Name:     name,
			Config:   compactJSON(config),
			Scope:    scope,
			Disabled: disabled,
			Backend:  "kimi",
		})
	}
}
