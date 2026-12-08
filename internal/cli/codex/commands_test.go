package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// testEnv isolates a test from the real machine: a temp data dir, HOME,
// cache dir and CODEX_HOME, a fixed GitHub token (so `gh auth token` never
// runs), and URLs pointed at a local test server.
type testEnv struct {
	rt     *core.Runtime
	home   string
	mu     sync.Mutex
	events []string
}

func newTestEnv(t *testing.T, handler http.Handler) *testEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("GH_TOKEN", "test-token")
	// PATH holds only `which`, so PATH lookups see the test's fake binaries.
	bin := filepath.Join(home, "bin")
	os.MkdirAll(bin, 0o755)
	if which, err := exec.LookPath("which"); err == nil {
		os.Symlink(which, filepath.Join(bin, "which"))
	}
	t.Setenv("PATH", bin)
	rt, err := core.NewRuntime(filepath.Join(home, "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	env := &testEnv{rt: rt, home: home}
	rt.Subscribe(func(event string, payload json.RawMessage) {
		env.mu.Lock()
		env.events = append(env.events, event+" "+string(payload))
		env.mu.Unlock()
	})
	if handler != nil {
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		saved := [3]string{releasesAPI, usageURL, oauthRefreshURL}
		releasesAPI, usageURL, oauthRefreshURL = srv.URL+"/releases", srv.URL+"/usage", srv.URL+"/oauth"
		t.Cleanup(func() { releasesAPI, usageURL, oauthRefreshURL = saved[0], saved[1], saved[2] })
	}
	return env
}

// requireNoSystemCodex skips when the login shell (which reads /etc/profile)
// still finds a system-wide codex, since the test needs none on PATH.
func requireNoSystemCodex(t *testing.T) {
	t.Helper()
	if path, ok := platform.FindCLIInHostPath("codex", ""); ok {
		t.Skipf("system codex at %s is visible to the login shell", path)
	}
}

func (e *testEnv) dispatch(t *testing.T, name, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), e.rt, name, json.RawMessage(args))
	return string(out), err
}

func TestVersionExistsArgumentErrors(t *testing.T) {
	env := newTestEnv(t, nil)
	if _, err := env.dispatch(t, "check_codex_cli_version_exists", `{}`); err == nil || err.Error() != "Missing field: version" {
		t.Fatal(err)
	}
	if _, err := env.dispatch(t, "check_codex_cli_version_exists", `{"version":null}`); err == nil ||
		err.Error() != "Invalid field 'version': invalid type: null, expected a string" {
		t.Fatal(err)
	}
	if out, err := env.dispatch(t, "check_codex_cli_version_exists", `{"version":"  v "}`); err != nil || out != "false" {
		t.Fatal(out, err)
	}
}

func TestVersionExistsTriesEachTagSpelling(t *testing.T) {
	target, err := codexTarget()
	if err != nil {
		t.Skip(err)
	}
	asset := codexAssetCandidates(target)[0].Name
	var seen []string
	env := newTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-GitHub-Api-Version") != githubAPIVersion {
			t.Errorf("headers %v", r.Header)
		}
		if r.URL.Path != "/releases/tags/codex-v0.150.0" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"tag_name":"codex-v0.150.0","published_at":"","prerelease":false,"assets":[{"name":%q,"browser_download_url":"u"}]}`, asset)
	}))
	out, err := env.dispatch(t, "check_codex_cli_version_exists", `{"version":"v0.150.0"}`)
	if err != nil || out != "true" {
		t.Fatal(out, err)
	}
	if strings.Join(seen, ",") != "/releases/tags/rust-v0.150.0,/releases/tags/codex-v0.150.0" {
		t.Fatal(seen)
	}
}

func TestAvailableVersionsFallsBackToCacheThenBuiltIn(t *testing.T) {
	target, err := codexTarget()
	if err != nil {
		t.Skip(err)
	}
	asset := codexAssetCandidates(target)[0].Name
	fail := false
	env := newTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		fmt.Fprintf(w, `[
			{"tag_name":"rust-v0.151.0","published_at":"p1","prerelease":true,"assets":[{"name":%[1]q,"browser_download_url":"u"}]},
			{"tag_name":"rust-v0.150.0","published_at":"p2","prerelease":false,"assets":[{"name":%[1]q,"browser_download_url":"u"}]}]`, asset)
	}))
	want := `[{"version":"0.150.0","tag_name":"rust-v0.150.0","published_at":"p2","prerelease":false}]`
	if out, err := env.dispatch(t, "get_available_codex_versions", `{}`); err != nil || out != want {
		t.Fatal(out, err)
	}
	cache, err := os.ReadFile(filepath.Join(env.rt.DataDir, "codex-cli", "codex-versions-cache.json"))
	if err != nil || !strings.Contains(string(cache), `"fetched_at":"`) {
		t.Fatal(string(cache), err)
	}

	fail = true
	if out, err := env.dispatch(t, "get_available_codex_versions", `{}`); err != nil || out != want {
		t.Fatal("cache fallback", out, err)
	}
	os.RemoveAll(filepath.Join(env.rt.DataDir, "codex-cli"))
	if out, err := env.dispatch(t, "get_available_codex_versions", `{}`); err != nil ||
		out != `[{"version":"0.116.0-alpha.12","tag_name":"codex-v0.116.0-alpha.12","published_at":"","prerelease":false}]` {
		t.Fatal("built-in fallback", out, err)
	}
}

