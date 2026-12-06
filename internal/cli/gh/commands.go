package gh

// Port of jean-core/src/gh_cli/commands.rs and the gh dispatch arms in
// jean-core/src/http_server/dispatch.rs.

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	// fallbackVersion is used when the API fails and no cache exists. The
	// download URL pattern is stable for any valid version.
	fallbackVersion   = "2.74.0"
	versionsCacheFile = "gh-versions-cache.json"
	githubAPIAccept   = "application/vnd.github+json"
	githubAPIVersion  = "2022-11-28"
	userAgent         = "Jean-App/1.0"
	progressEvent     = "gh-cli:install-progress"
)

// Endpoints; tests point them at a local server.
var (
	releasesAPI  = "https://api.github.com/repos/cli/cli/releases"
	downloadBase = "https://github.com/cli/cli/releases/download"
)

// Status is GhCliStatus.
type Status struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// ReleaseInfo is GhReleaseInfo.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// InstallProgress is the gh-cli:install-progress payload.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

// AuthStatus is GhAuthStatus.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
}

// PathDetection is GhPathDetection.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

type githubRelease struct {
	TagName     string            `json:"tag_name"`
	PublishedAt string            `json:"published_at"`
	Prerelease  bool              `json:"prerelease"`
	Assets      []json.RawMessage `json:"assets"`
}

type versionArgs struct {
	Version *string `json:"version"`
}

func init() {
	core.Command("check_gh_cli_installed", func(_ context.Context, rt *core.Runtime, _ struct{}) (Status, error) {
		return CheckInstalled(rt), nil
	})
	core.Command("detect_gh_in_path", func(_ context.Context, rt *core.Runtime, _ struct{}) (PathDetection, error) {
		return DetectInPath(rt), nil
	})
	core.Command("check_gh_cli_auth", func(_ context.Context, rt *core.Runtime, _ struct{}) (AuthStatus, error) {
		return CheckAuth(rt)
	})
	core.Command("get_available_gh_versions", func(ctx context.Context, rt *core.Runtime, _ struct{}) ([]ReleaseInfo, error) {
		return AvailableVersions(ctx, rt), nil
	})
	core.Command("check_gh_cli_version_exists", func(ctx context.Context, rt *core.Runtime, a versionArgs) (bool, error) {
		if a.Version == nil {
			return false, errors.New("Missing field: version")
		}
		return VersionExists(ctx, rt, *a.Version)
	})
	core.Command("install_gh_cli", func(ctx context.Context, rt *core.Runtime, a versionArgs) (any, error) {
		return nil, Install(ctx, rt, a.Version)
	})
	core.Command("uninstall_gh_cli", func(_ context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		return nil, Uninstall(rt)
	})
}

func strPtr(s string) *string { return &s }

// versionField returns the third word of `gh --version` output
// ("gh version 2.40.0 (2024-01-15)" -> "2.40.0").
func versionField(out string) (string, bool) {
	fields := strings.Fields(out)
	if len(fields) < 3 {
		return "", false
	}
	return fields[2], true
}

// CheckInstalled mirrors check_gh_cli_installed.
func CheckInstalled(rt *core.Runtime) Status {
	binary := ResolveBinary(rt)
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if !installed(binary) {
			return Status{}
		}
		var version *string
		if out, ok := platform.WSLToolVersion(wsl.Distro, binary); ok {
			if v, ok := versionField(out); ok {
				version = &v
			}
		}
		return Status{Installed: true, Version: version, Path: &binary}
	}
	if _, err := os.Stat(binary); err != nil {
		return Status{}
	}
	var version *string
	out, err := platform.CLICommand(binary, "", "--version").Output()
	switch {
	case err == nil:
		text := strings.TrimSpace(string(out))
		if v, ok := versionField(text); ok {
			text = v
		}
		version = &text
	case errors.As(err, new(*exec.ExitError)):
		log.Printf("Failed to get GitHub CLI version")
	default:
		log.Printf("Failed to execute GitHub CLI: %v", err)
	}
	return Status{Installed: true, Version: version, Path: &binary}
}

// AvailableVersions mirrors get_available_gh_versions: the last five
// releases with assets, falling back to the disk cache, then fallbackVersion.
func AvailableVersions(ctx context.Context, rt *core.Runtime) []ReleaseInfo {
	versions, err := fetchVersions(ctx, rt)
	if err == nil && len(versions) > 0 {
		saveVersionsCache(rt, versions)
		return versions
	}
	if err != nil {
		log.Printf("GitHub API request failed (%v), falling back to cache", err)
	} else {
		log.Printf("GitHub API returned empty releases, falling back to cache")
	}
	if cached, ok := loadVersionsCache(rt); ok {
		return cached
	}
	return fallbackVersions()
}

