package devin

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// ACP v1 session and prompt helpers. Rust: devin_protocol.rs. See
// https://agentclientprotocol.com/protocol/v1/session-setup.

const (
	maxImageBytes = 20 * 1024 * 1024
	maxTextBytes  = 2 * 1024 * 1024
)

// sessionRequest picks session/load for a saved session and session/new
// otherwise. ACP v1 loads only with the loadSession capability; a saved
// session that cannot load is an error, never a silent new conversation.
func sessionRequest(init any, existingID, cwd string) (string, map[string]any, error) {
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if existingID == "" {
		return "session/new", params, nil
	}
	if !isTrue(pointer(init, "result", "agentCapabilities", "loadSession")) {
		return "", nil, errors.New("Devin ACP cannot load the saved session. Start a new chat session.")
	}
	params["sessionId"] = existingID
	return "session/load", params, nil
}

// configSelection resolves an advertised selector by id, then by category,
// and checks that it offers requested (flat or grouped select values). ok is
// false when no selector matches, which is not an error: the caller decides
// whether the setting is required. See
// https://agentclientprotocol.com/protocol/v1/session-config-options.
func configSelection(configOptions any, categoryOrID, requested string) (id string, ok bool, err error) {
	options, _ := asArray(configOptions)
	var option any
	for _, candidate := range options {
		if isString(get(candidate, "id"), categoryOrID) {
			option = candidate
			break
		}
	}
	if option == nil {
		for _, candidate := range options {
			if isString(get(candidate, "category"), categoryOrID) {
				option = candidate
				break
			}
		}
	}
	if option == nil {
		return "", false, nil
	}
	id, isStr := asString(get(option, "id"))
	if !isStr {
		return "", false, errors.New("Devin ACP returned a configuration option without an ID")
	}
	if !isString(get(option, "type"), "select") || !offersValue(get(option, "options"), requested) {
		return "", false, fmt.Errorf("Devin ACP does not offer '%s' for '%s'.", requested, id)
	}
	return id, true, nil
}

