package jeanmcp

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/cli/devin"
	"github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/cli/opencode"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// RemoteRequest is RemoteMcpRequest: an HTTP MCP endpoint to add to CLI configs.
type RemoteRequest struct {
	URL      string            `json:"url"`
	Name     *string           `json:"name"`
	Backends []string          `json:"backends"`
	Headers  map[string]string `json:"headers"`
}

// RemoteResult is RemoteMcpResult, one per backend.
type RemoteResult struct {
	Backend string `json:"backend"`
	Name    string `json:"name"`
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// AddRemoteMCPServer adds an HTTP MCP server to each requested backend's config.
func AddRemoteMCPServer(rt *core.Runtime, request RemoteRequest) ([]RemoteResult, error) {
	endpoint, host, err := parseRemoteURL(request.URL)
	if err != nil {
		return nil, err
	}
	name, _, _ := strings.Cut(host, ".")
	if request.Name != nil && strings.TrimSpace(*request.Name) != "" {
		name = strings.TrimSpace(*request.Name)
	}
	if len(name) > 100 || !isServerName(name) {
		return nil, errors.New("Server name must contain only letters, numbers, hyphens, or underscores")
	}
	if len(request.Backends) == 0 {
		return nil, errors.New("Select at least one harness")
	}
	opencodeV2 := contains(request.Backends, "opencode") && opencode.IsV2(rt)
	home, err := homeDir()
	if err != nil {
		return nil, err
	}
	results := make([]RemoteResult, 0, len(request.Backends))
	for _, backend := range request.Backends {
		err := func() error {
			path, key, err := remoteConfigTarget(home, backend, opencodeV2)
			if err != nil {
				return err
			}
			return installRemoteAt(path, key, backend, name, endpoint, request.Headers)
		}()
		r := RemoteResult{Backend: backend, Name: name, Success: err == nil, Message: "Added. Start a new session to use this server."}
		if err != nil {
			r.Message = err.Error()
		}
		results = append(results, r)
	}
	return results, nil
}

// parseRemoteURL accepts only an http or https URL with a host, without
// credentials or a fragment, and returns it normalized (lowercase scheme and host, "/" for an empty path)
// with its host.
func parseRemoteURL(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Opaque != "" && (u.Scheme == "http" || u.Scheme == "https") {
		return "", "", errors.New("Enter a valid HTTP endpoint")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	special := u.Scheme == "http" || u.Scheme == "https"
	if special && u.Hostname() == "" {
		return "", "", errors.New("Enter a valid HTTP endpoint")
	}
	if !special || u.User != nil || strings.Contains(trimmed, "#") {
		return "", "", errors.New("Use an HTTP or HTTPS endpoint without credentials or a fragment")
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), u.Hostname(), nil
}

func isServerName(name string) bool {
	for i := 0; i < len(name); i++ {
		if !isBareKeyByte(name[i]) {
			return false
		}
	}
	return true
}

func remoteConfigTarget(home, backend string, opencodeV2 bool) (string, string, error) {
	switch backend {
	case "claude":
		return filepath.Join(home, ".claude.json"), "mcpServers", nil
	case "codex":
		return filepath.Join(home, ".codex", "config.toml"), "mcp_servers", nil
	case "grok":
		return filepath.Join(home, ".grok", "config.toml"), "mcp_servers", nil
	case "cursor":
		return filepath.Join(home, ".cursor", "mcp.json"), "mcpServers", nil
	case "kimi":
		return filepath.Join(home, ".kimi-code", "mcp.json"), "mcpServers", nil
	case "antigravity":
		return filepath.Join(home, ".gemini", "config", "mcp_config.json"), "mcpServers", nil
	case "devin":
		dir, ok := devin.UserConfigDir()
		if !ok {
			return "", "", errors.New("Devin config directory unavailable")
		}
		return filepath.Join(dir, "mcp_config.json"), "mcpServers", nil
	case "muse":
		path := muse.SettingsPath()
		if path == "" {
			return "", "", errors.New("Muse config directory unavailable")
		}
		return path, "mcp_servers", nil
	case "opencode":
		key := OPENCODE_V1_MCP_KEY
		if opencodeV2 {
			key = OPENCODE_V2_MCP_KEY
		}
		return findOpencodeConfigPath(home), key, nil
	}
	return "", "", fmt.Errorf("%s does not support endpoint setup", backend)
}

func isTOMLBackend(backend string) bool { return backend == "codex" || backend == "grok" }

func alreadyExists(name string) error {
	return fmt.Errorf("Server %s already exists. Choose another name.", name)
}

func installRemoteAt(path, key, backend, name, endpoint string, headers map[string]string) error {
	target, err := platform.ResolveWriteTarget(path)
	if err != nil {
		return err
	}
	return withConfigLock(target, func() error {
		content, err := readOptional(target)
		if err != nil {
			return err
		}
		var updated string
		if isTOMLBackend(backend) {
			updated, err = installRemoteTOML(content, key, backend, name, endpoint, headers)
		} else {
			updated, err = installRemoteJSONC(content, key, backend, name, endpoint, headers)
		}
		if err != nil {
			return err
		}
		_, err = platform.WriteFileAtomicallyWithBackup(target, []byte(updated))
		return err
	})
}

func installRemoteTOML(content, key, backend, name, endpoint string, headers map[string]string) (string, error) {
	headersKey := "http_headers"
	if backend == "grok" {
		headersKey = "headers"
	}
	block := "[" + tomlKey(key) + "." + tomlKey(name) + "]\nurl = " + tomlQuote(endpoint) + "\n"
	value := map[string]any{"url": endpoint}
	if len(headers) > 0 {
		block += "\n[" + tomlKey(key) + "." + tomlKey(name) + "." + headersKey + "]\n"
		values := map[string]any{}
		for _, k := range sortedKeys(headers) {
			block += tomlKey(k) + " = " + tomlQuote(headers[k]) + "\n"
			values[k] = headers[k]
		}
		value[headersKey] = values
	}
	created := false
	out, err := editTOML(content, func(doc map[string]any) error {
		existing, exists := doc[key]
		if container, ok := existing.(map[string]any); ok {
			if _, dup := container[name]; dup {
				return alreadyExists(name)
			}
			container[name] = value
			return nil
		}
		if exists {
			return fmt.Errorf("%s must be a table", key)
		}
		doc[key] = map[string]any{name: value}
		created = true
		return nil
	}, func(src string) string {
		if created {
			return replaceTOMLTable(src, key, name, containerHeader(key)+block)
		}
		return replaceTOMLTable(src, key, name, block)
	})
	var perr *tomlParseError
	if errors.As(err, &perr) {
		return "", perr.err
	}
	return out, err
}

func installRemoteJSONC(content, key, backend, name, endpoint string, headers map[string]string) (string, error) {
	source := content
	if strings.TrimSpace(content) == "" {
		source = "{}"
	}
	parsed, err := parseJSONC(source)
	if err != nil {
		return "", err
	}
	container := parsed
	for _, segment := range strings.Split(key, ".") {
		obj, _ := container.(map[string]any)
		container = obj[segment]
	}
	if obj, ok := container.(map[string]any); ok {
		if _, dup := obj[name]; dup {
			return "", alreadyExists(name)
		}
	}
	var value map[string]any
	switch {
	case backend == "opencode" && key == OPENCODE_V2_MCP_KEY:
		value = map[string]any{"type": "remote", "url": endpoint}
	case backend == "opencode":
		value = map[string]any{"type": "remote", "url": endpoint, "enabled": true}
	case backend == "antigravity":
		value = map[string]any{"serverUrl": endpoint}
	case backend == "muse":
		value = map[string]any{"transport": "streamable_http", "url": endpoint}
	case backend == "cursor" || backend == "kimi":
		value = map[string]any{"url": endpoint}
	default:
		value = map[string]any{"type": "http", "url": endpoint}
	}
	if len(headers) > 0 {
		value["headers"] = headers
	}
	if backend == "muse" && strings.TrimSpace(content) == "" {
		source = `{"schema_version":1}`
	}
	return patchJSONCObjectProperty(source, key, name, value)
}

// RemoveMCPServer removes a server from one backend's user config and returns
// the config path.
func RemoveMCPServer(backend, name string) (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	// OpenCode removal clears both the 1.x and 2.x shapes, so the key is unused there.
	path, key, err := remoteConfigTarget(home, backend, false)
	if err != nil {
		return "", err
	}
	if err := removeServerAt(path, key, backend, name); err != nil {
		return "", err
	}
	return path, nil
}

func removeServerAt(path, key, backend, name string) error {
	target, err := platform.ResolveWriteTarget(path)
	if err != nil {
		return err
	}
	notFound := fmt.Errorf("Server %s is not in %s. Remove it with the %s CLI.", name, target, backend)
	return withConfigLock(target, func() error {
		content, err := readOptional(target)
		if err != nil {
			return err
		}
		var updated string
		var found bool
		switch {
		case isTOMLBackend(backend):
			updated, found, err = removeTOMLTable(content, key, name)
			var perr *tomlParseError
			if errors.As(err, &perr) {
				err = perr.err
			}
		case backend == "opencode":
			updated, found, err = removeOpencodeServer(content, name)
		default:
			updated, found, err = removeJSONCObjectProperty(content, key, name)
		}
		if err != nil {
			return err
		}
		if !found {
			return notFound
		}
		_, err = platform.WriteFileAtomicallyWithBackup(target, []byte(updated))
		return err
	})
}

// removeOpencodeServer removes name from both OpenCode shapes: 2.x
// `mcp.servers.<name>` and 1.x `mcp.<name>`. The 2.x reserved keys under `mcp`
// are never removed as 1.x servers. found is false when neither shape holds it.
func removeOpencodeServer(input, name string) (string, bool, error) {
	v2, v2Found, err := removeJSONCObjectProperty(input, OPENCODE_V2_MCP_KEY, name)
	if err != nil {
		return "", false, err
	}
	current := input
	if v2Found {
		current = v2
	}
	if name != "servers" && name != "timeout" {
		v1, v1Found, err := removeJSONCObjectProperty(current, OPENCODE_V1_MCP_KEY, name)
		if err != nil {
			return "", false, err
		}
		if v1Found {
			return v1, true, nil
		}
	}
	return v2, v2Found, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
