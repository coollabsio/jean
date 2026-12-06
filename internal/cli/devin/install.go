package devin

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Release lookup, download, and install of the Jean-managed Devin CLI.

// manifestBaseURL is a variable so tests can point it at a local server.
var manifestBaseURL = "https://static.devin.ai/cli"

var httpClient = &http.Client{Timeout: 180 * time.Second}

type ReleaseInfo struct {
	Version     string  `json:"version"`
	TagName     string  `json:"tagName"`
	PublishedAt string  `json:"publishedAt"`
	Prerelease  bool    `json:"prerelease"`
	URL         *string `json:"url"`
}

type installProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

type manifestTarget struct {
	version, platform, arch, url string
	sha256                       *string
	publishedAt                  string
	prerelease                   bool
}

type installTarget struct {
	platform, arch, binaryName string
	wslDistro                  string // "" when installing on the host
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	_ = rt.Emit("devin-cli:install-progress", installProgress{Stage: stage, Message: message, Percent: percent})
}

func manifestURLForVersion(version string) string {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" || version == "latest" {
		return manifestBaseURL + "/current/manifest.json"
	}
	return manifestBaseURL + "/" + version + "/manifest.json"
}

func get(ctx context.Context, url string, userAgent bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if userAgent {
		req.Header.Set("User-Agent", "jean-desktop")
	}
	return httpClient.Do(req)
}

