package copilot

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
)

func TestReleaseAssetNamesMatchCopilotReleases(t *testing.T) {
	for _, c := range []struct{ goos, goarch, want string }{
		{"darwin", "arm64", "copilot-darwin-arm64.tar.gz"},
		{"darwin", "amd64", "copilot-darwin-x64.tar.gz"},
		{"linux", "amd64", "copilot-linux-x64.tar.gz"},
		{"linux", "arm64", "copilot-linux-arm64.tar.gz"},
		{"windows", "amd64", "copilot-win32-x64.zip"},
		{"windows", "arm64", "copilot-win32-arm64.zip"},
		{"linux", "386", ""},
		{"freebsd", "amd64", ""},
	} {
		if got := releaseAsset(c.goos, c.goarch); got != c.want {
			t.Errorf("releaseAsset(%s, %s) = %q, want %q", c.goos, c.goarch, got, c.want)
		}
	}
}

func TestVersionsCannotChangeTheDownloadPath(t *testing.T) {
	for _, v := range []string{"1.0.124", "1.0.125-beta.1"} {
		if !isSafeVersion(v) {
			t.Errorf("%q rejected", v)
		}
	}
	for _, v := range []string{"", "../x", "1.0/../../evil", "1.0?x=1", "1 0"} {
		if isSafeVersion(v) {
			t.Errorf("%q accepted", v)
		}
	}
	if normalizeVersion(" v1.0.124 ") != "1.0.124" || normalizeVersion("latest") != "" {
		t.Error("normalizeVersion")
	}
}

func TestParseVersion(t *testing.T) {
	if got := parseVersion([]byte("GitHub Copilot CLI 1.0.124.\nRun 'copilot update' to check for updates.\n")); got == nil || *got != "1.0.124" {
		t.Fatalf("got %v", got)
	}
	if parseVersion([]byte("no version")) != nil {
		t.Fatal("parsed a version from text without one")
	}
}

func TestParseSessionModelsReadsTheModelSelector(t *testing.T) {
	result := json.RawMessage(`{"sessionId":"s","configOptions":[
		{"id":"mode","category":"mode","type":"select","currentValue":"x","options":[{"value":"x","name":"Agent"}]},
		{"id":"model","category":"model","type":"select","currentValue":"claude-sonnet-5.5","options":[
			{"value":"auto","name":"Auto"},{"value":"claude-sonnet-5.5","name":"Claude Sonnet 5.5"},{"value":"gpt-6.1-terra","name":""}]}]}`)
	models := parseSessionModels(result)
	want := []ModelInfo{{"auto", "Auto", false}, {"claude-sonnet-5.5", "Claude Sonnet 5.5", true}, {"gpt-6.1-terra", "gpt-6.1-terra", false}}
	if len(models) != len(want) {
		t.Fatalf("models %+v", models)
	}
	for i := range want {
		if models[i] != want[i] {
			t.Fatalf("models[%d] = %+v, want %+v", i, models[i], want[i])
		}
	}
	// Without config options, the unstable models field is used.
	fallback := parseSessionModels(json.RawMessage(`{"models":{"availableModels":[{"modelId":"auto","name":"Auto"}],"currentModelId":"auto"}}`))
	if len(fallback) != 1 || fallback[0] != (ModelInfo{"auto", "Auto", true}) {
		t.Fatalf("fallback %+v", fallback)
	}
}

func TestParseMCPListJSON(t *testing.T) {
	servers, err := ParseMCPListJSON([]byte(`{"mcpServers":{
		"web":{"type":"http","url":"https://example.com/mcp","source":"user","enabled":true},
		"demo":{"command":"echo","args":["hi"],"source":"workspace","enabled":true},
		"computer-use":{"command":"/x/computer-use-mcp","source":"builtin","enabled":false}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 3 || servers[0].Name != "computer-use" || servers[1].Name != "demo" || servers[2].Name != "web" {
		t.Fatalf("servers %+v", servers)
	}
	if servers[0].Status == nil || *servers[0].Status != mcp.Disabled || servers[1].Status != nil {
		t.Fatalf("status %+v %+v", servers[0].Status, servers[1].Status)
	}
	if servers[1].Target != "echo" || servers[1].Scope != "workspace" || servers[2].Target != "https://example.com/mcp" {
		t.Fatalf("servers %+v", servers)
	}
	if _, err := ParseMCPListJSON([]byte("not json")); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestFindChecksum(t *testing.T) {
	sums := "aaa  short\n" + strings.Repeat("a", 64) + "  copilot-linux-x64.tar.gz\n" + strings.Repeat("B", 64) + "  copilot-darwin-arm64.tar.gz\n"
	if got, ok := findChecksum(strings.NewReader(sums), "copilot-darwin-arm64.tar.gz"); !ok || got != strings.Repeat("b", 64) {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := findChecksum(strings.NewReader(sums), "copilot-win32-x64.zip"); ok {
		t.Fatal("found a missing asset")
	}
}

// releaseServer serves a fake github/copilot-cli release whose archive
// holds binary, with sum as its SHA256SUMS.txt entry ("" for the real one).
func releaseServer(t *testing.T, binary []byte, sum string) {
	t.Helper()
	asset := releaseAsset(runtime.GOOS, runtime.GOARCH)
	if asset == "" || strings.HasSuffix(asset, ".zip") {
		t.Skip("the fake release is a tar.gz")
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "copilot", Mode: 0o755, Size: int64(len(binary)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(binary)
	_ = tw.Close()
	_ = gz.Close()
	if sum == "" {
		hash := sha256.Sum256(archive.Bytes())
		sum = hex.EncodeToString(hash[:])
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/github/copilot-cli/releases/download/v1.0.124/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sum + "  " + asset + "\n"))
		case "/github/copilot-cli/releases/download/v1.0.124/" + asset:
			_, _ = w.Write(archive.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	old := githubDownloadBase
	githubDownloadBase = server.URL
	t.Cleanup(func() { githubDownloadBase = old })
}

func TestInstallVerifiesTheChecksumAndInstallsTheBinary(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	// install links the managed binary into ~/.local/bin: keep it out of
	// the real home.
	t.Setenv("HOME", t.TempDir())
	releaseServer(t, []byte("#!/bin/sh\necho 'GitHub Copilot CLI 1.0.124'\n"), "")
	if err := install(context.Background(), rt, "v1.0.124"); err != nil {
		t.Fatalf("install: %v", err)
	}
	status := checkInstalled(rt)
	if !status.Installed || status.Version == nil || *status.Version != "1.0.124" || *status.Path != BinaryPath(rt) {
		t.Fatalf("status %+v", status)
	}
	leftovers, _ := filepath.Glob(filepath.Join(CLIDir(rt), "*"))
	if len(leftovers) != 1 {
		t.Fatalf("files left in the CLI dir: %v", leftovers)
	}
	if err := uninstall(rt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(CLIDir(rt)); !os.IsNotExist(err) {
		t.Fatalf("CLI dir still exists: %v", err)
	}
}

func TestInstallRejectsAChecksumMismatch(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	releaseServer(t, []byte("tampered"), strings.Repeat("0", 64))
	err = install(context.Background(), rt, "1.0.124")
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(BinaryPath(rt)); !os.IsNotExist(err) {
		t.Fatalf("binary installed after a mismatch: %v", err)
	}
	if err := install(context.Background(), rt, "../../evil"); err == nil {
		t.Fatal("unsafe version accepted")
	}
}
