package grok

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

// fakeOnPath puts an executable script named name first on PATH.
func fakeOnPath(t *testing.T, name, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fakes need a Unix shell")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

func writePrefs(t *testing.T, rt *core.Runtime, prefs string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(prefs), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestManagedPathPointsToNpmBinDir(t *testing.T) {
	got := managedBinaryPathFromDir("/tmp/jean/grok-cli")
	want := filepath.Join("node_modules", ".bin", managedBinaryName)
	if !strings.HasSuffix(got, want) {
		t.Fatalf("got %q, want suffix %q", got, want)
	}
}

func TestSourcePreference(t *testing.T) {
	cases := map[string]sourcePreference{
		`{}`:                          sourceMissing,
		`not json`:                    sourceMissing,
		`{"grok_cli_source":"path"}`:  sourceExplicitPath,
		`{"grok_cli_source":"jean"}`:  sourceExplicitJean,
		`{"grok_cli_source":null}`:    sourceExplicitJean,
		`{"codex_cli_source":"path"}`: sourceMissing,
	}
	for input, want := range cases {
		if got := sourcePreferenceFromJSON([]byte(input)); got != want {
			t.Errorf("%s: got %v, want %v", input, got, want)
		}
	}
	for _, found := range []bool{true, false} {
		if shouldUseSystemPath(sourceExplicitJean, found) {
			t.Errorf("explicit jean used system path (found=%v)", found)
		}
		if shouldUseSystemPath(sourceExplicitPath, found) != found {
			t.Errorf("explicit path: found=%v", found)
		}
		if shouldUseSystemPath(sourceMissing, found) != found {
			t.Errorf("missing: found=%v", found)
		}
	}
}

func TestResolveBinaryHonorsSourcePreference(t *testing.T) {
	rt := newRuntime(t)
	fake := fakeOnPath(t, "grok", "#!/bin/sh\necho 'grok 1.2.3'\n")

	writePrefs(t, rt, `{"grok_cli_source":"path"}`)
	if got := ResolveBinary(rt); got != fake {
		t.Fatalf("path source: got %q, want %q", got, fake)
	}
	writePrefs(t, rt, `{}`)
	if got := ResolveBinary(rt); got != fake {
		t.Fatalf("missing source: got %q, want %q", got, fake)
	}
	writePrefs(t, rt, `{"grok_cli_source":"jean"}`)
	if got := ResolveBinary(rt); got != cliBinaryPath(rt) {
		t.Fatalf("jean source: got %q, want managed %q", got, cliBinaryPath(rt))
	}

	status := CheckInstalled(rt)
	if status.Installed {
		t.Fatalf("managed binary is missing, got %+v", status)
	}
	writePrefs(t, rt, `{"grok_cli_source":"path"}`)
	status = CheckInstalled(rt)
	if !status.Installed || *status.Path != fake || *status.Version != "1.2.3" {
		t.Fatalf("got %+v", status)
	}
}

func TestChooseAuthMethod(t *testing.T) {
	both := map[string]any{"authMethods": []any{map[string]any{"id": "cached_token"}, map[string]any{"id": "xai.api_key"}}}
	if got, _ := chooseAuthMethodWithAPIKey(both, true); got != "xai.api_key" {
		t.Fatalf("with API key: got %q", got)
	}
	if got, _ := chooseAuthMethodWithAPIKey(both, false); got != "cached_token" {
		t.Fatalf("without API key: got %q", got)
	}
	if _, ok := chooseAuthMethodWithAPIKey(map[string]any{"authMethods": []any{}}, true); ok {
		t.Fatal("no methods should choose nothing")
	}
}

func TestGrokPackage(t *testing.T) {
	cases := map[string]string{
		"":                         "@xai-official/grok@latest",
		"latest":                   "@xai-official/grok@latest",
		" 1.2.3 ":                  "@xai-official/grok@1.2.3",
		"@xai-official/grok@2.0.0": "@xai-official/grok@2.0.0",
	}
	for input, want := range cases {
		if got := grokPackage(input); got != want {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}
}

func TestParseVersion(t *testing.T) {
	if got, _ := parseVersion([]byte("\x1b[1mgrok\x1b[0m v0.2.103\n")); got != "0.2.103" {
		t.Fatalf("got %q", got)
	}
	if got, _ := parseVersion([]byte("dev build\n")); got != "dev build" {
		t.Fatalf("got %q", got)
	}
	if _, ok := parseVersion([]byte("  \n")); ok {
		t.Fatal("blank output has no version")
	}
}

func TestParseRFC3339Secs(t *testing.T) {
	if _, ok := parseRFC3339Secs("2026-07-18T12:43:56.508407459Z"); !ok {
		t.Fatal("Z form did not parse")
	}
	if _, ok := parseRFC3339Secs("2026-07-20T06:53:23.124867+00:00"); !ok {
		t.Fatal("offset form did not parse")
	}
	z, _ := parseRFC3339Secs("2026-07-18T12:00:00Z")
	offset, _ := parseRFC3339Secs("2026-07-18T12:00:00+00:00")
	if z != offset {
		t.Fatalf("Z %d != +00:00 %d", z, offset)
	}
	plusTwo, _ := parseRFC3339Secs("2026-07-18T14:00:00+02:00")
	if plusTwo != z {
		t.Fatalf("+02:00 %d != Z %d", plusTwo, z)
	}
	if got := formatUnixRFC3339(uint64(z)); got != "2026-07-18T12:00:00Z" {
		t.Fatalf("round trip: %q", got)
	}
	if _, ok := parseRFC3339Secs("2026-07-18"); ok {
		t.Fatal("date without time should not parse")
	}
}

func TestSnapshotFromPayloadsMapsBillingAndProducts(t *testing.T) {
	billing := decode(t, `{"config":{
		"currentPeriod":{"type":"USAGE_PERIOD_TYPE_WEEKLY","start":"2026-07-13T06:53:23Z","end":"2026-07-20T06:53:23Z"},
		"creditUsagePercent":72.0,
		"productUsage":[{"product":"GrokBuild","usagePercent":68.0},{"product":"GrokChat","usagePercent":4.0}]}}`)
	user := decode(t, `{"subscriptionTier":"XPremiumPlus","hasGrokCodeAccess":true}`)
	task := decode(t, `{"frequentUsage":1,"frequentLimit":10,"occasionalUsage":"2","occasionalLimit":{"val":30}}`)

	snap := snapshotFromPayloads(billing, user, task, 100)
	if *snap.PlanType != "X Premium+" || snap.Weekly.UsedPercent != 72 || snap.Session.UsedPercent != 68 {
		t.Fatalf("got %+v", snap)
	}
	if len(snap.Products) != 2 || *snap.FrequentUsed != 1 || *snap.OccasionalUsed != 2 || *snap.OccasionalLimit != 30 {
		t.Fatalf("got %+v", snap)
	}
	if !*snap.HasGrokCodeAccess || *snap.PeriodEnd != "2026-07-20T06:53:23Z" || snap.Weekly.ResetsAt == nil {
		t.Fatalf("got %+v", snap)
	}

	empty := snapshotFromPayloads(decode(t, `{}`), nil, nil, 5)
	data, _ := json.Marshal(empty)
	want := `{"planType":null,"weekly":null,"session":null,"products":[],"frequentUsed":null,"frequentLimit":null,"occasionalUsed":null,"occasionalLimit":null,"hasGrokCodeAccess":null,"periodStart":null,"periodEnd":null,"fetchedAt":5}`
	if string(data) != want {
		t.Fatalf("empty snapshot JSON:\n got %s\nwant %s", data, want)
	}
}

func decode(t *testing.T, s string) any {
	t.Helper()
	v, err := decodeJSON([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseModelsOutput(t *testing.T) {
	models := parseModelsOutput([]byte("\nYou are logged in with grok.com.\n\nDefault model: grok-4.5\n\nAvailable models:\n  * grok-4.5 (default)\n"))
	if len(models) != 1 || models[0] != (modelInfo{ID: "grok-4.5", Label: "Grok 4.5", IsDefault: true}) {
		t.Fatalf("got %+v", models)
	}

	models = parseModelsOutput([]byte("Default model: grok-4.7-build-fast\n\nAvailable models:\n  - grok-4.7\n  * grok-4.7-build-fast (default)\n"))
	if models[0].ID != "grok-4.7-build-fast" || models[0].Label != "Grok 4.7 Fast" || !models[0].IsDefault {
		t.Fatalf("got %+v", models)
	}
	if models[1].Label != "Grok 4.7" {
		t.Fatalf("got %+v", models)
	}
	if got := formatModelLabel("grok/grok-code-fast-1"); got != "Grok Code Fast 1" {
		t.Fatalf("got %q", got)
	}
}

func TestFallbackModelsKeep46AsDefault(t *testing.T) {
	models := fallbackModels()
	if models[0].ID != "grok-4.7-build-fast" || models[0].Label != "Grok 4.7 Fast" || models[0].IsDefault {
		t.Fatalf("got %+v", models[0])
	}
	if models[1].ID != "grok-4.7" || models[2].ID != "grok-4.6" || !models[2].IsDefault || models[3].ID != "grok-4.5" {
		t.Fatalf("got %+v", models)
	}
}

func TestListModelsFallsBackWhenCLIFails(t *testing.T) {
	rt := newRuntime(t)
	writePrefs(t, rt, `{"grok_cli_source":"path"}`)
	fakeOnPath(t, "grok", "#!/bin/sh\nexit 1\n")
	models, err := listModels(rt)
	if err != nil || len(models) != 4 {
		t.Fatalf("got %+v, %v", models, err)
	}
}

func TestReleasesFromRegistry(t *testing.T) {
	releases := releasesFromRegistry(map[string]any{
		"dist-tags": map[string]any{"latest": "0.10.0"},
		"versions":  map[string]any{"0.9.1": nil, "0.10.0": nil, "0.10.0-beta.1": nil, "0.2.0": nil},
	})
	var got []string
	for _, r := range releases {
		got = append(got, r.Version+"/"+r.TagName)
	}
	want := "0.10.0/latest 0.10.0-beta.1/0.10.0-beta.1 0.9.1/0.9.1 0.2.0/0.2.0"
	if strings.Join(got, " ") != want {
		t.Fatalf("got %v", got)
	}
	if !releases[1].Prerelease || releases[0].Prerelease {
		t.Fatalf("prerelease flags: %+v", releases)
	}
}

func TestDispatchVersionCommands(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{},"0.9.0":{}}}`))
	}))
	defer server.Close()
	old := npmRegistryURL
	npmRegistryURL = server.URL
	defer func() { npmRegistryURL = old }()

	rt := newRuntime(t)
	ctx := context.Background()
	if _, err := core.Dispatch(ctx, rt, "check_grok_cli_version_exists", json.RawMessage(`{}`)); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("got %v", err)
	}
	out, err := core.Dispatch(ctx, rt, "check_grok_cli_version_exists", json.RawMessage(`{"version":"v1.0.0"}`))
	if err != nil || string(out) != "true" {
		t.Fatalf("got %s, %v", out, err)
	}
	out, err = core.Dispatch(ctx, rt, "get_available_grok_versions", nil)
	if err != nil || !strings.HasPrefix(string(out), `[{"version":"1.0.0","tag_name":"latest","published_at":"","prerelease":false}`) {
		t.Fatalf("got %s, %v", out, err)
	}
	out, err = core.Dispatch(ctx, rt, "get_grok_install_command", nil)
	dir, _ := json.Marshal(filepath.Join(rt.DataDir, "grok-cli"))
	want := `{"command":"npm","args":["install","--prefix",` + string(dir) + `,"@xai-official/grok@latest"],"description":"Install the latest Grok CLI into Jean's managed app-data directory"}`
	if err != nil || string(out) != want {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestUninstallRemovesManagedDir(t *testing.T) {
	rt := newRuntime(t)
	bin := filepath.Join(rt.DataDir, "grok-cli", "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := core.Dispatch(context.Background(), rt, "uninstall_grok_cli", nil); err != nil {
			t.Fatal(err)
		}
	}
	if platform.Exists(filepath.Join(rt.DataDir, "grok-cli")) {
		t.Fatal("grok-cli dir still exists")
	}
}

func TestGetUsageFetchesRefreshesAndCaches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	rt := newRuntime(t)
	writePrefs(t, rt, `{"grok_cli_source":"path"}`)
	fakeOnPath(t, "grok", "#!/bin/sh\necho 'grok 9.8.7'\n")

	var billingCalls int
	var sawVersion, sawRefresh string
	mux := http.NewServeMux()
	mux.HandleFunc("/billing", func(w http.ResponseWriter, r *http.Request) {
		billingCalls++
		sawVersion = r.Header.Get("x-grok-client-version")
		if r.Header.Get("Authorization") != "Bearer fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"config":{"creditUsagePercent":150,"productUsage":[{"name":"chat","usage":"3"}]}}`))
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tier":"SUBSCRIPTION_TIER_SUPER_GROK"}`))
	})
	mux.HandleFunc("/tasks", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sawRefresh = r.Form.Get("grant_type") + ":" + r.Form.Get("refresh_token") + ":" + r.Form.Get("client_id")
		_, _ = w.Write([]byte(`{"access_token":"fresh","refresh_token":"r2","expires_in":3600}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	for ptr, val := range map[*string]string{&billingURL: server.URL + "/billing", &cliUserURL: server.URL + "/user", &taskUsageURL: server.URL + "/tasks"} {
		old := *ptr
		*ptr = val
		defer func() { *ptr = old }()
	}

	authPath := filepath.Join(home, ".grok", "auth.json")
	_ = os.MkdirAll(filepath.Dir(authPath), 0o755)
	auth := `{"https://auth.x.ai/a":{"key":"stale","refresh_token":"r1","expires_at":"2099-01-01T00:00:00Z","token_endpoint":"` + server.URL + `/token"},"https://auth.x.ai/old":{"key":"older","expires_at":"2020-01-01T00:00:00Z"},"other":{"key":"ignored"}}`
	if err := os.WriteFile(authPath, []byte(auth), 0o600); err != nil {
		t.Fatal(err)
	}

	snap, err := GetUsage(context.Background(), rt)
	if err != nil {
		t.Fatal(err)
	}
	if billingCalls != 2 || sawVersion != "9.8.7" || sawRefresh != "refresh_token:r1:"+defaultOIDCClientID {
		t.Fatalf("calls=%d version=%q refresh=%q", billingCalls, sawVersion, sawRefresh)
	}
	if *snap.PlanType != "SuperGrok" || snap.Weekly.UsedPercent != 100 || snap.Session.UsedPercent != 3 || snap.FrequentUsed != nil {
		t.Fatalf("got %+v", snap)
	}

	persisted := decode(t, string(must(os.ReadFile(authPath))))
	entry, _ := lookup(persisted, "https://auth.x.ai/a")
	if key, _ := asString(lookup(entry, "key")); key != "fresh" {
		t.Fatalf("refreshed token not persisted: %v", entry)
	}
	if refresh, _ := asString(lookup(entry, "refresh_token")); refresh != "r2" {
		t.Fatalf("refresh token not persisted: %v", entry)
	}

	// A second call within five minutes is served from the cache.
	if _, err := GetUsage(context.Background(), rt); err != nil || billingCalls != 2 {
		t.Fatalf("cache miss: calls=%d err=%v", billingCalls, err)
	}
}

func TestGetUsageWithoutAuthFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	_, err := GetUsage(context.Background(), newRuntime(t))
	if err == nil || err.Error() != "Grok is not authenticated. Run `grok login` or open Settings → Grok." {
		t.Fatalf("got %v", err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestConvertsMCPConfigsToACP(t *testing.T) {
	servers := MCPConfigToACPServers(`{"mcpServers":{
		"fs":{"command":"npx","args":["-y","server"],"env":{"A":"1"}},
		"remote":{"type":"http","url":"https://example.com/mcp","headers":{"Authorization":"Bearer x"}},
		"sse":{"url":"https://example.com/sse"},
		"oc":{"command":["npx","-y","pkg"]},
		"bad":{"command":42}}}`)
	got := string(compactJSON(servers))
	want := `[{"args":["-y","server"],"command":"npx","env":[{"name":"A","value":"1"}],"name":"fs"},` +
		`{"args":["-y","pkg"],"command":"npx","env":[],"name":"oc"},` +
		`{"headers":[{"name":"Authorization","value":"Bearer x"}],"name":"remote","type":"http","url":"https://example.com/mcp"},` +
		`{"headers":[],"name":"sse","type":"sse","url":"https://example.com/sse"}]`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if out := MCPConfigToACPServers(""); len(out) != 0 {
		t.Fatalf("empty config: %v", out)
	}
	names := EnabledNamesFromMCPConfig(`{"mcpServers":{"a":{},"b":{}}}`)
	if len(names) != 2 || !names["a"] || !names["b"] {
		t.Fatalf("got %v", names)
	}
}

func TestParsesDoctorOutput(t *testing.T) {
	servers := ParseDoctorServers(`{"servers":[
		{"name":"jean","transport":"stdio","target":"jean-server","source":"config"},
		{"name":"managed_gateway:linear","target":"https://x","source":"managed_gateway"},
		{"name":"bare"}]}`)
	if len(servers) != 3 || servers[1].Name != "managed_gateway:linear" || servers[1].Scope != "managed_gateway" || servers[1].Target != "https://x" || servers[2].Scope != "cli" {
		t.Fatalf("got %+v", servers)
	}

	statuses := ParseDoctorJSON(`{"servers":[
		{"name":"ok","healthy":true,"checks":[]},
		{"name":"off","healthy":false,"checks":[{"label":"disabled in config","detail":"server is disabled in config.toml"}]},
		{"name":"auth","healthy":false,"checks":[{"label":"handshake failed","detail":"AuthorizationRequired"}]},
		{"name":"down","healthy":false,"checks":[{"label":"handshake failed","detail":"connection refused"}]},
		{"name":"what","healthy":false}]}`)
	want := map[string]mcp.HealthStatus{"ok": mcp.Connected, "off": mcp.Disabled, "auth": mcp.NeedsAuthentication, "down": mcp.CouldNotConnect, "what": mcp.Unknown}
	if len(statuses) != len(want) {
		t.Fatalf("got %v", statuses)
	}
	for name, status := range want {
		if statuses[name] != status {
			t.Errorf("%s: got %s, want %s", name, statuses[name], status)
		}
	}
	if len(ParseDoctorJSON("not json")) != 0 {
		t.Fatal("bad output should give no statuses")
	}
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

func TestGetMCPServersMergesSourcesByPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wt := t.TempDir()

	writeFile(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"claude-user":{"command":"c"},"shared":{"command":"claude"}},
		"projects":{"`+wt+`":{"mcpServers":{"claude-local":{"url":"https://l","disabled":true}}}}}`)
	writeFile(t, filepath.Join(home, ".cursor", "mcp.json"), `{"mcpServers":{"shared":{"command":"cursor-user"}}}`)
	writeFile(t, filepath.Join(wt, ".mcp.json"), `{"mcpServers":{"proj":{"url":"https://proj.example/mcp","enabled":false},"shared":{"command":"mcp-json"}}}`)
	writeFile(t, filepath.Join(home, ".grok", "config.toml"), `
disabled_mcp_servers = ["off-server"]

[mcp_servers.native]
command = "echo"
args = ["hi"]
timeout = 1.0
enabled = true

[mcp_servers.off-server]
url = "https://example.com/mcp"

[mcp_servers.hard-off]
command = "false"
enabled = false
`)
	writeFile(t, filepath.Join(wt, ".grok", "config.toml"), "[mcp_servers.shared]\ncommand = \"project-grok\"\n")

	servers := GetMCPServers(wt)
	byName := map[string]mcp.ServerInfo{}
	var names []string
	for _, s := range servers {
		byName[s.Name] = s
		names = append(names, s.Name)
		if s.Backend != "grok" {
			t.Errorf("%s: backend %q", s.Name, s.Backend)
		}
	}
	if strings.Join(names, ",") != "claude-local,claude-user,hard-off,native,off-server,proj,shared" {
		t.Fatalf("names %v", names)
	}
	// disabled_mcp_servers must not mark servers disabled: Jean rewrites it
	// per session and would hide them from the MCP picker.
	if byName["off-server"].Disabled || byName["native"].Disabled || !byName["hard-off"].Disabled {
		t.Fatalf("disabled flags wrong: %+v", byName)
	}
	if !byName["proj"].Disabled || !byName["claude-local"].Disabled || byName["claude-local"].Scope != "local" {
		t.Fatalf("got %+v %+v", byName["proj"], byName["claude-local"])
	}
	if got := string(byName["shared"].Config); got != `{"command":"project-grok"}` || byName["shared"].Scope != "project" {
		t.Fatalf("shared: %s %s", got, byName["shared"].Scope)
	}
	if got := string(byName["native"].Config); got != `{"args":["hi"],"command":"echo","enabled":true,"timeout":1.0}` {
		t.Fatalf("native config: %s", got)
	}
}

func TestDisabledListRoundTripKeepsTheRestOfTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, "models.default = \"x\"\n")
	if err := writeDisabledList(path, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if list, ok := readDisabledList(path); !ok || strings.Join(list, ",") != "a,b" {
		t.Fatalf("got %v %v", list, ok)
	}
	if got := string(must(os.ReadFile(path))); got != "models.default = \"x\"\ndisabled_mcp_servers = [\"a\", \"b\"]\n" {
		t.Fatalf("got %q", got)
	}
}

func TestSetRootArray(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"empty", "", "k = []\n"},
		{"replace in place", "# top\nk = [\"old\"] # note\nx = 1\n[t]\nk = 2\n", "# top\nk = []\nx = 1\n[t]\nk = 2\n"},
		{"insert before tables", "x = [\n  [1],\n]\n\n# header\n[mcp_servers.a]\ncommand = \"c\"\n", "x = [\n  [1],\n]\nk = []\n\n# header\n[mcp_servers.a]\ncommand = \"c\"\n"},
		{"only tables", "# c\n[t]\na = 1\n", "k = []\n# c\n[t]\na = 1\n"},
		{"no trailing newline", "a = 1", "a = 1\nk = []\n"},
		{"table key is not root", "[t]\nk = 1\n", "k = []\n[t]\nk = 1\n"},
	}
	for _, tc := range cases {
		got, err := setRootArray([]byte(tc.in), "k", nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if string(got) != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	if _, err := setRootArray([]byte("a = "), "k", nil); err == nil {
		t.Fatal("invalid TOML should fail")
	}
	if got := tomlString(`say "hi"`); got != `'say "hi"'` {
		t.Fatalf("got %s", got)
	}
}

func TestSyncAndRestoreDisabledList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	config := filepath.Join(home, ".grok", "config.toml")
	writeFile(t, config, "disabled_mcp_servers = [\"unmanaged\", \"a\"]\n\n[mcp_servers.a]\ncommand = \"a\"\n\n[mcp_servers.b]\ncommand = \"b\"\n")

	previous, err := SyncDisabledForEnabledSet("", map[string]bool{"a": true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(previous, ",") != "unmanaged,a" {
		t.Fatalf("previous %v", previous)
	}
	if list, _ := readDisabledList(config); strings.Join(list, ",") != "b,unmanaged" {
		t.Fatalf("synced %v", list)
	}
	if err := RestoreDisabledList(previous); err != nil {
		t.Fatal(err)
	}
	if list, _ := readDisabledList(config); strings.Join(list, ",") != "unmanaged,a" {
		t.Fatalf("restored %v", list)
	}
}
