package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/codex_cli/mcp.rs: MCP servers from Codex's
// config.toml ([mcp_servers.<name>]) and from `codex app-server`.

// appServerListTimeout bounds each app-server answer. The list waits for
// every MCP server to start.
const appServerListTimeout = 60 * time.Second

// crateVersion is the clientInfo version Rust sent (CARGO_PKG_VERSION).
const crateVersion = "1.0.20"

// mcpServerEntry is one [mcp_servers.<name>] table. Every field Rust declares
// is here, so a wrongly typed value fails the parse as it does in Rust.
type mcpServerEntry struct {
	Command           *string            `toml:"command"`
	Args              *[]string          `toml:"args"`
	Env               *map[string]string `toml:"env"`
	Cwd               *string            `toml:"cwd"`
	URL               *string            `toml:"url"`
	BearerTokenEnvVar *string            `toml:"bearer_token_env_var"`
	HTTPHeaders       *map[string]string `toml:"http_headers"`
	Enabled           *bool              `toml:"enabled"`
	StartupTimeoutSec *uint64            `toml:"startup_timeout_sec"`
	ToolTimeoutSec    *uint64            `toml:"tool_timeout_sec"`
	EnabledTools      *[]string          `toml:"enabled_tools"`
	DisabledTools     *[]string          `toml:"disabled_tools"`
	Required          *bool              `toml:"required"`
}

// configJSON normalizes an entry to the Claude config shape: command, args,
// env, cwd for STDIO; url, httpHeaders for HTTP.
func (e mcpServerEntry) configJSON() json.RawMessage {
	m := map[string]any{}
	if e.Command != nil {
		m["command"] = *e.Command
		if e.Args != nil {
			m["args"] = *e.Args
		}
		if e.Env != nil {
			m["env"] = *e.Env
		}
		if e.Cwd != nil {
			m["cwd"] = *e.Cwd
		}
	} else if e.URL != nil {
		m["url"] = *e.URL
		if e.HTTPHeaders != nil {
			m["httpHeaders"] = *e.HTTPHeaders
		}
	}
	data, _ := json.Marshal(m)
	return data
}

