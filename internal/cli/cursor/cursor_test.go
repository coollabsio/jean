package cursor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/core"
)

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func dispatch(t *testing.T, rt *core.Runtime, name string, out any) error {
	t.Helper()
	raw, err := core.Dispatch(context.Background(), rt, name, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
	return nil
}

// fakeCursor puts a `cursor-agent` script first on PATH.
func fakeCursor(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script CLI")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cursor-agent")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return path
}

func TestStripANSIRemovesEscapeSequences(t *testing.T) {
	if got := StripANSI("\x1b[2K\x1b[G✓ Logged in as test@example.com"); got != "✓ Logged in as test@example.com" {
		t.Fatalf("got %q", got)
	}
}

func TestAuthParserAcceptsStatusSuccessVariants(t *testing.T) {
	for in, want := range map[string]bool{
		"✓ Logged in as test@example.com":               true,
		"✓ Login successful!\nLogged in":                true,
		"✓ Logged in":                                   true,
		"✗ Not logged in":                               false,
		"Please log in to continue":                     false,
		"About Cursor CLI\nUser Email          a@b.c":   true,
		"About Cursor CLI\nUser Email          unknown": false,
	} {
		if got := looksAuthenticated(in); got != want {
			t.Errorf("looksAuthenticated(%q) = %v", in, got)
		}
	}
}

func TestParsesCurrentCursorModelListOutput(t *testing.T) {
	output := `
Available models

auto - Auto
composer-2-fast - Composer 2 Fast (default)
composer-2 - Composer 2 (current)
composer-2.5 - Composer 2.5
composer-2.5-fast - Composer 2.5 Fast
gpt-5.4-high - GPT-5.4 1M High
gpt-5.5-high-fast - GPT-5.5 High Fast
claude-4.6-sonnet-medium - Sonnet 4.6 1M
claude-opus-4-7-thinking-high - Opus 4.7 1M High Thinking
antigravity-3.1-pro - Antigravity 3.1 Pro
grok-4.3 - Grok 4.3 1M

Tip: use --model <id> (or /model <id> in interactive mode) to switch.
`
	models := parseModelsOutput(output)
	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	want := []string{
		"composer-2.5-fast", "composer-2.5", "composer-2-fast", "composer-2",
		"gpt-5.5-high-fast", "gpt-5.4-high",
		"claude-opus-4-7-thinking-high", "claude-4.6-sonnet-medium",
		"auto", "antigravity-3.1-pro", "grok-4.3",
	}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("order %v", ids)
	}
	if m := models[0]; m.Label != "Composer 2.5 Fast" || m.IsDefault || m.IsCurrent {
		t.Fatalf("models[0] = %+v", m)
	}
	if m := models[2]; m.Label != "Composer 2 Fast" || !m.IsDefault || m.IsCurrent {
		t.Fatalf("models[2] = %+v", m)
	}
	if m := models[3]; m.Label != "Composer 2" || !m.IsCurrent {
		t.Fatalf("models[3] = %+v", m)
	}
}

func TestModelParserIgnoresUnparseableLinesAndStripsANSI(t *testing.T) {
	models := parseModelsOutput("\x1b[2KLoading models...\nnot a model\nkimi-k2.5 - Kimi K2.5\n")
	if len(models) != 1 || models[0].ID != "kimi-k2.5" || models[0].Label != "Kimi K2.5" {
		t.Fatalf("got %+v", models)
	}
}

func TestInstallCommands(t *testing.T) {
	cases := []struct {
		distro    string
		isWindows bool
		want      InstallCommand
	}{
		{"", true, InstallCommand{"powershell", []string{"-NoProfile", "-Command", "irm 'https://cursor.com/install?win32=true' | iex"}, "Installs Cursor Agent using Cursor's official installer"}},
		{"", false, InstallCommand{"/bin/sh", []string{"-c", "curl -fsSL https://cursor.com/install | bash"}, "Installs Cursor Agent using Cursor's official installer"}},
		{"Ubuntu", true, InstallCommand{"wsl.exe", []string{"-d", "Ubuntu", "--", "bash", "-lc", "curl -fsSL https://cursor.com/install | bash"}, "Installs Cursor Agent inside your WSL distro using Cursor's official installer"}},
	}
	for _, c := range cases {
		if got := installCommand(c.distro, c.isWindows); !reflect.DeepEqual(got, c.want) {
			t.Errorf("installCommand(%q, %v) = %+v", c.distro, c.isWindows, got)
		}
	}
}

func TestInstallCommandOverDispatchMatchesRustShape(t *testing.T) {
	rt := newRuntime(t)
	raw, err := core.Dispatch(context.Background(), rt, "get_cursor_install_command", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"command", "args", "description"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("missing %q in %s", key, raw)
		}
	}
}

