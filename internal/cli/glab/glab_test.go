package glab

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
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// isolate gives the test its own data dir, HOME, and a PATH that holds only
// `which` plus binDir, so no real glab install or home dir is touched.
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

func dispatch(t *testing.T, rt *core.Runtime, name, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, name, json.RawMessage(args))
	return string(out), err
}

func TestResolveBinaryFollowsSourcePreference(t *testing.T) {
	rt, binDir := isolate(t)
	managed := filepath.Join(rt.DataDir, "glab-cli", "glab")
	prefs := filepath.Join(rt.DataDir, "preferences.json")

	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("default: got %q", got)
	}
	os.WriteFile(prefs, []byte(`{"glab_cli_source":"path"}`), 0o644)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("nothing on PATH falls back to managed: got %q", got)
	}
	system := filepath.Join(binDir, "glab")
	writeScript(t, system, "exit 0\n")
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("path source: got %q", got)
	}
	os.WriteFile(prefs, []byte(`{"glab_cli_source":"jean"}`), 0o644)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("jean source ignores PATH: got %q", got)
	}
	if _, ok := ResolveAvailableBinary(rt); ok {
		t.Fatal("managed glab is not installed")
	}
}

func TestAppendPrompt(t *testing.T) {
	parts := []string{"earlier"}
	AppendPrompt(&parts, "/opt/jean/glab", true)
	if !strings.Contains(parts[1], "/opt/jean/glab") || !strings.Contains(parts[1], "Do NOT use bare `glab`") || !strings.Contains(parts[1], "GitLab") {
		t.Fatalf("full path: %q", parts[1])
	}
	var bare []string
	AppendPrompt(&bare, "glab", true)
	if len(bare) != 0 {
		t.Fatalf("bare: %q", bare)
	}
	var missing []string
	AppendPrompt(&missing, "", false)
	if !strings.Contains(missing[0], "not installed") || !strings.Contains(missing[0], "Do NOT run `glab`") {
		t.Fatalf("missing: %q", missing)
	}
}

func TestParseVersionAndStatus(t *testing.T) {
	for in, want := range map[string]string{
		"glab 1.107.0 (2026-07-07)": "1.107.0",
		"glab version 1.22.0":       "1.22.0",
	} {
		if got, ok := parseVersion(in); !ok || got != want {
			t.Fatalf("%q: got %q", in, got)
		}
	}
	if _, ok := parseVersion("no version here"); ok {
		t.Fatal("no version")
	}
	out := "glab 1.107.0 (2026-07-07)\n"
	status := installedStatus(&out, "/home/user/.local/share/jean/glab-cli/glab")
	if !status.Installed || *status.Version != "1.107.0" || *status.Path != "/home/user/.local/share/jean/glab-cli/glab" {
		t.Fatalf("%+v", status)
	}
	odd := " weird output "
	if s := installedStatus(&odd, "p"); *s.Version != "weird output" {
		t.Fatalf("unparsed version kept trimmed: %q", *s.Version)
	}
}

func TestReleaseAssetURLs(t *testing.T) {
	for _, c := range []struct{ plat, ext string }{
		{"linux_amd64", "tar.gz"}, {"linux_arm64", "tar.gz"}, {"darwin_arm64", "tar.gz"},
		{"darwin_amd64", "tar.gz"}, {"windows_amd64", "zip"}, {"windows_arm64", "zip"},
	} {
		want := "https://gitlab.com/gitlab-org/cli/-/releases/v1.107.0/downloads/glab_1.107.0_" + c.plat + "." + c.ext
		if got := releaseAssetURL("1.107.0", c.plat, c.ext); got != want {
			t.Fatalf("got %q", got)
		}
	}
	if _, _, err := hostPlatform(); err != nil {
		t.Fatalf("current platform: %v", err)
	}
	if got := checksumsURL("1.107.0"); got != "https://gitlab.com/gitlab-org/cli/-/releases/v1.107.0/downloads/checksums.txt" {
		t.Fatalf("checksums: %q", got)
	}
}

