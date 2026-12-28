package jeanmcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	toml "github.com/pelletier/go-toml/v2"
)

func testEntry(mode Mode) Entry {
	return Entry{
		Mode:       mode,
		ServerName: mode.ServerName(),
		Command:    "/tmp/Jean Dev.app/Contents/MacOS/jean",
		Socket:     "/tmp/jean.sock",
	}
}

func mustParseJSONC(t *testing.T, content string) map[string]any {
	t.Helper()
	v, err := parseJSONC(content)
	if err != nil {
		t.Fatalf("parse %q: %v", content, err)
	}
	return v.(map[string]any)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(v any, path ...string) any {
	for _, k := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func jsonRoundTrip(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// --- muse_tests ---

func TestInstallsJeanServerInMuseSettingsWithSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "muse", "settings.json")
	entry := Entry{Mode: ModeProd, ServerName: "jean", Command: "/opt/jean", Socket: "/tmp/jean.sock"}

	if _, _, err := installMuseAt(path, entry); err != nil {
		t.Fatal(err)
	}
	parsed := mustParseJSONC(t, readFile(t, path))
	if parsed["schema_version"] != float64(1) {
		t.Errorf("schema_version = %v", parsed["schema_version"])
	}
	server := get(parsed, "mcp_servers", "jean")
	if get(server, "transport") != "stdio" || get(server, "command") != "/opt/jean" || get(server, "enabled") != true {
		t.Errorf("server = %v", server)
	}
	if !reflect.DeepEqual(get(server, "args"), []any{JEAN_MCP_STDIO_ARG}) {
		t.Errorf("args = %v", get(server, "args"))
	}
	if env := get(server, "env").(map[string]any); env[JEAN_MCP_SOCKET_ENV] != "/tmp/jean.sock" || env["JEAN_MCP_TOKEN"] != nil {
		t.Errorf("env = %v", env)
	}

	writeFile(t, path, `{"schema_version":1,"provider":"meta","mcp_servers":{"other":{"transport":"stdio","command":"x"}}}`)
	if _, _, err := installMuseAt(path, entry); err != nil {
		t.Fatal(err)
	}
	parsed = mustParseJSONC(t, readFile(t, path))
	if parsed["provider"] != "meta" || get(parsed, "mcp_servers", "other", "command") != "x" || get(parsed, "mcp_servers", "jean", "command") != "/opt/jean" {
		t.Errorf("reinstall lost data: %v", parsed)
	}
}

func TestEnsureMuseSettingsFileKeepsExistingContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, path, "  \n")
	if err := EnsureMuseSettingsFile(path); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "{\n  \"schema_version\": 1\n}\n" {
		t.Errorf("seeded = %q", got)
	}
	writeFile(t, path, `{"provider":"meta"}`)
	if err := EnsureMuseSettingsFile(path); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != `{"provider":"meta"}` {
		t.Errorf("existing settings changed: %q", got)
	}
}

// --- antigravity_tests ---

func TestInstallsJeanServerInAntigravityGlobalConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp_config.json")
	entry := Entry{Mode: ModeDev, ServerName: "jean-dev", Command: "/Applications/Jean.app/jean", Socket: "/tmp/jean.sock"}
	if _, _, err := installAntigravityAt(path, entry); err != nil {
		t.Fatal(err)
	}
	value := mustParseJSONC(t, readFile(t, path))
	if get(value, "mcpServers", "jean-dev", "command") != "/Applications/Jean.app/jean" {
		t.Errorf("value = %v", value)
	}
	if args, _ := get(value, "mcpServers", "jean-dev", "args").([]any); len(args) != 1 || args[0] != "--jean-mcp-stdio" {
		t.Errorf("args = %v", args)
	}
}

