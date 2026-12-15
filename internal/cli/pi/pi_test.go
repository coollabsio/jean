package pi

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

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	for _, key := range authEnvKeys {
		t.Setenv(key, "")
	}
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func call(t *testing.T, rt *core.Runtime, cmd, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, cmd, json.RawMessage(args))
	return string(out), err
}

// fakeManagedPI installs a shell script as the Jean-managed pi launcher.
func fakeManagedPI(t *testing.T, rt *core.Runtime, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script launcher")
	}
	path := cliBinaryPath(rt)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestParseVersionReadsPIVersionFromStderr(t *testing.T) {
	if got := ParseVersion(nil, []byte("0.78.1\n")); got != "0.78.1" {
		t.Fatalf("got %q", got)
	}
	if got := ParseVersion([]byte("pi v1.2.3"), nil); got != "1.2.3" {
		t.Fatalf("got %q", got)
	}
}

func TestAgentSettledSupportStartsAtPI0_80_4(t *testing.T) {
	cases := map[string]bool{"": false, "0.80.3": false, "0.9.0": false, "0.80.4": true, "0.87.1": true, "1.6.0": true}
	for version, want := range cases {
		if got := VersionEmitsAgentSettled(version); got != want {
			t.Errorf("%q: got %v want %v", version, got, want)
		}
	}
}

func TestParseModelsReadsActiveProviderModelsFromStderr(t *testing.T) {
	models := parseModels(nil, []byte("Warning: No models match pattern \"legacy/*\"\nprovider      model\nopenai-codex  gpt-5.4\nopenai-codex  gpt-5.5\n"))
	if len(models) != 2 {
		t.Fatalf("got %+v", models)
	}
	if models[0].ID != "openai-codex/gpt-5.4" || models[0].Label != "GPT 5.4 (OpenAI Codex)" || !models[0].IsDefault {
		t.Fatalf("first model %+v", models[0])
	}
	if models[1].ID != "openai-codex/gpt-5.5" || models[1].IsDefault {
		t.Fatalf("second model %+v", models[1])
	}
	if got := formatModelLabel("my-local", "qwen_3:coder"); got != "Qwen 3 Coder (My Local)" {
		t.Fatalf("label %q", got)
	}
}

func TestDefaultModelsKeepLegacySonnetDefault(t *testing.T) {
	models := defaultModels()
	if models[0].ID != "sonnet" || !models[0].IsDefault {
		t.Fatalf("first %+v", models[0])
	}
	for _, m := range models[1:] {
		if m.IsDefault {
			t.Fatalf("%+v is default", m)
		}
	}
	if models[1].Label != "sonnet high" {
		t.Fatalf("label %q", models[1].Label)
	}
}

func TestAuthScriptReadsOnlyAllowlistedKeysWithoutEval(t *testing.T) {
	script := authScript()
	if !strings.Contains(script, `printenv "$key"`) || strings.Contains(script, "eval") {
		t.Fatal(script)
	}
	for _, key := range authEnvKeys {
		if !strings.Contains(script, key) {
			t.Fatalf("missing %s", key)
		}
	}
}

func TestCheckAuthReadsAuthFileAndEnvironment(t *testing.T) {
	rt := newRuntime(t)
	out, _ := call(t, rt, "check_pi_cli_auth", `{}`)
	if out != `{"authenticated":false,"error":"Not authenticated. Run `+"`pi`"+` and use /login, or configure a provider API key."}` {
		t.Fatal(out)
	}
	authFile := filepath.Join(os.Getenv("HOME"), ".pi", "agent", "auth.json")
	_ = os.MkdirAll(filepath.Dir(authFile), 0o755)
	_ = os.WriteFile(authFile, []byte(" {} \n"), 0o600)
	if out, _ := call(t, rt, "check_pi_cli_auth", `{}`); !strings.Contains(out, `"authenticated":false`) {
		t.Fatal("empty auth.json counts as signed in:", out)
	}
	t.Setenv("OPENROUTER_API_KEY", "sk")
	if out, _ := call(t, rt, "check_pi_cli_auth", `{}`); out != `{"authenticated":true,"error":null}` {
		t.Fatal(out)
	}
}

