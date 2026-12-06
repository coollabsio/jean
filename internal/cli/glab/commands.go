package glab

// Port of jean-core/src/glab_cli/commands.rs and the glab dispatch arms in
// jean-core/src/http_server/dispatch.rs.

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
	fallbackVersion   = "1.107.0"
	versionsCacheFile = "glab-versions-cache.json"
	userAgent         = "Jean-App/1.0"
	progressEvent     = "glab-cli:install-progress"
)

// Endpoints; tests point them at a local server.
var (
	// releasesAPI is the GitLab API for the glab project's releases.
	releasesAPI = "https://gitlab.com/api/v4/projects/gitlab-org%2Fcli/releases"
	// releaseDownloadBase serves assets at /v{version}/downloads/{asset}.
	releaseDownloadBase = "https://gitlab.com/gitlab-org/cli/-/releases"
)

// Status is GlabCliStatus.
type Status struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// ReleaseInfo is GlabReleaseInfo.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// InstallProgress is the glab-cli:install-progress payload.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

// AuthStatus is GlabAuthStatus.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
}

// PathDetection is GlabPathDetection.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

type gitlabRelease struct {
	TagName         string `json:"tag_name"`
	ReleasedAt      string `json:"released_at"`
	UpcomingRelease bool   `json:"upcoming_release"`
	Assets          struct {
		Links []json.RawMessage `json:"links"`
	} `json:"assets"`
}

func (r gitlabRelease) info() ReleaseInfo {
	return ReleaseInfo{
		Version:     strings.TrimPrefix(r.TagName, "v"),
		TagName:     r.TagName,
		PublishedAt: r.ReleasedAt,
		Prerelease:  r.UpcomingRelease,
	}
}

func init() {
	core.Command("check_glab_cli_installed", func(_ context.Context, rt *core.Runtime, _ struct{}) (Status, error) {
		return CheckInstalled(rt), nil
	})
	core.Command("detect_glab_in_path", func(_ context.Context, rt *core.Runtime, _ struct{}) (PathDetection, error) {
		return DetectInPath(rt), nil
	})
	core.Command("check_glab_cli_auth", func(_ context.Context, rt *core.Runtime, a struct {
		Hostname *string `json:"hostname"`
		Host     *string `json:"host"`
	}) (AuthStatus, error) {
		hostname := a.Hostname
		if hostname == nil {
			hostname = a.Host
		}
		host := ""
		if hostname != nil {
			host = *hostname
		}
		return CheckAuth(rt, host)
	})
	core.Command("get_available_glab_versions", func(ctx context.Context, rt *core.Runtime, _ struct{}) ([]ReleaseInfo, error) {
		return AvailableVersions(ctx, rt), nil
	})
	core.Command("check_glab_cli_version_exists", func(ctx context.Context, _ *core.Runtime, a struct {
		Version *string `json:"version"`
	}) (bool, error) {
		if a.Version == nil {
			return false, errors.New("Missing field: version")
		}
		return VersionExists(ctx, *a.Version)
	})
	core.Command("install_glab_cli", func(ctx context.Context, rt *core.Runtime, a struct {
		Version *string `json:"version"`
	}) (any, error) {
		return nil, Install(ctx, rt, a.Version)
	})
	core.Command("uninstall_glab_cli", func(_ context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		return nil, Uninstall(rt)
	})
}

