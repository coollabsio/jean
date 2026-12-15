package copilot

import (
	"archive/tar"
	"archive/zip"
	"bufio"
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
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Release lookup, install, update and uninstall of the Jean-managed Copilot
// CLI. Jean downloads the release archive of github/copilot-cli, checks it
// against the release's SHA256SUMS.txt, and extracts the single binary.

const (
	githubRepo = "github/copilot-cli"
	userAgent  = "jean-desktop"
)

// Overridden in tests.
var (
	githubAPIBase      = "https://api.github.com"
	githubDownloadBase = "https://github.com"
	httpClient         = &http.Client{}
)

type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tagName"`
	PublishedAt string `json:"publishedAt"`
	Prerelease  bool   `json:"prerelease"`
}

type installProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

func registerInstallCommands() {
	core.Command("get_available_copilot_versions", func(ctx context.Context, _ *core.Runtime, _ struct{}) ([]ReleaseInfo, error) {
		return availableVersions(ctx)
	})
	core.CommandRequired("check_copilot_cli_version_exists", []string{"version"}, func(ctx context.Context, _ *core.Runtime, args struct {
		Version string `json:"version"`
	}) (bool, error) {
		return versionExists(ctx, args.Version)
	})
	core.Command("install_copilot_cli", func(ctx context.Context, rt *core.Runtime, args struct {
		Version *string `json:"version"`
	}) (any, error) {
		version := ""
		if args.Version != nil {
			version = *args.Version
		}
		return nil, install(ctx, rt, version)
	})
	core.Command("uninstall_copilot_cli", func(_ context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		return nil, uninstall(rt)
	})
}

