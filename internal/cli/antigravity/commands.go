package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// manifestBase serves one release manifest per platform. Tests point it at
// a local server.
var manifestBase = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests"

// authTimeout bounds `agy models`, a network round-trip to Google. It matches
// the other network-bound CLI checks (claude, codex).
const authTimeout = 15 * time.Second

// CLIStatus is the install status of the Antigravity CLI.
type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// AuthStatus is the Antigravity login state (camelCase JSON).
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
	TimedOut      bool    `json:"timedOut"`
}

// PathDetection describes an Antigravity install found on PATH (camelCase JSON).
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"packageManager"`
}

// ModelInfo is one Antigravity model (camelCase JSON).
type ModelInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"isDefault"`
}

// InstallCommand is the shell command that installs the Antigravity CLI.
type InstallCommand struct {
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

// ReleaseInfo is one Antigravity CLI release.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// Antigravity CLI commands.
func init() {
	core.Register("check_antigravity_cli_installed", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return checkInstalled(rt), nil
	})
	core.Register("detect_antigravity_in_path", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return detectInPath(rt), nil
	})
	core.Register("check_antigravity_cli_auth", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return checkAuth(rt), nil
	})
	core.Register("list_antigravity_models", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return listModels(rt)
	})
	core.Register("get_available_antigravity_versions", func(ctx context.Context, _ *core.Runtime, _ json.RawMessage) (any, error) {
		latest, err := latestRelease(ctx)
		if err != nil {
			return nil, err
		}
		return []ReleaseInfo{latest}, nil
	})
	core.Register("check_antigravity_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := fromField[string](raw, "version")
		if err != nil {
			return nil, err
		}
		return versionExists(ctx, version)
	})
	core.Register("get_antigravity_install_command", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return installCommand(rt), nil
	})
	core.Register("install_antigravity_cli", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := fromFieldOpt[string](raw, "version")
		if err != nil {
			return nil, err
		}
		return nil, install(ctx, rt, version)
	})
	core.Register("uninstall_antigravity_cli", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return nil, uninstall(rt)
	})
	core.Register("update_antigravity_cli", func(ctx context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		if err := uninstall(rt); err != nil {
			return nil, err
		}
		return nil, install(ctx, rt, nil)
	})
	core.Register("login_antigravity_cli_device", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		binary := ResolveBinary(rt)
		if !BinaryExists(binary) {
			return nil, errors.New("Antigravity CLI not installed")
		}
		return nil, fmt.Errorf("Antigravity authentication is interactive. Run `%s` in a terminal and complete sign-in.", binary)
	})
}

// parseVersion returns the first word whose first character after leading
// "v"s is a digit, without the "v"s, or "".
func parseVersion(b []byte) string {
	for _, word := range strings.Fields(string(b)) {
		trimmed := strings.TrimLeft(word, "v")
		if trimmed != "" && trimmed[0] >= '0' && trimmed[0] <= '9' {
			return trimmed
		}
	}
	return ""
}

// versionOf parses `<binary> --version` stdout whatever the exit status.
func versionOf(binary string) string {
	out, err := platform.CLICommand(binary, "", "--version").Output()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return ""
	}
	return parseVersion(out)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return CLIStatus{}
	}
	return CLIStatus{Installed: true, Version: core.OptionalString(versionOf(binary)), Path: &binary}
}

func detectInPath(rt *core.Runtime) PathDetection {
	binary, ok := FindSystemBinary(rt)
	if !ok {
		return PathDetection{}
	}
	return PathDetection{Found: true, Path: &binary, Version: core.OptionalString(versionOf(binary)), PackageManager: core.OptionalString("path")}
}

func checkAuth(rt *core.Runtime) AuthStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		msg := "Antigravity CLI not installed"
		return AuthStatus{Error: &msg}
	}
	cmd := platform.CLICommand(binary, "", "models")
	out, err := platform.OutputWithTimeout(cmd, authTimeout)
	switch {
	case err != nil:
		msg := fmt.Sprintf("Failed to start Antigravity CLI: %v", err)
		return AuthStatus{Error: &msg}
	case out.TimedOut:
		msg := "Antigravity CLI status check timed out"
		return AuthStatus{Error: &msg, TimedOut: true}
	case cmd.ProcessState.Success():
		return AuthStatus{Authenticated: true}
	}
	msg := strings.TrimSpace(string(out.Stderr))
	if msg == "" {
		msg = "Authentication required. Run `agy`."
	}
	return AuthStatus{Error: &msg}
}

// parseModels reads `agy models` rows: "<id> <label>".
func parseModels(text string) []ModelInfo {
	models := []ModelInfo{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(strings.ToLower(line), "fetching ") {
			continue
		}
		i := strings.IndexFunc(line, unicode.IsSpace)
		if i < 0 {
			continue
		}
		label := strings.TrimSpace(line[i:])
		if label == "" {
			continue
		}
		models = append(models, ModelInfo{ID: line[:i], Label: label})
	}
	return models
}

func listModels(rt *core.Runtime) ([]ModelInfo, error) {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return []ModelInfo{}, nil
	}
	out, err := platform.CLICommand(binary, "", "models").Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return []ModelInfo{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Failed to list Antigravity models: %v", err)
	}
	return parseModels(string(out)), nil
}