func TestUninstallRefusesWhileSessionsRunAndRemovesDir(t *testing.T) {
	env := newTestEnv(t, nil)
	dir := filepath.Join(env.rt.DataDir, "codex-cli")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "codex"), []byte("x"), 0o755)

	if _, ok := registry.TryAcquireSendClaim("codex-uninstall-test"); !ok {
		t.Fatal("could not mark a session as running")
	}
	_, err := env.dispatch(t, "uninstall_codex_cli", `{}`)
	registry.ReleaseActiveSend("codex-uninstall-test")
	if err == nil || err.Error() != "Cannot uninstall Codex CLI while 1 session is running. Please stop all active sessions first." {
		t.Fatal(err)
	}
	if out, err := env.dispatch(t, "uninstall_codex_cli", `{}`); err != nil || out != "null" {
		t.Fatal(out, err)
	}
	if platform.Exists(dir) {
		t.Fatal("codex-cli dir still exists")
	}
	if _, err := env.dispatch(t, "uninstall_codex_cli", `{}`); err != nil {
		t.Fatal("second uninstall must succeed:", err)
	}
}

func TestCheckInstalledAndAuthWhenMissing(t *testing.T) {
	env := newTestEnv(t, nil)
	requireNoSystemCodex(t)
	if out, err := env.dispatch(t, "check_codex_cli_installed", `{}`); err != nil || out != `{"installed":false,"version":null,"path":null}` {
		t.Fatal(out, err)
	}
	if out, err := env.dispatch(t, "check_codex_cli_auth", `{}`); err != nil || out != `{"authenticated":false,"error":"Codex CLI not installed"}` {
		t.Fatal(out, err)
	}
	if out, err := env.dispatch(t, "detect_codex_in_path", `{}`); err != nil || out != `{"found":false,"path":null,"version":null,"package_manager":null}` {
		t.Fatal(out, err)
	}
	if out, err := env.dispatch(t, "install_missing_codex_code_mode_host", `{}`); err != nil || out != "false" {
		t.Fatal(out, err)
	}
}

// fakeCodex is a shell script that answers --version and `login status`.
func fakeCodex(version string, loggedIn bool) string {
	login := `echo "Not logged in" >&2; exit 1`
	if loggedIn {
		login = `echo "Logged in using ChatGPT"; exit 0`
	}
	return fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo \"codex-cli %s\"; exit 0; fi\nif [ \"$1\" = login ]; then %s; fi\nexit 2\n", version, login)
}

func TestManagedBinaryStatusAuthAndPathDetection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script binary")
	}
	env := newTestEnv(t, nil)
	requireNoSystemCodex(t)
	managed := BinaryPath(env.rt)
	os.MkdirAll(filepath.Dir(managed), 0o755)
	os.WriteFile(managed, []byte(fakeCodex("0.150.0", false)), 0o755)

	out, err := env.dispatch(t, "check_codex_cli_installed", `{}`)
	var status Status
	json.Unmarshal([]byte(out), &status)
	if err != nil || !status.Installed || *status.Version != "0.150.0" || *status.Path != managed {
		t.Fatal(out, err)
	}
	if out, err := env.dispatch(t, "check_codex_cli_auth", `{}`); err != nil || out != `{"authenticated":false,"error":"Not logged in"}` {
		t.Fatal(out, err)
	}

	// The managed binary is never reported as a PATH install.
	os.Symlink(managed, filepath.Join(env.home, "bin", "codex"))
	if out, _ := env.dispatch(t, "detect_codex_in_path", `{}`); !strings.HasPrefix(out, `{"found":false`) {
		t.Fatal(out)
	}
	if ShouldAutoUseSystem(env.rt) {
		t.Fatal("managed install present: must not auto-select PATH")
	}
}

