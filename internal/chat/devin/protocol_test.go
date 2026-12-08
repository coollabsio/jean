package devin

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mustParse(t *testing.T, text string) any {
	t.Helper()
	v, ok := parseJSON(text)
	if !ok {
		t.Fatalf("invalid JSON %s", text)
	}
	return v
}

func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	if encode(got) != encode(mustParse(t, want)) {
		t.Fatalf("got %s, want %s", encode(got), want)
	}
}

func TestLoadsExistingSessionsOnlyWhenSupported(t *testing.T) {
	init := mustParse(t, `{"result":{"agentCapabilities":{"loadSession":true}}}`)
	method, params, err := sessionRequest(init, "old-session", "/project")
	if err != nil || method != "session/load" {
		t.Fatalf("method %q err %v", method, err)
	}
	assertJSON(t, params, `{"cwd":"/project","mcpServers":[],"sessionId":"old-session"}`)
	if _, _, err := sessionRequest(mustParse(t, `{}`), "old-session", "/project"); err == nil {
		t.Fatal("loaded a session without the loadSession capability")
	}
	if method, _, _ := sessionRequest(mustParse(t, `{}`), "", "/project"); method != "session/new" {
		t.Fatalf("method %q", method)
	}
}

func TestUsesAdvertisedIDsAndValidatesFlatAndGroupedValues(t *testing.T) {
	options := mustParse(t, `[
		{"id":"model-selector", "category":"model", "type":"select", "options":[{"group":"available", "options":[{"value":"model-a"}]}]},
		{"id":"permission-mode", "category":"mode", "type":"select", "options":[{"value":"normal"},{"value":"dangerous"}]},
		{"id":"thinking", "type":"select", "options":[{"value":"high"}]},
		{"id":"speed", "type":"select", "options":[{"value":"fast"}]}
	]`)
	for _, c := range []struct{ key, value, id string }{
		{"model", "model-a", "model-selector"},
		{"mode", "normal", "permission-mode"},
		{"thinking", "high", "thinking"},
		{"speed", "fast", "speed"},
	} {
		id, ok, err := configSelection(options, c.key, c.value)
		if err != nil || !ok || id != c.id {
			t.Fatalf("%s: id %q ok %v err %v", c.key, id, ok, err)
		}
	}
	if _, _, err := configSelection(options, "model", "missing"); err == nil {
		t.Fatal("accepted a value the selector does not offer")
	}
	if _, ok, err := configSelection(options, "missing", "value"); ok || err != nil {
		t.Fatalf("missing selector: ok %v err %v", ok, err)
	}
}

func TestSendsTextAndRejectsUnsupportedImagesBeforeFileAccess(t *testing.T) {
	blocks, err := promptBlocks("hello", nil, mustParse(t, `{}`))
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, blocks, `[{"type":"text","text":"hello"}]`)
	_, err = promptBlocks("hello", []string{"/missing.png"}, mustParse(t, `{}`))
	if err == nil || !strings.Contains(err.Error(), "does not support images") {
		t.Fatalf("err %v", err)
	}
}

var imageInit = `{"result":{"agentCapabilities":{"promptCapabilities":{"image":true}}}}`

func TestEmbedsImageBytesWithDetectedMimeType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.bin")
	mustWriteFile(t, path, "\x89PNG\r\n\x1a\nimage-data")
	blocks, err := promptBlocks("look", []string{path}, mustParse(t, imageInit))
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, blocks[1], `{"type":"image","mimeType":"image/png","data":"iVBORw0KGgppbWFnZS1kYXRh"}`)
}

func TestBoundsImageReadsAndRejectsUnknownContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.bin")
	init := mustParse(t, imageInit)
	mustWriteFile(t, path, "not an image")
	if _, err := promptBlocks("look", []string{path}, init); err == nil || !strings.Contains(err.Error(), "image format") {
		t.Fatalf("err %v", err)
	}
	if err := os.Truncate(path, maxImageBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := promptBlocks("look", []string{path}, init); err == nil || !strings.Contains(err.Error(), "20 MiB") {
		t.Fatalf("err %v", err)
	}
	// The limit is shared by all images of a prompt.
	half := filepath.Join(t.TempDir(), "half.png")
	mustWriteFile(t, half, "\x89PNG\r\n\x1a\n")
	if err := os.Truncate(half, maxImageBytes/2+1); err != nil {
		t.Fatal(err)
	}
	if _, err := promptBlocks("look", []string{half, half}, init); err == nil || !strings.Contains(err.Error(), "20 MiB") {
		t.Fatalf("err %v", err)
	}
}

