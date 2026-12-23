package agentbrowser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/pelletier/go-toml/v2"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, data)
	}
	return v
}

func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

func parseTOML(t *testing.T, s string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := toml.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatalf("invalid TOML: %v\n%s", err, s)
	}
	return doc
}

func TestWindowsBinPathPrefersNativeExeOverCmdShim(t *testing.T) {
	dir := t.TempDir()
	modules := filepath.Join(dir, "node_modules")
	cmd := filepath.Join(modules, ".bin", "agent-browser.cmd")
	packageBin := filepath.Join(modules, NPMPackage, "bin")
	x64 := filepath.Join(packageBin, "agent-browser-win32-x64.exe")
	arm64 := filepath.Join(packageBin, "agent-browser-win32-arm64.exe")
	platformExe := filepath.Join(modules, "@agent-browser", "cli-win32-x64-msvc", "bin", "agent-browser.exe")

	writeFile(t, cmd, "@node agent-browser.js %*")
	if got := windowsBinPath(dir, false); got != cmd {
		t.Fatalf("shim only: %s", got)
	}
	// A zero-byte exe is a failed download and is skipped.
	writeFile(t, platformExe, "")
	if got := windowsBinPath(dir, false); got != cmd {
		t.Fatalf("empty exe: %s", got)
	}
	writeFile(t, platformExe, "MZ")
	if got := windowsBinPath(dir, false); got != platformExe {
		t.Fatalf("platform exe: %s", got)
	}
	writeFile(t, x64, "MZ")
	if windowsBinPath(dir, false) != x64 || windowsBinPath(dir, true) != x64 {
		t.Fatal("x64 exe must win, also on ARM64 without an ARM64 build")
	}
	writeFile(t, arm64, "MZ")
	if windowsBinPath(dir, true) != arm64 || windowsBinPath(dir, false) != x64 {
		t.Fatal("ARM64 hosts pick the ARM64 build; x64 hosts never do")
	}
}

func TestMCPEntryUsesSharedRestoreKeyWithoutSharedProfile(t *testing.T) {
	server := mcpEntry{command: "agent-browser"}.claudeServer()
	env := server["env"].(map[string]any)
	if !slices.Equal(server["args"].([]any), []any{"mcp"}) || env[restoreEnv] != "jean" || env[idleTimeoutEnv] != "900000" {
		t.Fatalf("server = %v", server)
	}
	// A shared profile is locked by one Chrome; the session is set per run.
	for _, key := range []string{"AGENT_BROWSER_PROFILE", SessionEnv, screenshotDirEnv} {
		if _, ok := env[key]; ok {
			t.Fatalf("env has %s", key)
		}
	}
}

func TestMCPEntrySetsScreenshotDirInEveryConfigFormat(t *testing.T) {
	dir := `C:\Users\me\AppData\com.jean.desktop\browser-screenshots`
	entry := mcpEntry{command: "agent-browser", screenshotDir: dir}
	if dig(entry.claudeServer(), "env", screenshotDirEnv) != dir || dig(entry.opencodeServer(), "environment", screenshotDirEnv) != dir {
		t.Fatal("JSON entries miss the screenshot dir")
	}
	for _, text := range []string{entry.codexSnippet(), "[mcp_servers.agent-browser]\n" + entry.tomlTableBody()} {
		if got := dig(parseTOML(t, text), "mcp_servers", "agent-browser", "env", screenshotDirEnv); got != dir {
			t.Fatalf("TOML screenshot dir = %v\n%s", got, text)
		}
	}
}

func TestCodexSnippetIsValidTOML(t *testing.T) {
	server := dig(parseTOML(t, mcpEntry{command: "agent-browser"}.codexSnippet()), "mcp_servers", "agent-browser")
	if dig(server, "env", restoreEnv) != "jean" || dig(server, "enabled") != true {
		t.Fatalf("server = %v", server)
	}
}

