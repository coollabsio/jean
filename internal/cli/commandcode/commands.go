package commandcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/commandcode_cli/commands.rs: status, auth, models,
// and npm install commands. Release lookup is in versions.go, model list
// parsing in models.go.

const (
	authCheckTimeout = 5 * time.Second
	modelsTimeout    = 10 * time.Second
	notAuthenticated = "Not authenticated. Run `cmd login`."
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

type InstallCommand struct {
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

func init() {
	noArgs("check_commandcode_cli_installed", func(_ context.Context, rt *core.Runtime) (any, error) {
		return checkInstalled(rt), nil
	})
	noArgs("detect_commandcode_in_path", func(_ context.Context, rt *core.Runtime) (any, error) {
		return detectInPath(rt), nil
	})
	noArgs("check_commandcode_cli_auth", func(_ context.Context, rt *core.Runtime) (any, error) {
		return checkAuth(rt), nil
	})
	noArgs("list_commandcode_models", func(_ context.Context, rt *core.Runtime) (any, error) {
		return listModels(rt)
	})
	noArgs("get_available_commandcode_versions", func(ctx context.Context, rt *core.Runtime) (any, error) {
		return availableVersions(ctx, rt), nil
	})
	core.Register("check_commandcode_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := requiredString(raw, "version")
		if err != nil {
			return nil, err
		}
		return versionExists(ctx, version)
	})
	noArgs("get_commandcode_install_command", func(_ context.Context, rt *core.Runtime) (any, error) {
		return InstallCommand{
			Command:     "npm",
			Args:        []string{"install", "--prefix", CLIDir(rt), commandcodePackage("")},
			Description: "Install the latest Command Code into Jean's managed app-data directory",
		}, nil
	})
	core.Register("install_commandcode_cli", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := optionalString(raw, "version")
		if err != nil {
			return nil, err
		}
		return nil, install(rt, version)
	})
	noArgs("uninstall_commandcode_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		if err := os.RemoveAll(CLIDir(rt)); err != nil {
			return nil, fmt.Errorf("Failed to remove Command Code CLI directory: %v", err)
		}
		return nil, nil
	})
	noArgs("update_commandcode_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		return nil, install(rt, "")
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
	if string(v) == "null" {
		return "", fmt.Errorf("Invalid field '%s': invalid type: null, expected a string", key)
	}
	var s string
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

// stripANSI drops ESC and, for CSI sequences (ESC '['), everything up to and
// including the final byte in '@'..'~'.
func stripANSI(input string) string {
	var out strings.Builder
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		if runes[i] != 0x1b {
			out.WriteRune(runes[i])
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '[' {
			i++
			for i+1 < len(runes) {
				i++
				if runes[i] >= '@' && runes[i] <= '~' {
					break
				}
			}
		}
	}
	return out.String()
}

func parseVersion(stdout []byte) *string {
	version := strings.TrimSpace(stripANSI(string(stdout)))
	if version == "" {
		return nil
	}
	version = strings.TrimLeft(version, "v")
	return &version
}

// cliVersion runs `<binary> --version`; nil when it fails.
func cliVersion(binary string) *string {
	cmd := platform.CLICommand(binary, "", "--version")
	stdout, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			log.Printf("Command Code version command failed: %s", strings.TrimSpace(string(exitErr.Stderr)))
		} else {
			log.Printf("Failed to execute Command Code CLI: %v", err)
		}
		return nil
	}
	return parseVersion(stdout)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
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

