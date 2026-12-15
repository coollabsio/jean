package codex

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func makeZip(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		f, err := w.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(e[1]))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTarGz(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e[0], Mode: 0o755, Size: int64(len(e[1]))}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(e[1]))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func names(cs []assetCandidate) []string { return candidateNames(cs) }

func TestBwrapAssetCandidatesForLinuxMuslTargets(t *testing.T) {
	if got := names(bwrapAssetCandidates("x86_64-unknown-linux-musl")); !reflect.DeepEqual(got, []string{
		"bwrap-x86_64-unknown-linux-musl.tar.gz", "bwrap-x86_64-unknown-linux-gnu.tar.gz"}) {
		t.Fatal(got)
	}
	if got := names(bwrapAssetCandidates("aarch64-unknown-linux-musl")); !reflect.DeepEqual(got, []string{
		"bwrap-aarch64-unknown-linux-musl.tar.gz", "bwrap-aarch64-unknown-linux-gnu.tar.gz"}) {
		t.Fatal(got)
	}
	if len(bwrapAssetCandidates("aarch64-apple-darwin")) != 0 || len(bwrapAssetCandidates("x86_64-pc-windows-msvc")) != 0 {
		t.Fatal("non-Linux targets must have no bwrap helper")
	}
}

func TestCodeModeHostAssetCandidatesForCommonTargets(t *testing.T) {
	linux := codeModeHostAssetCandidates("aarch64-unknown-linux-musl")
	if got := names(linux); !reflect.DeepEqual(got, []string{
		"codex-code-mode-host-aarch64-unknown-linux-musl.tar.gz",
		"codex-code-mode-host-aarch64-unknown-linux-gnu.tar.gz"}) {
		t.Fatal(got)
	}
	for _, c := range linux {
		if c.Format != formatTarGz {
			t.Fatal("linux host must be tar.gz")
		}
	}
	if got := names(codeModeHostAssetCandidates("aarch64-apple-darwin")); !reflect.DeepEqual(got, []string{
		"codex-code-mode-host-aarch64-apple-darwin.tar.gz"}) {
		t.Fatal(got)
	}
	win := codeModeHostAssetCandidates("x86_64-pc-windows-msvc")
	if got := names(win); !reflect.DeepEqual(got, []string{"codex-code-mode-host-x86_64-pc-windows-msvc.exe.zip"}) || win[0].Format != formatZip {
		t.Fatal(got)
	}
}

func TestCodeModeHostIsRequiredFromCodex0147(t *testing.T) {
	cases := map[string]bool{"0.146.1": false, "0.147.0": true, "0.148.0-beta.1": true, "1.0.0": true, "unknown": false, "v0.150.0": true}
	for v, want := range cases {
		if got := codexRequiresCodeModeHost(v); got != want {
			t.Errorf("%s: got %v", v, got)
		}
	}
}

