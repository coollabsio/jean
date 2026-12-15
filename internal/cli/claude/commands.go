package claude

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Package vars so tests can point them at a local server.
var (
	distBucket  = "https://storage.googleapis.com/claude-code-dist-86c565f3-f756-42ad-8dfa-d59b1c096819/claude-code-releases"
	npmRegistry = "https://registry.npmjs.org/@anthropic-ai/claude-code"
)

const installProgressEvent = "claude-cli:install-progress"

// CLIStatus is the install status of the Claude CLI.
type CLIStatus struct {
	Installed           bool    `json:"installed"`
	Version             *string `json:"version"`
	Path                *string `json:"path"`
	SupportsAuthCommand bool    `json:"supports_auth_command"`
}

// ReleaseInfo is one Claude CLI release.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// InstallProgress is the claude-cli:install-progress payload.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

// PathDetection describes a Claude CLI install found on PATH.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

func init() {
	core.Command("check_claude_cli_installed", func(ctx context.Context, rt *core.Runtime, _ struct{}) (CLIStatus, error) {
		return CheckInstalled(ctx, rt)
	})
	core.Command("check_claude_cli_auth", func(ctx context.Context, rt *core.Runtime, _ struct{}) (AuthStatus, error) {
		return CheckAuth(ctx, rt)
	})
	core.Command("detect_claude_in_path", func(_ context.Context, rt *core.Runtime, _ struct{}) (PathDetection, error) {
		return DetectInPath(rt), nil
	})
	core.Command("get_claude_usage", func(ctx context.Context, _ *core.Runtime, _ struct{}) (UsageSnapshot, error) {
		return UsageWithSource(ctx, "ui")
	})
	core.Command("get_available_cli_versions", func(ctx context.Context, _ *core.Runtime, _ struct{}) ([]ReleaseInfo, error) {
		return AvailableVersions(ctx)
	})
	core.Register("check_claude_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := stringArg(raw, "version", true)
		if err != nil {
			return nil, err
		}
		return VersionExists(ctx, *version)
	})
	core.Register("install_claude_cli", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := stringArg(raw, "version", false)
		if err != nil {
			return nil, err
		}
		return nil, Install(ctx, rt, version)
	})
	core.Command("uninstall_claude_cli", func(_ context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		return nil, Uninstall(rt)
	})
}

// stringArg reads a string argument. A missing required argument is
// "Missing field: key". Optional arguments return nil when absent or null.
func stringArg(raw json.RawMessage, key string, required bool) (*string, error) {
	var obj map[string]json.RawMessage
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &obj)
	}
	value, ok := obj[key]
	if !ok {
		if required {
			return nil, fmt.Errorf("Missing field: %s", key)
		}
		return nil, nil
	}
	if string(value) == "null" && !required {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(value, &s); err != nil {
		return nil, fmt.Errorf("Invalid field '%s': invalid type: %s, expected a string", key, jsonKind(value))
	}
	return &s, nil
}

func jsonKind(value json.RawMessage) string {
	switch strings.TrimSpace(string(value))[0] {
	case 'n':
		return "null"
	case 't', 'f':
		return "boolean"
	case '[':
		return "sequence"
	case '{':
		return "map"
	default:
		return "number"
	}
}

// extractVersionNumber pulls a semver-like word out of `claude --version`
// output ("1.0.28", "v1.0.28", "Claude CLI 1.0.28"), else returns s.
func extractVersionNumber(s string) string {
	for _, word := range strings.Fields(s) {
		trimmed := strings.TrimLeft(word, "v")
		if trimmed != "" && trimmed[0] >= '0' && trimmed[0] <= '9' && strings.Contains(trimmed, ".") {
			return trimmed
		}
	}
	return s
}

// supportsAuthCommand: the `auth` subcommand exists in every 1.x+ CLI.
func supportsAuthCommand(version *string) bool {
	if version == nil {
		return false
	}
	major, _, _ := strings.Cut(*version, ".")
	n, err := strconv.ParseUint(major, 10, 32)
	return err == nil && n >= 1
}