func TestResolveBinaryFallsBackToPathAndHonorsSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script binary")
	}
	env := newTestEnv(t, nil)
	system := filepath.Join(env.home, "bin", "codex")
	os.WriteFile(system, []byte(fakeCodex("0.149.0", true)), 0o755)

	if !ShouldAutoUseSystem(env.rt) {
		t.Fatal("managed missing and PATH install present: want auto-select")
	}
	if got := ResolveBinary(env.rt); got != system {
		t.Fatal(got)
	}
	out, err := env.dispatch(t, "detect_codex_in_path", `{}`)
	var d PathDetection
	json.Unmarshal([]byte(out), &d)
	if err != nil || !d.Found || *d.Path != system || *d.Version != "0.149.0" {
		t.Fatal(out, err)
	}
	if out, err := env.dispatch(t, "check_codex_cli_auth", `{}`); err != nil || out != `{"authenticated":true,"error":null}` {
		t.Fatal(out, err)
	}

	managed := BinaryPath(env.rt)
	os.MkdirAll(filepath.Dir(managed), 0o755)
	os.WriteFile(managed, []byte(fakeCodex("0.150.0", true)), 0o755)
	if got := ResolveBinary(env.rt); got != managed {
		t.Fatal("jean source with managed install:", got)
	}
	os.WriteFile(filepath.Join(env.rt.DataDir, "preferences.json"), []byte(`{"codex_cli_source":"path"}`), 0o644)
	if got := ResolveBinary(env.rt); got != system {
		t.Fatal("path source:", got)
	}
}

func TestInstallDownloadsExtractsAndVerifies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script binary")
	}
	target, err := codexTarget()
	if err != nil {
		t.Skip(err)
	}
	asset := codexAssetCandidates(target)[0]
	archive := makeTarGz(t, [2]string{"codex-" + asset.BinaryTarget, fakeCodex("0.150.0", true)})
	var srvURL string
	env := newTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[{"tag_name":"rust-v0.150.0","published_at":"","prerelease":false,"assets":[{"name":%q,"browser_download_url":%q}]}]`,
				asset.Name, srvURL+"/download")
		case "/download":
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	srvURL = strings.TrimSuffix(releasesAPI, "/releases")

	if out, err := env.dispatch(t, "install_codex_cli", `{"version":null}`); err != nil || out != "null" {
		t.Fatal(out, err)
	}
	status, err := CheckInstalled(context.Background(), env.rt)
	if err != nil || !status.Installed || *status.Version != "0.150.0" || *status.Path != BinaryPath(env.rt) {
		t.Fatal(status, err)
	}
	if info, _ := os.Stat(BinaryPath(env.rt)); info.Mode().Perm() != 0o755 {
		t.Fatal(info.Mode())
	}
	var stages []string
	for _, e := range env.events {
		if strings.HasPrefix(e, "codex-cli:install-progress ") {
			var p InstallProgress
			json.Unmarshal([]byte(strings.TrimPrefix(e, "codex-cli:install-progress ")), &p)
			stages = append(stages, fmt.Sprintf("%s:%d", p.Stage, p.Percent))
		}
	}
	if strings.Join(stages, ",") != "starting:0,downloading:20,extracting:45,installing:65,verifying:80,complete:100" {
		t.Fatal(stages)
	}

	if _, err := env.dispatch(t, "install_codex_cli", `{"version":"9.9.9"}`); err == nil || err.Error() != "Release for version 9.9.9 not found" {
		t.Fatal(err)
	}
}

func TestGetUsageRefreshesTokenOn401AndCaches(t *testing.T) {
	var refreshForm string
	env := newTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/usage":
			if r.Header.Get("Authorization") != "Bearer fresh" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("ChatGPT-Account-Id") != "acct-2" {
				t.Errorf("account header %q", r.Header.Get("ChatGPT-Account-Id"))
			}
			w.Header().Set("x-codex-primary-used-percent", "12")
			w.Write([]byte(`{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":1,"reset_at":50,"limit_window_seconds":18000}}}`))
		case "/oauth":
			r.ParseForm()
			refreshForm = r.Form.Encode()
			w.Write([]byte(`{"access_token":"fresh","chatgpt_account_id":"acct-2","refresh_token":"r2"}`))
		}
	}))
	authPath := filepath.Join(env.home, ".codex", "auth.json")
	os.MkdirAll(filepath.Dir(authPath), 0o755)
	os.WriteFile(authPath, []byte(`{"auth_mode":"chatgpt","tokens":{"access_token":"stale","refresh_token":"r1","account_id":"acct-1"}}`), 0o600)

	out, err := env.dispatch(t, "get_codex_usage", `{}`)
	if err != nil || !strings.Contains(out, `"session":{"usedPercent":12,"resetsAt":50,"limitWindowSeconds":18000}`) || !strings.Contains(out, `"planType":"plus"`) {
		t.Fatal(out, err)
	}
	if refreshForm != "client_id=app_EMoamEEZ73f0CkXaXp7hrann&grant_type=refresh_token&refresh_token=r1" {
		t.Fatal(refreshForm)
	}
	var saved map[string]any
	data, _ := os.ReadFile(authPath)
	json.Unmarshal(data, &saved)
	tokens := saved["tokens"].(map[string]any)
	if tokens["access_token"] != "fresh" || tokens["refresh_token"] != "r2" || tokens["account_id"] != "acct-2" || saved["auth_mode"] != "chatgpt" {
		t.Fatal(string(data))
	}
	if _, err := os.Stat(filepath.Join(env.home, ".cache", "jean", "usage-cache", "codex.json")); err != nil {
		t.Fatal("usage cache not written:", err)
	}

	// Within five minutes the cache answers, even with auth gone.
	os.Remove(authPath)
	if again, err := env.dispatch(t, "get_codex_usage", `{}`); err != nil || again != out {
		t.Fatal(again, err)
	}
}

