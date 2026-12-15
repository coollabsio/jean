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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// --- helpers ---

func writeSkill(t *testing.T, dir, body string) {
	t.Helper()
	mkdir(t, dir)
	writeFile(t, filepath.Join(dir, "SKILL.md"), body)
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	if got := platform.Exists(path); got != want {
		t.Fatalf("platform.Exists(%s) = %v, want %v", path, got, want)
	}
}

func strPtr(s string) *string { return &s }

func assertVersion(t *testing.T, got *string, want string) {
	t.Helper()
	if want == "" {
		if got != nil {
			t.Fatalf("version = %q, want none", *got)
		}
		return
	}
	if got == nil || *got != want {
		t.Fatalf("version = %v, want %q", got, want)
	}
}

// newRuntime gives a temp HOME and data dir and an empty PATH, so no real
// backend CLI is detected.
func newRuntime(t *testing.T) (*core.Runtime, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt, home
}

func call(t *testing.T, rt *core.Runtime, cmd, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, cmd, json.RawMessage(args))
	return string(out), err
}

// --- commands ---

func TestCommandsRejectMissingAndUnknownPlugins(t *testing.T) {
	rt, _ := newRuntime(t)
	for _, cmd := range []string{"check_opinionated_plugin_status", "install_opinionated_plugin", "uninstall_opinionated_plugin"} {
		if _, err := call(t, rt, cmd, `{}`); err == nil || err.Error() != "Missing field: pluginName" {
			t.Fatalf("%s without pluginName: %v", cmd, err)
		}
		if _, err := call(t, rt, cmd, `{"pluginName":"nope"}`); err == nil || err.Error() != "Unknown plugin: nope" {
			t.Fatalf("%s with unknown plugin: %v", cmd, err)
		}
	}
	_, err := call(t, rt, "uninstall_opinionated_plugin", `{"pluginName":"rtk"}`)
	if err == nil || err.Error() != "RTK is a system-wide CLI; uninstall it with your package manager" {
		t.Fatalf("uninstall rtk: %v", err)
	}
}

func TestStatusJSONListsBackendsAndOmitsUnsetFields(t *testing.T) {
	rt, home := newRuntime(t)
	writeSkill(t, filepath.Join(home, ".codex", "skills", "superpowers-writing-plans"), "# Plans")

	out, err := call(t, rt, "check_opinionated_plugin_status", `{"pluginName":"superpowers"}`)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"installed":false,"version":"codex","install_supported":true,"backends":[` +
		`{"id":"claude","label":"Claude","installed":false},` +
		`{"id":"codex","label":"Codex","installed":true},` +
		`{"id":"opencode","label":"OpenCode","installed":false},` +
		`{"id":"cursor","label":"Cursor","installed":false},` +
		`{"id":"pi","label":"Pi","installed":false},` +
		`{"id":"commandcode","label":"Command Code","installed":false},` +
		`{"id":"grok","label":"Grok","installed":false}]}`
	if out != want {
		t.Fatalf("status =\n%s\nwant\n%s", out, want)
	}

	out, err = call(t, rt, "check_opinionated_plugin_status", `{"pluginName":"tstack"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, `{"installed":false,"version":null,"install_supported":true,"backends":[`) {
		t.Fatalf("tstack status = %s", out)
	}
}

func TestPstackStatusReportsInstalledAndLatestVersion(t *testing.T) {
	rt, home := newRuntime(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "Jean-App/1.0" {
			t.Errorf("user agent = %q", r.Header.Get("User-Agent"))
		}
		_, _ = w.Write([]byte(`{"plugins":[{"name":"pstack","version":"0.9.200"}]}`))
	}))
	defer server.Close()
	old := pstackLatestManifestURL
	pstackLatestManifestURL = server.URL
	defer func() { pstackLatestManifestURL = old }()

	mkdir(t, filepath.Join(home, ".codex", "plugins", "cache", "pstack-claude", "pstack", "0.9.162"))
	writeFile(t, filepath.Join(home, ".codex", "config.toml"), "[plugins.\"pstack@pstack-claude\"]\nenabled = true\n")

	status, err := CheckPluginStatus(context.Background(), rt, "pstack")
	if err != nil {
		t.Fatal(err)
	}
	assertVersion(t, status.Version, "codex")
	assertVersion(t, status.InstalledVersion, "0.9.162")
	assertVersion(t, status.LatestVersion, "0.9.200")
}

