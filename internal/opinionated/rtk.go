package opinionated

import (
	"context"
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
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	rtkCLIDirName       = "rtk-cli"
	rtkUnixInstallURL   = "https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh"
	rtkArm64MinGlibcMaj = 2
	rtkArm64MinGlibcMin = 39
)

var rtkReleaseLatestAPI = "https://api.github.com/repos/rtk-ai/rtk/releases/latest"

func rtkBinaryName() string {
	if runtime.GOOS == "windows" {
		return "rtk.exe"
	}
	return "rtk"
}

func rtkUnixInstallCommand() string {
	return "curl -fsSL " + rtkUnixInstallURL + " | sh"
}

// rtkBinaryPath is the Jean-managed RTK binary: <app data>/rtk-cli/rtk.
func rtkBinaryPath(rt *core.Runtime) string {
	return filepath.Join(rt.DataDir, rtkCLIDirName, rtkBinaryName())
}

func checkRTKStatus(ctx context.Context, rt *core.Runtime) (PluginStatus, error) {
	unsupported := currentRTKInstallUnsupportedReason()
	managed := rtkBinaryPath(rt)
	unixBinary := ""
	if home, err := homeDir(); err == nil {
		unixBinary = filepath.Join(home, ".local", "bin", rtkBinaryName())
		if platform.Exists(unixBinary) {
			if err := addDirToProcessPath(filepath.Dir(unixBinary)); err != nil {
				return PluginStatus{}, err
			}
		}
	}

	out, err := runOutput(platform.SilentCommand("rtk", "--version"))
	if err != nil || !out.success {
		for _, binary := range []string{managed, unixBinary} {
			if binary != "" && platform.Exists(binary) {
				out, err = runOutput(platform.SilentCommand(binary, "--version"))
				break
			}
		}
	}

	status := PluginStatus{InstallSupported: unsupported == nil, UnsupportedReason: unsupported}
	if err == nil && out.success {
		status.Installed = true
		status.Version = extractVersion(strings.TrimSpace(string(out.stdout)))
		status.LatestVersion = fetchRTKLatestVersion(ctx)
	}
	return status, nil
}

// fetchRTKLatestVersion is best effort: a network or rate-limit failure only
// hides the update hint.
func fetchRTKLatestVersion(ctx context.Context) *string {
	var release struct {
		TagName string `json:"tag_name"`
	}
	if fetchJSON(ctx, rtkReleaseLatestAPI, "application/vnd.github+json", &release) != nil {
		return nil
	}
	return extractVersion(release.TagName)
}

func installRTK(ctx context.Context, rt *core.Runtime) (string, error) {
	if runtime.GOOS != "windows" {
		return installRTKUnix()
	}
	return installRTKDirect(ctx, rt)
}

func installRTKUnix() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	installDir := filepath.Join(home, ".local", "bin")
	out, err := runOutput(platform.SilentCommand("sh", "-c", rtkUnixInstallCommand()))
	if err != nil {
		return "", fmt.Errorf("Failed to run RTK curl installer: %v", err)
	}
	if !out.success {
		return "", errors.New(commandFailureMessage("RTK curl installer failed", out))
	}
	if err := addDirToProcessPath(installDir); err != nil {
		return "", err
	}
	binary := filepath.Join(installDir, rtkBinaryName())
	marker := "managed"
	writePluginVersionMarker(home, "rtk", &marker)
	initOut, err := runOutput(platform.SilentCommand(binary, "init", "-g"))
	if err != nil {
		return "", fmt.Errorf("Failed to initialize RTK: %v", err)
	}
	if !initOut.success {
		return fmt.Sprintf("RTK installed to %s but init had warnings: %s", binary, commandOutputDetail(initOut)), nil
	}
	return "RTK installed and initialized successfully at " + binary, nil
}

// installRTKDirect downloads the release archive, checks its checksum, and
// installs the binary into Jean's app data dir (Windows).
func installRTKDirect(ctx context.Context, rt *core.Runtime) (string, error) {
	if reason := currentRTKInstallUnsupportedReason(); reason != nil {
		return "", errors.New(*reason)
	}
	asset, err := rtkAssetForPlatform(rustOS(), rustArch())
	if err != nil {
		return "", err
	}
	binaryPath := rtkBinaryPath(rt)
	// Downloads spool into the install dir, which is on real disk.
	dir := filepath.Dir(binaryPath)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", fmt.Errorf("Failed to create RTK install directory: %v", err)
	}
	archive, checksums, err := downloadRTKRelease(ctx, asset, dir)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	if err := verifyRTKChecksum(archive.SHA256, checksums, asset.name); err != nil {
		return "", err
	}
	binary, err := extractRTKBinary(archive, asset, dir)
	if err != nil {
		return "", err
	}
	defer binary.Close()
	if err := platform.WriteBinaryFrom(binaryPath, binary, nil); err != nil {
		return "", fmt.Errorf("Failed to install RTK binary: %v", err)
	}
	if err := addDirToProcessPath(dir); err != nil {
		return "", err
	}
	persistRTKDirToUserPath(dir)

	verify, err := runOutput(platform.SilentCommand(binaryPath, "--version"))
	if err != nil {
		return "", fmt.Errorf("Failed to verify RTK installation: %v", err)
	}
	if !verify.success {
		return "", errors.New(commandFailureMessage("RTK verification failed", verify))
	}
	initOut, err := runOutput(platform.SilentCommand(binaryPath, "init", "-g"))
	switch {
	case err != nil:
		return fmt.Sprintf("RTK installed to %s but init failed: %v", binaryPath, err), nil
	case !initOut.success:
		return fmt.Sprintf("RTK installed to %s but init had warnings: %s", binaryPath, commandOutputDetail(initOut)), nil
	}
	return "RTK installed and initialized successfully at " + binaryPath, nil
}

