package muse

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// newRuntime isolates HOME, XDG_CONFIG_HOME and PATH so no real muse or
// credentials are found.
func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("META_API_KEY", "")
	t.Setenv(ProviderEnv, "")
	t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SetModelLister(nil) })
	return rt
}

func call(t *testing.T, rt *core.Runtime, cmd, args string) (string, error) {
	t.Helper()
	out, err := core.Dispatch(context.Background(), rt, cmd, json.RawMessage(args))
	return string(out), err
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func fakeManagedMuse(t *testing.T, rt *core.Runtime) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script launcher")
	}
	writeFile(t, CLIBinaryPath(rt), "#!/bin/sh\necho 'Muse Code 1.4.10 (1.4.10-R6427.1)'\n", 0o755)
}

func TestParsesRealVersionBanner(t *testing.T) {
	if got := parseVersion([]byte("Muse Code 1.4.10 (1.4.10-R6427.1)\n")); got != "1.4.10" {
		t.Fatal(got)
	}
}

func TestAuthDetectionReadsEnvThenAuthJSON(t *testing.T) {
	authFile := filepath.Join(t.TempDir(), "muse", "auth.json")
	if authStatus("", authFile).Authenticated {
		t.Fatal("no credentials counts as signed in")
	}
	if !authStatus("sk-meta", authFile).Authenticated || authStatus("  ", authFile).Authenticated {
		t.Fatal("META_API_KEY handling")
	}
	writeFile(t, authFile, `{"schema_version":1,"providers":{"meta":{"api_key":"stored"}}}`, 0o600)
	if got, _ := json.Marshal(authStatus("", authFile)); string(got) != `{"authenticated":true,"error":null,"timedOut":false}` {
		t.Fatal(string(got))
	}
	writeFile(t, authFile, `{"schema_version":1,"providers":{"meta":{}}}`, 0o600)
	status := authStatus("", authFile)
	if status.Authenticated || *status.Error != "Not signed in. Run `muse login` or set META_API_KEY." {
		t.Fatalf("%+v", status)
	}
}

