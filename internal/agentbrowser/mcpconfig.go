package agentbrowser

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/cli/devin"
	"github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/cli/opencode"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// configBackends are the CLI backends whose config files hold an
// agent-browser MCP entry.
var configBackends = []string{"claude", "codex", "opencode", "cursor", "grok", "kimi", "devin", "antigravity", "muse"}

// written is a config file Jean changed and its backup ("" when the file was new).
type written struct{ path, backup string }

func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("Home directory unavailable")
	}
	return home, nil
}

// InstallMCP is install_agent_browser_mcp: it writes the agent-browser MCP
// server (with the shared restore key and idle timeout) into each backend's
// config. nil backends means all of them.
func InstallMCP(rt *core.Runtime, backends []string) []InstallResult {
	entry := buildEntry(rt)
	if backends == nil {
		backends = configBackends
	}
	opencodeV2 := false
	for _, b := range backends {
		if b == "opencode" {
			opencodeV2 = opencode.IsV2(rt)
			break
		}
	}

	results := make([]InstallResult, 0, len(backends))
	for _, backend := range backends {
		platform.CLIConfigMu.Lock()
		w, err := installBackend(backend, entry, opencodeV2)
		platform.CLIConfigMu.Unlock()
		if err != nil {
			results = append(results, InstallResult{Backend: backend, Status: "error", ServerName: MCPServerName, Message: err.Error()})
			continue
		}
		results = append(results, InstallResult{
			Backend: backend, Status: "installed", Path: &w.path, BackupPath: core.OptionalString(w.backup),
			ServerName: MCPServerName, Message: "Installed " + MCPServerName,
		})
	}

	// Best effort: enable agent-browser for installed backends in preferences.
	if err := enableInPreferences(rt, results); err != nil {
		log.Printf("Failed to auto-enable agent-browser MCP in preferences: %v", err)
	}
	return results
}

// homeJSONConfigs are the backends whose config is a JSON file under home
// holding Claude-shaped servers under "mcpServers".
var homeJSONConfigs = map[string][]string{
	"claude":      {".claude.json"},
	"cursor":      {".cursor", "mcp.json"},
	"kimi":        {".kimi-code", "mcp.json"},
	"antigravity": {".gemini", "config", "mcp_config.json"},
}

func installBackend(backend string, entry mcpEntry, opencodeV2 bool) (written, error) {
	switch backend {
	case "devin":
		dir, ok := devin.UserConfigDir()
		if !ok {
			return written{}, errors.New("Devin config directory unavailable")
		}
		return installJSONServer(filepath.Join(dir, "mcp_config.json"), []string{"mcpServers"}, entry.claudeServer())
	case "muse":
		path := muse.SettingsPath()
		if path == "" {
			return written{}, errors.New("Home directory unavailable")
		}
		if err := ensureMuseSettingsFile(path); err != nil {
			return written{}, err
		}
		return installJSONServer(path, []string{"mcp_servers"}, entry.museServer())
	case "claude", "cursor", "kimi", "antigravity", "opencode", "codex", "grok":
	default:
		return written{}, fmt.Errorf("Unsupported MCP config backend: %s", backend)
	}
	home, err := homeDir()
	if err != nil {
		return written{}, err
	}
	switch backend {
	case "opencode":
		path, ok := findOpencodeConfigPath(home)
		if !ok {
			path = filepath.Join(home, ".config", "opencode", "opencode.json")
		}
		return installOpencodeAt(path, entry, opencodeV2)
	case "codex":
		return installTOMLServer(filepath.Join(home, ".codex", "config.toml"), entry, "Codex", false)
	case "grok":
		return installTOMLServer(filepath.Join(home, ".grok", "config.toml"), entry, "Grok", true)
	}
	path := filepath.Join(append([]string{home}, homeJSONConfigs[backend]...)...)
	return installJSONServer(path, []string{"mcpServers"}, entry.claudeServer())
}

func installOpencodeAt(path string, entry mcpEntry, v2 bool) (written, error) {
	if v2 {
		return installJSONServer(path, []string{"mcp", "servers"}, entry.opencodeV2Server())
	}
	return installJSONServer(path, []string{"mcp"}, entry.opencodeServer())
}

func findOpencodeConfigPath(home string) (string, bool) {
	for _, dir := range []string{filepath.Join(home, ".config", "opencode"), home} {
		for _, name := range []string{"opencode.jsonc", "opencode.json", "config.json"} {
			if p := filepath.Join(dir, name); platform.Exists(p) {
				return p, true
			}
		}
	}
	return "", false
}