func fetchManifestText(ctx context.Context, url string) (string, error) {
	resp, err := get(ctx, url, true)
	if err != nil {
		return "", fmt.Errorf("Failed to fetch Devin manifest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("Devin CLI release was not found at %s", url)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("Failed to fetch Devin manifest: HTTP %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("Failed to read Devin manifest: %v", err)
	}
	return string(body), nil
}

func targetFromValue(version, publishedAt string, prerelease bool, value any) (manifestTarget, bool) {
	platform, ok1 := lookupString(value, "platform", "os")
	arch, ok2 := lookupString(value, "arch", "architecture")
	url, ok3 := lookupString(value, "url", "downloadUrl")
	if !ok1 || !ok2 || !ok3 {
		return manifestTarget{}, false
	}
	t := manifestTarget{version: version, platform: platform, arch: arch, url: url, publishedAt: publishedAt, prerelease: prerelease}
	if sum, ok := lookupString(value, "sha256"); ok {
		t.sha256 = &sum
	}
	return t, true
}

func stringOr(value any, fallback string, keys ...string) string {
	if s, ok := lookupString(value, keys...); ok {
		return s
	}
	return fallback
}

func prereleaseOf(value any, version string) bool {
	flag, _ := lookup(value, "prerelease")
	if b, ok := flag.(bool); ok {
		return b
	}
	return strings.Contains(version, "-")
}

func parseManifestTargets(output string) ([]manifestTarget, error) {
	var value any
	if err := json.Unmarshal([]byte(output), &value); err != nil {
		return nil, fmt.Errorf("Failed to parse Devin manifest: %v", err)
	}
	var targets []manifestTarget
	appendTargets := func(version, publishedAt string, prerelease bool, items any) {
		list, _ := items.([]any)
		for _, item := range list {
			if t, ok := targetFromValue(version, publishedAt, prerelease, item); ok {
				targets = append(targets, t)
			}
		}
	}
	versions, _ := lookup(value, "versions")
	platforms, _ := lookup(value, "platforms")
	items, _ := lookup(value, "targets")
	if versions, ok := versions.([]any); ok {
		for _, release := range versions {
			version := stringOr(release, "latest", "version", "tagName")
			items, _ := lookup(release, "targets")
			appendTargets(version, stringOr(release, "", "publishedAt", "published_at"), prereleaseOf(release, version), items)
		}
	} else if platforms, ok := platforms.(map[string]any); ok {
		version := stringOr(value, "latest", "version")
		for _, triple := range sortedKeys(platforms) {
			platform, arch, ok := platformArchFromTriple(triple)
			if !ok {
				continue
			}
			item := platforms[triple]
			url, ok := lookupString(item, "url")
			if !ok {
				continue
			}
			t := manifestTarget{version: version, platform: platform, arch: arch, url: url, prerelease: strings.Contains(version, "-")}
			if sum, ok := lookupString(item, "sha256"); ok {
				t.sha256 = &sum
			}
			targets = append(targets, t)
		}
	} else if _, ok := items.([]any); ok {
		version := stringOr(value, "latest", "version")
		appendTargets(version, stringOr(value, "", "publishedAt", "published_at"), prereleaseOf(value, version), items)
	}
	return targets, nil
}

func platformArchFromTriple(triple string) (platform, arch string, ok bool) {
	switch {
	case strings.Contains(triple, "apple-darwin"):
		platform = "darwin"
	case strings.Contains(triple, "unknown-linux"):
		platform = "linux"
	case strings.Contains(triple, "pc-windows"):
		platform = "windows"
	default:
		return "", "", false
	}
	switch {
	case strings.HasPrefix(triple, "aarch64"):
		arch = "arm64"
	case strings.HasPrefix(triple, "x86_64"):
		arch = "x64"
	default:
		return "", "", false
	}
	return platform, arch, true
}

func selectManifestTarget(targets []manifestTarget, platform, arch string) (manifestTarget, bool) {
	switch arch {
	case "x86_64", "amd64":
		arch = "x64"
	case "aarch64":
		arch = "arm64"
	}
	for _, t := range targets {
		if t.platform == platform && t.arch == arch {
			return t, true
		}
	}
	return manifestTarget{}, false
}

// versionSortKey is the leading digits of the first three fields split on
// '.' and '-', like Rust's version_sort_key (empty fields count as 0).
func versionSortKey(version string) []uint64 {
	fields := strings.Split(strings.ReplaceAll(version, "-", "."), ".")
	var key []uint64
	for _, field := range fields[:min(3, len(fields))] {
		var n uint64
		for _, ch := range field {
			if ch < '0' || ch > '9' {
				break
			}
			n = n*10 + uint64(ch-'0')
		}
		key = append(key, n)
	}
	return key
}

func releasesForTarget(manifest string, target installTarget) ([]ReleaseInfo, error) {
	targets, err := parseManifestTargets(manifest)
	if err != nil {
		return nil, err
	}
	releases := []ReleaseInfo{}
	for _, t := range targets {
		if t.platform != target.platform || t.arch != target.arch {
			continue
		}
		url := t.url
		releases = append(releases, ReleaseInfo{Version: t.version, TagName: t.version, PublishedAt: t.publishedAt, Prerelease: t.prerelease, URL: &url})
	}
	sort.SliceStable(releases, func(i, j int) bool {
		return slices.Compare(versionSortKey(releases[i].Version), versionSortKey(releases[j].Version)) > 0
	})
	return slices.CompactFunc(releases, func(a, b ReleaseInfo) bool { return a.Version == b.Version }), nil
}

func devinInstallTarget() (installTarget, error) {
	if wsl := platform.GetWSLConfig(); runtime.GOOS == "windows" && wsl.Enabled {
		var arch string
		switch key, _ := platform.WSLDetectArch(wsl.Distro); key {
		case "linux-x64":
			arch = "x64"
		case "linux-arm64":
			arch = "arm64"
		default:
			return installTarget{}, errors.New("Devin CLI has no build for this WSL architecture. Official Linux builds are x64 and arm64.")
		}
		return installTarget{platform: "linux", arch: arch, binaryName: "devin", wslDistro: wsl.Distro}, nil
	}
	return platformArchForOS(rustOS(runtime.GOOS), runtime.GOARCH)
}

// rustOS maps GOOS to std::env::consts::OS, which the error texts name.
func rustOS(goos string) string {
	if goos == "darwin" {
		return "macos"
	}
	return goos
}

func platformArchForOS(osName, arch string) (installTarget, error) {
	var platform string
	switch osName {
	case "macos":
		platform = "darwin"
	case "linux", "windows":
		platform = osName
	default:
		return installTarget{}, fmt.Errorf("Devin CLI does not publish a build for %s. Official builds cover macOS, Linux, and Windows.", osName)
	}
	var normalized string
	switch arch {
	case "aarch64", "arm64":
		normalized = "arm64"
	case "x86_64", "amd64":
		normalized = "x64"
	default:
		return installTarget{}, fmt.Errorf("Devin CLI does not publish a %s build for %s. Supported architectures are x64 and arm64.", platform, arch)
	}
	binaryName := "devin"
	if platform == "windows" {
		binaryName = "devin.exe"
	}
	return installTarget{platform: platform, arch: normalized, binaryName: binaryName}, nil
}

func availableVersions(ctx context.Context) ([]ReleaseInfo, error) {
	target, err := devinInstallTarget()
	if err != nil {
		return nil, err
	}
	manifest, err := fetchManifestText(ctx, manifestURLForVersion(""))
	if err != nil {
		return nil, err
	}
	return releasesForTarget(manifest, target)
}

func versionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	target, err := devinInstallTarget()
	if err != nil {
		return false, err
	}
	resp, err := get(ctx, manifestURLForVersion(version), false)
	if err != nil {
		return false, fmt.Errorf("Failed to check Devin CLI version: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, fmt.Errorf("Failed to check Devin CLI version: HTTP %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, fmt.Errorf("Failed to read Devin manifest: %v", err)
	}
	targets, err := parseManifestTargets(string(body))
	if err != nil {
		return false, err
	}
	found, ok := selectManifestTarget(targets, target.platform, target.arch)
	if !ok {
		return false, nil
	}
	if version == "latest" {
		return true, nil
	}
	return found.version == version || found.version == "latest", nil
}

func runningSessionsError(action string) error {
	count := len(registry.RunningSessions())
	if count == 0 {
		return nil
	}
	verb := "sessions are"
	if count == 1 {
		verb = "session is"
	}
	return fmt.Errorf("Cannot %s Devin CLI while %d %s running. Please stop all active sessions first.", action, count, verb)
}

// install downloads, verifies, and installs the Devin CLI. version "" is the
// current release. Mirrors install_devin_cli.
func install(ctx context.Context, rt *core.Runtime, version string) error {
	if err := runningSessionsError("install"); err != nil {
		return err
	}
	emitProgress(rt, "starting", "Preparing Devin CLI installation", 5)
	target, err := devinInstallTarget()
	if err != nil {
		return err
	}
	requested := strings.TrimSpace(version)
	emitProgress(rt, "downloading", "Fetching Devin CLI release", 15)
	manifest, err := fetchManifestText(ctx, manifestURLForVersion(requested))
	if err != nil {
		return err
	}
	targets, err := parseManifestTargets(manifest)
	if err != nil {
		return err
	}
	release, ok := selectManifestTarget(targets, target.platform, target.arch)
	if !ok {
		name := requested
		if name == "" {
			name = "latest"
		}
		return fmt.Errorf("Devin CLI %s has no %s %s build. Official builds cover macOS, Linux, and Windows on x64 and arm64.", name, target.platform, target.arch)
	}
	if release.sha256 == nil || strings.TrimSpace(*release.sha256) == "" {
		return errors.New("Devin CLI manifest is missing a sha256 checksum for this platform.")
	}
	expectedSHA := strings.TrimSpace(*release.sha256)

	emitProgress(rt, "downloading", "Downloading Devin CLI", 30)
	resp, err := get(ctx, release.url, true)
	if err != nil {
		return fmt.Errorf("Failed to download Devin CLI: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("Failed to download Devin CLI: HTTP %s", resp.Status)
	}
	archive, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("Failed to read Devin CLI download: %v", err)
	}
	if err := verifySHA256(archive, expectedSHA); err != nil {
		return err
	}

	emitProgress(rt, "extracting", "Extracting Devin CLI", 70)
	binary, err := extractDevinBinary(archive, release.url, target.binaryName)
	if err != nil {
		return err
	}

	if target.wslDistro != "" {
		unixPath, err := wslBinaryPath(target.wslDistro)
		if err != nil {
			return err
		}
		if err := platform.WSLWriteBytes(target.wslDistro, unixPath, binary); err != nil {
			return fmt.Errorf("Failed to write Devin CLI into WSL: %v", err)
		}
		if err := platform.WSLChmodExec(target.wslDistro, unixPath); err != nil {
			return err
		}
		if err := verifyInstalledBinary(unixPath); err != nil {
			return err
		}
		if _, err := platform.EnsureManagedCLILinkInWSL(target.wslDistro, "devin", unixPath); err != nil {
			log.Printf("Failed to expose Jean-managed devin CLI in WSL: %v", err)
		}
		emitProgress(rt, "complete", "Devin CLI installed", 100)
		return nil
	}

	dir, err := ensureCLIDir(rt)
	if err != nil {
		return err
	}
	binaryPath := filepath.Join(dir, target.binaryName)
	if err := platform.WriteBinaryFile(binaryPath, binary); err != nil {
		return fmt.Errorf("Failed to write Devin CLI: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binaryPath, 0o755); err != nil {
			return fmt.Errorf("Failed to mark Devin CLI executable: %v", err)
		}
	}
	if runtime.GOOS == "darwin" {
		_ = platform.SilentCommand("xattr", "-d", "com.apple.quarantine", binaryPath).Run()
	}

	emitProgress(rt, "verifying", "Verifying Devin CLI", 90)
	if err := verifyInstalledBinary(binaryPath); err != nil {
		return err
	}
	if _, err := platform.EnsureManagedCLILink("devin", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed devin CLI: %v", err)
	}
	emitProgress(rt, "complete", "Devin CLI installed", 100)
	return nil
}

func uninstall(rt *core.Runtime) error {
	if err := runningSessionsError("uninstall"); err != nil {
		return err
	}
	if wsl := platform.GetWSLConfig(); runtime.GOOS == "windows" && wsl.Enabled {
		unixPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLRemoveFile(wsl.Distro, unixPath); err != nil {
			return fmt.Errorf("Failed to remove Devin CLI from WSL: %v", err)
		}
		return nil
	}
	if err := os.RemoveAll(CLIDir(rt)); err != nil {
		return fmt.Errorf("Failed to remove Devin CLI directory: %v", err)
	}
	return nil
}

func verifySHA256(data []byte, expected string) error {
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actual, strings.TrimSpace(expected)) {
		return fmt.Errorf("Devin CLI checksum mismatch. Expected %s, got %s.", expected, actual)
	}
	return nil
}