func TestTOMLInstallKeepsSymlinkedConfig(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles-config.toml")
	writeFile(t, target, "model = \"gpt-5\"\n")
	link := filepath.Join(dir, "config.toml")
	if err := os.Symlink("dotfiles-config.toml", link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	entry := Entry{Mode: ModeDev, ServerName: "jean-dev", Command: "/usr/bin/jean", Socket: "/tmp/jean.sock"}

	path, backup, err := installTOMLMCPServer(link, entry, "Codex", false)
	if err != nil {
		t.Fatal(err)
	}
	if path != link {
		t.Errorf("path = %q, want %q", path, link)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Error("link was replaced")
	}
	content := readFile(t, target)
	if !strings.Contains(content, "model = \"gpt-5\"") || !strings.Contains(content, "[mcp_servers.jean-dev]") {
		t.Errorf("content = %q", content)
	}
	if backup == "" || readFile(t, backup) != "model = \"gpt-5\"\n" {
		t.Errorf("backup %q", backup)
	}
}

// --- tests ---

func TestOpencodeV2InstallIntoEmptyFileWritesServersEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	prod := testEntry(ModeProd)
	if _, _, err := installOpencodeAt(path, prod, true); err != nil {
		t.Fatal(err)
	}
	parsed := mustParseJSONC(t, readFile(t, path))
	server := get(parsed, "mcp", "servers", "jean")
	if get(server, "type") != "local" {
		t.Errorf("server = %v", server)
	}
	if !reflect.DeepEqual(get(server, "command"), []any{prod.Command, JEAN_MCP_STDIO_ARG}) {
		t.Errorf("command = %v", get(server, "command"))
	}
	if !reflect.DeepEqual(get(server, "environment"), jsonRoundTrip(t, prod.Env())) {
		t.Errorf("environment = %v", get(server, "environment"))
	}
	if _, has := server.(map[string]any)["enabled"]; has {
		t.Error("2.x entry has enabled")
	}
	if get(parsed, "mcp", "jean") != nil {
		t.Error("1.x entry written")
	}
}

func TestOpencodeV2InstallPreservesV1EntriesAndComments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.jsonc")
	writeFile(t, path, `{
  // keep this
  "theme": "dark",
  "mcp": {
    "legacy": { "type": "local", "command": ["x"], "enabled": true } // legacy comment
  }
}`)
	dev, prod := testEntry(ModeDev), testEntry(ModeProd)
	if _, _, err := installOpencodeAt(path, dev, true); err != nil {
		t.Fatal(err)
	}
	// Second install patches the now-existing `servers` object in place.
	if _, _, err := installOpencodeAt(path, prod, true); err != nil {
		t.Fatal(err)
	}
	content := readFile(t, path)
	if !strings.Contains(content, "// keep this") || !strings.Contains(content, "// legacy comment") {
		t.Errorf("comments lost: %s", content)
	}
	parsed := mustParseJSONC(t, content)
	if parsed["theme"] != "dark" || !reflect.DeepEqual(get(parsed, "mcp", "legacy", "command"), []any{"x"}) {
		t.Errorf("parsed = %v", parsed)
	}
	for name, entry := range map[string]Entry{"jean-dev": dev, "jean": prod} {
		server := get(parsed, "mcp", "servers", name)
		if !reflect.DeepEqual(get(server, "command"), []any{entry.Command, JEAN_MCP_STDIO_ARG}) {
			t.Errorf("%s command = %v", name, get(server, "command"))
		}
		if !reflect.DeepEqual(get(server, "environment"), jsonRoundTrip(t, entry.Env())) {
			t.Errorf("%s environment = %v", name, get(server, "environment"))
		}
		if _, has := server.(map[string]any)["enabled"]; has {
			t.Errorf("%s has enabled", name)
		}
	}
}

func TestOpencodeV1InstallKeepsFlatMCPShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	if _, _, err := installOpencodeAt(path, testEntry(ModeProd), false); err != nil {
		t.Fatal(err)
	}
	parsed := mustParseJSONC(t, readFile(t, path))
	if get(parsed, "mcp", "jean", "enabled") != true || get(parsed, "mcp", "servers") != nil {
		t.Errorf("parsed = %v", parsed)
	}
}

