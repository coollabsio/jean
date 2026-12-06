package devin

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

// Port of jean-core/src/devin_cli/commands.rs: status, auth, and model
// commands. Install and release commands are in install.go.

const (
	authTimeout   = 5 * time.Second
	modelsTimeout = 10 * time.Second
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

type ModelInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type InstallCommand struct {
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

func init() {
	noArgs("check_devin_cli_installed", func(_ context.Context, rt *core.Runtime) (any, error) {
		return checkInstalled(rt), nil
	})
	noArgs("detect_devin_in_path", func(_ context.Context, rt *core.Runtime) (any, error) {
		return detectInPath(rt), nil
	})
	noArgs("check_devin_cli_auth", func(_ context.Context, rt *core.Runtime) (any, error) {
		return checkAuth(rt)
	})
	noArgs("list_devin_models", func(_ context.Context, rt *core.Runtime) (any, error) {
		return listModels(rt)
	})
	noArgs("get_available_devin_versions", func(ctx context.Context, _ *core.Runtime) (any, error) {
		return availableVersions(ctx)
	})
	core.Register("check_devin_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := requiredString(raw, "version")
		if err != nil {
			return nil, err
		}
		return versionExists(ctx, version)
	})
	noArgs("get_devin_cli_binary_path", func(_ context.Context, rt *core.Runtime) (any, error) {
		return BinaryPath(rt), nil
	})
	noArgs("get_devin_install_command", func(context.Context, *core.Runtime) (any, error) {
		return installCommand(runtime.GOOS), nil
	})
	core.Register("install_devin_cli", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := optionalString(raw, "version")
		if err != nil {
			return nil, err
		}
		return nil, install(ctx, rt, version)
	})
	noArgs("uninstall_devin_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		return nil, uninstall(rt)
	})
	noArgs("update_devin_cli", func(ctx context.Context, rt *core.Runtime) (any, error) {
		return nil, install(ctx, rt, "")
	})
}

func noArgs(name string, fn func(context.Context, *core.Runtime) (any, error)) {
	core.Register(name, func(ctx context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return fn(ctx, rt)
	})
}

// requiredString mirrors dispatch.rs from_field::<String>.
func requiredString(raw json.RawMessage, key string) (string, error) {
	var args map[string]json.RawMessage
	_ = json.Unmarshal(raw, &args)
	v, ok := args[key]
	if !ok {
		return "", fmt.Errorf("Missing field: %s", key)
	}
	var s string
	if string(v) == "null" {
		return "", fmt.Errorf("Invalid field '%s': invalid type: null, expected a string", key)
	}
	if err := json.Unmarshal(v, &s); err != nil {
		return "", fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return s, nil
}

// optionalString mirrors dispatch.rs from_field_opt::<String>; absent and
// null both give "".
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
// timeout. Mirrors run_command_with_timeout.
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

// IsCLIAuthenticated runs a bounded `devin auth status`. Any failure or
// timeout reads as not logged in. Mirrors is_cli_authenticated.
func IsCLIAuthenticated(rt *core.Runtime) bool {
	out, err := runWithTimeout(platform.CLICommand(ResolveBinary(rt), "", "auth", "status"), authTimeout)
	return err == nil && out != nil && authStatusFromOutput(out).Authenticated
}

func authStatusFromOutput(out *cmdOutput) AuthStatus {
	stdout, stderr := string(out.stdout), string(out.stderr)
	// Keep JSON stdout separate from diagnostic stderr.
	var status AuthStatus
	if strings.TrimSpace(stdout) == "" {
		status = parseAuthStatus(stderr)
	} else {
		status = parseAuthStatus(stdout)
	}
	if !out.success {
		status.Authenticated = false
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = "Not authenticated. Run `devin auth login`."
		}
		status.Error = &msg
	}
	return status
}

func parseVersion(stdout []byte) *string {
	for _, part := range strings.Fields(string(stdout)) {
		if part[0] != 'v' && (part[0] < '0' || part[0] > '9') {
			continue
		}
		version := strings.TrimLeft(part, "v")
		if !strings.ContainsAny(version, "0123456789") {
			return nil
		}
		return &version
	}
	return nil
}

// lookup returns the value of the first key present in v, like a chain of
// serde_json get().or_else(get()).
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

func lookupString(v any, keys ...string) (string, bool) {
	value, _ := lookup(v, keys...)
	s, ok := value.(string)
	return s, ok
}