func TestAuthStatusArgs(t *testing.T) {
	if got := authStatusArgs(""); !slices.Equal(got, []string{"auth", "status"}) {
		t.Fatal(got)
	}
	if got := authStatusArgs("  "); !slices.Equal(got, []string{"auth", "status"}) {
		t.Fatal(got)
	}
	if got := authStatusArgs(" git.example.com "); !slices.Equal(got, []string{"auth", "status", "--hostname", "git.example.com"}) {
		t.Fatal(got)
	}
}

const mixedHostStatus = "gitlab.com\n" +
	"  x gitlab.com: API call failed: GET https://gitlab.com/api/v4/user: 401 {message: 401 Unauthorized}\n" +
	"  ✓ Git operations for gitlab.com configured to use ssh protocol.\n" +
	"  ✓ Token found: **************************\n" +
	"git.example.com\n" +
	"  \x1b[32m✓\x1b[0m Logged in to git.example.com as alice (keyring)\n" +
	"  ✓ Git operations for git.example.com configured to use https protocol.\n" +
	"x could not authenticate to one or more of the configured GitLab instances.\n"

func TestAuthStatusTreatsAnyLoggedInHostAsSignedIn(t *testing.T) {
	if !authStatusAuthenticated(false, mixedHostStatus, "") ||
		!authStatusAuthenticated(false, mixedHostStatus, "git.example.com") ||
		!authStatusAuthenticated(false, mixedHostStatus, "Git.Example.com") ||
		authStatusAuthenticated(false, mixedHostStatus, "gitlab.com") {
		t.Fatal("mixed host status")
	}
	if got := loggedInHosts(mixedHostStatus); !slices.Equal(got, []string{"git.example.com"}) {
		t.Fatal(got)
	}
}

func TestAuthStatusWithoutLoginLineFollowsExitCode(t *testing.T) {
	failed := "gitlab.com\n  x gitlab.com: API call failed: GET https://gitlab.com/api/v4/user: 401\nx could not authenticate to one or more of the configured GitLab instances.\n"
	if authStatusAuthenticated(false, failed, "") ||
		authStatusAuthenticated(false, "not logged in to git.example.com", "") ||
		!authStatusAuthenticated(true, "gitlab.com\n", "gitlab.com") ||
		authStatusAuthenticated(false, "", "gitlab.com") {
		t.Fatal("exit code fallback")
	}
}

func TestChecksums(t *testing.T) {
	checksums := "abc  glab_1.107.0_linux_arm64.tar.gz\n" +
		"eb42f56eb1a789cf4f22aa5960ff0ef60cf1e7fc1295327501f9f59030d5ae2c  glab_1.107.0_linux_amd64.tar.gz\n" +
		"def *glab_1.107.0_windows_amd64.zip\n"
	if got, _ := expectedChecksum(checksums, "glab_1.107.0_linux_amd64.tar.gz"); got != "eb42f56eb1a789cf4f22aa5960ff0ef60cf1e7fc1295327501f9f59030d5ae2c" {
		t.Fatal(got)
	}
	if got, _ := expectedChecksum(checksums, "glab_1.107.0_windows_amd64.zip"); got != "def" {
		t.Fatal(got)
	}
	if _, ok := expectedChecksum(checksums, "glab_1.107.0_darwin_arm64.tar.gz"); ok {
		t.Fatal("no entry")
	}

	actual := "eb42f56eb1a789cf4f22aa5960ff0ef60cf1e7fc1295327501f9f59030d5ae2c"
	name := "glab_1.2.3_linux_amd64.tar.gz"
	err := verifyArchiveChecksum(actual, "deadbeef  "+name+"\n", name)
	if err == nil || err.Error() != "GitLab CLI checksum mismatch for "+name+": expected deadbeef, got "+actual {
		t.Fatalf("mismatch: %v", err)
	}
	err = verifyArchiveChecksum(actual, "abc  other.tar.gz\n", name)
	if err == nil || err.Error() != "GitLab CLI checksums.txt has no entry for "+name {
		t.Fatalf("missing: %v", err)
	}
	if err := verifyArchiveChecksum(actual, strings.ToUpper(actual)+"  "+name+"\n", name); err != nil {
		t.Fatal(err)
	}
}