type rtkAsset struct {
	name, binaryName string
	zip              bool // else tar.gz
}

// rustOS and rustArch name the platform the way the RTK release assets do.
// RTK is a Rust tool, so its assets use Rust's std::env::consts names
// (macos, aarch64).
func rustOS() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}

func rustArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	}
	return runtime.GOARCH
}

func rtkAssetForPlatform(os, arch string) (rtkAsset, error) {
	switch os + "/" + arch {
	case "windows/x86_64":
		return rtkAsset{"rtk-x86_64-pc-windows-msvc.zip", "rtk.exe", true}, nil
	case "macos/aarch64":
		return rtkAsset{"rtk-aarch64-apple-darwin.tar.gz", "rtk", false}, nil
	case "macos/x86_64":
		return rtkAsset{"rtk-x86_64-apple-darwin.tar.gz", "rtk", false}, nil
	case "linux/x86_64":
		return rtkAsset{"rtk-x86_64-unknown-linux-musl.tar.gz", "rtk", false}, nil
	case "linux/aarch64":
		return rtkAsset{"rtk-aarch64-unknown-linux-gnu.tar.gz", "rtk", false}, nil
	}
	return rtkAsset{}, fmt.Errorf("Unsupported RTK platform: %s/%s. Install manually from https://github.com/rtk-ai/rtk/releases", os, arch)
}

// parseGlibcVersion parses `getconf GNU_LIBC_VERSION` output ("glibc 2.35").
func parseGlibcVersion(value string) (major, minor int, ok bool) {
	fields := strings.Fields(value)
	if len(fields) < 2 || fields[0] != "glibc" {
		return 0, 0, false
	}
	maj, min, found := strings.Cut(fields[1], ".")
	if !found {
		return 0, 0, false
	}
	a, err1 := strconv.ParseUint(maj, 10, 32)
	b, err2 := strconv.ParseUint(min, 10, 32)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return int(a), int(b), true
}

func hostGlibcVersion() (major, minor int, ok bool) {
	if runtime.GOOS != "linux" {
		return 0, 0, false
	}
	out, err := runOutput(platform.SilentCommand("getconf", "GNU_LIBC_VERSION"))
	if err != nil || !out.success {
		return 0, 0, false
	}
	return parseGlibcVersion(string(out.stdout))
}

func currentRTKInstallUnsupportedReason() *string {
	if rustOS() != "linux" || rustArch() != "aarch64" {
		return nil
	}
	major, minor, ok := hostGlibcVersion()
	return rtkInstallUnsupportedReason(rustOS(), rustArch(), major, minor, ok)
}

// rtkInstallUnsupportedReason: RTK's Linux ARM64 build needs glibc 2.39+.
func rtkInstallUnsupportedReason(os, arch string, major, minor int, known bool) *string {
	if os != "linux" || arch != "aarch64" {
		return nil
	}
	var reason string
	switch {
	case !known:
		reason = "RTK installation is disabled on Linux ARM64 because Jean could not verify glibc 2.39 or newer"
	case major > rtkArm64MinGlibcMaj || major == rtkArm64MinGlibcMaj && minor >= rtkArm64MinGlibcMin:
		return nil
	default:
		reason = fmt.Sprintf("RTK's Linux ARM64 binary requires glibc 2.39 or newer; this system has glibc %d.%d", major, minor)
	}
	return &reason
}