func manifestName() (string, error) {
	names := map[string]string{
		"darwin/arm64":  "darwin_arm64.json",
		"darwin/amd64":  "darwin_x64.json",
		"linux/arm64":   "linux_arm64.json",
		"linux/amd64":   "linux_x64.json",
		"windows/arm64": "windows_arm64.json",
		"windows/amd64": "windows_x64.json",
	}
	if name, ok := names[runtime.GOOS+"/"+runtime.GOARCH]; ok {
		return name, nil
	}
	return "", errors.New("Antigravity CLI does not publish a build for this platform")
}

func latestRelease(ctx context.Context) (ReleaseInfo, error) {
	name, err := manifestName()
	if err != nil {
		return ReleaseInfo{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	url := manifestBase + "/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("Failed to build Antigravity HTTP client: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("Failed to fetch Antigravity version: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ReleaseInfo{}, fmt.Errorf("Failed to fetch Antigravity version: HTTP status %s for url (%s)", statusText(resp.StatusCode), url)
	}
	var manifest map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&manifest); err != nil {
		return ReleaseInfo{}, fmt.Errorf("Failed to parse Antigravity version: %v", err)
	}
	var version string
	if v, ok := manifest["version"]; !ok || json.Unmarshal(v, &version) != nil {
		return ReleaseInfo{}, errors.New("Antigravity release manifest has no version")
	}
	return ReleaseInfo{Version: version, TagName: "latest", Prerelease: strings.Contains(version, "-")}, nil
}

// statusText renders a status as "<code> <reason>" ("404 Not Found").
func statusText(code int) string {
	return strings.TrimSpace(fmt.Sprintf("%d %s", code, http.StatusText(code)))
}

// versionExists checks the official stable manifest, which only names the
// latest release. "latest" and "" always exist once the manifest loads.
func versionExists(ctx context.Context, version string) (bool, error) {
	latest, err := latestRelease(ctx)
	if err != nil {
		return false, err
	}
	version = strings.TrimSpace(version)
	return version == "latest" || version == "" || strings.TrimLeft(version, "v") == latest.Version, nil
}

// unixInstallScript pipes Google's installer into bash: it is #!/bin/bash
// and uses `set -o pipefail`, which fails where /bin/sh is dash.
func unixInstallScript(dir string) string {
	return "curl -fsSL https://antigravity.google/cli/install.sh | bash -s -- --dir " + platform.ShellEscape(dir)
}

const installDescription = "Install Antigravity CLI from Google's official installer"

func installCommand(rt *core.Runtime) InstallCommand {
	dir := cliDir(rt)
	if runtime.GOOS == "windows" {
		return InstallCommand{
			Command:     "powershell",
			Args:        []string{"-NoProfile", "-Command", fmt.Sprintf("& ([scriptblock]::Create((irm https://antigravity.google/cli/install.ps1))) --dir '%s'", dir)},
			Description: installDescription,
		}
	}
	return InstallCommand{Command: "sh", Args: []string{"-c", unixInstallScript(dir)}, Description: installDescription}
}

func missingBinaryError(stdout, stderr string) error {
	detail := strings.TrimSpace(stderr)
	if detail == "" {
		detail = strings.TrimSpace(stdout)
	}
	if detail == "" {
		detail = "no installer output"
	}
	return fmt.Errorf("Antigravity CLI install completed but the `agy` binary was not found (%s)", detail)
}

func install(ctx context.Context, rt *core.Runtime, version *string) error {
	if version != nil && *version != "" && *version != "latest" {
		ok, err := versionExists(ctx, *version)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("Antigravity CLI version %s is not available from the official stable manifest", *version)
		}
	}
	if _, err := ensureCLIDir(rt); err != nil {
		return err
	}
	spec := installCommand(rt)
	cmd := platform.SilentCommand(spec.Command, spec.Args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return fmt.Errorf("Failed to install Antigravity CLI: %v", err)
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return fmt.Errorf("Antigravity CLI install failed: %s", detail)
	}
	binary := CLIBinaryPath(rt)
	if !platform.Exists(binary) {
		return missingBinaryError(stdout.String(), stderr.String())
	}
	if _, err := platform.EnsureManagedCLILink("agy", binary); err != nil {
		log.Printf("Failed to expose Jean-managed agy CLI: %v", err)
	}
	return nil
}

func uninstall(rt *core.Runtime) error {
	dir := cliDir(rt)
	if !platform.Exists(dir) {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("Failed to remove Antigravity CLI: %v", err)
	}
	return nil
}

// fromField decodes the required argument key. Absent is "Missing field: key";
// null or a wrong type is "Invalid field 'key': ...".
func fromField[T any](raw json.RawMessage, key string) (T, error) {
	var zero T
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	v, ok := obj[key]
	if !ok {
		return zero, fmt.Errorf("Missing field: %s", key)
	}
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return zero, fmt.Errorf("Invalid field '%s': invalid type: null", key)
	}
	var out T
	if err := json.Unmarshal(v, &out); err != nil {
		return zero, fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return out, nil
}

// fromFieldOpt decodes the optional argument key: missing or null is nil.
func fromFieldOpt[T any](raw json.RawMessage, key string) (*T, error) {
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	v, ok := obj[key]
	if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return nil, nil
	}
	var out T
	if err := json.Unmarshal(v, &out); err != nil {
		return nil, fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return &out, nil
}
