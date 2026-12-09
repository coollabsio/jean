package acpwire

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustParse(t *testing.T, text string) any {
	t.Helper()
	v, ok := ParseJSON(text)
	if !ok {
		t.Fatalf("invalid JSON %s", text)
	}
	return v
}

func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	if Encode(got) != Encode(mustParse(t, want)) {
		t.Fatalf("got %s, want %s", Encode(got), want)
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
		id, ok, err := ConfigSelection("Devin", options, c.key, c.value)
		if err != nil || !ok || id != c.id {
			t.Fatalf("%s: id %q ok %v err %v", c.key, id, ok, err)
		}
	}
	if _, _, err := ConfigSelection("Devin", options, "model", "missing"); err == nil {
		t.Fatal("accepted a value the selector does not offer")
	}
	if _, ok, err := ConfigSelection("Devin", options, "missing", "value"); ok || err != nil {
		t.Fatalf("missing selector: ok %v err %v", ok, err)
	}
}

func TestSendsTextAndRejectsUnsupportedImagesBeforeFileAccess(t *testing.T) {
	blocks, err := PromptBlocks("Devin", "hello", nil, mustParse(t, `{}`))
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, blocks, `[{"type":"text","text":"hello"}]`)
	_, err = PromptBlocks("Devin", "hello", []string{"/missing.png"}, mustParse(t, `{}`))
	if err == nil || !strings.Contains(err.Error(), "does not support images") {
		t.Fatalf("err %v", err)
	}
}

var imageInit = `{"result":{"agentCapabilities":{"promptCapabilities":{"image":true}}}}`

func TestEmbedsImageBytesWithDetectedMimeType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.bin")
	mustWriteFile(t, path, "\x89PNG\r\n\x1a\nimage-data")
	blocks, err := PromptBlocks("Devin", "look", []string{path}, mustParse(t, imageInit))
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, blocks[1], `{"type":"image","mimeType":"image/png","data":"iVBORw0KGgppbWFnZS1kYXRh"}`)
}

func TestBoundsImageReadsAndRejectsUnknownContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.bin")
	init := mustParse(t, imageInit)
	mustWriteFile(t, path, "not an image")
	if _, err := PromptBlocks("Devin", "look", []string{path}, init); err == nil || !strings.Contains(err.Error(), "image format") {
		t.Fatalf("err %v", err)
	}
	if err := os.Truncate(path, maxImageBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := PromptBlocks("Devin", "look", []string{path}, init); err == nil || !strings.Contains(err.Error(), "20 MiB") {
		t.Fatalf("err %v", err)
	}
	// The limit is shared by all images of a prompt.
	half := filepath.Join(t.TempDir(), "half.png")
	mustWriteFile(t, half, "\x89PNG\r\n\x1a\n")
	if err := os.Truncate(half, maxImageBytes/2+1); err != nil {
		t.Fatal(err)
	}
	if _, err := PromptBlocks("Devin", "look", []string{half, half}, init); err == nil || !strings.Contains(err.Error(), "20 MiB") {
		t.Fatalf("err %v", err)
	}
}

func TestConvertsMCPServersAndChecksTransportCapabilities(t *testing.T) {
	config := []byte(`{"mcpServers":{"local":{"command":"/bin/tool","args":["--mcp"],"env":{"TOKEN":"secret"}},"remote":{"type":"http","url":"https://example.com/mcp","headers":{"Authorization":"Bearer secret"}},"off":{"disabled":true}}}`)
	if _, err := MCPServers("Devin", config, mustParse(t, `{}`)); err == nil {
		t.Fatal("accepted an HTTP server without the http capability")
	}
	init := mustParse(t, `{"result":{"agentCapabilities":{"mcpCapabilities":{"http":true,"sse":true}}}}`)
	servers, err := MCPServers("Devin", config, init)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, servers, `[
		{"name":"local","command":"/bin/tool","args":["--mcp"],"env":[{"name":"TOKEN","value":"secret"}]},
		{"name":"remote","type":"http","url":"https://example.com/mcp","headers":[{"name":"Authorization","value":"Bearer secret"}]}
	]`)
	sse, err := MCPServers("Devin", []byte(`{"mcpServers":{"remote":{"transport":"sse","url":"https://example.com/sse"}}}`), init)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, Get(sse[0], "type"), `"sse"`)
	if none, err := MCPServers("Devin", nil, init); err != nil || len(none) != 0 {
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
		if _, err := MCPServers("Devin", []byte(config), init); err == nil {
			t.Errorf("accepted %s", config)
		}
	}
}

func TestEmbedsTextAttachmentsOrUsesInlineFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "text.txt")
	mustWriteFile(t, path, "attached context")
	embedded := mustParse(t, `{"result":{"agentCapabilities":{"promptCapabilities":{"embeddedContext":true}}}}`)
	blocks, err := EmbedTextFiles("Devin", []any{}, []string{path}, embedded)
	if err != nil {
		t.Fatal(err)
	}
	if !IsString(Get(blocks[0], "type"), "resource") || !IsString(Pointer(blocks[0], "resource", "text"), "attached context") {
		t.Fatalf("blocks %s", Encode(blocks))
	}
	if uri, _ := AsString(Pointer(blocks[0], "resource", "uri")); !strings.HasPrefix(uri, "urn:jean:attachment:") {
		t.Fatalf("uri %q", uri)
	}
	fallback, err := EmbedTextFiles("Devin", []any{}, []string{path}, mustParse(t, `{}`))
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := AsString(Get(fallback[0], "text")); !IsString(Get(fallback[0], "type"), "text") || !strings.Contains(text, "attached context") {
		t.Fatalf("fallback %s", Encode(fallback))
	}
	if err := os.Truncate(path, maxTextBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := EmbedTextFiles("Devin", []any{}, []string{path}, mustParse(t, `{}`)); err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("err %v", err)
	}
}
