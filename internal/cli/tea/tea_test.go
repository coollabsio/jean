package tea

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
)

// isolate gives the test its own data dir, HOME, and a PATH that holds only
// `which` plus binDir, so no real tea install or home dir is touched.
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

func ptr(s string) *string { return &s }

func TestResolveBinaryFollowsSourcePreference(t *testing.T) {
	rt, binDir := isolate(t)
	managed := filepath.Join(rt.DataDir, "tea-cli", "tea")
	prefs := filepath.Join(rt.DataDir, "preferences.json")

	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("default: got %q", got)
	}
	os.WriteFile(prefs, []byte(`{"tea_cli_source":"path"}`), 0o644)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("nothing on PATH falls back to managed: got %q", got)
	}
	system := filepath.Join(binDir, "tea")
	writeScript(t, system, "exit 0\n")
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("path source: got %q", got)
	}
	os.WriteFile(prefs, []byte(`{"tea_cli_source":"jean"}`), 0o644)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("jean source ignores PATH: got %q", got)
	}
}

func TestAppendPrompt(t *testing.T) {
	var parts []string
	AppendPrompt(&parts, "/data/tea-cli/tea", true)
	AppendPrompt(&parts, "tea", true)
	AppendPrompt(&parts, "", false)
	if len(parts) != 2 || !strings.Contains(parts[0], "full path to the binary: /data/tea-cli/tea") || parts[1] != UnavailableNote {
		t.Fatalf("%q", parts)
	}
}

func TestParseVersion(t *testing.T) {
	for raw, want := range map[string]string{
		"Version: \x1b[1m0.16.0\x1b[0m\tgolang: 1.26.6\tgo-sdk: v1.2.0": "0.16.0",
		"tea version 0.9.2 built with go1.20.1":                         "0.9.2",
	} {
		if got, ok := parseVersion(raw); !ok || got != want {
			t.Errorf("%q: %q %v", raw, got, ok)
		}
	}
}

func TestMinimumVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"0.13.0": true, "v0.16.0": true, "1.0.0": true, "0.13.1-rc1": true,
		"0.12.0": false, "0.11.1": false, "v0.9.2": false, "0.1.0": false,
	} {
		if got := atLeastMinVersion(v); got != want {
			t.Errorf("%s: %v", v, got)
		}
	}
}

func TestReleaseAssetsByPlatform(t *testing.T) {
	for goos, want := range map[[2]string]string{
		{"linux", "amd64"}:   "https://dl.gitea.com/tea/0.16.0/tea-0.16.0-linux-amd64",
		{"linux", "arm"}:     "https://dl.gitea.com/tea/0.16.0/tea-0.16.0-linux-arm-7",
		{"darwin", "arm64"}:  "https://dl.gitea.com/tea/0.16.0/tea-0.16.0-darwin-arm64",
		{"windows", "amd64"}: "https://dl.gitea.com/tea/0.16.0/tea-0.16.0-windows-amd64.exe",
		{"freebsd", "amd64"}: "https://dl.gitea.com/tea/0.16.0/tea-0.16.0-freebsd-amd64",
	} {
		plat, err := hostPlatform(goos[0], goos[1])
		if err != nil || assetURL("0.16.0", plat) != want {
			t.Errorf("%v: %q %v", goos, assetURL("0.16.0", plat), err)
		}
	}
	if _, err := hostPlatform("linux", "386"); err == nil {
		t.Error("linux/386 has no tea release")
	}
	if checksumsURL("0.16.0") != "https://dl.gitea.com/tea/0.16.0/checksums.txt" {
		t.Error(checksumsURL("0.16.0"))
	}
}

func TestVerifyChecksum(t *testing.T) {
	binary := []byte("tea binary")
	sum := sha256.Sum256(binary)
	digest := hex.EncodeToString(sum[:])
	checksums := "aaaa  tea-0.16.0-linux-amd64.xz\n" + strings.ToUpper(digest) + "  tea-0.16.0-linux-amd64\n"
	if err := verifyChecksum(digest, checksums, "tea-0.16.0-linux-amd64"); err != nil {
		t.Fatal(err)
	}
	if err := verifyChecksum("0000", checksums, "tea-0.16.0-linux-amd64"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("tampered: %v", err)
	}
	if err := verifyChecksum(digest, checksums, "tea-0.16.0-darwin-arm64"); err == nil || !strings.Contains(err.Error(), "no entry") {
		t.Fatalf("missing entry: %v", err)
	}
}

// loginsJSON is the shape `tea login list -o json` prints.
const loginsJSON = `[
  {"name":"codeberg","url":"https://codeberg.org","ssh_host":"codeberg.org","user":"me","default":"false"},
  {"name":"work","url":"https://git.acme.io","ssh_host":"ssh.acme.io:2222","user":"me","default":"true"}
]`

