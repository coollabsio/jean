package opencode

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
	githubRepo = "anomalyco/opencode"
	// fallbackVersion is used when the API fails and no cache exists.
	fallbackVersion = "1.19.5"
	// maxTested2Minor is the newest OpenCode 2.x minor tested with Jean's
	// 2.x backend. 2.x (from 2.2.0) replaced the 1.x HTTP API, which still
	// changes between minors, so newer 2.x releases are not offered.
	maxTested2Minor   = 3
	versionsCacheFile = "opencode-versions-cache.json"
	userAgent         = "jean-desktop"
)

// Overridden in tests.
var (
	githubAPIBase      = "https://api.github.com"
	githubDownloadBase = "https://github.com"
	httpClient         = &http.Client{}
)

// ReleaseInfo mirrors OpenCodeReleaseInfo.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// InstallProgress is the opencode-cli:install-progress payload.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

type githubRelease struct {
	TagName     string  `json:"tag_name"`
	PublishedAt *string `json:"published_at"`
	Prerelease  bool    `json:"prerelease"`
	Assets      []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

type archiveFormat int

const (
	formatZip archiveFormat = iota
	formatTarGz
)

type platformAsset struct {
	name   string // e.g. opencode-darwin-arm64.zip
	format archiveFormat
}

type cachedVersions struct {
	Versions  []ReleaseInfo `json:"versions"`
	FetchedAt string        `json:"fetched_at"`
}

func registerInstallCommands() {
	core.Command("get_available_opencode_versions", func(ctx context.Context, rt *core.Runtime, _ struct{}) ([]ReleaseInfo, error) {
		return availableVersions(ctx, rt), nil
	})
	core.Command("check_opencode_cli_version_exists", func(ctx context.Context, _ *core.Runtime, args struct {
		Version *string `json:"version"`
	}) (bool, error) {
		if args.Version == nil {
			return false, errors.New("Missing field: version")
		}
		return versionExists(ctx, *args.Version)
	})
	core.Command("install_opencode_cli", func(ctx context.Context, rt *core.Runtime, args struct {
		Version *string `json:"version"`
	}) (any, error) {
		version := ""
		if args.Version != nil {
			version = *args.Version
		}
		return nil, install(ctx, rt, version)
	})
	core.Command("uninstall_opencode_cli", func(_ context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		return nil, uninstall(rt)
	})
}

// statusText formats an HTTP status like reqwest's StatusCode Display.
func statusText(code int) string {
	reason := http.StatusText(code)
	if reason == "" {
		reason = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, reason)
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return httpClient.Do(req)
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	_ = rt.Emit("opencode-cli:install-progress", InstallProgress{Stage: stage, Message: message, Percent: percent})
}

// hostPlatformAsset maps the host to its release asset:
// opencode-darwin-{arm64,x64}.zip, opencode-linux-{arm64,x64}.tar.gz,
// opencode-windows-x64.zip.
func hostPlatformAsset() (platformAsset, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return platformAsset{"opencode-darwin-arm64.zip", formatZip}, nil
	case "darwin/amd64":
		return platformAsset{"opencode-darwin-x64.zip", formatZip}, nil
	case "linux/arm64":
		return platformAsset{"opencode-linux-arm64.tar.gz", formatTarGz}, nil
	case "linux/amd64":
		return platformAsset{"opencode-linux-x64.tar.gz", formatTarGz}, nil
	case "windows/amd64":
		return platformAsset{"opencode-windows-x64.zip", formatZip}, nil
	}
	return platformAsset{}, errors.New("Unsupported platform")
}

// wslPlatformAsset picks the asset for a WSL distro on a Windows host.
func wslPlatformAsset(distro string) (platformAsset, error) {
	arch, _ := platform.WSLDetectArch(distro)
	switch arch {
	case "linux-x64":
		return platformAsset{"opencode-linux-x64.tar.gz", formatTarGz}, nil
	case "linux-arm64":
		return platformAsset{"opencode-linux-arm64.tar.gz", formatTarGz}, nil
	}
	return platformAsset{}, errors.New("Unsupported WSL architecture (expected x86_64 or aarch64)")
}

func targetPlatformAsset() (platformAsset, error) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		return wslPlatformAsset(wsl.Distro)
	}
	return hostPlatformAsset()
}

// isSupportedVersion accepts OpenCode release versions Jean supports: any
// 0.x/1.x and tested 2.x minors. Other tags (`process-daemon-v0.5.2`) fail.
func isSupportedVersion(version string) bool {
	parts := strings.Split(strings.TrimLeft(version, "v"), ".")
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.ParseUint(parts[0], 10, 64)
	minor, err2 := strconv.ParseUint(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return false
	}
	switch major {
	case 0, 1:
		return true
	case 2:
		return minor <= maxTested2Minor
	}
	return false
}

