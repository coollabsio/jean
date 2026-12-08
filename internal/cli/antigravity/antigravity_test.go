package antigravity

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
)

// newRuntime isolates HOME and PATH so no real agy is found.
func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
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

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script binary")
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestParsesCLIVersion(t *testing.T) {
	if got := parseVersion([]byte("1.1.11\n")); got != "1.1.11" {
		t.Fatal(got)
	}
	if got := parseVersion([]byte("agy v1.5.0 (abc)")); got != "1.5.0" {
		t.Fatal(got)
	}
}

func TestParsesOfficialModelList(t *testing.T) {
	models := parseModels("Fetching models...\ngemini-3.6-flash-high Gemini 3.6 Flash (High)\ngemini-3.1-pro-high Gemini 3.1 Pro (High)\nlonely\n")
	if len(models) != 2 || models[0].ID != "gemini-3.6-flash-high" || models[0].Label != "Gemini 3.6 Flash (High)" {
		t.Fatalf("%+v", models)
	}
}

func TestManagedBinaryUsesOfficialAgyName(t *testing.T) {
	if strings.TrimSuffix(ManagedCLIBinaryName, ".exe") != "agy" {
		t.Fatal(ManagedCLIBinaryName)
	}
}

func TestAuthStatusSerializesTimedOutAsCamelCase(t *testing.T) {
	msg := "Antigravity CLI status check timed out"
	data, _ := json.Marshal(AuthStatus{Error: &msg, TimedOut: true})
	if string(data) != `{"authenticated":false,"error":"Antigravity CLI status check timed out","timedOut":true}` {
		t.Fatal(string(data))
	}
}

func TestUnixInstallScriptPipesIntoBashAndEscapesDir(t *testing.T) {
	if got := unixInstallScript("/tmp/antigravity-cli"); got != "curl -fsSL https://antigravity.google/cli/install.sh | bash -s -- --dir '/tmp/antigravity-cli'" {
		t.Fatal(got)
	}
	if got := unixInstallScript("/tmp/it's here"); !strings.Contains(got, `--dir '/tmp/it'\''s here'`) {
		t.Fatal(got)
	}
}

func TestInstallCommandRunsPipelineViaShC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix installer")
	}
	rt := newRuntime(t)
	out, _ := call(t, rt, "get_antigravity_install_command", `{}`)
	want, _ := json.Marshal(InstallCommand{Command: "sh", Args: []string{"-c", unixInstallScript(cliDir(rt))}, Description: installDescription})
	if out != string(want) {
		t.Fatal(out)
	}
}

func TestMissingBinaryErrorIncludesInstallerStderr(t *testing.T) {
	err := missingBinaryError("", "sh: 8: set: Illegal option -o pipefail\n").Error()
	if !strings.Contains(err, "agy") || !strings.Contains(err, "Illegal option -o pipefail") {
		t.Fatal(err)
	}
	if err := missingBinaryError("", "").Error(); !strings.HasSuffix(err, "(no installer output)") {
		t.Fatal(err)
	}
}

func TestCommandsWithoutBinary(t *testing.T) {
	rt := newRuntime(t)
	cases := map[string]string{
		"check_antigravity_cli_installed": `{"installed":false,"version":null,"path":null}`,
		"detect_antigravity_in_path":      `{"found":false,"path":null,"version":null,"packageManager":null}`,
		"check_antigravity_cli_auth":      `{"authenticated":false,"error":"Antigravity CLI not installed","timedOut":false}`,
		"list_antigravity_models":         `[]`,
	}
	for cmd, want := range cases {
		if out, err := call(t, rt, cmd, `{}`); err != nil || out != want {
			t.Errorf("%s: %s %v", cmd, out, err)
		}
	}
	if _, err := call(t, rt, "login_antigravity_cli_device", `{}`); err == nil || err.Error() != "Antigravity CLI not installed" {
		t.Fatal(err)
	}
}

func TestManagedBinaryDrivesStatusAuthAndModels(t *testing.T) {
	rt := newRuntime(t)
	writeScript(t, CLIBinaryPath(rt), `case "$1" in
--version) echo 1.5.0 ;;
models) echo "gemini-3.1-pro-high Gemini 3.1 Pro (High)" ;;
esac
`)
	out, _ := call(t, rt, "check_antigravity_cli_installed", `{}`)
	want, _ := json.Marshal(CLIStatus{Installed: true, Version: core.OptionalString("1.5.0"), Path: core.OptionalString(CLIBinaryPath(rt))})
	if out != string(want) {
		t.Fatal(out)
	}
	if out, _ := call(t, rt, "check_antigravity_cli_auth", `{}`); out != `{"authenticated":true,"error":null,"timedOut":false}` {
		t.Fatal(out)
	}
	if out, _ := call(t, rt, "list_antigravity_models", `{}`); out != `[{"id":"gemini-3.1-pro-high","label":"Gemini 3.1 Pro (High)","isDefault":false}]` {
		t.Fatal(out)
	}
	_, err := call(t, rt, "login_antigravity_cli_device", `{}`)
	if err == nil || err.Error() != "Antigravity authentication is interactive. Run `"+CLIBinaryPath(rt)+"` in a terminal and complete sign-in." {
		t.Fatal(err)
	}

	writeScript(t, CLIBinaryPath(rt), "echo 'Please sign in' >&2; exit 1\n")
	if out, _ := call(t, rt, "check_antigravity_cli_auth", `{}`); out != `{"authenticated":false,"error":"Please sign in","timedOut":false}` {
		t.Fatal(out)
	}
}

