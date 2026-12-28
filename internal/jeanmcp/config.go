package jeanmcp

// Safe installers for Jean's own MCP server in third-party CLI configs.
//
// The writers are intentionally narrow:
//   - Codex/Grok TOML is edited at the text level (tomledit.go) so comments
//     and order outside our table survive.
//   - JSON/JSONC configs are patched by source spans (jsonc.go) so unrelated
//     comments survive.
//   - Every write is backed up, validated, and committed via same-directory rename.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/cli/devin"
	"github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/cli/opencode"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	toml "github.com/pelletier/go-toml/v2"
)

// Environment names and the stdio flag shared with the MCP stdio proxy.
const (
	JEAN_MCP_STDIO_ARG   = "--jean-mcp-stdio"
	JEAN_MCP_SOCKET_ENV  = "JEAN_MCP_SOCKET"
	JEAN_MCP_TOKEN_ENV   = "JEAN_MCP_TOKEN"
	JEAN_MCP_SESSION_ENV = "JEAN_MCP_SESSION"
	JEAN_MCP_DEPTH_ENV   = "JEAN_MCP_DEPTH"
	JEAN_MCP_MODE_ENV    = "JEAN_MCP_MODE"
)

// Container keys for OpenCode MCP servers: 1.x `mcp.<name>`, 2.x `mcp.servers.<name>`.
const (
	OPENCODE_V1_MCP_KEY = "mcp"
	OPENCODE_V2_MCP_KEY = "mcp.servers"
)

// BuildMode is "dev" or "prod". A plain `go build`/`go run` is "dev", so a local build never rewrites the
// user's real prod `jean` MCP entry. Release builds set it with
// -ldflags "-X github.com/coollabsio/jean/internal/jeanmcp.BuildMode=prod"
// (`bun run mygo:build` does this through MYGO_LDFLAGS).
var BuildMode = "dev"

// Mode is JeanMcpInstallMode. It serializes as "dev" or "prod".
type Mode string

const (
	ModeDev  Mode = "dev"
	ModeProd Mode = "prod"
)

// CurrentMode is the mode of this build (see BuildMode).
func CurrentMode() Mode {
	if BuildMode == "prod" {
		return ModeProd
	}
	return ModeDev
}

func modeFromOption(value *string) (Mode, error) {
	if value == nil || *value == "current" {
		return CurrentMode(), nil
	}
	switch *value {
	case "dev":
		return ModeDev, nil
	case "prod":
		return ModeProd, nil
	}
	return "", fmt.Errorf("Unsupported Jean MCP install mode: %s", *value)
}

func (m Mode) String() string { return string(m) }

// ServerName is the MCP server name Jean installs for this mode.
func (m Mode) ServerName() string {
	if m == ModeDev {
		return "jean-dev"
	}
	return "jean"
}

func (m Mode) sessionLabel() string {
	if m == ModeDev {
		return "manual-dev"
	}
	return "manual-prod"
}

// Entry is JeanMcpEntry: everything a CLI config needs to launch Jean's stdio proxy.
type Entry struct {
	Mode       Mode
	ServerName string
	Command    string
	Socket     string
	Token      string
}

// Env is the environment the stdio proxy reads.
func (e Entry) Env() map[string]any {
	return map[string]any{
		JEAN_MCP_SOCKET_ENV:  e.Socket,
		JEAN_MCP_TOKEN_ENV:   e.Token,
		JEAN_MCP_SESSION_ENV: e.Mode.sessionLabel(),
		JEAN_MCP_DEPTH_ENV:   "0",
		JEAN_MCP_MODE_ENV:    e.Mode.String(),
	}
}

func (e Entry) ClaudeServerJSON() map[string]any {
	return map[string]any{
		"type":    "stdio",
		"command": e.Command,
		"args":    []any{JEAN_MCP_STDIO_ARG},
		"env":     e.Env(),
	}
}

func (e Entry) CursorServerJSON() map[string]any { return e.ClaudeServerJSON() }

// KimiServerJSON: Kimi Code uses Claude-style `mcpServers` JSON at ~/.kimi-code/mcp.json.
func (e Entry) KimiServerJSON() map[string]any { return e.ClaudeServerJSON() }

