package claude

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func u64(n uint64) *uint64 { return &n }
func str(s string) *string { return &s }
func win(pct float64, reset uint64) *UsageWindow {
	return &UsageWindow{UsedPercent: pct, ResetsAt: u64(reset)}
}

// isolate points HOME and the cache dir at a temp dir and returns a runtime
// rooted in another one.
func isolate(t *testing.T) (*core.Runtime, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt, home
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestExtractVersionNumber(t *testing.T) {
	for in, want := range map[string]string{
		"1.0.28":               "1.0.28",
		"v1.0.28":              "1.0.28",
		"Claude CLI 1.0.28":    "1.0.28",
		"2.1.69 (Claude Code)": "2.1.69",
		"no version here":      "no version here",
	} {
		if got := extractVersionNumber(in); got != want {
			t.Errorf("extractVersionNumber(%q) = %q, want %q", in, got, want)
		}
	}
	if supportsAuthCommand(str("0.2.9")) || !supportsAuthCommand(str("1.0.16")) || supportsAuthCommand(nil) {
		t.Error("supportsAuthCommand must be true only for major >= 1")
	}
}

func TestWSLCredentialsPathUsesWSLHome(t *testing.T) {
	for _, home := range []string{"/home/alice", "/home/alice/"} {
		if got := wslCredentialsPath(home); got != "/home/alice/.claude/.credentials.json" {
			t.Errorf("wslCredentialsPath(%q) = %q", home, got)
		}
	}
}

func TestCredentialsHaveAccessTokenOnlyWhenOAuthTokenExists(t *testing.T) {
	var c credentialsFileData
	if c.hasAccessToken() {
		t.Fatal("empty credentials have no token")
	}
	c.ClaudeAiOauth = &oauthCredentials{AccessToken: str("token")}
	if !c.hasAccessToken() {
		t.Fatal("token not detected")
	}
}

func TestProcessEnvDetectsThirdPartyProvider(t *testing.T) {
	for _, key := range nonOAuthAuthEnvKeys {
		t.Setenv(key, "")
	}
	if processEnvProvidesAuth() {
		t.Fatal("no env set")
	}
	t.Setenv("CLAUDE_CODE_USE_FOUNDRY", "1")
	if !processEnvProvidesAuth() {
		t.Fatal("CLAUDE_CODE_USE_FOUNDRY=1 provides auth")
	}
}

func TestAuthEnvValueEnabledRejectsFalseyValues(t *testing.T) {
	for _, v := range []string{"1", "true", "sk-ant-123"} {
		if !authEnvValueEnabled(v) {
			t.Errorf("%q should be enabled", v)
		}
	}
	for _, v := range []string{"", " ", "0", "false", "FALSE", "no", "off"} {
		if authEnvValueEnabled(v) {
			t.Errorf("%q should be disabled", v)
		}
	}
}

func TestSettingsAuth(t *testing.T) {
	for _, raw := range []string{
		`{"env":{"CLAUDE_CODE_USE_BEDROCK":"1","AWS_REGION":"us-east-1"}}`,
		`{"env":{"CLAUDE_CODE_USE_VERTEX":"true"}}`,
		`{"env":{"CLAUDE_CODE_USE_FOUNDRY":"1"}}`,
		`{"env":{"ANTHROPIC_AUTH_TOKEN":"tok"}}`,
		`{"env":{"ANTHROPIC_API_KEY":"sk-ant"}}`,
		`{"apiKeyHelper":"~/bin/get-key.sh"}`,
	} {
		if !settingsProvideAuth([]byte(raw)) {
			t.Errorf("%s should provide auth", raw)
		}
	}
	for _, raw := range []string{
		`{}`,
		`not json`,
		`{"apiKeyHelper":"  "}`,
		`{"env":{"CLAUDE_CODE_USE_BEDROCK":"0","ANTHROPIC_API_KEY":""}}`,
		`{"env":{"ANTHROPIC_BASE_URL":"https://example.com"}}`,
	} {
		if settingsProvideAuth([]byte(raw)) {
			t.Errorf("%s should not provide auth", raw)
		}
	}
}

func TestTokenNeedsRefresh(t *testing.T) {
	const now = uint64(1_700_000_000_000)
	if tokenNeedsRefresh(&oauthCredentials{AccessToken: str("a"), RefreshToken: str("r")}, now) {
		t.Error("missing expiresAt must not force a refresh")
	}
	if !tokenNeedsRefresh(&oauthCredentials{ExpiresAt: u64(now + 60_000)}, now) {
		t.Error("1 minute left needs a refresh")
	}
	if tokenNeedsRefresh(&oauthCredentials{ExpiresAt: u64(now + 30*60*1000)}, now) {
		t.Error("30 minutes left needs no refresh")
	}
	if !tokenNeedsRefresh(&oauthCredentials{ExpiresAt: u64(now/1000 + 60)}, now) {
		t.Error("legacy seconds form must still work")
	}
}

func TestUsageBodyParsesRFC3339AndEpochResetsAt(t *testing.T) {
	body := `{
		"five_hour": {"utilization": 27.0, "resets_at": "2026-09-25T20:00:00.396935+00:00"},
		"seven_day": {"utilization": "1", "resets_at": 1790366400},
		"seven_day_sonnet": {"utilization": null, "resets_at": 1},
		"extra_usage": {"is_enabled": true, "used_credits": "12.5", "monthly_limit": 50}
	}`
	s, err := usageSnapshotFromBody([]byte(body), str("max"), str("default_claude_max_20x"), 7)
	if err != nil {
		t.Fatal(err)
	}
	want := UsageSnapshot{
		PlanType: str("max"), PlanTier: str("default_claude_max_20x"),
		Session: win(27, 1790366400), Weekly: win(1, 1790366400),
		ExtraUsageSpent: ptrF(12.5), ExtraUsageLimit: ptrF(50), FetchedAt: 7,
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("got %+v\nwant %+v", s, want)
	}

	disabled, _ := usageSnapshotFromBody([]byte(`{"extra_usage":{"is_enabled":false,"used_credits":1}}`), nil, nil, 0)
	if disabled.ExtraUsageSpent != nil {
		t.Error("disabled extra usage must be hidden")
	}
	if _, err := usageSnapshotFromBody([]byte("<html>"), nil, nil, 0); err == nil || !strings.Contains(err.Error(), "Body starts with: <html>") {
		t.Errorf("parse error = %v", err)
	}
}

func ptrF(f float64) *float64 { return &f }

func TestRateLimitWindowConvertsFractionToPercent(t *testing.T) {
	var msg struct {
		Info struct {
			Windows map[string]json.RawMessage `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	raw := `{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{
		"five_hour":{"utilization":0.33,"resetsAt":1790348400},
		"seven_day":{"utilization":0.18,"resetsAt":1790510400}}}}`
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatal(err)
	}
	session := rateLimitWindow(msg.Info.Windows, "five_hour")
	if session == nil || session.UsedPercent < 32.999 || session.UsedPercent > 33.001 || *session.ResetsAt != 1790348400 {
		t.Fatalf("session = %+v", session)
	}
	if rateLimitWindow(msg.Info.Windows, "seven_day_sonnet") != nil {
		t.Fatal("missing window must be nil")
	}
}

func TestDropExpiredWindowsHidesWindowsPastTheirReset(t *testing.T) {
	s := dropExpiredWindows(UsageSnapshot{
		Session:      win(36, 1_000),
		Weekly:       win(36, 2_000),
		SonnetWeekly: &UsageWindow{UsedPercent: 36},
	}, 1_000)
	if s.Session != nil || !reflect.DeepEqual(s.Weekly, win(36, 2_000)) || !reflect.DeepEqual(s.SonnetWeekly, &UsageWindow{UsedPercent: 36}) {
		t.Fatalf("got %+v", s)
	}
}

func TestMergeUsageWindowNeverRegressesWithinSameWindow(t *testing.T) {
	cases := []struct{ cached, incoming, want *UsageWindow }{
		{win(30, 100), win(20, 100), win(30, 100)}, // replayed older event
		{win(30, 100), win(35, 100), win(35, 100)}, // newer data
		{win(90, 100), win(1, 200), win(1, 200)},   // new window
		{win(1, 200), win(90, 100), win(1, 200)},   // older window ignored
		{nil, win(5, 100), win(5, 100)},
		{win(5, 100), nil, win(5, 100)},
	}
	for i, c := range cases {
		if got := mergeUsageWindow(c.cached, c.incoming); !reflect.DeepEqual(got, c.want) {
			t.Errorf("case %d: got %+v, want %+v", i, got, c.want)
		}
	}
}

func TestUsageCacheFreshnessRequiresRecentAPIFetch(t *testing.T) {
	const now = 10_000
	entry := func(cached, api uint64) usageCacheEntry { return usageCacheEntry{CachedAt: cached, APIFetchedAt: api} }
	checks := []struct {
		e    usageCacheEntry
		want bool
	}{
		{entry(now-60, now-60), true},
		{entry(now-60, now-20*60), true}, // run events keep it fresh
		{entry(now-60, now-31*60), false},
		{entry(now-6*60, now-6*60), false},
		{entry(now, 0), false}, // seeded only from runs
	}
	for i, c := range checks {
		if got := usageCacheFresh(c.e, now); got != c.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}

func TestUsageSnapshotWithoutPlanTierStillParses(t *testing.T) {
	var s UsageSnapshot
	raw := `{"planType":"max","session":null,"weekly":null,"sonnetWeekly":null,"extraUsageSpent":null,"extraUsageLimit":null,"fetchedAt":1}`
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	if *s.PlanType != "max" || s.PlanTier != nil {
		t.Fatalf("got %+v", s)
	}
}

func TestOAuthCredentialsRoundtripPreservesUnknownFields(t *testing.T) {
	raw := `{
		"claudeAiOauth": {
			"accessToken": "a", "refreshToken": "r", "expiresAt": 1700000000000,
			"subscriptionType": "pro", "scopes": ["user:profile", "user:inference"],
			"rateLimitTier": "default_claude_ai", "customFutureField": {"nested": true}
		},
		"otherTopLevel": 1
	}`
	parsed, err := parseCredentials([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	o := parsed.ClaudeAiOauth
	if *o.AccessToken != "a" || *o.SubscriptionType != "pro" || *o.ExpiresAt != 1700000000000 || !oauthHasUsageScope(o) {
		t.Fatalf("parsed %+v", o)
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	_ = json.Unmarshal(out, &back)
	oauth := back["claudeAiOauth"].(map[string]any)
	if oauth["customFutureField"].(map[string]any)["nested"] != true || back["otherTopLevel"] != float64(1) || oauth["refreshToken"] != "r" {
		t.Fatalf("roundtrip lost fields: %s", out)
	}
	// String-encoded expiresAt is accepted, like de_opt_u64.
	again, _ := parseCredentials([]byte(`{"claudeAiOauth":{"expiresAt":"42"}}`))
	if *again.ClaudeAiOauth.ExpiresAt != 42 {
		t.Fatal("string expiresAt")
	}
}

func TestOAuthHasUsageScopeDetectsMissingProfile(t *testing.T) {
	if oauthHasUsageScope(&oauthCredentials{Scopes: &[]string{"user:inference"}}) {
		t.Error("missing user:profile")
	}
	if !oauthHasUsageScope(&oauthCredentials{Scopes: &[]string{"user:profile", "user:inference"}}) {
		t.Error("has user:profile")
	}
	if !oauthHasUsageScope(&oauthCredentials{}) {
		t.Error("credentials without scopes are allowed")
	}
}

func TestParsesOnlyExternalServersFromMCPList(t *testing.T) {
	output := "Checking MCP server health…\n\n" +
		"claude.ai Gmail: https://gmailmcp.googleapis.com/mcp/v1 - ! Needs authentication\n" +
		"plugin:tools:search: npx -y search-mcp - ✔ Connected\n" +
		"agent-browser: /bin/agent-browser mcp - ✔ Connected\n" +
		"notion: https://mcp.notion.com/mcp (HTTP) - ✔ Connected"
	want := []mcp.ExternalServer{
		{Name: "claude.ai Gmail", Target: "https://gmailmcp.googleapis.com/mcp/v1", Scope: "claude.ai"},
		{Name: "plugin:tools:search", Target: "npx -y search-mcp", Scope: "plugin"},
	}
	if got := ParseExternalServers(output); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestMCPServersPrecedenceAndOrder(t *testing.T) {
	_, home := isolate(t)
	wt := t.TempDir()
	writeFile(t, filepath.Join(home, ".claude.json"), fmt.Sprintf(`{
		"mcpServers": {"zeta": {"command": "z"}, "shared": {"command": "user"}},
		"projects": {%q: {"mcpServers": {"shared": {"command": "local", "disabled": true}}}}
	}`, wt+"/"))
	writeFile(t, filepath.Join(wt, ".mcp.json"), `{"mcpServers": {"shared": {"command": "project"}, "proj": {"url": "http://x?a=1&b=2", "b": 1, "a": 2}}}`)

	got := MCPServers(wt)
	var summary []string
	for _, s := range got {
		summary = append(summary, fmt.Sprintf("%s/%s/%v/%s", s.Name, s.Scope, s.Disabled, s.Config))
	}
	want := []string{
		`shared/local/true/{"command":"local","disabled":true}`,
		`proj/project/false/{"a":2,"b":1,"url":"http://x?a=1&b=2"}`,
		`zeta/user/false/{"command":"z"}`,
	}
	if !reflect.DeepEqual(summary, want) {
		t.Fatalf("got %q\nwant %q", summary, want)
	}
	if user := MCPServers(""); len(user) != 2 || user[0].Name != "shared" || user[0].Scope != "user" {
		t.Fatalf("without worktree: %+v", user)
	}
}

func TestResolveBinary(t *testing.T) {
	rt, _ := isolate(t)
	bin := t.TempDir()
	fake := filepath.Join(bin, CLIBinaryName())
	writeFile(t, fake, "#!/bin/sh\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if runtime.GOOS == "windows" {
		t.Skip("uses which")
	}

	if got := ResolveBinary(rt); got != fake {
		t.Fatalf("managed missing: got %q, want PATH install %q", got, fake)
	}
	if !ShouldAutoUseSystem(rt) {
		t.Fatal("managed missing and PATH install present should auto-select path")
	}

	writeFile(t, BinaryPath(rt), "#!/bin/sh\n")
	if got := ResolveBinary(rt); got != BinaryPath(rt) {
		t.Fatalf("managed installed: got %q", got)
	}
	if ShouldAutoUseSystem(rt) {
		t.Fatal("managed installed must not auto-select path")
	}

	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"claude_cli_source":"path"}`)
	if got := ResolveBinary(rt); got != fake {
		t.Fatalf("source=path: got %q", got)
	}
}

func TestWireShapes(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{CLIStatus{}, `{"installed":false,"version":null,"path":null,"supports_auth_command":false}`},
		{authFailure("x"), `{"authenticated":false,"error":"x","email":null}`},
		{PathDetection{}, `{"found":false,"path":null,"version":null,"package_manager":null}`},
		{ReleaseInfo{}, `{"version":"","tag_name":"","published_at":"","prerelease":false}`},
		{UsageSnapshot{}, `{"planType":null,"planTier":null,"session":null,"weekly":null,"sonnetWeekly":null,"extraUsageSpent":null,"extraUsageLimit":null,"fetchedAt":0}`},
	} {
		data, _ := json.Marshal(c.v)
		if string(data) != c.want {
			t.Errorf("got %s\nwant %s", data, c.want)
		}
	}
}

