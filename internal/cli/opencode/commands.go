package opencode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/cli/cursor"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// CLIStatus mirrors OpenCodeCliStatus.
type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// AuthStatus mirrors OpenCodeAuthStatus.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
}

// PathDetection mirrors OpenCodePathDetection.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

func init() {
	core.Command("check_opencode_cli_installed", func(_ context.Context, rt *core.Runtime, _ struct{}) (CLIStatus, error) {
		return checkInstalled(rt), nil
	})
	core.Command("detect_opencode_in_path", func(_ context.Context, rt *core.Runtime, _ struct{}) (PathDetection, error) {
		return detectInPath(rt), nil
	})
	core.Command("check_opencode_cli_auth", func(_ context.Context, rt *core.Runtime, _ struct{}) (AuthStatus, error) {
		return checkAuth(rt)
	})
	core.Command("list_opencode_models", func(_ context.Context, rt *core.Runtime, _ struct{}) ([]string, error) {
		return listModels(rt)
	})
	core.Command("refresh_opencode_models", func(_ context.Context, rt *core.Runtime, _ struct{}) ([]string, error) {
		binary, err := checkedBinary(rt)
		if err != nil {
			return nil, err
		}
		return runModelsCommand(binary, true)
	})
	registerInstallCommands()
}

// output is a finished process. err from run is set only when it could not start.
type output struct {
	stdout, stderr string
	success        bool
}

func run(cmd *exec.Cmd) (output, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return output{}, err
	}
	return output{stdout: stdout.String(), stderr: stderr.String(), success: err == nil}, nil
}

// cleanVersion takes the last word of `opencode --version` output without a
// leading "v"; nil when empty.
func cleanVersion(v string) *string {
	cleaned := v
	if fields := strings.Fields(v); len(fields) > 0 {
		cleaned = fields[len(fields)-1]
	}
	cleaned = strings.TrimLeft(cleaned, "v")
	if cleaned == "" {
		return nil
	}
	return &cleaned
}

// wslInstalled checks a resolved path (absolute) or tool name inside the distro.
func wslInstalled(distro, tool string) bool {
	if strings.HasPrefix(tool, "/") {
		return platform.WSLFileExecutable(distro, tool)
	}
	return platform.CheckWSLTool(distro, tool)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if !wslInstalled(wsl.Distro, binary) {
			return CLIStatus{}
		}
		var version *string
		if v, ok := platform.WSLToolVersion(wsl.Distro, binary); ok {
			version = cleanVersion(v)
		}
		return CLIStatus{Installed: true, Version: version, Path: &binary}
	}
	if !platform.Exists(binary) {
		return CLIStatus{}
	}
	var version *string
	if out, err := run(platform.CLICommand(binary, "", "--version")); err == nil && out.success {
		version = cleanVersion(strings.TrimSpace(out.stdout))
	}
	return CLIStatus{Installed: true, Version: version, Path: &binary}
}

func detectInPath(rt *core.Runtime) PathDetection {
	managedWSL := ""
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managedWSL, _ = wslCLIBinaryPath(wsl.Distro)
	}
	d := platform.DetectCLIInPath("opencode", canonicalManagedPath(rt), managedWSL)
	if !d.Found {
		return PathDetection{}
	}
	return PathDetection{
		Found:          true,
		Path:           core.OptionalString(d.Path),
		Version:        cleanVersion(d.Version),
		PackageManager: core.OptionalString(d.PackageManager),
	}
}

func authFailure(msg string) AuthStatus { return AuthStatus{Error: &msg} }

func checkAuth(rt *core.Runtime) (AuthStatus, error) {
	wsl := platform.GetWSLConfig()
	binary := ResolveBinary(rt)
	if !wsl.Enabled && !platform.Exists(binary) {
		return authFailure("OpenCode CLI not installed"), nil
	}
	if wsl.Enabled && !wslInstalled(wsl.Distro, binary) {
		return authFailure("OpenCode CLI not installed inside WSL"), nil
	}
	out, err := run(platform.WSLAwareCommand(binary, "", "auth", "list"))
	if err != nil {
		return AuthStatus{}, fmt.Errorf("Failed to execute OpenCode CLI: %v", err)
	}
	if !out.success {
		if stderr := strings.TrimSpace(out.stderr); stderr != "" {
			return authFailure(stderr), nil
		}
		return authFailure("Not authenticated"), nil
	}
	if hasAuthConnections(cursor.StripANSI(out.stdout)) {
		return AuthStatus{Authenticated: true}, nil
	}
	return authFailure("No credentials configured. Run `opencode auth login`."), nil
}