func TestPruneRemovesOnlyFilesOlderThanMaxAge(t *testing.T) {
	dir := t.TempDir()
	old, fresh := filepath.Join(dir, "old.png"), filepath.Join(dir, "fresh.png")
	writeFile(t, old, "old")
	writeFile(t, fresh, "fresh")
	monthAgo := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(old, monthAgo, monthAgo); err != nil {
		t.Fatal(err)
	}
	if n := pruneFilesOlderThan(dir, screenshotMaxAge); n != 1 {
		t.Fatalf("removed %d", n)
	}
	if platform.Exists(old) || !platform.Exists(fresh) {
		t.Fatal("wrong file removed")
	}
	if pruneFilesOlderThan(filepath.Join(dir, "missing"), screenshotMaxAge) != 0 {
		t.Fatal("missing dir")
	}
}

func TestSessionNameIsScopedToJeanSession(t *testing.T) {
	if SessionName("abc-123") != "jean-abc-123" {
		t.Fatal(SessionName("abc-123"))
	}
}

func TestCodexOverrideTargetsSessionEnvOfInstalledServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if _, _, ok := codexSessionConfigOverrideAt(path, "s1"); ok {
		t.Fatal("missing file")
	}
	// Without the server an override would create a partial table.
	writeFile(t, path, "[mcp_servers.other]\ncommand = \"x\"\n")
	if _, _, ok := codexSessionConfigOverrideAt(path, "s1"); ok {
		t.Fatal("server not installed")
	}
	if _, err := installTOMLServer(path, mcpEntry{command: "agent-browser"}, "Codex", false); err != nil {
		t.Fatal(err)
	}
	key, value, ok := codexSessionConfigOverrideAt(path, "s1")
	if !ok || key != "mcp_servers.agent-browser.env.AGENT_BROWSER_SESSION" || value != "jean-s1" {
		t.Fatalf("%q %q %v", key, value, ok)
	}
}

func TestInstallJSONServerUpsertsAndRemoveKeepsUserEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	writeFile(t, path, `{ "mcpServers": { "other": { "command": "x", "n": 1.0 } }, "name": "café <b>" }`)
	entry := mcpEntry{command: "agent-browser"}
	if _, err := installJSONServer(path, []string{"mcpServers"}, entry.claudeServer()); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	// Sorted keys, two-space indent, 1.0 kept, no escaping.
	if !strings.Contains(string(data), `"name": "café <b>"`) || !strings.Contains(string(data), `"n": 1.0`) ||
		!strings.HasPrefix(string(data), "{\n  \"mcpServers\": {\n    \"agent-browser\": {\n      \"args\": [\n") {
		t.Fatalf("not serde_json pretty output:\n%s", data)
	}
	parsed := readJSON(t, path)
	if dig(parsed, "mcpServers", "agent-browser", "command") != "agent-browser" || dig(parsed, "mcpServers", "other") == nil {
		t.Fatalf("parsed = %v", parsed)
	}

	if _, ok, err := removeJSONServer(path, []string{"mcpServers"}, "env"); !ok || err != nil {
		t.Fatalf("remove: %v %v", ok, err)
	}
	parsed = readJSON(t, path)
	if dig(parsed, "mcpServers", "agent-browser") != nil || dig(parsed, "mcpServers", "other") == nil {
		t.Fatalf("parsed = %v", parsed)
	}

	// A user-added entry without Jean's restore key is kept.
	writeFile(t, path, `{ "mcpServers": { "agent-browser": { "command": "agent-browser" } } }`)
	if _, ok, _ := removeJSONServer(path, []string{"mcpServers"}, "env"); ok {
		t.Fatal("removed a user entry")
	}
}

func TestInstallJSONServerRejectsNonObjects(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")
	writeFile(t, path, `[1]`)
	if _, err := installJSONServer(path, []string{"mcpServers"}, nil); err == nil || err.Error() != path+" root must be an object" {
		t.Fatalf("err = %v", err)
	}
	writeFile(t, path, `{"mcp": "x"}`)
	if _, err := installJSONServer(path, []string{"mcp", "servers"}, nil); err == nil || err.Error() != "servers parent must be an object in "+path {
		t.Fatalf("err = %v", err)
	}
	writeFile(t, path, `{"mcp": {"servers": 1}}`)
	if _, err := installJSONServer(path, []string{"mcp", "servers"}, nil); err == nil || err.Error() != "mcp.servers must be an object in "+path {
		t.Fatalf("err = %v", err)
	}
}

