package grok

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/grok_cli/mcp.rs: MCP discovery and health for Grok.
//
// Grok merges MCP servers from (highest precedence first): project and user
// .grok/config.toml [mcp_servers.*], project .mcp.json, Cursor mcp.json
// (project, user), and ~/.claude.json. Only a per-server `enabled = false`
// (or JSON disabled/enabled) marks a server disabled. The top-level
// disabled_mcp_servers list is not a permanent disable: Jean rewrites it
// around each Grok turn (SyncDisabledForEnabledSet / RestoreDisabledList).
// Plugin, managed gateway, and parent-directory servers come from
// `grok mcp doctor --json` through the chat/mcp external cache.

func init() {
	mcp.RegisterRefresher("grok", func(rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
		out, err := RunDoctor(rt, worktreePath)
		if err != nil {
			return nil, err
		}
		return ParseDoctorServers(out), nil
	})
}

// GetMCPServers lists the MCP servers Grok would load for worktreePath (""
// for none), sorted by name, followed by cached external servers.
func GetMCPServers(worktreePath string) []mcp.ServerInfo {
	byName := map[string]mcp.ServerInfo{}
	home, homeErr := os.UserHomeDir()

	// Lowest priority first so higher scopes overwrite.
	if homeErr == nil {
		collectClaudeJSON(filepath.Join(home, ".claude.json"), worktreePath, byName)
		collectMCPJSONFile(filepath.Join(home, ".cursor", "mcp.json"), "user", byName)
	}
	if worktreePath != "" {
		collectMCPJSONFile(filepath.Join(worktreePath, ".cursor", "mcp.json"), "project", byName)
		collectMCPJSONFile(filepath.Join(worktreePath, ".mcp.json"), "project", byName)
	}
	if homeErr == nil {
		collectTOMLServers(filepath.Join(home, ".grok", "config.toml"), "user", byName)
	}
	if worktreePath != "" {
		collectTOMLServers(filepath.Join(worktreePath, ".grok", "config.toml"), "project", byName)
	}

	servers := make([]mcp.ServerInfo, 0, len(byName))
	for _, server := range byName {
		servers = append(servers, server)
	}
	slices.SortFunc(servers, func(a, b mcp.ServerInfo) int { return strings.Compare(a.Name, b.Name) })
	mcp.Append("grok", worktreePath, &servers)
	return servers
}

// CheckMCPHealth runs `grok mcp doctor --json`, stores its servers in the
// external cache, and returns each server's health.
func CheckMCPHealth(rt *core.Runtime, worktreePath string) (map[string]mcp.HealthStatus, error) {
	out, err := RunDoctor(rt, worktreePath)
	if err != nil {
		return nil, err
	}
	mcp.Store(rt, "grok", worktreePath, ParseDoctorServers(out))
	return ParseDoctorJSON(out), nil
}

// RunDoctor runs `grok mcp doctor --json` in worktreePath ("" for the
// current directory) and returns its stdout.
func RunDoctor(rt *core.Runtime, worktreePath string) (string, error) {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
		return "", errors.New("Grok CLI not installed")
	}
	out, err := runOutput(platform.CLICommand(binary, worktreePath, "mcp", "doctor", "--json"))
	if err != nil {
		return "", fmt.Errorf("Failed to run grok mcp doctor: %w", err)
	}
	// doctor may exit non-zero when servers are unhealthy; still parse stdout.
	stdout := string(out.Stdout)
	if strings.TrimSpace(stdout) == "" && !out.Success {
		return "", fmt.Errorf("grok mcp doctor failed: %s", strings.TrimSpace(string(out.Stderr)))
	}
	return stdout, nil
}

// doctorServers returns the "servers" array of doctor output, or nil.
func doctorServers(output string) []any {
	value, err := decodeJSON([]byte(output))
	if err != nil {
		return nil
	}
	servers, _ := lookup(value, "servers")
	list, _ := servers.([]any)
	return list
}

// ParseDoctorServers lists every server in doctor output, with its source as
// the scope.
func ParseDoctorServers(output string) []mcp.ExternalServer {
	var servers []mcp.ExternalServer
	for _, server := range doctorServers(output) {
		name, ok := asString(lookup(server, "name"))
		if !ok {
			continue
		}
		target, _ := asString(lookup(server, "target"))
		source, ok := asString(lookup(server, "source"))
		if !ok {
			source = "cli"
		}
		servers = append(servers, mcp.ExternalServer{Name: name, Target: target, Scope: source})
	}
	return servers
}