func TestUninstallMessagesCountRemovedLocations(t *testing.T) {
	rt, home := newRuntime(t)
	out, err := call(t, rt, "uninstall_opinionated_plugin", `{"pluginName":"caveman"}`)
	if err != nil || out != `"Caveman was not installed"` {
		t.Fatalf("uninstall caveman = %s, %v", out, err)
	}
	writeSkill(t, filepath.Join(home, ".codex", "skills", "caveman"), "# Caveman")
	out, err = call(t, rt, "uninstall_opinionated_plugin", `{"pluginName":"caveman"}`)
	if err != nil || out != `"Caveman uninstalled from 1 location"` {
		t.Fatalf("uninstall caveman = %s, %v", out, err)
	}
	writeSkill(t, filepath.Join(home, ".codex", "skills", "superpowers-a"), "# A")
	writeSkill(t, filepath.Join(home, ".jean", "skills", "pi", "superpowers-a"), "# A")
	out, err = call(t, rt, "uninstall_opinionated_plugin", `{"pluginName":"superpowers"}`)
	if err != nil || out != `"Superpowers uninstalled from 2 locations"` {
		t.Fatalf("uninstall superpowers = %s, %v", out, err)
	}
	out, err = call(t, rt, "uninstall_opinionated_plugin", `{"pluginName":"pstack"}`)
	if err != nil || out != `"pstack was not installed"` {
		t.Fatalf("uninstall pstack = %s, %v", out, err)
	}
	out, err = call(t, rt, "uninstall_opinionated_plugin", `{"pluginName":"security-audit"}`)
	if err != nil || out != `"security-audit was not installed"` {
		t.Fatalf("uninstall security-audit = %s, %v", out, err)
	}
}

// --- versions ---

func TestReadsPluginVersionFromMarketplaceAndPluginManifests(t *testing.T) {
	var marketplace, plugin any
	_ = json.Unmarshal([]byte(`{"name":"pstack-claude","plugins":[{"name":"other","version":"9.9.9"},{"name":"pstack","version":"0.9.162"}]}`), &marketplace)
	_ = json.Unmarshal([]byte(`{"name":"caveman","version":"5.1.0"}`), &plugin)
	assertVersion(t, pluginManifestVersion(marketplace, "pstack"), "0.9.162")
	assertVersion(t, pluginManifestVersion(plugin, "caveman"), "5.1.0")
}

func TestInstalledPluginVersionPrefersClaudeThenCodexCacheThenMarker(t *testing.T) {
	home := t.TempDir()
	assertVersion(t, installedPluginVersion(home, "pstack"), "")

	writePluginVersionMarker(home, "pstack", strPtr("0.9.1"))
	assertVersion(t, installedPluginVersion(home, "pstack"), "0.9.1")

	cache := filepath.Join(home, ".codex/plugins/cache/pstack-claude/pstack")
	mkdir(t, filepath.Join(cache, "0.9.84"))
	mkdir(t, filepath.Join(cache, "0.9.162"))
	assertVersion(t, installedPluginVersion(home, "pstack"), "0.9.162")

	writeFile(t, filepath.Join(home, ".claude/plugins/installed_plugins.json"),
		`{"plugins":{"pstack@pstack-claude":[{"scope":"user","version":"0.9.100"}],"caveman@caveman":[{"version":"5.0.0"}]}}`)
	assertVersion(t, installedPluginVersion(home, "pstack"), "0.9.100")
	assertVersion(t, installedPluginVersion(home, "caveman"), "5.0.0")
}

// --- pstack ---

func TestCopiesTheCompletePstackSkillPackToABackend(t *testing.T) {
	temp := t.TempDir()
	source := filepath.Join(temp, "source")
	writeSkill(t, filepath.Join(source, "poteto-mode"), "# Poteto mode\nRead ~/.cursor/rules/pstack-models.mdc when present.")
	writeFile(t, filepath.Join(source, "poteto-mode/playbooks/feature.md"), "# Feature")
	writeSkill(t, filepath.Join(source, "principle-prove-it-works"), "# Prove it works")
	writeSkill(t, filepath.Join(source, "setup-pstack"), "# Setup pstack")

	target := filepath.Join(temp, "target")
	copied, err := copyPstackSkills(source, target)
	if err != nil {
		t.Fatal(err)
	}
	if copied != 2 {
		t.Fatalf("copied = %d, want 2", copied)
	}
	assertExists(t, filepath.Join(target, "poteto-mode/SKILL.md"), true)
	assertExists(t, filepath.Join(target, "poteto-mode/playbooks/feature.md"), true)
	assertExists(t, filepath.Join(target, "principle-prove-it-works/SKILL.md"), true)
	assertExists(t, filepath.Join(target, "setup-pstack"), false)
	if !strings.Contains(readFile(t, filepath.Join(target, "poteto-mode/SKILL.md")), "~/.cursor/rules/pstack-models.mdc") {
		t.Fatal("skill body changed")
	}
	names, err := pstackSkillNames(source)
	if err != nil || !slices.Equal(names, []string{"poteto-mode", "principle-prove-it-works"}) {
		t.Fatalf("names = %v, %v", names, err)
	}
}

func TestUninstallsOnlySkillsRecordedInThePstackManifest(t *testing.T) {
	home := t.TempDir()
	codexSkills := filepath.Join(home, ".codex/skills")
	for _, name := range []string{"poteto-mode", "principle-prove-it-works", "my-skill"} {
		writeSkill(t, filepath.Join(codexSkills, name), "# "+name)
	}
	manifest := pstackManifestPath(home)
	writeFile(t, manifest, "poteto-mode\nprinciple-prove-it-works\n")

	if _, err := uninstallPstackFromHome(home); err != nil {
		t.Fatal(err)
	}
	assertExists(t, filepath.Join(codexSkills, "poteto-mode"), false)
	assertExists(t, filepath.Join(codexSkills, "principle-prove-it-works"), false)
	assertExists(t, filepath.Join(codexSkills, "my-skill/SKILL.md"), true)
	assertExists(t, manifest, false)
}