func looksAuthenticated(output string) bool {
	lower := strings.ToLower(output)
	if strings.Contains(lower, "not authenticated") || strings.Contains(lower, "not logged in") || strings.Contains(lower, "login required") {
		return false
	}
	return strings.Contains(lower, "authenticated") ||
		strings.Contains(lower, "logged in") ||
		strings.Contains(lower, "signed in") ||
		(strings.Contains(lower, "user") && strings.Contains(lower, "@"))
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

// parseJSONAuthStatus reads `cmd status --json`. ok is false when the
// output is not JSON or says nothing about the login.
func parseJSONAuthStatus(output string) (AuthStatus, bool) {
	var value any
	if json.Unmarshal([]byte(strings.TrimSpace(output)), &value) != nil {
		return AuthStatus{}, false
	}
	flag, _ := lookup(value, "authenticated", "logged_in", "loggedIn")
	if authenticated, ok := flag.(bool); ok {
		status := AuthStatus{Authenticated: authenticated}
		message, _ := lookup(value, "error", "message")
		if msg, ok := message.(string); ok && strings.TrimSpace(msg) != "" {
			status.Error = &msg
		}
		return status, true
	}
	_, hasUser := lookup(value, "user")
	email, _ := lookup(value, "email")
	_, hasEmail := email.(string)
	_, hasAccount := lookup(value, "account")
	if hasUser || hasEmail || hasAccount {
		return AuthStatus{Authenticated: true}, true
	}
	return AuthStatus{}, false
}

func checkAuth(rt *core.Runtime) AuthStatus {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
		msg := "Command Code CLI not found in PATH"
		return AuthStatus{Error: &msg}
	}
	for _, args := range [][]string{{"status", "--json"}, {"status"}, {"whoami"}} {
		cmd := platform.CLICommand(binary, "", args...)
		out, err := platform.OutputWithTimeout(cmd, authCheckTimeout)
		if err != nil {
			log.Printf("Failed to execute Command Code auth check %q: Failed to spawn command: %v", args, err)
			continue
		}
		if out.TimedOut {
			msg := "Command Code auth check timed out. Try again or run `cmd login`."
			return AuthStatus{Error: &msg, TimedOut: true}
		}
		combined := stripANSI(string(out.Stdout) + "\n" + string(out.Stderr))
		if status, ok := parseJSONAuthStatus(combined); ok {
			return status
		}
		if looksAuthenticated(combined) {
			return AuthStatus{Authenticated: true}
		}
		if !cmd.ProcessState.Success() {
			msg := strings.TrimSpace(combined)
			if msg == "" {
				msg = notAuthenticated
			}
			return AuthStatus{Error: &msg}
		}
	}
	msg := notAuthenticated
	return AuthStatus{Error: &msg}
}

func listModels(rt *core.Runtime) ([]ModelInfo, error) {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
		return []ModelInfo{}, nil
	}
	cmd := platform.CLICommand(binary, "", "--list-models")
	out, err := platform.OutputWithTimeout(cmd, modelsTimeout)
	if err != nil {
		return nil, fmt.Errorf("Failed to spawn command: %v", err)
	}
	if out.TimedOut {
		log.Printf("Command Code model list timed out")
		return []ModelInfo{}, nil
	}
	if !cmd.ProcessState.Success() {
		log.Printf("Command Code --list-models failed: %s", strings.TrimSpace(string(out.Stderr)))
		return []ModelInfo{}, nil
	}
	return parseModelsOutput(string(out.Stdout)), nil
}

func commandcodePackage(version string) string {
	version = strings.TrimSpace(version)
	switch {
	case version == "" || version == "latest":
		return "command-code@latest"
	case strings.HasPrefix(version, "command-code@"):
		return version
	}
	return "command-code@" + version
}

// install runs `npm install --prefix <app data>/commandcode-cli
// command-code@<version>` and verifies the shim. Mirrors install_commandcode_cli.
func install(rt *core.Runtime, version string) error {
	npmPath, err := appcmds.RequireNPM("Command Code CLI")
	if err != nil {
		return err
	}
	dir := CLIDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Failed to create Command Code CLI directory: %v", err)
	}
	cmd := platform.HostCLICommand(npmPath, "", "install", "--prefix", dir, commandcodePackage(version))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return fmt.Errorf("Failed to run npm install for Command Code CLI: %v", err)
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(string(stdout))
		}
		return fmt.Errorf("Command Code CLI install failed: %s", detail)
	}

	binary := BinaryPath(rt)
	if !platform.Exists(binary) {
		return fmt.Errorf("Command Code install completed but binary was not found at %s", binary)
	}
	if err := platform.CLICommand(binary, "", "--version").Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return errors.New("Command Code CLI verification failed")
		}
		return fmt.Errorf("Failed to verify Command Code CLI: %v", err)
	}
	if _, err := platform.EnsureManagedCLILink("cmdc", binary); err != nil {
		log.Printf("Failed to expose Jean-managed cmdc CLI: %v", err)
	}
	return nil
}
