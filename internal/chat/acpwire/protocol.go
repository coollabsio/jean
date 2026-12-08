package acpwire

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// ACP v1 session and prompt helpers. See
// https://agentclientprotocol.com/protocol/v1/session-setup. label names the
// agent in errors ("Devin", "Kiro").

const (
	maxImageBytes = 20 * 1024 * 1024
	maxTextBytes  = 2 * 1024 * 1024
)

// ConfigSelection resolves an advertised selector by id, then by category,
// and checks that it offers requested (flat or grouped select values). ok is
// false when no selector matches, which is not an error: the caller decides
// whether the setting is required. See
// https://agentclientprotocol.com/protocol/v1/session-config-options.
func ConfigSelection(label string, configOptions any, categoryOrID, requested string) (id string, ok bool, err error) {
	options, _ := AsArray(configOptions)
	var option any
	for _, candidate := range options {
		if IsString(Get(candidate, "id"), categoryOrID) {
			option = candidate
			break
		}
	}
	if option == nil {
		for _, candidate := range options {
			if IsString(Get(candidate, "category"), categoryOrID) {
				option = candidate
				break
			}
		}
	}
	if option == nil {
		return "", false, nil
	}
	id, isStr := AsString(Get(option, "id"))
	if !isStr {
		return "", false, fmt.Errorf("%s ACP returned a configuration option without an ID", label)
	}
	if !IsString(Get(option, "type"), "select") || !offersValue(Get(option, "options"), requested) {
		return "", false, fmt.Errorf("%s ACP does not offer '%s' for '%s'.", label, requested, id)
	}
	return id, true, nil
}

func offersValue(values any, requested string) bool {
	list, ok := AsArray(values)
	if !ok {
		return false
	}
	for _, value := range list {
		if IsString(Get(value, "value"), requested) {
			return true
		}
		group, _ := AsArray(Get(value, "options"))
		for _, grouped := range group {
			if IsString(Get(grouped, "value"), requested) {
				return true
			}
		}
	}
	return false
}

// readAttachment reads a regular file of at most limit bytes. what names the
// attachment kind in errors ("image", "text attachment").
func readAttachment(path, what string, limit int64, tooLarge string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("Cannot open %s '%s': %v", what, path, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("Cannot inspect %s '%s': %v", what, path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s '%s' is not a regular file.", capitalize(what), path)
	}
	if info.Size() > limit {
		return nil, errors.New(tooLarge)
	}
	// The file can grow after the stat: read one byte past the limit.
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("Cannot read %s '%s': %v", what, path, err)
	}
	if int64(len(data)) > limit {
		return nil, errors.New(tooLarge)
	}
	return data, nil
}

func capitalize(s string) string {
	return strings.ToUpper(s[:1]) + s[1:]
}

// PromptBlocks builds the session/prompt content: the text, then each image
// base64-encoded with its sniffed MIME type, at most 20 MiB of image bytes in
// total. See https://agentclientprotocol.com/protocol/v1/content.
func PromptBlocks(label, message string, imagePaths []string, init any) ([]any, error) {
	if len(imagePaths) > 0 && !IsTrue(Pointer(init, "result", "agentCapabilities", "promptCapabilities", "image")) {
		return nil, fmt.Errorf("This %s ACP server does not support images.", label)
	}
	blocks := []any{map[string]any{"type": "text", "text": message}}
	remaining := int64(maxImageBytes)
	for _, path := range imagePaths {
		data, err := readAttachment(path, "image", remaining, label+" image attachments exceed the 20 MiB limit.")
		if err != nil {
			return nil, err
		}
		remaining -= int64(len(data))
		mime := imageMIME(data)
		if mime == "" {
			return nil, fmt.Errorf("Unsupported image format for '%s'. Use PNG, JPEG, GIF, or WebP.", path)
		}
		blocks = append(blocks, map[string]any{
			"type": "image", "mimeType": mime, "data": base64.StdEncoding.EncodeToString(data),
		})
	}
	return blocks, nil
}

