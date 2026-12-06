package opencode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/cli/cursor"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// MCP discovery reads the first of opencode.jsonc, opencode.json, config.json
// in each of: the worktree (project scope), the home directory, and
// ~/.config/opencode (user scope). OpenCode uses xdg-basedir, which resolves
// to $HOME/.config on every platform. 2.x nests servers under `mcp.servers`
// with `disabled`; 1.x uses `mcp.<name>` with `enabled`. Both are read, 2.x
// first. Remote, managed, and env servers come from `opencode mcp list`
// through the mcp external cache.

func init() {
	mcp.RegisterRefresher("opencode", func(rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
		out, err := RunMCPList(rt, worktreePath)
		if err != nil {
			return nil, err
		}
		return ParseMCPListOutput(out), nil
	})
}

// GetMCPServers discovers OpenCode MCP servers. Precedence: project, home,
// global. worktreePath "" means no worktree.
func GetMCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	seen := map[string]bool{}
	if worktreePath != "" {
		if path, ok := findConfig(worktreePath); ok {
			collectFromConfig(path, "project", &servers, seen)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if path, ok := findConfig(home); ok {
			collectFromConfig(path, "user", &servers, seen)
		}
		if path, ok := findConfig(filepath.Join(home, ".config", "opencode")); ok {
			collectFromConfig(path, "user", &servers, seen)
		}
	} else {
		log.Printf("OpenCode MCP: home directory not found")
	}
	mcp.Append("opencode", worktreePath, &servers)
	return servers
}

// RunMCPList runs `opencode mcp list` in worktreePath ("" for the current
// directory) and returns its stdout.
func RunMCPList(rt *core.Runtime, worktreePath string) (string, error) {
	cliPath := ResolveBinary(rt)
	if !platform.Exists(cliPath) {
		return "", errors.New("OpenCode CLI not installed")
	}
	out, err := run(platform.CLICommand(cliPath, worktreePath, "mcp", "list"))
	if err != nil {
		return "", fmt.Errorf("Failed to run opencode mcp list: %v", err)
	}
	if !out.success {
		return "", fmt.Errorf("opencode mcp list failed: %s", out.stderr)
	}
	return out.stdout, nil
}

// ParseMCPListOutput parses `opencode mcp list`. Each server is a line
// `● <icon> <name> <status>`, then optional error lines, then its URL or
// command.
func ParseMCPListOutput(output string) []mcp.ExternalServer {
	servers := []mcp.ExternalServer{}
	for _, line := range strings.Split(cursor.StripANSI(output), "\n") {
		text := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "●│"))
		icon, size := utf8.DecodeRuneInString(text)
		if strings.ContainsRune("✓○⚠✗", icon) {
			rest := strings.TrimSpace(text[size:])
			name, status := rest, ""
			if i := strings.IndexFunc(rest, unicode.IsSpace); i >= 0 {
				name, status = rest[:i], rest[i:]
			}
			s := listStatus(strings.TrimSpace(status))
			servers = append(servers, mcp.ExternalServer{Name: name, Scope: "cli", Status: &s})
			continue
		}
		// The last line of a server block is its URL or command.
		if n := len(servers); n > 0 && text != "" && !strings.HasPrefix(text, "└") && !strings.HasPrefix(text, "┌") {
			servers[n-1].Target = text
		}
	}
	return servers
}

func listStatus(status string) mcp.HealthStatus {
	switch {
	case strings.HasPrefix(status, "connected"):
		return mcp.Connected
	case strings.HasPrefix(status, "disabled"):
		return mcp.Disabled
	case strings.HasPrefix(status, "needs authentication"):
		return mcp.NeedsAuthentication
	case strings.HasPrefix(status, "failed"), strings.HasPrefix(status, "needs client"):
		return mcp.CouldNotConnect
	default:
		return mcp.Unknown
	}
}

// findConfig returns the first OpenCode config file in dir.
func findConfig(dir string) (string, bool) {
	for _, name := range []string{"opencode.jsonc", "opencode.json", "config.json"} {
		if p := filepath.Join(dir, name); platform.Exists(p) {
			return p, true
		}
	}
	return "", false
}

func collectFromConfig(path, scope string, servers *[]mcp.ServerInfo, seen map[string]bool) {
	content, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var root any
	if err := decodeJSON(stripJSONCComments(string(content)), &root); err != nil {
		log.Printf("Failed to parse OpenCode config at %s: %v", path, err)
		return
	}
	rootObj, _ := root.(map[string]any)
	mcpObj, ok := rootObj["mcp"].(map[string]any)
	if !ok {
		return
	}
	push := func(name string, config any, disabled bool) {
		if seen[name] {
			return
		}
		seen[name] = true
		*servers = append(*servers, mcp.ServerInfo{
			Name: name, Config: encodeJSON(config), Scope: scope, Disabled: disabled, Backend: "opencode",
		})
	}
	// `servers` and `timeout` are 1.x server names only when they hold a
	// server entry (one with a `type`).
	isV2Container := func(key string) bool {
		obj, ok := mcpObj[key].(map[string]any)
		if !ok {
			return false
		}
		_, hasType := obj["type"]
		return !hasType
	}

	// 2.x: mcp.servers.<name>, `disabled` defaults to false.
	if isV2Container("servers") {
		entries := mcpObj["servers"].(map[string]any)
		for _, name := range sortedKeys(entries) {
			disabled := false
			if m, ok := entries[name].(map[string]any); ok {
				disabled, _ = m["disabled"].(bool)
			}
			push(name, entries[name], disabled)
		}
	}
	// 1.x: mcp.<name>, `enabled` defaults to true.
	for _, name := range sortedKeys(mcpObj) {
		if (name == "servers" || name == "timeout") && isV2Container(name) {
			continue
		}
		disabled := false
		if m, ok := mcpObj[name].(map[string]any); ok {
			if enabled, ok := m["enabled"].(bool); ok {
				disabled = !enabled
			}
		}
		push(name, mcpObj[name], disabled)
	}
}

// stripJSONCComments removes // line and /* */ block comments outside JSON
// strings (escapes inside strings are honored).
func stripJSONCComments(input string) string {
	var out strings.Builder
	out.Grow(len(input))
	inString := false
	for i := 0; i < len(input); i++ {
		ch := input[i]
		switch {
		case inString:
			out.WriteByte(ch)
			if ch == '\\' && i+1 < len(input) {
				i++
				out.WriteByte(input[i])
			} else if ch == '"' {
				inString = false
			}
		case ch == '"':
			inString = true
			out.WriteByte(ch)
		case ch == '/' && i+1 < len(input) && input[i+1] == '/':
			end := strings.IndexByte(input[i:], '\n')
			if end < 0 {
				return out.String()
			}
			out.WriteByte('\n')
			i += end
		case ch == '/' && i+1 < len(input) && input[i+1] == '*':
			end := strings.Index(input[i+2:], "*/")
			if end < 0 {
				return out.String()
			}
			i += 2 + end + 1
		default:
			out.WriteByte(ch)
		}
	}
	return out.String()
}

func decodeJSON(data string, v any) error {
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing characters")
	}
	return nil
}

// sortedKeys returns m's keys in byte order, the iteration order of Rust's
// serde_json map.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// encodeJSON re-encodes a decoded config value compactly, with sorted keys
// and without HTML escaping, as serde_json does.
func encodeJSON(v any) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage("null")
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n"))
}
