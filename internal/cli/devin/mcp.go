package devin

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/coollabsio/jean/internal/chat/mcp"
)

// Port of jean-core/src/devin_cli/mcp.rs. Local overrides take priority over
// project and user config.
// https://docs.devin.ai/cli/extensibility/mcp/configuration

// MCPServers lists the Devin MCP servers for a worktree ("" for none).
func MCPServers(worktreePath string) []mcp.ServerInfo {
	userDir, _ := UserConfigDir()
	return discoverMCP(worktreePath, userDir)
}

// UserConfigDir is Devin's user config directory: %APPDATA%\devin on
// Windows, ~/.config/devin elsewhere.
func UserConfigDir() (string, bool) {
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", false
		}
		return filepath.Join(dir, "devin"), true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	return filepath.Join(home, ".config", "devin"), true
}

func discoverMCP(worktree, userDir string) []mcp.ServerInfo {
	type source struct{ path, scope string }
	var sources []source
	if worktree != "" {
		dir := filepath.Join(worktree, ".devin")
		sources = append(sources,
			source{filepath.Join(dir, "mcp_config.local.json"), "local"},
			source{filepath.Join(dir, "config.local.json"), "local"},
			source{filepath.Join(dir, "mcp_config.json"), "project"},
			source{filepath.Join(dir, "config.json"), "project"},
		)
	}
	if userDir != "" {
		sources = append(sources,
			source{filepath.Join(userDir, "mcp_config.json"), "user"},
			source{filepath.Join(userDir, "config.json"), "user"},
		)
	}
	seen := map[string]bool{}
	servers := []mcp.ServerInfo{}
	for _, src := range sources {
		data, err := os.ReadFile(src.path)
		if err != nil {
			continue
		}
		var file struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if json.Unmarshal(data, &file) != nil {
			continue
		}
		// serde_json without preserve_order iterates keys sorted.
		names := make([]string, 0, len(file.MCPServers))
		for name := range file.MCPServers {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			config, ok := normalizeObject(file.MCPServers[name])
			if !ok || seen[name] {
				continue
			}
			seen[name] = true
			disabled, _ := config["disabled"].(bool)
			raw, _ := json.Marshal(config)
			servers = append(servers, mcp.ServerInfo{
				Name:     name,
				Config:   raw,
				Scope:    src.scope,
				Disabled: disabled,
				Backend:  "devin",
			})
		}
	}
	return servers
}

// normalizeObject decodes a JSON object with numbers kept verbatim, so the
// re-encoded config has Rust's sorted keys without changing values.
func normalizeObject(raw json.RawMessage) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if dec.Decode(&obj) != nil || obj == nil {
		return nil, false
	}
	return obj, true
}
