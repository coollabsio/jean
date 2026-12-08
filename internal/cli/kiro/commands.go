package kiro

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Kiro status, auth, model and agent commands. Install, release and
// uninstall commands are in install.go.

const (
	authTimeout   = 8 * time.Second
	modelsTimeout = 15 * time.Second
)

type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
	TimedOut      bool    `json:"timedOut"`
}

type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"packageManager"`
}

// ModelInfo is one Kiro model. ID is Kiro's bare id ("auto"); the frontend
// namespaces it as "kiro/<id>".
type ModelInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"isDefault"`
}

type AgentInfo struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	IsDefault   bool    `json:"isDefault"`
}

type InstallCommand struct {
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

func init() {
	noArgs("check_kiro_cli_installed", func(_ context.Context, rt *core.Runtime) (any, error) {
		return checkInstalled(rt), nil
	})
	noArgs("detect_kiro_in_path", func(_ context.Context, rt *core.Runtime) (any, error) {
		return detectInPath(rt), nil
	})
	noArgs("check_kiro_cli_auth", func(_ context.Context, rt *core.Runtime) (any, error) {
		return checkAuth(rt), nil
	})
	noArgs("list_kiro_models", func(_ context.Context, rt *core.Runtime) (any, error) {
		return listModels(rt), nil
	})
	noArgs("list_kiro_agents", func(_ context.Context, rt *core.Runtime) (any, error) {
		return listAgents(rt), nil
	})
	noArgs("get_available_kiro_versions", func(ctx context.Context, _ *core.Runtime) (any, error) {
		return availableVersions(ctx)
	})
	core.Register("check_kiro_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := requiredString(raw, "version")
		if err != nil {
			return nil, err
		}
		return versionExists(ctx, version)
	})
	noArgs("get_kiro_cli_binary_path", func(_ context.Context, rt *core.Runtime) (any, error) {
		return BinaryPath(rt), nil
	})
	noArgs("get_kiro_install_command", func(context.Context, *core.Runtime) (any, error) {
		return installCommand(), nil
	})
	core.Register("install_kiro_cli", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		// The official installer always installs the current release.
		if _, err := optionalString(raw, "version"); err != nil {
			return nil, err
		}
		return nil, install(ctx, rt, "install")
	})
	noArgs("update_kiro_cli", func(ctx context.Context, rt *core.Runtime) (any, error) {
		return nil, install(ctx, rt, "update")
	})
	noArgs("uninstall_kiro_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		return nil, uninstall(rt)
	})
}

func noArgs(name string, fn func(context.Context, *core.Runtime) (any, error)) {
	core.Register(name, func(ctx context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return fn(ctx, rt)
	})
}

// requiredString reads the required string argument key.
func requiredString(raw json.RawMessage, key string) (string, error) {
	var args map[string]json.RawMessage
	_ = json.Unmarshal(raw, &args)
	v, ok := args[key]
	if !ok {
		return "", fmt.Errorf("Missing field: %s", key)
	}
	if string(v) == "null" {
		return "", fmt.Errorf("Invalid field '%s': invalid type: null, expected a string", key)
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return s, nil
}

// optionalString reads the optional string argument key; absent and null
// both give "".
func optionalString(raw json.RawMessage, key string) (string, error) {
	var args map[string]json.RawMessage
	_ = json.Unmarshal(raw, &args)
	v, ok := args[key]
	if !ok || string(v) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return s, nil
}

// cmdOutput is a finished command. A nil *cmdOutput means it timed out.
type cmdOutput struct {
	stdout, stderr []byte
	success        bool
}

// runWithTimeout runs cmd with stdin closed and kills its process tree after
// timeout.
func runWithTimeout(cmd *exec.Cmd, timeout time.Duration) (*cmdOutput, error) {
	out, err := platform.OutputWithTimeout(cmd, timeout)
	if err != nil {
		return nil, err
	}
	if out.TimedOut {
		return nil, nil
	}
	return &cmdOutput{stdout: out.Stdout, stderr: out.Stderr, success: cmd.ProcessState.Success()}, nil
}

// runCLI runs the Kiro CLI and returns its output only when it exited 0.
func runCLI(binary string, timeout time.Duration, args ...string) ([]byte, bool) {
	out, err := runWithTimeout(platform.CLICommand(binary, "", args...), timeout)
	if err != nil || out == nil || !out.success {
		return nil, false
	}
	return out.stdout, true
}

func parseVersion(stdout []byte) *string {
	for _, part := range strings.Fields(string(stdout)) {
		if !strings.ContainsAny(part, "0123456789") {
			continue
		}
		version := strings.TrimSpace(strings.TrimLeft(part, "v"))
		if !strings.ContainsAny(version, "0123456789") {
			return nil
		}
		return &version
	}
	return nil
}

func cliVersion(binary string) *string {
	stdout, ok := runCLI(binary, authTimeout, "--version")
	if !ok {
		return nil
	}
	return parseVersion(stdout)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return CLIStatus{}
	}
	return CLIStatus{Installed: true, Version: cliVersion(binary), Path: &binary}
}