func TestClaudePstackStatusRequiresThePluginNotLooseSkillCopies(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, filepath.Join(home, ".claude/skills/poteto-mode"), "# Poteto mode")
	if pstackInstalledForBackend(home, "claude") {
		t.Fatal("loose skill counted as the plugin")
	}
	mkdir(t, filepath.Join(home, ".claude/plugins/cache/pstack-claude/pstack"))
	if !pstackInstalledForBackend(home, "claude") {
		t.Fatal("plugin cache not detected")
	}
}

func TestUninstallPstackRemovesOnlyThePstackClaudePlugin(t *testing.T) {
	home := t.TempDir()
	plugins := filepath.Join(home, ".claude/plugins")
	mkdir(t, filepath.Join(plugins, "cache/pstack-claude/pstack/0.9.84"))
	mkdir(t, filepath.Join(plugins, "cache/claude-plugins-official/superpowers"))
	writeFile(t, filepath.Join(plugins, "installed_plugins.json"),
		`{"plugins":{"pstack@pstack-claude":[],"superpowers@claude-plugins-official":[]}}`)
	writeFile(t, filepath.Join(home, ".claude/settings.json"),
		`{"theme":"dark","enabledPlugins":{"pstack@pstack-claude":true,"superpowers@claude-plugins-official":true},"apiKeyHelper":"a<b"}`)

	if _, err := uninstallPstackFromHome(home); err != nil {
		t.Fatal(err)
	}

	installed := readFile(t, filepath.Join(plugins, "installed_plugins.json"))
	want := "{\n  \"plugins\": {\n    \"superpowers@claude-plugins-official\": []\n  }\n}\n"
	if installed != want {
		t.Fatalf("installed_plugins.json =\n%s\nwant\n%s", installed, want)
	}
	// Keys come out sorted, without HTML escaping.
	settings := readFile(t, filepath.Join(home, ".claude/settings.json"))
	wantSettings := "{\n  \"apiKeyHelper\": \"a<b\",\n  \"enabledPlugins\": {\n    \"superpowers@claude-plugins-official\": true\n  },\n  \"theme\": \"dark\"\n}\n"
	if settings != wantSettings {
		t.Fatalf("settings.json =\n%s\nwant\n%s", settings, wantSettings)
	}
	assertExists(t, filepath.Join(plugins, "cache/pstack-claude"), false)
	assertExists(t, filepath.Join(plugins, "cache/claude-plugins-official/superpowers"), true)
	if pstackInstalledForBackend(home, "claude") {
		t.Fatal("pstack still detected for claude")
	}
}

func TestCodexPstackPluginCountsAsInstalledAndUninstallRemovesIt(t *testing.T) {
	home := t.TempDir()
	codexDir := filepath.Join(home, ".codex")
	cache := filepath.Join(codexDir, "plugins/cache/pstack-claude/pstack/0.9.84")
	mkdir(t, cache)
	writeFile(t, filepath.Join(codexDir, "config.toml"),
		"[marketplaces.pstack-claude]\nsource_type = \"git\"\n\n[plugins.\"pstack@pstack-claude\"]\nenabled = true\n\n[plugins.\"superpowers@openai-curated\"]\nenabled = true\n")

	if !pstackInstalledForBackend(home, "codex") {
		t.Fatal("codex plugin not detected")
	}
	if _, err := uninstallPstackFromHome(home); err != nil {
		t.Fatal(err)
	}
	config := readFile(t, filepath.Join(codexDir, "config.toml"))
	want := "[marketplaces.pstack-claude]\nsource_type = \"git\"\n\n[plugins.\"superpowers@openai-curated\"]\nenabled = true\n"
	if config != want {
		t.Fatalf("config.toml =\n%q\nwant\n%q", config, want)
	}
	assertExists(t, cache, false)
	if pstackInstalledForBackend(home, "codex") {
		t.Fatal("codex plugin still detected")
	}
}

// --- tstack and security-audit ---

func TestCopiesTstackSkillsAsIsIncludingHelperScripts(t *testing.T) {
	temp := t.TempDir()
	source := filepath.Join(temp, "source")
	writeSkill(t, filepath.Join(source, "full-send"), "# Full send\nUse delegate_task when T3 Code is available.")
	writeSkill(t, filepath.Join(source, "babysit-pr"), "# Babysit\nPrefer watch_pull_request, else gh.")
	helper := filepath.Join(source, "babysit-pr/scripts/pr-wait")
	writeFile(t, helper, "#!/usr/bin/env python3\n")
	if err := os.Chmod(helper, 0o775); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(source, "notes/README.md"), "not a skill")

	target := filepath.Join(temp, "target")
	copied, err := copySkillDirs(source, target, "skills dir", nil)
	if err != nil {
		t.Fatal(err)
	}
	if copied != 2 {
		t.Fatalf("copied = %d, want 2", copied)
	}
	if got := readFile(t, filepath.Join(target, "full-send/SKILL.md")); got != "# Full send\nUse delegate_task when T3 Code is available." {
		t.Fatalf("skill = %q", got)
	}
	copiedHelper := filepath.Join(target, "babysit-pr/scripts/pr-wait")
	if got := readFile(t, copiedHelper); got != "#!/usr/bin/env python3\n" {
		t.Fatalf("helper = %q", got)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(copiedHelper)
		if err != nil || info.Mode().Perm() != 0o775 {
			t.Fatalf("helper mode = %v, %v; want 0775 (std::fs::copy keeps permissions past the umask)", info.Mode(), err)
		}
	}
	assertExists(t, filepath.Join(target, "notes"), false)
}

