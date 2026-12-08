package serverupdate

import (
	"archive/tar"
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
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/jeanmcp"
)

const userAgent = "jean-server-updater"

// manifestURL is a variable only so tests can point it at a local server.
var manifestURL = "https://github.com/coollabsio/jean/releases/latest/download/server-latest.json"

// DesktopUpdate is a newer desktop release. Manual: the app cannot update
// itself (a deb or rpm install, or an app folder the user cannot write), so
// the user downloads and installs it.
type DesktopUpdate struct {
	Version string
	Notes   string
	Manual  bool
}

// CheckDesktopUpdate asks the desktop app's own updater (MyGo) for a newer
// release, or returns nil when Jean is up to date. internal/desktop sets it;
// it stays nil on headless hosts, which never call it.
var CheckDesktopUpdate func(ctx context.Context) (*DesktopUpdate, error)

// NewerRelease returns the latest release when it is newer than current,
// or nil. It reads server-latest.json, which every release publishes from
// the same tag as the desktop app.
func NewerRelease(ctx context.Context, current string) (*DesktopUpdate, error) {
	manifest, err := fetchManifest(ctx)
	if err != nil {
		return nil, err
	}
	latest := normalizeVersion(manifest.Version)
	if !isNewerVersion(latest, current) {
		return nil, nil
	}
	update := &DesktopUpdate{Version: latest, Manual: true}
	if manifest.Notes != nil {
		update.Notes = *manifest.Notes
	}
	return update, nil
}

// Process hooks, replaced in tests so they never touch the test binary or exit.
var (
	executablePath = func() (string, error) {
		p, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("Failed to resolve jean-server path: %v", err)
		}
		return p, nil
	}
	scheduleRestart = func() {
		go func() {
			time.Sleep(time.Second)
			if err := restartServerProcess(); err != nil {
				log.Printf("Failed to restart jean-server after update: %v", err)
				// Last resort: exit and hope a process supervisor restarts us.
				os.Exit(0)
			}
		}()
	}
	eligibility = updateEligibility
)

// PlatformAsset is one download in server-latest.json.
type PlatformAsset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// ServerUpdateManifest is server-latest.json.
type ServerUpdateManifest struct {
	Version   string                   `json:"version"`
	Notes     *string                  `json:"notes"`
	PubDate   *string                  `json:"pubDate"`
	Platforms map[string]PlatformAsset `json:"platforms"`
}

// HostUpdateChannel names which host update channel produced a status.
type HostUpdateChannel string

const (
	// ChannelServer is the headless server binary (server-latest.json).
	ChannelServer HostUpdateChannel = "server"
	// ChannelDesktop is the desktop app hosting Web Access (latest.json + native install).
	ChannelDesktop HostUpdateChannel = "desktop"
)

// ServerUpdateStatus is the check_server_update result.
type ServerUpdateStatus struct {
	UpdateAvailable bool    `json:"updateAvailable"`
	CurrentVersion  string  `json:"currentVersion"`
	LatestVersion   *string `json:"latestVersion"`
	Notes           *string `json:"notes"`
	// False in containers, when the binary is not writable, or when the
	// platform has no asset.
	CanUpdate bool              `json:"canUpdate"`
	Reason    *string           `json:"reason"`
	Channel   HostUpdateChannel `json:"channel"`
}

// ServerUpdateApplyResult is the apply_server_update result.
type ServerUpdateApplyResult struct {
	Success          bool   `json:"success"`
	Version          string `json:"version"`
	Message          string `json:"message"`
	RestartScheduled bool   `json:"restartScheduled"`
}

func init() {
	core.Command("check_server_update", func(ctx context.Context, _ *core.Runtime, _ struct{}) (ServerUpdateStatus, error) {
		return CheckServerUpdate(ctx)
	})
	core.Command("apply_server_update", func(ctx context.Context, rt *core.Runtime, _ struct{}) (ServerUpdateApplyResult, error) {
		return ApplyServerUpdate(ctx, rt)
	})
}

// CheckServerUpdate looks for a newer host release without installing it.
// Headless hosts read server-latest.json; desktop hosts ask the MyGo updater,
// so web clients show the same badge as the native shell.
func CheckServerUpdate(ctx context.Context) (ServerUpdateStatus, error) {
	if reason := devBuildRefusal(); reason != "" {
		channel := ChannelDesktop
		if isHeadlessHost() {
			channel = ChannelServer
		}
		return ServerUpdateStatus{CurrentVersion: appcmds.AppVersion(), Reason: &reason, Channel: channel}, nil
	}
	if isHeadlessHost() {
		return checkHeadlessServerUpdate(ctx)
	}
	return checkDesktopHostUpdate(ctx)
}

