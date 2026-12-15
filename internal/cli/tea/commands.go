package tea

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

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

const (
	// MinVersion is the oldest tea Jean offers. The Gitea integration runs
	// `tea api` for every call and sends request bodies with --data, which
	// tea 0.13.0 added. tea 0.12.0 has `tea api` without --data, and splits
	// --field values at commas.
	MinVersion = "0.13.0"
	// fallbackVersion is used when the API fails and no cache exists. The
	// download URL pattern is stable for any valid version.
	fallbackVersion   = "0.16.0"
	versionsCacheFile = "tea-versions-cache.json"
	userAgent         = "Jean-App/1.0"
	progressEvent     = "tea-cli:install-progress"
)

// Endpoints; tests point them at a local server.
var (
	// releasesAPI is the Gitea API for tea's releases on gitea.com.
	releasesAPI = "https://gitea.com/api/v1/repos/gitea/tea/releases"
	// downloadBase serves /{version}/tea-{version}-{os}-{arch}[.exe] and
	// /{version}/checksums.txt.
	downloadBase = "https://dl.gitea.com/tea"
)

// Status is TeaCliStatus.
type Status struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// ReleaseInfo is TeaReleaseInfo.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// InstallProgress is the tea-cli:install-progress payload.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

// AuthStatus is TeaAuthStatus.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
}

// PathDetection is TeaPathDetection.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

type giteaRelease struct {
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
	Draft       bool   `json:"draft"`
}

func (r giteaRelease) info() ReleaseInfo {
	return ReleaseInfo{
		Version:     strings.TrimPrefix(r.TagName, "v"),
		TagName:     r.TagName,
		PublishedAt: r.PublishedAt,
		Prerelease:  r.Prerelease,
	}
}

func init() {
	core.Command("check_tea_cli_installed", func(_ context.Context, rt *core.Runtime, _ struct{}) (Status, error) {
		return CheckInstalled(rt), nil
	})
	core.Command("detect_tea_in_path", func(_ context.Context, rt *core.Runtime, _ struct{}) (PathDetection, error) {
		return DetectInPath(rt), nil
	})
	core.Command("check_tea_cli_auth", func(ctx context.Context, rt *core.Runtime, a struct {
		Hostname *string `json:"hostname"`
	}) (AuthStatus, error) {
		host := ""
		if a.Hostname != nil {
			host = *a.Hostname
		}
		return CheckAuth(ctx, rt, host)
	})
	core.Command("get_available_tea_versions", func(ctx context.Context, rt *core.Runtime, _ struct{}) ([]ReleaseInfo, error) {
		return AvailableVersions(ctx, rt), nil
	})
	core.CommandRequired("check_tea_cli_version_exists", []string{"version"}, func(ctx context.Context, _ *core.Runtime, a struct {
		Version string `json:"version"`
	}) (bool, error) {
		return VersionExists(ctx, a.Version)
	})
	core.Command("install_tea_cli", func(ctx context.Context, rt *core.Runtime, a struct {
		Version *string `json:"version"`
	}) (any, error) {
		return nil, Install(ctx, rt, a.Version)
	})
	core.Command("uninstall_tea_cli", func(_ context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		return nil, Uninstall(rt)
	})
}