func TestConvertsMCPServersAndChecksTransportCapabilities(t *testing.T) {
	config := []byte(`{"mcpServers":{"local":{"command":"/bin/tool","args":["--mcp"],"env":{"TOKEN":"secret"}},"remote":{"type":"http","url":"https://example.com/mcp","headers":{"Authorization":"Bearer secret"}},"off":{"disabled":true}}}`)
	if _, err := acpMCPServers(config, mustParse(t, `{}`)); err == nil {
		t.Fatal("accepted an HTTP server without the http capability")
	}
	init := mustParse(t, `{"result":{"agentCapabilities":{"mcpCapabilities":{"http":true,"sse":true}}}}`)
	servers, err := acpMCPServers(config, init)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, servers, `[
		{"name":"local","command":"/bin/tool","args":["--mcp"],"env":[{"name":"TOKEN","value":"secret"}]},
		{"name":"remote","type":"http","url":"https://example.com/mcp","headers":[{"name":"Authorization","value":"Bearer secret"}]}
	]`)
	sse, err := acpMCPServers([]byte(`{"mcpServers":{"remote":{"transport":"sse","url":"https://example.com/sse"}}}`), init)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, get(sse[0], "type"), `"sse"`)
	if none, err := acpMCPServers(nil, init); err != nil || len(none) != 0 {
		t.Fatalf("nil config: %v %v", none, err)
	}
}

func TestRejectsMalformedEnabledMCPServers(t *testing.T) {
	for _, config := range []string{
		`{}`,
		`{"mcpServers":[]}`,
		`{"mcpServers":{"bad":null}}`,
		`{"mcpServers":{"bad":{"command":"tool","args":[1]}}}`,
		`{"mcpServers":{"bad":{"command":"tool","env":{"KEY":5}}}}`,
		`{"mcpServers":{"bad":{"type":"unsupported"}}}`,
		`{"mcpServers":{"bad":{"url":"ftp://example.com"}}}`,
		`not json`,
	} {
		init := mustParse(t, `{"result":{"agentCapabilities":{"mcpCapabilities":{"http":true}}}}`)
		if _, err := acpMCPServers([]byte(config), init); err == nil {
			t.Errorf("accepted %s", config)
		}
	}
}

func TestEmbedsTextAttachmentsOrUsesInlineFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "text.txt")
	mustWriteFile(t, path, "attached context")
	embedded := mustParse(t, `{"result":{"agentCapabilities":{"promptCapabilities":{"embeddedContext":true}}}}`)
	blocks, err := embedTextFiles([]any{}, []string{path}, embedded)
	if err != nil {
		t.Fatal(err)
	}
	if !isString(get(blocks[0], "type"), "resource") || !isString(pointer(blocks[0], "resource", "text"), "attached context") {
		t.Fatalf("blocks %s", encode(blocks))
	}
	if uri, _ := asString(pointer(blocks[0], "resource", "uri")); !strings.HasPrefix(uri, "urn:jean:attachment:") {
		t.Fatalf("uri %q", uri)
	}
	fallback, err := embedTextFiles([]any{}, []string{path}, mustParse(t, `{}`))
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := asString(get(fallback[0], "text")); !isString(get(fallback[0], "type"), "text") || !strings.Contains(text, "attached context") {
		t.Fatalf("fallback %s", encode(fallback))
	}
	if err := os.Truncate(path, maxTextBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := embedTextFiles([]any{}, []string{path}, mustParse(t, `{}`)); err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("err %v", err)
	}
}

func TestResolvesCloudFileAndSkillReferencesWithoutDuplicates(t *testing.T) {
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	absolute := filepath.Join(cwd, "absolute.txt")
	message := "[File: relative.txt - Use the Read tool to view this file]\n" +
		"[Skill: skill - Read and use this skill to guide your response]\n" +
		"[File: " + absolute + " - Use the Read tool to view this file]\n" +
		"[File: relative.txt - Use the Read tool to view this file]"
	paths, err := cloudReferencePaths(message, cwd)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(cwd, "relative.txt"), filepath.Join(cwd, "skill", "SKILL.md"), absolute}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("got %v, want %v", paths, want)
	}
}

func TestRejectsCloudDirectoriesAndIgnoresNonReferenceText(t *testing.T) {
	if _, err := cloudReferencePaths("[Directory: src - Read this directory]", "/project"); err == nil || !strings.Contains(err.Error(), "individual files") {
		t.Fatalf("err %v", err)
	}
	paths, err := cloudReferencePaths("[File: ordinary text] [Skill: not a reference]", "/project")
	if err != nil || len(paths) != 0 {
		t.Fatalf("paths %v err %v", paths, err)
	}
	if _, err := cloudReferencePaths("[File:  - Use the Read tool to view this file]", "/project"); err == nil {
		t.Fatal("accepted an empty path")
	}
}

func mustWriteFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}