func checkHeadlessServerUpdate(ctx context.Context) (ServerUpdateStatus, error) {
	current := appcmds.AppVersion()
	elig := eligibility()
	if elig.hardBlock {
		return ServerUpdateStatus{CurrentVersion: current, Reason: elig.blockReason, Channel: ChannelServer}, nil
	}
	manifest, err := fetchManifest(ctx)
	if err != nil {
		return ServerUpdateStatus{}, err
	}
	latest := normalizeVersion(manifest.Version)
	available := isNewerVersion(latest, current)
	canUpdate, reason := elig.canUpdate, elig.blockReason
	if available {
		platform, err := currentPlatformKey()
		if err != nil {
			return ServerUpdateStatus{}, err
		}
		if _, ok := manifest.Platforms[platform]; !ok {
			canUpdate = false
			reason = core.Ptr(fmt.Sprintf("No update asset for platform '%s' in server-latest.json", platform))
		}
	}
	return ServerUpdateStatus{
		UpdateAvailable: available,
		CurrentVersion:  current,
		LatestVersion:   &latest,
		Notes:           manifest.Notes,
		CanUpdate:       canUpdate,
		Reason:          reason,
		Channel:         ChannelServer,
	}, nil
}

func checkDesktopHostUpdate(ctx context.Context) (ServerUpdateStatus, error) {
	current := appcmds.AppVersion()
	if CheckDesktopUpdate == nil {
		return ServerUpdateStatus{}, errors.New("This Jean has no desktop updater")
	}
	update, err := CheckDesktopUpdate(ctx)
	if err != nil {
		return ServerUpdateStatus{}, fmt.Errorf("Failed to check for desktop updates: %w", err)
	}
	latest := current
	var notes *string
	if update != nil {
		latest = normalizeVersion(update.Version)
		if strings.TrimSpace(update.Notes) != "" {
			notes = &update.Notes
		}
	}
	available := isNewerVersion(latest, current)
	canUpdate := available
	var reason *string
	switch {
	case available && update.Manual:
		canUpdate = false
		reason = core.Ptr("The host Jean desktop app cannot update itself. Download the new version from https://jean.build on the host.")
	case available:
		reason = core.Ptr("Install runs on the host Jean desktop app (native updater)")
	}
	return ServerUpdateStatus{
		UpdateAvailable: available,
		CurrentVersion:  current,
		LatestVersion:   &latest,
		Notes:           notes,
		// The native shell installs it via host:install-desktop-update.
		CanUpdate: canUpdate,
		Reason:    reason,
		Channel:   ChannelDesktop,
	}, nil
}

// ApplyServerUpdate downloads, verifies and installs the update, then
// schedules a restart. Desktop hosts instead ask the native shell to run its
// updater. Only ever called by a user action.
func ApplyServerUpdate(ctx context.Context, rt *core.Runtime) (ServerUpdateApplyResult, error) {
	if reason := devBuildRefusal(); reason != "" {
		return ServerUpdateApplyResult{}, errors.New(reason)
	}
	if !isHeadlessHost() {
		return applyDesktopHostUpdate(ctx, rt)
	}
	elig := eligibility()
	if !elig.canUpdate {
		if elig.blockReason != nil {
			return ServerUpdateApplyResult{}, errors.New(*elig.blockReason)
		}
		return ServerUpdateApplyResult{}, errors.New("Server update is not available on this host")
	}
	if err := refuseWhileSessionsRun("jean-server"); err != nil {
		return ServerUpdateApplyResult{}, err
	}

	manifest, err := fetchManifest(ctx)
	if err != nil {
		return ServerUpdateApplyResult{}, err
	}
	latest := normalizeVersion(manifest.Version)
	current := appcmds.AppVersion()
	if !isNewerVersion(latest, current) {
		return ServerUpdateApplyResult{Success: true, Version: current, Message: "Already running the latest version"}, nil
	}
	platform, err := currentPlatformKey()
	if err != nil {
		return ServerUpdateApplyResult{}, err
	}
	asset, ok := manifest.Platforms[platform]
	if !ok {
		return ServerUpdateApplyResult{}, fmt.Errorf("No update asset for platform '%s' in server-latest.json", platform)
	}

	progress := func(stage string) {
		_ = rt.Emit("server:update-progress", map[string]string{"stage": stage, "version": latest})
	}
	progress("downloading")
	archive, err := downloadBytes(ctx, asset.URL)
	if err != nil {
		return ServerUpdateApplyResult{}, err
	}
	if err := verifySHA256(archive, asset.SHA256); err != nil {
		return ServerUpdateApplyResult{}, err
	}
	progress("installing")
	binary, err := extractServerBinary(archive)
	if err != nil {
		return ServerUpdateApplyResult{}, err
	}
	if err := installBinaryAtomically(binary); err != nil {
		return ServerUpdateApplyResult{}, err
	}
	progress("restarting")
	scheduleRestart()

	return ServerUpdateApplyResult{
		Success:          true,
		Version:          latest,
		Message:          fmt.Sprintf("Installed jean-server %s; restart scheduled", latest),
		RestartScheduled: true,
	}, nil
}