func offersValue(values any, requested string) bool {
	list, ok := asArray(values)
	if !ok {
		return false
	}
	for _, value := range list {
		if isString(get(value, "value"), requested) {
			return true
		}
		group, _ := asArray(get(value, "options"))
		for _, grouped := range group {
			if isString(get(grouped, "value"), requested) {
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

// promptBlocks builds the session/prompt content: the text, then each image
// base64-encoded with its sniffed MIME type, at most 20 MiB of image bytes in
// total. See https://agentclientprotocol.com/protocol/v1/content.
func promptBlocks(message string, imagePaths []string, init any) ([]any, error) {
	if len(imagePaths) > 0 && !isTrue(pointer(init, "result", "agentCapabilities", "promptCapabilities", "image")) {
		return nil, errors.New("This Devin ACP server does not support images.")
	}
	blocks := []any{map[string]any{"type": "text", "text": message}}
	remaining := int64(maxImageBytes)
	for _, path := range imagePaths {
		data, err := readAttachment(path, "image", remaining, "Devin image attachments exceed the 20 MiB limit.")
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

// acpMCPServers translates Jean's MCP config JSON ({"mcpServers": {...}})
// to ACP v1 server entries, in name order. config nil means no config.
// Disabled servers are dropped; HTTP and SSE servers need the matching
// agent capability.
func acpMCPServers(config []byte, init any) ([]any, error) {
	if config == nil {
		return []any{}, nil
	}
	parsed, ok := parseJSON(string(config))
	if !ok {
		return nil, fmt.Errorf("Invalid Devin MCP configuration: %s", jsonError(config))
	}
	servers, ok := get(parsed, "mcpServers").(map[string]any)
	if !ok {
		return nil, errors.New("Devin MCP configuration must contain an mcpServers object")
	}
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	slices.Sort(names)
	result := []any{}
	for _, name := range names {
		entry, err := acpMCPServer(name, servers[name], init)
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
func acpMCPServer(name string, server any, init any) (map[string]any, error) {
	if isTrue(get(server, "disabled")) {
		return nil, nil
	}
	if _, ok := server.(map[string]any); !ok || strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("Invalid MCP server '%s'.", name)
	}
	transport := "stdio"
	if value, ok := getFirst(server, "type", "transport"); ok {
		s, isStr := asString(value)
		if !isStr {
			return nil, fmt.Errorf("Invalid MCP transport for '%s'.", name)
		}
		transport = s
	} else if _, hasURL := lookup(server, "url"); hasURL {
		transport = "http"
	}
	requiredString := func(key string) (string, error) {
		s, ok := asString(get(server, key))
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
		if raw, present := lookup(server, "args"); present {
			list, ok := asArray(raw)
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
		if !isTrue(pointer(init, "result", "agentCapabilities", "mcpCapabilities", transport)) {
			return nil, fmt.Errorf("Devin ACP does not support '%s' MCP server '%s'.", transport, name)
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
	raw, present := lookup(server, field)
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
		value, ok := asString(entries[key])
		if !ok {
			return nil, fmt.Errorf("MCP server '%s' %s values must be strings.", name, field)
		}
		result = append(result, map[string]any{"name": key, "value": value})
	}
	return result, nil
}

// embedTextFiles appends text attachments to the prompt, at most 2 MiB in
// total. Agents with embeddedContext get resource blocks (a URN, not a file
// URI, identifies the attachment); others get the text inline, so the
// content arrives even without local file access.
func embedTextFiles(blocks []any, paths []string, init any) ([]any, error) {
	embedded := isTrue(pointer(init, "result", "agentCapabilities", "promptCapabilities", "embeddedContext"))
	remaining := int64(maxTextBytes)
	attachments := make([]any, 0, len(paths))
	for _, path := range paths {
		data, err := readAttachment(path, "text attachment", remaining, "Devin text attachments exceed the 2 MiB limit.")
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

// cloudReferencePaths resolves the [File: ...] and [Skill: ...] attachment
// markers of a message to absolute paths, because a cloud session cannot
// read Jean's local files. A skill directory resolves to its SKILL.md.
// Directory attachments are refused. Only the exact marker format counts,
// never arbitrary prose.
func cloudReferencePaths(message, cwd string) ([]string, error) {
	const (
		fileSuffix  = " - Use the Read tool to view this file]"
		skillSuffix = " - Read and use this skill to guide your response]"
	)
	paths := []string{}
	markers := strings.Split(message, "[")
	for _, marker := range markers[1:] {
		if strings.HasPrefix(marker, "Directory: ") && strings.Contains(marker, "]") {
			return nil, errors.New("Devin cloud sessions cannot read local directory attachments. Attach individual files instead.")
		}
		var reference, suffix string
		skill := false
		if rest, ok := strings.CutPrefix(marker, "File: "); ok {
			reference, suffix = rest, fileSuffix
		} else if rest, ok := strings.CutPrefix(marker, "Skill: "); ok {
			reference, suffix, skill = rest, skillSuffix, true
		} else {
			continue
		}
		path, _, found := strings.Cut(reference, suffix)
		if !found {
			continue
		}
		if strings.TrimSpace(path) == "" {
			return nil, errors.New("Devin cloud attachment path is empty.")
		}
		path = joinPath(cwd, path)
		if !filepath.IsAbs(path) {
			return nil, errors.New("Devin cloud attachments require an absolute working directory.")
		}
		if skill {
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				path = joinPath(path, "SKILL.md")
			}
		}
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// joinPath is Rust's Path::join: an absolute path replaces base, and nothing
// is cleaned.
func joinPath(base, path string) string {
	if filepath.IsAbs(path) || base == "" {
		return path
	}
	if os.IsPathSeparator(base[len(base)-1]) {
		return base + path
	}
	return base + string(filepath.Separator) + path
}
