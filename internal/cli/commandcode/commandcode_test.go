package commandcode

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func TestManagedPathPointsToNpmBinDir(t *testing.T) {
	path := managedBinaryPathFromDir("/tmp/jean/commandcode-cli")
	if want := filepath.Join("node_modules", ".bin", ManagedCLIBinaryName()); !strings.HasSuffix(path, want) {
		t.Fatalf("got %s", path)
	}
}

func TestManagedCandidatesAreSeparateFromPathToolNames(t *testing.T) {
	if !slices.Contains(managedCLIBinaryCandidates(), ManagedCLIBinaryName()) {
		t.Fatal("managed name missing from candidates")
	}
	if !slices.Contains(cliToolCandidates(), CLIBinaryName()) {
		t.Fatal("binary name missing from PATH candidates")
	}
	for _, name := range cliToolCandidates() {
		if strings.HasSuffix(name, ".ps1") {
			t.Fatalf("PATH candidate %s", name)
		}
	}
}

func TestSourcePreferenceDecidesSystemPath(t *testing.T) {
	for _, found := range []bool{true, false} {
		if shouldUseSystemPath(sourceExplicitJean, found) {
			t.Fatal("explicit jean must never use PATH")
		}
		if shouldUseSystemPath(sourceExplicitPath, found) != found || shouldUseSystemPath(sourceMissing, found) != found {
			t.Fatal("path and missing sources use PATH only when found")
		}
	}
	for raw, want := range map[string]sourcePreference{
		`{}`:                                sourceMissing,
		`{"commandcode_cli_source":"path"}`: sourceExplicitPath,
		`{"commandcode_cli_source":"jean"}`: sourceExplicitJean,
		`{"commandcode_cli_source":null}`:   sourceExplicitJean,
	} {
		var prefs map[string]json.RawMessage
		_ = json.Unmarshal([]byte(raw), &prefs)
		if got := sourcePreferenceFromValue(prefs); got != want {
			t.Fatalf("%s: got %v", raw, got)
		}
	}
}