func TestOpencodeV2InstallNestsUnderMCPServers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.jsonc")
	writeFile(t, path, "{\n  // comment\n  \"mcp\": { \"legacy\": { \"type\": \"local\", \"command\": [\"x\"], \"enabled\": true } }\n}")
	if _, err := installOpencodeAt(path, mcpEntry{command: "/bin/agent-browser"}, true); err != nil {
		t.Fatal(err)
	}
	server := dig(readJSON(t, path), "mcp", "servers", MCPServerName).(map[string]any)
	if !slices.Equal(server["command"].([]any), []any{"/bin/agent-browser", "mcp"}) || dig(server, "environment", restoreEnv) != restoreKey {
		t.Fatalf("server = %v", server)
	}
	if _, ok := server["enabled"]; ok {
		t.Fatal("2.x entry has enabled")
	}
	if _, ok, err := removeJSONServer(path, []string{"mcp", "servers"}, "environment"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	parsed := readJSON(t, path)
	if len(dig(parsed, "mcp", "servers").(map[string]any)) != 0 || dig(parsed, "mcp", "legacy") == nil {
		t.Fatalf("parsed = %v", parsed)
	}
}

func TestOpencodeV1InstallKeepsFlatMCPShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	if _, err := installOpencodeAt(path, mcpEntry{command: "/bin/agent-browser"}, false); err != nil {
		t.Fatal(err)
	}
	parsed := readJSON(t, path)
	if dig(parsed, "mcp", MCPServerName, "enabled") != true || dig(parsed, "mcp", "servers") != nil {
		t.Fatalf("parsed = %v", parsed)
	}
}

func TestRemoveTOMLServerRemovesOnlyJeanEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, "[mcp_servers.existing]\ncommand = \"foo\"\n")
	if _, err := installTOMLServer(path, mcpEntry{command: "/usr/bin/agent-browser"}, "Codex", false); err != nil {
		t.Fatal(err)
	}
	w, ok, err := removeTOMLServer(path)
	if !ok || err != nil || w.backup == "" {
		t.Fatalf("remove: %+v %v %v", w, ok, err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "[mcp_servers.existing]\ncommand = \"foo\"\n" {
		t.Fatalf("content:\n%s", data)
	}
	writeFile(t, path, "[mcp_servers.agent-browser]\ncommand = \"x\"\n")
	if _, ok, _ := removeTOMLServer(path); ok {
		t.Fatal("removed a user entry")
	}
}

func TestStripJSONCPreservesStringsAndText(t *testing.T) {
	got := stripJSONCComments(`{ "url": "https://example.com/*x*/", "a": "é" /* block */ } // trailing`)
	if got != `{ "url": "https://example.com/*x*/", "a": "é"  } ` {
		t.Fatalf("%q", got)
	}
	if stripJSONCComments("{} /* open") != "{} " || stripJSONCComments("1 // c\n2") != "1 \n2" {
		t.Fatal("comment edges")
	}
}

func TestManagedBinPathPointsAtNodeModulesBin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows resolves the native exe")
	}
	if got := managedBinPath("/x"); got != "/x/node_modules/.bin/agent-browser" {
		t.Fatal(got)
	}
}

func TestComparesAgentBrowserVersions(t *testing.T) {
	cases := []struct {
		latest, current string
		newer           bool
	}{
		{"0.8.1", "agent-browser 0.8.0", true},
		{"1.0.0", "0.99.9", true},
		{"0.8.0", "agent-browser 0.8.0", false},
		{"0.7.9", "0.8.0", false},
		{"1..9", "1.0", false}, // parsing stops at the empty part
		{"0.9", "", false},
	}
	for _, c := range cases {
		if isNewerVersion(c.latest, c.current) != c.newer {
			t.Errorf("isNewerVersion(%q, %q) != %v", c.latest, c.current, c.newer)
		}
	}
}