func (e Entry) OpencodeServerJSON() map[string]any {
	return map[string]any{
		"type":        "local",
		"command":     []any{e.Command, JEAN_MCP_STDIO_ARG},
		"enabled":     true,
		"environment": e.Env(),
	}
}

// OpencodeV2ServerJSON is the 1.x entry minus `enabled` (2.x uses `disabled`).
func (e Entry) OpencodeV2ServerJSON() map[string]any {
	v := e.OpencodeServerJSON()
	delete(v, "enabled")
	return v
}

// MuseServerJSON is `mcp_servers.<name>` in ~/.config/muse/settings.json.
func (e Entry) MuseServerJSON() map[string]any {
	return map[string]any{
		"transport": "stdio",
		"command":   e.Command,
		"args":      []any{JEAN_MCP_STDIO_ARG},
		"env":       e.Env(),
		"enabled":   true,
	}
}

func (e Entry) ClaudeSnippet() string {
	return prettyJSON(map[string]any{"mcpServers": map[string]any{e.ServerName: e.ClaudeServerJSON()}})
}

func (e Entry) CursorSnippet() string {
	return prettyJSON(map[string]any{"mcpServers": map[string]any{e.ServerName: e.CursorServerJSON()}})
}

func (e Entry) OpencodeSnippet() string {
	return prettyJSON(map[string]any{"mcp": map[string]any{e.ServerName: e.OpencodeServerJSON()}})
}

func (e Entry) KimiSnippet() string { return e.ClaudeSnippet() }

func (e Entry) MuseSnippet() string {
	return prettyJSON(map[string]any{"mcp_servers": map[string]any{e.ServerName: e.MuseServerJSON()}})
}

func (e Entry) CodexSnippet() string {
	return fmt.Sprintf(
		"[mcp_servers.%s]\ncommand = \"%s\"\nargs = [\"%s\"]\nenv = { %s = \"%s\", %s = \"%s\", %s = \"%s\", %s = \"0\", %s = \"%s\" }\nenabled = true\n",
		e.ServerName,
		escapeTOMLString(e.Command),
		JEAN_MCP_STDIO_ARG,
		JEAN_MCP_SOCKET_ENV, escapeTOMLString(e.Socket),
		JEAN_MCP_TOKEN_ENV, escapeTOMLString(e.Token),
		JEAN_MCP_SESSION_ENV, e.Mode.sessionLabel(),
		JEAN_MCP_DEPTH_ENV,
		JEAN_MCP_MODE_ENV, e.Mode.String(),
	)
}

// GrokSnippet: Grok uses the same `[mcp_servers.<name>]` TOML shape as Codex.
func (e Entry) GrokSnippet() string { return e.CodexSnippet() }

// codexTable is the `[mcp_servers.<name>]` block the TOML installer writes
// (toml_edit's rendering of codex_table_item) and the value it decodes to.
func (e Entry) codexTable() (block string, value map[string]any) {
	env := e.Env()
	block = "[mcp_servers." + tomlKey(e.ServerName) + "]\n" +
		"command = " + tomlQuote(e.Command) + "\n" +
		"args = [" + tomlQuote(JEAN_MCP_STDIO_ARG) + "]\n" +
		"env = { " +
		JEAN_MCP_SOCKET_ENV + " = " + tomlQuote(e.Socket) + ", " +
		JEAN_MCP_TOKEN_ENV + " = " + tomlQuote(e.Token) + ", " +
		JEAN_MCP_SESSION_ENV + " = " + tomlQuote(e.Mode.sessionLabel()) + ", " +
		JEAN_MCP_DEPTH_ENV + " = \"0\", " +
		JEAN_MCP_MODE_ENV + " = " + tomlQuote(e.Mode.String()) + " }\n" +
		"enabled = true\n"
	value = map[string]any{
		"command": e.Command,
		"args":    []any{JEAN_MCP_STDIO_ARG},
		"env":     env,
		"enabled": true,
	}
	return block, value
}

