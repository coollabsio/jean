package coderabbit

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
	"github.com/coollabsio/jean/internal/preferences"
)

// newRuntime isolates HOME and PATH so no real coderabbit is found.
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

func TestSanitizeLatestVersion(t *testing.T) {
	for in, want := range map[string]string{" v0.4.5\n": "0.4.5", "0.4.5": "0.4.5", "coderabbit 1.2.3 (abc)": "1.2.3", "nightly": "nightly", "  ": ""} {
		if got := sanitizeLatestVersion(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestMissingSourceUsesSystemOnlyWithoutManagedBinary(t *testing.T) {
	if !shouldUseSystemPath(sourceMissing, false, true) || shouldUseSystemPath(sourceMissing, true, true) || shouldUseSystemPath(sourceMissing, false, false) {
		t.Fatal("missing source")
	}
}

func TestExplicitSourceOverridesAutoDetection(t *testing.T) {
	if shouldUseSystemPath(sourceExplicitJean, false, true) || !shouldUseSystemPath(sourceExplicitPath, true, true) || shouldUseSystemPath(sourceExplicitPath, true, false) {
		t.Fatal("explicit source")
	}
}

func TestParsesRawSourcePreferenceWithoutSerdeDefaults(t *testing.T) {
	cases := map[string]sourcePreference{
		`{"coderabbit_cli_source":"path"}`:    sourceExplicitPath,
		`{"coderabbit_cli_source":"jean"}`:    sourceExplicitJean,
		`{}`:                                  sourceMissing,
		`{"coderabbit_cli_source":"invalid"}`: sourceExplicitJean,
	}
	for raw, want := range cases {
		var prefs map[string]json.RawMessage
		_ = json.Unmarshal([]byte(raw), &prefs)
		if got := sourcePreferenceFromJSON(prefs); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

func TestAuthOutputParsing(t *testing.T) {
	cases := []struct {
		stdout, stderr string
		success        bool
		want           string
	}{
		{`{"loggedIn":true}`, "", true, `{"authenticated":true,"error":null}`},
		{`{"status":"x"}` + "\n" + `{"logged_in":false}`, "", true, `{"authenticated":false,"error":null}`},
		{"", "", true, `{"authenticated":true,"error":null}`},
		{"You are logged in as a", "", true, `{"authenticated":true,"error":null}`},
		{" not signed \n", "", false, `{"authenticated":false,"error":" not signed \n"}`},
		{"x", " token expired \n", false, `{"authenticated":false,"error":"token expired"}`},
	}
	for _, c := range cases {
		got, _ := json.Marshal(parseAuthOutput(c.stdout, c.stderr, c.success))
		if string(got) != c.want {
			t.Errorf("%q/%q: %s", c.stdout, c.stderr, got)
		}
	}
}

func TestCommandsWithoutBinary(t *testing.T) {
	rt := newRuntime(t)
	cases := map[string]string{
		"check_coderabbit_cli_installed": `{"installed":false,"version":null,"path":null}`,
		"detect_coderabbit_in_path":      `{"found":false,"path":null,"version":null,"package_manager":null}`,
		"check_coderabbit_cli_auth":      `{"authenticated":false,"error":"CodeRabbit CLI not installed"}`,
	}
	for cmd, want := range cases {
		if out, err := call(t, rt, cmd, `{}`); err != nil || out != want {
			t.Errorf("%s: %s %v", cmd, out, err)
		}
	}
	if _, err := call(t, rt, "update_coderabbit_cli", `{}`); err == nil || err.Error() != "CodeRabbit CLI not installed" {
		t.Fatal(err)
	}
}

func TestManagedBinaryStatusAuthAndUpdate(t *testing.T) {
	rt := newRuntime(t)
	writeScript(t, BinaryPath(rt), `case "$1" in
--version) echo "0.4.5" ;;
auth) echo '{"authenticated":true}' ;;
update) echo "network down" >&2; exit 1 ;;
esac
`)
	out, _ := call(t, rt, "check_coderabbit_cli_installed", `{}`)
	want, _ := json.Marshal(CLIStatus{Installed: true, Version: core.OptionalString("0.4.5"), Path: core.OptionalString(BinaryPath(rt))})
	if out != string(want) {
		t.Fatal(out)
	}
	if out, _ := call(t, rt, "check_coderabbit_cli_auth", `{}`); out != `{"authenticated":true,"error":null}` {
		t.Fatal(out)
	}
	if _, err := call(t, rt, "update_coderabbit_cli", `{}`); err == nil || err.Error() != "network down" {
		t.Fatal(err)
	}
}

func TestSystemBinaryIsAutoSelectedOnlyWithoutManagedInstall(t *testing.T) {
	rt := newRuntime(t)
	bin := filepath.Join(t.TempDir(), "bin")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	system := filepath.Join(bin, "coderabbit")
	writeScript(t, system, "echo 1.0.0\n")

	if !ShouldAutoUseSystem(rt) || ResolveBinary(rt) != system {
		t.Fatal("system install not picked")
	}
	// load_preferences persists the detected source (issue #387).
	p, err := preferences.Load(rt)
	if err != nil || p.CoderabbitCLISource != "path" {
		t.Fatalf("source %q, %v", p.CoderabbitCLISource, err)
	}

	writeScript(t, BinaryPath(rt), "echo 2.0.0\n")
	if ShouldAutoUseSystem(rt) {
		t.Fatal("managed install exists")
	}
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("explicit path source should keep PATH binary, got %s", got)
	}
	_ = os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte(`{"coderabbit_cli_source":"jean"}`), 0o644)
	if got := ResolveBinary(rt); got != BinaryPath(rt) {
		t.Fatalf("jean source, got %s", got)
	}
	if out, _ := call(t, rt, "detect_coderabbit_in_path", `{}`); !strings.HasPrefix(out, `{"found":true,"path":"`+system+`","version":"1.0.0"`) {
		t.Fatal(out)
	}
}

func TestVersionsUseEndpointThenCache(t *testing.T) {
	rt := newRuntime(t)
	up := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "Jean-App/1.0" {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		switch {
		case !up:
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/latest/VERSION", r.URL.Path == "/0.4.5/VERSION":
			_, _ = w.Write([]byte("v0.4.5\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := releasesBaseURL
	releasesBaseURL = srv.URL
	defer func() { releasesBaseURL = old }()

	latest := `[{"version":"0.4.5","tag_name":"0.4.5","published_at":"","prerelease":false}]`
	if out, err := call(t, rt, "get_available_coderabbit_versions", `{}`); err != nil || out != latest {
		t.Fatal(out, err)
	}
	for args, want := range map[string]string{`{"version":"v0.4.5"}`: "true", `{"version":"9.9.9"}`: "false", `{"version":""}`: "false"} {
		if out, err := call(t, rt, "check_coderabbit_cli_version_exists", args); err != nil || out != want {
			t.Errorf("%s: %s %v", args, out, err)
		}
	}

	up = false
	if out, err := call(t, rt, "get_available_coderabbit_versions", `{}`); err != nil || out != latest {
		t.Fatal("cache fallback:", out, err)
	}
	if _, err := call(t, rt, "check_coderabbit_cli_version_exists", `{"version":"0.4.5"}`); err == nil || err.Error() != "CodeRabbit version endpoint returned status: 502 Bad Gateway" {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(cliDir(rt), versionsCacheFile))
	if out, _ := call(t, rt, "get_available_coderabbit_versions", `{}`); out != `[]` {
		t.Fatal(out)
	}
}

func TestUninstallRemovesManagedDirectory(t *testing.T) {
	rt := newRuntime(t)
	writeScript(t, BinaryPath(rt), "exit 0\n")
	if _, err := call(t, rt, "uninstall_coderabbit_cli", `{}`); err != nil {
		t.Fatal(err)
	}
	if platform.Exists(cliDir(rt)) {
		t.Fatal("coderabbit-cli dir still exists")
	}
}