// collectFromTOML adds the servers of one config.toml whose names are not
// seen yet. Names are added in sorted order (Rust iterated a HashMap).
func collectFromTOML(path, scope string, servers []mcp.ServerInfo, seen map[string]bool) []mcp.ServerInfo {
	data, err := os.ReadFile(path)
	if err != nil {
		return servers
	}
	var config struct {
		MCPServers map[string]mcpServerEntry `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(data, &config); err != nil {
		log.Printf("Failed to parse Codex config at %s", path)
		return servers
	}
	names := make([]string, 0, len(config.MCPServers))
	for name := range config.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		entry := config.MCPServers[name]
		servers = append(servers, mcp.ServerInfo{
			Name:     name,
			Config:   entry.configJSON(),
			Scope:    scope,
			Disabled: entry.Enabled != nil && !*entry.Enabled,
			Backend:  "codex",
		})
	}
	return servers
}

// MCPServers lists Codex MCP servers: <worktreePath>/.codex/config.toml
// first, then ~/.codex/config.toml, then the cached plugin and ChatGPT app
// servers. worktreePath "" skips the project scope.
func MCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	seen := map[string]bool{}
	if worktreePath != "" {
		servers = collectFromTOML(filepath.Join(worktreePath, ".codex", "config.toml"), "project", servers, seen)
	}
	if home, err := os.UserHomeDir(); err == nil {
		servers = collectFromTOML(filepath.Join(home, ".codex", "config.toml"), "user", servers, seen)
	}
	mcp.Append("codex", worktreePath, &servers)
	return servers
}

// ListAppServerServers lists every MCP server Codex loads, with health, by
// asking a short-lived `codex app-server` (mcpServerStatus/list). A separate
// process keeps this away from the shared chat app-server.
func ListAppServerServers(ctx context.Context, rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
	binary, err := resolveBinary(rt)
	if err != nil {
		return nil, err
	}
	if !platform.Exists(binary) {
		return nil, errors.New("Codex CLI not installed")
	}
	cmd := platform.CLICommand(binary, worktreePath, "app-server")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("Failed to start codex app-server: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("Failed to start codex app-server: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Failed to start codex app-server: %v", err)
	}
	result, err := requestServerStatusList(ctx, stdin, stdout)
	_ = stdin.Close()
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if err != nil {
		return nil, err
	}
	return parseServerStatusList(result), nil
}

// requestServerStatusList speaks JSON-RPC lines: initialize, initialized,
// then mcpServerStatus/list. It returns the list result.
func requestServerStatusList(ctx context.Context, stdin io.Writer, stdout io.Reader) (json.RawMessage, error) {
	responses := make(chan map[string]json.RawMessage, 16)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(responses)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
		for scanner.Scan() {
			var msg map[string]json.RawMessage
			if json.Unmarshal(scanner.Bytes(), &msg) != nil {
				continue
			}
			if _, ok := msg["id"]; ok {
				select {
				case responses <- msg:
				case <-done:
					return
				}
			}
		}
	}()

	send := func(msg any) error {
		data, _ := json.Marshal(msg)
		if _, err := stdin.Write(append(data, '\n')); err != nil {
			return fmt.Errorf("Failed to write to codex app-server: %v", err)
		}
		return nil
	}
	waitFor := func(id uint64) (json.RawMessage, error) {
		timer := time.NewTimer(appServerListTimeout)
		defer timer.Stop()
		for {
			var msg map[string]json.RawMessage
			var ok bool
			select {
			case msg, ok = <-responses:
			case <-timer.C:
			case <-ctx.Done():
			}
			if !ok {
				return nil, errors.New("codex app-server did not answer in time")
			}
			var got uint64
			if json.Unmarshal(msg["id"], &got) != nil || got != id {
				continue
			}
			if e, ok := msg["error"]; ok {
				return nil, fmt.Errorf("codex app-server error: %s", compactJSON(e))
			}
			if r, ok := msg["result"]; ok {
				return r, nil
			}
			return json.RawMessage("null"), nil
		}
	}

	if err := send(map[string]any{
		"id":     1,
		"method": "initialize",
		"params": map[string]any{
			"clientInfo":   map[string]any{"name": "jean", "version": crateVersion},
			"capabilities": map[string]any{"experimentalApi": true},
		},
	}); err != nil {
		return nil, err
	}
	if _, err := waitFor(1); err != nil {
		return nil, err
	}
	if err := send(map[string]any{"method": "initialized"}); err != nil {
		return nil, err
	}
	if err := send(map[string]any{
		"id":     2,
		"method": "mcpServerStatus/list",
		"params": map[string]any{"detail": "toolsAndAuthOnly", "limit": 500},
	}); err != nil {
		return nil, err
	}
	return waitFor(2)
}

func compactJSON(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	data, _ := json.Marshal(v)
	return string(data)
}

// parseServerStatusList converts an mcpServerStatus/list result into servers
// with health.
func parseServerStatusList(result json.RawMessage) []mcp.ExternalServer {
	var list struct {
		Data []json.RawMessage `json:"data"`
	}
	servers := []mcp.ExternalServer{}
	if json.Unmarshal(result, &list) != nil {
		return servers
	}
	for _, raw := range list.Data {
		var s map[string]json.RawMessage
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		name, ok := jsonString(s["name"])
		if !ok {
			continue
		}
		scope := "cli"
		if id, ok := s["pluginId"]; ok && string(id) != "null" {
			scope = "plugin"
		} else if name == "codex_apps" {
			scope = "apps"
		}
		target, _ := jsonString(s["httpOrigin"])
		var tools map[string]json.RawMessage
		hasTools := json.Unmarshal(s["tools"], &tools) == nil && len(tools) > 0
		auth, _ := jsonString(s["authStatus"])
		status := mcp.Unknown
		switch {
		case auth == "notLoggedIn":
			status = mcp.NeedsAuthentication
		case hasTools:
			status = mcp.Connected
		case auth == "bearerToken" || auth == "oAuth":
			status = mcp.Authenticated
		}
		servers = append(servers, mcp.ExternalServer{Name: name, Target: target, Scope: scope, Status: &status})
	}
	return servers
}
