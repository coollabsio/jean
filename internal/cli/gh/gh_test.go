package gh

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
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// isolate gives the test its own data dir, HOME, and a PATH that holds only
// `which` plus binDir, so no real gh/glab install or home dir is touched.
func isolate(t *testing.T) (rt *core.Runtime, binDir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell-script fake CLIs")
	}
	which, err := exec.LookPath("which")
	if err != nil {
		t.Skip("which not available")
	}
	binDir = t.TempDir()
	if err := os.Symlink(which, filepath.Join(binDir, "which")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("SHELL", filepath.Join(binDir, "no-shell"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	rt, err = core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt, binDir
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writePrefs(t *testing.T, rt *core.Runtime, json string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}
}

func dispatch(t *testing.T, rt *core.Runtime, name, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, name, json.RawMessage(args))
	return string(out), err
}

func TestStripGitHubDiscoverySection(t *testing.T) {
	input := "## Core Principles\n- Keep it simple\n\n## GitHub Issue and Discussion Discovery\n- Search issues after changes\n- Include links in the recap\n\n## Jean Worktree Policy\n- Do not create worktrees manually"
	stripped := StripGitHubDiscoverySection(input)
	want := "## Core Principles\n- Keep it simple\n\n## Jean Worktree Policy\n- Do not create worktrees manually"
	if stripped != want {
		t.Fatalf("middle block: got %q", stripped)
	}

	absent := "## Core Principles\n- Keep it simple"
	if got := StripGitHubDiscoverySection(absent); got != absent {
		t.Fatalf("absent: got %q", got)
	}

	trailing := "## Core Principles\n- Keep it simple\n\n## GitHub Issue and Discussion Discovery\n- Search issues after changes\n"
	if got := StripGitHubDiscoverySection(trailing); got != "## Core Principles\n- Keep it simple" {
		t.Fatalf("trailing: got %q", got)
	}
}

func TestResolveBinaryFollowsSourcePreference(t *testing.T) {
	rt, binDir := isolate(t)
	managed := filepath.Join(rt.DataDir, "gh-cli", "gh")

	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("default: got %q, want %q", got, managed)
	}
	if _, ok := ResolveAvailableBinary(rt); ok {
		t.Fatal("managed gh is not installed yet")
	}

	writePrefs(t, rt, `{"gh_cli_source":"path"}`)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("path source with no gh on PATH falls back to managed: got %q", got)
	}

	system := filepath.Join(binDir, "gh")
	writeScript(t, system, "exit 0\n")
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("path source: got %q, want %q", got, system)
	}
	if got, ok := ResolveAvailableBinary(rt); !ok || got != system {
		t.Fatalf("available: got %q %v", got, ok)
	}

	writePrefs(t, rt, `{"gh_cli_source":"jean"}`)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("jean source ignores PATH: got %q", got)
	}
}

func TestAppendSystemPrompt(t *testing.T) {
	rt, _ := isolate(t)
	parts := []string{"intro", "## Rules\n- a\n\n## GitHub Issue and Discussion Discovery\n- search\n\n## Next\n- b"}
	AppendSystemPrompt(rt, &parts)
	if len(parts) != 5 {
		t.Fatalf("got %d parts: %q", len(parts), parts)
	}
	if strings.Contains(parts[1], "Discovery") || !strings.Contains(parts[1], "## Next") {
		t.Fatalf("discovery section not stripped: %q", parts[1])
	}
	if parts[2] != UnavailableInstruction {
		t.Fatalf("gh note: %q", parts[2])
	}
	if !strings.Contains(parts[3], "Do NOT run `glab`") {
		t.Fatalf("glab note: %q", parts[3])
	}
	if !strings.Contains(parts[4], "Do NOT run `tea`") {
		t.Fatalf("tea note: %q", parts[4])
	}

	managed := ManagedBinaryPath(rt)
	writeScript(t, managed, "exit 0\n")
	parts = nil
	AppendSystemPrompt(rt, &parts)
	if !strings.Contains(parts[0], "use the full path to the embedded binary: "+managed) ||
		!strings.Contains(parts[0], "Do NOT use bare `gh`") {
		t.Fatalf("gh path instruction: %q", parts[0])
	}
}