// InstallResult is JeanMcpInstallResult.
type InstallResult struct {
	Backend    string  `json:"backend"`
	Status     string  `json:"status"`
	Path       *string `json:"path"`
	BackupPath *string `json:"backupPath"`
	ServerName string  `json:"serverName"`
	Mode       Mode    `json:"mode"`
	Message    string  `json:"message"`
}

// SocketStatus is what jean_mcp_socket::get_socket_status returns.
type SocketStatus struct {
	Running    bool
	SocketPath *string
	Token      *string
}

var (
	socketStatusMu sync.RWMutex
	socketStatusFn func(ctx context.Context, rt *core.Runtime) SocketStatus
)

// SetSocketStatus installs the Jean MCP socket status reader. The MCP socket
// package (wave 3b) calls it from init(). Without it the socket counts as
// not running.
func SetSocketStatus(fn func(ctx context.Context, rt *core.Runtime) SocketStatus) {
	socketStatusMu.Lock()
	socketStatusFn = fn
	socketStatusMu.Unlock()
}

func socketStatus(ctx context.Context, rt *core.Runtime) SocketStatus {
	socketStatusMu.RLock()
	fn := socketStatusFn
	socketStatusMu.RUnlock()
	if fn == nil {
		return SocketStatus{}
	}
	return fn(ctx, rt)
}

// CodexSessionConfigOverrides: Codex threads share the persistent
// ~/.codex/config.toml Jean MCP entry, whose session env is a fixed label.
// These per-thread config overrides give Jean MCP the real calling session and
// its proof. nil when the config has no Jean entry for the current mode.
func CodexSessionConfigOverrides(sessionID string) map[string]any {
	server := codexServerKey()
	if server == "" {
		return nil
	}
	return map[string]any{
		server + ".env." + JEAN_MCP_SESSION_ENV: sessionID,
		server + ".env." + JEAN_MCP_TOKEN_ENV:   mcpauth.SessionToken(sessionID),
	}
}

// CodexTerminalConfigOverride makes a Codex CLI in a Jean terminal pass the
// session's identity from its own environment to Jean MCP. A value on the
// command line would show the session token in the process list.
// https://developers.openai.com/codex/mcp
func CodexTerminalConfigOverride() (key string, value any, ok bool) {
	server := codexServerKey()
	if server == "" {
		return "", nil, false
	}
	return server + ".env_vars", []string{mcpauth.SessionIDEnv, mcpauth.SessionProofEnv}, true
}

// codexServerKey is the config key of Jean's entry in ~/.codex/config.toml, ""
// when there is none.
func codexServerKey() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return codexServerKeyAt(filepath.Join(home, ".codex", "config.toml"), CurrentMode().ServerName())
}

func codexServerKeyAt(path, serverName string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var doc map[string]any
	if toml.Unmarshal(data, &doc) != nil {
		return ""
	}
	servers, _ := doc["mcp_servers"].(map[string]any)
	if _, found := servers[serverName]; !found {
		return ""
	}
	return "mcp_servers." + serverName
}

// GetStableLauncherCommand is the command CLI configs use to start Jean's
// stdio proxy. Container launchers (AppImage, Snap, Flatpak) get "jean".
func GetStableLauncherCommand() string {
	exe, err := os.Executable()
	if err != nil || launcherPathIsUnstable(exe, hasContainerLauncherEnv()) {
		return "jean"
	}
	return stableLauncherPath(exe)
}

// stableLauncherPath: Linux appends " (deleted)" when an installer replaces a
// running binary. Child processes must launch the replacement, not the
// unlinked inode.
func stableLauncherPath(exe string) string {
	if replacement, found := strings.CutSuffix(exe, " (deleted)"); found && isLinux {
		if info, err := os.Stat(replacement); err == nil && info.Mode().IsRegular() {
			return replacement
		}
	}
	return exe
}

func launcherPathIsUnstable(path string, hasContainerEnv bool) bool {
	return hasContainerEnv || strings.Contains(path, "/.mount_")
}

func hasContainerLauncherEnv() bool {
	for _, name := range []string{"APPIMAGE", "SNAP", "FLATPAK_ID", "FLATPAK_SANDBOX_DIR"} {
		if _, ok := os.LookupEnv(name); ok {
			return true
		}
	}
	return false
}

