package opinionated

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
	archive, checksums, err := downloadRTKRelease(ctx, asset)
	if err != nil {
		return "", err
	}
	if err := verifyRTKChecksum(archive, checksums, asset.name); err != nil {
		return "", err
	}
	var binary []byte
	if asset.zip {
		binary, err = extractRTKZipBinary(archive, asset.binaryName)
	} else {
		binary, err = extractRTKTarGzBinary(archive, asset.binaryName)
	}
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(binaryPath)
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return "", fmt.Errorf("Failed to create RTK install directory: %v", err)
	}
	if err := platform.WriteBinaryFile(binaryPath, binary); err != nil {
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

func downloadRTKRelease(ctx context.Context, asset rtkAsset) ([]byte, string, error) {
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
	archive, err := httpGet(ctx, archiveURL, "")
	if err != nil {
		return nil, "", fmt.Errorf("Failed to download RTK archive: %v", err)
	}
	checksums, err := httpGet(ctx, checksumsURL, "")
	if err != nil {
		return nil, "", fmt.Errorf("Failed to download RTK checksums: %v", err)
	}
	return archive, string(checksums), nil
}

// httpGet GETs url with Jean's user agent and returns a 2xx body.
func httpGet(ctx context.Context, url, accept string) ([]byte, error) {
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
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("HTTP status client error (%s) for url (%s)", resp.Status, url)
	}
	return io.ReadAll(resp.Body)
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

func verifyRTKChecksum(archive []byte, checksums, assetName string) error {
	expected, ok := rtkExpectedChecksum(checksums, assetName)
	if !ok {
		return fmt.Errorf("Checksum for %s not found", assetName)
	}
	sum := sha256.Sum256(archive)
	if actual := hex.EncodeToString(sum[:]); expected != actual {
		return fmt.Errorf("RTK checksum mismatch for %s: expected %s, got %s", assetName, expected, actual)
	}
	return nil
}

func extractRTKZipBinary(archive []byte, binaryName string) ([]byte, error) {
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("Failed to open RTK zip: %v", err)
	}
	for _, file := range reader.File {
		parts, ok := enclosedParts(file.Name)
		if !ok || len(parts) == 0 || parts[len(parts)-1] != binaryName || strings.HasSuffix(file.Name, "/") {
			continue
		}
		in, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("Failed to read RTK zip entry: %v", err)
		}
		binary, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			return nil, fmt.Errorf("Failed to read RTK binary from zip: %v", err)
		}
		return binary, nil
	}
	return nil, fmt.Errorf("RTK binary %s not found in zip", binaryName)
}

func extractRTKTarGzBinary(archive []byte, binaryName string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Failed to read RTK tar entries: %v", err)
	}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Failed to read RTK tar entry: %v", err)
		}
		if filepath.Base(header.Name) != binaryName {
			continue
		}
		binary, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("Failed to read RTK binary from tar: %v", err)
		}
		return binary, nil
	}
	return nil, fmt.Errorf("RTK binary %s not found in tar.gz", binaryName)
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