func TestCodexSessionOverrideTargetsExistingJeanEntryOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	writeFile(t, path, "[mcp_servers.jean]\ncommand = \"jean\"\n")
	key, value, ok := codexSessionConfigOverrideAt(path, "jean", "s-1")
	if !ok || key != "mcp_servers.jean.env.JEAN_MCP_SESSION" || value != "s-1" {
		t.Errorf("got %q %v %v", key, value, ok)
	}
	if _, _, ok := codexSessionConfigOverrideAt(path, "jean-dev", "s-1"); ok {
		t.Error("override for a missing server")
	}
	if _, _, ok := codexSessionConfigOverrideAt(filepath.Join(dir, "missing.toml"), "jean", "s-1"); ok {
		t.Error("override for a missing file")
	}
}

func TestLauncherPathStability(t *testing.T) {
	cases := []struct {
		path      string
		container bool
		unstable  bool
	}{
		{"/Users/heyandras/jean/jean/solid-dolphin/src-tauri/target/debug/jean", false, false},
		{"/Applications/Jean.app/Contents/MacOS/jean", false, false},
		{"/tmp/.mount_JeanAbc/usr/bin/jean", false, true},
		{"/usr/bin/jean", true, true},
	}
	for _, c := range cases {
		if got := launcherPathIsUnstable(c.path, c.container); got != c.unstable {
			t.Errorf("launcherPathIsUnstable(%q, %v) = %v", c.path, c.container, got)
		}
	}
}

func TestJSONCPatchPreservesCommentsAndAddsDevProd(t *testing.T) {
	input := `{
  // keep this
  "mcp": {
    "existing": { "url": "x" } // existing comment
  }
}`
	dev, prod := testEntry(ModeDev), testEntry(ModeProd)
	once, err := patchJSONCObjectProperty(input, "mcp", dev.ServerName, dev.OpencodeServerJSON())
	if err != nil {
		t.Fatal(err)
	}
	twice, err := patchJSONCObjectProperty(once, "mcp", prod.ServerName, prod.OpencodeServerJSON())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"// keep this", "// existing comment", `"jean-dev"`, `"jean"`} {
		if !strings.Contains(twice, want) {
			t.Errorf("missing %s in %s", want, twice)
		}
	}
	if err := validateJSONC(twice, "test"); err != nil {
		t.Fatal(err)
	}
}

func TestOpencodeConfigPathPrefersXDGConfigOverHomeFiles(t *testing.T) {
	home := t.TempDir()
	xdg := filepath.Join(home, ".config", "opencode")
	writeFile(t, filepath.Join(home, "opencode.json"), "{}")
	writeFile(t, filepath.Join(xdg, "opencode.json"), "{}")
	if got := findOpencodeConfigPath(home); got != filepath.Join(xdg, "opencode.json") {
		t.Errorf("got %s", got)
	}
	if got := findOpencodeConfigPath(t.TempDir()); !strings.HasSuffix(got, filepath.Join(".config", "opencode", "opencode.json")) {
		t.Errorf("default = %s", got)
	}
}

func TestJSONCPatchIsIdempotentForSameKey(t *testing.T) {
	dev := testEntry(ModeDev)
	once, err := patchJSONCObjectProperty("{}", "mcp", "jean-dev", dev.CursorServerJSON())
	if err != nil {
		t.Fatal(err)
	}
	twice, err := patchJSONCObjectProperty(once, "mcp", "jean-dev", dev.CursorServerJSON())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(twice, `"jean-dev"`); n != 1 {
		t.Errorf("%d copies in %s", n, twice)
	}
	if once != twice {
		t.Errorf("second patch changed the file:\n%s\n%s", once, twice)
	}
}

