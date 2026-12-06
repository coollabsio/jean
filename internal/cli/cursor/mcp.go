package cursor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// MCP discovery reads <worktree>/.cursor/mcp.json (project scope), then
// ~/.cursor/mcp.json (user scope). Servers from other sources (plugins, team
// settings) come from `cursor-agent mcp list` through the mcp external cache.

var (
	workspaceLocksMu sync.Mutex
	workspaceLocks   = map[string]*sync.Mutex{}
)

func init() {
	mcp.RegisterRefresher("cursor", func(rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
		out, err := RunMCPList(rt, worktreePath)
		if err != nil {
			return nil, err
		}
		return ServersFromListOutput(out), nil
	})
}

// GetMCPServers discovers Cursor MCP servers. Precedence: project, then user.
// worktreePath "" means no worktree.
func GetMCPServers(worktreePath string) []mcp.ServerInfo {
	servers := []mcp.ServerInfo{}
	seen := map[string]bool{}
	if worktreePath != "" {
		collectFromJSON(filepath.Join(worktreePath, ".cursor", "mcp.json"), "project", &servers, seen)
	}
	if home, err := os.UserHomeDir(); err == nil {
		collectFromJSON(filepath.Join(home, ".cursor", "mcp.json"), "user", &servers, seen)
	}
	mcp.Append("cursor", worktreePath, &servers)
	return servers
}

// ServersFromListOutput returns the servers named in `cursor-agent mcp list`
// output (it shows no target), sorted by name.
func ServersFromListOutput(output string) []mcp.ExternalServer {
	statuses := ParseMCPListOutput(output)
	servers := make([]mcp.ExternalServer, 0, len(statuses))
	for name, status := range statuses {
		servers = append(servers, mcp.ExternalServer{Name: name, Scope: "cli", Status: &status})
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Name < servers[j].Name })
	return servers
}

// ParseMCPListOutput maps each `name: status` line of `cursor-agent mcp list`
// to a health status.
func ParseMCPListOutput(output string) map[string]mcp.HealthStatus {
	statuses := map[string]mcp.HealthStatus{}
	for _, line := range strings.Split(StripANSI(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Loading MCP") {
			continue
		}
		name, raw, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		statuses[strings.TrimSpace(name)] = classifyStatus(strings.ToLower(strings.TrimSpace(raw)))
	}
	return statuses
}

func classifyStatus(raw string) mcp.HealthStatus {
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(raw, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("disabled", "needs approval", "not loaded"):
		return mcp.Disabled
	case has("connected", "loaded"):
		return mcp.Connected
	case has("needs authentication", "not authenticated", "auth required"):
		return mcp.NeedsAuthentication
	case has("could not connect", "connection failed", "failed", "error"):
		return mcp.CouldNotConnect
	default:
		return mcp.Unknown
	}
}

// CheckMCPHealth runs `cursor-agent mcp list`, stores its servers in the
// external cache, and returns their statuses.
func CheckMCPHealth(rt *core.Runtime, worktreePath string) (map[string]mcp.HealthStatus, error) {
	out, err := RunMCPList(rt, worktreePath)
	if err != nil {
		return nil, err
	}
	mcp.Store(rt, "cursor", worktreePath, ServersFromListOutput(out))
	return ParseMCPListOutput(out), nil
}

// RunMCPList runs `cursor-agent mcp list` in worktreePath ("" for the current
// directory) and returns stdout and stderr joined by a newline.
func RunMCPList(rt *core.Runtime, worktreePath string) (string, error) {
	cliPath := ResolveBinary(rt)
	if !platform.Exists(cliPath) {
		return "", fmt.Errorf("Cursor CLI not installed")
	}
	cmd := platform.CLICommand(cliPath, "", "mcp", "list")
	if worktreePath != "" {
		cmd.Dir = worktreePath
	}
	out, err := run(cmd)
	if err != nil {
		return "", fmt.Errorf("Failed to run Cursor MCP list: %v", err)
	}
	if !out.success {
		return "", fmt.Errorf("Cursor MCP list failed: %s", strings.TrimSpace(StripANSI(out.stderr)))
	}
	return out.stdout + "\n" + out.stderr, nil
}

// SyncMCPApprovals enables or disables each configured server with
// `cursor-agent mcp enable|disable` so Cursor's approvals match
// desiredEnabled. Calls for one worktree are serialized.
func SyncMCPApprovals(rt *core.Runtime, worktreePath string, desiredEnabled map[string]bool) error {
	lock := workspaceLock(worktreePath)
	lock.Lock()
	defer lock.Unlock()

	configured := GetMCPServers(worktreePath)
	if len(configured) == 0 {
		return nil
	}
	current, _ := CheckMCPHealth(rt, worktreePath)
	for _, server := range configured {
		shouldEnable := desiredEnabled[server.Name] && !server.Disabled
		status, known := current[server.Name]
		currentlyEnabled := known && status != mcp.Disabled
		if shouldEnable == currentlyEnabled {
			continue
		}
		verb := "disable"
		if shouldEnable {
			verb = "enable"
		}
		if err := runMCPApprovalCommand(rt, worktreePath, verb, server.Name); err != nil {
			return err
		}
	}
	return nil
}

func workspaceLock(worktreePath string) *sync.Mutex {
	workspaceLocksMu.Lock()
	defer workspaceLocksMu.Unlock()
	lock, ok := workspaceLocks[worktreePath]
	if !ok {
		lock = &sync.Mutex{}
		workspaceLocks[worktreePath] = lock
	}
	return lock
}

func runMCPApprovalCommand(rt *core.Runtime, worktreePath, verb, identifier string) error {
	cliPath := ResolveBinary(rt)
	if !platform.Exists(cliPath) {
		return fmt.Errorf("Cursor CLI not installed")
	}
	out, err := run(platform.CLICommand(cliPath, worktreePath, "mcp", verb, identifier))
	if err != nil {
		return fmt.Errorf("Failed to run Cursor MCP %s %s: %v", verb, identifier, err)
	}
	if out.success {
		return nil
	}
	return fmt.Errorf("Cursor MCP %s %s failed: %s", verb, identifier, strings.TrimSpace(StripANSI(out.stderr)))
}

// collectFromJSON reads the `mcpServers` object of a Cursor mcp.json (or the
// whole object when that key is missing), in key order. Names already in seen
// keep their higher-precedence entry.
func collectFromJSON(path, scope string, servers *[]mcp.ServerInfo, seen map[string]bool) {
	content, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var root any
	if err := decodeJSON(content, &root); err != nil {
		log.Printf("Failed to parse Cursor MCP config at %s", path)
		return
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return
	}
	source := obj
	if inner, ok := obj["mcpServers"].(map[string]any); ok {
		source = inner
	}
	for _, name := range sortedKeys(source) {
		if seen[name] {
			continue
		}
		seen[name] = true
		config := source[name]
		disabled := false
		if m, ok := config.(map[string]any); ok {
			disabled, _ = m["disabled"].(bool)
		}
		*servers = append(*servers, mcp.ServerInfo{
			Name:     name,
			Config:   encodeJSON(config),
			Scope:    scope,
			Disabled: disabled,
			Backend:  "cursor",
		})
	}
}

func decodeJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing characters")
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
