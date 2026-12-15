package chat

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/sessions"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// defaultMCPConfig is the MCP config a UI send would use, for senders that
// give none (Jean MCP send_chat_message, issue #1027). The cascade is
// resolveMcpConfigForSend in src/services/mcp.ts: keep both in sync.
func defaultMCPConfig(ctx context.Context, rt *core.Runtime, session *model.Session, worktreeID, worktreePath string, b model.Backend, prefs *preferences.AppPreferences) *string {
	in := mcpSelection{sessionEnabled: session.EnabledMCPServers}
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if p := data.ProjectForWorktree(worktreeID); p != nil {
			in.projectEnabled, in.projectKnown = p.EnabledMCPServers, p.KnownMCPServers
		}
	}
	if prefs != nil {
		in.globalEnabled, in.globalKnown = prefs.DefaultEnabledMCPServers, prefs.KnownMCPServers
	}
	servers := sessions.GetMCPServers(ctx, rt, b.String(), worktreePath)
	return buildMCPConfig(servers, enabledMCPServers(servers, in), b.String())
}

// mcpSelection holds the saved MCP server keys ("backend:name"). A nil list
// is unset; an empty list is an explicit "none".
type mcpSelection struct {
	sessionEnabled, projectEnabled, globalEnabled []string
	projectKnown, globalKnown                     []string
}

// enabledMCPServers: session override, else project, else global defaults.
// Servers the CLI loads by itself are always on. Without a session override,
// servers not seen before (not in the known list) are on too.
func enabledMCPServers(servers []mcp.ServerInfo, in mcpSelection) []string {
	override := in.sessionEnabled != nil
	var enabled []string
	switch {
	case override:
		enabled = slices.Clone(in.sessionEnabled)
	case in.projectEnabled != nil:
		enabled = slices.Clone(in.projectEnabled)
	default:
		enabled = slices.Clone(in.globalEnabled)
	}
	for _, s := range servers {
		if (s.Backend == "antigravity" || s.Backend == "muse") && !s.Disabled {
			if key := s.Backend + ":" + s.Name; !slices.Contains(enabled, key) {
				enabled = append(enabled, key)
			}
		}
	}
	if override {
		return enabled
	}
	known := in.projectKnown
	if known == nil {
		known = in.globalKnown
	}
	for _, s := range servers {
		key := s.Backend + ":" + s.Name
		if !s.Disabled && !slices.Contains(enabled, key) && !slices.Contains(known, key) {
			enabled = append(enabled, key)
		}
	}
	return enabled
}

// buildMCPConfig is {"mcpServers":{name: config}} for the enabled servers of
// backend, nil when none match. Legacy keys without "backend:" match any
// backend.
func buildMCPConfig(servers []mcp.ServerInfo, enabled []string, backend string) *string {
	selected := map[string]json.RawMessage{}
	for _, key := range enabled {
		name := key
		if prefix, rest, ok := strings.Cut(key, ":"); ok {
			if prefix != backend {
				continue
			}
			name = rest
		}
		for _, s := range servers {
			if s.Name == name && s.Backend == backend {
				selected[name] = s.Config
				break
			}
		}
	}
	if len(selected) == 0 {
		return nil
	}
	data, err := json.Marshal(map[string]any{"mcpServers": selected})
	if err != nil {
		return nil
	}
	return core.Ptr(string(data))
}