func TestClaudeJSONCPatchPreservesProjectsAndAddsMCPServer(t *testing.T) {
	input := `{
  "projects": {
    "/repo": {
      "allowedTools": ["Bash(git status)"]
    }
  },
  "mcpServers": {
    "filesystem": {
      "type": "stdio",
      "command": "npx"
    }
  }
}`
	prod := testEntry(ModeProd)
	updated, err := patchJSONCObjectProperty(input, "mcpServers", prod.ServerName, prod.ClaudeServerJSON())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"projects"`, `"allowedTools"`, `"filesystem"`, `"jean"`, `"JEAN_MCP_MODE": "prod"`} {
		if !strings.Contains(updated, want) {
			t.Errorf("missing %s", want)
		}
	}
	if err := validateJSONC(updated, "test"); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeSnippetUsesTopLevelMCPServers(t *testing.T) {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(testEntry(ModeProd).ClaudeSnippet()), &parsed); err != nil {
		t.Fatal(err)
	}
	if get(parsed, "mcpServers", "jean") == nil || parsed["mcp"] != nil {
		t.Errorf("parsed = %v", parsed)
	}
}

func TestCodexTOMLEditPreservesUnrelatedCommentsAndDevProd(t *testing.T) {
	src := `# global comment
model = "gpt-5.5"

# existing server
[mcp_servers.filesystem]
command = "npx"
`
	for _, mode := range []Mode{ModeDev, ModeProd} {
		block, value := testEntry(mode).codexTable()
		var err error
		if src, err = setTOMLTable(src, "mcp_servers", mode.ServerName(), block, value, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"# global comment", "# existing server", "[mcp_servers.jean-dev]", "[mcp_servers.jean]"} {
		if !strings.Contains(src, want) {
			t.Errorf("missing %s in\n%s", want, src)
		}
	}
	if _, err := parseTOML(src); err != nil {
		t.Fatal(err)
	}
}

func TestGrokSnippetMatchesCodexTOMLShape(t *testing.T) {
	prod := testEntry(ModeProd)
	snippet := prod.GrokSnippet()
	for _, want := range []string{"[mcp_servers.jean]", "command = ", "JEAN_MCP_SOCKET", "enabled = true"} {
		if !strings.Contains(snippet, want) {
			t.Errorf("missing %s", want)
		}
	}
	if snippet != prod.CodexSnippet() {
		t.Error("grok snippet differs from codex")
	}
	// The snippet decodes to the same table the installer writes.
	var doc map[string]any
	if err := toml.Unmarshal([]byte(snippet), &doc); err != nil {
		t.Fatal(err)
	}
	_, value := prod.codexTable()
	if !reflect.DeepEqual(get(doc, "mcp_servers", "jean"), value) {
		t.Errorf("snippet = %v, installer = %v", get(doc, "mcp_servers", "jean"), value)
	}
}

func TestInstallTOMLMCPServerWritesJeanEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, `# keep me
disabled_mcp_servers = ["jean", "other"]

[cli]
installer = "npm"
`)
	written, backup, err := installTOMLMCPServer(path, testEntry(ModeProd), "Grok", true)
	if err != nil {
		t.Fatal(err)
	}
	if written != path || backup == "" {
		t.Errorf("written %q backup %q", written, backup)
	}
	content := readFile(t, path)
	for _, want := range []string{"# keep me", "[mcp_servers.jean]", "JEAN_MCP_MODE", "enabled = true", `"other"`} {
		if !strings.Contains(content, want) {
			t.Errorf("missing %s in\n%s", want, content)
		}
	}
	// Jean install clears our name from disabled_mcp_servers, keeps others.
	if strings.Contains(content, `"jean"`) {
		t.Errorf("jean still disabled:\n%s", content)
	}
	if _, err := parseTOML(content); err != nil {
		t.Fatal(err)
	}
}

func TestInstallTOMLReportsUnparseableInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, "model = \n")
	_, _, err := installTOMLMCPServer(path, testEntry(ModeProd), "Codex", false)
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to parse Codex TOML "+path+": ") {
		t.Errorf("err = %v", err)
	}
	if readFile(t, path) != "model = \n" {
		t.Error("unparseable file was changed")
	}
}

func TestRemoveNameFromDisabledMCPServersFiltersArray(t *testing.T) {
	got := removeFromDisabledText("disabled_mcp_servers = [\"jean\", \"other\", \"jean\"]\n", "jean")
	doc, err := parseTOML(got)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc["disabled_mcp_servers"], []any{"other"}) {
		t.Errorf("got %q", got)
	}
}

// --- Layouts the text editor does not handle fall back to a re-encode ---

func TestTOMLInstallFallsBackForInlineAndDottedLayouts(t *testing.T) {
	entry := testEntry(ModeProd)
	block, value := entry.codexTable()
	for _, src := range []string{
		"mcp_servers = { other = { command = \"x\" } }\n",
		"mcp_servers.other.command = \"x\"\n",
		"[mcp_servers]\njean = { command = \"old\" }\nother = { command = \"x\" }\n",
		"[mcp_servers]\njean.command = \"old\"\nother.command = \"x\"\n",
	} {
		got, err := setTOMLTable(src, "mcp_servers", "jean", block, value, false)
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		doc, err := parseTOML(got)
		if err != nil {
			t.Fatalf("%q produced invalid TOML: %v\n%s", src, err, got)
		}
		if !reflect.DeepEqual(get(doc, "mcp_servers", "jean"), value) || get(doc, "mcp_servers", "other", "command") != "x" {
			t.Errorf("%q produced %v", src, doc)
		}
	}
}

func TestTOMLScannerIgnoresHeadersInsideStringsAndArrays(t *testing.T) {
	src := "note = \"\"\"\n[mcp_servers.jean]\n\"\"\"\nmatrix = [\n  [1, 2],\n]\n\n[mcp_servers.jean]\ncommand = \"old\"\n"
	block, value := testEntry(ModeProd).codexTable()
	got, err := setTOMLTable(src, "mcp_servers", "jean", block, value, false)
	if err != nil {
		t.Fatal(err)
	}
	want := "note = \"\"\"\n[mcp_servers.jean]\n\"\"\"\nmatrix = [\n  [1, 2],\n]\n\n" + block
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestTOMLStringsFollowTomlEditQuoting(t *testing.T) {
	cases := map[string]string{
		"plain":         `"plain"`,
		`C:\a\b`:        `'C:\a\b'`,
		`a"b`:           `'a"b'`,
		"a\tb":          `"a\tb"`,
		`a'b`:           `"a'b"`,
		`a'b\c`:         `"a'b\\c"`,
		"line\nbreak\\": `"line\nbreak\\"`,
	}
	for in, want := range cases {
		if got := tomlQuote(in); got != want {
			t.Errorf("tomlQuote(%q) = %s, want %s", in, got, want)
		}
		var v struct{ V string }
		if err := toml.Unmarshal([]byte("V = "+tomlQuote(in)), &v); err != nil || v.V != in {
			t.Errorf("tomlQuote(%q) does not round-trip: %v %q", in, err, v.V)
		}
	}
}