func TestSettledReleasePicksNewestPublishedStableReleaseAtLeastThreeDaysOld(t *testing.T) {
	registry := []byte(`{
		"versions": ["0.9.0", "0.10.0", "0.10.1-beta.1", "0.11.0"],
		"time": {
			"created": "2026-01-01T00:00:00.000Z",
			"modified": "2026-11-03T00:00:00.000Z",
			"0.9.0": "2026-10-01T00:00:00.000Z",
			"0.10.0": "2026-10-20T00:00:00.000Z",
			"0.10.1-beta.1": "2026-10-01T00:00:00.000Z",
			"0.10.5": "2026-10-25T00:00:00.000Z",
			"0.11.0": "2026-11-01T00:00:00.000Z"
		}
	}`)
	now := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	// 0.10.5 was unpublished, 0.11.0 is too new.
	if v, _ := settledRelease(registry, now); v != "0.10.0" {
		t.Fatal(v)
	}
	if v, _ := settledRelease(registry, now.Add(-30*24*time.Hour)); v != "0.9.0" {
		t.Fatal(v)
	}
	if _, ok := settledRelease(registry, now.Add(-40*24*time.Hour)); ok {
		t.Fatal("nothing is old enough")
	}
}

// testIntegrity is the SRI hash of the fake tarball; testDigest is its hex.
const (
	testIntegrity = "sha512-q83v"
	testDigest    = "abcdef"
)

func attestationBundles(repository, digest string) []any {
	statement, _ := json.Marshal(map[string]any{
		"subject": []any{map[string]any{"name": "pkg:npm/agent-browser", "digest": map[string]any{"sha512": digest}}},
		"predicate": map[string]any{"buildDefinition": map[string]any{
			"externalParameters": map[string]any{"workflow": map[string]any{"repository": repository, "path": ".github/workflows/release.yml"}},
		}},
	})
	return []any{
		map[string]any{"predicateType": "https://github.com/npm/attestation/tree/main/specs/publish/v0.1", "bundle": map[string]any{"dsseEnvelope": map[string]any{"payload": ""}}},
		map[string]any{"predicateType": "https://slsa.dev/provenance/v1", "bundle": map[string]any{"dsseEnvelope": map[string]any{"payload": base64.StdEncoding.EncodeToString(statement)}}},
	}
}

func auditJSON(list, repository, version string) string {
	entry := map[string]any{"name": "agent-browser", "version": version, "attestationBundles": attestationBundles(repository, testDigest)}
	audit := map[string]any{"invalid": []any{}, "missing": []any{}, "verified": []any{}}
	audit[list] = []any{entry}
	data, _ := json.Marshal(audit)
	return string(data)
}

// npm10AuditJSON is what npm before 11.12 prints: no "verified" list.
const npm10AuditJSON = `{"invalid":[],"missing":[]}`

func registryAttestationsJSON(repository, digest string) string {
	data, _ := json.Marshal(map[string]any{"attestations": attestationBundles(repository, digest)})
	return string(data)
}