func TestCheckInstalledAndAuth(t *testing.T) {
	rt, binDir := isolate(t)
	if out, err := dispatch(t, rt, "check_tea_cli_installed", `{}`); err != nil || out != `{"installed":false,"version":null,"path":null}` {
		t.Fatalf("missing: %s %v", out, err)
	}
	if out, err := dispatch(t, rt, "check_tea_cli_auth", `{}`); err != nil || out != `{"authenticated":false,"error":"Gitea CLI not installed"}` {
		t.Fatalf("auth missing: %s %v", out, err)
	}

	argsLog := filepath.Join(binDir, "args.log")
	logins := filepath.Join(binDir, "logins.json")
	validity := filepath.Join(binDir, "valid")
	os.WriteFile(logins, []byte(loginsJSON), 0o644)
	os.WriteFile(validity, []byte("true"), 0o644)
	managed := ManagedBinaryPath(rt)
	writeScript(t, managed, `echo "$@" >> '`+argsLog+`'
case "$1 $2" in
"--version ") printf 'Version: \033[1m0.16.0\033[0m\tgolang: 1.26.6\n' ;;
"login list") while IFS= read -r l || [ -n "$l" ]; do echo "$l"; done < '`+logins+`' ;;
"login status") read -r v < '`+validity+`'; printf '[{"name":"%s","valid":"%s"}]' "$3" "$v" ;;
esac
`)
	if s := CheckInstalled(rt); !s.Installed || *s.Version != "0.16.0" || *s.Path != managed {
		t.Fatalf("installed: %+v", s)
	}
	if out, err := dispatch(t, rt, "check_tea_cli_auth", `{"hostname":"SSH.acme.io"}`); err != nil || out != `{"authenticated":true,"error":null}` {
		t.Fatalf("ssh host: %s %v", out, err)
	}
	logged, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(logged), "login status work --output json\n") {
		t.Fatalf("status must check the matching login: %s", logged)
	}
	auth, err := CheckAuth(context.Background(), rt, "gitea.com")
	if err != nil || auth.Authenticated || *auth.Error != "No tea login for gitea.com. Run 'tea login add --url https://gitea.com' first." {
		t.Fatalf("other host: %+v %v", auth, err)
	}
	os.WriteFile(validity, []byte("false"), 0o644)
	if auth, _ := CheckAuth(context.Background(), rt, "codeberg.org"); auth.Authenticated || !strings.Contains(*auth.Error, "'codeberg' is invalid or expired") {
		t.Fatalf("invalid token: %+v", auth)
	}
	os.WriteFile(logins, []byte("[]\n"), 0o644)
	if auth, _ := CheckAuth(context.Background(), rt, ""); auth.Authenticated || *auth.Error != "No tea login found. Run 'tea login add' first." {
		t.Fatalf("no logins: %+v", auth)
	}
}

func TestOldTeaWithoutLoginStatusTrustsTheLogin(t *testing.T) {
	rt, binDir := isolate(t)
	logins := filepath.Join(binDir, "logins.json")
	os.WriteFile(logins, []byte(loginsJSON), 0o644)
	writeScript(t, ManagedBinaryPath(rt), `case "$1 $2" in
"login list") while IFS= read -r l || [ -n "$l" ]; do echo "$l"; done < '`+logins+`' ;;
*) echo "Error: login 'status' not found" >&2; exit 1 ;;
esac
`)
	if auth, err := CheckAuth(context.Background(), rt, "git.acme.io"); err != nil || !auth.Authenticated {
		t.Fatalf("%+v %v", auth, err)
	}
}

func TestDetectInPath(t *testing.T) {
	rt, binDir := isolate(t)
	if d := DetectInPath(rt); d.Found {
		t.Fatalf("%+v", d)
	}
	writeScript(t, filepath.Join(binDir, "tea"), "printf 'Version: \\033[1m0.15.1\\033[0m\\tgolang: 1.25\\n'\n")
	if d := DetectInPath(rt); !d.Found || *d.Version != "0.15.1" || *d.Path != filepath.Join(binDir, "tea") {
		t.Fatalf("%+v", d)
	}
}