func applyDesktopHostUpdate(ctx context.Context, rt *core.Runtime) (ServerUpdateApplyResult, error) {
	if err := refuseWhileSessionsRun("Jean"); err != nil {
		return ServerUpdateApplyResult{}, err
	}
	status, err := checkDesktopHostUpdate(ctx)
	if err != nil {
		return ServerUpdateApplyResult{}, err
	}
	if !status.UpdateAvailable {
		return ServerUpdateApplyResult{Success: true, Version: status.CurrentVersion, Message: "Already running the latest version"}, nil
	}
	if !status.CanUpdate {
		return ServerUpdateApplyResult{}, errors.New(*status.Reason)
	}
	latest := *status.LatestVersion
	// The native shell listens and runs its updater.
	if err := rt.Emit("host:install-desktop-update", map[string]string{"version": latest}); err != nil {
		return ServerUpdateApplyResult{}, err
	}
	return ServerUpdateApplyResult{
		Success: true,
		Version: latest,
		Message: fmt.Sprintf("Update %s requested on the host desktop app; it will download and install there", latest),
	}, nil
}

// devBuildRefusal explains why a build that is not a release never updates
// itself, or returns "" for a release build. A local build (dev BuildMode)
// has its own MCP name and data dir; a release binary in its place would
// use the release ones and fight the user's release install.
func devBuildRefusal() string {
	if jeanmcp.CurrentMode() == jeanmcp.ModeProd {
		return ""
	}
	product := "This Jean"
	if isHeadlessHost() {
		product = "This jean-server"
	}
	return product + " is a development build, not a release, so it does not update itself. Rebuild it from source to update it."
}

func refuseWhileSessionsRun(product string) error {
	running := registry.RunningSessions()
	if len(running) == 0 {
		return nil
	}
	verb := "s are"
	if len(running) == 1 {
		verb = " is"
	}
	return fmt.Errorf("Cannot update %s while %d session%s running. Stop active sessions first.", product, len(running), verb)
}

// isHeadlessHost reports whether this process is the headless server
// (JEAN_HEADLESS set to 1, true or yes).
func isHeadlessHost() bool {
	v := strings.TrimSpace(os.Getenv("JEAN_HEADLESS"))
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}

func fetchManifest(ctx context.Context) (ServerUpdateManifest, error) {
	var raw struct {
		Version   *string                  `json:"version"`
		Notes     *string                  `json:"notes"`
		PubDate   *string                  `json:"pubDate"`
		Platforms map[string]PlatformAsset `json:"platforms"`
	}
	if err := fetchJSON(ctx, manifestURL, "server update manifest", &raw); err != nil {
		return ServerUpdateManifest{}, err
	}
	switch {
	case raw.Version == nil:
		return ServerUpdateManifest{}, errors.New("Invalid server update manifest: missing field `version`")
	case raw.Platforms == nil:
		return ServerUpdateManifest{}, errors.New("Invalid server update manifest: missing field `platforms`")
	}
	return ServerUpdateManifest{Version: *raw.Version, Notes: raw.Notes, PubDate: raw.PubDate, Platforms: raw.Platforms}, nil
}

// fetchJSON GETs url and decodes the body into out. what names the document
// in errors ("server update manifest").
func fetchJSON(ctx context.Context, url, what string, out any) error {
	body, err := get(ctx, url, 30*time.Second, "Failed to fetch "+what)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("Invalid %s: %v", what, err)
	}
	return nil
}

func downloadBytes(ctx context.Context, url string) ([]byte, error) {
	return get(ctx, url, 300*time.Second, "Failed to download server update")
}

func get(ctx context.Context, url string, timeout time.Duration, failure string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", failure, err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", failure, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s: HTTP %s", failure, statusDisplay(resp.StatusCode))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to read server update bytes: %v", err)
	}
	return body, nil
}

// statusDisplay formats a status as "404 Not Found".
func statusDisplay(code int) string {
	text := http.StatusText(code)
	if text == "" {
		text = "<unknown status code>"
	}
	return fmt.Sprintf("%d %s", code, text)
}

// verifySHA256 accepts a bare hex digest or a `shasum -a 256` line
// ("<hash>  <file>").
func verifySHA256(data []byte, expected string) error {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if fields := strings.Fields(expected); len(fields) > 0 {
		expected = fields[0]
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return fmt.Errorf("Server update checksum mismatch (expected %s, got %s)", expected, actual)
	}
	return nil
}