func detectInPath(rt *core.Runtime) PathDetection {
	binary, ok := FindSystemBinary(rt)
	if !ok {
		return PathDetection{}
	}
	return PathDetection{
		Found:          true,
		Path:           &binary,
		Version:        cliVersion(binary),
		PackageManager: core.OptionalString(platform.DetectPackageManager(binary)),
	}
}

// IsCLIAuthenticated runs a bounded `kiro-cli whoami`. Any failure or
// timeout reads as not logged in.
func IsCLIAuthenticated(rt *core.Runtime) bool {
	return checkAuth(rt).Authenticated
}

func authError(msg string) AuthStatus {
	return AuthStatus{Error: &msg}
}

// checkAuth runs `kiro-cli whoami --format json`. It reports not installed,
// timed out, run failures and not logged in through Error.
func checkAuth(rt *core.Runtime) AuthStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return authError("Kiro CLI not installed")
	}
	out, err := runWithTimeout(platform.CLICommand(binary, "", "whoami", "--format", "json"), authTimeout)
	if err != nil {
		return authError(fmt.Sprintf("Failed to run Kiro CLI: %v", err))
	}
	if out == nil {
		status := authError("Kiro auth check timed out")
		status.TimedOut = true
		return status
	}
	if !out.success {
		return authError("Not authenticated. Run `kiro-cli login`.")
	}
	return parseAuthStatus(string(out.stdout))
}

// lookup returns the value of the first key present in v.
func lookup(v any, keys ...string) (any, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	for _, key := range keys {
		if value, ok := obj[key]; ok {
			return value, true
		}
	}
	return nil, false
}

// lookupString returns the first of keys whose value is a string.
func lookupString(v any, keys ...string) (string, bool) {
	for _, key := range keys {
		value, _ := lookup(v, key)
		if s, ok := value.(string); ok {
			return s, true
		}
	}
	return "", false
}

// lookupBool returns the first of keys whose value is a bool.
func lookupBool(v any, keys ...string) (bool, bool) {
	for _, key := range keys {
		value, _ := lookup(v, key)
		if b, ok := value.(bool); ok {
			return b, true
		}
	}
	return false, false
}

func parseAuthStatus(output string) AuthStatus {
	trimmed := strings.TrimSpace(output)
	var value any
	if json.Unmarshal([]byte(trimmed), &value) == nil {
		authenticated, ok := lookupBool(value, "authenticated", "logged_in", "session_status")
		if !ok {
			authenticated = hasIdentity(value, "user", "email", "identity", "profile")
		}
		status := AuthStatus{Authenticated: authenticated}
		if msg, ok := lookupString(value, "error", "message"); ok && strings.TrimSpace(msg) != "" && !authenticated {
			status.Error = &msg
		}
		return status
	}

	lower := strings.ToLower(trimmed)
	authenticated := !strings.Contains(lower, "not logged in") &&
		!strings.Contains(lower, "not signed in") &&
		!strings.Contains(lower, "login to") &&
		(strings.Contains(lower, "logged in") ||
			strings.Contains(lower, "signed in") ||
			strings.Contains(lower, "authenticated") ||
			strings.Contains(trimmed, "Email:")) ||
		trimmed != "" && (strings.Contains(lower, "email:") || strings.Contains(lower, "profile:"))
	status := AuthStatus{Authenticated: authenticated}
	if !authenticated && trimmed != "" {
		status.Error = &trimmed
	}
	return status
}

func hasIdentity(value any, keys ...string) bool {
	for _, key := range keys {
		identity, _ := lookup(value, key)
		switch identity := identity.(type) {
		case string:
			if strings.TrimSpace(identity) != "" {
				return true
			}
		case map[string]any:
			if len(identity) > 0 {
				return true
			}
		}
	}
	return false
}

func listModels(rt *core.Runtime) []ModelInfo {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return []ModelInfo{}
	}
	stdout, ok := runCLI(binary, modelsTimeout, "chat", "--list-models", "--format", "json")
	if !ok {
		return []ModelInfo{}
	}
	return parseModelsJSON(string(stdout))
}