func buildCurrentEntry(ctx context.Context, rt *core.Runtime, mode Mode) (Entry, error) {
	status := socketStatus(ctx, rt)
	if !status.Running {
		return Entry{}, errors.New("Jean MCP socket is not running")
	}
	if status.SocketPath == nil {
		return Entry{}, errors.New("Jean MCP socket path is unavailable")
	}
	if status.Token == nil {
		return Entry{}, errors.New("Jean MCP token is unavailable")
	}
	return Entry{
		Mode:       mode,
		ServerName: mode.ServerName(),
		Command:    GetStableLauncherCommand(),
		Socket:     *status.SocketPath,
		Token:      *status.Token,
	}, nil
}

var defaultBackends = []string{"claude", "codex", "opencode", "cursor", "grok", "kimi", "devin", "antigravity", "muse"}

// InstallJeanMCPConfig writes Jean's MCP entry into each backend's config.
// nil backends means every supported backend; nil mode means CurrentMode().
// Startup calls it with nil, nil once the MCP socket runs.
func InstallJeanMCPConfig(ctx context.Context, rt *core.Runtime, backends []string, mode *string) ([]InstallResult, error) {
	m, err := modeFromOption(mode)
	if err != nil {
		return nil, err
	}
	entry, err := buildCurrentEntry(ctx, rt, m)
	if err != nil {
		return nil, err
	}
	if backends == nil {
		backends = defaultBackends
	}
	opencodeV2 := contains(backends, "opencode") && opencode.IsV2(rt)

	results := make([]InstallResult, 0, len(backends))
	for _, backend := range backends {
		path, backup, err := installBackend(backend, entry, opencodeV2)
		r := InstallResult{Backend: backend, ServerName: entry.ServerName, Mode: m}
		if err != nil {
			r.Status, r.Message = "error", err.Error()
		} else {
			r.Status, r.Message = "installed", "Installed "+entry.ServerName
			r.Path = &path
			if backup != "" {
				r.BackupPath = &backup
			}
		}
		results = append(results, r)
	}
	return results, nil
}

// installBackend returns the config path written and its backup ("" for none).
func installBackend(backend string, entry Entry, opencodeV2 bool) (string, string, error) {
	path, err := backendConfigPath(backend)
	if err != nil {
		return "", "", err
	}
	switch backend {
	case "muse":
		return installMuseAt(path, entry)
	case "codex":
		return installTOMLMCPServer(path, entry, "Codex", false)
	case "opencode":
		return installOpencodeAt(path, entry, opencodeV2)
	case "grok":
		// Grok also gates servers via top-level disabled_mcp_servers.
		return installTOMLMCPServer(path, entry, "Grok", true)
	case "antigravity":
		return installAntigravityAt(path, entry)
	default:
		return installJSONCServer(path, "mcpServers", entry, Entry.ClaudeServerJSON)
	}
}

func backendConfigPath(backend string) (string, error) {
	switch backend {
	case "devin":
		dir, ok := devin.UserConfigDir()
		if !ok {
			return "", errors.New("Devin config directory unavailable")
		}
		return filepath.Join(dir, "mcp_config.json"), nil
	case "muse":
		path := muse.SettingsPath()
		if path == "" {
			return "", errors.New("Home directory unavailable")
		}
		return path, nil
	}
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	switch backend {
	case "claude":
		return filepath.Join(home, ".claude.json"), nil
	case "codex", "grok":
		return filepath.Join(home, "."+backend, "config.toml"), nil
	case "opencode":
		return findOpencodeConfigPath(home), nil
	case "cursor":
		return filepath.Join(home, ".cursor", "mcp.json"), nil
	case "kimi":
		return filepath.Join(home, ".kimi-code", "mcp.json"), nil
	case "antigravity":
		return filepath.Join(home, ".gemini", "config", "mcp_config.json"), nil
	default:
		return "", fmt.Errorf("Unsupported MCP config backend: %s", backend)
	}
}

const isLinux = runtime.GOOS == "linux"