func statusText(code int) string { return fmt.Sprintf("%d %s", code, http.StatusText(code)) }

// githubGet sends an authenticated (when a token resolves) GitHub API GET.
func githubGet(ctx context.Context, rt *core.Runtime, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", githubAPIAccept)
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	if token, ok := ResolveGitHubAPIToken(rt); ok {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return http.DefaultClient.Do(req)
}

func fetchVersions(ctx context.Context, rt *core.Runtime) ([]ReleaseInfo, error) {
	resp, err := githubGet(ctx, rt, releasesAPI)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch releases: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("GitHub API returned status: %s", statusText(resp.StatusCode))
	}
	var releases []githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("Failed to parse GitHub API response: %v", err)
	}
	versions := []ReleaseInfo{}
	for _, r := range releases {
		if len(r.Assets) == 0 {
			continue
		}
		versions = append(versions, ReleaseInfo{
			Version:     strings.TrimPrefix(r.TagName, "v"),
			TagName:     r.TagName,
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
		})
		if len(versions) == 5 {
			break
		}
	}
	return versions, nil
}

// VersionExists mirrors check_gh_cli_version_exists: whether release
// v<version> exists and has assets.
func VersionExists(ctx context.Context, rt *core.Runtime, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	resp, err := githubGet(ctx, rt, releasesAPI+"/tags/v"+version)
	if err != nil {
		return false, fmt.Errorf("Failed to check GitHub CLI version: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, fmt.Errorf("GitHub API returned status: %s", statusText(resp.StatusCode))
	}
	var release githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return false, fmt.Errorf("Failed to parse GitHub release: %v", err)
	}
	return len(release.Assets) > 0, nil
}

// ResolveGitHubAPIToken mirrors resolve_github_api_token: GH_TOKEN or
// GITHUB_TOKEN, else `gh auth token` from the resolved (or Jean-managed)
// binary, else from gh on PATH.
func ResolveGitHubAPIToken(rt *core.Runtime) (string, bool) {
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v, true
		}
	}
	var candidates []string
	if managed := ResolveBinary(rt); platform.ResolvedCLIExists(managed) {
		candidates = append(candidates, managed)
	} else if p := ManagedBinaryPath(rt); fileExists(p) {
		candidates = append(candidates, p)
	}
	candidates = append(candidates, "gh")
	for _, program := range candidates {
		out, err := platform.ResolvedCLICommand(program, "", "auth", "token").Output()
		if err != nil {
			continue
		}
		if token := strings.TrimSpace(string(out)); token != "" {
			return token, true
		}
	}
	return "", false
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

type cachedVersions struct {
	Versions  []ReleaseInfo `json:"versions"`
	FetchedAt string        `json:"fetched_at"`
}

func saveVersionsCache(rt *core.Runtime, versions []ReleaseInfo) {
	dir, err := ensureCLIDir(rt)
	if err != nil {
		log.Printf("Cannot resolve gh CLI dir for cache: %v", err)
		return
	}
	data, err := json.Marshal(cachedVersions{Versions: versions, FetchedAt: strconv.FormatInt(time.Now().Unix(), 10)})
	if err != nil {
		log.Printf("Failed to serialize gh versions cache: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, versionsCacheFile), data, 0o644); err != nil {
		log.Printf("Failed to write gh versions cache: %v", err)
	}
}

func loadVersionsCache(rt *core.Runtime) ([]ReleaseInfo, bool) {
	data, err := os.ReadFile(filepath.Join(CLIDir(rt), versionsCacheFile))
	if err != nil {
		return nil, false
	}
	var cached cachedVersions
	if json.Unmarshal(data, &cached) != nil || len(cached.Versions) == 0 {
		return nil, false
	}
	return cached.Versions, true
}

func fallbackVersions() []ReleaseInfo {
	return []ReleaseInfo{{Version: fallbackVersion, TagName: "v" + fallbackVersion}}
}

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := CLIDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create GitHub CLI directory: %v", err)
	}
	return dir, nil
}

// hostPlatform is gh's (platform, archive extension) for this machine.
func hostPlatform() (string, string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "macOS_arm64", "zip", nil
	case "darwin/amd64":
		return "macOS_amd64", "zip", nil
	case "linux/amd64":
		return "linux_amd64", "tar.gz", nil
	case "linux/arm64":
		return "linux_arm64", "tar.gz", nil
	case "windows/amd64":
		return "windows_amd64", "zip", nil
	case "windows/arm64":
		return "windows_arm64", "zip", nil
	}
	return "", "", errors.New("Unsupported platform")
}