func TestAuthPathFollowsXDGConfigHome(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if got := AuthPath(); got != filepath.Join(dir, "muse", "auth.json") {
		t.Fatal(got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", dir)
	if got := SettingsPath(); got != filepath.Join(dir, ".config", "muse", "settings.json") {
		t.Fatal(got)
	}
}

func TestInstallScriptSetsDirAndSkipsProfileEdits(t *testing.T) {
	want := `curl -fsSL https://dev.meta.ai/install.sh | MUSE_INSTALL_DIR='/tmp/it'\''s here/muse-cli' MUSE_NO_MODIFY_PATH=1 bash`
	if got := unixInstallScript("/tmp/it's here/muse-cli"); got != want {
		t.Fatal(got)
	}
}

func TestModelListRowsAreNamespaced(t *testing.T) {
	rows := parseModelList(json.RawMessage(`{"id":3,"result":{"models":[
		{"modelId":"muse-spark-1.2","displayLabel":"Muse Spark 1.2","isDefault":true},
		{"modelId":"muse-next","displayLabel":null},
		"junk"
	]}}`))
	got, _ := json.Marshal(rows)
	if string(got) != `[{"id":"muse/muse-spark-1.2","label":"Muse Spark 1.2","isDefault":false},{"id":"muse/muse-next","label":"muse-next","isDefault":false}]` {
		t.Fatal(string(got))
	}
	if builtinModels()[0].ID != DefaultModelID || !builtinModels()[0].IsDefault {
		t.Fatal("first builtin must be the default model")
	}
}

func TestMapsJeanModesToMuseProfiles(t *testing.T) {
	cases := map[string]Mode{
		"":      {PermissionProfile: ":ask-me", ApprovalMode: "allowAll", AutoApprove: true},
		"build": {PermissionProfile: ":ask-me", ApprovalMode: "allowAll", AutoApprove: true},
		"plan":  {PermissionProfile: ":read-only"},
		"yolo":  {PermissionProfile: ":unrestricted", DisableSandbox: true, AutoApprove: true},
	}
	for mode, want := range cases {
		if got := ModeFor(mode); got != want {
			t.Errorf("%q: %+v", mode, got)
		}
	}
}

func TestStripsPrefixAndOmitsDefaultModel(t *testing.T) {
	for in, want := range map[string]string{"muse/muse-spark-1.2": "muse-spark-1.2", "muse/default": "", "": ""} {
		if got := Model(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestPassesOnlyKnownEffortTiers(t *testing.T) {
	for in, want := range map[string]string{"xhigh": "xhigh", "ultra": "ultra", "ultracode": "", "off": "", "": ""} {
		if got := ReasoningEffort(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestParsesMuseSettingsMCPServers(t *testing.T) {
	newRuntime(t)
	writeFile(t, SettingsPath(), `{"schema_version":1,"mcp_servers":{"linear":{"transport":"streamable_http","url":"https://mcp.linear.app/mcp"},"off":{"transport":"stdio","command":"x","enabled":false}}}`, 0o644)
	got, _ := json.Marshal(GetMCPServers(""))
	want := `[{"name":"linear","config":{"transport":"streamable_http","url":"https://mcp.linear.app/mcp"},"scope":"user","disabled":false,"backend":"muse"},` +
		`{"name":"off","config":{"transport":"stdio","command":"x","enabled":false},"scope":"user","disabled":true,"backend":"muse"}]`
	if string(got) != want {
		t.Fatal(string(got))
	}
}

func TestCommandsWithoutBinary(t *testing.T) {
	rt := newRuntime(t)
	cases := map[string]string{
		"check_muse_cli_installed": `{"installed":false,"version":null,"path":null}`,
		"detect_muse_in_path":      `{"found":false,"path":null,"version":null,"packageManager":null}`,
		"check_muse_cli_auth":      `{"authenticated":false,"error":"Muse Code CLI not installed","timedOut":false}`,
		"list_muse_models":         `[{"id":"muse/default","label":"Muse default","isDefault":true},{"id":"muse/muse-spark-1.2","label":"Muse Spark 1.2","isDefault":false}]`,
	}
	for cmd, want := range cases {
		if out, err := call(t, rt, cmd, `{}`); err != nil || out != want {
			t.Errorf("%s: %s %v", cmd, out, err)
		}
	}
}

func TestInstallerDefaultLocationCountsAsSystemBinary(t *testing.T) {
	rt := newRuntime(t)
	if runtime.GOOS == "windows" {
		t.Skip("unix installer location")
	}
	system := filepath.Join(os.Getenv("HOME"), ".local", "bin", "muse")
	writeFile(t, system, "#!/bin/sh\necho 'Muse Code 2.0.0'\n", 0o755)
	if out, _ := call(t, rt, "detect_muse_in_path", `{}`); out != `{"found":true,"path":"`+system+`","version":"2.0.0","packageManager":"path"}` {
		t.Fatal(out)
	}
	fakeManagedMuse(t, rt)
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("missing source should prefer the system binary, got %s", got)
	}
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"muse_cli_source":"jean"}`, 0o644)
	if got := ResolveBinary(rt); got != CLIBinaryPath(rt) {
		t.Fatalf("jean source should use the managed launcher, got %s", got)
	}
}

func TestListModelsMergesServeCatalogThroughHook(t *testing.T) {
	rt := newRuntime(t)
	fakeManagedMuse(t, rt)
	writeFile(t, filepath.Join(rt.DataDir, "preferences.json"), `{"muse_cli_source":"jean"}`, 0o644)

	out, _ := call(t, rt, "check_muse_cli_installed", `{}`)
	if out != `{"installed":true,"version":"1.4.10","path":"`+CLIBinaryPath(rt)+`"}` {
		t.Fatal(out)
	}
	t.Setenv("META_API_KEY", "sk-meta")
	if _, err := call(t, rt, "list_muse_models", `{}`); err == nil || err.Error() != errNoModelLister.Error() {
		t.Fatalf("without the chat hook: %v", err)
	}

	var gotBinary string
	var gotMode Mode
	SetModelLister(func(_ context.Context, binary string, mode Mode) (json.RawMessage, error) {
		gotBinary, gotMode = binary, mode
		return json.RawMessage(`{"result":{"models":[{"modelId":"muse-spark-1.2","displayLabel":"dup"},{"modelId":"muse-next","displayLabel":"Muse Next"}]}}`), nil
	})
	out, err := call(t, rt, "list_muse_models", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if out != `[{"id":"muse/default","label":"Muse default","isDefault":true},{"id":"muse/muse-spark-1.2","label":"Muse Spark 1.2","isDefault":false},{"id":"muse/muse-next","label":"Muse Next","isDefault":false}]` {
		t.Fatal(out)
	}
	if gotBinary != CLIBinaryPath(rt) || gotMode != ModeFor("plan") {
		t.Fatalf("hook got %s %+v", gotBinary, gotMode)
	}

	SetModelLister(func(context.Context, string, Mode) (json.RawMessage, error) { return nil, errors.New("boom") })
	if out, err := call(t, rt, "list_muse_models", `{}`); err != nil || len(out) == 0 {
		t.Fatal(out, err)
	}

	t.Setenv(ProviderEnv, "echo")
	SetModelLister(nil)
	if _, err := call(t, rt, "list_muse_models", `{}`); err != nil {
		t.Fatal("provider override must skip the catalog:", err)
	}
}

func TestInstallCommandAndUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix installer")
	}
	rt := newRuntime(t)
	out, _ := call(t, rt, "get_muse_install_command", `{}`)
	want, _ := json.Marshal(InstallCommand{Command: "sh", Args: []string{"-c", unixInstallScript(cliDir(rt))}, Description: "Install Muse Code from Meta's official installer"})
	if out != string(want) {
		t.Fatal(out)
	}
	fakeManagedMuse(t, rt)
	if _, err := call(t, rt, "uninstall_muse_cli", `{}`); err != nil {
		t.Fatal(err)
	}
	if platform.Exists(cliDir(rt)) {
		t.Fatal("muse-cli dir still exists")
	}
}