// binaryRank is 2 for bin/<name>, 1 for <name> anywhere else, 0 otherwise.
func binaryRank(path, binaryName string) int {
	normalized := strings.ReplaceAll(path, `\`, "/")
	switch {
	case normalized == "bin/"+binaryName || strings.HasSuffix(normalized, "/bin/"+binaryName):
		return 2
	case normalized[strings.LastIndex(normalized, "/")+1:] == binaryName:
		return 1
	}
	return 0
}

func extractDevinBinary(archive []byte, url, binaryName string) ([]byte, error) {
	lowered := strings.ToLower(url)
	switch {
	case strings.Contains(lowered, ".zip"):
		return extractFromZip(archive, binaryName)
	case strings.Contains(lowered, ".tar.gz") || strings.HasSuffix(lowered, ".tgz"):
		return extractFromTarGz(archive, binaryName)
	}
	return nil, fmt.Errorf("Unsupported Devin CLI archive format at %s. Expected tar.gz or zip.", url)
}

func extractFromTarGz(archive []byte, binaryName string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Failed to read Devin archive: %v", err)
	}
	reader := tar.NewReader(gz)
	bestRank := 0
	var best []byte
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Failed to read Devin archive entry: %v", err)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeCont {
			continue
		}
		rank := binaryRank(header.Name, binaryName)
		if rank <= bestRank {
			continue
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			return nil, fmt.Errorf("Failed to read Devin binary from archive: %v", err)
		}
		bestRank, best = rank, data
	}
	if bestRank == 0 {
		return nil, fmt.Errorf("Could not find bin/%s in the Devin tar.gz archive", binaryName)
	}
	return best, nil
}

func extractFromZip(archive []byte, binaryName string) ([]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("Failed to read Devin zip archive: %v", err)
	}
	bestRank := 0
	var best []byte
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		rank := binaryRank(file.Name, binaryName)
		if rank <= bestRank {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("Failed to read Devin zip entry: %v", err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("Failed to read Devin binary from zip: %v", err)
		}
		bestRank, best = rank, data
	}
	if bestRank == 0 {
		return nil, fmt.Errorf("Could not find bin/%s in the Devin zip archive", binaryName)
	}
	return best, nil
}

func verifyInstalledBinary(path string) error {
	out, err := runWithTimeout(platform.CLICommand(path, "", "--version"), authTimeout)
	if err != nil {
		return err
	}
	if out == nil {
		return errors.New("Devin CLI verification timed out")
	}
	if !out.success {
		detail := strings.TrimSpace(string(out.stderr))
		if detail == "" {
			detail = strings.TrimSpace(string(out.stdout))
		}
		return fmt.Errorf("Devin CLI verification failed: %s", detail)
	}
	return nil
}
