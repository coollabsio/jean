package claude

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func init() {
	mcp.RegisterRefresher("claude", func(rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
		out, err := RunMCPList(rt, worktreePath)
		if err != nil {
			return nil, err
		}
		return ParseExternalServers(out), nil
	})
	mcp.RegisterLoginBinary("claude", func(rt *core.Runtime) (string, error) { return ResolveBinary(rt), nil })
}

// RunMCPList runs `claude mcp list` in worktreePath ("" for the current
// directory). The CLI also health-checks each server.
func RunMCPList(rt *core.Runtime, worktreePath string) (string, error) {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
		return "", fmt.Errorf("Claude CLI not installed")
	}
	cmd := platform.CLICommand(binary, worktreePath, "mcp", "list")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if !isExitError(err) {
			return "", fmt.Errorf("Failed to run claude mcp list: %v", err)
		}
		return "", fmt.Errorf("claude mcp list failed: %s", strings.ToValidUTF8(stderr.String(), "�"))
	}
	return strings.ToValidUTF8(stdout.String(), "�"), nil
}

// ParseExternalServers picks claude.ai connectors and plugin servers out of
// `claude mcp list` output (`name: target [(Type)] - Status`). Config-file
// servers are skipped: the list covers one directory only.
func ParseExternalServers(listOutput string) []mcp.ExternalServer {
	var servers []mcp.ExternalServer
	for _, line := range strings.Split(listOutput, "\n") {
		name, rest, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok {
			continue
		}
		var scope string
		switch {
		case strings.HasPrefix(name, "claude.ai "):
			scope = "claude.ai"
		case strings.HasPrefix(name, "plugin:"):
			scope = "plugin"
		default:
			continue
		}
		target := rest
		if i := strings.LastIndex(rest, " - "); i >= 0 {
			target = rest[:i]
		}
		servers = append(servers, mcp.ExternalServer{Name: name, Target: strings.TrimSpace(target), Scope: scope})
	}
	return servers
}

// MCPServers lists Claude MCP servers for worktreePath ("" for none), with
// precedence local (~/.claude.json projects[path]) > project
// (<path>/.mcp.json) > user (~/.claude.json), then cached claude.ai and
// plugin servers. Names and configs come out in sorted key order, as the
// Rust serde_json maps did.
func MCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	seen := map[string]bool{}
	add := func(mcpServers json.RawMessage, scope string) {
		var configs map[string]json.RawMessage
		if json.Unmarshal(mcpServers, &configs) != nil {
			return
		}
		for _, name := range sortedKeys(configs) {
			if seen[name] {
				continue
			}
			seen[name] = true
			var flags struct {
				Disabled any `json:"disabled"`
			}
			_ = json.Unmarshal(configs[name], &flags)
			servers = append(servers, mcp.ServerInfo{
				Name:     name,
				Config:   canonicalJSON(configs[name]),
				Scope:    scope,
				Disabled: flags.Disabled == true,
				Backend:  "claude",
			})
		}
	}

	var claudeJSON struct {
		MCPServers json.RawMessage `json:"mcpServers"`
		Projects   json.RawMessage `json:"projects"`
	}
	haveClaudeJSON := false
	if home, err := os.UserHomeDir(); err == nil {
		if data, err := os.ReadFile(filepath.Join(home, ".claude.json")); err == nil {
			haveClaudeJSON = json.Unmarshal(data, &claudeJSON) == nil
		}
	}

	if haveClaudeJSON && worktreePath != "" {
		var projects map[string]json.RawMessage
		if json.Unmarshal(claudeJSON.Projects, &projects) == nil {
			want := strings.TrimRight(worktreePath, "/")
			for _, key := range sortedKeys(projects) {
				if strings.TrimRight(key, "/") != want {
					continue
				}
				var project struct {
					MCPServers json.RawMessage `json:"mcpServers"`
				}
				if json.Unmarshal(projects[key], &project) == nil {
					add(project.MCPServers, "local")
				}
			}
		}
	}

	if worktreePath != "" {
		if data, err := os.ReadFile(filepath.Join(worktreePath, ".mcp.json")); err == nil {
			var project struct {
				MCPServers json.RawMessage `json:"mcpServers"`
			}
			if json.Unmarshal(data, &project) == nil {
				add(project.MCPServers, "project")
			}
		}
	}

	if haveClaudeJSON {
		add(claudeJSON.MCPServers, "user")
	}

	mcp.Append("claude", worktreePath, &servers)
	return servers
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// canonicalJSON re-encodes raw with sorted object keys and the original
// number literals, matching serde_json::Value without preserve_order.
func canonicalJSON(raw json.RawMessage) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return raw
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return raw
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}