// ensureMuseSettingsFile writes {"schema_version": 1} to an empty or missing
// Muse settings file: Muse needs a schema_version before it accepts the file.
func ensureMuseSettingsFile(path string) error {
	target, err := platform.ResolveWriteTarget(path)
	if err != nil {
		return err
	}
	content, err := readOptional(target)
	if err != nil {
		return err
	}
	if strings.TrimSpace(content) != "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %v", filepath.Dir(target), err)
	}
	if err := os.WriteFile(target, []byte("{\n  \"schema_version\": 1\n}\n"), 0o644); err != nil {
		return fmt.Errorf("Failed to write %s: %v", target, err)
	}
	return nil
}

// readOptional reads a file; a missing file reads as "".
func readOptional(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("Failed to read %s: %v", path, err)
	}
	return string(data), nil
}

// parseJSONTree parses JSONC text into Go values (numbers kept in
// model.Value's canonical form), for re-encoding with model.MarshalPretty.
func parseJSONTree(content, path string) (any, error) {
	v, err := model.RawValue([]byte(stripJSONCComments(content)))
	if err != nil {
		return nil, fmt.Errorf("Failed to parse %s: %v", path, err)
	}
	return v.Any(), nil
}

func writeJSONTree(path string, root any) (string, error) {
	data, err := model.MarshalPretty(root)
	if err != nil {
		return "", fmt.Errorf("Failed to serialize %s: %v", path, err)
	}
	return platform.WriteFileAtomicallyWithBackup(path, data)
}

// installJSONServer upserts the agent-browser entry at containerPath (for
// example ["mcp", "servers"]), creating missing container objects.
func installJSONServer(path string, containerPath []string, server map[string]any) (written, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return written{}, fmt.Errorf("Failed to create %s: %v", filepath.Dir(path), err)
	}
	content, err := readOptional(path)
	if err != nil {
		return written{}, err
	}
	var root any = map[string]any{}
	if strings.TrimSpace(content) != "" {
		if root, err = parseJSONTree(content, path); err != nil {
			return written{}, err
		}
	}
	if _, ok := root.(map[string]any); !ok {
		return written{}, fmt.Errorf("%s root must be an object", path)
	}
	container := root
	for _, key := range containerPath {
		parent, ok := container.(map[string]any)
		if !ok {
			return written{}, fmt.Errorf("%s parent must be an object in %s", key, path)
		}
		if _, exists := parent[key]; !exists {
			parent[key] = map[string]any{}
		}
		container = parent[key]
	}
	servers, ok := container.(map[string]any)
	if !ok {
		return written{}, fmt.Errorf("%s must be an object in %s", strings.Join(containerPath, "."), path)
	}
	servers[MCPServerName] = server
	backup, err := writeJSONTree(path, root)
	if err != nil {
		return written{}, err
	}
	return written{path, backup}, nil
}

// isJeanEnv reports whether an MCP entry's env map holds Jean's restore key.
func isJeanEnv(env any) bool {
	m, _ := env.(map[string]any)
	v, _ := m[restoreEnv].(string)
	return v == restoreKey
}

// removeJSONServer removes the Jean-written entry. ok is false when the file
// has none.
func removeJSONServer(path string, containerPath []string, envKey string) (w written, ok bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return written{}, false, nil
	}
	if err != nil {
		return written{}, false, fmt.Errorf("Failed to read %s: %v", path, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return written{}, false, nil
	}
	root, err := parseJSONTree(string(data), path)
	if err != nil {
		return written{}, false, err
	}
	container := root
	for _, key := range containerPath {
		m, _ := container.(map[string]any)
		container = m[key]
	}
	servers, _ := container.(map[string]any)
	server, _ := servers[MCPServerName].(map[string]any)
	if server == nil || !isJeanEnv(server[envKey]) {
		return written{}, false, nil
	}
	delete(servers, MCPServerName)
	backup, err := writeJSONTree(path, root)
	if err != nil {
		return written{}, false, err
	}
	return written{path, backup}, true, nil
}

// RemoveMCP is remove_agent_browser_mcp: it removes the Jean-written entry
// from every CLI backend config. Entries without Jean's restore key were
// added by the user and are kept. Only touched configs are reported.
func RemoveMCP() []InstallResult {
	results := []InstallResult{}
	home, err := homeDir()
	if err != nil {
		return results
	}
	for _, backend := range configBackends {
		platform.CLIConfigMu.Lock()
		w, ok, err := removeBackend(backend, home)
		platform.CLIConfigMu.Unlock()
		switch {
		case err != nil:
			results = append(results, InstallResult{Backend: backend, Status: "error", ServerName: MCPServerName, Message: err.Error()})
		case ok:
			results = append(results, InstallResult{
				Backend: backend, Status: "removed", Path: &w.path, BackupPath: core.OptionalString(w.backup),
				ServerName: MCPServerName, Message: "Removed " + MCPServerName,
			})
		}
	}
	return results
}