func loadPreferences(rt *core.Runtime) (jeanMCPEnabled bool, err error) {
	prefs, err := preferences.Load(rt)
	return prefs.JeanMCPEnabled, err
}

func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("Home directory unavailable")
	}
	return home, nil
}

func installOpencodeAt(path string, entry Entry, opencodeV2 bool) (string, string, error) {
	if opencodeV2 {
		return installJSONCServer(path, OPENCODE_V2_MCP_KEY, entry, Entry.OpencodeV2ServerJSON)
	}
	return installJSONCServer(path, OPENCODE_V1_MCP_KEY, entry, Entry.OpencodeServerJSON)
}

func installAntigravityAt(path string, entry Entry) (string, string, error) {
	return installJSONCServer(path, "mcpServers", entry, Entry.ClaudeServerJSON)
}

// installMuseAt: Muse refuses a settings.json without `schema_version`, so seed it first.
func installMuseAt(path string, entry Entry) (string, string, error) {
	if err := EnsureMuseSettingsFile(path); err != nil {
		return "", "", err
	}
	return installJSONCServer(path, "mcp_servers", entry, Entry.MuseServerJSON)
}

// EnsureMuseSettingsFile seeds an empty or missing Muse settings.json with
// `schema_version`, which Muse requires.
func EnsureMuseSettingsFile(path string) error {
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
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %v", parent, err)
	}
	if err := os.WriteFile(target, []byte("{\n  \"schema_version\": 1\n}\n"), 0o666); err != nil {
		return fmt.Errorf("Failed to write %s: %v", target, err)
	}
	return nil
}

// installJSONCServer sets containerKey.<server name>. containerKey may be a
// dot path ("mcp.servers") for nested containers.
func installJSONCServer(path, containerKey string, entry Entry, serverJSON func(Entry) map[string]any) (string, string, error) {
	target, err := platform.ResolveWriteTarget(path)
	if err != nil {
		return "", "", err
	}
	var backup string
	err = withConfigLock(func() error {
		content, err := readOptional(target)
		if err != nil {
			return err
		}
		value := serverJSON(entry)
		var updated string
		if strings.TrimSpace(content) == "" {
			updated = prettyJSON(nestUnderPath(containerKey, map[string]any{entry.ServerName: value}))
		} else if updated, err = patchJSONCObjectProperty(content, containerKey, entry.ServerName, value); err != nil {
			return err
		}
		if err := validateJSONC(updated, path); err != nil {
			return err
		}
		backup, err = platform.WriteFileAtomicallyWithBackup(target, []byte(updated))
		return err
	})
	if err != nil {
		return "", "", err
	}
	return path, backup, nil
}

func installTOMLMCPServer(path string, entry Entry, label string, clearDisabledList bool) (string, string, error) {
	target, err := platform.ResolveWriteTarget(path)
	if err != nil {
		return "", "", err
	}
	var backup string
	err = withConfigLock(func() error {
		content, err := readOptional(target)
		if err != nil {
			return err
		}
		if strings.TrimSpace(content) == "" {
			content = ""
		}
		block, value := entry.codexTable()
		updated, err := setTOMLTable(content, "mcp_servers", entry.ServerName, block, value, clearDisabledList)
		if err != nil {
			var perr *tomlParseError
			if errors.As(err, &perr) && perr.source == "input" {
				return fmt.Errorf("Failed to parse %s TOML %s: %v", label, path, perr.err)
			}
			if errors.As(err, &perr) {
				return fmt.Errorf("Generated invalid %s TOML: %v", label, perr.err)
			}
			return err
		}
		backup, err = platform.WriteFileAtomicallyWithBackup(target, []byte(updated))
		return err
	})
	if err != nil {
		return "", "", err
	}
	return path, backup, nil
}

// findOpencodeConfigPath: OpenCode's current user config lives under
// ~/.config/opencode. Prefer that over repo/local ~/opencode.json files so
// automatic install updates the same path advertised in the UI and read by
// OpenCode. Falls back to ~/.config/opencode/opencode.json.
func findOpencodeConfigPath(home string) string {
	if path, ok := existingOpencodeConfigPath(home); ok {
		return path
	}
	return filepath.Join(home, ".config", "opencode", "opencode.json")
}

