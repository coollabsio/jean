package copilot

import (
	"encoding/json"
	"errors"
	"sort"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
)

// Copilot MCP servers come from `copilot mcp list --json` (user config,
// workspace .mcp.json / .github/mcp.json, plugins and built-ins) through the
// mcp external cache; Jean reads no Copilot config files.

func init() {
	mcp.RegisterRefresher("copilot", func(rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
		binary := ResolveBinary(rt)
		if !BinaryExists(binary) {
			return nil, errors.New("Copilot CLI not installed")
		}
		out, err := runCLI(binary, worktreePath, modelsTimeout, "mcp", "list", "--json")
		if err != nil {
			return nil, err
		}
		return ParseMCPListJSON(out)
	})
}

// MCPServers lists the Copilot MCP servers for a worktree ("" for none): the
// cached `copilot mcp list --json` result. The caller refreshes the cache.
func MCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	mcp.Append("copilot", worktreePath, &servers)
	return servers
}

// ParseMCPListJSON parses `copilot mcp list --json`:
// {"mcpServers":{"<name>":{"command"|"url","source","enabled"}}}.
func ParseMCPListJSON(data []byte) ([]mcp.ExternalServer, error) {
	var list struct {
		MCPServers map[string]struct {
			Command string `json:"command"`
			URL     string `json:"url"`
			Source  string `json:"source"`
			Enabled *bool  `json:"enabled"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	servers := []mcp.ExternalServer{}
	for name, s := range list.MCPServers {
		target := s.URL
		if target == "" {
			target = s.Command
		}
		scope := s.Source
		if scope == "" {
			scope = "cli"
		}
		server := mcp.ExternalServer{Name: name, Target: target, Scope: scope}
		if s.Enabled != nil && !*s.Enabled {
			disabled := mcp.Disabled
			server.Status = &disabled
		}
		servers = append(servers, server)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	return servers, nil
}
