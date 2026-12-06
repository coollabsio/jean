package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

var releasesAPI = "https://api.github.com/repos/openai/codex/releases"

const (
	githubAPIAccept  = "application/vnd.github+json"
	githubAPIVersion = "2022-11-28"
	// fallbackVersion is used when the API fails and no cache exists.
	fallbackVersion   = "0.116.0-alpha.12"
	versionsCacheFile = "codex-versions-cache.json"
)

var githubClient = &http.Client{}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	PublishedAt string        `json:"published_at"`
	Prerelease  bool          `json:"prerelease"`
	Assets      []githubAsset `json:"assets"`
}

type archiveFormat int

const (
	formatTarGz archiveFormat = iota
	formatZip
)

// assetCandidate is one release asset that can hold the binary for a target.
type assetCandidate struct {
	Name         string
	BinaryTarget string
	Format       archiveFormat
}

// extractVersionFromTag finds the version in tags like "v0.104.0" or
// "rust-v0.104.0".
func extractVersionFromTag(tag string) string {
	for _, part := range strings.Split(tag, "v") {
		trimmed := strings.TrimRight(part, "-")
		if trimmed != "" && trimmed[0] >= '0' && trimmed[0] <= '9' && strings.Contains(trimmed, ".") {
			return trimmed
		}
	}
	return tag
}

// codexTarget is the release target triple for this host.
func codexTarget() (string, error) {
	targets := map[string]string{
		"darwin/arm64":  "aarch64-apple-darwin",
		"darwin/amd64":  "x86_64-apple-darwin",
		"linux/amd64":   "x86_64-unknown-linux-musl",
		"linux/arm64":   "aarch64-unknown-linux-musl",
		"windows/amd64": "x86_64-pc-windows-msvc",
		"windows/arm64": "aarch64-pc-windows-msvc",
	}
	if t, ok := targets[runtime.GOOS+"/"+runtime.GOARCH]; ok {
		return t, nil
	}
	return "", errors.New("Unsupported platform")
}

// targetForWSLArch maps platform.WSLDetectArch output to a target triple.
func targetForWSLArch(wslEnabled bool, arch string) (string, error) {
	if !wslEnabled {
		return codexTarget()
	}
	switch arch {
	case "linux-x64":
		return "x86_64-unknown-linux-musl", nil
	case "linux-arm64":
		return "aarch64-unknown-linux-musl", nil
	}
	return "", errors.New("Unsupported WSL architecture (expected x86_64 or aarch64)")
}

// runtimeTarget is the target of the machine Codex runs on: the WSL distro
// in WSL mode, else the host.
func runtimeTarget() (string, error) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		arch, _ := platform.WSLDetectArch(wsl.Distro)
		return targetForWSLArch(true, arch)
	}
	return codexTarget()
}

func codexAssetCandidates(target string) []assetCandidate {
	tarGz := func(t string) assetCandidate {
		return assetCandidate{Name: "codex-" + t + ".tar.gz", BinaryTarget: t, Format: formatTarGz}
	}
	switch target {
	case "x86_64-unknown-linux-musl":
		return []assetCandidate{tarGz(target), tarGz("x86_64-unknown-linux-gnu")}
	case "aarch64-unknown-linux-musl":
		return []assetCandidate{tarGz(target), tarGz("aarch64-unknown-linux-gnu")}
	case "x86_64-unknown-linux-gnu":
		return []assetCandidate{tarGz(target), tarGz("x86_64-unknown-linux-musl")}
	case "aarch64-unknown-linux-gnu":
		return []assetCandidate{tarGz(target), tarGz("aarch64-unknown-linux-musl")}
	case "x86_64-pc-windows-msvc", "aarch64-pc-windows-msvc":
		return []assetCandidate{{Name: "codex-" + target + ".exe.zip", BinaryTarget: target, Format: formatZip}}
	}
	return []assetCandidate{tarGz(target)}
}

func candidateNames(candidates []assetCandidate) []string {
	names := make([]string, len(candidates))
	for i, c := range candidates {
		names[i] = c.Name
	}
	return names
}

// bwrapAssetCandidates lists the bubblewrap helper assets for a Linux target.
// Codex looks for codex-resources/bwrap next to its binary when the system
// has no bubblewrap.
func bwrapAssetCandidates(target string) []assetCandidate {
	if !strings.Contains(target, "linux") {
		return nil
	}
	var targets []string
	switch {
	case strings.Contains(target, "x86_64"):
		targets = []string{"x86_64-unknown-linux-musl", "x86_64-unknown-linux-gnu"}
	case strings.Contains(target, "aarch64"):
		targets = []string{"aarch64-unknown-linux-musl", "aarch64-unknown-linux-gnu"}
	default:
		targets = []string{target}
	}
	out := make([]assetCandidate, len(targets))
	for i, t := range targets {
		out[i] = assetCandidate{Name: "bwrap-" + t + ".tar.gz", BinaryTarget: t, Format: formatTarGz}
	}
	return out
}