// ParseDoctorJSON maps doctor output to health statuses.
func ParseDoctorJSON(output string) map[string]mcp.HealthStatus {
	statuses := map[string]mcp.HealthStatus{}
	for _, server := range doctorServers(output) {
		name, ok := asString(lookup(server, "name"))
		if !ok {
			continue
		}
		healthy, _ := boolField(server, "healthy")
		checksValue, _ := lookup(server, "checks")
		checks, _ := checksValue.([]any)
		anyCheck := func(match func(label, detail string) bool) bool {
			return slices.ContainsFunc(checks, func(c any) bool {
				label, _ := asString(lookup(c, "label"))
				detail, _ := asString(lookup(c, "detail"))
				return match(label, detail)
			})
		}

		var status mcp.HealthStatus
		switch {
		case healthy:
			status = mcp.Connected
		case anyCheck(func(label, detail string) bool {
			return strings.Contains(label, "disabled") ||
				strings.Contains(detail, "disabled in config") ||
				strings.Contains(detail, "disabled_mcp_servers")
		}):
			status = mcp.Disabled
		case anyCheck(func(label, detail string) bool {
			return strings.Contains(label, "auth") ||
				strings.Contains(detail, "AuthorizationRequired") ||
				strings.Contains(detail, "authentication") ||
				strings.Contains(detail, "Needs authentication")
		}):
			status = mcp.NeedsAuthentication
		case anyCheck(func(label, _ string) bool {
			return strings.Contains(label, "handshake failed") ||
				strings.Contains(label, "could not connect") ||
				strings.Contains(label, "connection") ||
				strings.Contains(label, "failed")
		}):
			status = mcp.CouldNotConnect
		default:
			status = mcp.Unknown
		}
		statuses[name] = status
	}
	return statuses
}

// mcpServersOf returns the "mcpServers" object of a Jean mcpConfig blob.
func mcpServersOf(mcpConfig string) map[string]any {
	value, err := decodeJSON([]byte(mcpConfig))
	if err != nil {
		return nil
	}
	servers, _ := lookup(value, "mcpServers")
	obj, _ := servers.(map[string]any)
	return obj
}

// MCPConfigToACPServers converts a Jean/Claude-style {"mcpServers": {...}}
// blob into the ACP mcpServers array for session/new and session/load.
func MCPConfigToACPServers(mcpConfig string) []map[string]any {
	servers := mcpServersOf(mcpConfig)
	out := []map[string]any{}
	for _, name := range sortedKeys(servers) {
		if entry, ok := configToACPServer(name, servers[name]); ok {
			out = append(out, entry)
		}
	}
	return out
}

// EnabledNamesFromMCPConfig returns the server names in a Jean mcpConfig blob.
func EnabledNamesFromMCPConfig(mcpConfig string) map[string]bool {
	names := map[string]bool{}
	for name := range mcpServersOf(mcpConfig) {
		names[name] = true
	}
	return names
}

func grokConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("Could not resolve home directory")
	}
	return filepath.Join(home, ".grok", "config.toml"), nil
}

// SyncDisabledForEnabledSet rewrites disabled_mcp_servers in
// ~/.grok/config.toml so Grok only auto-loads the servers Jean enabled for
// this turn. Disables of servers Jean does not discover are kept. It returns
// the previous list (nil when there was none) for RestoreDisabledList.
func SyncDisabledForEnabledSet(worktreePath string, desiredEnabled map[string]bool) ([]string, error) {
	configPath, err := grokConfigPath()
	if err != nil {
		return nil, err
	}
	previous, _ := readDisabledList(configPath)
	discovered := map[string]bool{}
	for _, server := range GetMCPServers(worktreePath) {
		discovered[server.Name] = true
	}

	next := map[string]bool{}
	for _, name := range previous {
		if !discovered[name] {
			next[name] = true
		}
	}
	for name := range discovered {
		if !desiredEnabled[name] {
			next[name] = true
		}
	}
	sorted := make([]string, 0, len(next))
	for name := range next {
		sorted = append(sorted, name)
	}
	slices.Sort(sorted)

	if err := writeDisabledList(configPath, sorted); err != nil {
		return nil, err
	}
	return previous, nil
}

// RestoreDisabledList writes back a list SyncDisabledForEnabledSet returned
// (nil writes an empty list).
func RestoreDisabledList(previous []string) error {
	configPath, err := grokConfigPath()
	if err != nil {
		return err
	}
	return writeDisabledList(configPath, previous)
}