// --- stable_launcher_tests ---

func TestUsesInstalledReplacementOfDeletedExecutable(t *testing.T) {
	if !isLinux {
		t.Skip("Linux only")
	}
	replacement := filepath.Join(t.TempDir(), "jean-server")
	writeFile(t, replacement, "replacement")
	if got := stableLauncherPath(replacement + " (deleted)"); got != replacement {
		t.Errorf("got %s", got)
	}
}

func TestPreservesPathWithoutAnInstalledReplacement(t *testing.T) {
	dir := t.TempDir()
	deleted := filepath.Join(dir, "jean-server (deleted)")
	if got := stableLauncherPath(deleted); got != deleted {
		t.Errorf("got %s", got)
	}
	normal := filepath.Join(dir, "jean-server")
	if got := stableLauncherPath(normal); got != normal {
		t.Errorf("got %s", got)
	}
}

// --- Mode, snippet, hook and commands ---

// buildModeAtStart is BuildMode before TestMain changes it.
var buildModeAtStart = BuildMode

// TestMain runs the package as a release build: the goldens come from a
// release build of an earlier Jean version, which writes the prod `jean` entry.
func TestMain(m *testing.M) {
	BuildMode = "prod"
	os.Exit(m.Run())
}

func TestModeNamesAndJSON(t *testing.T) {
	// A plain build is dev, so local runs never touch the prod `jean` entry.
	// TestMain switches the package to prod for the release goldens.
	if buildModeAtStart != "dev" {
		t.Errorf("default build mode = %s", buildModeAtStart)
	}
	if CurrentMode() != ModeProd {
		t.Errorf("release build mode = %s", CurrentMode())
	}
	if ModeDev.ServerName() != "jean-dev" || ModeProd.ServerName() != "jean" {
		t.Error("server names")
	}
	data, _ := json.Marshal(ModeDev)
	if string(data) != `"dev"` {
		t.Errorf("json = %s", data)
	}
	current := "current"
	for in, want := range map[*string]Mode{nil: ModeProd, &current: ModeProd} {
		if got, err := modeFromOption(in); err != nil || got != want {
			t.Errorf("modeFromOption = %v %v", got, err)
		}
	}
	bad := "staging"
	if _, err := modeFromOption(&bad); err == nil || err.Error() != "Unsupported Jean MCP install mode: staging" {
		t.Errorf("err = %v", err)
	}
}

