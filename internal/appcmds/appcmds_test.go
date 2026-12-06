package appcmds

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func dispatch(t *testing.T, rt *core.Runtime, cmd, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, cmd, json.RawMessage(args))
	return string(out), err
}

func TestGreetAndAppDataDir(t *testing.T) {
	rt := newRuntime(t)
	got, err := dispatch(t, rt, "greet", `{"name":"Jean"}`)
	if err != nil || got != `"Hello, Jean! You've been greeted from Rust!"` {
		t.Fatalf("greet = %s, %v", got, err)
	}
	if _, err := dispatch(t, rt, "greet", `{}`); err == nil || err.Error() != "Missing field: name" {
		t.Fatalf("greet without name: %v", err)
	}
	got, err = dispatch(t, rt, "get_app_data_dir", `{}`)
	want, _ := json.Marshal(rt.DataDir)
	if err != nil || got != string(want) {
		t.Fatalf("get_app_data_dir = %s, %v", got, err)
	}
}

func TestEmergencyDataRoundTrip(t *testing.T) {
	rt := newRuntime(t)
	if _, err := dispatch(t, rt, "save_emergency_data", `{"filename":"state","data":{"b":[1,2.50],"a":"<x>"}}`); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join(rt.DataDir, "recovery", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	// serde_json::to_string_pretty of a Value: sorted keys, two spaces, no HTML escaping.
	wantFile := "{\n  \"a\": \"<x>\",\n  \"b\": [\n    1,\n    2.50\n  ]\n}"
	if string(file) != wantFile {
		t.Fatalf("file = %q, want %q", file, wantFile)
	}
	got, err := dispatch(t, rt, "load_emergency_data", `{"filename":"state"}`)
	if err != nil || got != `{"a":"<x>","b":[1,2.50]}` {
		t.Fatalf("load = %s, %v", got, err)
	}
}

func TestEmergencyDataErrors(t *testing.T) {
	rt := newRuntime(t)
	cases := []struct{ cmd, args, want string }{
		{"load_emergency_data", `{"filename":"missing"}`, "File not found"},
		{"load_emergency_data", `{"filename":"../etc"}`, "Invalid filename: only alphanumeric characters, dashes, underscores, and dots allowed"},
		{"load_emergency_data", `{"filename":""}`, "Filename cannot be empty"},
		{"load_emergency_data", `{"filename":"` + strings.Repeat("a", 101) + `"}`, "Filename too long (max 100 characters)"},
		{"save_emergency_data", `{"filename":"a.b.c","data":1}`, "Invalid filename: only alphanumeric characters, dashes, underscores, and dots allowed"},
		{"save_emergency_data", `{"filename":"x"}`, "Missing field: data"},
	}
	for _, c := range cases {
		if _, err := dispatch(t, rt, c.cmd, c.args); err == nil || err.Error() != c.want {
			t.Errorf("%s %s: err = %v, want %q", c.cmd, c.args, err, c.want)
		}
	}
	// Rust decodes an explicit null as Value::Null.
	if _, err := dispatch(t, rt, "save_emergency_data", `{"filename":"n","data":null}`); err != nil {
		t.Fatal(err)
	}
	if got, err := dispatch(t, rt, "load_emergency_data", `{"filename":"n"}`); err != nil || got != "null" {
		t.Fatalf("null round trip = %s, %v", got, err)
	}
	big := `{"filename":"big","data":"` + strings.Repeat("x", maxEmergencyDataBytes) + `"}`
	if _, err := dispatch(t, rt, "save_emergency_data", big); err == nil || err.Error() != "Data too large (max 10MB)" {
		t.Fatalf("big data: %v", err)
	}
}

func TestCleanupOldRecoveryFiles(t *testing.T) {
	rt := newRuntime(t)
	dir := filepath.Join(rt.DataDir, "recovery")
	if err := os.MkdirAll(filepath.Join(dir, "old-dir.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	for name, mtime := range map[string]time.Time{
		"old.json":   old,
		"old.txt":    old,
		".json":      old,
		"fresh.json": time.Now(),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(dir, "old-dir.json"), old, old); err != nil {
		t.Fatal(err)
	}
	got, err := dispatch(t, rt, "cleanup_old_recovery_files", `{}`)
	if err != nil || got != "1" {
		t.Fatalf("cleanup = %s, %v", got, err)
	}
	for _, name := range []string{"old.txt", ".json", "fresh.json", "old-dir.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s should remain: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "old.json")); !os.IsNotExist(err) {
		t.Errorf("old.json should be removed: %v", err)
	}
}

func TestCLIProfiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	rt := newRuntime(t)

	got, err := dispatch(t, rt, "save_cli_profile", `{"name":"  My Work/Profile! ","settings_json":"{\"env\":{}}"}`)
	want := filepath.Join(home, ".claude", "settings.jean.my-work-profile.json")
	wantJSON, _ := json.Marshal(want)
	if err != nil || got != string(wantJSON) {
		t.Fatalf("save = %s, %v; want %s", got, err, wantJSON)
	}
	if data, _ := os.ReadFile(want); string(data) != `{"env":{}}` {
		t.Fatalf("profile content = %q", data)
	}

	if _, err := dispatch(t, rt, "save_cli_profile", `{"name":"x","settingsJson":"{nope"}`); err == nil || !strings.HasPrefix(err.Error(), "Invalid JSON: ") {
		t.Fatalf("invalid json: %v", err)
	}
	if _, err := dispatch(t, rt, "save_cli_profile", `{"name":"!!!","settingsJson":"{}"}`); err == nil || err.Error() != "Profile name is empty" {
		t.Fatalf("empty slug: %v", err)
	}
	if _, err := dispatch(t, rt, "save_cli_profile", `{"name":"x"}`); err == nil || err.Error() != "Missing field: settings_json" {
		t.Fatalf("missing settings: %v", err)
	}

	if got, err := dispatch(t, rt, "delete_cli_profile", `{"name":"my work profile"}`); err != nil || got != "null" {
		t.Fatalf("delete = %s, %v", got, err)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) {
		t.Fatalf("profile still exists: %v", err)
	}
	// Deleting a missing profile is not an error.
	if _, err := dispatch(t, rt, "delete_cli_profile", `{"name":"my work profile"}`); err != nil {
		t.Fatal(err)
	}
}

func TestSlugifyProfileNameKeepsUnicodeAlphanumerics(t *testing.T) {
	if got := slugifyProfileName("Équipe_№²"); got != "équipe--²" {
		t.Fatalf("slug = %q", got)
	}
}

func TestSystemPrerequisitesShape(t *testing.T) {
	rt := newRuntime(t)
	got, err := dispatch(t, rt, "check_system_prerequisites", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"gitInstalled", "gitVersion", "nodeInstalled", "nodeVersion", "npmInstalled", "npmVersion", "platform", "automaticInstallSupported", "automaticInstallCommand", "manualInstallUrl"} {
		if _, ok := m[key]; !ok {
			t.Errorf("missing key %s in %s", key, got)
		}
	}
	if m["manualInstallUrl"] != "https://nodejs.org/en/download" {
		t.Errorf("manualInstallUrl = %v", m["manualInstallUrl"])
	}
	if (m["gitVersion"] != nil) != m["gitInstalled"] {
		t.Errorf("gitInstalled disagrees with gitVersion: %s", got)
	}
}

func TestRequireNPMFromDetection(t *testing.T) {
	node := "v22.14.0"
	cmdShim := `C:\Users\u\AppData\Local\nvs\default\npm.cmd`
	if got, err := requireNPMFromDetection("Command Code CLI", &node, platform.CLIDetection{Found: true, Path: cmdShim, Version: "10.9.2"}); err != nil || got != cmdShim {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := requireNPMFromDetection("Grok CLI", &node, platform.CLIDetection{}); err == nil || !strings.Contains(err.Error(), "Grok CLI") || !strings.Contains(err.Error(), "Node.js and npm") {
		t.Fatalf("missing npm: %v", err)
	}
	// npm found but its version check failed.
	if _, err := requireNPMFromDetection("PI CLI", &node, platform.CLIDetection{Found: true, Path: "/x/npm"}); err == nil || !strings.Contains(err.Error(), "PI CLI") {
		t.Fatalf("npm without version: %v", err)
	}
	if _, err := requireNPMFromDetection("PI CLI", nil, platform.CLIDetection{Found: true, Path: "/x/npm", Version: "10"}); err == nil {
		t.Fatal("missing node should fail")
	}
}

func TestAppVersionUsesHostOverride(t *testing.T) {
	before := AppVersion()
	t.Cleanup(func() { preferences.SetAppVersion(before) })
	preferences.SetAppVersion("9.9.9-host")
	if got := AppVersion(); got != "9.9.9-host" {
		t.Fatalf("AppVersion = %q", got)
	}
}

func TestWSLCommandsOffWindows(t *testing.T) {
	if platform.IsWSLAvailable() {
		t.Skip("WSL present")
	}
	rt := newRuntime(t)
	if got, err := dispatch(t, rt, "list_wsl_distros", `{}`); err != nil || got != "[]" {
		t.Fatalf("list_wsl_distros = %s, %v", got, err)
	}
	if got, err := dispatch(t, rt, "is_wsl_available", `{}`); err != nil || got != "false" {
		t.Fatalf("is_wsl_available = %s, %v", got, err)
	}
	if _, err := dispatch(t, rt, "check_wsl_tool", `{"distro":"Ubuntu"}`); err == nil || err.Error() != "Missing field: tool" {
		t.Fatalf("check_wsl_tool missing tool: %v", err)
	}
}

func TestParseOpenAIModelsSortsAndDeduplicates(t *testing.T) {
	body := `{"object":"list","data":[{"id":"qwen3.8-max"},{"id":"qwen3.7-plus"},{"id":"qwen3.8-max"},{"id":"  "}]}`
	got, err := parseOpenAIModels([]byte(body))
	if err != nil || strings.Join(got, ",") != "qwen3.7-plus,qwen3.8-max" {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, _ := parseOpenAIModels([]byte(`{}`)); got == nil || len(got) != 0 {
		t.Fatalf("empty list should be [], got %#v", got)
	}
}

func TestQwenBaseURLAcceptsRegionAndTokenPlanURLs(t *testing.T) {
	for _, u := range []string{
		"https://ap-southeast-1.maas.qwencloudapi.com/compatible-mode/v1",
		"https://cn-beijing.maas.qwencloudapi.com/compatible-mode/v1/",
		"https://token-plan.maas.qwencloudapi.com/compatible-mode/v1",
		"https://maas.qwencloudapi.com/compatible-mode/v1",
		"https://MAAS.QwenCloudAPI.com:443/compatible-mode/v1",
	} {
		if _, err := validateQwenBaseURL(u); err != nil {
			t.Errorf("rejected %s: %v", u, err)
		}
	}
	if got, _ := validateQwenBaseURL(" https://maas.qwencloudapi.com/v1/ "); got != "https://maas.qwencloudapi.com/v1" {
		t.Errorf("trimmed = %q", got)
	}
}

func TestQwenBaseURLRejectsKeyExfiltration(t *testing.T) {
	for _, u := range []string{
		"http://ap-southeast-1.maas.qwencloudapi.com/compatible-mode/v1",
		"https://evil.example.com/compatible-mode/v1",
		"https://ap-southeast-1.maas.qwencloudapi.com.evil.com/v1",
		"https://evil.com@ap-southeast-1.maas.qwencloudapi.com/v1",
		"https://evil.com#.maas.qwencloudapi.com/v1",
		"https://evil.com?.maas.qwencloudapi.com/v1",
		"https://evil.com\\.maas.qwencloudapi.com/v1",
		"https://evil.com:443@x.maas.qwencloudapi.com/v1",
		"https://x.maas.qwencloudapi.com:8443/v1",
		"https://x.maas.qwencloudapi.com/v1?",
		"https://x.maas.qwencloudapi.com/v1#",
		"not a url",
	} {
		if _, err := validateQwenBaseURL(u); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
	if _, err := validateQwenBaseURL("http://maas.qwencloudapi.com/v1"); err == nil || err.Error() != "QwenCloud base URL must use https" {
		t.Errorf("http error = %v", err)
	}
}

func TestFetchQwenCloudModelsEnvGuards(t *testing.T) {
	base := "https://maas.qwencloudapi.com/compatible-mode/v1"
	other := "HOME"
	if _, err := FetchQwenCloudModels(context.Background(), base, &other); err == nil || err.Error() != "API key env var not allowed: HOME" {
		t.Fatalf("disallowed env: %v", err)
	}
	t.Setenv("DASHSCOPE_API_KEY", "")
	os.Unsetenv("DASHSCOPE_API_KEY")
	if _, err := FetchQwenCloudModels(context.Background(), base, nil); err == nil || err.Error() != "DASHSCOPE_API_KEY is not set in Jean's environment" {
		t.Fatalf("unset env: %v", err)
	}
	t.Setenv("QWENCLOUD_TOKEN_PLAN_API_KEY", "  ")
	plan := " QWENCLOUD_TOKEN_PLAN_API_KEY "
	if _, err := FetchQwenCloudModels(context.Background(), base, &plan); err == nil || err.Error() != "QWENCLOUD_TOKEN_PLAN_API_KEY is empty" {
		t.Fatalf("empty env: %v", err)
	}
}

func TestFetchOpenAIModelsSendsBearerAndReportsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer good":
			_, _ = w.Write([]byte(`{"data":[{"id":"b"},{"id":"a"}]}`))
		case "Bearer plain":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(strings.Repeat("é", 300)))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid API key"}}`))
		}
	}))
	defer srv.Close()

	got, err := fetchOpenAIModels(context.Background(), srv.Client(), srv.URL+"/v1", "good")
	if err != nil || strings.Join(got, ",") != "a,b" {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := fetchOpenAIModels(context.Background(), srv.Client(), srv.URL+"/v1", "bad"); err == nil || err.Error() != "QwenCloud returned HTTP 401 Unauthorized: Invalid API key" {
		t.Fatalf("401: %v", err)
	}
	_, err = fetchOpenAIModels(context.Background(), srv.Client(), srv.URL+"/v1", "plain")
	if err == nil || err.Error() != "QwenCloud returned HTTP 500 Internal Server Error: "+strings.Repeat("é", 200) {
		t.Fatalf("500: %v", err)
	}
}