// parseVersion returns the first digit-leading token of `tea --version`
// output ("Version: 0.16.0\tgolang: 1.26", "tea version 0.9.2 built with
// ..."), ANSI styling and trailing punctuation removed.
func parseVersion(raw string) (string, bool) {
	for _, token := range strings.Fields(stripANSI(raw)) {
		if token[0] >= '0' && token[0] <= '9' {
			return strings.TrimRightFunc(token, func(r rune) bool {
				return !(r < 128 && (r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'))
			}), true
		}
	}
	return "", false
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

// atLeastMinVersion reports whether version (x.y.z, optional "v" and
// pre-release suffix) is MinVersion or newer.
func atLeastMinVersion(version string) bool {
	parse := func(v string) [3]int {
		var n [3]int
		release, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "-")
		for i, part := range strings.SplitN(release, ".", 3) {
			n[i], _ = strconv.Atoi(part)
		}
		return n
	}
	got, oldest := parse(version), parse(MinVersion)
	for i := range got {
		if got[i] != oldest[i] {
			return got[i] > oldest[i]
		}
	}
	return true
}

// errTooOld is the error for a version without `tea api`.
func errTooOld(version string) error {
	return fmt.Errorf("tea %s is too old: Jean needs tea %s or newer", version, MinVersion)
}

// installedStatus is the status of an existing binary. Version text is
// parsed when possible, else kept as the trimmed output.
func installedStatus(versionOutput *string, binaryPath string) Status {
	var version *string
	if versionOutput != nil {
		trimmed := strings.TrimSpace(stripANSI(*versionOutput))
		if v, ok := parseVersion(trimmed); ok {
			trimmed = v
		}
		version = &trimmed
	}
	return Status{Installed: true, Version: version, Path: &binaryPath}
}

// assetName is the release binary's file name, used by the download URL and
// checksums.txt. plat is "<os>-<arch>" with ".exe" on Windows.
func assetName(version, plat string) string {
	return fmt.Sprintf("tea-%s-%s", version, plat)
}

func assetURL(version, plat string) string {
	return fmt.Sprintf("%s/%s/%s", downloadBase, version, assetName(version, plat))
}

func checksumsURL(version string) string {
	return fmt.Sprintf("%s/%s/checksums.txt", downloadBase, version)
}

// expectedChecksum finds the digest for name in a checksums.txt body
// (`<digest>  <name>` or `<digest> *<name>`).
func expectedChecksum(checksums, name string) (string, bool) {
	for _, line := range strings.Split(checksums, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if strings.TrimLeft(fields[1], "*") == name {
			return fields[0], true
		}
	}
	return "", false
}

// verifyChecksum compares the binary's SHA-256 hex digest to its
// checksums.txt entry.
func verifyChecksum(actual, checksums, name string) error {
	expected, ok := expectedChecksum(checksums, name)
	if !ok {
		return fmt.Errorf("Gitea CLI checksums.txt has no entry for %s", name)
	}
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("Gitea CLI checksum mismatch for %s: expected %s, got %s", name, expected, actual)
	}
	return nil
}

// hostPlatform is tea's "<os>-<arch>" release suffix for goos/goarch. tea
// ships 32-bit ARM Linux as arm-5/6/7; Jean takes arm-7.
func hostPlatform(goos, goarch string) (string, error) {
	switch goos + "/" + goarch {
	case "darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "freebsd/amd64":
		return goos + "-" + goarch, nil
	case "linux/arm":
		return "linux-arm-7", nil
	case "windows/amd64", "windows/arm64":
		return goos + "-" + goarch + ".exe", nil
	}
	return "", errors.New("Unsupported platform")
}

// wslPlatform is tea's Linux release for the WSL distro's architecture.
func wslPlatform(distro string) (string, error) {
	switch arch, _ := platform.WSLDetectArch(distro); arch {
	case "linux-x64":
		return "linux-amd64", nil
	case "linux-arm64":
		return "linux-arm64", nil
	}
	return "", errors.New("Unsupported WSL architecture (expected x86_64 or aarch64)")
}

// CheckInstalled reports whether tea is installed, and its version.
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
		log.Printf("Failed to get Gitea CLI version")
	default:
		log.Printf("Failed to execute Gitea CLI: %v", err)
	}
	return installedStatus(output, binary)
}