func TestCheckInstalledAndAuth(t *testing.T) {
	rt, _ := isolate(t)
	out, err := dispatch(t, rt, "check_gh_cli_installed", `{}`)
	if err != nil || out != `{"installed":false,"version":null,"path":null}` {
		t.Fatalf("missing: %s %v", out, err)
	}
	out, err = dispatch(t, rt, "check_gh_cli_auth", `{}`)
	if err != nil || out != `{"authenticated":false,"error":"GitHub CLI not installed"}` {
		t.Fatalf("auth missing: %s %v", out, err)
	}

	managed := ManagedBinaryPath(rt)
	writeScript(t, managed, `case "$1" in
--version) echo "gh version 2.40.0 (2024-01-15)" ;;
auth) echo "You are not logged into any GitHub hosts." >&2; exit 1 ;;
esac
`)
	status := CheckInstalled(rt)
	if !status.Installed || *status.Version != "2.40.0" || *status.Path != managed {
		t.Fatalf("installed: %+v", status)
	}
	auth, err := CheckAuth(rt)
	if err != nil || auth.Authenticated || *auth.Error != "You are not logged into any GitHub hosts." {
		t.Fatalf("auth failure: %+v %v", auth, err)
	}

	writeScript(t, managed, "exit 0\n")
	auth, err = CheckAuth(rt)
	if err != nil || !auth.Authenticated || auth.Error != nil {
		t.Fatalf("auth ok: %+v %v", auth, err)
	}
}

func TestDetectInPathSkipsManagedBinary(t *testing.T) {
	rt, binDir := isolate(t)
	if d := DetectInPath(rt); d.Found {
		t.Fatalf("nothing on PATH: %+v", d)
	}

	system := filepath.Join(binDir, "gh")
	writeScript(t, system, `echo "gh version 2.50.0 (2024-05-01)"`+"\n")
	d := DetectInPath(rt)
	if !d.Found || *d.Path != system || *d.Version != "2.50.0" || d.PackageManager != nil {
		t.Fatalf("system gh: %+v", d)
	}

	os.Remove(system)
	writeScript(t, ManagedBinaryPath(rt), "exit 0\n")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+CLIDir(rt))
	if d := DetectInPath(rt); d.Found {
		t.Fatalf("managed gh must be skipped: %+v", d)
	}
}