// parseVersion returns the first digit-leading token of `glab --version`
// output ("glab 1.2.3 (date)", "glab version 1.2.3"), trailing punctuation
// removed.
func parseVersion(raw string) (string, bool) {
	for _, token := range strings.Fields(raw) {
		if token[0] >= '0' && token[0] <= '9' {
			return strings.TrimRightFunc(token, func(r rune) bool {
				return !(r < 128 && (r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'))
			}), true
		}
	}
	return "", false
}

// installedStatus is the status of an existing binary. Version text is
// parsed when possible, else kept as the trimmed output.
func installedStatus(versionOutput *string, binaryPath string) Status {
	var version *string
	if versionOutput != nil {
		trimmed := strings.TrimSpace(*versionOutput)
		if v, ok := parseVersion(trimmed); ok {
			trimmed = v
		}
		version = &trimmed
	}
	return Status{Installed: true, Version: version, Path: &binaryPath}
}

// archiveName is the official archive file name, used by the download URL
// and checksums.txt.
func archiveName(version, plat, ext string) string {
	return fmt.Sprintf("glab_%s_%s.%s", version, plat, ext)
}

func releaseAssetURL(version, plat, ext string) string {
	return fmt.Sprintf("%s/v%s/downloads/%s", releaseDownloadBase, version, archiveName(version, plat, ext))
}

func checksumsURL(version string) string {
	return fmt.Sprintf("%s/v%s/downloads/checksums.txt", releaseDownloadBase, version)
}

// expectedChecksum finds the digest for name in a checksums.txt body
// (`<digest>  <name>` or `<digest> *<name>`).
func expectedChecksum(checksums, name string) (string, bool) {
	for _, line := range strings.Split(checksums, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.TrimLeft(fields[1], "*") == name {
			return fields[0], true
		}
	}
	return "", false
}

// verifyArchiveChecksum compares the archive bytes to its checksums.txt entry.
func verifyArchiveChecksum(archive []byte, checksums, name string) error {
	expected, ok := expectedChecksum(checksums, name)
	if !ok {
		return fmt.Errorf("GitLab CLI checksums.txt has no entry for %s", name)
	}
	sum := sha256.Sum256(archive)
	actual := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actual, strings.TrimSpace(expected)) {
		return fmt.Errorf("GitLab CLI checksum mismatch for %s: expected %s, got %s", name, expected, actual)
	}
	return nil
}

// CheckInstalled mirrors check_glab_cli_installed.
func CheckInstalled(rt *core.Runtime) Status {
	binary := ResolveBinary(rt)
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		if !installed(binary) {
			return Status{}
		}
		var output *string
		if out, ok := platform.WSLToolVersion(wsl.Distro, binary); ok {
			output = &out
		}
		return installedStatus(output, binary)
	}
	if _, err := os.Stat(binary); err != nil {
		return Status{}
	}
	var output *string
	out, err := platform.CLICommand(binary, "", "--version").Output()
	switch {
	case err == nil:
		text := string(out)
		output = &text
	case errors.As(err, new(*exec.ExitError)):
		log.Printf("Failed to get GitLab CLI version")
	default:
		log.Printf("Failed to execute GitLab CLI: %v", err)
	}
	return installedStatus(output, binary)
}

// AvailableVersions mirrors get_available_glab_versions: the last five
// releases with assets, falling back to the disk cache, then fallbackVersion.
func AvailableVersions(ctx context.Context, rt *core.Runtime) []ReleaseInfo {
	versions, err := fetchVersions(ctx)
	if err == nil && len(versions) > 0 {
		saveVersionsCache(rt, versions)
		return versions
	}
	if err != nil {
		log.Printf("GitLab API request failed (%v), falling back to cache", err)
	} else {
		log.Printf("GitLab API returned empty releases, falling back to cache")
	}
	if cached, ok := loadVersionsCache(rt); ok {
		return cached
	}
	return fallbackVersions()
}

func statusText(code int) string { return fmt.Sprintf("%d %s", code, http.StatusText(code)) }

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return http.DefaultClient.Do(req)
}

func fetchVersions(ctx context.Context) ([]ReleaseInfo, error) {
	resp, err := get(ctx, releasesAPI+"?per_page=20")
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch releases: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("GitLab API returned status: %s", statusText(resp.StatusCode))
	}
	var releases []gitlabRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("Failed to parse GitLab API response: %v", err)
	}
	versions := []ReleaseInfo{}
	for _, r := range releases {
		if len(r.Assets.Links) == 0 {
			continue
		}
		versions = append(versions, r.info())
		if len(versions) == 5 {
			break
		}
	}
	return versions, nil
}

// VersionExists mirrors check_glab_cli_version_exists: whether release
// v<version> exists and has asset links.
func VersionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	resp, err := get(ctx, releasesAPI+"/v"+version)
	if err != nil {
		return false, fmt.Errorf("Failed to check GitLab CLI version: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, fmt.Errorf("GitLab API returned status: %s", statusText(resp.StatusCode))
	}
	var release gitlabRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return false, fmt.Errorf("Failed to parse GitLab release: %v", err)
	}
	return len(release.Assets.Links) > 0, nil
}

type cachedVersions struct {
	Versions  []ReleaseInfo `json:"versions"`
	FetchedAt string        `json:"fetched_at"`
}