func TestTstackInstallRootsCoverJeanGlobalAndNativeDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cases := map[string][]string{
		"claude": {filepath.Join(home, ".jean/skills/claude"), filepath.Join(home, ".claude/skills")},
		"codex":  {filepath.Join(home, ".jean/skills/codex"), filepath.Join(home, ".codex/skills")},
		"pi":     {filepath.Join(home, ".jean/skills/pi")},
	}
	for backend, want := range cases {
		if got := installRoots(home, backend); !slices.Equal(got, want) {
			t.Fatalf("installRoots(%s) = %v, want %v", backend, got, want)
		}
	}
}

func TestTstackStatusUsesMarkerOrManifestNotTheNameTstack(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, filepath.Join(home, ".jean/skills/codex/my-tstack-pack"), "# Not tstack")
	installed := func(backend string) bool { return copiedSkillInstalledForBackend(home, tstackPack, backend) }
	if installed("codex") {
		t.Fatal("decoy counted")
	}
	writeSkill(t, filepath.Join(home, ".codex/skills/full-send"), "# Full send")
	if !installed("codex") {
		t.Fatal("marker not detected")
	}
	claudeOnly := filepath.Join(home, ".claude/skills/full-send")
	writeSkill(t, claudeOnly, "# Full send")
	if !installed("claude") {
		t.Fatal("claude marker not detected")
	}
	_ = os.RemoveAll(filepath.Join(home, ".codex/skills/full-send"))
	_ = os.RemoveAll(claudeOnly)
	if installed("codex") {
		t.Fatal("removed marker still detected")
	}
	writeFile(t, tstackPack.manifestPath(home), "council\nfile-pr\n")
	writeSkill(t, filepath.Join(home, ".jean/skills/grok/council"), "# Council")
	if !installed("grok") || installed("cursor") {
		t.Fatal("manifest markers not used")
	}
}

func TestUninstallsOnlySkillsRecordedInTheTstackManifest(t *testing.T) {
	home := t.TempDir()
	roots := []string{filepath.Join(home, ".jean/skills/codex"), filepath.Join(home, ".codex/skills"), filepath.Join(home, ".claude/skills")}
	for _, root := range roots {
		writeSkill(t, filepath.Join(root, "full-send"), "# Full send")
		writeSkill(t, filepath.Join(root, "council"), "# Council")
		writeSkill(t, filepath.Join(root, "my-skill"), "# Mine")
		writeSkill(t, filepath.Join(root, "my-tstack-pack"), "# Decoy")
	}
	manifest := tstackPack.manifestPath(home)
	writeFile(t, manifest, "full-send\ncouncil\n")

	if _, err := uninstallCopiedSkillPackFromHome(home, tstackPack); err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		assertExists(t, filepath.Join(root, "full-send"), false)
		assertExists(t, filepath.Join(root, "council"), false)
		assertExists(t, filepath.Join(root, "my-skill/SKILL.md"), true)
		assertExists(t, filepath.Join(root, "my-tstack-pack/SKILL.md"), true)
	}
	assertExists(t, manifest, false)
	if copiedSkillInstalledForBackend(home, tstackPack, "codex") || copiedSkillInstalledForBackend(home, tstackPack, "claude") {
		t.Fatal("tstack still detected")
	}
}

func TestInstallsClonedTstackIntoEachBackendAndWritesTheManifest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	source := filepath.Join(home, "skills")
	writeSkill(t, filepath.Join(source, "full-send"), "# Full send\ndelegate_task")
	writeSkill(t, filepath.Join(source, "council"), "# Council")
	writeSkill(t, filepath.Join(source, "babysit-pr"), "# Babysit")
	writeFile(t, filepath.Join(source, "babysit-pr/scripts/pr-wait"), "wait\n")

	message, err := installClonedSkillPack(home, tstackPack, source)
	if err != nil {
		t.Fatal(err)
	}
	want := "tstack installed for Jean backends: Claude, Codex, OpenCode, Cursor, Pi, Command Code, Grok"
	if message != want {
		t.Fatalf("message = %q, want %q", message, want)
	}
	if got := readFile(t, tstackPack.manifestPath(home)); got != "babysit-pr\ncouncil\nfull-send" {
		t.Fatalf("manifest = %q", got)
	}
	if got := readFile(t, filepath.Join(home, ".jean/skills/pi/full-send/SKILL.md")); got != "# Full send\ndelegate_task" {
		t.Fatalf("pi skill = %q", got)
	}
	if got := readFile(t, filepath.Join(home, ".claude/skills/babysit-pr/scripts/pr-wait")); got != "wait\n" {
		t.Fatalf("claude helper = %q", got)
	}
	assertExists(t, filepath.Join(home, ".grok/skills/council/SKILL.md"), true)
	if !copiedSkillInstalledForBackend(home, tstackPack, "commandcode") {
		t.Fatal("commandcode not covered")
	}
}