func installSocketStatus(t *testing.T, status SocketStatus) {
	t.Helper()
	SetSocketStatus(func(context.Context, *core.Runtime) SocketStatus { return status })
	t.Cleanup(func() { SetSocketStatus(nil) })
}

func TestSnippetWithoutRunningSocketHasNoEntries(t *testing.T) {
	data, err := json.Marshal(getSnippet(context.Background(), nil, true))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"enabled":true,"serverRunning":false,"mode":"prod","serverName":"jean","url":null,"claude":null,"cursor":null,"codexToml":null,"grokToml":null,"kimi":null,"muse":null,"opencodeJson":null}`
	if string(data) != want {
		t.Errorf("got  %s\nwant %s", data, want)
	}
}

func TestSnippetWithRunningSocket(t *testing.T) {
	sock := "/tmp/jean.sock"
	installSocketStatus(t, SocketStatus{Running: true, SocketPath: &sock})
	s := getSnippet(context.Background(), nil, false)
	if !s.ServerRunning || s.Claude == nil || s.CodexToml == nil || s.OpencodeJSON == nil || *s.URL != sock {
		t.Fatalf("snippet = %+v", s)
	}
	if !strings.Contains(*s.Muse, `"mcp_servers"`) || strings.Contains(*s.CodexToml, "JEAN_MCP_TOKEN") || strings.Contains(*s.Claude, "JEAN_MCP_TOKEN") {
		t.Errorf("snippets: %s %s", *s.Muse, *s.CodexToml)
	}
}

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func dispatch(t *testing.T, rt *core.Runtime, name, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, name, json.RawMessage(args))
	return string(out), err
}

func TestInstallCommandNeedsRunningSocket(t *testing.T) {
	_, err := dispatch(t, newRuntime(t), "install_jean_mcp_config", `{}`)
	if err == nil || err.Error() != "Jean MCP socket is not running" {
		t.Errorf("err = %v", err)
	}
}

func TestInstallCommandWritesEveryRequestedBackend(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	sock := "/tmp/jean.sock"
	installSocketStatus(t, SocketStatus{Running: true, SocketPath: &sock})
	rt := newRuntime(t)
	var invalidated []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		invalidated = append(invalidated, event+" "+string(payload))
	})
	defer unsubscribe()

	out, err := dispatch(t, rt, "install_jean_mcp_config", `{"backends":["claude","codex","cursor","grok","kimi","devin","antigravity","muse","nope"],"mode":"dev"}`)
	if err != nil {
		t.Fatal(err)
	}
	var results []InstallResult
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 9 {
		t.Fatalf("results = %s", out)
	}
	for _, r := range results[:8] {
		if r.Status != "installed" || r.Path == nil || r.ServerName != "jean-dev" || r.Mode != ModeDev || r.Message != "Installed jean-dev" {
			t.Errorf("%s: %+v", r.Backend, r)
		}
	}
	if last := results[8]; last.Status != "error" || last.Message != "Unsupported MCP config backend: nope" || last.Path != nil {
		t.Errorf("unknown backend: %+v", last)
	}
	for _, path := range []string{".claude.json", ".codex/config.toml", ".cursor/mcp.json", ".grok/config.toml", ".kimi-code/mcp.json", ".config/devin/mcp_config.json", ".gemini/config/mcp_config.json", ".config/muse/settings.json"} {
		if !strings.Contains(readFile(t, filepath.Join(home, path)), "jean-dev") {
			t.Errorf("%s has no entry", path)
		}
	}
	if key, _, ok := CodexSessionConfigOverride("s"); ok {
		t.Errorf("prod build found the dev entry: %s", key)
	}
	if len(invalidated) != 1 || !strings.Contains(invalidated[0], `"jean-mcp-snippet"`) {
		t.Errorf("events = %v", invalidated)
	}

	// A second install backs up the files it rewrites.
	out, err = dispatch(t, rt, "install_jean_mcp_config", `{"backends":["claude"],"mode":"dev"}`)
	if err != nil || !strings.Contains(out, `"backupPath":"`+filepath.Join(home, ".claude.json.bak.")) {
		t.Errorf("reinstall: %s %v", out, err)
	}
}