func TestCheckInstalledAndAuth(t *testing.T) {
	rt, binDir := isolate(t)
	if out, err := dispatch(t, rt, "check_glab_cli_installed", `{}`); err != nil || out != `{"installed":false,"version":null,"path":null}` {
		t.Fatalf("missing: %s %v", out, err)
	}
	if out, err := dispatch(t, rt, "check_glab_cli_auth", `{}`); err != nil || out != `{"authenticated":false,"error":"GitLab CLI not installed"}` {
		t.Fatalf("auth missing: %s %v", out, err)
	}

	argsLog := filepath.Join(binDir, "args.log")
	managed := ManagedBinaryPath(rt)
	writeScript(t, managed, `echo "$@" >> '`+argsLog+`'
case "$1" in
--version) echo "glab 1.107.0 (2026-07-07)" ;;
auth) printf 'git.example.com\n  Logged in to git.example.com as alice\ngitlab.com\n  x gitlab.com: 401\n' >&2; exit 1 ;;
esac
`)
	if s := CheckInstalled(rt); !s.Installed || *s.Version != "1.107.0" || *s.Path != managed {
		t.Fatalf("installed: %+v", s)
	}
	out, err := dispatch(t, rt, "check_glab_cli_auth", `{"host":"git.example.com"}`)
	if err != nil || out != `{"authenticated":true,"error":null}` {
		t.Fatalf("host alias: %s %v", out, err)
	}
	auth, err := CheckAuth(rt, "gitlab.com")
	if err != nil || auth.Authenticated || !strings.Contains(*auth.Error, "x gitlab.com: 401") {
		t.Fatalf("other host: %+v %v", auth, err)
	}
	logged, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(logged), "auth status --hostname git.example.com\n") {
		t.Fatalf("args: %s", logged)
	}

	writeScript(t, managed, "exit 1\n")
	if auth, _ := CheckAuth(rt, ""); auth.Authenticated || *auth.Error != "GitLab CLI is not authenticated" {
		t.Fatalf("silent failure: %+v", auth)
	}
}

func TestDetectInPath(t *testing.T) {
	rt, binDir := isolate(t)
	if d := DetectInPath(rt); d.Found {
		t.Fatalf("%+v", d)
	}
	writeScript(t, filepath.Join(binDir, "glab"), "echo 'glab version 1.22.0'\n")
	if d := DetectInPath(rt); !d.Found || *d.Version != "1.22.0" || *d.Path != filepath.Join(binDir, "glab") {
		t.Fatalf("%+v", d)
	}
}