func existingOpencodeConfigPath(home string) (string, bool) {
	for _, dir := range []string{filepath.Join(home, ".config", "opencode"), home} {
		for _, name := range []string{"opencode.jsonc", "opencode.json", "config.json"} {
			p := filepath.Join(dir, name)
			if _, err := os.Stat(p); err == nil {
				return p, true
			}
		}
	}
	return "", false
}

func withConfigLock(fn func() error) error {
	platform.CLIConfigMu.Lock()
	defer platform.CLIConfigMu.Unlock()
	return fn()
}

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

func escapeTOMLString(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `"`, `\"`)
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// --- Commands ---

// Snippet holds the payloads users can paste
// into CLI config files. One-click install writes the same entries.
type Snippet struct {
	Enabled       bool    `json:"enabled"`
	ServerRunning bool    `json:"serverRunning"`
	Mode          Mode    `json:"mode"`
	ServerName    string  `json:"serverName"`
	URL           *string `json:"url"`
	Token         *string `json:"token"`
	Claude        *string `json:"claude"`
	Cursor        *string `json:"cursor"`
	CodexToml     *string `json:"codexToml"`
	GrokToml      *string `json:"grokToml"`
	Kimi          *string `json:"kimi"`
	Muse          *string `json:"muse"`
	OpencodeJSON  *string `json:"opencodeJson"`
}

// getSnippet is get_jean_mcp_config_snippet without the preferences read.
func getSnippet(ctx context.Context, rt *core.Runtime, enabled bool) Snippet {
	status := socketStatus(ctx, rt)
	mode := CurrentMode()
	s := Snippet{
		Enabled:       enabled,
		ServerRunning: status.Running,
		Mode:          mode,
		ServerName:    mode.ServerName(),
		URL:           status.SocketPath,
		Token:         status.Token,
	}
	if !status.Running || status.SocketPath == nil || status.Token == nil {
		return s
	}
	e := Entry{Mode: mode, ServerName: mode.ServerName(), Command: GetStableLauncherCommand(), Socket: *status.SocketPath, Token: *status.Token}
	ptr := func(v string) *string { return &v }
	s.Claude = ptr(e.ClaudeSnippet())
	s.Cursor = ptr(e.CursorSnippet())
	s.CodexToml = ptr(e.CodexSnippet())
	s.GrokToml = ptr(e.GrokSnippet())
	s.Kimi = ptr(e.KimiSnippet())
	s.Muse = ptr(e.MuseSnippet())
	s.OpencodeJSON = ptr(e.OpencodeSnippet())
	return s
}

func init() {
	core.Command("get_jean_mcp_config_snippet", func(ctx context.Context, rt *core.Runtime, _ struct{}) (Snippet, error) {
		prefs, err := loadPreferences(rt)
		if err != nil {
			return Snippet{}, err
		}
		return getSnippet(ctx, rt, prefs), nil
	})
	core.Command("install_jean_mcp_config", func(ctx context.Context, rt *core.Runtime, args struct {
		Backends []string `json:"backends"`
		Mode     *string  `json:"mode"`
	}) ([]InstallResult, error) {
		results, err := InstallJeanMCPConfig(ctx, rt, args.Backends, args.Mode)
		if err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("mcp", "jean-mcp-snippet")
		return results, nil
	})
	core.CommandRequired("add_remote_mcp_server", []string{"request"}, func(ctx context.Context, rt *core.Runtime, args struct {
		Request RemoteRequest `json:"request"`
	}) ([]RemoteResult, error) {
		results, err := AddRemoteMCPServer(rt, args.Request)
		if err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("mcp-servers")
		return results, nil
	})
	core.CommandRequired("remove_mcp_server", []string{"backend", "name"}, func(ctx context.Context, rt *core.Runtime, args struct {
		Backend string `json:"backend"`
		Name    string `json:"name"`
	}) (string, error) {
		path, err := RemoveMCPServer(args.Backend, args.Name)
		if err != nil {
			return "", err
		}
		rt.EmitCacheInvalidation("mcp-servers")
		return path, nil
	})
}