func removeBackend(backend, home string) (written, bool, error) {
	if rel, ok := homeJSONConfigs[backend]; ok {
		return removeJSONServer(filepath.Join(append([]string{home}, rel...)...), []string{"mcpServers"}, "env")
	}
	switch backend {
	case "muse":
		if path := muse.SettingsPath(); path != "" {
			return removeJSONServer(path, []string{"mcp_servers"}, "env")
		}
	case "opencode":
		// Clear both the 2.x (`mcp.servers`) and 1.x (`mcp`) shapes.
		path, found := findOpencodeConfigPath(home)
		if !found {
			return written{}, false, nil
		}
		v2, v2ok, err := removeJSONServer(path, []string{"mcp", "servers"}, "environment")
		if err != nil {
			return written{}, false, err
		}
		v1, v1ok, err := removeJSONServer(path, []string{"mcp"}, "environment")
		if err != nil || v1ok {
			return v1, v1ok, err
		}
		return v2, v2ok, nil
	case "codex":
		return removeTOMLServer(filepath.Join(home, ".codex", "config.toml"))
	case "grok":
		return removeTOMLServer(filepath.Join(home, ".grok", "config.toml"))
	}
	return written{}, false, nil
}

// enableInPreferences adds "<backend>:agent-browser" to the default-enabled
// and known MCP server lists for every installed backend.
func enableInPreferences(rt *core.Runtime, results []InstallResult) error {
	if err := os.MkdirAll(rt.DataDir, 0o755); err != nil {
		return fmt.Errorf("Failed to create app data directory: %v", err)
	}
	path := filepath.Join(rt.DataDir, "preferences.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Failed to read preferences: %v", err)
	}
	v, err := model.RawValue(data)
	if err != nil {
		return fmt.Errorf("Failed to parse preferences: %v", err)
	}
	prefs, ok := v.Any().(map[string]any)
	if !ok {
		return nil
	}
	var keys []any
	for _, r := range results {
		if r.Status == "installed" {
			keys = append(keys, r.Backend+":"+MCPServerName)
		}
	}
	for _, field := range []string{"default_enabled_mcp_servers", "known_mcp_servers"} {
		if _, exists := prefs[field]; !exists {
			prefs[field] = []any{}
		}
		list, ok := prefs[field].([]any)
		if !ok {
			continue
		}
		for _, key := range keys {
			if !containsValue(list, key) {
				list = append(list, key)
			}
		}
		prefs[field] = list
	}
	updated, err := model.MarshalPretty(prefs)
	if err != nil {
		return fmt.Errorf("Failed to serialize preferences: %v", err)
	}
	if err := os.WriteFile(path, updated, 0o644); err != nil {
		return fmt.Errorf("Failed to write preferences: %v", err)
	}
	return nil
}

func containsValue(list []any, s any) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// stripJSONCComments removes // and /* */ comments outside strings and keeps
// non-ASCII text intact.
func stripJSONCComments(input string) string {
	var out strings.Builder
	out.Grow(len(input))
	inString, escape := false, false
	for i := 0; i < len(input); i++ {
		b := input[i]
		if inString {
			out.WriteByte(b)
			switch {
			case escape:
				escape = false
			case b == '\\':
				escape = true
			case b == '"':
				inString = false
			}
			continue
		}
		if b == '"' {
			inString = true
			out.WriteByte(b)
			continue
		}
		if b == '/' && i+1 < len(input) {
			if input[i+1] == '/' {
				i += 2
				for i < len(input) && input[i] != '\n' {
					i++
				}
				i-- // keep the newline
				continue
			}
			if input[i+1] == '*' {
				i += 2
				for i+1 < len(input) && !(input[i] == '*' && input[i+1] == '/') {
					i++
				}
				i = min(i+2, len(input)) - 1
				continue
			}
		}
		out.WriteByte(b)
	}
	return out.String()
}

// ServerConfig returns the same registration as the installer for a resolved
// binary. For TOML configs it also returns the formatted table.
func ServerConfig(rt *core.Runtime, binary, backend string, opencodeV2 bool) (map[string]any, string) {
	e := newEntry(binary, rt)
	switch backend {
	case "codex", "grok":
		value := map[string]any{"command": e.command, "args": []any{"mcp"}, "env": e.envMap(), "enabled": true}
		return value, "[mcp_servers." + MCPServerName + "]\n" + e.tomlTableBody()
	case "muse":
		return e.museServer(), ""
	case "opencode":
		if opencodeV2 {
			return e.opencodeV2Server(), ""
		}
		return e.opencodeServer(), ""
	default:
		return e.claudeServer(), ""
	}
}
