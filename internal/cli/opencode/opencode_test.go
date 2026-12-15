package opencode

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func call(t *testing.T, rt *core.Runtime, name string, args any, out any) error {
	t.Helper()
	var raw json.RawMessage
	if args != nil {
		raw, _ = json.Marshal(args)
	}
	res, err := core.Dispatch(context.Background(), rt, name, raw)
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(res, out); err != nil {
			t.Fatal(err)
		}
	}
	return nil
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// fakeManaged installs a shell script as the Jean-managed binary.
func fakeManaged(t *testing.T, rt *core.Runtime, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script CLI")
	}
	path := cliBinaryPath(rt)
	writeFile(t, path, "#!/bin/sh\n"+script, 0o755)
	return path
}

func strp(s string) *string { return &s }

func TestSupportsAllOf1xAndTested2xReleases(t *testing.T) {
	for v, want := range map[string]bool{
		"1.19.5": true, "v1.19.5": true, "0.4.1": true, "2.2.6": true, "v2.3.0": true,
		"2.4.0": false, "3.0.0": false, "process-daemon-v0.5.2": false, "": false,
	} {
		if got := isSupportedVersion(v); got != want {
			t.Errorf("isSupportedVersion(%q) = %v", v, got)
		}
	}
}

func TestDetectsAuthConnectionsInBothListFormats(t *testing.T) {
	for in, want := range map[string]bool{
		"acme-llm  acme-llm                      stored\n":  true,
		"acme-llm  acme-llm  STORED":                        true,
		"OpenAI  OPENAI_API_KEY              environment\n": true,
		"No authenticated integrations\n":                   false,
		"":                                                  false,
		"┌  Credentials ~/.local/share/opencode/auth.json\n│\n●  Anthropic api\n│\n└  1 credentials\n":                         true,
		"┌  Credentials x\n│\n└  0 credentials\n\n┌  Environment\n│\n●  OpenAI OPENAI_API_KEY\n│\n└  1 environment variable\n": true,
		"┌  Credentials ~/.local/share/opencode/auth.json\n│\n└  0 credentials\n":                                              false,
	} {
		if got := hasAuthConnections(in); got != want {
			t.Errorf("hasAuthConnections(%q) = %v", in, got)
		}
	}
}