// wslPlatform is gh's Linux release for the WSL distro's architecture.
func wslPlatform(distro string) (string, string, error) {
	switch arch, _ := platform.WSLDetectArch(distro); arch {
	case "linux-x64":
		return "linux_amd64", "tar.gz", nil
	case "linux-arm64":
		return "linux_arm64", "tar.gz", nil
	}
	return "", "", errors.New("Unsupported WSL architecture (expected x86_64 or aarch64)")
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	if err := rt.Emit(progressEvent, InstallProgress{Stage: stage, Message: message, Percent: percent}); err != nil {
		log.Printf("Failed to emit install progress: %v", err)
	}
}

// runningSessionsError refuses to swap a CLI binary while agents may use it.
func runningSessionsError() error {
	count := len(registry.RunningSessions())
	if count == 0 {
		return nil
	}
	verb := "sessions are"
	if count == 1 {
		verb = "session is"
	}
	return fmt.Errorf("Cannot install GitHub CLI while %d %s running. Please stop all active sessions first.", count, verb)
}

// Install mirrors install_gh_cli: download gh from GitHub releases into
// <app data>/gh-cli (or the WSL distro), verify it runs, and expose it.
func Install(ctx context.Context, rt *core.Runtime, requested *string) error {
	if err := runningSessionsError(); err != nil {
		return err
	}
	wsl := platform.GetWSLConfig()
	emitProgress(rt, "starting", "Preparing installation...", 0)

	version := ""
	if requested != nil {
		version = *requested
	} else {
		version = latestVersion(ctx, rt)
	}
	plat, ext, err := hostPlatform()
	if wsl.Enabled {
		plat, ext, err = wslPlatform(wsl.Distro)
	}
	if err != nil {
		return err
	}
	archiveName := fmt.Sprintf("gh_%s_%s.%s", version, plat, ext)
	url := fmt.Sprintf("%s/v%s/%s", downloadBase, version, archiveName)

	emitProgress(rt, "downloading", "Downloading GitHub CLI...", 20)
	archive, err := download(ctx, url)
	if err != nil {
		return err
	}

	emitProgress(rt, "extracting", "Extracting archive...", 40)
	var binary []byte
	if ext == "zip" {
		binary, err = extractFromZip(archive, plat)
	} else {
		binary, err = extractFromTarGz(archive)
	}
	if err != nil {
		return err
	}

	emitProgress(rt, "installing", "Installing GitHub CLI...", 60)
	if wsl.Enabled {
		unixPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLWriteBytes(wsl.Distro, unixPath, binary); err != nil {
			return fmt.Errorf("Failed to write binary into WSL: %v", err)
		}
		if err := platform.WSLChmodExec(wsl.Distro, unixPath); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			if _, err := platform.EnsureManagedCLILinkInWSL(wsl.Distro, "gh", unixPath); err != nil {
				log.Printf("Failed to expose Jean-managed gh CLI in WSL: %v", err)
			}
		}
		emitProgress(rt, "complete", "Installation complete!", 100)
		return nil
	}

	if _, err := ensureCLIDir(rt); err != nil {
		return err
	}
	binaryPath := ManagedBinaryPath(rt)
	if err := platform.WriteBinaryFile(binaryPath, binary); err != nil {
		return fmt.Errorf("Failed to copy binary: %v", err)
	}
	emitProgress(rt, "verifying", "Verifying installation...", 80)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binaryPath, 0o755); err != nil {
			return fmt.Errorf("Failed to set binary permissions: %v", err)
		}
	}
	if err := verifyBinary(binaryPath); err != nil {
		return err
	}
	emitProgress(rt, "complete", "Installation complete!", 100)
	if _, err := platform.EnsureManagedCLILink("gh", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed gh CLI: %v", err)
	}
	return nil
}

func download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to download GitHub CLI: %v", err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to download GitHub CLI: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("Failed to download GitHub CLI: HTTP %s", statusText(resp.StatusCode))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to read archive content: %v", err)
	}
	return data, nil
}

func verifyBinary(binaryPath string) error {
	cmd := platform.CLICommand(binaryPath, "", "--version")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if !errors.As(err, new(*exec.ExitError)) {
		return fmt.Errorf("Failed to verify GitHub CLI: %v", err)
	}
	log.Printf("GitHub CLI verification failed - exit code: %d, stdout: %s, stderr: %s",
		cmd.ProcessState.ExitCode(), stdout.String(), stderr.String())
	detail := stderr.String()
	if detail == "" {
		detail = "Unknown error"
	}
	return fmt.Errorf("GitHub CLI binary verification failed: %s", detail)
}

// Uninstall mirrors uninstall_gh_cli. It is idempotent.
func Uninstall(rt *core.Runtime) error {
	dir := CLIDir(rt)
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("Failed to remove GitHub CLI directory: %v", err)
	}
	log.Printf("Removed Jean-managed GitHub CLI at %s", dir)
	return nil
}