func TestReinstallDropsTstackSkillsMissingFromTheNewPack(t *testing.T) {
	home := t.TempDir()
	stale := filepath.Join(home, ".jean/skills/pi/sol-loop")
	writeSkill(t, stale, "# Sol loop")
	writeFile(t, tstackPack.manifestPath(home), "sol-loop\nfull-send\n")
	source := filepath.Join(home, "skills")
	writeSkill(t, filepath.Join(source, "full-send"), "# Full send")

	if _, err := installClonedSkillPack(home, tstackPack, source); err != nil {
		t.Fatal(err)
	}
	assertExists(t, stale, false)
	assertExists(t, filepath.Join(home, ".jean/skills/pi/full-send/SKILL.md"), true)
	if got := readFile(t, tstackPack.manifestPath(home)); got != "full-send" {
		t.Fatalf("manifest = %q", got)
	}
}

func TestUninstallWithoutManifestRemovesKnownTstackSkillsOnly(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".jean/skills/pi")
	writeSkill(t, filepath.Join(root, "full-send"), "# Full send")
	writeSkill(t, filepath.Join(root, "council"), "# Council")
	writeSkill(t, filepath.Join(root, "my-skill"), "# Mine")

	if _, err := uninstallCopiedSkillPackFromHome(home, tstackPack); err != nil {
		t.Fatal(err)
	}
	assertExists(t, filepath.Join(root, "full-send"), false)
	assertExists(t, filepath.Join(root, "council"), false)
	assertExists(t, filepath.Join(root, "my-skill/SKILL.md"), true)
}

func TestInstallsSecurityAuditSkillWithValidatorsAndUninstallLeavesOtherSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	skill := filepath.Join(home, "skills", "security-audit")
	writeSkill(t, skill, "# Security Audit\nFind boundary failures.")
	writeFile(t, filepath.Join(skill, "validate-findings.cjs"), "module.exports = {}\n")
	writeFile(t, filepath.Join(skill, "report-schema.json"), "{}\n")
	writeSkill(t, filepath.Join(home, ".jean/skills/pi/full-send"), "# Full send")

	message, err := installClonedSkillPack(home, securityAuditPack, filepath.Join(home, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message, "security-audit installed") || !strings.Contains(message, "Claude") || !strings.Contains(message, "Grok") {
		t.Fatalf("message = %q", message)
	}
	if got := readFile(t, securityAuditPack.manifestPath(home)); got != "security-audit" {
		t.Fatalf("manifest = %q", got)
	}
	if got := readFile(t, filepath.Join(home, ".claude/skills/security-audit/validate-findings.cjs")); got != "module.exports = {}\n" {
		t.Fatalf("validator = %q", got)
	}
	assertExists(t, filepath.Join(home, ".grok/skills/security-audit/report-schema.json"), true)
	assertExists(t, filepath.Join(home, ".jean/skills/pi/security-audit/SKILL.md"), true)
	if !copiedSkillInstalledForBackend(home, securityAuditPack, "codex") {
		t.Fatal("codex not covered")
	}
	assertExists(t, filepath.Join(home, ".jean/skills/pi/full-send/SKILL.md"), true)

	if _, err := uninstallCopiedSkillPackFromHome(home, securityAuditPack); err != nil {
		t.Fatal(err)
	}
	assertExists(t, filepath.Join(home, ".claude/skills/security-audit"), false)
	assertExists(t, filepath.Join(home, ".grok/skills/security-audit"), false)
	assertExists(t, filepath.Join(home, ".jean/skills/pi/security-audit"), false)
	assertExists(t, filepath.Join(home, ".jean/skills/pi/full-send/SKILL.md"), true)
	assertExists(t, securityAuditPack.manifestPath(home), false)
	if copiedSkillInstalledForBackend(home, securityAuditPack, "claude") {
		t.Fatal("still detected")
	}
}

func TestSecurityAuditStatusIgnoresANameThatOnlyContainsTheMarker(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, filepath.Join(home, ".codex/skills/my-security-audit-notes"), "# Notes")
	if copiedSkillInstalledForBackend(home, securityAuditPack, "codex") {
		t.Fatal("decoy counted")
	}
	writeSkill(t, filepath.Join(home, ".jean/skills/codex/security-audit"), "# Security Audit")
	if !copiedSkillInstalledForBackend(home, securityAuditPack, "codex") {
		t.Fatal("skill not detected")
	}
}

// --- markers and caveman ---

func TestSkillMarker(t *testing.T) {
	dir := t.TempDir()
	mkdir(t, filepath.Join(dir, "caveman"))
	if skillInstalledMarker(dir, "caveman") {
		t.Fatal("dir without SKILL.md counted")
	}
	writeFile(t, filepath.Join(dir, "caveman", "SKILL.md"), "# Caveman")
	if !skillInstalledMarker(dir, "caveman") {
		t.Fatal("direct skill dir not detected")
	}
}