func TestCheckProvenanceRequiresSLSAProvenanceFromTheSourceRepository(t *testing.T) {
	verified := auditJSON("verified", sourceRepository, "0.41.0")
	errText := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	cases := []struct{ audit, version, integrity, registry, want string }{
		{verified, "0.41.0", testIntegrity, "", ""},
		{verified, "0.41.1", testIntegrity, "", "agent-browser 0.41.1 has no verified provenance attestation"},
		{verified, "0.41.0", "sha512-AAAA", "", "agent-browser 0.41.0 provenance is not for the installed package"},
		{verified, "0.41.0", "", "", "agent-browser 0.41.0: npm recorded no sha512 integrity for the package"},
		{auditJSON("verified", "https://github.com/evil/fork", "0.41.0"), "0.41.0", testIntegrity, "", "agent-browser 0.41.0 was built from https://github.com/evil/fork, not https://github.com/vercel-labs/agent-browser"},
		{auditJSON("invalid", sourceRepository, "0.41.0"), "0.41.0", testIntegrity, "", "agent-browser 0.41.0 has an invalid npm signature"},
		// npm before 11.12 (issue #988): the repository comes from the registry.
		{npm10AuditJSON, "0.41.0", testIntegrity, registryAttestationsJSON(sourceRepository, testDigest), ""},
		{npm10AuditJSON, "0.41.0", testIntegrity, registryAttestationsJSON("https://github.com/evil/fork", testDigest), "agent-browser 0.41.0 was built from https://github.com/evil/fork, not https://github.com/vercel-labs/agent-browser"},
		{npm10AuditJSON, "0.41.0", testIntegrity, registryAttestationsJSON(sourceRepository, "123456"), "agent-browser 0.41.0 provenance is not for the installed package"},
		{npm10AuditJSON, "0.41.0", testIntegrity, `{"attestations":[]}`, "agent-browser 0.41.0 has no SLSA provenance with a source repository"},
		{auditJSON("missing", sourceRepository, "0.41.0"), "0.41.0", testIntegrity, "", "agent-browser 0.41.0 has no verified provenance attestation"},
		{`{"invalid":[],"missing":[{"name":"agent-browser","version":"0.41.0"}]}`, "0.41.0", testIntegrity, registryAttestationsJSON(sourceRepository, testDigest), "agent-browser 0.41.0 has no verified provenance attestation"},
		// An npm error is not an audit: never fall back to the registry.
		{`{"error":{"code":"ENOAUDIT"}}`, "0.41.0", testIntegrity, registryAttestationsJSON(sourceRepository, testDigest), "agent-browser 0.41.0 has no verified provenance attestation"},
	}
	for _, c := range cases {
		fetch := func() ([]byte, error) {
			if c.registry == "" {
				t.Errorf("%s: fetched attestations", c.audit)
			}
			return []byte(c.registry), nil
		}
		if got := errText(checkProvenance(c.audit, c.version, c.integrity, fetch)); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	if err := checkProvenance("npm ERR!", "0.41.0", testIntegrity, nil); err == nil || !strings.HasPrefix(err.Error(), "Failed to read npm audit signatures output: ") {
		t.Fatal(err)
	}
}

func TestReplaceDirSwapsInTheNewInstallAndRemovesTheOldOne(t *testing.T) {
	dir := t.TempDir()
	live, staging := filepath.Join(dir, "agent-browser-cli"), filepath.Join(dir, "agent-browser-cli.staging")
	writeFile(t, filepath.Join(live, "version"), "old")
	writeFile(t, filepath.Join(staging, "version"), "new")
	if err := replaceDir(staging, live); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(live, "version")); string(data) != "new" {
		t.Fatal(string(data))
	}
	if platform.Exists(staging) || platform.Exists(live+".old") {
		t.Fatal("leftovers")
	}
}

func TestBinLinkIntoStagingStillResolvesAfterTheInstallMoves(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix symlinks")
	}
	for _, viaSymlink := range []bool{false, true} {
		dir := t.TempDir()
		parent := dir
		nativeParent := dir
		if viaSymlink {
			// Node writes the real path; staging is reached through a symlink.
			real, alias := filepath.Join(dir, "real"), filepath.Join(dir, "alias")
			if err := os.MkdirAll(real, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, alias); err != nil {
				t.Fatal(err)
			}
			parent = alias
			nativeParent, _ = filepath.EvalSymlinks(real)
		}
		staging, live := filepath.Join(parent, "agent-browser-cli.staging"), filepath.Join(parent, "agent-browser-cli")
		native := filepath.Join(nativeParent, "agent-browser-cli.staging", "node_modules", "agent-browser", "bin", "agent-browser-linux-x64")
		writeFile(t, native, "binary")
		link := managedBinPath(staging)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(native, link); err != nil {
			t.Fatal(err)
		}
		if err := relativizeBinLink(staging); err != nil {
			t.Fatal(err)
		}
		if err := replaceDir(staging, live); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(managedBinPath(live)); err != nil || string(data) != "binary" {
			t.Fatalf("viaSymlink=%v: %q %v", viaSymlink, data, err)
		}
	}
}