func TestSourcePreferenceSelectsSystemBinary(t *testing.T) {
	rt := newRuntime(t)
	bin := filepath.Join(t.TempDir(), "bin")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeScript(t, filepath.Join(bin, "agy"), "echo 2.0.0\n")
	writeScript(t, CLIBinaryPath(rt), "echo 1.0.0\n")
	system := filepath.Join(bin, "agy")

	prefs := filepath.Join(rt.DataDir, "preferences.json")
	for content, want := range map[string]string{
		"":                                  system,
		`{}`:                                system,
		`{"antigravity_cli_source":"jean"}`: CLIBinaryPath(rt),
		`{"gemini_cli_source":"path"}`:      system,
		`{"antigravity_cli_source":"path"}`: system,
		`{"antigravity_cli_source":null}`:   CLIBinaryPath(rt),
	} {
		_ = os.Remove(prefs)
		if content != "" {
			_ = os.WriteFile(prefs, []byte(content), 0o644)
		}
		if got := ResolveBinary(rt); got != want {
			t.Errorf("%q: got %s want %s", content, got, want)
		}
	}
	if out, _ := call(t, rt, "detect_antigravity_in_path", `{}`); out != `{"found":true,"path":"`+system+`","version":"2.0.0","packageManager":"path"}` {
		t.Fatal(out)
	}
}

func TestVersionsComeFromStableManifest(t *testing.T) {
	if _, err := manifestName(); err != nil {
		t.Skip(err)
	}
	rt := newRuntime(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".json") {
			_, _ = w.Write([]byte(`{"version":"1.5.2","url":"x"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	old := manifestBase
	manifestBase = srv.URL
	defer func() { manifestBase = old }()

	if out, err := call(t, rt, "get_available_antigravity_versions", `{}`); err != nil || out != `[{"version":"1.5.2","tag_name":"latest","published_at":"","prerelease":false}]` {
		t.Fatal(out, err)
	}
	for args, want := range map[string]string{`{"version":"v1.5.2"}`: "true", `{"version":"latest"}`: "true", `{"version":"1.4.0"}`: "false"} {
		if out, err := call(t, rt, "check_antigravity_cli_version_exists", args); err != nil || out != want {
			t.Errorf("%s: %s %v", args, out, err)
		}
	}
	if _, err := call(t, rt, "install_antigravity_cli", `{"version":"1.4.0"}`); err == nil || err.Error() != "Antigravity CLI version 1.4.0 is not available from the official stable manifest" {
		t.Fatal(err)
	}
}

func TestMCPServersMergeProjectUserAndPlugins(t *testing.T) {
	newRuntime(t)
	home := os.Getenv("HOME")
	worktree := t.TempDir()
	write := func(path, content string) {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		_ = os.WriteFile(path, []byte(content), 0o644)
	}
	write(filepath.Join(worktree, ".agents", "mcp_config.json"), `{"mcpServers":{"linear":{"serverUrl":"https://mcp.linear.app/mcp"}}}`)
	write(filepath.Join(home, ".gemini", "config", "mcp_config.json"), `{"mcpServers":{"linear":{"serverUrl":"other"},"off":{"command":"x","disabled":true}}}`)
	write(filepath.Join(home, ".gemini", "config", "plugins", "p1", "mcp_config.json"), `{"mcpServers":{"plug":{"command":"y"}}}`)

	servers := GetMCPServers(worktree)
	got, _ := json.Marshal(servers)
	want := `[{"name":"linear","config":{"serverUrl":"https://mcp.linear.app/mcp"},"scope":"project","disabled":false,"backend":"antigravity"},` +
		`{"name":"off","config":{"command":"x","disabled":true},"scope":"user","disabled":true,"backend":"antigravity"},` +
		`{"name":"plug","config":{"command":"y"},"scope":"plugin","disabled":false,"backend":"antigravity"}]`
	if string(got) != want {
		t.Fatal(string(got))
	}
}