func glabArchive(t *testing.T, ext, binary, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if ext == "zip" {
		zw := zip.NewWriter(&buf)
		zw.Create("bin/")
		w, _ := zw.Create("bin/" + binary)
		w.Write([]byte(body))
		zw.Close()
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "bin/", Mode: 0o755, Typeflag: tar.TypeDir})
	tw.WriteHeader(&tar.Header{Name: "bin/" + binary, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	tw.Write([]byte(body))
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestInstallVerifiesChecksumAndUninstalls(t *testing.T) {
	rt, _ := isolate(t)
	plat, ext, err := hostPlatform()
	if err != nil {
		t.Skip(err)
	}
	archive := glabArchive(t, ext, "glab", "#!/bin/sh\necho 'glab 1.200.0 (2026-11-01)'\n")
	name := archiveName("1.200.0", plat, ext)
	sum := sha256.Sum256(archive)
	checksums := hex.EncodeToString(sum[:]) + "  " + name + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/releases":
			w.Write([]byte(`[{"tag_name":"v1.201.0","upcoming_release":true,"assets":{"links":[{"name":"a","url":"u"}]}},
				{"tag_name":"v1.200.0","released_at":"2026-11-01","assets":{"links":[{"name":"a","url":"u"}]}},
				{"tag_name":"v1.199.0","assets":{"links":[]}}]`))
		case "/dl/v1.200.0/downloads/" + name:
			w.Write(archive)
		case "/dl/v1.200.0/downloads/checksums.txt":
			w.Write([]byte(checksums))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldAPI, oldBase := releasesAPI, releaseDownloadBase
	releasesAPI, releaseDownloadBase = srv.URL+"/api/releases", srv.URL+"/dl"
	t.Cleanup(func() { releasesAPI, releaseDownloadBase = oldAPI, oldBase })

	versions := AvailableVersions(context.Background(), rt)
	if len(versions) != 2 || versions[0].Version != "1.201.0" || !versions[0].Prerelease || versions[1].PublishedAt != "2026-11-01" {
		t.Fatalf("versions: %+v", versions)
	}

	var stages []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		var p InstallProgress
		if event == "glab-cli:install-progress" && json.Unmarshal(payload, &p) == nil {
			stages = append(stages, p.Stage)
		}
	})
	defer unsubscribe()

	claim, _ := registry.TryAcquireSendClaim("glab-install-test-session")
	_, err = dispatch(t, rt, "install_glab_cli", `{}`)
	claim.Release()
	if err == nil || err.Error() != "Cannot install GitLab CLI while 1 session is running. Please stop all active sessions first." {
		t.Fatalf("running session guard: %v", err)
	}

	// No version: the latest stable release (1.200.0) is installed.
	if out, err := dispatch(t, rt, "install_glab_cli", `{}`); err != nil || out != "null" {
		t.Fatalf("install: %s %v", out, err)
	}
	if got := strings.Join(stages, ","); got != "starting,downloading,extracting,installing,verifying,complete" {
		t.Fatalf("stages: %s", got)
	}
	if left, _ := filepath.Glob(filepath.Join(CLIDir(rt), ".jean-download-*")); len(left) != 0 {
		t.Fatalf("download temp files left behind: %v", left)
	}
	if s := CheckInstalled(rt); !s.Installed || *s.Version != "1.200.0" {
		t.Fatalf("status: %+v", s)
	}

	checksums = "0000  " + name + "\n"
	err = Install(context.Background(), rt, ptr(" v1.200.0 "))
	if err == nil || !strings.HasPrefix(err.Error(), "GitLab CLI checksum mismatch for "+name+": expected 0000, got ") {
		t.Fatalf("tampered archive: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(CLIDir(rt), ".jean-download-*")); len(left) != 0 {
		t.Fatalf("download temp files left behind: %v", left)
	}

	for range 2 {
		if err := Uninstall(rt); err != nil {
			t.Fatal(err)
		}
	}
	if CheckInstalled(rt).Installed {
		t.Fatal("still installed")
	}
}

func ptr(s string) *string { return &s }

func TestVersionExists(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/v1.2.0":
			w.Write([]byte(`{"tag_name":"v1.2.0","assets":{"links":[{"name":"a","url":"u"}]}}`))
		case "/releases/v1.3.0":
			w.Write([]byte(`{"tag_name":"v1.3.0","assets":{"links":[]}}`))
		case "/releases/v9.9.9":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := releasesAPI
	releasesAPI = srv.URL + "/releases"
	t.Cleanup(func() { releasesAPI = old })

	ctx := context.Background()
	for version, want := range map[string]bool{"v1.2.0": true, "1.3.0": false, "1.0.0": false, " ": false} {
		if got, err := VersionExists(ctx, version); err != nil || got != want {
			t.Fatalf("%q: %v %v", version, got, err)
		}
	}
	if _, err := VersionExists(ctx, "9.9.9"); err == nil || err.Error() != "GitLab API returned status: 502 Bad Gateway" {
		t.Fatalf("status: %v", err)
	}
}

func TestExtractSkipsDirectories(t *testing.T) {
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
	if data, err := extract(glabArchive(t, "zip", "glab.exe", "exe"), "zip", "windows_amd64"); err != nil || data != "exe" {
		t.Fatalf("zip: %q %v", data, err)
	}
	if data, err := extract(glabArchive(t, "tar.gz", "glab", "bin"), "tar.gz", "linux_amd64"); err != nil || data != "bin" {
		t.Fatalf("tar: %q %v", data, err)
	}
	if _, err := extract(glabArchive(t, "tar.gz", "other", "x"), "tar.gz", "linux_amd64"); err == nil ||
		err.Error() != "Binary 'glab' not found inside glab tar.gz archive" {
		t.Fatalf("tar missing: %v", err)
	}
}

func TestRegistersEveryDispatchArm(t *testing.T) {
	for _, name := range []string{"check_glab_cli_installed", "detect_glab_in_path", "check_glab_cli_auth",
		"get_available_glab_versions", "check_glab_cli_version_exists", "install_glab_cli", "uninstall_glab_cli"} {
		if !slices.Contains(core.Commands(), name) {
			t.Errorf("%s not registered", name)
		}
	}
}