func TestMirrorsExplicitCavemanSourceToJeanBackends(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(home, "source", "caveman")
	writeSkill(t, source, "# Caveman")

	copied, err := mirrorCavemanSourceToJeanGlobalBackends(source, home, []string{"codex", "pi"})
	if err != nil {
		t.Fatal(err)
	}
	// codex gets jean-global + native (~/.codex/skills); pi only jean-global.
	if copied != 3 {
		t.Fatalf("copied = %d, want 3", copied)
	}
	assertExists(t, filepath.Join(home, ".jean/skills/codex/caveman/SKILL.md"), true)
	assertExists(t, filepath.Join(home, ".codex/skills/caveman/SKILL.md"), true)
	assertExists(t, filepath.Join(home, ".jean/skills/pi/caveman/SKILL.md"), true)
}

func TestMirrorsCavemanPackToGrokNativeSkillsDir(t *testing.T) {
	home := t.TempDir()
	caveman := filepath.Join(home, "source", "caveman")
	writeSkill(t, caveman, "# Caveman")
	writeSkill(t, filepath.Join(home, "source", "caveman-commit"), "# Commit")

	copied, err := mirrorCavemanSourceToJeanGlobalBackends(caveman, home, []string{"grok"})
	if err != nil {
		t.Fatal(err)
	}
	// 2 skills x (jean-global + ~/.grok/skills)
	if copied != 4 {
		t.Fatalf("copied = %d, want 4", copied)
	}
	for _, p := range []string{".jean/skills/grok/caveman", ".jean/skills/grok/caveman-commit", ".grok/skills/caveman", ".grok/skills/caveman-commit"} {
		assertExists(t, filepath.Join(home, p, "SKILL.md"), true)
	}
}

func TestGrokBackendSkillsDirIsNativeGrokPath(t *testing.T) {
	home := "/tmp/fake-home"
	if got, ok := backendSkillsDir(home, "grok"); !ok || got != filepath.Join(home, ".grok", "skills") {
		t.Fatalf("grok native dir = %q", got)
	}
	if got := jeanGlobalBackendSkillsDir(home, "grok"); got != filepath.Join(home, ".jean", "skills", "grok") {
		t.Fatalf("grok global dir = %q", got)
	}
}

func TestBackendMarkers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	writeSkill(t, filepath.Join(home, ".grok/skills/caveman"), "# Caveman")
	if !cavemanInstalledForBackend(home, "grok") || superpowersInstalledForBackend(home, "grok") {
		t.Fatal("grok markers wrong")
	}
	writeSkill(t, filepath.Join(home, ".cursor/skills-cursor/caveman"), "# Caveman")
	if !cavemanInstalledForBackend(home, "cursor") {
		t.Fatal("cursor marker not detected")
	}
	if cavemanInstalledForBackend(home, "opencode") {
		t.Fatal("opencode detected before install")
	}
	writeFile(t, filepath.Join(home, ".config/opencode/plugins/caveman/plugin.js"), "// plugin")
	if !cavemanInstalledForBackend(home, "opencode") {
		t.Fatal("opencode plugin not detected")
	}
}

func TestStartupSyncHealsMissingGrokNativeSkills(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, filepath.Join(home, ".jean/skills/grok/superpowers-writing-plans"), "# Plans")
	keep := filepath.Join(home, ".grok/skills/keep-me")
	writeSkill(t, keep, "# Keep")

	synced, err := syncNativeBackendSkillsInHome(home)
	if err != nil || synced != 1 {
		t.Fatalf("synced = %d, %v; want 1", synced, err)
	}
	assertExists(t, filepath.Join(home, ".grok/skills/superpowers-writing-plans/SKILL.md"), true)
	if got := readFile(t, filepath.Join(keep, "SKILL.md")); got != "# Keep" {
		t.Fatalf("native skill overwritten: %q", got)
	}
	if synced, err := syncNativeBackendSkillsInHome(home); err != nil || synced != 0 {
		t.Fatalf("second sync = %d, %v; want 0", synced, err)
	}
}

func TestStatusRequiresEveryDetectedBackendCovered(t *testing.T) {
	cases := []struct {
		covered, detected []string
		want              bool
	}{
		{[]string{"claude"}, []string{"claude", "codex"}, false},
		{[]string{"codex"}, []string{"claude", "codex"}, false},
		{[]string{"claude", "codex"}, []string{"claude", "codex"}, true},
		{nil, []string{"claude"}, false},
		{[]string{"claude"}, nil, false},
	}
	for _, c := range cases {
		if got := statusInstalled(c.covered, c.detected); got != c.want {
			t.Fatalf("statusInstalled(%v, %v) = %v", c.covered, c.detected, got)
		}
	}
}

func TestOpinionatedStatusListsEachInstallableBackend(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, filepath.Join(home, ".codex/skills/caveman"), "# Caveman")
	statuses := backendStatuses(home, "caveman")
	var ids []string
	for i, s := range statuses {
		ids = append(ids, s.ID)
		if s.Installed != (i == 1) {
			t.Fatalf("%s installed = %v", s.ID, s.Installed)
		}
	}
	if !slices.Equal(ids, []string{"claude", "codex", "opencode", "cursor", "pi", "commandcode", "grok"}) {
		t.Fatalf("ids = %v", ids)
	}
}

// --- superpowers ---

