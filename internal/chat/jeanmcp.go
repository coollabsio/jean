package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
	"github.com/coollabsio/jean/internal/preferences"
)

// Jean MCP runtime config: the mcpServers entry that lets an agent call back
// into Jean, merged into a CLI's --mcp-config.

// jeanMCPSocketStatus reads the Jean MCP socket. jeanmcp keeps its status
// reader unexported, so this goes through the public snippet command, which
// reports the same running flag and socket path.
func jeanMCPSocketStatus(ctx context.Context, rt *core.Runtime) (socketPath string, ok bool) {
	raw, err := core.Dispatch(ctx, rt, "get_jean_mcp_config_snippet", nil)
	if err != nil {
		return "", false
	}
	var snippet jeanmcp.Snippet
	if json.Unmarshal(raw, &snippet) != nil || !snippet.ServerRunning || snippet.URL == nil {
		return "", false
	}
	return *snippet.URL, true
}

// buildJeanMCPEntry is {"<server>": {stdio launcher of the Jean MCP proxy}}
// for sessionID and its run token; nil when Jean MCP is off or its socket is
// not running. The entry goes only to the run (argv, ACP or MSP request),
// never to a config file, and the token stops working when the run ends.
func buildJeanMCPEntry(ctx context.Context, rt *core.Runtime, sessionID, runToken string) json.RawMessage {
	prefs, err := preferences.Load(rt)
	if err != nil || !prefs.JeanMCPEnabled {
		return nil
	}
	socketPath, ok := jeanMCPSocketStatus(ctx, rt)
	if !ok {
		return nil
	}
	_, depth := proc.ChildDepthEnv()
	entry := map[string]any{
		jeanmcp.CurrentMode().ServerName(): map[string]any{
			"type":    "stdio",
			"command": jeanmcp.GetStableLauncherCommand(),
			"args":    []string{jeanmcp.JEAN_MCP_STDIO_ARG},
			"env": map[string]string{
				jeanmcp.JEAN_MCP_SOCKET_ENV:    socketPath,
				jeanmcp.JEAN_MCP_SESSION_ENV:   sessionID,
				jeanmcp.JEAN_MCP_DEPTH_ENV:     depth,
				jeanmcp.JEAN_MCP_RUN_TOKEN_ENV: runToken,
			},
		},
	}
	data, err := model.MarshalCompact(entry)
	if err != nil {
		return nil
	}
	return data
}

// mergeIntoMCPConfig adds the Jean entry to the frontend's --mcp-config JSON.
// nil when there is no entry or the config is not an object; the caller then
// keeps the frontend's config.
func mergeIntoMCPConfig(ctx context.Context, rt *core.Runtime, sessionID, runToken string, existing *string) *string {
	entry := buildJeanMCPEntry(ctx, rt, sessionID, runToken)
	if entry == nil {
		return nil
	}
	return mergeMCPEntry(entry, existing)
}

func mergeMCPEntry(entry json.RawMessage, existing *string) *string {
	var config any = map[string]any{"mcpServers": map[string]any{}}
	if existing != nil && strings.TrimSpace(*existing) != "" {
		decoder := json.NewDecoder(bytes.NewReader([]byte(*existing)))
		decoder.UseNumber()
		var parsed any
		if err := decoder.Decode(&parsed); err != nil || decoder.More() {
			// No preview: the config can hold MCP server tokens.
			log.Printf("Jean MCP: failed to parse existing --mcp-config JSON (%v, %d bytes); replacing with a fresh config that only contains the Jean entry", err, len(*existing))
		} else {
			config = parsed
		}
	}
	root, ok := config.(map[string]any)
	if !ok {
		return nil
	}
	if _, found := root["mcpServers"]; !found {
		root["mcpServers"] = map[string]any{}
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return nil
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(entry, &entries) != nil {
		return nil
	}
	for name, value := range entries {
		servers[name] = value
	}
	data, err := model.MarshalCompact(root)
	if err != nil {
		return nil
	}
	return core.Ptr(string(data))
}