func TestParseNPMVersionsSortsLatestStableFirst(t *testing.T) {
	versions, err := parseNPMVersions(`{
  "dist-tags": { "latest": "1.2.0" },
  "versions": { "1.0.0": {}, "1.2.0-beta.1": {}, "1.1.0": {}, "1.2.0": {} }
}`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range versions {
		got = append(got, v.Version+map[bool]string{true: "!", false: ""}[v.Prerelease])
	}
	if strings.Join(got, " ") != "1.2.0 1.1.0 1.0.0 1.2.0-beta.1!" || versions[0].TagName != "command-code@1.2.0" {
		t.Fatalf("got %v", got)
	}
	if _, err := parseNPMVersions(`{"name":"x"}`); err == nil || err.Error() != "npm metadata missing versions object" {
		t.Fatalf("got %v", err)
	}
}

func TestPayloadsSerializeAsCamelCase(t *testing.T) {
	msg := "/usr/bin/commandcode"
	version, pm := "1.0.0", "npm"
	for value, want := range map[any]string{
		&AuthStatus{TimedOut: true}: `{"authenticated":false,"error":null,"timedOut":true}`,
		&PathDetection{Found: true, Path: &msg, Version: &version, PackageManager: &pm}:          `{"found":true,"path":"/usr/bin/commandcode","version":"1.0.0","packageManager":"npm"}`,
		&ReleaseInfo{Version: "1.0.0", TagName: "command-code@1.0.0", PublishedAt: "2026-06-08"}: `{"version":"1.0.0","tagName":"command-code@1.0.0","publishedAt":"2026-06-08","prerelease":false}`,
	} {
		if data, _ := json.Marshal(value); string(data) != want {
			t.Fatalf("got %s", data)
		}
	}
	var release ReleaseInfo
	if err := json.Unmarshal([]byte(`{"version":"1","tag_name":"t","published_at":"p","prerelease":true}`), &release); err != nil || release.TagName != "t" || release.PublishedAt != "p" {
		t.Fatalf("snake_case aliases: %+v %v", release, err)
	}
}

func TestParseModelsOutputFormatsVersionsAndSkipsHelpLines(t *testing.T) {
	models := parseModelsOutput(`
Available models  ·  28 models

Anthropic

claude-sonnet-4-6                  best combo of speed & intelligence (recommended)
claude-opus-4-8                    most intelligent for agents and coding
claude-haiku-4-5                   fastest & most compact, great for quick tasks

OpenAI

gpt-5.5                            latest frontier model for general complex work
gpt-5.3-codex                      frontier coding model

Open Source

moonshotai/Kimi-K2.5               multimodal frontend coding (default)
nvidia/nemotron-3-ultra-550b-a55b  open reasoning model for long-horizon autonomous agents

"/:
commandcode/"/:

Pass the full id, or just the short name after the last "/":
cmd --model moonshotai/Kimi-K2.5
cmd --model kimi-k2.5

Docs:  https://commandcode.ai/docs/reference/cli/models
`)
	labels := map[string]string{}
	count := map[string]int{}
	for _, m := range models {
		labels[m.ID] = m.Label
		count[m.ID]++
		if strings.HasPrefix(m.ID, "https://") || m.ID == `/":` {
			t.Fatalf("help line parsed as model %q", m.ID)
		}
	}
	for id, want := range map[string]string{
		"claude-sonnet-4-6":                 "Claude Sonnet 4.6",
		"claude-opus-4-8":                   "Claude Opus 4.8",
		"nvidia/nemotron-3-ultra-550b-a55b": "Nemotron 3 Ultra 550B A55B",
		"gpt-5.3-codex":                     "GPT 5.3 Codex",
	} {
		if labels[id] != want {
			t.Fatalf("%s: label %q, want %q", id, labels[id], want)
		}
	}
	if count["moonshotai/Kimi-K2.5"] != 1 {
		t.Fatalf("moonshotai/Kimi-K2.5 appears %d times", count["moonshotai/Kimi-K2.5"])
	}
	if got := stripANSI("\x1b[1;32mclaude-opus-4-8\x1b[0m"); got != "claude-opus-4-8" {
		t.Fatalf("stripANSI = %q", got)
	}
}

func TestJSONAuthStatus(t *testing.T) {
	cases := map[string]struct {
		ok, authed bool
		err        string
	}{
		`{"authenticated":true}`:                 {true, true, ""},
		`{"loggedIn":false,"message":"expired"}`: {true, false, "expired"},
		`{"user":null}`:                          {true, true, ""},
		`{"email":null}`:                         {false, false, ""},
		"plain text":                             {false, false, ""},
	}
	for input, want := range cases {
		status, ok := parseJSONAuthStatus(input)
		gotErr := ""
		if status.Error != nil {
			gotErr = *status.Error
		}
		if ok != want.ok || status.Authenticated != want.authed || gotErr != want.err {
			t.Fatalf("%s: got %+v ok=%v", input, status, ok)
		}
	}
	if !looksAuthenticated("Logged in as dev") || looksAuthenticated("Not logged in") || !looksAuthenticated("user: dev@example.com") {
		t.Fatal("looksAuthenticated text rules")
	}
}

func TestCommandcodePackage(t *testing.T) {
	for input, want := range map[string]string{
		"": "command-code@latest", " latest ": "command-code@latest",
		"command-code@1.2.0": "command-code@1.2.0", "1.2.0": "command-code@1.2.0",
	} {
		if got := commandcodePackage(input); got != want {
			t.Fatalf("%q: %s", input, got)
		}
	}
}

func TestAvailableVersionsFallsBackToCacheThenLatest(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "Jean-App/1.0" {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"versions":{"2.0.0":{},"1.0.0":{}}}`))
	}))
	defer server.Close()
	saved := npmRegistryURL
	npmRegistryURL = server.URL
	defer func() { npmRegistryURL = saved }()
	rt := newRuntime(t)
	ctx := context.Background()

	status = http.StatusInternalServerError
	assertDispatch(t, rt, "get_available_commandcode_versions", `{}`, `[{"version":"latest","tagName":"command-code@latest","publishedAt":"","prerelease":false}]`)

	status = http.StatusOK
	fresh := `[{"version":"2.0.0","tagName":"command-code@2.0.0","publishedAt":"","prerelease":false},{"version":"1.0.0","tagName":"command-code@1.0.0","publishedAt":"","prerelease":false}]`
	assertDispatch(t, rt, "get_available_commandcode_versions", `{}`, fresh)
	cache, err := os.ReadFile(filepath.Join(CLIDir(rt), versionsCacheFile))
	if err != nil || !strings.HasPrefix(string(cache), `{"versions":[{"version":"2.0.0"`) || !strings.Contains(string(cache), `"fetchedAt":"`) {
		t.Fatalf("cache %s, %v", cache, err)
	}

	status = http.StatusInternalServerError
	assertDispatch(t, rt, "get_available_commandcode_versions", `{}`, fresh)
	if _, err := versionExists(ctx, "1.0.0"); err == nil || err.Error() != "npm registry returned status: 500 Internal Server Error" {
		t.Fatalf("got %v", err)
	}
	status = http.StatusOK
	for input, want := range map[string]bool{"v1.0.0": true, "3.0.0": false, " ": false} {
		if got, err := versionExists(ctx, input); err != nil || got != want {
			t.Fatalf("versionExists(%q) = %v, %v", input, got, err)
		}
	}
	if _, err := core.Dispatch(ctx, rt, "check_commandcode_cli_version_exists", json.RawMessage(`{}`)); err == nil || err.Error() != "Missing field: version" {
		t.Fatalf("got %v", err)
	}
}

func TestCommandsThroughDispatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix shell scripts")
	}
	t.Setenv("PATH", t.TempDir())
	rt := newRuntime(t)

	assertDispatch(t, rt, "check_commandcode_cli_installed", `{}`, `{"installed":false,"version":null,"path":null}`)
	assertDispatch(t, rt, "check_commandcode_cli_auth", `{}`, `{"authenticated":false,"error":"Command Code CLI not found in PATH","timedOut":false}`)
	assertDispatch(t, rt, "list_commandcode_models", `{}`, `[]`)
	assertDispatch(t, rt, "detect_commandcode_in_path", `{}`, `{"found":false,"path":null,"version":null,"packageManager":null}`)
	dir, _ := json.Marshal(CLIDir(rt))
	assertDispatch(t, rt, "get_commandcode_install_command", `{}`, `{"command":"npm","args":["install","--prefix",`+string(dir)+`,"command-code@latest"],"description":"Install the latest Command Code into Jean's managed app-data directory"}`)

	// A legacy command-code shim in the managed dir is found too.
	binary := filepath.Join(CLIDir(rt), "node_modules", ".bin", "command-code")
	writeScript(t, binary, `case "$1" in
--version) printf '\033[1mv0.12.0\033[0m\n';;
--list-models) echo "claude-sonnet-4-6   fast"; echo "gpt-5.5   smart";;
status) echo "Not logged in" >&2; exit 1;;
esac`)
	path, _ := json.Marshal(binary)
	assertDispatch(t, rt, "check_commandcode_cli_installed", `{}`, `{"installed":true,"version":"0.12.0","path":`+string(path)+`}`)
	assertDispatch(t, rt, "list_commandcode_models", `{}`, `[{"id":"claude-sonnet-4-6","label":"Claude Sonnet 4.6"},{"id":"gpt-5.5","label":"GPT 5.5"}]`)
	assertDispatch(t, rt, "check_commandcode_cli_auth", `{}`, `{"authenticated":false,"error":"Not logged in","timedOut":false}`)

	assertDispatch(t, rt, "uninstall_commandcode_cli", `{}`, `null`)
	if _, err := os.Stat(CLIDir(rt)); !os.IsNotExist(err) {
		t.Fatalf("uninstall left the dir: %v", err)
	}
}

func TestResolveBinaryFollowsSourcePreference(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix PATH layout")
	}
	pathDir := t.TempDir()
	system := writeScript(t, filepath.Join(pathDir, "cmd"), "echo 1.0.0")
	t.Setenv("PATH", pathDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	rt := newRuntime(t)
	managed := writeScript(t, BinaryPath(rt), "echo 2.0.0")

	if got := ResolveBinary(rt); got != system {
		t.Fatalf("missing source uses PATH when found, got %s", got)
	}
	mustWrite(t, filepath.Join(rt.DataDir, "preferences.json"), `{"commandcode_cli_source":"jean"}`)
	if got := ResolveBinary(rt); got != managed {
		t.Fatalf("explicit jean uses managed, got %s", got)
	}
	mustWrite(t, filepath.Join(rt.DataDir, "preferences.json"), `{"commandcode_cli_source":"path"}`)
	if got := ResolveBinary(rt); got != system {
		t.Fatalf("explicit path uses PATH, got %s", got)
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
