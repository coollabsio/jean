package kiro

import (
	"errors"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Kiro MCP servers come from `kiro-cli mcp list` through the mcp external
// cache; Jean reads no Kiro config files.

const mcpListTimeout = modelsTimeout

func init() {
	mcp.RegisterRefresher("kiro", func(rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
		out, err := runMCPList(rt, worktreePath)
		if err != nil {
			return nil, err
		}
		return ParseMCPListOutput(out), nil
	})
}

// MCPServers lists the Kiro MCP servers for a worktree ("" for none): the
// cached `kiro-cli mcp list` result. The caller refreshes the cache.
func MCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	mcp.Append("kiro", worktreePath, &servers)
	return servers
}

// runMCPList runs `kiro-cli mcp list` in worktreePath ("" for the current
// directory) and returns stdout.
func runMCPList(rt *core.Runtime, worktreePath string) (string, error) {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return "", errors.New("Kiro CLI not installed")
	}
	out, err := runWithTimeout(platform.CLICommand(binary, worktreePath, "mcp", "list"), mcpListTimeout)
	if err != nil {
		return "", fmt.Errorf("Failed to run kiro-cli mcp list: %v", err)
	}
	if out == nil {
		return "", errors.New("kiro-cli mcp list timed out")
	}
	if !out.success {
		return "", fmt.Errorf("kiro-cli mcp list failed: %s", strings.TrimSpace(stripANSI(string(out.stderr))))
	}
	return string(out.stdout), nil
}

// ParseMCPListOutput parses the `kiro-cli mcp list` table: one server per
// row, a name then its transport or command. Header and box-drawing rows are
// skipped.
func ParseMCPListOutput(output string) []mcp.ExternalServer {
	servers := []mcp.ExternalServer{}
	for _, line := range strings.Split(stripANSI(output), "\n") {
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "┌") || strings.HasPrefix(text, "└") || strings.HasPrefix(text, "│") {
			continue
		}
		name, rest := text, ""
		if i := strings.IndexAny(text, " \t"); i >= 0 {
			name, rest = text[:i], text[i+1:]
		}
		switch name {
		case "", "Name", "MCP", "Server":
			continue
		}
		name = strings.TrimSpace(strings.Trim(name, "●└│"))
		if name == "" {
			continue
		}
		servers = append(servers, mcp.ExternalServer{Name: name, Target: strings.TrimSpace(rest), Scope: "cli"})
	}
	return servers
}