// codeModeHostAssetCandidates lists the codex-code-mode-host assets. Codex
// 0.147+ spawns this sibling binary for local tool execution.
func codeModeHostAssetCandidates(target string) []assetCandidate {
	targets := []string{target}
	switch target {
	case "x86_64-unknown-linux-musl", "x86_64-unknown-linux-gnu":
		targets = []string{"x86_64-unknown-linux-musl", "x86_64-unknown-linux-gnu"}
	case "aarch64-unknown-linux-musl", "aarch64-unknown-linux-gnu":
		targets = []string{"aarch64-unknown-linux-musl", "aarch64-unknown-linux-gnu"}
	}
	out := make([]assetCandidate, len(targets))
	for i, t := range targets {
		if strings.Contains(t, "windows") {
			out[i] = assetCandidate{Name: "codex-code-mode-host-" + t + ".exe.zip", BinaryTarget: t, Format: formatZip}
		} else {
			out[i] = assetCandidate{Name: "codex-code-mode-host-" + t + ".tar.gz", BinaryTarget: t, Format: formatTarGz}
		}
	}
	return out
}

// codexRequiresCodeModeHost reports Codex 0.147 or later.
func codexRequiresCodeModeHost(version string) bool {
	parts := strings.Split(strings.TrimLeft(version, "v"), ".")
	if len(parts) < 2 {
		return false
	}
	major, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil {
		return false
	}
	minor, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return false
	}
	return major > 0 || minor >= 147
}

// findMatchingAssetURL returns the URL of the first asset name (in
// preference order) that the release has.
func findMatchingAssetURL(release githubRelease, names []string) (string, bool) {
	for _, name := range names {
		for _, asset := range release.Assets {
			if asset.Name == name {
				return asset.BrowserDownloadURL, true
			}
		}
	}
	return "", false
}

func findMatchingCandidate(release githubRelease, candidates []assetCandidate) (string, assetCandidate, bool) {
	for _, c := range candidates {
		for _, asset := range release.Assets {
			if asset.Name == c.Name {
				return asset.BrowserDownloadURL, c, true
			}
		}
	}
	return "", assetCandidate{}, false
}

// findReleaseAsset picks the asset of version among releases. Releases of
// other packages can share the version (python-v0.154.0), so it keeps looking
// past a same-version release without the asset.
func findReleaseAsset(releases []githubRelease, version string, candidates []assetCandidate) (string, assetCandidate, error) {
	var tags []string
	for _, r := range releases {
		if extractVersionFromTag(r.TagName) != version {
			continue
		}
		if u, c, ok := findMatchingCandidate(r, candidates); ok {
			return u, c, nil
		}
		tags = append(tags, r.TagName)
	}
	if len(tags) > 0 {
		return "", assetCandidate{}, fmt.Errorf("Assets [%s] not found in releases %s",
			strings.Join(candidateNames(candidates), ", "), strings.Join(tags, ", "))
	}
	return "", assetCandidate{}, fmt.Errorf("Release for version %s not found", version)
}

// versionsFromReleases keeps the first five stable releases with an asset
// for this platform.
func versionsFromReleases(releases []githubRelease, names []string) []ReleaseInfo {
	versions := []ReleaseInfo{}
	for _, r := range releases {
		if len(versions) == 5 {
			break
		}
		if _, ok := findMatchingAssetURL(r, names); r.Prerelease || !ok {
			continue
		}
		versions = append(versions, ReleaseInfo{
			Version:     extractVersionFromTag(r.TagName),
			TagName:     r.TagName,
			PublishedAt: r.PublishedAt,
			Prerelease:  r.Prerelease,
		})
	}
	return versions
}

func latestVersionFromReleases(releases []githubRelease, names []string) (string, bool) {
	for _, r := range releases {
		if _, ok := findMatchingAssetURL(r, names); ok {
			return extractVersionFromTag(r.TagName), true
		}
	}
	return "", false
}

// githubGet sends a GitHub API GET with the Jean headers and token.
func githubGet(ctx context.Context, rt *core.Runtime, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", githubAPIAccept)
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	if token, ok := gh.ResolveGitHubAPIToken(rt); ok {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return githubClient.Do(req)
}

// fetchReleases lists releases. parseErr is the prefix of a decode error,
// which differs per Rust call site.
func fetchReleases(ctx context.Context, rt *core.Runtime, rawURL, parseErr string) ([]githubRelease, error) {
	resp, err := githubGet(ctx, rt, rawURL)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch releases: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("GitHub API returned status: %s", statusText(resp.StatusCode))
	}
	var releases []githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, fmt.Errorf("%s: %v", parseErr, err)
	}
	return releases, nil
}