// hasAuthConnections reports whether `opencode auth list` output (ANSI
// stripped) lists a usable credential. Two formats exist (issue #895):
//   - 2.x: one row per connection ending in its type (`... stored`,
//     `... environment`); the empty state is `No authenticated integrations`.
//   - 1.x: clack sections closed by a count (`└  2 credentials`,
//     `└  1 environment variable`).
func hasAuthConnections(stdout string) bool {
	positive := func(count string) bool {
		n, err := strconv.ParseUint(count, 10, 32)
		return err == nil && n > 0
	}
	for _, line := range strings.Split(stdout, "\n") {
		w := strings.Fields(strings.ToLower(line))
		n := len(w)
		switch {
		case n >= 1 && (w[n-1] == "stored" || w[n-1] == "environment"):
			return true
		case n >= 2 && (w[n-1] == "credential" || w[n-1] == "credentials"):
			if positive(w[n-2]) {
				return true
			}
		case n >= 3 && w[n-2] == "environment" && (w[n-1] == "variable" || w[n-1] == "variables"):
			if positive(w[n-3]) {
				return true
			}
		}
	}
	return false
}

func checkedBinary(rt *core.Runtime) (string, error) {
	wsl := platform.GetWSLConfig()
	binary := ResolveBinary(rt)
	if !wsl.Enabled && !platform.Exists(binary) {
		return "", fmt.Errorf("OpenCode CLI not found at %s. Install it in Settings > General.", binary)
	}
	if wsl.Enabled && !wslInstalled(wsl.Distro, binary) {
		return "", errors.New("OpenCode CLI not installed inside WSL")
	}
	return binary, nil
}

// listModels refreshes the model list, falling back to the cached listing.
func listModels(rt *core.Runtime) ([]string, error) {
	binary, err := checkedBinary(rt)
	if err != nil {
		return nil, err
	}
	models, refreshErr := runModelsCommand(binary, true)
	if refreshErr == nil {
		return models, nil
	}
	models, cachedErr := runModelsCommand(binary, false)
	if cachedErr != nil {
		return nil, fmt.Errorf("OpenCode models refresh failed: %v; cached model listing failed: %v", refreshErr, cachedErr)
	}
	return models, nil
}

func modelsArgs(refresh bool) []string {
	if refresh {
		return []string{"models", "--refresh"}
	}
	return []string{"models"}
}

func runModelsCommand(binary string, refresh bool) ([]string, error) {
	out, err := run(platform.WSLAwareCommand(binary, "", modelsArgs(refresh)...))
	if err != nil {
		return nil, fmt.Errorf("Failed to execute OpenCode CLI models command: %v", err)
	}
	if !out.success {
		if stderr := strings.TrimSpace(out.stderr); stderr != "" {
			return nil, fmt.Errorf("OpenCode models command failed: %s", stderr)
		}
		return nil, errors.New("OpenCode models command failed")
	}
	return parseModelsOutput(out.stdout), nil
}

func parseModelsOutput(output string) []string {
	models := []string{}
	for _, line := range strings.Split(cursor.StripANSI(output), "\n") {
		if candidate := strings.TrimSpace(line); isModelIdentifier(candidate) {
			models = append(models, candidate)
		}
	}
	slices.Sort(models)
	return slices.Compact(models)
}

// isModelIdentifier accepts `provider/model` and `openrouter/provider/model`,
// with an optional `:qualifier` on the model (`:free`, `:exacto`).
func isModelIdentifier(value string) bool {
	if !strings.Contains(value, "/") {
		return false
	}
	allowed := func(s string) bool {
		if s == "" {
			return false
		}
		for _, c := range s {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
				return false
			}
		}
		return true
	}
	parts := strings.Split(value, "/")
	last := parts[len(parts)-1]
	base, _, _ := strings.Cut(last, ":")
	for _, p := range parts[:len(parts)-1] {
		if !allowed(p) {
			return false
		}
	}
	return allowed(base)
}