func saveVersionsCache(rt *core.Runtime, versions []ReleaseInfo) {
	dir, err := ensureCLIDir(rt)
	if err != nil {
		log.Printf("Cannot resolve glab CLI dir for cache: %v", err)
		return
	}
	data, err := json.Marshal(cachedVersions{Versions: versions, FetchedAt: strconv.FormatInt(time.Now().Unix(), 10)})
	if err != nil {
		log.Printf("Failed to serialize glab versions cache: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, versionsCacheFile), data, 0o644); err != nil {
		log.Printf("Failed to write glab versions cache: %v", err)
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
		return "", fmt.Errorf("Failed to create GitLab CLI directory: %v", err)
	}
	return dir, nil
}

// hostPlatform is glab's (platform, archive extension) for this machine.
// glab names macOS "darwin" and ships it as tar.gz.
func hostPlatform() (string, string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return "darwin_arm64", "tar.gz", nil
	case "darwin/amd64":
		return "darwin_amd64", "tar.gz", nil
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

// wslPlatform is glab's Linux release for the WSL distro's architecture.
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

// runningSessionsError refuses to swap the binary while agents may use it.
func runningSessionsError() error {
	count := len(registry.RunningSessions())
	if count == 0 {
		return nil
	}
	verb := "sessions are"
	if count == 1 {
		verb = "session is"
	}
	return fmt.Errorf("Cannot install GitLab CLI while %d %s running. Please stop all active sessions first.", count, verb)
}

// download GETs url; what names it in request errors, readWhat in body
// read errors.
func download(ctx context.Context, url, what, readWhat string) ([]byte, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("Failed to download %s: %v", what, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("Failed to download %s: HTTP %s", what, statusText(resp.StatusCode))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to read %s: %v", readWhat, err)
	}
	return data, nil
}

// Install mirrors install_glab_cli: download glab from GitLab releases,
// verify it against checksums.txt, write it into <app data>/glab-cli (or the
// WSL distro), verify it runs, and expose it.
func Install(ctx context.Context, rt *core.Runtime, requested *string) error {
	if err := runningSessionsError(); err != nil {
		return err
	}
	wsl := platform.GetWSLConfig()
	emitProgress(rt, "starting", "Preparing installation...", 0)

	var version string
	if requested != nil {
		version = strings.TrimLeft(strings.TrimSpace(*requested), "v")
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
	name := archiveName(version, plat, ext)

	emitProgress(rt, "downloading", "Downloading GitLab CLI...", 20)
	archive, err := download(ctx, releaseAssetURL(version, plat, ext), "GitLab CLI", "archive content")
	if err != nil {
		return err
	}
	checksums, err := download(ctx, checksumsURL(version), "GitLab CLI checksums", "GitLab CLI checksums")
	if err != nil {
		return err
	}
	if err := verifyArchiveChecksum(archive, string(checksums), name); err != nil {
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

	emitProgress(rt, "installing", "Installing GitLab CLI...", 60)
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
		emitProgress(rt, "verifying", "Verifying installation...", 80)
		if _, ok := platform.WSLToolVersion(wsl.Distro, unixPath); !ok {
			return errors.New("GitLab CLI binary verification failed: could not run glab --version inside WSL")
		}
		emitProgress(rt, "complete", "Installation complete!", 100)
		if runtime.GOOS == "windows" {
			if _, err := platform.EnsureManagedCLILinkInWSL(wsl.Distro, "glab", unixPath); err != nil {
				log.Printf("Failed to expose Jean-managed glab CLI in WSL: %v", err)
			}
		}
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
	if _, err := platform.EnsureManagedCLILink("glab", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed glab CLI: %v", err)
	}
	return nil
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
		return fmt.Errorf("Failed to verify GitLab CLI: %v", err)
	}
	log.Printf("GitLab CLI verification failed - exit code: %d, stdout: %s, stderr: %s",
		cmd.ProcessState.ExitCode(), stdout.String(), stderr.String())
	detail := stderr.String()
	if detail == "" {
		detail = "Unknown error"
	}
	return fmt.Errorf("GitLab CLI binary verification failed: %s", detail)
}

// Uninstall mirrors uninstall_glab_cli. It is idempotent.
func Uninstall(rt *core.Runtime) error {
	dir := CLIDir(rt)
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("Failed to remove GitLab CLI directory: %v", err)
	}
	log.Printf("Removed Jean-managed GitLab CLI at %s", dir)
	return nil
}

// latestVersion mirrors fetch_latest_glab_version: the first stable release
// from the API, else from the cache, else fallbackVersion.
func latestVersion(ctx context.Context, rt *core.Runtime) string {
	firstStable := func(versions []ReleaseInfo) (string, bool) {
		for _, v := range versions {
			if !v.Prerelease {
				return v.Version, true
			}
		}
		return "", false
	}
	if versions, err := fetchVersions(ctx); err == nil {
		if v, ok := firstStable(versions); ok {
			return v
		}
	}
	log.Printf("Failed to fetch latest glab version from API, using fallback")
	if cached, ok := loadVersionsCache(rt); ok {
		if v, ok := firstStable(cached); ok {
			return v
		}
	}
	return fallbackVersion
}

// enclosedName mirrors zip's enclosed_name: false when the entry is
// absolute or escapes the archive root.
func enclosedName(name string) bool {
	if strings.Contains(name, "\x00") || strings.HasPrefix(name, "/") || filepath.IsAbs(name) {
		return false
	}
	for _, part := range strings.Split(strings.ReplaceAll(name, `\`, "/"), "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// extractFromZip returns glab[.exe] from a Windows release zip, matched by
// file name anywhere in the archive.
func extractFromZip(archive []byte, plat string) ([]byte, error) {
	expected := "glab"
	if strings.HasPrefix(plat, "windows_") {
		expected = "glab.exe"
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("Failed to open zip archive: %v", err)
	}
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || !enclosedName(file.Name) || path.Base(file.Name) != expected {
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
	return nil, fmt.Errorf("Binary '%s' not found inside glab zip archive", expected)
}

// extractFromTarGz returns glab from a macOS/Linux release tarball, matched
// by file name, skipping non-file entries.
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
		if header.Typeflag != tar.TypeReg || path.Base(header.Name) != "glab" {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("Failed to read binary from tar.gz: %v", err)
		}
		return data, nil
	}
	return nil, errors.New("Binary 'glab' not found inside glab tar.gz archive")
}

// authStatusArgs is `auth status`, plus `--hostname <host>` for a known host.
func authStatusArgs(hostname string) []string {
	args := []string{"auth", "status"}
	if host := strings.TrimSpace(hostname); host != "" {
		args = append(args, "--hostname", host)
	}
	return args
}

// stripANSI removes ESC [ ... <letter> sequences and lone ESC characters.
func stripANSI(input string) string {
	var out strings.Builder
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\x1b' {
			out.WriteRune(runes[i])
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '[' {
			i++
			for i+1 < len(runes) {
				i++
				if r := runes[i]; r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
					break
				}
			}
		}
	}
	return out.String()
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// loggedInHosts lists hosts with a successful `Logged in to <host> as` line.
// glab prints that line only after the user API call succeeds; checkmarks on
// protocol/token lines are not authentication.
func loggedInHosts(output string) []string {
	const marker = "logged in to "
	var hosts []string
	for _, line := range strings.Split(stripANSI(output), "\n") {
		line = strings.TrimSuffix(line, "\r")
		lower := asciiLower(line)
		idx := strings.Index(lower, marker)
		if idx < 0 || strings.HasSuffix(lower[:idx], "not ") {
			continue
		}
		fields := strings.Fields(line[idx+len(marker):])
		if len(fields) == 0 {
			continue
		}
		host := strings.Trim(fields[0], ",.()")
		if host == "" || strings.EqualFold(host, "as") {
			continue
		}
		hosts = append(hosts, host)
	}
	return hosts
}

// authStatusAuthenticated decides whether `glab auth status` output means
// signed in. With a hostname only that host counts, and a targeted command
// that exits 0 still counts when no success line parses. With no hostname
// any logged-in host counts: glab exits 1 when another instance fails.
func authStatusAuthenticated(exitOK bool, output, hostname string) bool {
	hosts := loggedInHosts(output)
	if host := strings.TrimSpace(hostname); host != "" {
		for _, h := range hosts {
			if strings.EqualFold(h, host) {
				return true
			}
		}
		return exitOK && len(hosts) == 0
	}
	return len(hosts) > 0 || exitOK
}

// CheckAuth mirrors check_glab_cli_auth. hostname is the project or remote
// GitLab host when one is known ("" for any configured instance).
func CheckAuth(rt *core.Runtime, hostname string) (AuthStatus, error) {
	binary := ResolveBinary(rt)
	wsl := platform.GetWSLConfig()
	if !wsl.Enabled {
		if _, err := os.Stat(binary); err != nil {
			msg := "GitLab CLI not installed"
			return AuthStatus{Error: &msg}, nil
		}
	} else if !installed(binary) {
		msg := "GitLab CLI not installed inside WSL"
		return AuthStatus{Error: &msg}, nil
	}

	hostname = strings.TrimSpace(hostname)
	cmd := platform.WSLAwareCommand(binary, "", authStatusArgs(hostname)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil && !errors.As(err, new(*exec.ExitError)) {
		return AuthStatus{}, fmt.Errorf("Failed to execute GitLab CLI: %v", err)
	}
	// glab writes status to stderr.
	if authStatusAuthenticated(err == nil, stdout.String()+stderr.String(), hostname) {
		return AuthStatus{Authenticated: true}, nil
	}
	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		detail = strings.TrimSpace(stdout.String())
	}
	log.Printf("GitLab CLI auth check failed: %s", detail)
	if detail == "" {
		detail = "GitLab CLI is not authenticated"
	}
	return AuthStatus{Error: &detail}, nil
}

// DetectInPath mirrors detect_glab_in_path: glab on PATH, skipping the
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
	d := platform.DetectCLIInPath("glab", jeanManaged, jeanManagedWSL)
	if !d.Found {
		return PathDetection{}
	}
	result := PathDetection{Found: true}
	if d.Path != "" {
		result.Path = &d.Path
	}
	if d.PackageManager != "" {
		result.PackageManager = &d.PackageManager
	}
	if v, ok := parseVersion(d.Version); ok {
		result.Version = &v
	}
	return result
}