func TestModelIdentifiers(t *testing.T) {
	for _, ok := range []string{"opencode/gpt-5", "anthropic/claude-sonnet-4-5-20250929", "moonshotai/kimi-k2.5", "openrouter/a/b:free"} {
		if !isModelIdentifier(ok) {
			t.Errorf("rejected %q", ok)
		}
	}
	for _, bad := range []string{"Models cache refreshed", "{", `"id": "gpt-5",`, `"url": "https://opencode.ai/zen/v1",`, "https://opencode.ai/zen/v1", "a/", "/b"} {
		if isModelIdentifier(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestParsesModelLinesSortedAndDeduplicated(t *testing.T) {
	got := parseModelsOutput("\x1b[1mModels cache refreshed\x1b[0m\nopencode/gpt-5.5\nanthropic/claude-sonnet-4-6\nopenrouter/anthropic/claude-3.5-haiku:free\n")
	want := []string{"anthropic/claude-sonnet-4-6", "opencode/gpt-5.5", "openrouter/anthropic/claude-3.5-haiku:free"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	got = parseModelsOutput("opencode/gpt-5.5\n{\n  \"id\": \"gpt-5.3-codex\",\n  \"url\": \"https://opencode.ai/zen/v1\"\n}\nopencode/gpt-5.5\nmoonshotai/kimi-k2.5\n")
	if want := []string{"moonshotai/kimi-k2.5", "opencode/gpt-5.5"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if !reflect.DeepEqual(modelsArgs(true), []string{"models", "--refresh"}) || !reflect.DeepEqual(modelsArgs(false), []string{"models"}) {
		t.Fatal("models args")
	}
}

func TestHostPlatformAssetName(t *testing.T) {
	asset, err := hostPlatformAsset()
	if err != nil {
		t.Skip(err)
	}
	if !strings.HasPrefix(asset.name, "opencode-") {
		t.Fatalf("asset %q", asset.name)
	}
}

func TestResolveBinaryPrefersManagedThenPathSource(t *testing.T) {
	rt := newRuntime(t)
	managed := fakeManaged(t, rt, "echo 1.0.0\n")
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("got %q, want managed %q", got, managed)
	}
	if ShouldAutoUseSystem(rt) {
		t.Fatal("managed install present: no auto switch")
	}

	dir := t.TempDir()
	system := filepath.Join(dir, "opencode")
	writeFile(t, system, "#!/bin/sh\necho 1.0.0\n", 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"opencode_cli_source":"path"}`, 0o644)
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("got %q, want system %q", got, system)
	}
}

func TestCheckInstalledAndIsV2ReadTheVersion(t *testing.T) {
	rt := newRuntime(t)
	path := fakeManaged(t, rt, "echo 'opencode v2.3.0'\n")
	var status CLIStatus
	if err := call(t, rt, "check_opencode_cli_installed", nil, &status); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(status, CLIStatus{Installed: true, Version: strp("2.3.0"), Path: &path}) {
		t.Fatalf("got %+v", status)
	}
	if !IsV2(rt) {
		t.Fatal("2.3.0 is v2")
	}
	fakeManaged(t, rt, "echo 1.19.5\n")
	if IsV2(rt) {
		t.Fatal("1.19.5 is not v2")
	}
}

func TestCheckAuthReadsAuthList(t *testing.T) {
	rt := newRuntime(t)
	fakeManaged(t, rt, "echo 'acme  acme  stored'\n")
	var status AuthStatus
	if err := call(t, rt, "check_opencode_cli_auth", nil, &status); err != nil {
		t.Fatal(err)
	}
	if !status.Authenticated || status.Error != nil {
		t.Fatalf("got %+v", status)
	}
	fakeManaged(t, rt, "echo 'No authenticated integrations'\n")
	_ = call(t, rt, "check_opencode_cli_auth", nil, &status)
	if status.Authenticated || *status.Error != "No credentials configured. Run `opencode auth login`." {
		t.Fatalf("got %+v", status)
	}
	fakeManaged(t, rt, "exit 1\n")
	_ = call(t, rt, "check_opencode_cli_auth", nil, &status)
	if status.Authenticated || *status.Error != "Not authenticated" {
		t.Fatalf("got %+v", status)
	}
}

func TestListModelsFallsBackToCachedListing(t *testing.T) {
	rt := newRuntime(t)
	fakeManaged(t, rt, `[ "$2" = --refresh ] && { echo offline >&2; exit 1; }
echo opencode/gpt-5
`)
	var models []string
	if err := call(t, rt, "list_opencode_models", nil, &models); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(models, []string{"opencode/gpt-5"}) {
		t.Fatalf("got %v", models)
	}
	err := call(t, rt, "refresh_opencode_models", nil, &models)
	if err == nil || err.Error() != "OpenCode models command failed: offline" {
		t.Fatalf("got %v", err)
	}

	fakeManaged(t, rt, "echo down >&2\nexit 1\n")
	err = call(t, rt, "list_opencode_models", nil, &models)
	if want := "OpenCode models refresh failed: OpenCode models command failed: down; cached model listing failed: OpenCode models command failed: down"; err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

// fakeGitHub serves the releases API and downloads.
func fakeGitHub(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	oldAPI, oldDL := githubAPIBase, githubDownloadBase
	githubAPIBase, githubDownloadBase = srv.URL, srv.URL
	t.Cleanup(func() { githubAPIBase, githubDownloadBase = oldAPI, oldDL })
}

func TestAvailableVersionsFiltersCachesAndFallsBack(t *testing.T) {
	rt := newRuntime(t)
	fail := false
	fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.URL.Path != "/repos/anomalyco/opencode/releases" || r.URL.Query().Get("per_page") != "100" || r.Header.Get("User-Agent") != "jean-desktop" {
			t.Errorf("unexpected request %s", r.URL)
		}
		_, _ = w.Write([]byte(`[
			{"tag_name":"v2.4.0","published_at":"x","prerelease":false},
			{"tag_name":"v2.3.0","published_at":"2026-01-02T00:00:00Z","prerelease":true},
			{"tag_name":"process-daemon-v0.5.2","prerelease":false},
			{"tag_name":"v1.19.5","published_at":null,"prerelease":false}
		]`))
	})
	want := []ReleaseInfo{
		{Version: "2.3.0", TagName: "v2.3.0", PublishedAt: "2026-01-02T00:00:00Z", Prerelease: true},
		{Version: "1.19.5", TagName: "v1.19.5"},
	}
	var got []ReleaseInfo
	if err := call(t, rt, "get_available_opencode_versions", nil, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if v := latestVersion(context.Background(), rt); v != "1.19.5" {
		t.Fatalf("latest %q", v)
	}

	fail = true
	if err := call(t, rt, "get_available_opencode_versions", nil, &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("cache fallback got %+v, %v", got, err)
	}
	if err := os.Remove(filepath.Join(cliDir(rt), versionsCacheFile)); err != nil {
		t.Fatal(err)
	}
	if err := call(t, rt, "get_available_opencode_versions", nil, &got); err != nil || !reflect.DeepEqual(got, fallbackVersions()) {
		t.Fatalf("hardcoded fallback got %+v, %v", got, err)
	}
}

func TestVersionExistsChecksThePlatformAsset(t *testing.T) {
	asset, err := hostPlatformAsset()
	if err != nil {
		t.Skip(err)
	}
	rt := newRuntime(t)
	fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/anomalyco/opencode/releases/tags/v1.2.3":
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.3","prerelease":false,"assets":[{"name":"` + asset.name + `"}]}`))
		case "/repos/anomalyco/opencode/releases/tags/v1.2.4":
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.4","prerelease":false,"assets":[]}`))
		case "/repos/anomalyco/opencode/releases/tags/v5.0.0":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	})
	for version, want := range map[string]bool{"v1.2.3": true, " 1.2.4 ": false, "9.9.9": false, "": false} {
		var got bool
		if err := call(t, rt, "check_opencode_cli_version_exists", map[string]string{"version": version}, &got); err != nil || got != want {
			t.Errorf("%q: got %v, %v", version, got, err)
		}
	}
	err = call(t, rt, "check_opencode_cli_version_exists", map[string]string{"version": "5.0.0"}, nil)
	if err == nil || err.Error() != "GitHub API returned status: 500 Internal Server Error" {
		t.Fatalf("got %v", err)
	}
	if err := call(t, rt, "check_opencode_cli_version_exists", map[string]string{}, nil); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("got %v", err)
	}
}

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(content))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func zipArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func spool(t *testing.T, data []byte) *platform.TempFile {
	t.Helper()
	f, err := platform.SpoolToTemp(t.TempDir(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func extracted(t *testing.T, archive []byte, isZip bool, binaryName string) (string, error) {
	t.Helper()
	f, err := extractBinary(spool(t, archive), isZip, t.TempDir(), binaryName)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	return string(data), err
}

func TestExtractsTheNamedBinaryFromBothArchiveFormats(t *testing.T) {
	files := map[string]string{"README.md": "x", "dist/opencode": "BIN"}
	if got, err := extracted(t, tarGz(t, files), false, "opencode"); err != nil || got != "BIN" {
		t.Fatalf("tar.gz: %q, %v", got, err)
	}
	if got, err := extracted(t, zipArchive(t, files), true, "opencode"); err != nil || got != "BIN" {
		t.Fatalf("zip: %q, %v", got, err)
	}
	if _, err := extracted(t, zipArchive(t, files), true, "opencode.exe"); err == nil || err.Error() != "Could not find 'opencode.exe' binary in the zip archive" {
		t.Fatalf("got %v", err)
	}
	if _, err := extracted(t, []byte("junk"), false, "opencode"); err == nil {
		t.Fatal("junk archive must fail")
	}
}

func TestInstallDownloadsExtractsAndReportsProgress(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("archive fixture is the Linux tar.gz")
	}
	asset, err := hostPlatformAsset()
	if err != nil {
		t.Skip(err)
	}
	rt := newRuntime(t)
	archive := tarGz(t, map[string]string{"opencode": "#!/bin/sh\necho 1.19.5\n"})
	fakeGitHub(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/anomalyco/opencode/releases/download/v1.19.5/"+asset.name {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	})
	var mu sync.Mutex
	var stages []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		if event != "opencode-cli:install-progress" {
			return
		}
		var p InstallProgress
		_ = json.Unmarshal(payload, &p)
		mu.Lock()
		stages = append(stages, p.Stage)
		mu.Unlock()
	})
	defer unsubscribe()

	if err := call(t, rt, "install_opencode_cli", map[string]string{"version": "v1.19.5"}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(cliBinaryPath(rt))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("binary %v, %v", info, err)
	}
	mu.Lock()
	got := slices.Clone(stages)
	mu.Unlock()
	if want := []string{"starting", "downloading", "extracting", "verifying", "complete"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stages %v", got)
	}

	err = call(t, rt, "install_opencode_cli", map[string]string{"version": "2.4.0"}, nil)
	if err == nil || err.Error() != "OpenCode 2.4.0 is not supported yet. Install OpenCode 1.x or 2.3 or older." {
		t.Fatalf("got %v", err)
	}
	err = call(t, rt, "install_opencode_cli", map[string]string{"version": "1.0.0"}, nil)
	if err == nil || err.Error() != "Failed to download OpenCode CLI: HTTP 404 Not Found" {
		t.Fatalf("got %v", err)
	}
}

func TestUninstallRefusesWhileSessionsRunThenRemovesTheDirectory(t *testing.T) {
	rt := newRuntime(t)
	writeFile(t, cliBinaryPath(rt), "bin", 0o755)

	if _, ok := registry.TryAcquireSendClaim("opencode-uninstall-test"); !ok {
		t.Fatal("claim")
	}
	err := call(t, rt, "uninstall_opencode_cli", nil, nil)
	registry.ReleaseActiveSend("opencode-uninstall-test")
	if err == nil || err.Error() != "Cannot uninstall OpenCode CLI while 1 session is running. Please stop all active sessions first." {
		t.Fatalf("got %v", err)
	}
	if err := call(t, rt, "uninstall_opencode_cli", nil, nil); err != nil {
		t.Fatal(err)
	}
	if platform.Exists(cliDir(rt)) {
		t.Fatal("cli dir still exists")
	}
	if err := call(t, rt, "uninstall_opencode_cli", nil, nil); err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
}

func TestParsesOpenCodeMCPListOutput(t *testing.T) {
	servers := ParseMCPListOutput("\x1b[0m\n┌  MCP Servers\n│\n●  ✓ agent-browser \x1b[90mconnected\n│      \x1b[90m/bin/agent-browser mcp\n│\n●  ⚠ notion \x1b[90mneeds authentication\n│      \x1b[90mhttps://mcp.notion.com/mcp\n│\n●  ✗ broken \x1b[90mfailed\n    spawn ENOENT\n    missing-cmd\n│\n└  3 server(s)\n")
	if len(servers) != 3 {
		t.Fatalf("got %+v", servers)
	}
	if s := servers[0]; s.Name != "agent-browser" || s.Target != "/bin/agent-browser mcp" || *s.Status != mcp.Connected || s.Scope != "cli" {
		t.Fatalf("servers[0] = %+v", s)
	}
	if *servers[1].Status != mcp.NeedsAuthentication {
		t.Fatalf("servers[1] = %+v", servers[1])
	}
	if s := servers[2]; s.Target != "missing-cmd" || *s.Status != mcp.CouldNotConnect {
		t.Fatalf("servers[2] = %+v", s)
	}

	v2 := ParseMCPListOutput("✗ jean-test  failed: Method not found\n✓ docs  connected\n○ slow  pending\n")
	var names []string
	var statuses []mcp.HealthStatus
	for _, s := range v2 {
		names = append(names, s.Name)
		statuses = append(statuses, *s.Status)
	}
	if !reflect.DeepEqual(names, []string{"jean-test", "docs", "slow"}) ||
		!reflect.DeepEqual(statuses, []mcp.HealthStatus{mcp.CouldNotConnect, mcp.Connected, mcp.Unknown}) {
		t.Fatalf("got %v %v", names, statuses)
	}
}

type row struct {
	name     string
	disabled bool
}

func collect(t *testing.T, content string) []row {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.jsonc")
	writeFile(t, path, content, 0o644)
	var servers []mcp.ServerInfo
	collectFromConfig(path, "user", &servers, map[string]bool{})
	var rows []row
	for _, s := range servers {
		rows = append(rows, row{s.Name, s.Disabled})
	}
	return rows
}

func TestReadsOpenCodeV2ServersWithDisabledFlag(t *testing.T) {
	got := collect(t, `{
  // 2.x shape
  "mcp": {
    "timeout": { "connect": 5000 },
    "servers": {
      "on": { "type": "local", "command": ["/bin/cat"] },
      "off": { "type": "remote", "url": "https://x.test/mcp", "disabled": true }
    }
  }
}`)
	if want := []row{{"off", true}, {"on", false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestReadsMixedV1AndV2Entries(t *testing.T) {
	got := collect(t, `{
  "mcp": {
    "legacy": { "type": "local", "command": ["x"], "enabled": false },
    "servers": { "modern": { "type": "local", "command": ["y"] } },
    "timeout": { "connect": 1 }
  }
}`)
	if want := []row{{"modern", false}, {"legacy", true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestKeepsV1ServerLiterallyNamedServers(t *testing.T) {
	got := collect(t, `{ "mcp": { "servers": { "type": "local", "command": ["z"] } } }`)
	if want := []row{{"servers", false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestStripJSONCCommentsKeepsStrings(t *testing.T) {
	in := "{\"url\": \"https://a.test/*x*/\", // note\n \"q\": \"say \\\"//hi\\\"\" /* block */ }"
	want := "{\"url\": \"https://a.test/*x*/\", \n \"q\": \"say \\\"//hi\\\"\"  }"
	if got := stripJSONCComments(in); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestGetMCPServersPrefersProjectThenHomeThenGlobal(t *testing.T) {
	newRuntime(t)
	home, _ := os.UserHomeDir()
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "opencode.json"), `{"mcp": {"a": {"type": "local", "command": ["project"]}}}`, 0o644)
	writeFile(t, filepath.Join(project, "config.json"), `{"mcp": {"ignored": {"type": "local"}}}`, 0o644)
	writeFile(t, filepath.Join(home, "opencode.jsonc"), `{"mcp": {"a": {"type": "local", "command": ["home"]}, "b": {"type": "remote", "url": "https://x?a=1&b=2"}}}`, 0o644)
	writeFile(t, filepath.Join(home, ".config", "opencode", "config.json"), `{"mcp": {"b": {"type": "local"}, "c": {"enabled": true, "type": "local"}}}`, 0o644)

	var got []string
	for _, s := range GetMCPServers(project) {
		got = append(got, s.Name+"|"+s.Scope+"|"+string(s.Config))
	}
	want := []string{
		`a|project|{"command":["project"],"type":"local"}`,
		`b|user|{"type":"remote","url":"https://x?a=1&b=2"}`,
		`c|user|{"enabled":true,"type":"local"}`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}
