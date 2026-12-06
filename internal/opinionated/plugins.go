package opinionated

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/platform"
)

const (
	pstackPlugin          = "pstack@pstack-claude"
	pstackMarketplace     = "michael-denyer/pstack-claude"
	pstackMarketplaceName = "pstack-claude"
	cavemanPlugin         = "caveman@caveman"
	cavemanMarketplace    = "caveman"
)

// Upstream manifests for the update hint. Variables so tests stay offline.
var (
	pstackLatestManifestURL  = "https://raw.githubusercontent.com/michael-denyer/pstack-claude/main/.claude-plugin/marketplace.json"
	cavemanLatestManifestURL = "https://raw.githubusercontent.com/JuliusBrussee/caveman/main/.claude-plugin/plugin.json"
)

// --- Claude plugin registry ---

func claudePluginKeys(pluginID string) []string {
	switch pluginID {
	case "superpowers":
		return []string{"superpowers@claude-plugins-official", "superpowers@superpowers", "superpowers@superpowers-dev"}
	case "caveman":
		return []string{cavemanPlugin}
	case "pstack":
		return []string{pstackPlugin}
	}
	return nil
}

func claudeInstalledPluginsPath(home string) string {
	return filepath.Join(home, ".claude", "plugins", "installed_plugins.json")
}

// claudePluginVersion reads the version Claude recorded for the plugin.
func claudePluginVersion(home, pluginID string) *string {
	data, err := os.ReadFile(claudeInstalledPluginsPath(home))
	if err != nil {
		return nil
	}
	var registry struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(data, &registry) != nil {
		return nil
	}
	for _, key := range claudePluginKeys(pluginID) {
		var entries []map[string]any
		if json.Unmarshal(registry.Plugins[key], &entries) != nil {
			continue
		}
		for _, entry := range entries {
			if v, ok := entry["version"].(string); ok {
				if version := extractVersion(v); version != nil {
					return version
				}
			}
		}
	}
	return nil
}

func removeClaudePluginRegistration(home, pluginID string, removed *[]string) error {
	keys := claudePluginKeys(pluginID)
	if len(keys) == 0 {
		return nil
	}
	if err := removeJSONObjectKeys(filepath.Join(home, ".claude", "settings.json"), "enabledPlugins", keys, removed); err != nil {
		return err
	}
	return removeJSONObjectKeys(claudeInstalledPluginsPath(home), "plugins", keys, removed)
}