func TestGetUsageErrors(t *testing.T) {
	env := newTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"code":"refresh_token_reused"}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	if _, err := env.dispatch(t, "get_codex_usage", `{}`); err == nil || err.Error() != "Codex auth not found. Run `codex` to authenticate." {
		t.Fatal(err)
	}
	authPath := filepath.Join(env.home, ".codex", "auth.json")
	os.MkdirAll(filepath.Dir(authPath), 0o755)
	os.WriteFile(authPath, []byte(`{"OPENAI_API_KEY":"sk"}`), 0o600)
	if _, err := env.dispatch(t, "get_codex_usage", `{}`); err == nil || err.Error() != "Usage is unavailable for API key authentication." {
		t.Fatal(err)
	}
	os.WriteFile(authPath, []byte(`{"tokens":{"access_token":"a","refresh_token":"r"}}`), 0o600)
	if _, err := env.dispatch(t, "get_codex_usage", `{}`); err == nil || err.Error() != "Codex token conflict. Run `codex` to log in again." {
		t.Fatal(err)
	}
}

func TestUpdateUsageFromAppServerEmitsAndCaches(t *testing.T) {
	env := newTestEnv(t, nil)
	snap, err := UpdateUsageFromAppServerRateLimits(env.rt, json.RawMessage(`{"rateLimits":{"primary":{"usedPercent":5,"windowDurationMins":300}}}`))
	if err != nil || snap.Session.UsedPercent != 5 {
		t.Fatal(snap, err)
	}
	if len(env.events) != 1 || !strings.HasPrefix(env.events[0], `codex-cli:usage-updated {"planType":null,"session":{"usedPercent":5`) {
		t.Fatal(env.events)
	}
	cached, ok := loadCachedUsage(snap.FetchedAt + usageCacheTTLSecs)
	if !ok || cached.Session.UsedPercent != 5 {
		t.Fatal("cache miss inside TTL")
	}
	if _, ok := loadCachedUsage(snap.FetchedAt + usageCacheTTLSecs + 1); ok {
		t.Fatal("cache hit after TTL")
	}
}

func TestRefreshAppServerAuthTokens(t *testing.T) {
	env := newTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"access_token":"new","chatgpt_plan_type":"pro"}`))
	}))
	authPath := filepath.Join(env.home, ".codex", "auth.json")
	os.MkdirAll(filepath.Dir(authPath), 0o755)
	os.WriteFile(authPath, []byte(`{"tokens":{"access_token":"old","refresh_token":"r"}}`), 0o600)

	got, err := RefreshAppServerAuthTokens(context.Background(), env.rt, "prev")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(got)
	if string(data) != `{"accessToken":"new","chatgptAccountId":"prev","chatgptPlanType":"pro"}` {
		t.Fatal(string(data))
	}
	os.WriteFile(authPath, []byte(`{"tokens":{"access_token":"old","refresh_token":"r"}}`), 0o600)
	if _, err := RefreshAppServerAuthTokens(context.Background(), env.rt, ""); err == nil ||
		err.Error() != "Codex account id missing. Run `codex` to authenticate again." {
		t.Fatal(err)
	}
}