// extractServerBinary returns the first jean-server file in a .tar.gz.
// Release assets are named jean-server-linux-<arch>; local builds jean-server.
func extractServerBinary(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("Failed to read server update tar entries: %v", err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil, errors.New("jean-server binary not found inside update archive")
		}
		if err != nil {
			return nil, fmt.Errorf("Failed to read server update tar entry: %v", err)
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		name := filepath.Base(filepath.FromSlash(hdr.Name))
		if name != "jean-server" && !strings.HasPrefix(name, "jean-server-linux-") {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("Failed to read jean-server from archive: %v", err)
		}
		if len(data) == 0 {
			return nil, errors.New("Extracted jean-server binary is empty")
		}
		return data, nil
	}
}

// installBinaryAtomically writes binary next to the running executable and
// renames it over the executable.
func installBinaryAtomically(binary []byte) error {
	target, err := executablePath()
	if err != nil {
		return err
	}
	temp := filepath.Join(filepath.Dir(target), fmt.Sprintf("%s.new-%d", filepath.Base(target), os.Getpid()))
	if err := os.WriteFile(temp, binary, 0o755); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("Failed to write update binary: %v", err)
	}
	// WriteFile's mode is masked by umask and ignored for an existing file.
	if err := os.Chmod(temp, 0o755); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("Failed to set update binary permissions: %v", err)
	}
	if err := os.Rename(temp, target); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("Failed to replace jean-server binary at %s: %v", target, err)
	}
	return nil
}

type updateEligibilityResult struct {
	canUpdate   bool
	hardBlock   bool
	blockReason *string
}

func updateEligibility() updateEligibilityResult {
	if runtime.GOOS != "linux" {
		return updateEligibilityResult{hardBlock: true, blockReason: core.Ptr("Server update is only supported on Linux")}
	}
	if isContainerized() {
		return updateEligibilityResult{hardBlock: true, blockReason: core.Ptr("Running in a container; update the jean-server image instead")}
	}
	path, err := executablePath()
	if err != nil {
		return updateEligibilityResult{blockReason: core.Ptr(err.Error())}
	}
	if !dirIsWritable(filepath.Dir(path)) {
		return updateEligibilityResult{blockReason: core.Ptr(fmt.Sprintf("Cannot write to jean-server binary at %s", path))}
	}
	if _, err := currentPlatformKey(); err != nil {
		return updateEligibilityResult{hardBlock: true, blockReason: core.Ptr("Unsupported CPU architecture for server updates")}
	}
	return updateEligibilityResult{canUpdate: true}
}

// dirIsWritable probes dir with a throwaway file, as the rename needs.
func dirIsWritable(dir string) bool {
	probe := filepath.Join(dir, fmt.Sprintf(".jean-update-probe-%d", os.Getpid()))
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return false
	}
	_ = os.Remove(probe)
	return true
}

func currentPlatformKey() (string, error) {
	switch runtime.GOARCH {
	case "amd64":
		return "linux-amd64", nil
	case "arm64":
		return "linux-arm64", nil
	}
	return "", fmt.Errorf("Unsupported architecture for server updates: %s", runtime.GOARCH)
}

func isContainerized() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if _, ok := os.LookupEnv("container"); ok {
		return true
	}
	cgroup, err := os.ReadFile("/proc/1/cgroup")
	if err != nil {
		return false
	}
	for _, marker := range []string{"docker", "containerd", "kubepods", "podman"} {
		if bytes.Contains(cgroup, []byte(marker)) {
			return true
		}
	}
	return false
}

func normalizeVersion(v string) string {
	return strings.TrimLeft(strings.TrimSpace(v), "v")
}

func isNewerVersion(candidate, current string) bool {
	return compareVersions(candidate, current) > 0
}

// compareVersions compares dotted numeric versions, ignoring any -suffix.
// A part that is not a number counts as 0.
func compareVersions(a, b string) int {
	ap, bp := versionParts(a), versionParts(b)
	for i := range max(len(ap), len(bp)) {
		var av, bv uint64
		if i < len(ap) {
			av = ap[i]
		}
		if i < len(bp) {
			bv = bp[i]
		}
		if av != bv {
			if av > bv {
				return 1
			}
			return -1
		}
	}
	return 0
}

func versionParts(v string) []uint64 {
	main, _, _ := strings.Cut(normalizeVersion(v), "-")
	parts := strings.Split(main, ".")
	out := make([]uint64, len(parts))
	for i, p := range parts {
		// A part that is not a u32 counts as 0; ParseUint returns the max value on overflow.
		if n, err := strconv.ParseUint(p, 10, 32); err == nil {
			out[i] = n
		}
	}
	return out
}
