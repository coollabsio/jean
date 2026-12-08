package jeanmcp

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var remoteBackends = []string{"claude", "codex", "opencode", "cursor", "grok", "kimi", "antigravity", "muse", "devin"}

func remoteFixture(t *testing.T, backend string) (path, key string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "config")
	switch backend {
	case "codex", "grok", "muse":
		key = "mcp_servers"
	case "opencode":
		key = "mcp"
	default:
		key = "mcpServers"
	}
	initial := "{\n// Keep me\n\"other\":true\n}"
	if isTOMLBackend(backend) {
		initial = "# Keep me\nother = true\n"
	}
	writeFile(t, path, initial)
	return path, key
}

// --- remove_tests ---

func TestJSONCRemoveKeepsNeighboursAndComments(t *testing.T) {
	input := "{\n  // keep\n  \"mcpServers\": {\n    \"a\": {\"url\": \"x\"},\n    \"b\": {\"url\": \"y\"}\n  }\n}\n"
	first, ok, err := removeJSONCObjectProperty(input, "mcpServers", "a")
	if err != nil || !ok || first != "{\n  // keep\n  \"mcpServers\": {\n    \"b\": {\"url\": \"y\"}\n  }\n}\n" {
		t.Errorf("first = %q %v %v", first, ok, err)
	}
	last, ok, err := removeJSONCObjectProperty(input, "mcpServers", "b")
	if err != nil || !ok || last != "{\n  // keep\n  \"mcpServers\": {\n    \"a\": {\"url\": \"x\"}\n  }\n}\n" {
		t.Errorf("last = %q %v %v", last, ok, err)
	}
	only, ok, err := removeJSONCObjectProperty(last, "mcpServers", "a")
	if err != nil || !ok || only != "{\n  // keep\n  \"mcpServers\": {\n  }\n}\n" {
		t.Errorf("only = %q %v %v", only, ok, err)
	}
	var v any
	if err := json.Unmarshal([]byte(stripJSONCComments(only)), &v); err != nil {
		t.Error(err)
	}
	if _, ok, err := removeJSONCObjectProperty(input, "mcpServers", "missing"); ok || err != nil {
		t.Error("removed a missing property")
	}
	if _, ok, err := removeJSONCObjectProperty("", "mcpServers", "a"); ok || err != nil {
		t.Error("removed from an empty file")
	}
}

func TestRemoveRoundTripsRemoteInstallForEveryBackend(t *testing.T) {
	for _, backend := range remoteBackends {
		path, key := remoteFixture(t, backend)
		for _, server := range []string{"orbit", "second"} {
			if err := installRemoteAt(path, key, backend, server, "https://orbit.coollabs.io/mcp", nil); err != nil {
				t.Fatalf("%s install %s: %v", backend, server, err)
			}
		}
		if err := removeServerAt(path, key, backend, "orbit"); err != nil {
			t.Fatalf("%s remove: %v", backend, err)
		}
		content := readFile(t, path)
		if !strings.Contains(content, "Keep me") || strings.Contains(content, `orbit"`) ||
			strings.Contains(content, "mcp_servers.orbit]") || !strings.Contains(content, "second") {
			t.Errorf("%s: %s", backend, content)
		}
		err := removeServerAt(path, key, backend, "orbit")
		if err == nil || !strings.Contains(err.Error(), "is not in") {
			t.Errorf("%s: second remove err = %v", backend, err)
		}
	}
}

func TestOpencodeV2RemoteAddAndRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.jsonc")
	writeFile(t, path, "{\n// Keep me\n\"mcp\": {\"legacy\": {\"type\":\"remote\",\"url\":\"https://l.test\",\"enabled\":true}}\n}")
	headers := map[string]string{"Authorization": "Bearer t"}
	if err := installRemoteAt(path, OPENCODE_V2_MCP_KEY, "opencode", "orbit", "https://orbit.test/mcp", headers); err != nil {
		t.Fatal(err)
	}
	err := installRemoteAt(path, OPENCODE_V2_MCP_KEY, "opencode", "orbit", "https://other.test/mcp", nil)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("duplicate err = %v", err)
	}

	content := readFile(t, path)
	if !strings.Contains(content, "Keep me") {
		t.Error("comment lost")
	}
	parsed := mustParseJSONC(t, content)
	want := map[string]any{"type": "remote", "url": "https://orbit.test/mcp", "headers": map[string]any{"Authorization": "Bearer t"}}
	if !reflect.DeepEqual(get(parsed, "mcp", "servers", "orbit"), want) {
		t.Errorf("orbit = %v", get(parsed, "mcp", "servers", "orbit"))
	}
	if _, ok := get(parsed, "mcp", "legacy").(map[string]any); !ok {
		t.Error("legacy entry lost")
	}

	// Removal reaches both shapes regardless of the installed version.
	for _, name := range []string{"orbit", "legacy"} {
		if err := removeServerAt(path, OPENCODE_V1_MCP_KEY, "opencode", name); err != nil {
			t.Fatalf("remove %s: %v", name, err)
		}
	}
	content = readFile(t, path)
	if !strings.Contains(content, "Keep me") {
		t.Error("comment lost")
	}
	if got := get(mustParseJSONC(t, content), "mcp"); !reflect.DeepEqual(got, map[string]any{"servers": map[string]any{}}) {
		t.Errorf("mcp = %v", got)
	}
	if err := removeServerAt(path, OPENCODE_V1_MCP_KEY, "opencode", "orbit"); err == nil || !strings.Contains(err.Error(), "is not in") {
		t.Errorf("err = %v", err)
	}
	// Reserved 2.x keys are never removed as 1.x server names.
	if err := removeServerAt(path, OPENCODE_V1_MCP_KEY, "opencode", "servers"); err == nil {
		t.Error("removed the reserved servers key")
	}
}