func TestInstalledStatusAndModelsUseManagedLauncher(t *testing.T) {
	rt := newRuntime(t)
	if out, _ := call(t, rt, "check_pi_cli_installed", `{}`); out != `{"installed":false,"version":null,"path":null}` {
		t.Fatal(out)
	}
	if out, _ := call(t, rt, "list_pi_models", `{}`); !strings.HasPrefix(out, `[{"id":"sonnet","label":"sonnet","is_default":true}`) {
		t.Fatal(out)
	}

	fakeManagedPI(t, rt, `case "$1" in
--version) echo 0.81.0 >&2 ;;
--list-models) printf 'provider model\nanthropic claude-sonnet-4\n' >&2 ;;
esac
`)
	out, err := call(t, rt, "check_pi_cli_installed", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(CLIStatus{Installed: true, Version: core.OptionalString("0.81.0"), Path: core.OptionalString(cliBinaryPath(rt))})
	if out != string(want) {
		t.Fatalf("got %s want %s", out, want)
	}

	if err := UpsertProvider(preferences.PiProviderProfile{
		Name: "local", BaseURL: "http://localhost:1", API: "openai-completions",
		Models: []preferences.PiProviderModel{{ID: "qwen"}},
	}); err != nil {
		t.Fatal(err)
	}
	out, _ = call(t, rt, "list_pi_models", `{}`)
	if out != `[{"id":"anthropic/claude-sonnet-4","label":"Claude Sonnet 4 (Anthropic)","is_default":true},{"id":"local/qwen","label":"qwen (local)","is_default":false}]` {
		t.Fatal(out)
	}
}

func TestUpsertMergesWithoutClobberingSiblingProviders(t *testing.T) {
	rt := newRuntime(t)
	path, _ := modelsJSONPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(`{"providers":{"keep-me":{"baseUrl":"http://localhost:1","api":"openai-completions","models":[{"id":"a","contextWindow":128000}]}},"other":1.5}`), 0o644)

	_, err := call(t, rt, "upsert_pi_provider", `{"profile":{"name":"openrouter","base_url":"https://openrouter.ai/api/v1","api":"openai-completions","api_key_env":"OPENROUTER_API_KEY","models":[{"id":"anthropic/claude-sonnet-4","name":"Sonnet"},{"id":"  "}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	want := `{
  "other": 1.5,
  "providers": {
    "keep-me": {
      "api": "openai-completions",
      "baseUrl": "http://localhost:1",
      "models": [
        {
          "contextWindow": 128000,
          "id": "a"
        }
      ]
    },
    "openrouter": {
      "api": "openai-completions",
      "apiKey": "$OPENROUTER_API_KEY",
      "baseUrl": "https://openrouter.ai/api/v1",
      "models": [
        {
          "id": "anthropic/claude-sonnet-4",
          "name": "Sonnet"
        }
      ]
    }
  }
}`
	if string(data) != want {
		t.Fatalf("models.json:\n%s", data)
	}
}

func TestUpsertValidatesProfile(t *testing.T) {
	rt := newRuntime(t)
	cases := map[string]string{
		`{}`: "Missing field: profile",
		`{"profile":{"name":"a b","base_url":"x","api":"y","models":[{"id":"m"}]}}`: "Provider name must be a single token (no spaces or slashes)",
		`{"profile":{"name":" ","base_url":"x","api":"y"}}`:                         "Provider name is required",
		`{"profile":{"name":"a","base_url":" ","api":"y"}}`:                         "Base URL is required",
		`{"profile":{"name":"a","base_url":"x","api":"y"}}`:                         "At least one model is required",
		`{"profile":{"name":"a","base_url":"x","api":"y","models":[{"id":" "}]}}`:   "At least one model with a non-empty id is required",
	}
	for args, want := range cases {
		if _, err := call(t, rt, "upsert_pi_provider", args); err == nil || err.Error() != want {
			t.Errorf("%s: got %v want %q", args, err, want)
		}
	}
}

func TestDeleteRemovesOnlyNamedProvider(t *testing.T) {
	rt := newRuntime(t)
	path, _ := modelsJSONPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(`{"providers":{"a":{"baseUrl":"http://a","api":"openai-completions","models":[]},"b":{"baseUrl":"http://b","api":"openai-completions","models":[]}}}`), 0o644)
	if _, err := call(t, rt, "delete_pi_provider", `{"name":" a "}`); err != nil {
		t.Fatal(err)
	}
	root, _ := readModelsJSON()
	providers := root.(map[string]any)["providers"].(map[string]any)
	if _, ok := providers["a"]; ok {
		t.Fatal("a still present")
	}
	if _, ok := providers["b"]; !ok {
		t.Fatal("b removed")
	}
	if _, err := call(t, rt, "delete_pi_provider", `{"name":""}`); err == nil || err.Error() != "Provider name is required" {
		t.Fatal(err)
	}
}

func TestVersionsComeFromNpmRegistryNewestFirst(t *testing.T) {
	rt := newRuntime(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"versions":{"0.9.0":{},"0.10.0":{},"0.10.0-beta.1":{},"0.8.2":{}}}`))
	}))
	defer srv.Close()
	old := registryURL
	registryURL = srv.URL
	defer func() { registryURL = old }()

	out, err := call(t, rt, "get_available_pi_versions", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if out != `[{"version":"0.10.0-beta.1","prerelease":true},{"version":"0.10.0","prerelease":false},{"version":"0.9.0","prerelease":false},{"version":"0.8.2","prerelease":false}]` {
		t.Fatal(out)
	}
	for args, want := range map[string]string{`{"version":"v0.9.0"}`: "true", `{"version":"1.0.0"}`: "false", `{"version":" "}`: "false"} {
		if out, err := call(t, rt, "check_pi_cli_version_exists", args); err != nil || out != want {
			t.Errorf("%s: got %s %v", args, out, err)
		}
	}
	if _, err := call(t, rt, "check_pi_cli_version_exists", `{}`); err == nil || err.Error() != "Missing field: version" {
		t.Fatal(err)
	}
}