// AvailableVersions returns the last five releases Jean supports, falling
// back to the disk cache, then fallbackVersion.
func AvailableVersions(ctx context.Context, rt *core.Runtime) []ReleaseInfo {
	versions, err := fetchVersions(ctx)
	if err == nil && len(versions) > 0 {
		saveVersionsCache(rt, versions)
		return versions
	}
	if err != nil {
		log.Printf("tea releases request failed (%v), falling back to cache", err)
	}
	if cached, ok := loadVersionsCache(rt); ok {
		return cached
	}
	return []ReleaseInfo{{Version: fallbackVersion, TagName: "v" + fallbackVersion}}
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

// getJSON GETs url into v. found is false on 404.
func getJSON(ctx context.Context, url string, v any) (found bool, err error) {
	resp, err := get(ctx, url)
	if err != nil {
		return false, fmt.Errorf("Failed to fetch tea releases: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, fmt.Errorf("gitea.com returned status: %s", statusText(resp.StatusCode))
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return false, fmt.Errorf("Failed to parse tea releases: %v", err)
	}
	return true, nil
}

// supportedReleases keeps the first five published releases at or above
// MinVersion, in the API's newest-first order.
func supportedReleases(releases []giteaRelease) []ReleaseInfo {
	versions := []ReleaseInfo{}
	for _, r := range releases {
		if r.Draft || !atLeastMinVersion(r.TagName) {
			continue
		}
		versions = append(versions, r.info())
		if len(versions) == 5 {
			break
		}
	}
	return versions
}

func fetchVersions(ctx context.Context) ([]ReleaseInfo, error) {
	var releases []giteaRelease
	if _, err := getJSON(ctx, releasesAPI+"?limit=20", &releases); err != nil {
		return nil, err
	}
	return supportedReleases(releases), nil
}

// VersionExists reports whether release v<version> exists. A release older
// than MinVersion is an error that says so.
func VersionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	if !atLeastMinVersion(version) {
		return false, errTooOld(version)
	}
	var release giteaRelease
	found, err := getJSON(ctx, releasesAPI+"/tags/v"+version, &release)
	if err != nil {
		return false, err
	}
	return found && !release.Draft, nil
}

type cachedVersions struct {
	Versions  []ReleaseInfo `json:"versions"`
	FetchedAt string        `json:"fetched_at"`
}

func saveVersionsCache(rt *core.Runtime, versions []ReleaseInfo) {
	dir, err := ensureCLIDir(rt)
	if err != nil {
		log.Printf("Cannot resolve tea CLI dir for cache: %v", err)
		return
	}
	data, _ := json.Marshal(cachedVersions{Versions: versions, FetchedAt: strconv.FormatInt(time.Now().Unix(), 10)})
	if err := os.WriteFile(filepath.Join(dir, versionsCacheFile), data, 0o644); err != nil {
		log.Printf("Failed to write tea versions cache: %v", err)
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

func ensureCLIDir(rt *core.Runtime) (string, error) {
	dir := CLIDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create Gitea CLI directory: %v", err)
	}
	return dir, nil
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
	return fmt.Errorf("Cannot install Gitea CLI while %d %s running. Please stop all active sessions first.", count, verb)
}

// openURL GETs url and returns the body of a 2xx response; what names it in
// errors.
func openURL(ctx context.Context, url, what string) (io.ReadCloser, error) {
	resp, err := get(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("Failed to download %s: %v", what, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, fmt.Errorf("Failed to download %s: HTTP %s", what, statusText(resp.StatusCode))
	}
	return resp.Body, nil
}

// downloadBinary spools the release binary into a temp file in dir.
func downloadBinary(ctx context.Context, url, dir string) (*platform.TempFile, error) {
	body, err := openURL(ctx, url, "Gitea CLI")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	binary, err := platform.SpoolToTemp(dir, body)
	if err != nil {
		return nil, fmt.Errorf("Failed to read Gitea CLI: %v", err)
	}
	return binary, nil
}

// downloadChecksums returns checksums.txt, read up to 1 MB.
func downloadChecksums(ctx context.Context, url string) (string, error) {
	body, err := openURL(ctx, url, "Gitea CLI checksums")
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("Failed to read Gitea CLI checksums: %v", err)
	}
	return string(data), nil
}

// latestVersion returns the first stable supported release from the API,
// else from the cache, else fallbackVersion.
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
	log.Printf("Failed to fetch latest tea version from API, using fallback")
	if cached, ok := loadVersionsCache(rt); ok {
		if v, ok := firstStable(cached); ok {
			return v
		}
	}
	return fallbackVersion
}

// Install downloads tea from dl.gitea.com (a plain executable, no archive),
// verifies it against checksums.txt, writes it into <app data>/tea-cli (or
// the WSL distro), verifies it runs, and exposes it to user terminals.
func Install(ctx context.Context, rt *core.Runtime, requested *string) error {
	if err := runningSessionsError(); err != nil {
		return err
	}
	wsl := platform.GetWSLConfig()
	emitProgress(rt, "starting", "Preparing installation...", 0)

	version := ""
	if requested != nil {
		version = strings.TrimLeft(strings.TrimSpace(*requested), "v")
	}
	if version == "" {
		version = latestVersion(ctx, rt)
	}
	if !atLeastMinVersion(version) {
		return errTooOld(version)
	}
	plat, err := hostPlatform(runtime.GOOS, runtime.GOARCH)
	if wsl.Enabled {
		plat, err = wslPlatform(wsl.Distro)
	}
	if err != nil {
		return err
	}

	// Spool to the install dir: the OS temp dir is RAM-backed on many servers.
	spoolDir := ""
	if !wsl.Enabled {
		if spoolDir, err = ensureCLIDir(rt); err != nil {
			return err
		}
	}

	emitProgress(rt, "downloading", "Downloading Gitea CLI...", 20)
	binary, err := downloadBinary(ctx, assetURL(version, plat), spoolDir)
	if err != nil {
		return err
	}
	defer binary.Close()
	checksums, err := downloadChecksums(ctx, checksumsURL(version))
	if err != nil {
		return err
	}
	if err := verifyChecksum(binary.SHA256, checksums, assetName(version, plat)); err != nil {
		return err
	}

	emitProgress(rt, "installing", "Installing Gitea CLI...", 60)
	if wsl.Enabled {
		unixPath, err := wslBinaryPath(wsl.Distro)
		if err != nil {
			return err
		}
		if err := platform.WSLWriteFrom(wsl.Distro, unixPath, binary); err != nil {
			return fmt.Errorf("Failed to write binary into WSL: %v", err)
		}
		if err := platform.WSLChmodExec(wsl.Distro, unixPath); err != nil {
			return err
		}
		emitProgress(rt, "verifying", "Verifying installation...", 80)
		if _, ok := platform.WSLToolVersion(wsl.Distro, unixPath); !ok {
			return errors.New("Gitea CLI binary verification failed: could not run tea --version inside WSL")
		}
		emitProgress(rt, "complete", "Installation complete!", 100)
		if runtime.GOOS == "windows" {
			if _, err := platform.EnsureManagedCLILinkInWSL(wsl.Distro, "tea", unixPath); err != nil {
				log.Printf("Failed to expose Jean-managed tea CLI in WSL: %v", err)
			}
		}
		return nil
	}

	binaryPath := ManagedBinaryPath(rt)
	if err := platform.WriteBinaryFrom(binaryPath, binary, nil); err != nil {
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
	if _, err := platform.EnsureManagedCLILink("tea", binaryPath); err != nil {
		log.Printf("Failed to expose Jean-managed tea CLI: %v", err)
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
		return fmt.Errorf("Failed to verify Gitea CLI: %v", err)
	}
	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		detail = "Unknown error"
	}
	return fmt.Errorf("Gitea CLI binary verification failed: %s", detail)
}

// Uninstall removes the Jean-managed tea. It is idempotent.
func Uninstall(rt *core.Runtime) error {
	dir := CLIDir(rt)
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("Failed to remove Gitea CLI directory: %v", err)
	}
	log.Printf("Removed Jean-managed Gitea CLI at %s", dir)
	return nil
}