// resolvedBinaryInstalled checks a resolved binary inside the WSL distro: an
// absolute path must be executable, a bare name must be on the distro PATH.
func resolvedBinaryInstalledInWSL(distro, tool string) bool {
	if strings.HasPrefix(tool, "/") {
		return platform.WSLFileExecutable(distro, tool)
	}
	return platform.CheckWSLTool(distro, tool)
}

// CheckInstalled reports whether the resolved Claude binary exists, and its
// version.
func CheckInstalled(_ context.Context, rt *core.Runtime) (CLIStatus, error) {
	binary := ResolveBinary(rt)

	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if !resolvedBinaryInstalledInWSL(wsl.Distro, binary) {
			return CLIStatus{}, nil
		}
		var version *string
		if raw, ok := platform.WSLToolVersion(wsl.Distro, binary); ok {
			v := extractVersionNumber(raw)
			version = &v
		}
		return CLIStatus{Installed: true, Version: version, Path: &binary, SupportsAuthCommand: supportsAuthCommand(version)}, nil
	}

	if !platform.Exists(binary) {
		return CLIStatus{}, nil
	}
	var version *string
	if out, err := platform.CLICommand(binary, "", "--version").Output(); err == nil {
		v := extractVersionNumber(strings.TrimSpace(string(out)))
		version = &v
	} else {
		log.Printf("Failed to get Claude CLI version: %v", err)
	}
	return CLIStatus{Installed: true, Version: version, Path: &binary, SupportsAuthCommand: supportsAuthCommand(version)}, nil
}

// DetectInPath finds a PATH install other than the Jean-managed binary.
func DetectInPath(rt *core.Runtime) PathDetection {
	managedWSL := ""
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		managedWSL, _ = wslBinaryPath(wsl.Distro)
	}
	d := platform.DetectCLIInPath("claude", canonicalize(BinaryPath(rt)), managedWSL)
	if !d.Found {
		return PathDetection{}
	}
	result := PathDetection{Found: true, Path: core.OptionalString(d.Path), PackageManager: core.OptionalString(d.PackageManager)}
	if d.Version != "" {
		v := extractVersionNumber(d.Version)
		result.Version = &v
	}
	return result
}

// --- Versions and downloads ---

type npmPackageInfo struct {
	Versions map[string]json.RawMessage `json:"versions"`
	Time     map[string]string          `json:"time"`
	DistTags map[string]string          `json:"dist-tags"`
}

type manifest struct {
	Platforms map[string]struct {
		Checksum string `json:"checksum"`
	} `json:"platforms"`
}

// parseVersion splits "1.2.3" into numbers, dropping non-numeric parts.
func parseVersion(version string) []uint64 {
	var parts []uint64
	for _, p := range strings.Split(version, ".") {
		if n, err := strconv.ParseUint(p, 10, 32); err == nil {
			parts = append(parts, n)
		}
	}
	return parts
}

// selectReleases keeps the 5 newest stable versions that are not newer than
// the "latest" dist-tag (newer ones have no manifest in the bucket).
func selectReleases(info npmPackageInfo) ([]ReleaseInfo, error) {
	latest, ok := info.DistTags["latest"]
	if !ok {
		return nil, fmt.Errorf("No 'latest' tag found in npm dist-tags")
	}
	latestParts := parseVersion(latest)
	versions := make([]string, 0, len(info.Versions))
	for v := range info.Versions {
		if strings.Contains(v, "-") || slices.Compare(parseVersion(v), latestParts) > 0 {
			continue
		}
		versions = append(versions, v)
	}
	sort.Strings(versions)
	sort.SliceStable(versions, func(i, j int) bool {
		return slices.Compare(parseVersion(versions[i]), parseVersion(versions[j])) > 0
	})
	if len(versions) > 5 {
		versions = versions[:5]
	}
	releases := make([]ReleaseInfo, 0, len(versions))
	for _, v := range versions {
		releases = append(releases, ReleaseInfo{Version: v, TagName: "v" + v, PublishedAt: info.Time[v]})
	}
	return releases, nil
}

// statusText formats a status as "<code> <reason>", e.g. "404 Not Found".
func statusText(code int) string {
	text := http.StatusText(code)
	if text == "" {
		text = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, text)
}