func readDisabledList(path string) ([]string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var doc map[string]any
	if toml.Unmarshal(data, &doc) != nil {
		return nil, false
	}
	items, ok := doc["disabled_mcp_servers"].([]any)
	if !ok {
		return nil, false
	}
	names := []string{}
	for _, item := range items {
		if s, ok := item.(string); ok {
			names = append(names, s)
		}
	}
	return names, true
}

// writeDisabledList sets the top-level disabled_mcp_servers key and keeps
// the rest of the file byte for byte, like toml_edit in Rust.
func writeDisabledList(path string, names []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %v", filepath.Dir(path), err)
	}
	var content []byte
	if platform.Exists(path) {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("Failed to read %s: %v", path, err)
		}
		content = data
	}
	updated, err := setRootArray(content, "disabled_mcp_servers", names)
	if err != nil {
		return fmt.Errorf("Failed to parse %s: %v", path, err)
	}
	if err := os.WriteFile(path, updated, 0o644); err != nil {
		return fmt.Errorf("Failed to write %s: %v", path, err)
	}
	return nil
}

// setRootArray sets key = [values...] in the root table of a TOML document.
// An existing root assignment (with its trailing comment) is replaced in
// place; otherwise the line goes after the last root key-value, or at the
// top when the root table has none.
func setRootArray(content []byte, key string, values []string) ([]byte, error) {
	var check map[string]any
	if err := toml.Unmarshal(content, &check); err != nil {
		return nil, err
	}

	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = tomlString(v)
	}
	line := key + " = [" + strings.Join(quoted, ", ") + "]"

	p := unstable.Parser{KeepComments: true}
	p.Reset(content)
	insertAt := 0
	for p.NextExpression() {
		expr := p.Expression()
		if expr.Kind == unstable.Table || expr.Kind == unstable.ArrayTable {
			break
		}
		if expr.Kind != unstable.KeyValue {
			continue
		}
		start, end := int(expr.Raw.Offset), int(expr.Raw.Offset+expr.Raw.Length)
		if comment := expr.Next(); comment != nil && comment.Kind == unstable.Comment {
			end = int(comment.Raw.Offset + comment.Raw.Length)
		}
		if isSingleKey(expr, key) {
			return slices.Concat(content[:start], []byte(line), content[end:]), nil
		}
		insertAt = end
	}
	if err := p.Error(); err != nil {
		return nil, err
	}

	if insertAt == 0 {
		return slices.Concat([]byte(line+"\n"), content), nil
	}
	if nl := strings.IndexByte(string(content[insertAt:]), '\n'); nl >= 0 {
		insertAt += nl + 1
		return slices.Concat(content[:insertAt], []byte(line+"\n"), content[insertAt:]), nil
	}
	return slices.Concat(content, []byte("\n"+line+"\n")), nil
}

func isSingleKey(expr *unstable.Node, key string) bool {
	it := expr.Key()
	if !it.Next() || string(it.Node().Data) != key {
		return false
	}
	return !it.Next()
}

