package coderabbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// releasesBaseURL serves <version>/VERSION and latest/VERSION. Tests point
// it at a local server.
var releasesBaseURL = "https://cli.coderabbit.ai/releases"

const (
	versionsCacheFile = "coderabbit-versions-cache.json"
	authTimeout       = 10 * time.Second
	installProgress   = "coderabbit-cli:install-progress"
)

// CLIStatus is the install status of the CodeRabbit CLI.
type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// AuthStatus is the CodeRabbit login state.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
}

// PathDetection describes a CodeRabbit install found on PATH.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

// InstallProgress is the payload of coderabbit-cli:install-progress.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

// ReleaseInfo is one CodeRabbit CLI release.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

type cachedVersions struct {
	Versions  []ReleaseInfo `json:"versions"`
	FetchedAt string        `json:"fetched_at"`
}

// CodeRabbit CLI commands.
func init() {
	core.Register("check_coderabbit_cli_installed", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return checkInstalled(rt), nil
	})
	core.Register("detect_coderabbit_in_path", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return detectInPath(rt), nil
	})
	core.Register("check_coderabbit_cli_auth", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return checkAuth(rt)
	})
	core.Register("get_available_coderabbit_versions", func(ctx context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return availableVersions(ctx, rt), nil
	})
	core.Register("check_coderabbit_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := fromField[string](raw, "version")
		if err != nil {
			return nil, err
		}
		return versionExists(ctx, version)
	})
	core.Register("install_coderabbit_cli", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := fromFieldOpt[string](raw, "version")
		if err != nil {
			return nil, err
		}
		return nil, install(rt, version)
	})
	core.Register("uninstall_coderabbit_cli", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return nil, uninstall(rt)
	})
	core.Register("update_coderabbit_cli", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return nil, update(rt)
	})
}

// parseVersion returns the first word with a digit and a dot, without a
// leading "v", else the whole trimmed text, or "" for empty text.
func parseVersion(raw string) string {
	trimmed := strings.TrimSpace(raw)
	for _, word := range strings.Fields(trimmed) {
		if strings.ContainsAny(word, "0123456789") && strings.Contains(word, ".") {
			return strings.TrimLeft(word, "v")
		}
	}
	return trimmed
}

func sanitizeLatestVersion(raw string) string { return strings.TrimLeft(parseVersion(raw), "v") }

// versionOf runs `<binary> --version`. It returns "" when the command fails.
func versionOf(binary string) string {
	out, err := platform.CLICommand(binary, "", "--version").Output()
	if err != nil {
		return ""
	}
	return parseVersion(string(out))
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
		return CLIStatus{}
	}
	return CLIStatus{Installed: true, Version: core.OptionalString(versionOf(binary)), Path: &binary}
}

func detectInPath(rt *core.Runtime) PathDetection {
	path, ok := FindSystemBinary(rt)
	if !ok {
		return PathDetection{}
	}
	return PathDetection{
		Found:          true,
		Path:           &path,
		Version:        core.OptionalString(versionOf(path)),
		PackageManager: core.OptionalString(platform.DetectPackageManager(path)),
	}
}

func checkAuth(rt *core.Runtime) (AuthStatus, error) {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
		msg := "CodeRabbit CLI not installed"
		return AuthStatus{Error: &msg}, nil
	}
	cmd := platform.CLICommand(binary, "", "auth", "status", "--agent")
	out, err := platform.OutputWithTimeout(cmd, authTimeout)
	if err != nil {
		return AuthStatus{}, fmt.Errorf("Failed to check CodeRabbit auth status: %v", err)
	}
	if out.TimedOut {
		return AuthStatus{}, errors.New("CodeRabbit auth status timed out")
	}
	return parseAuthOutput(string(out.Stdout), string(out.Stderr), cmd.ProcessState.Success()), nil
}

// parseAuthOutput reads `coderabbit auth status --agent`. Success with a JSON
// line saying authenticated/loggedIn/logged_in, with text mentioning it, or
// with no output at all counts as signed in.
func parseAuthOutput(stdout, stderr string, success bool) AuthStatus {
	if !success {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = stdout
		}
		return AuthStatus{Error: &msg}
	}
	lower := strings.ToLower(stdout)
	authenticated := strings.TrimSpace(stdout) == "" ||
		strings.Contains(lower, "authenticated") ||
		strings.Contains(lower, "logged in")
	for _, line := range strings.Split(stdout, "\n") {
		authenticated = authenticated || jsonLineAuthenticated(strings.TrimSuffix(line, "\r"))
	}
	return AuthStatus{Authenticated: authenticated}
}

func jsonLineAuthenticated(line string) bool {
	var value map[string]any
	if json.Unmarshal([]byte(line), &value) != nil {
		return false
	}
	for _, key := range []string{"authenticated", "loggedIn", "logged_in"} {
		if b, ok := value[key].(bool); ok {
			return b
		}
	}
	return false
}

// fetchVersionFile GETs <releases>/<version>/VERSION. It returns status 0
// with an error when the request fails.
func fetchVersionFile(ctx context.Context, version string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesBaseURL+"/"+version+"/VERSION", nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", "Jean-App/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, "", nil
	}
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

// statusText renders a status as "<code> <reason>" ("404 Not Found").
func statusText(code int) string {
	return strings.TrimSpace(fmt.Sprintf("%d %s", code, http.StatusText(code)))
}

