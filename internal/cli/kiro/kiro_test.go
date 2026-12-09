package kiro

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func strp(s string) *string { return &s }

func TestParsesKiroVersionFromCLIOutput(t *testing.T) {
	for input, want := range map[string]string{"Kiro CLI v1.25.0\n": "1.25.0", "kiro-cli 1.2.3\n": "1.2.3"} {
		if got := parseVersion([]byte(input)); got == nil || *got != want {
			t.Fatalf("parseVersion(%q) = %v", input, got)
		}
	}
	if got := parseVersion([]byte("kiro-cli\n")); got != nil {
		t.Fatalf("got %q", *got)
	}
}

func TestParsesAuthStatusJSONAndText(t *testing.T) {
	cases := []struct {
		in   string
		want AuthStatus
	}{
		{`{"authenticated":true,"email":"dev@example.com"}`, AuthStatus{Authenticated: true}},
		{`{"user":null,"email":null}`, AuthStatus{}},
		{`{"profile":{"arn":"x"}}`, AuthStatus{Authenticated: true}},
		{`{"logged_in":false,"message":"Session expired"}`, AuthStatus{Error: strp("Session expired")}},
		{"Not logged in", AuthStatus{Error: strp("Not logged in")}},
		{"Logged in with Builder ID\nEmail: dev@example.com", AuthStatus{Authenticated: true}},
	}
	for _, c := range cases {
		if got := parseAuthStatus(c.in); !reflect.DeepEqual(got, c.want) {
			t.Fatalf("parseAuthStatus(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestParsesModelListJSON(t *testing.T) {
	// Mirrors `kiro-cli chat --list-models --format json`.
	got := parseModelsJSON(`{
		"models": [
			{"model_name":"auto","model_id":"auto","description":"Models chosen by task","context_window_tokens":1000000},
			{"model_name":"claude-sonnet-4.6","model_id":"claude-sonnet-4.6"}
		],
		"default_model": "auto"
	}`)
	want := []ModelInfo{
		{ID: "auto", Label: "auto", IsDefault: true},
		{ID: "claude-sonnet-4.6", Label: "claude-sonnet-4.6"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}

	got = parseModelsJSON(`{"models":[{"id":"claude-sonnet-4-6","label":"Claude Sonnet 4.6"},{"id":"gpt","label":"GPT","is_default":true}]}`)
	want = []ModelInfo{{ID: "claude-sonnet-4-6", Label: "Claude Sonnet 4.6"}, {ID: "gpt", Label: "GPT", IsDefault: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}

	got = parseModelsJSON(`{"models":{"b":{"name":"Beta"},"a":{}},"defaultModel":"a"}`)
	want = []ModelInfo{{ID: "a", Label: "a", IsDefault: true}, {ID: "b", Label: "Beta"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}

	got = parseModelsJSON("Models:\nauto\n# comment\nclaude-haiku\n")
	want = []ModelInfo{{ID: "auto", Label: "auto"}, {ID: "claude-haiku", Label: "claude-haiku"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestParsesAgentListTextWithANSIAndDefaultMarker(t *testing.T) {
	sample := "Workspace: ~/jean/kiro/.kiro/agents\n" +
		"Global:    ~/.kiro/agents\n" +
		"\n" +
		"* \x1b[1msenp-developer\x1b[0m       Global        Developer Kiro agent.\n" +
		"  code-reviewer        Global        Professional code reviewer for SENP projects.\n" +
		"                                     wrapped continuation line\n" +
		"  \x1b[38;5;244mkiro_default\x1b[0m         (Built-in)    Default agent\n" +
		"  bare-agent           Workspace\n"
	got := parseAgentsText(sample)
	want := []AgentInfo{
		{Name: "senp-developer", Description: strp("Developer Kiro agent."), IsDefault: true},
		{Name: "code-reviewer", Description: strp("Professional code reviewer for SENP projects.")},
		{Name: "kiro_default", Description: strp("Default agent")},
		{Name: "bare-agent"},
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		t.Fatalf("got %s", gotJSON)
	}
}

func TestParsesMCPListOutput(t *testing.T) {
	got := ParseMCPListOutput("\x1b[0m\nName        Transport\nfilesystem  stdio\nnotion      http\n┌──────┐\n│ x │\n")
	want := []mcp.ExternalServer{
		{Name: "filesystem", Target: "stdio", Scope: "cli"},
		{Name: "notion", Target: "http", Scope: "cli"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestMCPServersComeFromTheCLIListCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell scripts")
	}
	t.Setenv("PATH", t.TempDir())
	rt := newRuntime(t)
	worktree := t.TempDir()
	if got := MCPServers(worktree); got == nil || len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	writeScript(t, BinaryPath(rt), `[ "$1 $2" = "mcp list" ] && printf 'Name  Transport\nfs    stdio\n'`)
	out, err := runMCPList(rt, worktree)
	if err != nil {
		t.Fatal(err)
	}
	mcp.Store(rt, "kiro", worktree, ParseMCPListOutput(out))
	got := MCPServers(worktree)
	if len(got) != 1 || got[0].Name != "fs" || got[0].Backend != "kiro" || got[0].Scope != "cli" {
		t.Fatalf("got %+v", got)
	}
}

func TestResolveBinaryFollowsSourcePreference(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix PATH layout")
	}
	pathDir := t.TempDir()
	system := writeScript(t, filepath.Join(pathDir, "kiro-cli"), "echo kiro-cli 9.9.9")
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	rt := newRuntime(t)

	if got := ResolveBinary(rt); got != system {
		t.Fatalf("no managed install: got %s", got)
	}
	managed := writeScript(t, BinaryPath(rt), "echo kiro-cli 1.0.0")
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("missing source prefers managed install, got %s", got)
	}
	mustWrite(t, filepath.Join(rt.DataDir, "preferences.json"), `{"kiro_cli_source":"path"}`)
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("path source prefers system, got %s", got)
	}
	mustWrite(t, filepath.Join(rt.DataDir, "preferences.json"), `{"kiro_cli_source":"jean"}`)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("jean source prefers managed, got %s", got)
	}
}

func TestCommandsThroughDispatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell scripts")
	}
	t.Setenv("PATH", t.TempDir())
	rt := newRuntime(t)
	ctx := context.Background()

	assertDispatch(t, rt, "check_kiro_cli_installed", `{}`, `{"installed":false,"version":null,"path":null}`)
	assertDispatch(t, rt, "check_kiro_cli_auth", `{}`, `{"authenticated":false,"error":"Kiro CLI not installed","timedOut":false}`)
	assertDispatch(t, rt, "list_kiro_models", `{}`, `[]`)
	assertDispatch(t, rt, "list_kiro_agents", `{}`, `[]`)
	assertDispatch(t, rt, "detect_kiro_in_path", `{}`, `{"found":false,"path":null,"version":null,"packageManager":null}`)
	binPath, _ := json.Marshal(BinaryPath(rt))
	assertDispatch(t, rt, "get_kiro_cli_binary_path", `{}`, string(binPath))
	assertDispatch(t, rt, "get_kiro_install_command", `{}`, `{"command":"sh","args":["-c","curl -fsSL https://cli.kiro.dev/install | bash"],"description":"Install Kiro CLI with the official installer"}`)
	if _, err := core.Dispatch(ctx, rt, "check_kiro_cli_version_exists", json.RawMessage(`{}`)); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("got %v", err)
	}
	assertDispatch(t, rt, "check_kiro_cli_version_exists", `{"version":"latest"}`, `true`)

	writeScript(t, BinaryPath(rt), `case "$1" in
--version) echo "kiro-cli 1.25.0";;
whoami) echo '{"email":"dev@example.com"}';;
chat) echo '{"models":[{"model_id":"auto","model_name":"auto"}],"default_model":"auto"}';;
agent) printf '* kiro_default   (Built-in)   Default agent\n';;
esac`)
	path, _ := json.Marshal(BinaryPath(rt))
	assertDispatch(t, rt, "check_kiro_cli_installed", `{}`, `{"installed":true,"version":"1.25.0","path":`+string(path)+`}`)
	assertDispatch(t, rt, "check_kiro_cli_auth", `{}`, `{"authenticated":true,"error":null,"timedOut":false}`)
	assertDispatch(t, rt, "list_kiro_models", `{}`, `[{"id":"auto","label":"auto","isDefault":true}]`)
	assertDispatch(t, rt, "list_kiro_agents", `{}`, `[{"name":"kiro_default","description":"Default agent","isDefault":true}]`)
	if !IsCLIAuthenticated(rt) {
		t.Fatal("IsCLIAuthenticated should be true")
	}

	writeScript(t, BinaryPath(rt), `[ "$1" = whoami ] && { echo "expired" >&2; exit 1; }`)
	assertDispatch(t, rt, "check_kiro_cli_auth", `{}`, "{\"authenticated\":false,\"error\":\"Not authenticated. Run `kiro-cli login`.\",\"timedOut\":false}")
	assertDispatch(t, rt, "list_kiro_models", `{}`, `[]`)

	assertDispatch(t, rt, "uninstall_kiro_cli", `{}`, `null`)
	if _, err := os.Stat(CLIDir(rt)); !os.IsNotExist(err) {
		t.Fatalf("uninstall left %s: %v", CLIDir(rt), err)
	}
}

func TestAvailableVersionsReadsStableManifest(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, `{"version":"v1.25.0","packages":[]}`)
	}))
	defer server.Close()
	saved := manifestURL
	manifestURL = server.URL
	defer func() { manifestURL = saved }()
	rt := newRuntime(t)

	assertDispatch(t, rt, "get_available_kiro_versions", `{}`, `[{"version":"1.25.0","tagName":"1.25.0","publishedAt":"","prerelease":false}]`)
	for input, want := range map[string]bool{"1.25.0": true, "v1.25.0": true, "latest": true, "1.0.0": false} {
		if ok, err := versionExists(context.Background(), input); err != nil || ok != want {
			t.Fatalf("versionExists(%q) = %v, %v", input, ok, err)
		}
	}
	status = http.StatusNotFound
	assertDispatch(t, rt, "get_available_kiro_versions", `{}`, `[]`)
}