func TestCandidatesPreferCursorAgentAndOfficialDirectories(t *testing.T) {
	if cliToolCandidates != [2]string{"cursor-agent", "agent"} {
		t.Fatalf("tool candidates %v", cliToolCandidates)
	}
	got := localInstallCandidates("/home/tester")
	bin := filepath.Join("/home/tester", ".local", "bin")
	if got[0] != filepath.Join(bin, exeName("cursor-agent")) || got[1] != filepath.Join(bin, exeName("agent")) {
		t.Fatalf("local candidates %v", got)
	}
	dir := filepath.Join(`C:\Users\u\AppData\Local`, "cursor-agent")
	want := []string{
		filepath.Join(dir, "cursor-agent.exe"), filepath.Join(dir, "cursor-agent.cmd"),
		filepath.Join(dir, "agent.exe"), filepath.Join(dir, "agent.cmd"),
	}
	if win := windowsInstallDirCandidates(`C:\Users\u\AppData\Local`); !reflect.DeepEqual(win, want) {
		t.Fatalf("windows candidates %v", win)
	}
}

func TestWindowsInstallDirPrefersCursorAgentExeWhenPresent(t *testing.T) {
	tmp := t.TempDir()
	exe := filepath.Join(tmp, "cursor-agent", "cursor-agent.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := firstFile(windowsInstallDirCandidates(tmp)); !ok || got != exe {
		t.Fatalf("got %q, %v", got, ok)
	}
}

func TestCheckInstalledReadsVersionFromPathBinary(t *testing.T) {
	path := fakeCursor(t, "echo v2026.01.02\n")
	rt := newRuntime(t)
	var status CLIStatus
	if err := dispatch(t, rt, "check_cursor_cli_installed", &status); err != nil {
		t.Fatal(err)
	}
	if !status.Installed || status.Version == nil || *status.Version != "2026.01.02" || status.Path == nil || *status.Path != path {
		t.Fatalf("got %+v", status)
	}
}

func TestCheckAuthRecognizesStatusAndReportsFailures(t *testing.T) {
	rt := newRuntime(t)
	fakeCursor(t, `[ "$1" = status ] && echo '✓ Logged in as a@b.c'`+"\n")
	var status AuthStatus
	if err := dispatch(t, rt, "check_cursor_cli_auth", &status); err != nil {
		t.Fatal(err)
	}
	if !status.Authenticated || status.Error != nil || status.TimedOut {
		t.Fatalf("got %+v", status)
	}

	fakeCursor(t, "echo 'session expired' >&2\nexit 1\n")
	if err := dispatch(t, rt, "check_cursor_cli_auth", &status); err != nil {
		t.Fatal(err)
	}
	if status.Authenticated || status.Error == nil || *status.Error != "session expired" {
		t.Fatalf("got %+v", status)
	}
}

func TestListModelsFallsBackToListModelsFlagThenAuto(t *testing.T) {
	rt := newRuntime(t)
	fakeCursor(t, `[ "$1" = models ] && { echo 'unknown command' >&2; exit 1; }
echo 'gpt-5 - GPT-5'
`)
	var models []ModelInfo
	if err := dispatch(t, rt, "list_cursor_models", &models); err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "gpt-5" {
		t.Fatalf("got %+v", models)
	}

	fakeCursor(t, "echo 'nothing here'\n")
	if err := dispatch(t, rt, "list_cursor_models", &models); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(models, []ModelInfo{{ID: "auto", Label: "Auto"}}) {
		t.Fatalf("got %+v", models)
	}

	fakeCursor(t, "echo boom >&2\nexit 2\n")
	err := dispatch(t, rt, "list_cursor_models", &models)
	want := "Cursor model listing failed. Tried `models` and `--list-models`: [\"models\"]: boom; [\"--list-models\"]: boom"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v", err)
	}
}

func TestParsesCursorMCPListOutput(t *testing.T) {
	got := ParseMCPListOutput("\x1b[2K\x1b[GLoading MCPs…\nsentry: not loaded (needs approval)\nfilesystem: connected\nnotion: needs authentication\nbroken: connection failed")
	want := map[string]mcp.HealthStatus{
		"sentry":     mcp.Disabled,
		"filesystem": mcp.Connected,
		"notion":     mcp.NeedsAuthentication,
		"broken":     mcp.CouldNotConnect,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	servers := ServersFromListOutput("b: connected\na: disabled\n")
	if len(servers) != 2 || servers[0].Name != "a" || servers[0].Scope != "cli" || *servers[0].Status != mcp.Disabled {
		t.Fatalf("servers %+v", servers)
	}
}

func TestDiscoversCursorMCPServersFromProjectAndUserConfig(t *testing.T) {
	newRuntime(t)
	home, _ := os.UserHomeDir()
	project := t.TempDir()
	write := func(path, content string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(project, ".cursor", "mcp.json"), `{"mcpServers": {"filesystem": {"command": "fs", "disabled": false}}}`)
	write(filepath.Join(home, ".cursor", "mcp.json"), `{"mcpServers": {"sentry": {"url": "https://mcp.sentry.dev/mcp?a=1&b=2"}, "filesystem": {"command": "older"}, "off": {"disabled": true}}}`)

	servers := GetMCPServers(project)
	type row struct {
		name, scope, config string
		disabled            bool
	}
	var got []row
	for _, s := range servers {
		got = append(got, row{s.Name, s.Scope, string(s.Config), s.Disabled})
		if s.Backend != "cursor" {
			t.Fatalf("backend %q", s.Backend)
		}
	}
	want := []row{
		{"filesystem", "project", `{"command":"fs","disabled":false}`, false},
		{"off", "user", `{"disabled":true}`, true},
		{"sentry", "user", `{"url":"https://mcp.sentry.dev/mcp?a=1&b=2"}`, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}