func fetchLatestRelease(ctx context.Context) (ReleaseInfo, error) {
	status, body, err := fetchVersionFile(ctx, "latest")
	switch {
	case status == 0:
		return ReleaseInfo{}, fmt.Errorf("Failed to fetch CodeRabbit latest version: %v", err)
	case status < 200 || status > 299:
		return ReleaseInfo{}, fmt.Errorf("CodeRabbit version endpoint returned status: %s", statusText(status))
	case err != nil:
		return ReleaseInfo{}, fmt.Errorf("Failed to read CodeRabbit latest version: %v", err)
	}
	version := sanitizeLatestVersion(body)
	if version == "" {
		return ReleaseInfo{}, errors.New("CodeRabbit version endpoint returned no version")
	}
	return ReleaseInfo{Version: version, TagName: version}, nil
}

// availableVersions returns the latest release, or the cached list when the
// request fails.
func availableVersions(ctx context.Context, rt *core.Runtime) []ReleaseInfo {
	latest, err := fetchLatestRelease(ctx)
	if err != nil {
		log.Printf("CodeRabbit latest version request failed (%v), falling back to cache", err)
		return loadVersionsCache(rt)
	}
	versions := []ReleaseInfo{latest}
	saveVersionsCache(rt, versions)
	return versions
}

func saveVersionsCache(rt *core.Runtime, versions []ReleaseInfo) {
	dir, err := ensureCLIDir(rt)
	if err != nil {
		log.Printf("Cannot resolve CodeRabbit versions cache path: %v", err)
		return
	}
	data, err := json.Marshal(cachedVersions{Versions: versions, FetchedAt: strconv.FormatInt(time.Now().Unix(), 10)})
	if err != nil {
		log.Printf("Failed to serialize CodeRabbit versions cache: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, versionsCacheFile), data, 0o644); err != nil {
		log.Printf("Failed to write CodeRabbit versions cache: %v", err)
	}
}

func loadVersionsCache(rt *core.Runtime) []ReleaseInfo {
	data, err := os.ReadFile(filepath.Join(cliDir(rt), versionsCacheFile))
	var cached cachedVersions
	if err != nil || json.Unmarshal(data, &cached) != nil || len(cached.Versions) == 0 {
		return []ReleaseInfo{}
	}
	return cached.Versions
}

func versionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	status, body, err := fetchVersionFile(ctx, version)
	switch {
	case status == 0:
		return false, fmt.Errorf("Failed to check CodeRabbit version: %v", err)
	case status == http.StatusNotFound:
		return false, nil
	case status < 200 || status > 299:
		return false, fmt.Errorf("CodeRabbit version endpoint returned status: %s", statusText(status))
	case err != nil:
		return false, fmt.Errorf("Failed to read CodeRabbit version: %v", err)
	}
	found := sanitizeLatestVersion(body)
	return found != "" && found == version, nil
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	_ = rt.Emit(installProgress, InstallProgress{Stage: stage, Message: message, Percent: percent})
}

func install(rt *core.Runtime, version *string) error {
	if runtime.GOOS == "windows" {
		return errors.New("CodeRabbit CLI install script currently supports macOS and Linux. Install CodeRabbit in WSL or add it to PATH.")
	}
	dir, err := ensureCLIDir(rt)
	if err != nil {
		return err
	}
	emitProgress(rt, "starting", "Preparing CodeRabbit CLI installation...", 0)
	emitProgress(rt, "downloading", "Running official CodeRabbit installer...", 25)

	cmd := platform.SilentCommand("sh", "-c", "curl -fsSL https://cli.coderabbit.ai/install.sh | sh")
	cmd.Env = append(os.Environ(), "CODERABBIT_INSTALL_DIR="+dir)
	if version != nil && strings.TrimSpace(*version) != "" {
		cmd.Env = append(cmd.Env, "CODERABBIT_VERSION="+strings.TrimSpace(*version))
	}
	if err := runChecked(cmd, "Failed to run CodeRabbit installer: %v", "CodeRabbit installer failed: "); err != nil {
		return err
	}

	emitProgress(rt, "verifying", "Verifying CodeRabbit CLI...", 85)
	binary := BinaryPath(rt)
	if !platform.Exists(binary) {
		return fmt.Errorf("CodeRabbit installer completed but binary was not found at %s", binary)
	}
	if err := platform.CLICommand(binary, "", "--version").Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return errors.New("CodeRabbit CLI verification failed")
		}
		return fmt.Errorf("Failed to verify CodeRabbit CLI: %v", err)
	}

	emitProgress(rt, "complete", "CodeRabbit CLI installed.", 100)
	if _, err := platform.EnsureManagedCLILink("coderabbit", binary); err != nil {
		log.Printf("Failed to expose Jean-managed coderabbit CLI: %v", err)
	}
	return nil
}

func uninstall(rt *core.Runtime) error {
	dir := cliDir(rt)
	if !platform.Exists(dir) {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("Failed to remove CodeRabbit CLI directory: %v", err)
	}
	return nil
}

// update runs the CLI's own `coderabbit update`.
func update(rt *core.Runtime) error {
	binary := ResolveBinary(rt)
	if !platform.Exists(binary) {
		return errors.New("CodeRabbit CLI not installed")
	}
	return runChecked(platform.CLICommand(binary, "", "update"), "Failed to update CodeRabbit CLI: %v", "")
}

// runChecked runs cmd. A start failure formats startFmt; a non-zero exit
// returns failPrefix plus trimmed stderr, or trimmed stdout when stderr is
// empty.
func runChecked(cmd *exec.Cmd, startFmt, failPrefix string) error {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err == nil {
		return nil
	}
	if !errors.As(err, &exitErr) {
		return fmt.Errorf(startFmt, err)
	}
	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		detail = strings.TrimSpace(stdout.String())
	}
	return errors.New(failPrefix + detail)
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