func TestVersionsFallBackToCacheThenConstant(t *testing.T) {
	rt, _ := isolate(t)
	t.Setenv("GH_TOKEN", "test-token")
	var mu sync.Mutex
	fail := false
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth = r.Header.Get("Authorization")
		if fail {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/releases":
			var releases []map[string]any
			for i := 9; i >= 1; i-- {
				assets := []any{map[string]string{"name": "a", "browser_download_url": "u"}}
				if i == 8 {
					assets = []any{}
				}
				releases = append(releases, map[string]any{
					"tag_name": "v2." + string(rune('0'+i)) + ".0", "published_at": "2026-01-0" + string(rune('0'+i)),
					"prerelease": i == 9, "assets": assets,
				})
			}
			json.NewEncoder(w).Encode(releases)
		case "/releases/tags/v2.9.0":
			w.Write([]byte(`{"tag_name":"v2.9.0","published_at":"","prerelease":false,"assets":[{}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := releasesAPI
	releasesAPI = srv.URL + "/releases"
	t.Cleanup(func() { releasesAPI = old })

	ctx := context.Background()
	versions := AvailableVersions(ctx, rt)
	got := []string{}
	for _, v := range versions {
		got = append(got, v.Version)
	}
	if strings.Join(got, ",") != "2.9.0,2.7.0,2.6.0,2.5.0,2.4.0" || !versions[0].Prerelease || versions[1].TagName != "v2.7.0" {
		t.Fatalf("versions: %+v", versions)
	}
	if auth != "Bearer test-token" {
		t.Fatalf("authorization header: %q", auth)
	}
	if _, err := os.Stat(filepath.Join(rt.DataDir, "gh-cli", "gh-versions-cache.json")); err != nil {
		t.Fatalf("cache not written: %v", err)
	}

	if ok, err := VersionExists(ctx, rt, " v2.9.0 "); !ok || err != nil {
		t.Fatalf("exists: %v %v", ok, err)
	}
	if ok, err := VersionExists(ctx, rt, "1.0.0"); ok || err != nil {
		t.Fatalf("404: %v %v", ok, err)
	}
	if ok, err := VersionExists(ctx, rt, "  "); ok || err != nil {
		t.Fatalf("blank: %v %v", ok, err)
	}
	if _, err := dispatch(t, rt, "check_gh_cli_version_exists", `{}`); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("missing version: %v", err)
	}

	mu.Lock()
	fail = true
	mu.Unlock()
	if _, err := VersionExists(ctx, rt, "2.9.0"); err == nil || err.Error() != "GitHub API returned status: 403 Forbidden" {
		t.Fatalf("status error: %v", err)
	}
	cached := AvailableVersions(ctx, rt)
	if len(cached) != 5 || cached[0].Version != "2.9.0" {
		t.Fatalf("cache fallback: %+v", cached)
	}
	if latestVersion(ctx, rt) != "2.7.0" {
		t.Fatalf("latest from cache skips prereleases: %q", latestVersion(ctx, rt))
	}

	os.RemoveAll(CLIDir(rt))
	fallback := AvailableVersions(ctx, rt)
	if len(fallback) != 1 || fallback[0].Version != fallbackVersion || fallback[0].TagName != "v"+fallbackVersion {
		t.Fatalf("constant fallback: %+v", fallback)
	}
}

func ghArchive(t *testing.T, ext, binary, script string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if ext == "zip" {
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("gh_9.9.9/LICENSE")
		w.Write([]byte("license"))
		w, _ = zw.Create("gh_9.9.9/bin/" + binary)
		w.Write([]byte(script))
		zw.Close()
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{{"gh_9.9.9/LICENSE", "license"}, {"gh_9.9.9/bin/" + binary, script}} {
		tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(f.body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestInstallAndUninstall(t *testing.T) {
	rt, _ := isolate(t)
	plat, ext, err := hostPlatform()
	if err != nil {
		t.Skip(err)
	}
	script := "#!/bin/sh\necho 'gh version 9.9.9 (2026-01-01)'\n"
	archive := ghArchive(t, ext, "gh", script)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			w.Write([]byte(`{"tag_name":"v9.9.9","published_at":"","prerelease":false,"assets":[]}`))
		case "/download/v9.9.9/gh_9.9.9_" + plat + "." + ext:
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldAPI, oldDownload := releasesAPI, downloadBase
	releasesAPI, downloadBase = srv.URL+"/releases", srv.URL+"/download"
	t.Cleanup(func() { releasesAPI, downloadBase = oldAPI, oldDownload })

	var stages []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		var p InstallProgress
		if event == "gh-cli:install-progress" && json.Unmarshal(payload, &p) == nil {
			stages = append(stages, p.Stage)
		}
	})
	defer unsubscribe()

	claim, _ := registry.TryAcquireSendClaim("gh-install-test-session")
	_, err = dispatch(t, rt, "install_gh_cli", `{}`)
	claim.Release()
	if err == nil || err.Error() != "Cannot install GitHub CLI while 1 session is running. Please stop all active sessions first." {
		t.Fatalf("running session guard: %v", err)
	}

	if out, err := dispatch(t, rt, "install_gh_cli", `{"version":null}`); err != nil || out != "null" {
		t.Fatalf("install: %s %v", out, err)
	}
	if got := strings.Join(stages, ","); got != "starting,downloading,extracting,installing,verifying,complete" {
		t.Fatalf("stages: %s", got)
	}
	if left, _ := filepath.Glob(filepath.Join(CLIDir(rt), ".jean-download-*")); len(left) != 0 {
		t.Fatalf("download temp files left behind: %v", left)
	}
	status := CheckInstalled(rt)
	if !status.Installed || *status.Version != "9.9.9" || *status.Path != filepath.Join(rt.DataDir, "gh-cli", "gh") {
		t.Fatalf("status after install: %+v", status)
	}
	if err := Install(context.Background(), rt, strPtr("1.0.0")); err == nil ||
		err.Error() != "Failed to download GitHub CLI: HTTP 404 Not Found" {
		t.Fatalf("missing version: %v", err)
	}

	for range 2 {
		if out, err := dispatch(t, rt, "uninstall_gh_cli", `{}`); err != nil || out != "null" {
			t.Fatalf("uninstall: %s %v", out, err)
		}
	}
	if CheckInstalled(rt).Installed {
		t.Fatal("still installed after uninstall")
	}
}

func TestExtractBinaryFromArchives(t *testing.T) {
	extract := func(archive []byte, ext, plat string) (string, error) {
		dir := t.TempDir()
		f, err := platform.SpoolToTemp(dir, bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		binary, err := extractBinary(f, ext, plat, dir)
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
	zipped := ghArchive(t, "zip", "gh.exe", "exe")
	if data, err := extract(zipped, "zip", "windows_amd64"); err != nil || data != "exe" {
		t.Fatalf("zip: %q %v", data, err)
	}
	if _, err := extract(zipped, "zip", "macOS_arm64"); err == nil || err.Error() != "Binary 'gh' not found inside gh zip archive" {
		t.Fatalf("zip missing: %v", err)
	}
	if data, err := extract(ghArchive(t, "tar.gz", "gh", "bin"), "tar.gz", "linux_amd64"); err != nil || data != "bin" {
		t.Fatalf("tar: %q %v", data, err)
	}
	if _, err := extract(ghArchive(t, "tar.gz", "other", "x"), "tar.gz", "linux_amd64"); err == nil ||
		err.Error() != "Binary 'gh' not found inside gh tar.gz archive" {
		t.Fatalf("tar missing: %v", err)
	}
}

func TestResolveGitHubAPIToken(t *testing.T) {
	rt, binDir := isolate(t)
	if _, ok := ResolveGitHubAPIToken(rt); ok {
		t.Fatal("no token source")
	}
	writeScript(t, filepath.Join(binDir, "gh"), "echo path-token\n")
	if tok, ok := ResolveGitHubAPIToken(rt); !ok || tok != "path-token" {
		t.Fatalf("PATH gh: %q", tok)
	}
	writeScript(t, ManagedBinaryPath(rt), "echo managed-token\n")
	if tok, _ := ResolveGitHubAPIToken(rt); tok != "managed-token" {
		t.Fatalf("managed gh wins: %q", tok)
	}
	t.Setenv("GITHUB_TOKEN", " env-token ")
	if tok, _ := ResolveGitHubAPIToken(rt); tok != "env-token" {
		t.Fatalf("env wins: %q", tok)
	}
}

func TestRegistersEveryDispatchArm(t *testing.T) {
	for _, name := range []string{"check_gh_cli_installed", "detect_gh_in_path", "check_gh_cli_auth",
		"get_available_gh_versions", "check_gh_cli_version_exists", "install_gh_cli", "uninstall_gh_cli"} {
		if !slices.Contains(core.Commands(), name) {
			t.Errorf("%s not registered", name)
		}
	}
}