// downloadRTKRelease streams the release archive into a temp file in dir and
// returns it with the checksums.txt text.
func downloadRTKRelease(ctx context.Context, asset rtkAsset, dir string) (*platform.TempFile, string, error) {
	var release struct {
		Assets []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	body, err := httpGet(ctx, rtkReleaseLatestAPI, "application/vnd.github+json")
	if err != nil {
		return nil, "", fmt.Errorf("Failed to fetch RTK release info: %v", err)
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return nil, "", fmt.Errorf("Failed to parse RTK release info: %v", err)
	}
	assetURL := func(name string) (string, error) {
		for _, a := range release.Assets {
			if a.Name == name {
				return a.BrowserDownloadURL, nil
			}
		}
		return "", fmt.Errorf("RTK release asset not found: %s", name)
	}
	archiveURL, err := assetURL(asset.name)
	if err != nil {
		return nil, "", err
	}
	checksumsURL, err := assetURL("checksums.txt")
	if err != nil {
		return nil, "", err
	}
	checksums, err := httpGet(ctx, checksumsURL, "")
	if err != nil {
		return nil, "", fmt.Errorf("Failed to download RTK checksums: %v", err)
	}
	resp, err := httpOpen(ctx, archiveURL, "")
	if err != nil {
		return nil, "", fmt.Errorf("Failed to download RTK archive: %v", err)
	}
	defer resp.Close()
	archive, err := platform.SpoolToTemp(dir, resp)
	if err != nil {
		return nil, "", fmt.Errorf("Failed to download RTK archive: %v", err)
	}
	return archive, string(checksums), nil
}

// httpGet GETs a small document (JSON, checksums) of at most 1 MB.
func httpGet(ctx context.Context, url, accept string) ([]byte, error) {
	body, err := httpOpen(ctx, url, accept)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return io.ReadAll(io.LimitReader(body, 1<<20))
}

// httpOpen GETs url with Jean's user agent and returns a 2xx body. The
// caller closes it.
func httpOpen(ctx context.Context, url, accept string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Jean-App/1.0")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP status client error (%s) for url (%s)", resp.Status, url)
	}
	return resp.Body, nil
}

func rtkExpectedChecksum(checksums, assetName string) (string, bool) {
	for _, line := range strings.Split(checksums, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == assetName {
			return fields[0], true
		}
	}
	return "", false
}

// verifyRTKChecksum compares actual, a hex SHA-256, with the asset's line in
// checksums.txt.
func verifyRTKChecksum(actual, checksums, assetName string) error {
	expected, ok := rtkExpectedChecksum(checksums, assetName)
	if !ok {
		return fmt.Errorf("Checksum for %s not found", assetName)
	}
	if expected != actual {
		return fmt.Errorf("RTK checksum mismatch for %s: expected %s, got %s", assetName, expected, actual)
	}
	return nil
}

// extractRTKBinary extracts the RTK binary from the release archive into a
// temp file in dir.
func extractRTKBinary(archive *platform.TempFile, asset rtkAsset, dir string) (*platform.TempFile, error) {
	kind, match := "tar.gz", func(name string) bool { return filepath.Base(name) == asset.binaryName }
	if asset.zip {
		kind, match = "zip", func(name string) bool {
			parts, ok := enclosedParts(name)
			return ok && len(parts) > 0 && parts[len(parts)-1] == asset.binaryName && !strings.HasSuffix(name, "/")
		}
	}
	binary, err := platform.ExtractEntry(archive, asset.zip, dir, match)
	if err != nil {
		return nil, fmt.Errorf("Failed to read RTK binary from %s: %v", kind, err)
	}
	if binary == nil {
		return nil, fmt.Errorf("RTK binary %s not found in %s", asset.binaryName, kind)
	}
	return binary, nil
}

func addDirToProcessPath(dir string) error {
	current, set := os.LookupEnv("PATH")
	updated, err := pathWithPrependedDir(current, set, dir)
	if err != nil {
		return err
	}
	return os.Setenv("PATH", updated)
}

// pathWithPrependedDir puts dir first in PATH unless PATH already has it.
func pathWithPrependedDir(current string, set bool, dir string) (string, error) {
	var existing []string
	if set {
		existing = strings.Split(current, string(os.PathListSeparator))
	}
	if slices.Contains(existing, dir) {
		return current, nil
	}
	if strings.ContainsRune(dir, os.PathListSeparator) {
		return "", fmt.Errorf("Failed to update PATH for RTK: path segment contains separator `%c`", os.PathListSeparator)
	}
	return strings.Join(append([]string{dir}, existing...), string(os.PathListSeparator)), nil
}

// persistRTKDirToUserPath adds dir to the Windows user PATH. Best effort.
func persistRTKDirToUserPath(dir string) {
	if runtime.GOOS != "windows" {
		return
	}
	const script = `
$dir = $args[0]
$old = [Environment]::GetEnvironmentVariable('Path', 'User')
if ([string]::IsNullOrWhiteSpace($old)) {
  [Environment]::SetEnvironmentVariable('Path', $dir, 'User')
  exit 0
}
$parts = $old -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }
if ($parts -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', ($old.TrimEnd(';') + ';' + $dir), 'User')
}
`
	out, err := runOutput(platform.SilentCommand("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", script, dir))
	switch {
	case err != nil:
		log.Printf("Failed to run PowerShell while persisting RTK PATH: %v", err)
	case !out.success:
		log.Printf("Failed to persist RTK install dir to user PATH: %s", commandOutputDetail(out))
	}
}