func TestInstallUpdateUninstallRefuseWhileSessionsRun(t *testing.T) {
	rt := newRuntime(t)
	registry.RegisterProcess("kiro-test-session", os.Getpid())
	t.Cleanup(func() { registry.UnregisterProcess("kiro-test-session") })

	for command, action := range map[string]string{"install_kiro_cli": "install", "update_kiro_cli": "update", "uninstall_kiro_cli": "uninstall"} {
		_, err := core.Dispatch(context.Background(), rt, command, json.RawMessage(`{}`))
		want := "Cannot " + action + " Kiro CLI while 1 session is running. Please stop all active sessions first."
		if err == nil || err.Error() != want {
			t.Fatalf("%s: got %v", command, err)
		}
	}
}

func TestInstallRunsInstallerAndReportsProgress(t *testing.T) {
	if runtime.GOOS == "windows" || platform.GetWSLConfig().Enabled {
		t.Skip("unix install")
	}
	saved := installScript
	defer func() { installScript = saved }()
	rt := newRuntime(t)
	var mu sync.Mutex
	var stages []string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		if event != "kiro-cli:install-progress" {
			return
		}
		var p installProgress
		_ = json.Unmarshal(payload, &p)
		mu.Lock()
		stages = append(stages, fmt.Sprintf("%s:%d", p.Stage, p.Percent))
		mu.Unlock()
	})
	defer unsubscribe()

	installScript = "echo installed"
	if _, err := core.Dispatch(context.Background(), rt, "install_kiro_cli", json.RawMessage(`{"version":null}`)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := strings.Join(stages, " ")
	mu.Unlock()
	if want := "starting:5 installing:30 complete:100"; got != want {
		t.Fatalf("progress %q, want %q", got, want)
	}

	installScript = "echo downloading; echo 'curl: (22) 404' >&2; exit 3"
	if _, err := core.Dispatch(context.Background(), rt, "update_kiro_cli", json.RawMessage(`{}`)); err == nil || err.Error() != "Kiro CLI installer failed: curl: (22) 404" {
		t.Fatalf("got %v", err)
	}
}

func assertDispatch(t *testing.T, rt *core.Runtime, name, args, want string) {
	t.Helper()
	got, err := core.Dispatch(context.Background(), rt, name, json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if string(got) != want {
		t.Fatalf("%s:\n got %s\nwant %s", name, got, want)
	}
}

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func writeScript(t *testing.T, path, body string) string {
	t.Helper()
	mustWrite(t, path, "#!/bin/sh\n"+body+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustWrite(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}
