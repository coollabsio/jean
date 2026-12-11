package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/cli/antigravity"
	"github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/cli/codex"
	copilotcli "github.com/coollabsio/jean/internal/cli/copilot"
	"github.com/coollabsio/jean/internal/cli/cursor"
	"github.com/coollabsio/jean/internal/cli/devin"
	"github.com/coollabsio/jean/internal/cli/grok"
	"github.com/coollabsio/jean/internal/cli/kimi"
	"github.com/coollabsio/jean/internal/cli/kiro"
	"github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/cli/opencode"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// MCP server discovery and health. backend "" and unknown names are Claude;
// worktreePath "" means none.

// GetMCPServers lists a backend's configured MCP servers plus the cached
// servers only its CLI knows (connectors, plugins, apps). The cache is
// refreshed in the background when stale.
func GetMCPServers(_ context.Context, rt *core.Runtime, backend, worktreePath string) []mcp.ServerInfo {
	var servers []mcp.ServerInfo
	switch backend {
	case "codex":
		servers = codex.MCPServers(worktreePath)
	case "opencode":
		servers = opencode.GetMCPServers(worktreePath)
	case "cursor":
		servers = cursor.GetMCPServers(worktreePath)
	case "kimi":
		servers = kimi.GetMCPServers(worktreePath)
	case "devin":
		servers = devin.MCPServers(worktreePath)
	case "kiro":
		servers = kiro.MCPServers(worktreePath)
	case "copilot":
		servers = copilotcli.MCPServers(worktreePath)
	case "antigravity":
		servers = antigravity.GetMCPServers(worktreePath)
	case "muse":
		servers = muse.GetMCPServers(worktreePath)
	case "grok":
		servers = grok.GetMCPServers(worktreePath)
	default:
		servers = claude.MCPServers(worktreePath)
	}
	refreshBackend := backend
	if refreshBackend == "" {
		refreshBackend = "claude"
	}
	mcp.RefreshIfStale(rt, refreshBackend, worktreePath)
	if servers == nil {
		servers = []mcp.ServerInfo{}
	}
	return servers
}

// CheckMCPHealth reports each MCP server's health from the backend CLI
// (`claude mcp list`, `codex mcp list --json` plus the app-server,
// `opencode mcp list`, `cursor-agent mcp list`, `grok mcp doctor --json`).
// Backends without a health command report configured servers as unknown
// or disabled.
func CheckMCPHealth(ctx context.Context, rt *core.Runtime, backend, worktreePath string) (mcp.HealthResult, error) {
	var statuses map[string]mcp.HealthStatus
	var err error
	switch backend {
	case "codex":
		statuses, err = codexMCPHealth(ctx, rt, worktreePath)
	case "opencode":
		statuses, err = opencodeMCPHealth(rt, worktreePath)
	case "cursor":
		statuses, err = cursor.CheckMCPHealth(rt, worktreePath)
	case "devin":
		statuses = configuredStatuses(devin.MCPServers(worktreePath), true)
	case "kiro":
		statuses = configuredStatuses(kiro.MCPServers(worktreePath), true)
	case "copilot":
		statuses = configuredStatuses(copilotcli.MCPServers(worktreePath), true)
	case "kimi":
		statuses = configuredStatuses(kimi.GetMCPServers(worktreePath), false)
	case "antigravity":
		statuses = configuredStatuses(antigravity.GetMCPServers(worktreePath), true)
	case "muse":
		statuses = configuredStatuses(muse.GetMCPServers(worktreePath), true)
	case "grok":
		statuses, err = grok.CheckMCPHealth(rt, worktreePath)
	default:
		statuses, err = claudeMCPHealth(rt, worktreePath)
	}
	if err != nil {
		return mcp.HealthResult{}, err
	}
	if statuses == nil {
		statuses = map[string]mcp.HealthStatus{}
	}
	return mcp.HealthResult{Statuses: statuses}, nil
}

// configuredStatuses: Unknown for each configured server, or Disabled when
// honorDisabled and the config disables it.
func configuredStatuses(servers []mcp.ServerInfo, honorDisabled bool) map[string]mcp.HealthStatus {
	statuses := map[string]mcp.HealthStatus{}
	for _, s := range servers {
		if honorDisabled && s.Disabled {
			statuses[s.Name] = mcp.Disabled
		} else {
			statuses[s.Name] = mcp.Unknown
		}
	}
	return statuses
}