// fakeBucket serves a release manifest and binary for version 9.9.9.
func fakeBucket(t *testing.T, binary []byte, checksum string) *httptest.Server {
	t.Helper()
	plat, err := hostPlatform()
	if err != nil {
		t.Skip(err)
	}
	name := "claude"
	if strings.HasPrefix(plat, "win32") {
		name = "claude.exe"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "9.9.9\n") })
	mux.HandleFunc("/9.9.9/manifest.json", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"platforms":{%q:{"checksum":%q}}}`, plat, checksum)
	})
	mux.HandleFunc("/9.9.9/"+plat+"/"+name, func(w http.ResponseWriter, _ *http.Request) { w.Write(binary) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := distBucket
	distBucket = srv.URL
	t.Cleanup(func() { distBucket = old })
	return srv
}

func TestInstallVerifiesChecksumAndWritesManagedBinary(t *testing.T) {
	rt, _ := isolate(t)
	binary := []byte("#!/bin/sh\necho 9.9.9\n")
	sum := sha256.Sum256(binary)
	fakeBucket(t, binary, strings.ToUpper(hex.EncodeToString(sum[:])))

	var stages []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		var p InstallProgress
		if event == installProgressEvent && json.Unmarshal(payload, &p) == nil {
			stages = append(stages, fmt.Sprintf("%s:%d", p.Stage, p.Percent))
		}
	})
	defer unsubscribe()

	if err := Install(context.Background(), rt, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(rt.DataDir, "claude-cli", CLIBinaryName()))
	if err != nil || string(got) != string(binary) {
		t.Fatalf("binary = %q, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(BinaryPath(rt)); info.Mode().Perm() != 0o755 {
			t.Fatalf("mode = %v", info.Mode())
		}
	}
	want := []string{"starting:0", "fetching_manifest:10", "downloading:25", "verifying_checksum:55", "installing:65", "complete:100"}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages = %v", stages)
	}

	if err := Uninstall(rt); err != nil || platform.Exists(CLIDir(rt)) {
		t.Fatalf("uninstall: %v, dir exists %v", err, platform.Exists(CLIDir(rt)))
	}
	if err := Uninstall(rt); err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
}

func TestInstallRejectsChecksumMismatch(t *testing.T) {
	rt, _ := isolate(t)
	fakeBucket(t, []byte("tampered"), strings.Repeat("0", 64))
	err := Install(context.Background(), rt, str("9.9.9"))
	if err == nil || !strings.HasPrefix(err.Error(), "Checksum mismatch: expected "+strings.Repeat("0", 64)+", got ") {
		t.Fatalf("err = %v", err)
	}
	if platform.Exists(BinaryPath(rt)) {
		t.Fatal("binary written despite checksum mismatch")
	}
}

// The real binary is about 300 MB. Install must stream it, or a server with
// 1 GB of memory is OOM-killed (io.ReadAll peaks at about twice the size).
func TestInstallStreamsBinaryWithoutBufferingIt(t *testing.T) {
	rt, _ := isolate(t)
	binary := bytes.Repeat([]byte{0x7f}, 64<<20)
	sum := sha256.Sum256(binary)
	fakeBucket(t, binary, hex.EncodeToString(sum[:]))

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := Install(context.Background(), rt, nil); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Fatalf("Install allocated %d MB for a 64 MB binary", allocated>>20)
	}
	if info, err := os.Stat(BinaryPath(rt)); err != nil || info.Size() != int64(len(binary)) {
		t.Fatalf("binary: %v, %v", info, err)
	}
}

func TestInstallAndUninstallRefuseWhileSessionsRun(t *testing.T) {
	rt, _ := isolate(t)
	registry.RegisterProcess("claude-test-a", os.Getpid())
	t.Cleanup(func() { registry.UnregisterProcess("claude-test-a"); registry.UnregisterProcess("claude-test-b") })
	if err := Install(context.Background(), rt, nil); err == nil || err.Error() != "Cannot install Claude CLI while 1 Claude session is running. Please stop all active sessions first." {
		t.Fatalf("install err = %v", err)
	}
	registry.RegisterProcess("claude-test-b", os.Getpid())
	if err := Uninstall(rt); err == nil || err.Error() != "Cannot uninstall Claude CLI while 2 Claude sessions are running. Please stop all active sessions first." {
		t.Fatalf("uninstall err = %v", err)
	}
}

func TestVersionExists(t *testing.T) {
	fakeBucket(t, nil, "")
	ctx := context.Background()
	if ok, err := VersionExists(ctx, " v9.9.9 "); !ok || err != nil {
		t.Fatalf("9.9.9: %v %v", ok, err)
	}
	if ok, err := VersionExists(ctx, "1.0.0"); ok || err != nil {
		t.Fatalf("404 must be false without error: %v %v", ok, err)
	}
}

func TestSelectReleases(t *testing.T) {
	info := npmPackageInfo{
		Versions: map[string]json.RawMessage{},
		Time:     map[string]string{"1.0.10": "2025-01-10", "created": "x"},
		DistTags: map[string]string{"latest": "1.0.10", "next": "1.1.0"},
	}
	for _, v := range []string{"1.0.2", "1.0.9", "1.0.10", "1.0.8", "1.0.7", "1.0.6", "1.1.0", "1.0.11-beta"} {
		info.Versions[v] = json.RawMessage(`{}`)
	}
	got, err := selectReleases(info)
	if err != nil {
		t.Fatal(err)
	}
	var versions []string
	for _, r := range got {
		versions = append(versions, r.Version)
	}
	if !reflect.DeepEqual(versions, []string{"1.0.10", "1.0.9", "1.0.8", "1.0.7", "1.0.6"}) {
		t.Fatalf("versions = %v", versions)
	}
	if got[0] != (ReleaseInfo{Version: "1.0.10", TagName: "v1.0.10", PublishedAt: "2025-01-10"}) {
		t.Fatalf("first = %+v", got[0])
	}
	if _, err := selectReleases(npmPackageInfo{}); err == nil || err.Error() != "No 'latest' tag found in npm dist-tags" {
		t.Fatalf("err = %v", err)
	}
}

func TestDispatchArgumentErrors(t *testing.T) {
	rt, _ := isolate(t)
	ctx := context.Background()
	if _, err := core.Dispatch(ctx, rt, "check_claude_cli_version_exists", json.RawMessage(`{}`)); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("err = %v", err)
	}
	out, err := core.Dispatch(ctx, rt, "check_claude_cli_version_exists", json.RawMessage(`{"version":" v "}`))
	if err != nil || string(out) != "false" {
		t.Fatalf("blank version: %s %v", out, err)
	}
	if _, err := core.Dispatch(ctx, rt, "install_claude_cli", json.RawMessage(`{"version":5}`)); err == nil || !strings.HasPrefix(err.Error(), "Invalid field 'version'") {
		t.Fatalf("err = %v", err)
	}
}

func TestRecordRateLimitEventUpdatesCache(t *testing.T) {
	isolate(t)
	event := []byte(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{
		"five_hour":{"utilization":0.5,"resetsAt":4000000000}}}}`)
	if !RecordRateLimitEvent(event) {
		t.Fatal("first event changes the cache")
	}
	if RecordRateLimitEvent([]byte(`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{
		"five_hour":{"utilization":0.2,"resetsAt":4000000000}}}}`)) {
		t.Fatal("a replayed lower value must not change the cache")
	}
	if RecordRateLimitEvent([]byte(`{"type":"assistant"}`)) {
		t.Fatal("other events are ignored")
	}
	entry, ok := readUsageCache()
	if !ok || !reflect.DeepEqual(entry.Snapshot.Session, win(50, 4000000000)) || entry.APIFetchedAt != 0 {
		t.Fatalf("cache = %+v", entry)
	}
}