// spool writes data to a TempFile, as download does with a response body.
func spool(t *testing.T, data []byte) *platform.TempFile {
	t.Helper()
	f, err := platform.SpoolToTemp(t.TempDir(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func content(t *testing.T, f *platform.TempFile) string {
	t.Helper()
	if f == nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestExtractZipEntryFindsHost(t *testing.T) {
	z := spool(t, makeZip(t, [2]string{"codex-code-mode-host-x86_64-pc-windows-msvc.exe", "HOST_BYTES"}, [2]string{"README.txt", "ignore"}))
	got, err := extractEntry(z, true, t.TempDir(), "codex-code-mode-host-x86_64-pc-windows-msvc.exe")
	if err != nil || content(t, got) != "HOST_BYTES" {
		t.Fatal(err)
	}
	if _, err := extractEntry(z, true, t.TempDir(), "missing"); err == nil || err.Error() != "File 'missing' not found in zip archive" {
		t.Fatal(err)
	}
}

func TestBubblewrapInstallHintMentionsPackageManager(t *testing.T) {
	hint := bubblewrapInstallHint()
	if !strings.Contains(strings.ToLower(hint), "bubblewrap") {
		t.Fatal(hint)
	}
	if !strings.Contains(hint, "apt") && !strings.Contains(hint, "dnf") && !strings.Contains(hint, "pacman") && !strings.Contains(hint, "package manager") {
		t.Fatal(hint)
	}
}

func TestExtractTarGzEntryFindsBwrap(t *testing.T) {
	archive := spool(t, makeTarGz(t, [2]string{"dist/bwrap-aarch64-unknown-linux-musl", "BWRAP_BYTES"}))
	got, err := extractEntry(archive, false, t.TempDir(), "bwrap-aarch64-unknown-linux-musl")
	if err != nil || content(t, got) != "BWRAP_BYTES" {
		t.Fatal(err)
	}
	if _, err := extractEntry(archive, false, t.TempDir(), "codex-x"); err == nil || err.Error() != "File 'codex-x' not found in tar.gz archive" {
		t.Fatal(err)
	}
}

func TestExtractWindowsZipIncludesSandboxHelpers(t *testing.T) {
	z := makeZip(t,
		[2]string{"codex-x86_64-pc-windows-msvc.exe", "MAIN"},
		[2]string{"Codex-Windows-Sandbox-Setup.exe", "SETUP"},
		[2]string{"codex-command-runner.exe", "RUNNER"},
		[2]string{"../codex-command-runner.exe", "ESCAPE"},
		[2]string{"README.txt", "ignore me"})
	main, helpers, err := extractWindowsZip(spool(t, z), "x86_64-pc-windows-msvc", t.TempDir())
	if err != nil || content(t, main) != "MAIN" {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, h := range helpers {
		got[h.FileName] = content(t, h.TempFile)
	}
	want := map[string]string{"codex-windows-sandbox-setup.exe": "SETUP", "codex-command-runner.exe": "RUNNER"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestExtractWindowsZipRequiresMainBinary(t *testing.T) {
	z := makeZip(t, [2]string{"codex-windows-sandbox-setup.exe", "SETUP"})
	_, _, err := extractWindowsZip(spool(t, z), "x86_64-pc-windows-msvc", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "codex-x86_64-pc-windows-msvc.exe") {
		t.Fatal(err)
	}
}

func TestExtractWindowsZipToleratesMissingHelpers(t *testing.T) {
	z := spool(t, makeZip(t, [2]string{"codex-x86_64-pc-windows-msvc.exe", "MAIN"}))
	main, helpers, err := extractWindowsZip(z, "x86_64-pc-windows-msvc", t.TempDir())
	if err != nil || content(t, main) != "MAIN" || len(helpers) != 0 {
		t.Fatal(helpers, err)
	}
}

func TestAuthPathsPreferWSLHomeWhenBinaryIsUnixPath(t *testing.T) {
	paths := buildAuthPaths("", `C:\Users\alice`, "/home/alice", true, "Ubuntu", "/home/alice/.local/share/jean/codex-cli/codex")
	if paths[0] != `\\wsl.localhost\Ubuntu\home\alice\.config\codex\auth.json` ||
		paths[1] != `\\wsl.localhost\Ubuntu\home\alice\.codex\auth.json` {
		t.Fatal(paths)
	}
	found := false
	for _, p := range paths {
		found = found || p == filepath.Join(`C:\Users\alice`, ".codex", "auth.json")
	}
	if !found {
		t.Fatal(paths)
	}
}

func TestAuthPathsUseHostPathsWhenBinaryIsNotUnixPath(t *testing.T) {
	paths := buildAuthPaths("", `C:\Users\alice`, "/home/alice", true, "Ubuntu", `C:\Users\alice\AppData\Local\jean\codex-cli\codex.exe`)
	want := []string{
		filepath.Join(`C:\Users\alice`, ".config", "codex", "auth.json"),
		filepath.Join(`C:\Users\alice`, ".codex", "auth.json"),
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatal(paths)
	}
}

func TestAuthPathsCodexHomeComesFirst(t *testing.T) {
	paths := buildAuthPaths(" /custom ", "/home/bob", "", false, "", "/usr/bin/codex")
	want := []string{filepath.Join("/custom", "auth.json"), "/home/bob/.config/codex/auth.json", "/home/bob/.codex/auth.json"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatal(paths)
	}
}

func TestCodexAssetCandidatesUseMuslForLinux(t *testing.T) {
	if got := candidateNames(codexAssetCandidates("x86_64-unknown-linux-musl")); !reflect.DeepEqual(got, []string{
		"codex-x86_64-unknown-linux-musl.tar.gz", "codex-x86_64-unknown-linux-gnu.tar.gz"}) {
		t.Fatal(got)
	}
	if got := candidateNames(codexAssetCandidates("aarch64-unknown-linux-musl")); !reflect.DeepEqual(got, []string{
		"codex-aarch64-unknown-linux-musl.tar.gz", "codex-aarch64-unknown-linux-gnu.tar.gz"}) {
		t.Fatal(got)
	}
	if got := candidateNames(codexAssetCandidates("x86_64-pc-windows-msvc")); !reflect.DeepEqual(got, []string{"codex-x86_64-pc-windows-msvc.exe.zip"}) {
		t.Fatal(got)
	}
}

func release(tag string, assets ...string) githubRelease {
	r := githubRelease{TagName: tag, PublishedAt: "2026-05-08T23:09:55Z"}
	for _, a := range assets {
		r.Assets = append(r.Assets, githubAsset{Name: a, BrowserDownloadURL: "https://example.com/" + a})
	}
	return r
}

func TestReleaseAssetFilterAcceptsMatchingPlatformAssetOnly(t *testing.T) {
	releases := []githubRelease{
		release("rust-v0.130.0", "codex-x86_64-unknown-linux-musl.tar.gz"),
		release("rust-v0.129.0", "codex-aarch64-apple-darwin.tar.gz"),
	}
	versions := versionsFromReleases(releases, candidateNames(codexAssetCandidates("x86_64-unknown-linux-musl")))
	if len(versions) != 1 || versions[0].Version != "0.130.0" || versions[0].TagName != "rust-v0.130.0" {
		t.Fatal(versions)
	}
}

func TestReleaseAssetLookupPrefersFirstMatchingCandidate(t *testing.T) {
	r := release("rust-v0.130.0", "codex-x86_64-unknown-linux-gnu.tar.gz", "codex-x86_64-unknown-linux-musl.tar.gz")
	got, ok := findMatchingAssetURL(r, candidateNames(codexAssetCandidates("x86_64-unknown-linux-musl")))
	if !ok || got != "https://example.com/codex-x86_64-unknown-linux-musl.tar.gz" {
		t.Fatal(got)
	}
}

func TestLatestVersionSkipsReleasesWithoutPlatformAsset(t *testing.T) {
	releases := []githubRelease{
		release("rust-v0.131.0", "codex-aarch64-apple-darwin.tar.gz"),
		release("rust-v0.130.0", "codex-x86_64-unknown-linux-musl.tar.gz"),
	}
	if v, ok := latestVersionFromReleases(releases, candidateNames(codexAssetCandidates("x86_64-unknown-linux-musl"))); !ok || v != "0.130.0" {
		t.Fatal(v)
	}
}

func TestAssetLookupSkipsSameVersionReleaseForAnotherPackage(t *testing.T) {
	releases := []githubRelease{
		release("python-v0.154.0", "codex-python-0.154.0.tar.gz"),
		release("rust-v0.154.0", "codex-x86_64-unknown-linux-musl.tar.gz"),
	}
	u, c, err := findReleaseAsset(releases, "0.154.0", codexAssetCandidates("x86_64-unknown-linux-musl"))
	if err != nil || u != "https://example.com/codex-x86_64-unknown-linux-musl.tar.gz" || c.Name != "codex-x86_64-unknown-linux-musl.tar.gz" {
		t.Fatal(u, c, err)
	}
	_, _, err = findReleaseAsset(releases[:1], "0.154.0", codexAssetCandidates("x86_64-unknown-linux-musl"))
	if err == nil || err.Error() != "Assets [codex-x86_64-unknown-linux-musl.tar.gz, codex-x86_64-unknown-linux-gnu.tar.gz] not found in releases python-v0.154.0" {
		t.Fatal(err)
	}
	if _, _, err = findReleaseAsset(releases, "9.9.9", nil); err == nil || err.Error() != "Release for version 9.9.9 not found" {
		t.Fatal(err)
	}
}

func TestLatestVersionUsesWSLLinuxTarget(t *testing.T) {
	releases := []githubRelease{
		release("rust-v0.131.0", "codex-x86_64-pc-windows-msvc.exe.zip"),
		release("rust-v0.130.0", "codex-x86_64-unknown-linux-musl.tar.gz"),
	}
	target, err := targetForWSLArch(true, "linux-x64")
	if err != nil || target != "x86_64-unknown-linux-musl" {
		t.Fatal(target, err)
	}
	if v, _ := latestVersionFromReleases(releases, candidateNames(codexAssetCandidates(target))); v != "0.130.0" {
		t.Fatal(v)
	}
	if _, err := targetForWSLArch(true, ""); err == nil || err.Error() != "Unsupported WSL architecture (expected x86_64 or aarch64)" {
		t.Fatal(err)
	}
}

func TestExtractVersionFromTag(t *testing.T) {
	for tag, want := range map[string]string{"v0.104.0": "0.104.0", "rust-v0.104.0": "0.104.0", "codex-v0.116.0-alpha.12": "0.116.0-alpha.12", "nightly": "nightly"} {
		if got := extractVersionFromTag(tag); got != want {
			t.Errorf("%s: %s", tag, got)
		}
	}
}

func TestAppServerWeeklyOnlyPrimaryMapsToWeekly(t *testing.T) {
	snap, err := usageSnapshotFromAppServerRateLimits(json.RawMessage(`{"rateLimits":{"primary":{"usedPercent":9,"windowDurationMins":10080,"resetsAt":1772023891},"secondary":null,"planType":"plus"}}`), 1771450000)
	if err != nil || snap.Session != nil || snap.Weekly == nil || snap.Weekly.UsedPercent != 9 {
		t.Fatal(snap, err)
	}
}

func TestAppServerRateLimitsMapToUsageSnapshot(t *testing.T) {
	snap, err := usageSnapshotFromAppServerRateLimits(json.RawMessage(`{"rateLimits":{
		"limitId":"codex","limitName":null,
		"primary":{"usedPercent":23,"windowDurationMins":300,"resetsAt":1771456509},
		"secondary":{"usedPercent":15,"windowDurationMins":10080,"resetsAt":1772023891},
		"credits":{"hasCredits":true,"unlimited":false,"balance":"12.5"},
		"planType":"plus","rateLimitReachedType":"rate_limit_reached"}}`), 1771450000)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(snap)
	want := `{"planType":"plus","session":{"usedPercent":23,"resetsAt":1771456509,"limitWindowSeconds":18000},` +
		`"weekly":{"usedPercent":15,"resetsAt":1772023891,"limitWindowSeconds":604800},"reviews":null,` +
		`"creditsRemaining":12.5,"rateLimitReachedType":"rate_limit_reached","modelLimits":[],"fetchedAt":1771450000}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if _, err := usageSnapshotFromAppServerRateLimits(json.RawMessage(`{}`), 1); err == nil ||
		err.Error() != "Failed to parse Codex rate limits notification payload: missing field `rateLimits`" {
		t.Fatal(err)
	}
}

func TestUsageSnapshotFromResponseUsesHeadersAndModelLimits(t *testing.T) {
	h := http.Header{}
	h.Set("x-codex-primary-used-percent", "42.5")
	h.Set("x-codex-credits-balance", "3")
	body := `{
		"plan_type":"pro",
		"rate_limit":{
			"primary_window":{"used_percent":10,"reset_after_seconds":"100","limit_window_seconds":18000},
			"secondary_window":{"used_percent":"7","reset_at":2000,"limit_window_seconds":604800}},
		"code_review_rate_limit":{"primary_window":{"used_percent":1.5,"reset_at":5}},
		"additional_rate_limits":[
			{"limit_name":"GPT-5.1-Codex-Max","rate_limit":{"primary_window":{"used_percent":3,"limit_window_seconds":604800}}},
			{"limit_name":"gpt-empty","rate_limit":{"primary_window":{"limit_window_seconds":1}}},
			{"rate_limit":null}],
		"credits":{"balance":99}}`
	snap, err := usageSnapshotFromResponse(h, body, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Session.UsedPercent != 42.5 || *snap.Session.ResetsAt != 1100 || *snap.Session.LimitWindowSeconds != 18000 {
		t.Fatalf("session %+v", snap.Session)
	}
	if snap.Weekly.UsedPercent != 7 || *snap.Weekly.ResetsAt != 2000 {
		t.Fatalf("weekly %+v", snap.Weekly)
	}
	if snap.Reviews.UsedPercent != 1.5 || *snap.CreditsRemaining != 3 || *snap.PlanType != "pro" {
		t.Fatalf("%+v", snap)
	}
	if len(snap.ModelLimits) != 1 || snap.ModelLimits[0].Label != "5.1-Max" || snap.ModelLimits[0].Session != nil || snap.ModelLimits[0].Weekly.UsedPercent != 3 {
		t.Fatalf("%+v", snap.ModelLimits)
	}
	if _, err := usageSnapshotFromResponse(h, "<html>", 1); err == nil || !strings.Contains(err.Error(), "Body starts with: <html>") {
		t.Fatal(err)
	}
}

func TestCodexAuthTimestampFormatsLikeChronoAutoSi(t *testing.T) {
	base := time.Date(2026, 10, 25, 17, 29, 27, 0, time.UTC)
	cases := map[int]string{0: "2026-10-25T17:29:27Z", 123_000_000: "2026-10-25T17:29:27.123Z", 123_456_000: "2026-10-25T17:29:27.123456Z", 1: "2026-10-25T17:29:27.000000001Z"}
	for ns, want := range cases {
		got := codexAuthTimestamp(base.Add(time.Duration(ns)))
		if got != want {
			t.Errorf("%d: %s", ns, got)
		}
		if parsed, err := time.Parse(time.RFC3339Nano, got); err != nil || !parsed.Equal(base.Add(time.Duration(ns))) {
			t.Errorf("%s does not round-trip: %v", got, err)
		}
	}
}

func TestNormalizeLastRefresh(t *testing.T) {
	a := authFile{LastRefresh: core.Ptr("1792949367")}
	if !normalizeLastRefresh(&a) || *a.LastRefresh != "2026-10-25T17:29:27Z" {
		t.Fatal(*a.LastRefresh)
	}
	for _, v := range []string{"2026-10-25T17:29:27Z", "", "not-a-date", "99999999999999999999"} {
		a := authFile{LastRefresh: core.Ptr(v)}
		if normalizeLastRefresh(&a) || *a.LastRefresh != v {
			t.Errorf("%q changed", v)
		}
	}
	if normalizeLastRefresh(&authFile{}) {
		t.Fatal("nil last_refresh changed")
	}
}

func TestReadAuthFileRepairsEpochLastRefreshOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	os.WriteFile(path, []byte(`{"auth_mode":"chatgpt","tokens":{"access_token":"a","refresh_token":"r"},"last_refresh":"1792949367"}`), 0o600)
	_, a, err := readAuthFile(path)
	if err != nil || *a.LastRefresh != "2026-10-25T17:29:27Z" {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var onDisk map[string]any
	json.Unmarshal(data, &onDisk)
	if onDisk["last_refresh"] != "2026-10-25T17:29:27Z" || onDisk["auth_mode"] != "chatgpt" ||
		onDisk["tokens"].(map[string]any)["refresh_token"] != "r" {
		t.Fatal(string(data))
	}
	if !strings.HasPrefix(string(data), "{\n  \"tokens\": {") {
		t.Fatalf("want pretty JSON with tokens first, got %s", data)
	}
}

func TestReadAuthFileDoesNotRewriteValidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	original := `{"last_refresh":"2026-10-25T17:29:27.123456Z"}`
	os.WriteFile(path, []byte(original), 0o600)
	if _, _, err := readAuthFile(path); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != original {
		t.Fatal(string(data))
	}
}

func TestParseAuthPayloadAcceptsHex(t *testing.T) {
	a, ok := parseAuthPayload("0x" + "7b22746f6b656e73223a7b226163636573735f746f6b656e223a2261227d7d")
	if !ok || *a.Tokens.AccessToken != "a" {
		t.Fatal(ok)
	}
}

func TestParseServerStatusList(t *testing.T) {
	servers := parseServerStatusList(json.RawMessage(`{"data":[
		{"name":"codex_apps","authStatus":"bearerToken","httpOrigin":"https://chatgpt.com","tools":{"a":{}}},
		{"name":"linear","authStatus":"notLoggedIn","pluginId":"linear@m","tools":{}},
		{"name":"local","authStatus":"unsupported","tools":{}},
		{"name":"oauth","authStatus":"oAuth"},
		"junk"]}`))
	type row struct {
		scope, target string
		status        mcp.HealthStatus
	}
	got := []row{}
	for _, s := range servers {
		got = append(got, row{s.Scope, s.Target, *s.Status})
	}
	want := []row{
		{"apps", "https://chatgpt.com", mcp.Connected},
		{"plugin", "", mcp.NeedsAuthentication},
		{"cli", "", mcp.Unknown},
		{"cli", "", mcp.Authenticated},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestCollectFromTOMLDiscoversServers(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.toml")
	os.WriteFile(config, []byte(`model = "gpt-5"
[mcp_servers.clickup]
url = "https://mcp.clickup.com/mcp"

[mcp_servers.fs]
command = "/usr/bin/fs-server"
args = ["--root", "/home"]
env = { TOKEN = "x" }
enabled = false
`), 0o644)
	servers := collectFromTOML(config, "user", nil, map[string]bool{"taken": true})
	if len(servers) != 2 {
		t.Fatal(servers)
	}
	if servers[0].Name != "clickup" || servers[0].Disabled || string(servers[0].Config) != `{"url":"https://mcp.clickup.com/mcp"}` {
		t.Fatalf("%+v %s", servers[0], servers[0].Config)
	}
	if servers[1].Name != "fs" || !servers[1].Disabled || servers[1].Backend != "codex" ||
		string(servers[1].Config) != `{"args":["--root","/home"],"command":"/usr/bin/fs-server","env":{"TOKEN":"x"}}` {
		t.Fatalf("%+v %s", servers[1], servers[1].Config)
	}

	// A project entry shadows the user entry with the same name.
	again := collectFromTOML(config, "user", nil, map[string]bool{"fs": true})
	if len(again) != 1 || again[0].Name != "clickup" {
		t.Fatal(again)
	}

	// A wrongly typed field fails the whole file.
	os.WriteFile(config, []byte("[mcp_servers.bad]\ncommand = 1\n[mcp_servers.ok]\nurl = \"u\"\n"), 0o644)
	if got := collectFromTOML(config, "user", nil, map[string]bool{}); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestMCPServersProjectScopeWins(t *testing.T) {
	home, wt := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	os.MkdirAll(filepath.Join(wt, ".codex"), 0o755)
	os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte("[mcp_servers.a]\nurl = \"user\"\n[mcp_servers.b]\nurl = \"user\"\n"), 0o644)
	os.WriteFile(filepath.Join(wt, ".codex", "config.toml"), []byte("[mcp_servers.a]\nurl = \"project\"\n"), 0o644)
	got := MCPServers(wt)
	if len(got) != 2 || got[0].Scope != "project" || string(got[0].Config) != `{"url":"project"}` || got[1].Name != "b" || got[1].Scope != "user" {
		t.Fatal(got)
	}
}