func saveVersionsCache(rt *core.Runtime, versions []ReleaseInfo) {
	dir, err := ensureCLIDir(rt)
	if err != nil {
		log.Printf("Cannot resolve/create OpenCode CLI dir for cache: %v", err)
		return
	}
	data, err := json.Marshal(cachedVersions{Versions: versions, FetchedAt: strconv.FormatInt(time.Now().Unix(), 10)})
	if err != nil {
		log.Printf("Failed to serialize OpenCode versions cache: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, versionsCacheFile), data, 0o644); err != nil {
		log.Printf("Failed to write OpenCode versions cache: %v", err)
	}
}

// loadVersionsCache returns the cached supported versions, or nil. Older
// caches can hold unsupported releases.
func loadVersionsCache(rt *core.Runtime) []ReleaseInfo {
	data, err := os.ReadFile(filepath.Join(cliDir(rt), versionsCacheFile))
	if err != nil {
		return nil
	}
	var cached cachedVersions
	if json.Unmarshal(data, &cached) != nil {
		return nil
	}
	var versions []ReleaseInfo
	for _, v := range cached.Versions {
		if isSupportedVersion(v.Version) {
			versions = append(versions, v)
		}
	}
	return versions
}

func fallbackVersions() []ReleaseInfo {
	return []ReleaseInfo{{Version: fallbackVersion, TagName: "v" + fallbackVersion}}
}

// availableVersions lists supported releases from GitHub, falling back to the
// disk cache, then to fallbackVersion.
func availableVersions(ctx context.Context, rt *core.Runtime) []ReleaseInfo {
	versions, err := fetchVersions(ctx)
	if err == nil && len(versions) > 0 {
		saveVersionsCache(rt, versions)
		return versions
	}
	if err != nil {
		log.Printf("OpenCode GitHub API request failed (%v), falling back to cache", err)
	} else {
		log.Printf("GitHub API returned empty OpenCode releases, falling back to cache")
	}
	if cached := loadVersionsCache(rt); len(cached) > 0 {
		return cached
	}
	return fallbackVersions()
}

func fetchVersions(ctx context.Context) ([]ReleaseInfo, error) {
	// Untested 2.x and non-CLI releases push supported ones off a short page.
	resp, err := get(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=100", githubAPIBase, githubRepo))
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch GitHub releases: %v", err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		log.Printf("OpenCode versions API returned %s: %s", statusText(resp.StatusCode), body)
		return nil, fmt.Errorf("GitHub API returned status: %s", statusText(resp.StatusCode))
	}
	if readErr != nil {
		return nil, fmt.Errorf("Failed to read response: %v", readErr)
	}
	var releases []githubRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return nil, fmt.Errorf("Failed to parse GitHub releases: %v", err)
	}
	result := []ReleaseInfo{}
	for _, r := range releases {
		if !isSupportedVersion(r.TagName) {
			continue
		}
		published := ""
		if r.PublishedAt != nil {
			published = *r.PublishedAt
		}
		result = append(result, ReleaseInfo{
			Version:     strings.TrimLeft(r.TagName, "v"),
			TagName:     r.TagName,
			PublishedAt: published,
			Prerelease:  r.Prerelease,
		})
	}
	return result, nil
}

// versionExists reports whether release v<version> has an asset for this
// platform.
func versionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	asset, err := targetPlatformAsset()
	if err != nil {
		return false, err
	}
	resp, err := get(ctx, fmt.Sprintf("%s/repos/%s/releases/tags/v%s", githubAPIBase, githubRepo, version))
	if err != nil {
		return false, fmt.Errorf("Failed to check OpenCode version: %v", err)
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
		return false, fmt.Errorf("Failed to parse OpenCode release: %v", err)
	}
	for _, a := range release.Assets {
		if a.Name == asset.name {
			return true, nil
		}
	}
	return false, nil
}

// latestVersion is the newest supported stable release, not GitHub's
// releases/latest, which can be an untested 2.x.
func latestVersion(ctx context.Context, rt *core.Runtime) string {
	for _, v := range availableVersions(ctx, rt) {
		if !v.Prerelease {
			return v.Version
		}
	}
	return fallbackVersion
}