// parseModelsJSON parses `kiro-cli chat --list-models --format json`:
// {"models":[{"model_id","model_name",...}],"default_model":"auto"}. It also
// accepts a bare array, an id-keyed object, and one id per line.
func parseModelsJSON(output string) []ModelInfo {
	trimmed := strings.TrimSpace(output)
	var value any
	if json.Unmarshal([]byte(trimmed), &value) == nil {
		defaultModel, _ := lookupString(value, "default_model", "defaultModel")
		source, ok := lookup(value, "models", "modelList")
		if !ok {
			source = value
		}
		switch source := source.(type) {
		case []any:
			models := []ModelInfo{}
			for _, item := range source {
				id, ok := lookupString(item, "model_id", "id", "modelId", "model_name", "name")
				if !ok {
					continue
				}
				label, ok := lookupString(item, "label", "displayName", "model_name", "name")
				if !ok {
					label = id
				}
				isDefault, _ := lookupBool(item, "is_default", "default")
				models = append(models, ModelInfo{ID: id, Label: label, IsDefault: isDefault || id == defaultModel})
			}
			return models
		case map[string]any:
			ids := make([]string, 0, len(source))
			for id := range source {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			models := make([]ModelInfo, 0, len(ids))
			for _, id := range ids {
				label, ok := lookupString(source[id], "label", "model_name", "name")
				if !ok {
					label = id
				}
				models = append(models, ModelInfo{ID: id, Label: label, IsDefault: id == defaultModel})
			}
			return models
		}
	}
	models := []ModelInfo{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(strings.ToLower(line), "models") {
			continue
		}
		models = append(models, ModelInfo{ID: line, Label: line})
	}
	return models
}

func listAgents(rt *core.Runtime) []AgentInfo {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return []AgentInfo{}
	}
	// `kiro-cli agent list` only prints text (no --format json).
	stdout, ok := runCLI(binary, modelsTimeout, "agent", "list")
	if !ok {
		return []AgentInfo{}
	}
	return parseAgentsText(string(stdout))
}

// stripANSI removes ANSI escape sequences: ESC up to and including the next
// ASCII letter.
func stripANSI(input string) string {
	var out strings.Builder
	out.Grow(len(input))
	skipping := false
	for _, ch := range input {
		switch {
		case ch == '\x1b':
			skipping = true
		case skipping:
			if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' {
				skipping = false
			}
		default:
			out.WriteRune(ch)
		}
	}
	return out.String()
}

// continuationIndent is the indent from which a line continues the previous
// agent's wrapped description. Agent rows are indented 0 (with "* ") or 2.
const continuationIndent = 8

// parseAgentsText parses `kiro-cli agent list`: rows of
// [* ]name  scope  description, separated by runs of 2+ spaces, after the
// "Workspace:" and "Global:" header lines. "* " marks the default agent.
func parseAgentsText(output string) []AgentInfo {
	agents := []AgentInfo{}
	for _, raw := range strings.Split(stripANSI(output), "\n") {
		raw = strings.TrimRight(raw, "\r")
		if len(raw)-len(strings.TrimLeft(raw, " \t")) >= continuationIndent {
			continue
		}
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "Workspace:") || strings.HasPrefix(line, "Global:") {
			continue
		}
		rest, isDefault := strings.CutPrefix(line, "* ")
		rest = strings.TrimLeft(rest, " \t")
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		name := fields[0]
		var columns []string
		for _, column := range strings.Split(strings.TrimLeft(rest[len(name):], " \t"), "  ") {
			if column = strings.TrimSpace(column); column != "" {
				columns = append(columns, column)
			}
		}
		agent := AgentInfo{Name: name, IsDefault: isDefault}
		// columns[0] is the scope (Global, Workspace, (Built-in)).
		if len(columns) > 1 {
			description := strings.Join(columns[1:], "  ")
			agent.Description = &description
		}
		agents = append(agents, agent)
	}
	return agents
}

// installScript is the official installer. It is a constant, never built
// from user input; tests replace it.
var installScript = "curl -fsSL " + installURL + " | bash"

const installURL = "https://cli.kiro.dev/install"

func installCommand() InstallCommand {
	return InstallCommand{
		Command:     "sh",
		Args:        []string{"-c", installScript},
		Description: "Install Kiro CLI with the official installer",
	}
}

// hostCanRunInstaller reports whether the shell installer can run: anywhere
// but Windows, and on Windows only through WSL.
func hostCanRunInstaller() bool {
	return runtime.GOOS != "windows" || platform.GetWSLConfig().Enabled
}