func TestTOMLRemoveClearsDisabledListAndSubtables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeFile(t, path, "disabled_mcp_servers = [\"orbit\", \"x\"]\n")
	headers := map[string]string{"Authorization": "Bearer t", "X-Team": "a b"}
	if err := installRemoteAt(path, "mcp_servers", "grok", "orbit", "https://orbit.test/mcp", headers); err != nil {
		t.Fatal(err)
	}
	doc, err := parseTOML(readFile(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(get(doc, "mcp_servers", "orbit", "headers"), map[string]any{"Authorization": "Bearer t", "X-Team": "a b"}) {
		t.Errorf("headers = %v", doc)
	}
	if err := removeServerAt(path, "mcp_servers", "grok", "orbit"); err != nil {
		t.Fatal(err)
	}
	content := readFile(t, path)
	if strings.Contains(content, "orbit") {
		t.Errorf("orbit left behind:\n%s", content)
	}
	doc, _ = parseTOML(content)
	if !reflect.DeepEqual(doc["disabled_mcp_servers"], []any{"x"}) {
		t.Errorf("disabled = %v", doc["disabled_mcp_servers"])
	}
}

// --- remote_tests ---

func TestRemoteInstallPreservesConfigAndRejectsDuplicates(t *testing.T) {
	for _, backend := range remoteBackends {
		path, key := remoteFixture(t, backend)
		if err := installRemoteAt(path, key, backend, "orbit", "https://orbit.coollabs.io/mcp", nil); err != nil {
			t.Fatalf("%s: %v", backend, err)
		}
		installed := readFile(t, path)
		if !strings.Contains(installed, "Keep me") || !strings.Contains(installed, "https://orbit.coollabs.io/mcp") {
			t.Errorf("%s: %s", backend, installed)
		}
		if err := installRemoteAt(path, key, backend, "orbit", "https://other.test/mcp", nil); err == nil {
			t.Errorf("%s: duplicate accepted", backend)
		}
		if readFile(t, path) != installed {
			t.Errorf("%s: duplicate changed the file", backend)
		}
	}
}

func TestRemoteRequestValidation(t *testing.T) {
	rt := newRuntime(t)
	name := func(s string) *string { return &s }
	cases := []struct {
		req  RemoteRequest
		want string
	}{
		{RemoteRequest{URL: "not a url", Backends: []string{"claude"}}, "Enter a valid HTTP endpoint"},
		{RemoteRequest{URL: "http://", Backends: []string{"claude"}}, "Enter a valid HTTP endpoint"},
		{RemoteRequest{URL: "ftp://example.com", Backends: []string{"claude"}}, "Use an HTTP or HTTPS endpoint without credentials or a fragment"},
		{RemoteRequest{URL: "https://u:p@example.com", Backends: []string{"claude"}}, "Use an HTTP or HTTPS endpoint without credentials or a fragment"},
		{RemoteRequest{URL: "https://example.com/#", Backends: []string{"claude"}}, "Use an HTTP or HTTPS endpoint without credentials or a fragment"},
		{RemoteRequest{URL: "https://example.com", Name: name("bad name"), Backends: []string{"claude"}}, "Server name must contain only letters, numbers, hyphens, or underscores"},
		{RemoteRequest{URL: "https://example.com", Name: name(strings.Repeat("a", 101)), Backends: []string{"claude"}}, "Server name must contain only letters, numbers, hyphens, or underscores"},
		{RemoteRequest{URL: "https://example.com"}, "Select at least one harness"},
	}
	for _, c := range cases {
		if _, err := AddRemoteMCPServer(rt, c.req); err == nil || err.Error() != c.want {
			t.Errorf("%+v: err = %v, want %s", c.req, err, c.want)
		}
	}
}

func TestAddRemoteCommandWritesConfigsAndReportsPerBackend(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	rt := newRuntime(t)
	out, err := dispatch(t, rt, "add_remote_mcp_server", `{"request":{"url":" https://Orbit.Coollabs.io ","backends":["claude","codex","vibe"],"headers":{"A":"b"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	var results []RemoteResult
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		t.Fatal(err)
	}
	want := []RemoteResult{
		{Backend: "claude", Name: "orbit", Success: true, Message: "Added. Start a new session to use this server."},
		{Backend: "codex", Name: "orbit", Success: true, Message: "Added. Start a new session to use this server."},
		{Backend: "vibe", Name: "orbit", Success: false, Message: "vibe does not support endpoint setup"},
	}
	if !reflect.DeepEqual(results, want) {
		t.Errorf("results = %+v", results)
	}
	claude := mustParseJSONC(t, readFile(t, filepath.Join(home, ".claude.json")))
	if get(claude, "mcpServers", "orbit", "url") != "https://orbit.coollabs.io/" || get(claude, "mcpServers", "orbit", "headers", "A") != "b" {
		t.Errorf("claude = %v", claude)
	}
	codex, err := parseTOML(readFile(t, filepath.Join(home, ".codex", "config.toml")))
	if err != nil || get(codex, "mcp_servers", "orbit", "http_headers", "A") != "b" {
		t.Errorf("codex = %v %v", codex, err)
	}

	out, err = dispatch(t, rt, "remove_mcp_server", `{"backend":"codex","name":"orbit"}`)
	if err != nil || out != `"`+filepath.Join(home, ".codex", "config.toml")+`"` {
		t.Errorf("remove = %s %v", out, err)
	}
	if _, err := dispatch(t, rt, "remove_mcp_server", `{"backend":"codex","name":"orbit"}`); err == nil ||
		err.Error() != "Server orbit is not in "+filepath.Join(home, ".codex", "config.toml")+". Remove it with the codex CLI." {
		t.Errorf("err = %v", err)
	}
}
