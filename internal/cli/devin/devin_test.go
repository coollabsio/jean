package devin

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func TestNullIdentityIsNotAuthenticated(t *testing.T) {
	if parseAuthStatus(`{"user":null,"email":null}`).Authenticated {
		t.Fatal("null identity read as authenticated")
	}
	if parseAuthStatus("Not signed in").Authenticated {
		t.Fatal("Not signed in read as authenticated")
	}
}

func TestParsesAuthStatusJSONAndText(t *testing.T) {
	authed := parseAuthStatus(`{"authenticated":true,"email":"dev@example.com"}`)
	if !authed.Authenticated || authed.Error != nil {
		t.Fatalf("got %+v", authed)
	}
	missing := parseAuthStatus("Not authenticated. Run devin auth login.")
	if missing.Authenticated || missing.Error == nil || *missing.Error != "Not authenticated. Run devin auth login." {
		t.Fatalf("got %+v", missing)
	}
	byEmail := parseAuthStatus(`{"email":"dev@example.com"}`)
	if !byEmail.Authenticated {
		t.Fatal("email identity should authenticate")
	}
	withError := parseAuthStatus(`{"loggedIn":false,"message":"session expired"}`)
	if withError.Authenticated || withError.Error == nil || *withError.Error != "session expired" {
		t.Fatalf("got %+v", withError)
	}
}

func TestFailedAuthCommandIsNotAuthenticated(t *testing.T) {
	status := authStatusFromOutput(&cmdOutput{stdout: []byte("Authenticated"), success: false})
	if status.Authenticated || status.Error == nil || *status.Error != "Not authenticated. Run `devin auth login`." {
		t.Fatalf("got %+v", status)
	}
	status = authStatusFromOutput(&cmdOutput{stderr: []byte(" token expired \n"), success: false})
	if status.Error == nil || *status.Error != "token expired" {
		t.Fatalf("got %+v", status)
	}
}

func TestCommandTimeoutKillsChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell")
	}
	start := time.Now()
	out, err := runWithTimeout(exec.Command("sh", "-c", "exec sleep 10"), 100*time.Millisecond)
	if err != nil || out != nil {
		t.Fatalf("want timeout, got %v %v", out, err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("timeout did not kill the child")
	}
}

func TestCommandDrainsLargeOutputWithoutDeadlock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell")
	}
	out, err := runWithTimeout(exec.Command("sh", "-c", "head -c 131072 /dev/zero; printf warning >&2"), 3*time.Second)
	if err != nil || out == nil {
		t.Fatalf("command did not complete: %v", err)
	}
	if !out.success || len(out.stdout) != 131072 || string(out.stderr) != "warning" {
		t.Fatalf("got success=%v stdout=%d stderr=%q", out.success, len(out.stdout), out.stderr)
	}
}

func TestParsesDevinVersionFromCLIOutput(t *testing.T) {
	for input, want := range map[string]string{"devin 1.2.3\n": "1.2.3", "v0.9.0\n": "0.9.0"} {
		got := parseVersion([]byte(input))
		if got == nil || *got != want {
			t.Fatalf("parseVersion(%q) = %v, want %s", input, got, want)
		}
	}
	if got := parseVersion([]byte("devin version\n")); got != nil {
		t.Fatalf("version word without digits gave %q", *got)
	}
}

