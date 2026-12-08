package kimi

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

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestPackageUsesOfficialKimiCodePackage(t *testing.T) {
	cases := map[string]string{
		"":                              "@moonshot-ai/kimi-code@latest",
		"latest":                        "@moonshot-ai/kimi-code@latest",
		"0.26.0":                        "@moonshot-ai/kimi-code@0.26.0",
		"@moonshot-ai/kimi-code@0.27.1": "@moonshot-ai/kimi-code@0.27.1",
	}
	for input, want := range cases {
		if got := kimiPackage(input); got != want {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}
}

func TestParsesCLIVersion(t *testing.T) {
	if got, _ := parseVersion([]byte("kimi-code 0.26.0\n")); got != "0.26.0" {
		t.Fatalf("got %q", got)
	}
	if _, ok := parseVersion([]byte("kimi-code dev\n")); ok {
		t.Fatal("no digit-led word means no version")
	}
}

func TestParsesProviderModelList(t *testing.T) {
	value, _ := decodeJSON([]byte(`{
		"default_model": "kimi-code/kimi-for-coding",
		"models": {
			"zeta/model": {"display_name": "Alpha"},
			"other/model": {"display_name": "Other"},
			"kimi-code/kimi-for-coding": {"display_name": "Kimi for Coding"},
			"bare/model": {}
		}}`))
	models := parseModels(value)
	var got []string
	for _, m := range models {
		got = append(got, m.ID+"="+m.Label)
	}
	want := "kimi-code/kimi-for-coding=Kimi for Coding zeta/model=Alpha other/model=Other bare/model=bare/model"
	if strings.Join(got, " ") != want {
		t.Fatalf("got %v", got)
	}
	if !models[0].IsDefault || models[1].IsDefault {
		t.Fatalf("got %+v", models)
	}
}

func TestResolveBinaryHonorsSourcePreference(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fakes need a Unix shell")
	}
	rt := newRuntime(t)
	bin := t.TempDir()
	fake := filepath.Join(bin, "kimi")
	writeFile(t, fake, "#!/bin/sh\necho 'kimi-code 0.26.0'\n", 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	prefs := filepath.Join(rt.DataDir, "preferences.json")

	for source, want := range map[string]string{
		`{"kimi_cli_source":"path"}`: fake,
		`{}`:                         fake,
		`{"kimi_cli_source":"jean"}`: cliBinaryPath(rt),
	} {
		writeFile(t, prefs, source, 0o644)
		if got := ResolveBinary(rt); got != want {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}

	writeFile(t, prefs, `{"kimi_cli_source":"path"}`, 0o644)
	out, err := core.Dispatch(context.Background(), rt, "check_kimi_cli_installed", nil)
	quoted, _ := json.Marshal(fake)
	if err != nil || string(out) != `{"installed":true,"version":"0.26.0","path":`+string(quoted)+`}` {
		t.Fatalf("got %s, %v", out, err)
	}
	out, err = core.Dispatch(context.Background(), rt, "detect_kimi_in_path", nil)
	if err != nil || !strings.HasSuffix(string(out), `"version":"0.26.0","packageManager":"path"}`) {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestNotInstalledResponses(t *testing.T) {
	rt := newRuntime(t)
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"kimi_cli_source":"jean"}`, 0o644)
	ctx := context.Background()
	for cmd, want := range map[string]string{
		"check_kimi_cli_installed": `{"installed":false,"version":null,"path":null}`,
		"check_kimi_cli_auth":      `{"authenticated":false,"error":"Kimi Code CLI not installed","timedOut":false}`,
		"list_kimi_models":         `[]`,
	} {
		out, err := core.Dispatch(ctx, rt, cmd, nil)
		if err != nil || string(out) != want {
			t.Errorf("%s: got %s, %v", cmd, out, err)
		}
	}
	if _, err := core.Dispatch(ctx, rt, "login_kimi_cli_device", nil); err == nil || err.Error() != "Kimi Code CLI not installed" {
		t.Fatalf("login: %v", err)
	}
}

func TestVersionCommands(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"dist-tags":{"latest":"0.26.0"},"versions":{"0.9.0":{},"0.26.0":{},"0.27.0-rc.1":{}}}`))
	}))
	defer server.Close()
	old := npmRegistryURL
	npmRegistryURL = server.URL
	defer func() { npmRegistryURL = old }()

	rt := newRuntime(t)
	ctx := context.Background()
	out, err := core.Dispatch(ctx, rt, "get_available_kimi_versions", nil)
	want := `[{"version":"0.27.0-rc.1","tag_name":"0.27.0-rc.1","published_at":"","prerelease":true},` +
		`{"version":"0.26.0","tag_name":"latest","published_at":"","prerelease":false},` +
		`{"version":"0.9.0","tag_name":"0.9.0","published_at":"","prerelease":false}]`
	if err != nil || string(out) != want {
		t.Fatalf("got %s, %v", out, err)
	}
	for version, exists := range map[string]string{"v0.26.0": "true", "1.0.0": "false", "  ": "false"} {
		out, err := core.Dispatch(ctx, rt, "check_kimi_cli_version_exists", json.RawMessage(`{"version":"`+version+`"}`))
		if err != nil || string(out) != exists {
			t.Errorf("%q: got %s, %v", version, out, err)
		}
	}
	if _, err := core.Dispatch(ctx, rt, "check_kimi_cli_version_exists", nil); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("got %v", err)
	}
}

func TestInstallCommandAndUninstall(t *testing.T) {
	rt := newRuntime(t)
	ctx := context.Background()
	out, err := core.Dispatch(ctx, rt, "get_kimi_install_command", nil)
	dir, _ := json.Marshal(filepath.Join(rt.DataDir, "kimi-code-cli"))
	want := `{"command":"npm","args":["install","--prefix",` + string(dir) + `,"@moonshot-ai/kimi-code@latest"],"description":"Install Kimi Code into Jean's managed app-data directory"}`
	if err != nil || string(out) != want {
		t.Fatalf("got %s, %v", out, err)
	}

	writeFile(t, cliBinaryPath(rt), "", 0o755)
	if _, err := core.Dispatch(ctx, rt, "uninstall_kimi_cli", nil); err != nil {
		t.Fatal(err)
	}
	if platform.Exists(cliDir(rt)) {
		t.Fatal("kimi-code-cli dir still exists")
	}
}

func TestGetMCPServersPrefersProjectConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wt := t.TempDir()
	writeFile(t, filepath.Join(wt, ".kimi-code", "mcp.json"), `{"mcpServers":{"linear":{"url":"https://mcp.linear.app/mcp"}}}`, 0o644)
	writeFile(t, filepath.Join(home, ".kimi-code", "mcp.json"), `{"mcpServers":{"linear":{"url":"https://user"},"fs":{"command":"npx","disabled":true}}}`, 0o644)

	servers := GetMCPServers(wt)
	if len(servers) != 2 {
		t.Fatalf("got %+v", servers)
	}
	linear, fs := servers[0], servers[1]
	if linear.Name != "linear" || linear.Scope != "project" || string(linear.Config) != `{"url":"https://mcp.linear.app/mcp"}` || linear.Backend != "kimi" {
		t.Fatalf("linear: %+v", linear)
	}
	if fs.Name != "fs" || fs.Scope != "user" || !fs.Disabled {
		t.Fatalf("fs: %+v", fs)
	}
	if got := GetMCPServers(""); len(got) != 2 || got[0].Name != "fs" || got[1].Config == nil || got[1].Scope != "user" {
		t.Fatalf("no worktree: %+v", got)
	}
}