func TestSuperpowersNames(t *testing.T) {
	if !isBlockedSuperpowersSkillDir("using-git-worktrees") || !isBlockedSuperpowersSkillDir("superpowers-using-git-worktrees") || isBlockedSuperpowersSkillDir("writing-plans") {
		t.Fatal("blocked names wrong")
	}
	if superpowersClaudePlugin != "superpowers@claude-plugins-official" {
		t.Fatal("superpowers must install from the official Claude marketplace")
	}
}

func TestCopySuperpowersSkillsPrefixesAndSkipsGitWorktrees(t *testing.T) {
	temp := t.TempDir()
	source := filepath.Join(temp, "skills")
	writeSkill(t, filepath.Join(source, "writing-plans"), "# Plans")
	writeSkill(t, filepath.Join(source, "superpowers-core"), "# Core")
	writeSkill(t, filepath.Join(source, "using-git-worktrees"), "# Worktrees")
	target := filepath.Join(temp, "target")
	copied, err := copySuperpowersSkills(source, target)
	if err != nil || copied != 2 {
		t.Fatalf("copied = %d, %v", copied, err)
	}
	assertExists(t, filepath.Join(target, "superpowers-writing-plans/SKILL.md"), true)
	assertExists(t, filepath.Join(target, "superpowers-core/SKILL.md"), true)
	assertExists(t, filepath.Join(target, "superpowers-using-git-worktrees"), false)
}

func TestStartupCleanupRemovesOnlySuperpowersGitWorktreeSkill(t *testing.T) {
	home := t.TempDir()
	blocked := filepath.Join(home, ".codex/skills/superpowers-using-git-worktrees")
	allowed := filepath.Join(home, ".codex/skills/superpowers-writing-plans")
	nested := filepath.Join(home, ".claude/plugins/cache/x/superpowers/1.0/skills/using-git-worktrees")
	writeSkill(t, blocked, "# blocked")
	writeSkill(t, allowed, "# allowed")
	writeSkill(t, nested, "# blocked")

	removed, err := cleanupDisallowedSkillsInHome(home)
	if err != nil || removed != 2 {
		t.Fatalf("removed = %d, %v; want 2", removed, err)
	}
	assertExists(t, blocked, false)
	assertExists(t, nested, false)
	assertExists(t, filepath.Join(allowed, "SKILL.md"), true)
}

func zipArchive(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(entries[name]))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractsSuperpowersSkillsFromGithubArchive(t *testing.T) {
	archive := zipArchive(t, map[string]string{
		"superpowers-main/skills/writing-plans/":         "",
		"superpowers-main/skills/writing-plans/SKILL.md": "# Writing Plans",
		"superpowers-main/README.md":                     "# Superpowers",
		"../skills/escape/SKILL.md":                      "# escape",
	})
	temp := t.TempDir()
	skills, err := extractSuperpowersArchive(archive, temp)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(skills, "writing-plans", "SKILL.md")); got != "# Writing Plans" {
		t.Fatalf("skill = %q", got)
	}
	assertExists(t, filepath.Join(temp, "superpowers-main", "README.md"), false)
	assertExists(t, filepath.Join(skills, "escape"), false)
}

// --- install commands and RTK ---

func TestInstallerCommands(t *testing.T) {
	if got := cavemanUnixInstallCommand([]string{"codex", "claude"}); got != "curl -fsSL https://raw.githubusercontent.com/JuliusBrussee/caveman/main/install.sh | bash -s -- --non-interactive --only codex --only claude" {
		t.Fatalf("caveman command = %q", got)
	}
	if got := rtkUnixInstallCommand(); got != "curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh | sh" {
		t.Fatalf("rtk command = %q", got)
	}
}

func TestSelectsRTKReleaseAssets(t *testing.T) {
	asset, err := rtkAssetForPlatform("windows", "x86_64")
	if err != nil || asset != (rtkAsset{"rtk-x86_64-pc-windows-msvc.zip", "rtk.exe", true}) {
		t.Fatalf("windows asset = %+v, %v", asset, err)
	}
	if _, err := rtkAssetForPlatform("freebsd", "x86_64"); err == nil || err.Error() != "Unsupported RTK platform: freebsd/x86_64. Install manually from https://github.com/rtk-ai/rtk/releases" {
		t.Fatalf("unsupported = %v", err)
	}
}

func TestDisablesRTKInstallOnlyOnIncompatibleLinuxAarch64(t *testing.T) {
	if r := rtkInstallUnsupportedReason("linux", "aarch64", 2, 35, true); r == nil || *r != "RTK's Linux ARM64 binary requires glibc 2.39 or newer; this system has glibc 2.35" {
		t.Fatalf("2.35 = %v", r)
	}
	if r := rtkInstallUnsupportedReason("linux", "aarch64", 0, 0, false); r == nil {
		t.Fatal("unknown glibc allowed")
	}
	if rtkInstallUnsupportedReason("linux", "aarch64", 2, 39, true) != nil ||
		rtkInstallUnsupportedReason("linux", "aarch64", 3, 0, true) != nil ||
		rtkInstallUnsupportedReason("linux", "x86_64", 2, 35, true) != nil ||
		rtkInstallUnsupportedReason("macos", "aarch64", 2, 35, true) != nil {
		t.Fatal("compatible platform disabled")
	}
}

