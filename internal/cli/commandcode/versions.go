package commandcode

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
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// Command Code release list from the npm registry, cached under the CLI dir.

// npmRegistryURL is a variable so tests can point it at a local server.
var npmRegistryURL = "https://registry.npmjs.org/command-code"

const versionsCacheFile = "commandcode-versions-cache.json"

type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tagName"`
	PublishedAt string `json:"publishedAt"`
	Prerelease  bool   `json:"prerelease"`
}

// UnmarshalJSON accepts the snake_case aliases Rust reads (tag_name,
// published_at) and, like serde, requires every field.
func (r *ReleaseInfo) UnmarshalJSON(data []byte) error {
	var raw struct {
		Version        *string `json:"version"`
		TagName        *string `json:"tagName"`
		TagNameAlt     *string `json:"tag_name"`
		PublishedAt    *string `json:"publishedAt"`
		PublishedAtAlt *string `json:"published_at"`
		Prerelease     *bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	tag, published := firstNonNil(raw.TagName, raw.TagNameAlt), firstNonNil(raw.PublishedAt, raw.PublishedAtAlt)
	if raw.Version == nil || tag == nil || published == nil || raw.Prerelease == nil {
		return errors.New("missing release field")
	}
	*r = ReleaseInfo{Version: *raw.Version, TagName: *tag, PublishedAt: *published, Prerelease: *raw.Prerelease}
	return nil
}

func firstNonNil[T any](values ...*T) *T {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

type cachedVersions struct {
	Versions  []ReleaseInfo `json:"versions"`
	FetchedAt string        `json:"fetchedAt"`
}

func (c *cachedVersions) UnmarshalJSON(data []byte) error {
	var raw struct {
		Versions     *[]ReleaseInfo `json:"versions"`
		FetchedAt    *string        `json:"fetchedAt"`
		FetchedAtAlt *string        `json:"fetched_at"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	fetched := firstNonNil(raw.FetchedAt, raw.FetchedAtAlt)
	if raw.Versions == nil || fetched == nil {
		return errors.New("missing cache field")
	}
	*c = cachedVersions{Versions: *raw.Versions, FetchedAt: *fetched}
	return nil
}

// versionSortKey is the leading digits of the first three fields split on
// '.' and '-' (empty fields count as 0).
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

func parseNPMVersions(body string) ([]ReleaseInfo, error) {
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &metadata); err != nil {
		return nil, fmt.Errorf("Failed to parse npm metadata: %v", err)
	}
	var versionsObj map[string]json.RawMessage
	if raw, ok := metadata["versions"]; !ok || json.Unmarshal(raw, &versionsObj) != nil || versionsObj == nil {
		return nil, errors.New("npm metadata missing versions object")
	}
	versions := []ReleaseInfo{}
	for version := range versionsObj {
		if strings.TrimSpace(version) == "" {
			continue
		}
		versions = append(versions, ReleaseInfo{
			Version:    version,
			TagName:    "command-code@" + version,
			Prerelease: strings.Contains(version, "-"),
		})
	}
	sort.Slice(versions, func(i, j int) bool {
		a, b := versions[i], versions[j]
		if a.Prerelease != b.Prerelease {
			return !a.Prerelease
		}
		if c := slices.Compare(versionSortKey(a.Version), versionSortKey(b.Version)); c != 0 {
			return c > 0
		}
		return a.Version > b.Version
	})
	if len(versions) > 20 {
		versions = versions[:20]
	}
	return versions, nil
}

func fallbackVersions() []ReleaseInfo {
	return []ReleaseInfo{{Version: "latest", TagName: "command-code@latest"}}
}

func saveVersionsCache(dir string, versions []ReleaseInfo) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("Cannot resolve/create Command Code CLI dir for cache: Failed to create Command Code CLI directory: %v", err)
		return
	}
	data, err := json.Marshal(cachedVersions{Versions: versions, FetchedAt: strconv.FormatInt(time.Now().Unix(), 10)})
	if err != nil {
		log.Printf("Failed to serialize Command Code versions cache: %v", err)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, versionsCacheFile), data, 0o644); err != nil {
		log.Printf("Failed to write Command Code versions cache: %v", err)
	}
}

func loadVersionsCache(dir string) []ReleaseInfo {
	data, err := os.ReadFile(filepath.Join(dir, versionsCacheFile))
	if err != nil {
		return nil
	}
	var cached cachedVersions
	if json.Unmarshal(data, &cached) != nil {
		return nil
	}
	return cached.Versions
}

func fetchNPMMetadata(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, npmRegistryURL, nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to create npm registry client: %v", err)
	}
	req.Header.Set("User-Agent", "Jean-App/1.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Command Code npm metadata: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("npm registry returned status: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to read npm registry response: %v", err)
	}
	return body, nil
}

// availableVersions lists npm releases, falling back to the last cached list
// and then to "latest". It never fails.
func availableVersions(ctx context.Context, rt *core.Runtime) []ReleaseInfo {
	versions, err := fetchNPMVersions(ctx)
	switch {
	case err != nil:
		log.Printf("Command Code npm registry request failed (%v), falling back to cache", err)
	case len(versions) == 0:
		log.Printf("npm registry returned no Command Code versions, falling back to cache")
	default:
		saveVersionsCache(CLIDir(rt), versions)
		return versions
	}
	if cached := loadVersionsCache(CLIDir(rt)); len(cached) > 0 {
		return cached
	}
	return fallbackVersions()
}

func fetchNPMVersions(ctx context.Context) ([]ReleaseInfo, error) {
	body, err := fetchNPMMetadata(ctx)
	if err != nil {
		return nil, err
	}
	return parseNPMVersions(string(body))
}

func versionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	body, err := fetchNPMMetadata(ctx)
	if err != nil {
		return false, err
	}
	var metadata any
	if err := json.Unmarshal(body, &metadata); err != nil {
		return false, fmt.Errorf("Failed to parse npm metadata: %v", err)
	}
	raw, _ := lookup(metadata, "versions")
	versions, _ := raw.(map[string]any)
	_, ok := versions[version]
	return ok, nil
}