// latestVersion mirrors fetch_latest_gh_version: the latest release (an
// unauthenticated request, as in Rust), else the first cached stable
// version, else fallbackVersion.
func latestVersion(ctx context.Context, rt *core.Runtime) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesAPI+"/latest", nil)
	if err == nil {
		req.Header.Set("User-Agent", userAgent)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			var release githubRelease
			ok := resp.StatusCode >= 200 && resp.StatusCode <= 299 &&
				json.NewDecoder(resp.Body).Decode(&release) == nil
			resp.Body.Close()
			if ok {
				return strings.TrimPrefix(release.TagName, "v")
			}
		}
	}
	log.Printf("Failed to fetch latest gh version from API, using fallback")
	if cached, ok := loadVersionsCache(rt); ok {
		for _, v := range cached {
			if !v.Prerelease {
				return v.Version
			}
		}
	}
	return fallbackVersion
}

// enclosedName mirrors zip's enclosed_name: the entry name, or false when
// it is absolute or escapes the archive root.
func enclosedName(name string) (string, bool) {
	if strings.Contains(name, "\x00") || strings.HasPrefix(name, "/") || filepath.IsAbs(name) {
		return "", false
	}
	for _, part := range strings.Split(strings.ReplaceAll(name, `\`, "/"), "/") {
		if part == ".." {
			return "", false
		}
	}
	return name, true
}

// isBinBinary reports whether name is <anything>/bin/<binary>.
func isBinBinary(name, binary string) bool {
	return path.Base(name) == binary && path.Base(path.Dir(name)) == "bin"
}

// extractFromZip returns the gh binary from a macOS/Windows release zip:
// gh_<version>_<platform>/bin/gh[.exe] or bin/gh.exe.
func extractFromZip(archive []byte, plat string) ([]byte, error) {
	expected := "gh"
	if strings.HasPrefix(plat, "windows_") {
		expected = "gh.exe"
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("Failed to open zip archive: %v", err)
	}
	for _, file := range reader.File {
		name, ok := enclosedName(file.Name)
		if !ok || !isBinBinary(name, expected) {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("Failed to read zip entry: %v", err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("Failed to read binary from zip: %v", err)
		}
		return data, nil
	}
	return nil, fmt.Errorf("Binary '%s' not found inside gh zip archive", expected)
}

// extractFromTarGz returns the gh binary from a Linux release tarball
// (gh_<version>_<platform>/bin/gh).
func extractFromTarGz(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Failed to read tar entries: %v", err)
	}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Failed to read tar entry: %v", err)
		}
		if !isBinBinary(header.Name, "gh") {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("Failed to read binary from tar.gz: %v", err)
		}
		return data, nil
	}
	return nil, errors.New("Binary 'gh' not found inside gh tar.gz archive")
}

// CheckAuth mirrors check_gh_cli_auth (`gh auth status --active`).
func CheckAuth(rt *core.Runtime) (AuthStatus, error) {
	binary := ResolveBinary(rt)
	wsl := platform.GetWSLConfig()
	if !wsl.Enabled && !fileExists(binary) {
		return AuthStatus{Error: strPtr("GitHub CLI not installed")}, nil
	}
	if wsl.Enabled && !installed(binary) {
		return AuthStatus{Error: strPtr("GitHub CLI not installed inside WSL")}, nil
	}
	cmd := platform.WSLAwareCommand(binary, "", "auth", "status", "--active")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_, err := cmd.Output()
	if err == nil {
		return AuthStatus{Authenticated: true}, nil
	}
	if !errors.As(err, new(*exec.ExitError)) {
		return AuthStatus{}, fmt.Errorf("Failed to execute GitHub CLI: %v", err)
	}
	detail := strings.TrimSpace(stderr.String())
	log.Printf("GitHub CLI auth check failed: %s", detail)
	return AuthStatus{Error: &detail}, nil
}

// DetectInPath mirrors detect_gh_in_path: gh on PATH, skipping the
// Jean-managed binary.
func DetectInPath(rt *core.Runtime) PathDetection {
	jeanManaged, err := filepath.EvalSymlinks(ManagedBinaryPath(rt))
	if err != nil {
		jeanManaged = ""
	}
	jeanManagedWSL := ""
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		jeanManagedWSL, _ = wslBinaryPath(wsl.Distro)
	}
	d := platform.DetectCLIInPath("gh", jeanManaged, jeanManagedWSL)
	if !d.Found {
		return PathDetection{}
	}
	result := PathDetection{Found: true, Path: core.OptionalString(d.Path), PackageManager: core.OptionalString(d.PackageManager)}
	if v, ok := versionField(d.Version); ok {
		result.Version = &v
	}
	return result
}