// removeJSONObjectKeys deletes keys from the object at field in a JSON file
// and, when one was present, rewrites it the way serde_json does here:
// pretty-printed with two spaces, keys sorted, trailing newline.
func removeJSONObjectKeys(path, field string, keys []string, removed *[]string) error {
	if !platform.Exists(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("Failed to read JSON file %q: %v", path, err)
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return fmt.Errorf("Failed to parse JSON file %q: %v", path, err)
	}
	rootObj, _ := root.(map[string]any)
	obj, ok := rootObj[field].(map[string]any)
	if !ok {
		return nil
	}
	changed := false
	for _, key := range keys {
		if _, ok := obj[key]; ok {
			delete(obj, key)
			*removed = append(*removed, fmt.Sprintf("%s [%s]", path, key))
			changed = true
		}
	}
	if !changed {
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(root); err != nil {
		return fmt.Errorf("Failed to render JSON file %q: %v", path, err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o666); err != nil {
		return fmt.Errorf("Failed to write JSON file %q: %v", path, err)
	}
	return nil
}

// removeClaudePluginMarkers removes every Claude skill, plugin data, and
// plugin cache entry whose lowercase name contains pluginID.
func removeClaudePluginMarkers(home, pluginID string, removed *[]string) error {
	for _, dir := range []string{
		filepath.Join(home, ".claude", "skills"),
		filepath.Join(home, ".claude", "plugins", "data"),
		filepath.Join(home, ".claude", "plugins", "cache"),
	} {
		if !isDir(dir) {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil && len(entries) == 0 {
			return fmt.Errorf("Failed to read Claude plugin dir %q: %v", dir, err)
		}
		for _, e := range entries {
			if strings.Contains(strings.ToLower(e.Name()), pluginID) {
				if err := removePathIfExists(filepath.Join(dir, e.Name()), removed); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// --- Codex plugin registry ---

func codexPluginKey(pluginID string) string { return pluginID + "@openai-curated" }

func codexConfigPath(home string) string { return filepath.Join(home, ".codex", "config.toml") }

// codexPluginRegistered reports whether config.toml has plugins.<key>.
func codexPluginRegistered(home, key string) bool {
	data, err := os.ReadFile(codexConfigPath(home))
	if err != nil {
		return false
	}
	registered, err := tomlHasTableEntry(data, "plugins", key)
	if err != nil {
		return strings.Contains(string(data), `[plugins."`+key+`"]`)
	}
	return registered
}

// removeCodexPluginRegistration drops plugins.<key> from config.toml and
// keeps the rest of the file byte for byte.
func removeCodexPluginRegistration(home, key string, removed *[]string) error {
	path := codexConfigPath(home)
	if !platform.Exists(path) {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("Failed to read Codex config %q: %v", path, err)
	}
	updated, changed, err := tomlRemoveTableEntry(data, "plugins", key)
	if err != nil {
		return fmt.Errorf("Failed to parse Codex config %q: %v", path, err)
	}
	if !changed {
		return nil
	}
	if err := os.WriteFile(path, updated, 0o666); err != nil {
		return fmt.Errorf("Failed to write Codex config %q: %v", path, err)
	}
	*removed = append(*removed, fmt.Sprintf("%s [%s]", path, key))
	return nil
}

func removeCodexPluginCache(home, pluginID string, removed *[]string) error {
	if err := removePathIfExists(filepath.Join(home, ".codex", "plugins", "cache", "openai-curated", pluginID), removed); err != nil {
		return err
	}
	return removePathIfExists(filepath.Join(home, ".codex", ".tmp", "plugins", "plugins", pluginID), removed)
}

// codexPluginCacheVersion is the newest version dir under
// ~/.codex/plugins/cache/<marketplace>/<plugin>.
func codexPluginCacheVersion(home, marketplace, plugin string) *string {
	dir := filepath.Join(home, ".codex", "plugins", "cache", marketplace, plugin)
	var best *string
	for _, e := range readDir(dir) {
		if !isDir(filepath.Join(dir, e.Name())) {
			continue
		}
		version := extractVersion(e.Name())
		if version != nil && (best == nil || compareVersionKeys(*version, *best) >= 0) {
			best = version
		}
	}
	return best
}

// compareVersionKeys compares dotted versions numerically, part by part
// (a non-number part counts as 0; a shorter prefix sorts first).
func compareVersionKeys(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.ParseUint(pa[i], 10, 64)
		y, _ := strconv.ParseUint(pb[i], 10, 64)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return len(pa) - len(pb)
}

// --- Versions ---

// pluginVersions is the installed and newest upstream release of a
// versioned pack. It skips the network check when nothing is installed.
func pluginVersions(ctx context.Context, home, pluginID string, anyInstalled bool) (installed, latest *string) {
	if !anyInstalled {
		return nil, nil
	}
	installed = installedPluginVersion(home, pluginID)
	if installed != nil {
		latest = fetchLatestPluginVersion(ctx, pluginID)
	}
	return installed, latest
}

// installedPluginVersion: Claude's plugin registry, then the Codex plugin
// cache, then the version Jean recorded at install.
func installedPluginVersion(home, pluginID string) *string {
	if v := claudePluginVersion(home, pluginID); v != nil {
		return v
	}
	if pluginID == "pstack" {
		if v := codexPluginCacheVersion(home, pstackMarketplaceName, "pstack"); v != nil {
			return v
		}
	}
	data, err := os.ReadFile(pluginVersionMarkerPath(home, pluginID))
	if err != nil {
		return nil
	}
	return extractVersion(string(data))
}

func pluginVersionMarkerPath(home, pluginID string) string {
	return filepath.Join(home, ".jean", "opinionated", pluginID+"-version.txt")
}

// writePluginVersionMarker is best effort: a failed write only hides the
// update hint for skills-only backends.
func writePluginVersionMarker(home, pluginID string, version *string) {
	if version == nil {
		return
	}
	path := pluginVersionMarkerPath(home, pluginID)
	_ = os.MkdirAll(filepath.Dir(path), 0o777)
	_ = os.WriteFile(path, []byte(*version), 0o666)
}

// fetchLatestPluginVersion is best effort: a network or rate-limit failure
// only hides the update hint.
func fetchLatestPluginVersion(ctx context.Context, pluginID string) *string {
	var url string
	switch pluginID {
	case "pstack":
		url = pstackLatestManifestURL
	case "caveman":
		url = cavemanLatestManifestURL
	default:
		return nil
	}
	var manifest any
	if fetchJSON(ctx, url, "", &manifest) != nil {
		return nil
	}
	return pluginManifestVersion(manifest, pluginID)
}

// pluginManifestVersion reads a Claude plugin.json (top-level version) or a
// marketplace.json (the plugins[] entry named pluginName).
func pluginManifestVersion(manifest any, pluginName string) *string {
	obj, _ := manifest.(map[string]any)
	version, found := any(nil), false
	if plugins, ok := obj["plugins"].([]any); ok {
		for _, p := range plugins {
			if entry, ok := p.(map[string]any); ok && entry["name"] == pluginName {
				version, found = entry["version"]
				break
			}
		}
	}
	if !found {
		version = obj["version"]
	}
	s, ok := version.(string)
	if !ok {
		return nil
	}
	return extractVersion(s)
}

// fetchJSON GETs url with a 5 second timeout and decodes the JSON body.
func fetchJSON(ctx context.Context, url, accept string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := httpGet(ctx, url, accept)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

// --- Plugin CLIs ---

// pluginCLI holds the plugin subcommands, which differ per CLI.
type pluginCLI struct {
	label       string
	installVerb string
	// refreshVerb refreshes a cached marketplace snapshot so a new release is visible.
	refreshVerb string
	// updateVerb moves an installed plugin to the newest release; install
	// alone keeps the installed version. Empty when the CLI has none.
	updateVerb string
}

var (
	claudePluginCLI = pluginCLI{label: "Claude", installVerb: "install", refreshVerb: "update", updateVerb: "update"}
	// `codex plugin add` installs the newest release of the refreshed snapshot.
	codexPluginCLI = pluginCLI{label: "Codex", installVerb: "add", refreshVerb: "upgrade"}
)

// updateMarketplacePlugin refreshes the marketplace snapshot, then updates
// the installed plugin. Best effort: a failure keeps the installed version.
func updateMarketplacePlugin(binary string, cli pluginCLI, marketplaceName, plugin string) {
	_, _ = runOutput(platform.SilentCommand(binary, "plugin", "marketplace", cli.refreshVerb, marketplaceName))
	if cli.updateVerb != "" {
		_, _ = runOutput(platform.SilentCommand(binary, "plugin", cli.updateVerb, plugin))
	}
}

// installMarketplacePlugin adds the marketplace, refreshes it, installs the
// plugin, and updates it when it was already installed. Failures become
// warnings; the result says whether the plugin install succeeded.
func installMarketplacePlugin(binary string, cli pluginCLI, marketplace, marketplaceName, plugin string, warnings *[]string) bool {
	label := cli.label
	out, err := runOutput(platform.SilentCommand(binary, "plugin", "marketplace", "add", marketplace))
	switch {
	case err != nil:
		*warnings = append(*warnings, fmt.Sprintf("Failed to run %s CLI marketplace add: %v", label, err))
	case !out.success:
		*warnings = append(*warnings, fmt.Sprintf("%s marketplace add failed: %s", label, strings.TrimSpace(string(out.stderr))))
	}

	// `marketplace add` keeps an existing snapshot, so refresh it first.
	_, _ = runOutput(platform.SilentCommand(binary, "plugin", "marketplace", cli.refreshVerb, marketplaceName))

	out, err = runOutput(platform.SilentCommand(binary, "plugin", cli.installVerb, plugin))
	switch {
	case err != nil:
		*warnings = append(*warnings, fmt.Sprintf("Failed to run %s CLI plugin install: %v", label, err))
		return false
	case !out.success:
		*warnings = append(*warnings, fmt.Sprintf("%s plugin install failed: %s", label, strings.TrimSpace(string(out.stderr))))
		return false
	}
	if cli.updateVerb != "" {
		_, _ = runOutput(platform.SilentCommand(binary, "plugin", cli.updateVerb, plugin))
	}
	return true
}

// --- Process output ---

type cmdOutput struct {
	stdout, stderr []byte
	success        bool
	status         string
}

// runOutput runs cmd to completion. The error is only for a spawn failure;
// a non-zero exit is reported in the output.
func runOutput(cmd *exec.Cmd) (cmdOutput, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return cmdOutput{}, err
	}
	out := cmdOutput{stdout: stdout.Bytes(), stderr: stderr.Bytes(), success: err == nil}
	if state := cmd.ProcessState; state != nil {
		if code := state.ExitCode(); code >= 0 {
			out.status = fmt.Sprintf("exit status: %d", code)
		} else {
			out.status = state.String()
		}
	}
	return out, nil
}

func commandFailureMessage(prefix string, out cmdOutput) string {
	return prefix + ": " + commandOutputDetail(out)
}

// commandOutputDetail: stderr, else stdout, else the exit status.
func commandOutputDetail(out cmdOutput) string {
	if s := strings.TrimSpace(string(out.stderr)); s != "" {
		return s
	}
	if s := strings.TrimSpace(string(out.stdout)); s != "" {
		return s
	}
	return "exit code " + out.status
}