// fakeUsageAPI serves the usage and refresh endpoints.
func fakeUsageAPI(t *testing.T, usage http.HandlerFunc, refresh http.HandlerFunc) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/usage", usage)
	if refresh != nil {
		mux.HandleFunc("/refresh", refresh)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oldUsage, oldRefresh := usageURL, refreshURL
	usageURL, refreshURL = srv.URL+"/usage", srv.URL+"/refresh"
	t.Cleanup(func() { usageURL, refreshURL = oldUsage, oldRefresh; usageCooldownUntil.Store(0) })
}

func TestUsageFetchRefreshesTokenAndCaches(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS reads the real keychain first")
	}
	_, home := isolate(t)
	credPath := filepath.Join(home, ".claude", ".credentials.json")
	writeFile(t, credPath, `{"claudeAiOauth":{"accessToken":"old","refreshToken":"r1","expiresAt":1,"subscriptionType":"max","keep":"me"},"mcpOAuth":{"x":1}}`)

	var usageHits atomic.Int32
	fakeUsageAPI(t, func(w http.ResponseWriter, r *http.Request) {
		usageHits.Add(1)
		if r.Header.Get("Authorization") != "Bearer new" || r.Header.Get("anthropic-beta") != "oauth-2025-04-20" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"five_hour":{"utilization":10,"resets_at":"2099-01-01T00:00:00Z"}}`)
	}, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["refresh_token"] != "r1" || body["grant_type"] != "refresh_token" || body["client_id"] != oauthClientID {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"access_token":"new","refresh_token":"r2","expires_in":3600}`)
	})

	snap, err := UsageWithSource(context.Background(), "ui")
	if err != nil {
		t.Fatal(err)
	}
	if *snap.PlanType != "max" || snap.Session == nil || snap.Session.UsedPercent != 10 {
		t.Fatalf("snapshot = %+v", snap)
	}
	stored, _ := os.ReadFile(credPath)
	creds, _ := parseCredentials(stored)
	if creds.accessToken() != "new" || creds.refreshToken() != "r2" || string(creds.ClaudeAiOauth.Extra["keep"]) != `"me"` || creds.Extra["mcpOAuth"] == nil {
		t.Fatalf("rotated credentials = %s", stored)
	}

	if _, err := UsageWithSource(context.Background(), "ui"); err != nil || usageHits.Load() != 1 {
		t.Fatalf("second fetch should hit the cache: %v, hits %d", err, usageHits.Load())
	}
}

func TestUsageRateLimitedWithoutCache(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS reads the real keychain first")
	}
	_, home := isolate(t)
	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"), `{"claudeAiOauth":{"accessToken":"tok"}}`)
	fakeUsageAPI(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}, nil)
	if _, err := UsageWithSource(context.Background(), "ui"); err == nil || err.Error() != errUsageRateLimited {
		t.Fatalf("err = %v", err)
	}
	if until := usageCooldownUntil.Load(); until < core.NowSecs()+100 {
		t.Fatalf("cooldown not set from Retry-After: %d", until)
	}
}

func TestUsageWithoutCredentials(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS reads the real keychain first")
	}
	isolate(t)
	if _, err := UsageWithSource(context.Background(), "ui"); err == nil || err.Error() != errNoCredentials {
		t.Fatalf("err = %v", err)
	}
}