// teaLogin is one entry of `tea login list -o json`. tea prints every value
// as a string.
type teaLogin struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	SSHHost string `json:"ssh_host"`
}

// loginForHost picks the login for hostname from `tea login list -o json`
// output: the first whose URL or SSH host is hostname, or with no hostname
// the first login. ok is false when none matches.
func loginForHost(listJSON, hostname string) (teaLogin, bool, error) {
	var logins []teaLogin
	if err := json.Unmarshal([]byte(strings.TrimSpace(listJSON)), &logins); err != nil {
		return teaLogin{}, false, fmt.Errorf("Failed to parse tea login list: %v", err)
	}
	hostname = strings.TrimSpace(hostname)
	for _, l := range logins {
		if hostname == "" {
			return l, true, nil
		}
		served := projects.TeaLogin{Name: l.Name, URL: l.URL, SSHHost: l.SSHHost}.Hosts()
		for _, h := range served {
			if strings.EqualFold(h, hostname) {
				return l, true, nil
			}
		}
	}
	return teaLogin{}, false, nil
}

// runTea runs binary with args and returns stdout. The error carries
// stderr when tea exits non-zero.
func runTea(ctx context.Context, binary string, args ...string) (string, error) {
	cmd := platform.WSLAwareCommand(binary, "", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("Failed to execute Gitea CLI: %v", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	err := cmd.Wait()
	stop()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		detail := strings.TrimSpace(stripANSI(stderr.String()))
		if detail == "" {
			detail = err.Error()
		}
		return "", errors.New(detail)
	}
	return stdout.String(), nil
}

// CheckAuth reports whether tea has a login for hostname, the project's
// Gitea host ("" for any login). When tea can verify the login's token
// (`tea login status`, tea 0.16+), an invalid token is not authenticated.
func CheckAuth(ctx context.Context, rt *core.Runtime, hostname string) (AuthStatus, error) {
	binary := ResolveBinary(rt)
	if !installed(binary) {
		msg := "Gitea CLI not installed"
		if platform.GetWSLConfig().Enabled {
			msg = "Gitea CLI not installed inside WSL"
		}
		return AuthStatus{Error: &msg}, nil
	}
	fail := func(msg string) (AuthStatus, error) {
		log.Printf("Gitea CLI auth check failed: %s", msg)
		return AuthStatus{Error: &msg}, nil
	}

	list, err := runTea(ctx, binary, "login", "list", "--output", "json")
	if err != nil {
		return fail(err.Error())
	}
	login, ok, err := loginForHost(list, hostname)
	if err != nil {
		return fail(err.Error())
	}
	if !ok {
		if strings.TrimSpace(hostname) == "" {
			return fail("No tea login found. Run 'tea login add' first.")
		}
		return fail(fmt.Sprintf("No tea login for %s. Run 'tea login add --url https://%s' first.", hostname, hostname))
	}

	status, err := runTea(ctx, binary, "login", "status", login.Name, "--output", "json")
	if err != nil {
		// tea before 0.16 has no `login status`; the login is enough there.
		return AuthStatus{Authenticated: true}, nil
	}
	var rows []struct {
		Valid string `json:"valid"`
	}
	if json.Unmarshal([]byte(status), &rows) == nil && len(rows) == 1 && rows[0].Valid == "false" {
		return fail(fmt.Sprintf("The token of tea login '%s' is invalid or expired. Run 'tea login add' again.", login.Name))
	}
	return AuthStatus{Authenticated: true}, nil
}

// DetectInPath finds tea on PATH, skipping the Jean-managed binary.
func DetectInPath(rt *core.Runtime) PathDetection {
	jeanManaged, err := filepath.EvalSymlinks(ManagedBinaryPath(rt))
	if err != nil {
		jeanManaged = ""
	}
	jeanManagedWSL := ""
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		jeanManagedWSL, _ = wslBinaryPath(wsl.Distro)
	}
	d := platform.DetectCLIInPath("tea", jeanManaged, jeanManagedWSL)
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