func TestPruneOldChromeBuildsKeepsTwoNewestAndOtherFolders(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"chrome-153.0.8010.36", "chrome-156.0.8078.9", "chrome-156.0.8078.80", "chrome-156.0.8078.73", "chrome-latest", "firefox-1538"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(dir, "chrome-1.0.0"), "file, not a build")
	pruneOldChromeBuilds(dir)
	entries, _ := os.ReadDir(dir)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := []string{"chrome-1.0.0", "chrome-156.0.8078.73", "chrome-156.0.8078.80", "chrome-latest", "firefox-1538"}
	if !slices.Equal(left, want) {
		t.Fatalf("left %v", left)
	}
}

// --- Commands, end to end with a temp HOME and data dir ---

type testEnv struct {
	rt     *core.Runtime
	home   string
	events []string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := &testEnv{rt: rt, home: home}
	rt.Subscribe(func(event string, payload json.RawMessage) {
		env.events = append(env.events, event+" "+string(payload))
	})
	return env
}

func (e *testEnv) dispatch(t *testing.T, name, args string, out any) {
	t.Helper()
	raw, err := core.Dispatch(context.Background(), e.rt, name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, raw)
	}
}

// fakeManagedBinary puts a Jean-managed agent-browser in the data dir, so
// Resolve never depends on what the machine has on PATH.
func (e *testEnv) fakeManagedBinary(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script binary")
	}
	bin := managedBinPath(managedCLIDir(e.rt))
	writeFile(t, bin, "#!/bin/sh\necho 'agent-browser 0.41.0'\n")
	return bin
}

func TestStatusCommandReportsManagedInstall(t *testing.T) {
	env := newTestEnv(t)
	bin := env.fakeManagedBinary(t)
	var status map[string]any
	env.dispatch(t, "get_agent_browser_status", `{}`, &status)
	if status["installed"] != true || status["binaryPath"] != bin || status["version"] != "agent-browser 0.41.0" ||
		status["managedInstall"] != true || status["managedDir"] != managedCLIDir(env.rt) || status["installHint"] != installHint {
		t.Fatalf("status = %v", status)
	}
	var snippet map[string]any
	if err := json.Unmarshal([]byte(status["claudeSnippet"].(string)), &snippet); err != nil {
		t.Fatal(err)
	}
	if dig(snippet, "mcpServers", "agent-browser", "command") != bin ||
		dig(snippet, "mcpServers", "agent-browser", "env", screenshotDirEnv) != filepath.Join(env.rt.DataDir, "browser-screenshots") {
		t.Fatalf("snippet = %v", snippet)
	}
	if got := dig(parseTOML(t, status["codexSnippet"].(string)), "mcp_servers", "agent-browser", "command"); got != bin {
		t.Fatalf("codex snippet command = %v", got)
	}
}