func httpGet(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

// AvailableVersions lists Claude CLI releases from the npm registry.
func AvailableVersions(ctx context.Context) ([]ReleaseInfo, error) {
	resp, err := httpGet(ctx, npmRegistry)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch versions: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("npm registry returned status: %s", statusText(resp.StatusCode))
	}
	var info npmPackageInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, fmt.Errorf("Failed to parse npm response: %v", err)
	}
	return selectReleases(info)
}

func fetchLatestVersion(ctx context.Context) (string, error) {
	resp, err := httpGet(ctx, distBucket+"/latest")
	if err != nil {
		return "", fmt.Errorf("Failed to fetch stable version: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("Failed to fetch stable version: HTTP %s", statusText(resp.StatusCode))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("Failed to read latest version: %v", err)
	}
	return strings.TrimSpace(string(body)), nil
}

func fetchManifest(ctx context.Context, version string) (manifest, error) {
	var m manifest
	resp, err := httpGet(ctx, distBucket+"/"+version+"/manifest.json")
	if err != nil {
		return m, fmt.Errorf("Failed to fetch manifest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return m, fmt.Errorf("Failed to fetch manifest: HTTP %s", statusText(resp.StatusCode))
	}
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return m, fmt.Errorf("Failed to parse manifest: %v", err)
	}
	return m, nil
}

// VersionExists reports whether the bucket has a manifest for version. A 404
// is false, other failures are errors.
func VersionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	if _, err := fetchManifest(ctx, version); err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// hostPlatform is the bucket's platform key for this build.
func hostPlatform() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "darwin-arm64", nil
	case "darwin/amd64":
		return "darwin-x64", nil
	case "linux/amd64":
		return "linux-x64", nil
	case "linux/arm64":
		return "linux-arm64", nil
	case "windows/amd64":
		return "win32-x64", nil
	}
	return "", fmt.Errorf("Unsupported platform")
}

func verifyChecksum(sum []byte, expected string) error {
	computed := hex.EncodeToString(sum)
	if computed != strings.ToLower(expected) {
		return fmt.Errorf("Checksum mismatch: expected %s, got %s", expected, computed)
	}
	return nil
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	if err := rt.Emit(installProgressEvent, InstallProgress{Stage: stage, Message: message, Percent: percent}); err != nil {
		log.Printf("Failed to emit install progress: %v", err)
	}
}

// refuseWhileRunning blocks install/uninstall while a session uses the binary.
func refuseWhileRunning(action string) error {
	count := len(registry.RunningSessions())
	if count == 0 {
		return nil
	}
	verb := "sessions are"
	if count == 1 {
		verb = "session is"
	}
	return fmt.Errorf("Cannot %s Claude CLI while %d Claude %s running. Please stop all active sessions first.", action, count, verb)
}

