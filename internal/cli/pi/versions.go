package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// registryURL is the npm registry document for the PI package. Tests point
// it at a local server.
var registryURL = "https://registry.npmjs.org/%40earendil-works%2Fpi-coding-agent"

// fetchRegistryVersions returns the keys of the registry document's
// "versions" object, sorted like serde_json's BTreeMap.
func fetchRegistryVersions(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, registryURL, nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to build PI HTTP client: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch PI versions: %v", err)
	}
	defer resp.Body.Close()
	var doc struct {
		Versions map[string]json.RawMessage `json:"versions"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("Failed to parse PI version response: %v", err)
	}
	versions := make([]string, 0, len(doc.Versions))
	for v := range doc.Versions {
		versions = append(versions, v)
	}
	sort.Strings(versions)
	return versions, nil
}

func availableVersions(ctx context.Context) ([]ReleaseInfo, error) {
	versions, err := fetchRegistryVersions(ctx)
	if err != nil {
		return nil, err
	}
	releases := make([]ReleaseInfo, len(versions))
	for i, v := range versions {
		releases[i] = ReleaseInfo{Version: v, Prerelease: strings.Contains(v, "-")}
	}
	sort.SliceStable(releases, func(i, j int) bool {
		return compareSemver(semverParts(releases[i].Version), semverParts(releases[j].Version)) > 0
	})
	return releases, nil
}

func versionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	versions, err := fetchRegistryVersions(ctx)
	if err != nil {
		return false, err
	}
	i := sort.SearchStrings(versions, version)
	return i < len(versions) && versions[i] == version, nil
}