func imageMIME(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case bytes.HasPrefix(data, []byte("RIFF")) && len(data) >= 12 && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// MCPServers translates Jean's MCP config JSON ({"mcpServers": {...}})
// to ACP v1 server entries, in name order. config nil means no config.
// Disabled servers are dropped; HTTP and SSE servers need the matching
// agent capability.
func MCPServers(label string, config []byte, init any) ([]any, error) {
	if config == nil {
		return []any{}, nil
	}
	parsed, ok := ParseJSON(string(config))
	if !ok {
		return nil, fmt.Errorf("Invalid %s MCP configuration: %s", label, JSONError(config))
	}
	servers, ok := Get(parsed, "mcpServers").(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s MCP configuration must contain an mcpServers object", label)
	}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	slices.Sort(names)
	result := []any{}
	for _, name := range names {
		entry, err := acpMCPServer(label, name, servers[name], init)
		if err != nil {
			return nil, err
		}
		if entry != nil {
			result = append(result, entry)
		}
	}
	return result, nil
}

// acpMCPServer converts one server; nil for a disabled one.
func acpMCPServer(label, name string, server any, init any) (map[string]any, error) {
	if IsTrue(Get(server, "disabled")) {
		return nil, nil
	}
	if _, ok := server.(map[string]any); !ok || strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("Invalid MCP server '%s'.", name)
	}
	transport := "stdio"
	if value, ok := GetFirst(server, "type", "transport"); ok {
		s, isStr := AsString(value)
		if !isStr {
			return nil, fmt.Errorf("Invalid MCP transport for '%s'.", name)
		}
		transport = s
	} else if _, hasURL := Lookup(server, "url"); hasURL {
		transport = "http"
	}
	requiredString := func(key string) (string, error) {
		s, ok := AsString(Get(server, key))
		if !ok || strings.TrimSpace(s) == "" {
			return "", fmt.Errorf("MCP server '%s' requires '%s'.", name, key)
		}
		return s, nil
	}
	switch transport {
	case "stdio":
		command, err := requiredString("command")
		if err != nil {
			return nil, err
		}
		args := []any{}
		if raw, present := Lookup(server, "args"); present {
			list, ok := AsArray(raw)
			if !ok || slices.ContainsFunc(list, func(arg any) bool { _, s := arg.(string); return !s }) {
				return nil, fmt.Errorf("MCP server '%s' args must be strings.", name)
			}
			args = list
		}
		env, err := mcpKeyValues(server, name, "env")
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "command": command, "args": args, "env": env}, nil
	case "http", "sse":
		if !IsTrue(Pointer(init, "result", "agentCapabilities", "mcpCapabilities", transport)) {
			return nil, fmt.Errorf("%s ACP does not support '%s' MCP server '%s'.", label, transport, name)
		}
		url, err := requiredString("url")
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
			return nil, fmt.Errorf("MCP server '%s' requires an HTTP or HTTPS URL.", name)
		}
		headers, err := mcpKeyValues(server, name, "headers")
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "type": transport, "url": url, "headers": headers}, nil
	}
	return nil, fmt.Errorf("Unsupported MCP transport '%s' for '%s'.", transport, name)
}

// mcpKeyValues turns {"KEY": "value"} into [{"name": "KEY", "value": "value"}].
func mcpKeyValues(server any, name, field string) ([]any, error) {
	raw, present := Lookup(server, field)
	if !present {
		return []any{}, nil
	}
	entries, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("MCP server '%s' %s must be an object.", name, field)
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	result := make([]any, 0, len(keys))
	for _, key := range keys {
		value, ok := AsString(entries[key])
		if !ok {
			return nil, fmt.Errorf("MCP server '%s' %s values must be strings.", name, field)
		}
		result = append(result, map[string]any{"name": key, "value": value})
	}
	return result, nil
}

// EmbedTextFiles appends text attachments to the prompt, at most 2 MiB in
// total. Agents with embeddedContext get resource blocks (a URN, not a file
// URI, identifies the attachment); others get the text inline, so the
// content arrives even without local file access.
func EmbedTextFiles(label string, blocks []any, paths []string, init any) ([]any, error) {
	embedded := IsTrue(Pointer(init, "result", "agentCapabilities", "promptCapabilities", "embeddedContext"))
	remaining := int64(maxTextBytes)
	attachments := make([]any, 0, len(paths))
	for _, path := range paths {
		data, err := readAttachment(path, "text attachment", remaining, label+" text attachments exceed the 2 MiB limit.")
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(data) {
			return nil, fmt.Errorf("Cannot read text attachment '%s': stream did not contain valid UTF-8", path)
		}
		remaining -= int64(len(data))
		text := string(data)
		if embedded {
			uri := "urn:jean:attachment:" + base64.RawURLEncoding.EncodeToString([]byte(path))
			attachments = append(attachments, map[string]any{
				"type":     "resource",
				"resource": map[string]any{"uri": uri, "mimeType": "text/plain", "text": text},
			})
		} else {
			attachments = append(attachments, map[string]any{
				"type": "text", "text": fmt.Sprintf("Text attachment: %s\n\n%s", path, text),
			})
		}
	}
	return append(blocks, attachments...), nil
}

// LocalMCPServers is the frontend's MCP config (Jean MCP merged in by the
// orchestrator) plus agent-browser, as ACP server entries.
func LocalMCPServers(rt *core.Runtime, label, mcpConfig string, init any) ([]any, error) {
	var config any = map[string]any{"mcpServers": map[string]any{}}
	if mcpConfig != "" {
		parsed, ok := ParseJSON(mcpConfig)
		if !ok {
			return nil, fmt.Errorf("Invalid %s MCP configuration: %s", label, JSONError([]byte(mcpConfig)))
		}
		config = parsed
	}
	servers, ok := Get(config, "mcpServers").(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s MCP configuration must contain an mcpServers object", label)
	}
	servers["agent-browser"] = agentbrowser.RuntimeMCPEntry(rt)
	data, err := json.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("Invalid %s MCP configuration: %v", label, err)
	}
	return MCPServers(label, data, init)
}

// PreparedMessage puts the system prompt, when there is one, before the
// message: ACP has no system prompt field.
func PreparedMessage(message, systemPrompt string) string {
	if prompt := strings.TrimSpace(systemPrompt); prompt != "" {
		return "<system_instructions>\n" + prompt + "\n</system_instructions>\n\n" + message
	}
	return message
}

// FindRun returns the run with runID, nil when absent.
func FindRun(metadata *model.SessionMetadata, runID string) *model.RunEntry {
	for i := range metadata.Runs {
		if metadata.Runs[i].RunID == runID {
			return &metadata.Runs[i]
		}
	}
	return nil
}

// FindOption returns the first config option whose key equals value.
func FindOption(config any, key, value string) any {
	options, _ := AsArray(config)
	for _, option := range options {
		if IsString(Get(option, key), value) {
			return option
		}
	}
	return nil
}