// Install downloads the binary for this platform (or the WSL distro's) from
// Anthropic's bucket, verifies its SHA-256 against the release manifest, and
// installs it as <app data>/claude-cli/claude.
// A nil version installs the bucket's "latest".
func Install(ctx context.Context, rt *core.Runtime, version *string) error {
	if err := refuseWhileRunning("install"); err != nil {
		return err
	}
	wsl := platform.GetWSLConfig()

	emitProgress(rt, "starting", "Preparing installation...", 0)

	var v string
	if version != nil {
		v = *version
	} else {
		latest, err := fetchLatestVersion(ctx)
		if err != nil {
			return err
		}
		v = latest
	}

	var plat string
	if wsl.Enabled {
		arch, ok := platform.WSLDetectArch(wsl.Distro)
		if !ok {
			return fmt.Errorf("Unsupported WSL architecture (expected x86_64 or aarch64)")
		}
		plat = arch
	} else {
		p, err := hostPlatform()
		if err != nil {
			return err
		}
		plat = p
	}

	emitProgress(rt, "fetching_manifest", "Fetching release manifest...", 10)
	m, err := fetchManifest(ctx, v)
	if err != nil {
		return err
	}
	entry, ok := m.Platforms[plat]
	if !ok {
		return fmt.Errorf("No checksum found for platform %s", plat)
	}

	// The binary name follows the target platform, not the host: a Windows
	// host installing into WSL downloads the Linux `claude`.
	binaryName := "claude"
	if strings.HasPrefix(plat, "win32") {
		binaryName = "claude.exe"
	}

	emitProgress(rt, "downloading", "Downloading Claude CLI...", 25)
	resp, err := httpGet(ctx, fmt.Sprintf("%s/%s/%s/%s", distBucket, v, plat, binaryName))
	if err != nil {
		return fmt.Errorf("Failed to download Claude CLI: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("Failed to download Claude CLI: HTTP %s", statusText(resp.StatusCode))
	}

	// The binary is about 300 MB: stream it to disk and hash it on the way,
	// so small servers are not OOM-killed.
	hash := sha256.New()
	body := io.TeeReader(resp.Body, hash)
	verify := func(installing string) func() error {
		return func() error {
			emitProgress(rt, "verifying_checksum", "Verifying checksum...", 55)
			if err := verifyChecksum(hash.Sum(nil), entry.Checksum); err != nil {
				return err
			}
			emitProgress(rt, "installing", installing, 65)
			return nil
		}
	}

	if wsl.Enabled {
		unixPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		if err := installIntoWSL(wsl.Distro, unixPath, body, verify("Installing Claude CLI into WSL...")); err != nil {
			return err
		}
		if err := platform.WSLChmodExec(wsl.Distro, unixPath); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			if _, err := platform.EnsureManagedCLILinkInWSL(wsl.Distro, "claude", unixPath); err != nil {
				log.Printf("Failed to expose Jean-managed claude CLI in WSL: %v", err)
			}
		}
		emitProgress(rt, "complete", "Installation complete!", 100)
		return nil
	}

	if _, err := EnsureCLIDir(rt); err != nil {
		return err
	}
	binaryPath := BinaryPath(rt)
	if err := platform.WriteBinaryFrom(binaryPath, body, verify("Installing Claude CLI...")); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(binaryPath); err != nil {
			return fmt.Errorf("Failed to get binary metadata: %v", err)
		}
		if err := os.Chmod(binaryPath, 0o755); err != nil {
			return fmt.Errorf("Failed to set binary permissions: %v", err)
		}
	}
	if runtime.GOOS == "darwin" {
		// The attribute may not exist; ignore errors.
		_ = platform.SilentCommand("xattr", "-d", "com.apple.quarantine", binaryPath).Run()
	}
	emitProgress(rt, "complete", "Installation complete!", 100)
	ExposeManagedCLI(binaryPath)
	return nil
}

// installIntoWSL downloads body to a host temp file, runs verify, then
// streams the file into the distro at unixPath.
func installIntoWSL(distro, unixPath string, body io.Reader, verify func() error) error {
	tmp, err := os.CreateTemp("", "jean-claude-*.download")
	if err != nil {
		return fmt.Errorf("Failed to create temp file: %v", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := io.Copy(tmp, body); err != nil {
		return fmt.Errorf("Failed to download Claude CLI: %v", err)
	}
	if err := verify(); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := platform.WSLWriteFrom(distro, unixPath, tmp); err != nil {
		return fmt.Errorf("Failed to write binary into WSL: %v", err)
	}
	return nil
}

// ExposeManagedCLI links the Jean-managed binary into the user's PATH when
// no other install exists.
func ExposeManagedCLI(binaryPath string) {
	if _, err := platform.EnsureManagedCLILink("claude", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed claude CLI: %v", err)
	}
}

// Uninstall deletes the Jean-managed CLI directory. Missing is not an error.
func Uninstall(rt *core.Runtime) error {
	if err := refuseWhileRunning("uninstall"); err != nil {
		return err
	}
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		dir, err := wslCLIDir(wsl.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLRemovePath(wsl.Distro, dir); err != nil {
			return fmt.Errorf("Failed to remove Claude CLI directory inside WSL: %v", err)
		}
		log.Printf("Removed Jean-managed Claude CLI inside WSL distro %s at %s", wsl.Distro, dir)
		return nil
	}
	dir := CLIDir(rt)
	if platform.Exists(dir) {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("Failed to remove Claude CLI directory: %v", err)
		}
		log.Printf("Removed Jean-managed Claude CLI at %s", dir)
	}
	return nil
}