func TestParsesHostGlibcVersion(t *testing.T) {
	for input, want := range map[string][2]int{"glibc 2.35\n": {2, 35}, "glibc 2.39": {2, 39}} {
		major, minor, ok := parseGlibcVersion(input)
		if !ok || major != want[0] || minor != want[1] {
			t.Fatalf("parse %q = %d.%d %v", input, major, minor, ok)
		}
	}
	if _, _, ok := parseGlibcVersion("musl libc 1.2.4"); ok {
		t.Fatal("musl parsed")
	}
}

func TestVerifiesRTKChecksum(t *testing.T) {
	sum := sha256.Sum256([]byte("archive"))
	actual := hex.EncodeToString(sum[:])
	checksums := "abc123  rtk-aarch64-apple-darwin.tar.gz\n" + actual + "  rtk-x86_64-pc-windows-msvc.zip\n"
	if got, ok := rtkExpectedChecksum(checksums, "rtk-aarch64-apple-darwin.tar.gz"); !ok || got != "abc123" {
		t.Fatalf("checksum = %q", got)
	}
	if err := verifyRTKChecksum(actual, checksums, "rtk-x86_64-pc-windows-msvc.zip"); err != nil {
		t.Fatal(err)
	}
	if err := verifyRTKChecksum(actual, checksums, "rtk-aarch64-apple-darwin.tar.gz"); err == nil || !strings.HasPrefix(err.Error(), "RTK checksum mismatch for rtk-aarch64-apple-darwin.tar.gz: expected abc123, got ") {
		t.Fatalf("mismatch = %v", err)
	}
	if err := verifyRTKChecksum(actual, checksums, "other"); err == nil || err.Error() != "Checksum for other not found" {
		t.Fatalf("missing = %v", err)
	}
}

func TestExtractsRTKBinaryFromArchives(t *testing.T) {
	dir := t.TempDir()
	extract := func(archive []byte, asset rtkAsset) (string, error) {
		spooled, err := platform.SpoolToTemp(dir, bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		defer spooled.Close()
		binary, err := extractRTKBinary(spooled, asset, dir)
		if err != nil {
			return "", err
		}
		defer binary.Close()
		data, err := io.ReadAll(binary)
		if err != nil {
			t.Fatal(err)
		}
		return string(data), nil
	}
	windows := rtkAsset{"rtk.zip", "rtk.exe", true}
	binary, err := extract(zipArchive(t, map[string]string{"../rtk.exe": "escape", "dir/rtk.exe": "binary"}), windows)
	if err != nil || binary != "binary" {
		t.Fatalf("zip = %q, %v", binary, err)
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"rtk-x86_64/README.md": "readme", "rtk-x86_64/rtk": "elf"} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	binary, err = extract(buf.Bytes(), rtkAsset{"rtk.tar.gz", "rtk", false})
	if err != nil || binary != "elf" {
		t.Fatalf("tar.gz = %q, %v", binary, err)
	}
	if _, err := extract(buf.Bytes(), rtkAsset{"rtk.tar.gz", "missing", false}); err == nil || err.Error() != "RTK binary missing not found in tar.gz" {
		t.Fatalf("missing = %v", err)
	}
	if _, err := extract(zipArchive(t, map[string]string{"../rtk.exe": "escape"}), windows); err == nil || err.Error() != "RTK binary rtk.exe not found in zip" {
		t.Fatalf("zip escape = %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestPrependsRTKInstallDirToPathOnce(t *testing.T) {
	sep := string(os.PathListSeparator)
	updated, err := pathWithPrependedDir("/usr/bin", true, "/tmp/rtk-cli")
	if err != nil {
		t.Fatal(err)
	}
	again, err := pathWithPrependedDir(updated, true, "/tmp/rtk-cli")
	if err != nil || again != "/tmp/rtk-cli"+sep+"/usr/bin" {
		t.Fatalf("PATH = %q, %v", again, err)
	}
	if got, _ := pathWithPrependedDir("", false, "/tmp/rtk-cli"); got != "/tmp/rtk-cli" {
		t.Fatalf("unset PATH = %q", got)
	}
}

func TestRTKStatusFindsTheManagedBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	rt, _ := newRuntime(t)
	old := rtkReleaseLatestAPI
	rtkReleaseLatestAPI = "http://127.0.0.1:1/unreachable"
	defer func() { rtkReleaseLatestAPI = old }()

	status, err := CheckPluginStatus(context.Background(), rt, "rtk")
	if err != nil || status.Installed || status.Backends != nil {
		t.Fatalf("status = %+v, %v", status, err)
	}
	writeFile(t, rtkBinaryPath(rt), "#!/bin/sh\necho 'rtk 0.31.2'\n")
	if err := os.Chmod(rtkBinaryPath(rt), 0o755); err != nil {
		t.Fatal(err)
	}
	status, err = CheckPluginStatus(context.Background(), rt, "rtk")
	if err != nil || !status.Installed {
		t.Fatalf("status = %+v, %v", status, err)
	}
	assertVersion(t, status.Version, "0.31.2")
	assertVersion(t, status.LatestVersion, "")
}