type cachedVersions struct {
	Versions  []ReleaseInfo `json:"versions"`
	FetchedAt string        `json:"fetched_at"`
}

func saveVersionsCache(rt *core.Runtime, versions []ReleaseInfo) {
	dir, err := ensureCLIDir(rt)
	if err != nil {
		log.Printf("Cannot resolve/create Codex CLI dir for cache: %v", err)
		return
	}
	data, err := json.Marshal(cachedVersions{Versions: versions, FetchedAt: strconv.FormatInt(time.Now().Unix(), 10)})
	if err != nil {
		log.Printf("Failed to serialize Codex versions cache: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, versionsCacheFile), data, 0o644); err != nil {
		log.Printf("Failed to write Codex versions cache: %v", err)
	}
}

func loadVersionsCache(rt *core.Runtime) []ReleaseInfo {
	data, err := os.ReadFile(filepath.Join(CLIDir(rt), versionsCacheFile))
	if err != nil {
		return nil
	}
	var cached cachedVersions
	if json.Unmarshal(data, &cached) != nil || len(cached.Versions) == 0 {
		return nil
	}
	return cached.Versions
}

func fallbackVersions() []ReleaseInfo {
	return []ReleaseInfo{{Version: fallbackVersion, TagName: "codex-v" + fallbackVersion}}
}

// AvailableVersions lists the last five stable Codex releases for this
// platform (get_available_codex_versions). When GitHub fails it answers from
// the disk cache, then from a built-in version; it never fails.
func AvailableVersions(ctx context.Context, rt *core.Runtime) ([]ReleaseInfo, error) {
	versions, err := fetchVersionsFromAPI(ctx, rt)
	if err == nil && len(versions) > 0 {
		saveVersionsCache(rt, versions)
		return versions, nil
	}
	if err != nil {
		log.Printf("Codex GitHub API request failed (%v), falling back to cache", err)
	} else {
		log.Printf("GitHub API returned empty Codex releases, falling back to cache")
	}
	if cached := loadVersionsCache(rt); cached != nil {
		return cached, nil
	}
	return fallbackVersions(), nil
}

func fetchVersionsFromAPI(ctx context.Context, rt *core.Runtime) ([]ReleaseInfo, error) {
	releases, err := fetchReleases(ctx, rt, releasesAPI+"?per_page=100", "Failed to parse GitHub API response")
	if err != nil {
		return nil, err
	}
	target, err := runtimeTarget()
	if err != nil {
		return nil, err
	}
	return versionsFromReleases(releases, candidateNames(codexAssetCandidates(target))), nil
}

// fetchLatestVersion returns the newest release with an asset for this
// platform, else the first cached version, else the built-in version.
func fetchLatestVersion(ctx context.Context, rt *core.Runtime) (string, error) {
	if releases, err := fetchReleases(ctx, rt, releasesAPI+"?per_page=10", "Failed to parse releases"); err == nil {
		target, err := runtimeTarget()
		if err != nil {
			return "", err
		}
		if v, ok := latestVersionFromReleases(releases, candidateNames(codexAssetCandidates(target))); ok {
			return v, nil
		}
	}
	log.Printf("Failed to fetch latest Codex version from API, using fallback")
	if cached := loadVersionsCache(rt); len(cached) > 0 {
		return cached[0].Version, nil
	}
	return fallbackVersion, nil
}

func findAssetURL(ctx context.Context, rt *core.Runtime, version string, candidates []assetCandidate) (string, assetCandidate, error) {
	releases, err := fetchReleases(ctx, rt, releasesAPI, "Failed to parse releases")
	if err != nil {
		return "", assetCandidate{}, err
	}
	return findReleaseAsset(releases, version, candidates)
}

// VersionExists reports whether a Codex release with an asset for this
// platform exists under any of its tag spellings (check_codex_cli_version_exists).
func VersionExists(ctx context.Context, rt *core.Runtime, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	target, err := runtimeTarget()
	if err != nil {
		return false, err
	}
	names := candidateNames(codexAssetCandidates(target))
	for _, tag := range []string{"rust-v" + version, "codex-v" + version, "v" + version} {
		resp, err := githubGet(ctx, rt, releasesAPI+"/tags/"+url.PathEscape(tag))
		if err != nil {
			return false, fmt.Errorf("Failed to check Codex version: %v", err)
		}
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			resp.Body.Close()
			return false, fmt.Errorf("GitHub API returned status: %s", statusText(resp.StatusCode))
		}
		var release githubRelease
		err = json.NewDecoder(resp.Body).Decode(&release)
		resp.Body.Close()
		if err != nil {
			return false, fmt.Errorf("Failed to parse Codex release: %v", err)
		}
		_, ok := findMatchingAssetURL(release, names)
		return ok, nil
	}
	return false, nil
}