func TestInstallAndRemoveMCPCommands(t *testing.T) {
	env := newTestEnv(t)
	bin := env.fakeManagedBinary(t)
	writeFile(t, filepath.Join(env.rt.DataDir, "preferences.json"), `{"theme": "dark", "known_mcp_servers": ["claude:agent-browser"]}`)
	writeFile(t, filepath.Join(env.home, ".grok", "config.toml"), "disabled_mcp_servers = [\"agent-browser\", \"x\"]\n")

	var results []InstallResult
	env.dispatch(t, "install_agent_browser_mcp", `{"backends": ["claude", "codex", "grok", "muse", "devin", "bogus"]}`, &results)
	if len(results) != 6 {
		t.Fatalf("results = %+v", results)
	}
	for _, r := range results[:5] {
		if r.Status != "installed" || r.Path == nil || r.ServerName != MCPServerName || r.Message != "Installed agent-browser" {
			t.Fatalf("result = %+v", r)
		}
	}
	if r := results[5]; r.Status != "error" || r.Message != "Unsupported MCP config backend: bogus" || r.Path != nil {
		t.Fatalf("bogus = %+v", r)
	}
	if got := dig(readJSON(t, filepath.Join(env.home, ".claude.json")), "mcpServers", "agent-browser", "command"); got != bin {
		t.Fatalf("claude command = %v", got)
	}
	muse := readJSON(t, filepath.Join(env.home, ".config", "muse", "settings.json"))
	if dig(muse, "schema_version") != 1.0 || dig(muse, "mcp_servers", "agent-browser", "transport") != "stdio" {
		t.Fatalf("muse = %v", muse)
	}
	if !platform.Exists(filepath.Join(env.home, ".config", "devin", "mcp_config.json")) {
		t.Fatal("devin config not written")
	}
	grok, _ := os.ReadFile(filepath.Join(env.home, ".grok", "config.toml"))
	if !strings.HasPrefix(string(grok), "disabled_mcp_servers = [ \"x\"]\n") { // toml_edit keeps the decor
		t.Fatalf("grok:\n%s", grok)
	}
	prefs := readJSON(t, filepath.Join(env.rt.DataDir, "preferences.json"))
	wantKnown := []any{"claude:agent-browser", "codex:agent-browser", "grok:agent-browser", "muse:agent-browser", "devin:agent-browser"}
	if !slices.Equal(prefs["known_mcp_servers"].([]any), wantKnown) || len(prefs["default_enabled_mcp_servers"].([]any)) != 5 || prefs["theme"] != "dark" {
		t.Fatalf("prefs = %v", prefs)
	}
	if !slices.Contains(env.events, `cache:invalidate {"keys":["mcp","agent-browser","preferences"]}`) {
		t.Fatalf("events = %v", env.events)
	}

	// RemoveMCP does not touch Devin's config, so only four configs change.
	var removed []InstallResult
	env.dispatch(t, "remove_agent_browser_mcp", `{}`, &removed)
	var backends []string
	for _, r := range removed {
		if r.Status != "removed" || r.BackupPath == nil || r.Message != "Removed agent-browser" {
			t.Fatalf("removed = %+v", r)
		}
		backends = append(backends, r.Backend)
	}
	if !slices.Equal(backends, []string{"claude", "codex", "grok", "muse"}) {
		t.Fatalf("removed backends = %v", backends)
	}
	if dig(readJSON(t, filepath.Join(env.home, ".claude.json")), "mcpServers", "agent-browser") != nil {
		t.Fatal("claude entry kept")
	}
	raw, err := core.Dispatch(context.Background(), env.rt, "remove_agent_browser_mcp", nil)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("second removal = %s %v", raw, err)
	}
}