func TestCommandsReportMissingFields(t *testing.T) {
	rt := newRuntime(t)
	for name, want := range map[string]string{
		"add_remote_mcp_server": "Missing field: request",
		"remove_mcp_server":     "Missing field: backend",
	} {
		if _, err := dispatch(t, rt, name, `{}`); err == nil || err.Error() != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := dispatch(t, rt, "remove_mcp_server", `{"backend":"claude"}`); err == nil || err.Error() != "Missing field: name" {
		t.Errorf("err = %v", err)
	}
}

// Issue #1028: an install writes the Jean entry without a token and blanks
// old tokens in the backups. Other entries of the live config keep theirs:
// the other mode, or an older Jean, may still read it.
func TestInstallRemovesLegacyTokensFromBackupsOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.jsonc")
	legacy := `{
  // keep me
  "mcp": {
    "jean": {"type": "local", "command": ["/old"], "environment": {"JEAN_MCP_TOKEN": "old-secret"}},
    "jean-dev": {"type": "local", "command": ["/dev"], "environment": {"JEAN_MCP_TOKEN" : "dev-\"secret"}},
    "other": {"type": "local", "command": ["x"], "environment": {"API_KEY": "keep"}}
  }
}
`
	writeFile(t, path, legacy)
	oldBackup := path + ".bak.1"
	writeFile(t, oldBackup, legacy)
	tomlPath := filepath.Join(dir, "config.toml")
	writeFile(t, tomlPath, "[mcp_servers.jean-dev]\ncommand = \"/dev\"\nenv = { JEAN_MCP_TOKEN = \"toml-secret\", X = \"1\" }\n")

	if _, _, err := installOpencodeAt(path, testEntry(ModeProd), false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := installTOMLMCPServer(tomlPath, testEntry(ModeProd), "Codex", false); err != nil {
		t.Fatal(err)
	}

	backups, _ := filepath.Glob(filepath.Join(dir, "*.bak.*"))
	if len(backups) != 3 {
		t.Fatalf("backups = %v", backups)
	}
	for _, p := range backups {
		if content := readFile(t, p); strings.Contains(content, "secret") {
			t.Errorf("%s still holds a token:\n%s", p, content)
		}
	}
	content := readFile(t, path)
	parsed := mustParseJSONC(t, content)
	if !strings.Contains(content, "// keep me") || get(parsed, "mcp", "other", "environment", "API_KEY") != "keep" {
		t.Errorf("unrelated config lost:\n%s", content)
	}
	if env := get(parsed, "mcp", "jean", "environment").(map[string]any); env["JEAN_MCP_TOKEN"] != nil || env[JEAN_MCP_SOCKET_ENV] != "/tmp/jean.sock" {
		t.Errorf("jean env = %v", env)
	}
	if get(parsed, "mcp", "jean-dev", "environment", "JEAN_MCP_TOKEN") != `dev-"secret` {
		t.Errorf("jean-dev token changed:\n%s", content)
	}
	if !strings.Contains(readFile(t, tomlPath), `JEAN_MCP_TOKEN = "toml-secret"`) {
		t.Errorf("toml:\n%s", readFile(t, tomlPath))
	}
}
