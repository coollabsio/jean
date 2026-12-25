package jeanmcp

import (
	"context"
	"log"
	"slices"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/cli/opencode"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// RepairMissing checks user configs directly. Discovery can include project
// overrides and cached CLI results that hide a missing user registration.
func RepairMissing(ctx context.Context, rt *core.Runtime, prefs preferences.AppPreferences) {
	var jean Entry
	if prefs.JeanMCPEnabled {
		// A stopped socket must not prevent Agent Browser repairs.
		jean, _ = buildCurrentEntry(ctx, rt, CurrentMode())
	}
	if jean.ServerName == "" && !prefs.AgentBrowserEnabled {
		return
	}
	// Only probe the binary if a registration is missing. Never download it
	// or change the user's enabled server list during a periodic check.
	browserPath := sync.OnceValue(func() string {
		if prefs.AgentBrowserEnabled {
			if binary := agentbrowser.Resolve(rt); binary.Installed {
				return binary.Path
			}
		}
		return ""
	})
	changed := false
	for _, backend := range defaultBackends {
		if ctx.Err() != nil {
			return
		}
		if slices.Contains(prefs.DisabledBackends, backend) {
			continue
		}
		repaired, err := repairBackend(ctx, rt, backend, jean, browserPath)
		changed = changed || repaired
		if err != nil {
			log.Printf("Cannot repair %s MCP config: %v", backend, err)
		}
	}
	if changed {
		rt.EmitCacheInvalidation("mcp-servers", "mcp-health", "agent-browser")
	}
}

func repairBackend(ctx context.Context, rt *core.Runtime, backend string, jean Entry, browserPath func() string) (bool, error) {
	path, err := backendConfigPath(backend)
	if err != nil {
		return false, err
	}
	target, err := platform.ResolveWriteTarget(path)
	if err != nil {
		return false, err
	}
	v2 := backend == "opencode" && opencode.IsV2(rt)
	changed := false
	err = withConfigLock(target, func() error {
		content, err := readOptional(target)
		if err != nil {
			return err
		}
		updated, err := repairConfig(rt, content, backend, v2, jean, browserPath)
		if err != nil || updated == content || ctx.Err() != nil {
			return err
		}
		// A CLI can edit its own config while we resolve the browser binary.
		// Leave that edit in place and retry on the next tick.
		if latest, err := readOptional(target); err != nil || latest != content {
			return err
		}
		_, err = platform.WriteFileAtomicallyWithBackup(target, []byte(updated))
		changed = err == nil
		if changed {
			redactLegacyTokenBackups(target)
		}
		return err
	})
	return changed, err
}

// Insert both entries in one edit, preserving disabled and custom entries.
func repairConfig(rt *core.Runtime, content, backend string, v2 bool, jean Entry, browserPath func() string) (string, error) {
	key := "mcpServers"
	render := Entry.ClaudeServerJSON
	isTOML := backend == "codex" || backend == "grok"
	var root any
	var err error
	if isTOML {
		key = "mcp_servers"
		root, err = parseTOML(content)
	} else {
		switch backend {
		case "opencode":
			key, render = OPENCODE_V1_MCP_KEY, Entry.OpencodeServerJSON
			if v2 {
				key, render = OPENCODE_V2_MCP_KEY, Entry.OpencodeV2ServerJSON
			}
		case "muse":
			key, render = "mcp_servers", Entry.MuseServerJSON
		}
		if strings.TrimSpace(content) == "" {
			root = map[string]any{}
		} else {
			root, err = parseJSONC(content)
		}
	}
	if err != nil {
		return "", err
	}
	servers, _ := root.(map[string]any)
	for _, part := range strings.Split(key, ".") {
		servers, _ = servers[part].(map[string]any)
	}
	insert := func(name string, value map[string]any, block string) (string, error) {
		if isTOML {
			return setTOMLTable(content, key, name, block, value, false)
		}
		if strings.TrimSpace(content) == "" {
			content = "{}"
			if backend == "muse" {
				content = `{"schema_version": 1}`
			}
		}
		updated, err := patchJSONCObjectProperty(content, key, name, value)
		if err == nil {
			err = validateJSONC(updated, backend)
		}
		return updated, err
	}
	if _, found := servers[jean.ServerName]; !found && jean.ServerName != "" {
		var block string
		var value map[string]any
		if isTOML {
			block, value = jean.codexTable()
		} else {
			value = render(jean)
		}
		content, err = insert(jean.ServerName, value, block)
		if err != nil {
			return "", err
		}
	}
	if _, found := servers[agentbrowser.MCPServerName]; !found {
		if path := browserPath(); path != "" {
			value, block := agentbrowser.ServerConfig(rt, path, backend, v2)
			content, err = insert(agentbrowser.MCPServerName, value, block)
		}
	}
	return content, err
}