func emitProgress(rt *core.Runtime, stage, message string, percent uint8) {
	_ = rt.Emit("copilot-cli:install-progress", installProgress{Stage: stage, Message: message, Percent: percent})
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

// releaseAsset is the archive name for an OS/arch pair, "" when Copilot has
// no build for it.
func releaseAsset(goos, goarch string) string {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[goarch]
	if arch == "" {
		return ""
	}
	switch goos {
	case "darwin", "linux":
		return "copilot-" + goos + "-" + arch + ".tar.gz"
	case "windows":
		return "copilot-win32-" + arch + ".zip"
	}
	return ""
}

// targetAsset is the asset for the host, or for the distro in WSL mode.
func targetAsset() (asset string, wsl bool, err error) {
	if config := platform.GetWSLConfig(); config.Enabled {
		arch, _ := platform.WSLDetectArch(config.Distro)
		switch arch {
		case "linux-x64":
			return "copilot-linux-x64.tar.gz", true, nil
		case "linux-arm64":
			return "copilot-linux-arm64.tar.gz", true, nil
		}
		return "", true, errors.New("Unsupported WSL architecture (expected x86_64 or aarch64)")
	}
	if asset := releaseAsset(runtime.GOOS, runtime.GOARCH); asset != "" {
		return asset, false, nil
	}
	return "", false, errors.New("Copilot CLI has no release for this platform")
}

// availableVersions lists the newest releases, newest first.
func availableVersions(ctx context.Context) ([]ReleaseInfo, error) {
	resp, err := get(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=30", githubAPIBase, githubRepo))
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Copilot CLI releases: %v", err)
	}
	defer resp.Body.Close()
	var releases []struct {
		TagName     string `json:"tag_name"`
		PublishedAt string `json:"published_at"`
		Prerelease  bool   `json:"prerelease"`
		Draft       bool   `json:"draft"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("Failed to parse Copilot CLI releases: %v", err)
	}
	result := []ReleaseInfo{}
	for _, r := range releases {
		if r.Draft {
			continue
		}
		result = append(result, ReleaseInfo{
			Version:     strings.TrimPrefix(r.TagName, "v"),
			TagName:     r.TagName,
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
		})
	}
	return result, nil
}

func versionExists(ctx context.Context, version string) (bool, error) {
	version = normalizeVersion(version)
	if version == "" {
		return false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/repos/%s/releases/tags/v%s", githubAPIBase, githubRepo, version), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("Failed to check Copilot CLI version: %v", err)
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK, nil
}

// normalizeVersion strips "v"; "" and "latest" mean the latest release.
func normalizeVersion(version string) string {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if version == "latest" {
		return ""
	}
	return version
}

// isSafeVersion accepts release versions only (digits, dots, letters, "-"),
// so a version never changes the download URL path.
func isSafeVersion(version string) bool {
	if version == "" {
		return false
	}
	for _, c := range version {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

// downloadBase is the release download directory: the tagged release, or
// the latest one for version "".
func downloadBase(version string) string {
	if version == "" {
		return fmt.Sprintf("%s/%s/releases/latest/download", githubDownloadBase, githubRepo)
	}
	return fmt.Sprintf("%s/%s/releases/download/v%s", githubDownloadBase, githubRepo, version)
}

func runningSessionsError(action string) error {
	count := len(registry.RunningSessions())
	if count == 0 {
		return nil
	}
	noun := "sessions are"
	if count == 1 {
		noun = "session is"
	}
	return fmt.Errorf("Cannot %s Copilot CLI while %d %s running. Please stop all active sessions first.", action, count, noun)
}

// install downloads a Copilot CLI release (version "" for the latest) into
// the Jean-managed directory, or into the distro in WSL mode.
func install(ctx context.Context, rt *core.Runtime, version string) error {
	if err := runningSessionsError("install"); err != nil {
		return err
	}
	version = normalizeVersion(version)
	if version != "" && !isSafeVersion(version) {
		return fmt.Errorf("Invalid Copilot CLI version: %s", version)
	}
	emitProgress(rt, "starting", "Preparing Copilot CLI installation", 5)
	asset, wsl, err := targetAsset()
	if err != nil {
		return err
	}
	base := downloadBase(version)

	emitProgress(rt, "downloading", "Downloading Copilot CLI checksums", 10)
	want, err := expectedChecksum(ctx, base+"/SHA256SUMS.txt", asset)
	if err != nil {
		return err
	}
	dir, err := ensureCLIDir(rt)
	if err != nil {
		return err
	}
	emitProgress(rt, "downloading", "Downloading Copilot CLI", 30)
	archive, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		return fmt.Errorf("Failed to create download file: %v", err)
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	if err := downloadVerified(ctx, base+"/"+asset, archive, want); err != nil {
		return err
	}

	emitProgress(rt, "extracting", "Extracting Copilot CLI", 70)
	binaryName := ManagedCLIBinaryName()
	if wsl {
		binaryName = cliBinaryNameUnix
	}
	staged := filepath.Join(dir, binaryName+".new")
	defer os.Remove(staged)
	if err := extractBinary(archive, strings.HasSuffix(asset, ".zip"), binaryName, staged); err != nil {
		return err
	}

	if wsl {
		return installIntoWSL(rt, staged)
	}
	binaryPath := filepath.Join(dir, binaryName)
	if err := os.Rename(staged, binaryPath); err != nil {
		return fmt.Errorf("Failed to write binary: %v", err)
	}
	if runtime.GOOS == "darwin" {
		_ = platform.SilentCommand("xattr", "-d", "com.apple.quarantine", binaryPath).Run()
	}
	emitProgress(rt, "verifying", "Verifying Copilot CLI", 90)
	if !checkInstalled(rt).Installed {
		return errors.New("Copilot CLI install completed but binary was not found")
	}
	if _, err := platform.EnsureManagedCLILink("copilot", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed copilot CLI: %v", err)
	}
	resetModelsCache()
	emitProgress(rt, "complete", "Copilot CLI installed", 100)
	return nil
}

func installIntoWSL(rt *core.Runtime, staged string) error {
	config := platform.GetWSLConfig()
	unixPath, err := wslBinaryPath(config.Distro)
	if err != nil {
		return err
	}
	binary, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer binary.Close()
	if err := platform.WSLWriteFrom(config.Distro, unixPath, binary); err != nil {
		return fmt.Errorf("Failed to write binary into WSL: %v", err)
	}
	if err := platform.WSLChmodExec(config.Distro, unixPath); err != nil {
		return err
	}
	if _, err := platform.EnsureManagedCLILinkInWSL(config.Distro, "copilot", unixPath); err != nil {
		log.Printf("Failed to expose Jean-managed copilot CLI in WSL: %v", err)
	}
	resetModelsCache()
	emitProgress(rt, "complete", "Copilot CLI installed", 100)
	return nil
}

// expectedChecksum reads the SHA-256 of asset from a SHA256SUMS.txt file
// ("<hex>  <name>" lines).
func expectedChecksum(ctx context.Context, url, asset string) (string, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return "", fmt.Errorf("Failed to download Copilot CLI checksums: %v", err)
	}
	defer resp.Body.Close()
	sum, ok := findChecksum(resp.Body, asset)
	if !ok {
		return "", fmt.Errorf("No checksum for %s in the Copilot CLI release", asset)
	}
	return sum, nil
}

func findChecksum(r io.Reader, asset string) (string, bool) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset && len(fields[0]) == 64 {
			return strings.ToLower(fields[0]), true
		}
	}
	return "", false
}

// downloadVerified streams url into file and fails unless its SHA-256 is
// want. file is rewound for reading.
func downloadVerified(ctx context.Context, url string, file *os.File, want string) error {
	resp, err := get(ctx, url)
	if err != nil {
		return fmt.Errorf("Failed to download Copilot CLI: %v", err)
	}
	defer resp.Body.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(file, hash), resp.Body); err != nil {
		return fmt.Errorf("Failed to download Copilot CLI: %v", err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("Copilot CLI download checksum mismatch (got %s, want %s)", got, want)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return nil
}

// extractBinary writes the archive entry named binaryName to dest (0755).
func extractBinary(archive *os.File, isZip bool, binaryName, dest string) error {
	var entry io.Reader
	if isZip {
		info, err := archive.Stat()
		if err != nil {
			return err
		}
		zr, err := zip.NewReader(archive, info.Size())
		if err != nil {
			return fmt.Errorf("Failed to read zip archive: %v", err)
		}
		for _, f := range zr.File {
			if path.Base(f.Name) == binaryName {
				rc, err := f.Open()
				if err != nil {
					return fmt.Errorf("Failed to read zip entry: %v", err)
				}
				defer rc.Close()
				entry = rc
				break
			}
		}
	} else {
		gz, err := gzip.NewReader(archive)
		if err != nil {
			return fmt.Errorf("Failed to read tar.gz archive: %v", err)
		}
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("Failed to read tar entry: %v", err)
			}
			if hdr.Typeflag == tar.TypeReg && path.Base(hdr.Name) == binaryName {
				entry = tr
				break
			}
		}
	}
	if entry == nil {
		return fmt.Errorf("Could not find '%s' in the Copilot CLI archive", binaryName)
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return fmt.Errorf("Failed to write binary: %v", err)
	}
	if _, err := io.Copy(out, entry); err != nil {
		out.Close()
		return fmt.Errorf("Failed to write binary: %v", err)
	}
	return out.Close()
}

// uninstall removes the Jean-managed Copilot CLI. A PATH install is left
// alone.
func uninstall(rt *core.Runtime) error {
	if err := runningSessionsError("uninstall"); err != nil {
		return err
	}
	if config := platform.GetWSLConfig(); config.Enabled {
		unixPath, err := wslBinaryPath(config.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLRemoveFile(config.Distro, unixPath); err != nil {
			return fmt.Errorf("Failed to remove Copilot CLI from WSL: %v", err)
		}
		return nil
	}
	if err := os.RemoveAll(CLIDir(rt)); err != nil {
		return fmt.Errorf("Failed to remove Copilot CLI directory: %v", err)
	}
	resetModelsCache()
	return nil
}