// install downloads OpenCode from GitHub releases into the Jean-managed
// directory (or the distro in WSL mode). version "" installs the latest
// supported release.
func install(ctx context.Context, rt *core.Runtime, version string) error {
	wsl := platform.GetWSLConfig()
	emitProgress(rt, "starting", "Preparing OpenCode installation", 5)

	asset, err := targetPlatformAsset()
	if err != nil {
		return err
	}
	if v := strings.TrimSpace(version); v != "" {
		version = strings.TrimLeft(v, "v")
	} else {
		version = latestVersion(ctx, rt)
	}
	if !isSupportedVersion(version) {
		return fmt.Errorf("OpenCode %s is not supported yet. Install OpenCode 1.x or 2.%d or older.", version, maxTested2Minor)
	}

	url := fmt.Sprintf("%s/%s/releases/download/v%s/%s", githubDownloadBase, githubRepo, version, asset.name)
	emitProgress(rt, "downloading", "Downloading OpenCode CLI", 30)
	resp, err := get(ctx, url)
	if err != nil {
		return fmt.Errorf("Failed to download OpenCode CLI: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("Failed to download OpenCode CLI: HTTP %s", statusText(resp.StatusCode))
	}
	archive, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("Failed to read download: %v", err)
	}

	emitProgress(rt, "extracting", "Extracting OpenCode binary", 60)
	// The binary name follows the download target's OS: a Windows host
	// installing into WSL extracts `opencode`, not `opencode.exe`.
	binaryName := cliBinaryName()
	if wsl.Enabled {
		binaryName = cliBinaryNameUnix
	}
	extract := extractFromTarGz
	if asset.format == formatZip {
		extract = extractFromZip
	}
	binary, err := extract(archive, binaryName)
	if err != nil {
		return err
	}

	if wsl.Enabled {
		unixPath, err := wslCLIBinaryPath(wsl.Distro)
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
			if _, err := platform.EnsureManagedCLILinkInWSL(wsl.Distro, "opencode", unixPath); err != nil {
				log.Printf("Failed to expose Jean-managed opencode CLI in WSL: %v", err)
			}
		}
		emitProgress(rt, "complete", "OpenCode CLI installed", 100)
		return nil
	}

	dir, err := ensureCLIDir(rt)
	if err != nil {
		return err
	}
	binaryPath := filepath.Join(dir, binaryName)
	if err := platform.WriteBinaryFile(binaryPath, binary); err != nil {
		return fmt.Errorf("Failed to write binary: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binaryPath, 0o755); err != nil {
			return fmt.Errorf("Failed to set binary permissions: %v", err)
		}
	}
	if runtime.GOOS == "darwin" {
		_ = platform.SilentCommand("xattr", "-d", "com.apple.quarantine", binaryPath).Run()
	}

	emitProgress(rt, "verifying", "Verifying OpenCode CLI", 85)
	if !checkInstalled(rt).Installed {
		return errors.New("OpenCode CLI install completed but binary was not found")
	}
	emitProgress(rt, "complete", "OpenCode CLI installed", 100)
	if _, err := platform.EnsureManagedCLILink("opencode", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed opencode CLI: %v", err)
	}
	return nil
}

// uninstall deletes the Jean-managed OpenCode. It refuses while sessions
// run, and succeeds when nothing is installed.
func uninstall(rt *core.Runtime) error {
	if count := len(registry.RunningSessions()); count > 0 {
		noun := "sessions are"
		if count == 1 {
			noun = "session is"
		}
		return fmt.Errorf("Cannot uninstall OpenCode CLI while %d %s running. Please stop all active sessions first.", count, noun)
	}
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		unixPath, err := wslCLIBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLRemoveFile(wsl.Distro, unixPath); err != nil {
			return fmt.Errorf("Failed to remove OpenCode CLI from WSL: %v", err)
		}
		return nil
	}
	dir := cliDir(rt)
	if platform.Exists(dir) {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("Failed to remove OpenCode CLI directory: %v", err)
		}
	}
	return nil
}

func extractFromTarGz(archive []byte, binaryName string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Failed to read tar entries: %v", err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Failed to read tar entry: %v", err)
		}
		if path.Base(hdr.Name) == binaryName {
			data, err := io.ReadAll(tr)
			if err != nil {
				return nil, fmt.Errorf("Failed to read binary from archive: %v", err)
			}
			return data, nil
		}
	}
	return nil, fmt.Errorf("Could not find '%s' binary in the tar.gz archive", binaryName)
}

func extractFromZip(archive []byte, binaryName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("Failed to read zip archive: %v", err)
	}
	for _, f := range zr.File {
		if path.Base(f.Name) != binaryName {
			continue
		}
		rc, err := f.Open()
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
	return nil, fmt.Errorf("Could not find '%s' binary in the zip archive", binaryName)
}