func TestParsesModelFamilyVariantsByModelUID(t *testing.T) {
	models, err := parseModelsJSON(`{
		"families": [{
			"family_label": "SWE-2", "family_uid": "swe-2", "slug": "swe-2",
			"variants": [
				{"model_uid": "swe-2-medium", "label": "SWE-2 Medium"},
				{"model_uid": "swe-2-high", "label": "SWE-2 High"}
			]
		}]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []ModelInfo{{ID: "swe-2-high", Label: "SWE-2 High"}, {ID: "swe-2-medium", Label: "SWE-2 Medium"}}
	if !reflect.DeepEqual(models, want) {
		t.Fatalf("got %+v", models)
	}
	empty, _ := parseModelsJSON(`{"families":[]}`)
	if len(empty) != 0 {
		t.Fatalf("got %+v", empty)
	}
	if out, _ := json.Marshal(empty); string(out) != "[]" {
		t.Fatalf("empty list encodes as %s", out)
	}
}

func TestParsesModelsListJSONArrayAndObjectWrappers(t *testing.T) {
	models, err := parseModelsJSON(`[{"id":"devin-1","name":"Devin 1"},{"model":"devin-2","displayName":"Devin 2"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "devin-1" || models[1].ID != "devin-2" || models[1].Label != "Devin 2" {
		t.Fatalf("got %+v", models)
	}
	wrapped, err := parseModelsJSON(`{"models":{"devin-3":{"label":"Devin 3"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if wrapped[0].ID != "devin-3" || wrapped[0].Label != "Devin 3" {
		t.Fatalf("got %+v", wrapped)
	}
	if _, err := parseModelsJSON("nope"); err == nil || !strings.HasPrefix(err.Error(), "Failed to parse Devin model list: ") {
		t.Fatalf("got %v", err)
	}
}

func TestSelectsManifestTargetForPlatformAndArch(t *testing.T) {
	targets, err := parseManifestTargets(`{"versions":[{"version":"1.2.3","targets":[{"platform":"darwin","arch":"arm64","url":"https://static.devin.ai/devin-aarch64-apple-darwin.tar.gz"},{"platform":"linux","arch":"x64","url":"https://static.devin.ai/devin-x86_64-linux.tar.gz"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	target, ok := selectManifestTarget(targets, "darwin", "arm64")
	if !ok || target.version != "1.2.3" || target.url != "https://static.devin.ai/devin-aarch64-apple-darwin.tar.gz" {
		t.Fatalf("got %+v", target)
	}
	if linux, ok := selectManifestTarget(targets, "linux", "x86_64"); !ok || linux.arch != "x64" {
		t.Fatalf("x86_64 should select x64, got %+v", linux)
	}
}

func TestParsesCurrentStaticDevinManifestShape(t *testing.T) {
	targets, err := parseManifestTargets(`{"version":"3000.2.17","platforms":{"aarch64-apple-darwin":{"url":"https://static.devin.ai/cli/3000.2.17/devin-3000.2.17-aarch64-apple-darwin.tar.gz","sha256":"abc"},"x86_64-unknown-linux":{"url":"https://static.devin.ai/cli/3000.2.17/devin-3000.2.17-x86_64-unknown-linux.tar.gz","sha256":"def"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	target, ok := selectManifestTarget(targets, "darwin", "arm64")
	if !ok || target.version != "3000.2.17" || target.platform != "darwin" || target.arch != "arm64" || *target.sha256 != "abc" {
		t.Fatalf("got %+v", target)
	}
	if linux, ok := selectManifestTarget(targets, "linux", "x64"); !ok || *linux.sha256 != "def" {
		t.Fatalf("got %+v", linux)
	}
	if _, ok := selectManifestTarget(targets, "windows", "arm64"); ok {
		t.Fatal("windows arm64 should not match")
	}
}

func TestMapsOfficialPlatformsAndRejectsUnsupportedHosts(t *testing.T) {
	cases := []struct{ os, arch, platform, normalized, binary string }{
		{"macos", "aarch64", "darwin", "arm64", "devin"},
		{"linux", "x86_64", "linux", "x64", "devin"},
		{"windows", "aarch64", "windows", "arm64", "devin.exe"},
		{rustOS("darwin"), "amd64", "darwin", "x64", "devin"},
	}
	for _, c := range cases {
		got, err := platformArchForOS(c.os, c.arch)
		if err != nil || got.platform != c.platform || got.arch != c.normalized || got.binaryName != c.binary {
			t.Fatalf("%s/%s: got %+v, %v", c.os, c.arch, got, err)
		}
	}
	if _, err := platformArchForOS("freebsd", "x86_64"); err == nil || !strings.Contains(err.Error(), "does not publish") {
		t.Fatalf("got %v", err)
	}
	if _, err := platformArchForOS("linux", "i686"); err == nil || !strings.Contains(err.Error(), "x64 and arm64") {
		t.Fatalf("got %v", err)
	}
}

func TestVersionedManifestURLUsesStaticDevinPath(t *testing.T) {
	for input, want := range map[string]string{
		"v3000.11.92": "https://static.devin.ai/cli/3000.11.92/manifest.json",
		"latest":      "https://static.devin.ai/cli/current/manifest.json",
		"":            "https://static.devin.ai/cli/current/manifest.json",
	} {
		if got := manifestURLForVersion(input); got != want {
			t.Fatalf("manifestURLForVersion(%q) = %s", input, got)
		}
	}
}

func TestReleasesSortNewestFirstAndDedupe(t *testing.T) {
	manifest := `{"versions":[
		{"version":"1.2.0","targets":[{"platform":"linux","arch":"x64","url":"a.tar.gz"}]},
		{"version":"1.10.0","publishedAt":"2026-01-01","targets":[{"platform":"linux","arch":"x64","url":"b.tar.gz"},{"platform":"linux","arch":"x64","url":"c.tar.gz"}]},
		{"version":"1.3.0-beta","targets":[{"platform":"darwin","arch":"x64","url":"d.tar.gz"}]}
	]}`
	releases, err := releasesForTarget(manifest, installTarget{platform: "linux", arch: "x64"})
	if err != nil {
		t.Fatal(err)
	}
	if len(releases) != 2 || releases[0].Version != "1.10.0" || *releases[0].URL != "b.tar.gz" || releases[1].Version != "1.2.0" {
		t.Fatalf("got %+v", releases)
	}
	data, _ := json.Marshal(releases[0])
	if string(data) != `{"version":"1.10.0","tagName":"1.10.0","publishedAt":"2026-01-01","prerelease":false,"url":"b.tar.gz"}` {
		t.Fatalf("release JSON %s", data)
	}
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

func extracted(t *testing.T, archive []byte, url, binaryName string) (string, error) {
	t.Helper()
	f, err := extractDevinBinary(spool(t, archive), url, t.TempDir(), binaryName)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	return string(data), err
}

func TestRejectsChecksumMismatch(t *testing.T) {
	actual := spool(t, []byte("devin")).SHA256
	if err := verifySHA256(actual, "deadbeef"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("got %v", err)
	}
	sum := sha256.Sum256([]byte("devin"))
	expected := hex.EncodeToString(sum[:])
	if err := verifySHA256(actual, expected); err != nil {
		t.Fatal(err)
	}
	if err := verifySHA256(actual, " "+strings.ToUpper(expected)+"\n"); err != nil {
		t.Fatal(err)
	}
}

func TestExtractsBinDevinFromTarGzAndZip(t *testing.T) {
	const tarURL, zipURL = "https://static.devin.ai/devin.tar.gz", "https://static.devin.ai/devin.zip"
	tarGz := sampleTarGz(t, map[string]string{"devin": "loose", "bin/devin": "unix-devin"})
	if got, err := extracted(t, tarGz, tarURL, "devin"); err != nil || got != "unix-devin" {
		t.Fatalf("got %q, %v", got, err)
	}
	zipped := sampleZip(t, [][2]string{{"share/devin/docs/readme", "docs"}, {"devin.exe", "loose"}, {"bin/devin.exe", "win-devin"}})
	if got, err := extracted(t, zipped, zipURL, "devin.exe"); err != nil || got != "win-devin" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := extracted(t, []byte("nope"), "https://example.com/devin.bin", "devin"); err == nil {
		t.Fatal("unknown archive format accepted")
	}
	if _, err := extracted(t, tarGz, tarURL, "other"); err == nil || err.Error() != "Could not find bin/other in the Devin tar.gz archive" {
		t.Fatalf("got %v", err)
	}
	if _, err := extracted(t, []byte("junk"), tarURL, "devin"); err == nil {
		t.Fatal("junk archive must fail")
	}
}

func TestLocalDisabledOverrideWinsAndLegacyServersAreRetained(t *testing.T) {
	temp := t.TempDir()
	project := filepath.Join(temp, "project")
	user := filepath.Join(temp, "user")
	mustWrite(t, filepath.Join(project, ".devin/mcp_config.local.json"), `{"mcpServers":{"devin":{"url":"https://mcp.devin.ai/mcp","disabled":true}}}`)
	mustWrite(t, filepath.Join(project, ".devin/mcp_config.json"), `{"mcpServers":{"devin":{"url":"https://wrong.example"}}}`)
	mustWrite(t, filepath.Join(user, "config.json"), `{"mcpServers":{"deepwiki":{"url":"https://mcp.deepwiki.com/mcp"},"invalid":null}}`)
	servers := discoverMCP(project, user)
	if len(servers) != 2 {
		t.Fatalf("got %+v", servers)
	}
	if servers[0].Name != "devin" || !servers[0].Disabled || servers[0].Scope != "local" || string(servers[0].Config) != `{"disabled":true,"url":"https://mcp.devin.ai/mcp"}` {
		t.Fatalf("got %+v (config %s)", servers[0], servers[0].Config)
	}
	if servers[1].Name != "deepwiki" || servers[1].Backend != "devin" {
		t.Fatalf("got %+v", servers[1])
	}
}

func TestDedicatedConfigWinsOverLegacyConfig(t *testing.T) {
	temp := t.TempDir()
	mustWrite(t, filepath.Join(temp, "mcp_config.json"), `{"mcpServers":{"wiki":{"url":"https://current.example"}}}`)
	mustWrite(t, filepath.Join(temp, "config.json"), `{"mcpServers":{"wiki":{"url":"https://legacy.example"}}}`)
	servers := discoverMCP("", temp)
	if len(servers) != 1 || string(servers[0].Config) != `{"url":"https://current.example"}` {
		t.Fatalf("got %+v", servers)
	}
	if got := discoverMCP("", ""); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestResolveBinaryFollowsSourcePreference(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix PATH layout")
	}
	pathDir := t.TempDir()
	system := writeScript(t, filepath.Join(pathDir, "devin"), "echo devin 9.9.9")
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	rt := newRuntime(t)

	// No managed install: the PATH binary wins for every source.
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("missing source, no managed: %s", got)
	}
	managed := writeScript(t, BinaryPath(rt), "echo devin 1.0.0")
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("missing source prefers managed install, got %s", got)
	}
	mustWrite(t, filepath.Join(rt.DataDir, "preferences.json"), `{"devin_cli_source":"path"}`)
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("path source prefers system, got %s", got)
	}
	mustWrite(t, filepath.Join(rt.DataDir, "preferences.json"), `{"devin_cli_source":"jean"}`)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("jean source prefers managed, got %s", got)
	}
}

func TestCommandsThroughDispatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell scripts")
	}
	t.Setenv("PATH", t.TempDir())
	rt := newRuntime(t)
	ctx := context.Background()

	assertDispatch(t, rt, "check_devin_cli_installed", `{}`, `{"installed":false,"version":null,"path":null}`)
	assertDispatch(t, rt, "check_devin_cli_auth", `{}`, `{"authenticated":false,"error":"Devin CLI not installed","timedOut":false}`)
	assertDispatch(t, rt, "list_devin_models", `{}`, `[]`)
	assertDispatch(t, rt, "detect_devin_in_path", `{}`, `{"found":false,"path":null,"version":null,"packageManager":null}`)
	binPath, _ := json.Marshal(BinaryPath(rt))
	assertDispatch(t, rt, "get_devin_cli_binary_path", `{}`, string(binPath))
	if _, err := core.Dispatch(ctx, rt, "check_devin_cli_version_exists", json.RawMessage(`{}`)); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("got %v", err)
	}

	writeScript(t, BinaryPath(rt), `case "$1" in
--version) echo "devin 3000.2.17";;
auth) echo '{"authenticated":true,"email":"dev@example.com"}';;
models) echo '[{"id":"b","label":"Beta"},{"id":"a","label":"Alpha"}]';;
esac`)
	path, _ := json.Marshal(BinaryPath(rt))
	assertDispatch(t, rt, "check_devin_cli_installed", `{}`, `{"installed":true,"version":"3000.2.17","path":`+string(path)+`}`)
	assertDispatch(t, rt, "check_devin_cli_auth", `{}`, `{"authenticated":true,"error":null,"timedOut":false}`)
	assertDispatch(t, rt, "list_devin_models", `{}`, `[{"id":"a","label":"Alpha"},{"id":"b","label":"Beta"}]`)
	if !IsCLIAuthenticated(rt) {
		t.Fatal("IsCLIAuthenticated should be true")
	}
	assertDispatch(t, rt, "uninstall_devin_cli", `{}`, `null`)
	if _, err := os.Stat(CLIDir(rt)); !os.IsNotExist(err) {
		t.Fatalf("uninstall left %s: %v", CLIDir(rt), err)
	}
}

func TestInstallDownloadsVerifiesAndInstalls(t *testing.T) {
	if runtime.GOOS == "windows" || platform.GetWSLConfig().Enabled {
		t.Skip("unix install")
	}
	target, err := devinInstallTarget()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("HOME", t.TempDir()) // EnsureManagedCLILink writes ~/.local/bin/devin
	t.Setenv("PATH", t.TempDir())
	archive := sampleTarGz(t, map[string]string{
		"devin/share/devin": "not this one",
		"devin/bin/devin":   "#!/bin/sh\necho devin 3000.2.17\n",
	})
	sum := sha256.Sum256(archive)
	triple := map[string]string{"darwin": "apple-darwin", "linux": "unknown-linux", "windows": "pc-windows"}[target.platform]
	arch := map[string]string{"x64": "x86_64", "arm64": "aarch64"}[target.arch]

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cli/current/manifest.json":
			fmt.Fprintf(w, `{"version":"3000.2.17","platforms":{"%s-%s":{"url":"%s/devin.tar.gz","sha256":"%s"}}}`, arch, triple, server.URL, hex.EncodeToString(sum[:]))
		case "/devin.tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	saved := manifestBaseURL
	manifestBaseURL = server.URL + "/cli"
	defer func() { manifestBaseURL = saved }()

	rt := newRuntime(t)
	var mu sync.Mutex
	var stages []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		if event != "devin-cli:install-progress" {
			return
		}
		var p installProgress
		_ = json.Unmarshal(payload, &p)
		mu.Lock()
		stages = append(stages, fmt.Sprintf("%s:%d", p.Stage, p.Percent))
		mu.Unlock()
	})
	defer unsubscribe()

	if _, err := core.Dispatch(context.Background(), rt, "install_devin_cli", json.RawMessage(`{"version":null}`)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := strings.Join(stages, " ")
	mu.Unlock()
	if want := "starting:5 downloading:15 downloading:30 extracting:70 verifying:90 complete:100"; got != want {
		t.Fatalf("progress %q, want %q", got, want)
	}
	if status := checkInstalled(rt); !status.Installed || *status.Version != "3000.2.17" || *status.Path != BinaryPath(rt) {
		t.Fatalf("got %+v", status)
	}
	versions, err := availableVersions(context.Background())
	if err != nil || len(versions) != 1 || versions[0].Version != "3000.2.17" {
		t.Fatalf("got %+v, %v", versions, err)
	}
	for input, want := range map[string]bool{"3000.2.17": false, "latest": true, "  ": false} {
		if ok, err := versionExists(context.Background(), input); err != nil || ok != want {
			t.Fatalf("versionExists(%q) = %v, %v", input, ok, err)
		}
	}
	if err := install(context.Background(), rt, "9.9.9"); err == nil || !strings.Contains(err.Error(), "Devin CLI release was not found at") {
		t.Fatalf("got %v", err)
	}
}

func assertDispatch(t *testing.T, rt *core.Runtime, name, args, want string) {
	t.Helper()
	got, err := core.Dispatch(context.Background(), rt, name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if string(got) != want {
		t.Fatalf("%s:\n got %s\nwant %s", name, got, want)
	}
}

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func writeScript(t *testing.T, path, body string) string {
	t.Helper()
	mustWrite(t, path, "#!/bin/sh\n"+body+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustWrite(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sampleTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range sortedKeys(files) {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func sampleZip(t *testing.T, files [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(f[1]))
	}
	_ = zw.Close()
	return buf.Bytes()
}