func claudeMCPHealth(rt *core.Runtime, worktreePath string) (map[string]mcp.HealthStatus, error) {
	stdout, err := claude.RunMCPList(rt, worktreePath)
	if err != nil {
		return nil, err
	}
	// The same output lists claude.ai connectors and plugin servers.
	mcp.Store(rt, "claude", worktreePath, claude.ParseExternalServers(stdout))
	return parseMCPListOutput(stdout), nil
}

func opencodeMCPHealth(rt *core.Runtime, worktreePath string) (map[string]mcp.HealthStatus, error) {
	stdout, err := opencode.RunMCPList(rt, worktreePath)
	if err != nil {
		return nil, err
	}
	servers := opencode.ParseMCPListOutput(stdout)
	statuses := map[string]mcp.HealthStatus{}
	for _, s := range servers {
		if s.Status != nil {
			statuses[s.Name] = *s.Status
		}
	}
	mcp.Store(rt, "opencode", worktreePath, servers)
	return statuses, nil
}

func codexMCPHealth(ctx context.Context, rt *core.Runtime, worktreePath string) (map[string]mcp.HealthStatus, error) {
	binary := codex.ResolveBinary(rt)
	if !platform.Exists(binary) {
		return nil, errors.New("Codex CLI not installed")
	}
	cmd := platform.CLICommand(binary, worktreePath, "mcp", "list", "--json")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, fmt.Errorf("Failed to run codex mcp list: %v", err)
		}
		return nil, fmt.Errorf("codex mcp list failed: %s", strings.ToValidUTF8(stderr.String(), "�"))
	}
	statuses := parseCodexMCPListJSON(strings.ToValidUTF8(stdout.String(), "�"))
	// `codex mcp list` only knows config servers. Plugin servers and ChatGPT
	// apps come from the app-server.
	if servers, err := codex.ListAppServerServers(ctx, rt, worktreePath); err == nil {
		mcp.Store(rt, "codex", worktreePath, servers)
	} else {
		log.Printf("Could not list Codex app-server MCP servers: %v", err)
	}
	mcp.MergeStatuses("codex", worktreePath, statuses)
	return statuses, nil
}

// parseMCPListOutput parses `claude mcp list` lines,
// `name: target (Type) - Status`. Names such as `plugin:tools:search`
// contain ':' themselves.
func parseMCPListOutput(output string) map[string]mcp.HealthStatus {
	statuses := map[string]mcp.HealthStatus{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Checking MCP") {
			continue
		}
		name, rest, ok := strings.Cut(line, ": ")
		if !ok {
			if name, rest, ok = strings.Cut(line, ":"); !ok {
				continue
			}
		}
		status := ""
		if i := strings.LastIndex(rest, " - "); i >= 0 {
			status = strings.ToLower(strings.TrimSpace(rest[i+3:]))
		}
		var health mcp.HealthStatus
		switch {
		case strings.Contains(status, "needs authentication"):
			health = mcp.NeedsAuthentication
		case strings.Contains(status, "could not connect"), strings.Contains(status, "failed"):
			health = mcp.CouldNotConnect
		case strings.Contains(status, "connected"):
			health = mcp.Connected
		case strings.Contains(status, "disabled"):
			health = mcp.Disabled
		default:
			health = mcp.Unknown
		}
		statuses[strings.TrimSpace(name)] = health
	}
	return statuses
}

// parseCodexMCPListJSON parses `codex mcp list --json`, an array of
// {name, enabled, status, auth_status}.
func parseCodexMCPListJSON(output string) map[string]mcp.HealthStatus {
	var items []any
	if err := json.Unmarshal([]byte(output), &items); err != nil {
		log.Printf("Could not parse codex mcp list --json output")
		return map[string]mcp.HealthStatus{}
	}
	statuses := map[string]mcp.HealthStatus{}
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		name, ok := item["name"].(string)
		if !ok {
			continue
		}
		status, _ := item["status"].(string)
		auth, _ := item["auth_status"].(string)
		var health mcp.HealthStatus
		switch {
		case item["enabled"] == false:
			health = mcp.Disabled
		case status == "connected" || status == "ok" || status == "ready":
			health = mcp.Connected
		case status == "disabled":
			health = mcp.Disabled
		case status == "error" || status == "failed":
			health = mcp.CouldNotConnect
		case strings.Contains(status, "auth"):
			health = mcp.NeedsAuthentication
		case auth == "not_logged_in":
			health = mcp.NeedsAuthentication
		// `mcp list` reports stored credentials, not a live connection.
		case auth == "o_auth" || auth == "bearer_token":
			health = mcp.Authenticated
		default:
			health = mcp.Unknown
		}
		statuses[name] = health
	}
	return statuses
}