func TestInstallVerifiesChecksumAndUninstalls(t *testing.T) {
	rt, _ := isolate(t)
	plat, err := hostPlatform(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	binary := []byte("#!/bin/sh\nprintf 'Version: 0.16.0\\tgolang: 1.26\\n'\n")
	name := assetName("0.16.0", plat)
	sum := sha256.Sum256(binary)
	checksums := hex.EncodeToString(sum[:]) + "  " + name + "\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/releases":
			w.Write([]byte(`[{"tag_name":"v0.17.0","prerelease":true,"published_at":"p17"},
				{"tag_name":"v0.16.0","published_at":"2026-09-10T11:34:12Z"},
				{"tag_name":"v0.15.9","draft":true},
				{"tag_name":"v0.13.0","published_at":"p13"},
				{"tag_name":"v0.12.0","published_at":"p12"}]`))
		case "/dl/0.16.0/" + name:
			w.Write(binary)
		case "/dl/0.16.0/checksums.txt":
			w.Write([]byte(checksums))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldAPI, oldBase := releasesAPI, downloadBase
	releasesAPI, downloadBase = srv.URL+"/api/releases", srv.URL+"/dl"
	t.Cleanup(func() { releasesAPI, downloadBase = oldAPI, oldBase })

	out, err := dispatch(t, rt, "get_available_tea_versions", `{}`)
	if err != nil || out != `[{"version":"0.17.0","tag_name":"v0.17.0","published_at":"p17","prerelease":true},`+
		`{"version":"0.16.0","tag_name":"v0.16.0","published_at":"2026-09-10T11:34:12Z","prerelease":false},`+
		`{"version":"0.13.0","tag_name":"v0.13.0","published_at":"p13","prerelease":false}]` {
		t.Fatalf("versions: %s %v", out, err)
	}

	var stages []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		var p InstallProgress
		if event == "tea-cli:install-progress" && json.Unmarshal(payload, &p) == nil {
			stages = append(stages, p.Stage)
		}
	})
	defer unsubscribe()

	claim, _ := registry.TryAcquireSendClaim("tea-install-test-session")
	_, err = dispatch(t, rt, "install_tea_cli", `{}`)
	claim.Release()
	if err == nil || err.Error() != "Cannot install Gitea CLI while 1 session is running. Please stop all active sessions first." {
		t.Fatalf("running session guard: %v", err)
	}
	if _, err := dispatch(t, rt, "install_tea_cli", `{"version":"0.12.0"}`); err == nil || err.Error() != "tea 0.12.0 is too old: Jean needs tea 0.13.0 or newer" {
		t.Fatalf("too old: %v", err)
	}

	// No version: the latest stable supported release (0.16.0) is installed.
	stages = nil
	if out, err := dispatch(t, rt, "install_tea_cli", `{}`); err != nil || out != "null" {
		t.Fatalf("install: %s %v", out, err)
	}
	if got := strings.Join(stages, ","); got != "starting,downloading,installing,verifying,complete" {
		t.Fatalf("stages: %s", got)
	}
	if left, _ := filepath.Glob(filepath.Join(CLIDir(rt), ".jean-download-*")); len(left) != 0 {
		t.Fatalf("download temp files left behind: %v", left)
	}
	if s := CheckInstalled(rt); !s.Installed || *s.Version != "0.16.0" {
		t.Fatalf("status: %+v", s)
	}

	checksums = "0000  " + name + "\n"
	err = Install(context.Background(), rt, ptr(" v0.16.0 "))
	if err == nil || !strings.HasPrefix(err.Error(), "Gitea CLI checksum mismatch for "+name+": expected 0000, got ") {
		t.Fatalf("tampered binary: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(CLIDir(rt), ".jean-download-*")); len(left) != 0 {
		t.Fatalf("download temp files left behind: %v", left)
	}

	for range 2 {
		if _, err := dispatch(t, rt, "uninstall_tea_cli", `{}`); err != nil {
			t.Fatal(err)
		}
	}
	if CheckInstalled(rt).Installed {
		t.Fatal("still installed")
	}
}

func TestVersionExists(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/tags/v0.16.0":
			w.Write([]byte(`{"tag_name":"v0.16.0"}`))
		case "/releases/tags/v0.13.5":
			w.Write([]byte(`{"tag_name":"v0.13.5","draft":true}`))
		case "/releases/tags/v9.9.9":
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
	for version, want := range map[string]bool{"v0.16.0": true, "0.13.5": false, "0.14.7": false, " ": false} {
		if got, err := VersionExists(ctx, version); err != nil || got != want {
			t.Fatalf("%q: %v %v", version, got, err)
		}
	}
	if _, err := VersionExists(ctx, "0.12.0"); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("old: %v", err)
	}
	if _, err := VersionExists(ctx, "9.9.9"); err == nil || err.Error() != "gitea.com returned status: 502 Bad Gateway" {
		t.Fatalf("status: %v", err)
	}
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dispatch(t, rt, "check_tea_cli_version_exists", `{}`); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("missing version: %v", err)
	}
}

func TestRegistersEveryDispatchArm(t *testing.T) {
	for _, name := range []string{"check_tea_cli_installed", "detect_tea_in_path", "check_tea_cli_auth",
		"get_available_tea_versions", "check_tea_cli_version_exists", "install_tea_cli", "uninstall_tea_cli"} {
		if !slices.Contains(core.Commands(), name) {
			t.Errorf("%s not registered", name)
		}
	}
}