// fakeNPM puts node and npm scripts first on PATH. npm serves a registry with
// one settled release, installs a package whose bin link points at the
// native binary with an absolute path (as agent-browser's postinstall does),
// prints audit output from auditFile, and gives attestationsURL as the
// release's attestations URL.
func fakeNPM(t *testing.T, version, auditFile, attestationsURL string) {
	t.Helper()
	dir := t.TempDir()
	published := time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	writeFile(t, filepath.Join(dir, "node"), "#!/bin/sh\necho v22.0.0\n")
	writeFile(t, filepath.Join(dir, "npm"), `#!/bin/sh
case "$1" in
--version) echo 10.9.0 ;;
view)
  if [ "$3" = dist.attestations.url ]; then echo '`+attestationsURL+`'; else echo '{"versions":["`+version+`"],"time":{"`+version+`":"`+published+`"}}'; fi ;;
install)
  prefix=$5
  pkg="$prefix/node_modules/agent-browser"
  mkdir -p "$pkg/bin" "$prefix/node_modules/.bin"
  echo '{"version":"`+version+`"}' > "$pkg/package.json"
  echo '{"packages":{"node_modules/agent-browser":{"integrity":"`+testIntegrity+`"}}}' > "$prefix/package-lock.json"
  printf '#!/bin/sh\nif [ "$1" = --version ]; then echo "agent-browser `+version+`"; fi\necho "$@" >> "$HOME/ab-calls"\n' > "$pkg/bin/agent-browser-native"
  chmod +x "$pkg/bin/agent-browser-native"
  ln -s "$(cd "$prefix" && pwd -P)/node_modules/agent-browser/bin/agent-browser-native" "$prefix/node_modules/.bin/agent-browser" ;;
audit) cat '`+auditFile+`'; exit 1 ;;
rebuild) ;;
*) exit 2 ;;
esac
`)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestInstallCommandInstallsVerifiedPackageAndChromium(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script npm")
	}
	env := newTestEnv(t)
	auditFile := filepath.Join(t.TempDir(), "audit.json")
	writeFile(t, auditFile, auditJSON("verified", sourceRepository, "0.41.0"))
	fakeNPM(t, "0.41.0", auditFile, "")
	writeFile(t, filepath.Join(env.home, ".agent-browser", "browsers", "chrome-1.0.0", "x"), "")
	writeFile(t, filepath.Join(env.home, ".agent-browser", "browsers", "chrome-2.0.0", "x"), "")
	writeFile(t, filepath.Join(env.home, ".agent-browser", "browsers", "chrome-3.0.0", "x"), "")

	var status map[string]any
	env.dispatch(t, "install_agent_browser", `{}`, &status)
	bin := managedBinPath(managedCLIDir(env.rt))
	if status["installed"] != true || status["managedInstall"] != true || status["binaryPath"] != bin || status["version"] != "agent-browser 0.41.0" {
		t.Fatalf("status = %v", status)
	}
	if target, _ := os.Readlink(bin); filepath.IsAbs(target) {
		t.Fatalf("bin link not relative: %s", target)
	}
	calls, _ := os.ReadFile(filepath.Join(env.home, "ab-calls"))
	wantInstall := "install\n"
	if runtime.GOOS == "linux" {
		wantInstall = "install --with-deps\n"
	}
	if !strings.Contains(string(calls), wantInstall) {
		t.Fatalf("calls = %q", calls)
	}
	if platform.Exists(filepath.Join(env.home, ".agent-browser", "browsers", "chrome-1.0.0")) {
		t.Fatal("old Chrome build kept")
	}
	if !slices.Contains(env.events, `cache:invalidate {"keys":["agent-browser"]}`) {
		t.Fatalf("events = %v", env.events)
	}

	var update UpdateStatus
	env.dispatch(t, "check_agent_browser_update", `{}`, &update)
	if !update.Installed || !update.ManagedInstall || update.UpdateAvailable || *update.LatestVersion != "0.41.0" {
		t.Fatalf("update = %+v", update)
	}
}

func TestInstallCommandRejectsPackageFromAnotherRepository(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script npm")
	}
	env := newTestEnv(t)
	auditFile := filepath.Join(t.TempDir(), "audit.json")
	writeFile(t, auditFile, auditJSON("verified", "https://github.com/evil/fork", "0.41.0"))
	fakeNPM(t, "0.41.0", auditFile, "")
	_, err := core.Dispatch(context.Background(), env.rt, "install_agent_browser", nil)
	want := "agent-browser 0.41.0 was not installed: agent-browser 0.41.0 was built from https://github.com/evil/fork, not https://github.com/vercel-labs/agent-browser"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	if platform.Exists(managedCLIDir(env.rt)) || platform.Exists(managedCLIDir(env.rt)+".staging") {
		t.Fatal("an unverified package was left on disk")
	}
}

// Issue #988: npm before 11.12 prints no "verified" list, so updates failed
// with "has no verified provenance attestation".
func TestInstallCommandVerifiesProvenanceWithNPMBefore11_12(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script npm")
	}
	env := newTestEnv(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(registryAttestationsJSON(sourceRepository, testDigest)))
	}))
	defer server.Close()
	orig := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = orig }()
	auditFile := filepath.Join(t.TempDir(), "audit.json")
	writeFile(t, auditFile, npm10AuditJSON)
	fakeNPM(t, "0.41.0", auditFile, server.URL+"/-/npm/v1/attestations/agent-browser@0.41.0")

	var status map[string]any
	env.dispatch(t, "install_agent_browser", `{}`, &status)
	if status["installed"] != true || status["version"] != "agent-browser 0.41.0" {
		t.Fatalf("status = %v", status)
	}
}