func parseAuthStatus(output string) AuthStatus {
	trimmed := strings.TrimSpace(output)
	var value any
	if json.Unmarshal([]byte(trimmed), &value) == nil {
		flag, _ := lookup(value, "authenticated", "logged_in", "loggedIn")
		authenticated, isBool := flag.(bool)
		if !isBool {
			authenticated = hasIdentity(value, "user") || hasIdentity(value, "email")
		}
		status := AuthStatus{Authenticated: authenticated}
		if msg, ok := lookupString(value, "error", "message"); ok && strings.TrimSpace(msg) != "" && !authenticated {
			status.Error = &msg
		}
		return status
	}

	lower := strings.ToLower(trimmed)
	authenticated := !strings.Contains(lower, "not authenticated") &&
		!strings.Contains(lower, "not logged in") &&
		!strings.Contains(lower, "login required") &&
		!strings.Contains(lower, "not signed in") &&
		!strings.Contains(lower, "unauthenticated") &&
		(strings.Contains(lower, "authenticated") ||
			strings.Contains(lower, "logged in") ||
			strings.Contains(lower, "signed in"))
	status := AuthStatus{Authenticated: authenticated}
	if !authenticated && trimmed != "" {
		status.Error = &trimmed
	}
	return status
}

func hasIdentity(value any, key string) bool {
	identity, _ := lookup(value, key)
	switch identity := identity.(type) {
	case string:
		return strings.TrimSpace(identity) != ""
	case map[string]any:
		return len(identity) > 0
	}
	return false
}

func modelFromValue(idHint *string, value any) (ModelInfo, bool) {
	id, ok := lookupString(value, "model_uid", "id", "model", "name")
	if !ok {
		if idHint == nil {
			return ModelInfo{}, false
		}
		id = *idHint
	}
	label, ok := lookupString(value, "label", "displayName", "display_name", "name")
	if !ok || label == id {
		label = id
	}
	return ModelInfo{ID: id, Label: label}, true
}

func parseModelsJSON(output string) ([]ModelInfo, error) {
	var value any
	if err := json.Unmarshal([]byte(output), &value); err != nil {
		return nil, fmt.Errorf("Failed to parse Devin model list: %v", err)
	}
	models := []ModelInfo{}
	add := func(hint *string, item any) {
		if model, ok := modelFromValue(hint, item); ok {
			models = append(models, model)
		}
	}
	families, _ := lookup(value, "families")
	if families, ok := families.([]any); ok {
		for _, family := range families {
			variants, _ := lookup(family, "variants")
			items, _ := variants.([]any)
			for _, variant := range items {
				add(nil, variant)
			}
		}
	} else {
		source := value
		if models, ok := lookup(value, "models"); ok {
			source = models
		}
		switch source := source.(type) {
		case []any:
			for _, item := range source {
				add(nil, item)
			}
		case map[string]any:
			for _, id := range sortedKeys(source) {
				add(&id, source[id])
			}
		}
	}
	sort.SliceStable(models, func(i, j int) bool {
		if models[i].Label != models[j].Label {
			return models[i].Label < models[j].Label
		}
		return models[i].ID < models[j].ID
	})
	deduped := models[:0]
	for _, model := range models {
		if len(deduped) > 0 && deduped[len(deduped)-1].ID == model.ID {
			continue
		}
		deduped = append(deduped, model)
	}
	return deduped, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func cliVersion(binary string) *string {
	out, err := runWithTimeout(platform.CLICommand(binary, "", "--version"), authTimeout)
	if err != nil || out == nil || !out.success {
		return nil
	}
	return parseVersion(out.stdout)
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

func checkAuth(rt *core.Runtime) (AuthStatus, error) {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		msg := "Devin CLI not installed"
		return AuthStatus{Error: &msg}, nil
	}
	out, err := runWithTimeout(platform.CLICommand(binary, "", "auth", "status"), authTimeout)
	if err != nil {
		return AuthStatus{}, fmt.Errorf("Failed to check Devin auth: %v", err)
	}
	if out == nil {
		msg := "Devin auth check timed out"
		return AuthStatus{Error: &msg, TimedOut: true}, nil
	}
	return authStatusFromOutput(out), nil
}

func listModels(rt *core.Runtime) ([]ModelInfo, error) {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return []ModelInfo{}, nil
	}
	out, err := runWithTimeout(platform.CLICommand(binary, "", "models", "list", "--format", "json"), modelsTimeout)
	if err != nil {
		return nil, fmt.Errorf("Failed to list Devin models: %v", err)
	}
	if out == nil || !out.success {
		return []ModelInfo{}, nil
	}
	return parseModelsJSON(string(out.stdout))
}

func installCommand(goos string) InstallCommand {
	if goos == "windows" {
		return InstallCommand{
			Command:     "powershell",
			Args:        []string{"-ExecutionPolicy", "Bypass", "-Command", "irm https://static.devin.ai/cli/setup.ps1 | iex"},
			Description: "Install Devin CLI with the official PowerShell installer",
		}
	}
	return InstallCommand{
		Command:     "sh",
		Args:        []string{"-c", "curl -fsSL https://cli.devin.ai/install.sh | bash"},
		Description: "Install Devin CLI with the official shell installer",
	}
}