// tomlString quotes s the way toml_edit does by default: a basic string,
// or a literal string when s holds quotes or backslashes but no apostrophe.
func tomlString(s string) string {
	hasControl := strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
	if !strings.ContainsAny(s, `"\`) && !hasControl {
		return `"` + s + `"`
	}
	if !strings.Contains(s, "'") && !hasControl {
		return "'" + s + "'"
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func collectTOMLServers(path, scope string, byName map[string]mcp.ServerInfo) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		log.Printf("Failed to parse Grok config at %s", path)
		return
	}
	servers, ok := doc["mcp_servers"].(map[string]any)
	if !ok {
		return
	}
	for name, value := range servers {
		table, ok := value.(map[string]any)
		if !ok {
			continue
		}
		enabled, isBool := table["enabled"].(bool)
		byName[name] = mcp.ServerInfo{
			Name:     name,
			Config:   compactJSON(tomlToJSON(table)),
			Scope:    scope,
			Disabled: isBool && !enabled,
			Backend:  "grok",
		}
	}
}

// tomlToJSON converts decoded TOML into values that serialize like the Rust
// toml_value_to_json (floats keep a fractional part, datetimes are strings).
func tomlToJSON(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = tomlToJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = tomlToJSON(item)
		}
		return out
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		if v == math.Trunc(v) && math.Abs(v) < 1e16 {
			return json.Number(strconv.FormatFloat(v, 'f', -1, 64) + ".0")
		}
		return v
	case time.Time:
		return v.Format(time.RFC3339Nano)
	case toml.LocalDate:
		return v.String()
	case toml.LocalTime:
		return v.String()
	case toml.LocalDateTime:
		return v.String()
	}
	return value
}

func readJSONFile(path, what string) (any, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	value, err := decodeJSON(data)
	if err != nil {
		log.Printf("Failed to parse %s at %s", what, path)
		return nil, false
	}
	return value, true
}

func boolField(v any, key string) (value, ok bool) {
	raw, present := lookup(v, key)
	if !present {
		return false, false
	}
	value, ok = raw.(bool)
	return value, ok
}

func collectMCPJSONFile(path, scope string, byName map[string]mcp.ServerInfo) {
	value, ok := readJSONFile(path, "MCP JSON")
	if !ok {
		return
	}
	nested, _ := lookup(value, "mcpServers")
	servers, ok := nested.(map[string]any)
	if !ok {
		if servers, ok = value.(map[string]any); !ok {
			return
		}
	}
	for name, config := range servers {
		if _, isObject := config.(map[string]any); !isObject {
			continue
		}
		disabled, _ := boolField(config, "disabled")
		enabled, hasEnabled := boolField(config, "enabled")
		byName[name] = mcp.ServerInfo{
			Name:     name,
			Config:   compactJSON(config),
			Scope:    scope,
			Disabled: disabled || (hasEnabled && !enabled),
			Backend:  "grok",
		}
	}
}

func collectClaudeJSON(path, worktreePath string, byName map[string]mcp.ServerInfo) {
	value, ok := readJSONFile(path, "Claude config")
	if !ok {
		return
	}
	add := func(servers any, scope string) {
		obj, _ := servers.(map[string]any)
		for name, config := range obj {
			if _, isObject := config.(map[string]any); !isObject {
				continue
			}
			disabled, _ := boolField(config, "disabled")
			byName[name] = mcp.ServerInfo{
				Name:     name,
				Config:   compactJSON(config),
				Scope:    scope,
				Disabled: disabled,
				Backend:  "grok",
			}
		}
	}

	userServers, _ := lookup(value, "mcpServers")
	add(userServers, "user")

	if worktreePath == "" {
		return
	}
	projectsValue, _ := lookup(value, "projects")
	projects, ok := projectsValue.(map[string]any)
	if !ok {
		return
	}
	project, ok := projects[worktreePath]
	if !ok {
		project, ok = projects[strings.TrimRight(worktreePath, "/")]
	}
	if !ok {
		return
	}
	projectServers, _ := lookup(project, "mcpServers")
	add(projectServers, "local")
}

// configToACPServer converts a Claude/Cursor/Grok-style server config into an
// ACP McpServer: http/sse when it has a url, stdio otherwise.
func configToACPServer(name string, config any) (map[string]any, bool) {
	obj, ok := config.(map[string]any)
	if !ok {
		return nil, false
	}

	if url, ok := obj["url"].(string); ok && url != "" {
		transport, ok := asString(firstPresent(obj, "type", "transport"))
		if !ok {
			transport = "http"
		}
		acpType := "http"
		if strings.EqualFold(transport, "sse") || strings.HasSuffix(url, "/sse") {
			acpType = "sse"
		}
		return map[string]any{
			"type":    acpType,
			"name":    name,
			"url":     url,
			"headers": nameValueList(obj["headers"]),
		}, true
	}

	// stdio: command as a string, or an OpenCode-style command array.
	var command string
	args := []any{}
	switch cmd := obj["command"].(type) {
	case string:
		command = cmd
		list, _ := obj["args"].([]any)
		for _, arg := range list {
			if s, ok := arg.(string); ok {
				args = append(args, s)
			}
		}
	case []any:
		var parts []any
		for _, part := range cmd {
			if s, ok := part.(string); ok {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return nil, false
		}
		command = parts[0].(string)
		args = append(args, parts[1:]...)
	default:
		return nil, false
	}
	env, _ := firstPresent(obj, "env", "environment")
	return map[string]any{
		"name":    name,
		"command": command,
		"args":    args,
		"env":     nameValueList(env),
	}, true
}

// nameValueList turns {"K": "v"} into [{"name": "K", "value": "v"}]; a
// non-string value becomes "". A non-object gives an empty list.
func nameValueList(value any) []any {
	obj, _ := value.(map[string]any)
	out := []any{}
	for _, name := range sortedKeys(obj) {
		v, _ := obj[name].(string)
		out = append(out, map[string]any{"name": name, "value": v})
	}
	return out
}