func TestUninstallRemovesManagedDirectory(t *testing.T) {
	rt := newRuntime(t)
	fakeManagedPI(t, rt, "exit 0\n")
	if _, err := call(t, rt, "uninstall_pi_cli", `{}`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cliDir(rt)); !os.IsNotExist(err) {
		t.Fatal("pi-cli dir still exists")
	}
}

func TestListModelsMarksPiConfiguredDefault(t *testing.T) {
	rt := newRuntime(t)
	fakeManagedPI(t, rt, `case "$1" in
--list-models) printf 'provider model\naaa alpha\ndemo beta\ndemo zulu\n' ;;
esac
`)
	defaultID := func() string {
		out, err := call(t, rt, "list_pi_models", `{}`)
		if err != nil {
			t.Fatal(err)
		}
		var models []ModelInfo
		if err := json.Unmarshal([]byte(out), &models); err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, m := range models {
			if m.IsDefault {
				ids = append(ids, m.ID)
			}
		}
		return strings.Join(ids, ",")
	}
	settings := filepath.Join(os.Getenv("HOME"), ".pi", "agent", "settings.json")
	_ = os.MkdirAll(filepath.Dir(settings), 0o755)

	for _, tc := range []struct{ name, settings, want string }{
		{"no settings", "", "aaa/alpha"},
		{"configured default", `{"defaultProvider":"demo","defaultModel":"zulu"}`, "demo/zulu"},
		{"unlisted default", `{"defaultProvider":"removed","defaultModel":"missing"}`, "aaa/alpha"},
		{"provider only", `{"defaultProvider":"demo"}`, "aaa/alpha"},
		{"invalid json", `{`, "aaa/alpha"},
	} {
		if tc.settings == "" {
			_ = os.Remove(settings)
		} else if err := os.WriteFile(settings, []byte(tc.settings), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := defaultID(); got != tc.want {
			t.Errorf("%s: default = %q, want %q", tc.name, got, tc.want)
		}
	}
}
