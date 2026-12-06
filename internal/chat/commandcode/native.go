package commandcode

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
)

// nativeTurn is the last turn of Command Code's own session file
// (~/.commandcode/projects/<project>/<session id>.jsonl): the tool calls and
// ordered blocks that headless stdout leaves out.
type nativeTurn struct {
	toolCalls []model.ToolCall
	blocks    []model.ContentBlock
}

func readNativeTurn(sessionID string) *nativeTurn {
	path, ok := findNativeSessionFile(sessionID)
	if !ok {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	turn := parseNativeTurn(string(data))
	if turn == nil {
		log.Printf("Command Code native session file had no parseable turn session=%s path=%s", sessionID, path)
	}
	return turn
}

func findNativeSessionFile(sessionID string) (string, bool) {
	// The id comes from CLI stderr or a stored session field; keep it to one
	// file name so it cannot read a .jsonl outside the projects dir.
	if sessionID == "." || sessionID == ".." || strings.ContainsAny(sessionID, `/\`) {
		return "", false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	projects := filepath.Join(home, ".commandcode", "projects")
	entries, err := os.ReadDir(projects)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		path := filepath.Join(projects, entry.Name(), sessionID+".jsonl")
		if _, err := os.Stat(path); err == nil {
			return path, true
		}
	}
	return "", false
}

// parseNativeTurn reads the entries after the last user entry. It returns
// nil when the file has no user entry or the turn has nothing to show.
func parseNativeTurn(jsonl string) *nativeTurn {
	var entries []any
	for _, line := range strings.Split(jsonl, "\n") {
		if entry, ok := parseJSON(line); ok {
			entries = append(entries, entry)
		}
	}
	lastUser := -1
	for i, entry := range entries {
		if role, ok := asStr(get(entry, "role")); ok && role == "user" {
			lastUser = i
		}
	}
	if lastUser < 0 {
		return nil
	}
	turn := &nativeTurn{}
	for _, entry := range entries[lastUser+1:] {
		role, _ := asStr(get(entry, "role"))
		content, _ := get(entry, "content")
		blocks, ok := content.([]any)
		if !ok {
			continue
		}
		for _, block := range blocks {
			blockType, _ := asStr(get(block, "type"))
			switch {
			case role == "assistant" && blockType == "text":
				if text, ok := asStr(get(block, "text")); ok {
					turn.blocks = append(turn.blocks, model.TextBlock(text))
				}
			case role == "assistant" && blockType == "tool-call":
				id, ok := asStr(first(block, "toolCallId", "tool_call_id", "id"))
				if !ok {
					continue
				}
				name := "tool"
				if n, ok := asStr(first(block, "toolName", "name")); ok {
					name = n
				}
				input, _ := get(block, "input")
				name, input = normalizeToolCall(name, input)
				turn.toolCalls = append(turn.toolCalls, model.ToolCall{ID: id, Name: name, Input: mustValue(input)})
				turn.blocks = append(turn.blocks, model.ToolUseBlock(id))
			case role == "tool" && blockType == "tool-result":
				id, ok := asStr(first(block, "toolCallId", "tool_call_id", "toolUseId", "tool_use_id"))
				if !ok {
					continue
				}
				var output *string
				if value, ok := first(block, "output", "content"); ok {
					output = outputString(value)
				}
				for i := range turn.toolCalls {
					if turn.toolCalls[i].ID == id {
						turn.toolCalls[i].Output = output
						break
					}
				}
			}
		}
	}
	if len(turn.toolCalls) == 0 && len(turn.blocks) == 0 {
		return nil
	}
	return turn
}

// normalizeToolCall maps Command Code tool names and inputs to the ones
// Jean's tool cards render.
func normalizeToolCall(name string, input any) (string, any) {
	object, ok := input.(map[string]any)
	if !ok {
		return name, input
	}
	// pick copies the first present key of from into out as key.
	pick := func(out map[string]any, key string, from ...string) {
		if value, ok := first(object, from...); ok {
			out[key] = value
		}
	}
	switch name {
	case "read_file":
		out := map[string]any{}
		pick(out, "file_path", "absolutePath", "filePath", "path")
		pick(out, "limit", "limit")
		pick(out, "offset", "offset")
		return "Read", out
	case "write_file":
		out := map[string]any{}
		pick(out, "file_path", "filePath", "absolutePath", "path")
		pick(out, "content", "content")
		return "Write", out
	case "read_multiple_files":
		out := map[string]any{}
		pick(out, "path", "targetDirectory", "path")
		pick(out, "include", "include")
		return "ReadMultipleFiles", out
	case "shell_command":
		return "Bash", input
	case "read_directory", "list":
		return "List", input
	case "glob":
		return "Glob", input
	case "grep":
		return "Grep", input
	}
	return name, input
}

// outputString is a tool result as text: a string, its "value" or "text"
// string, else its JSON. null is no output.
func outputString(value any) *string {
	if s, ok := value.(string); ok {
		return &s
	}
	for _, key := range []string{"value", "text"} {
		if s, ok := asStr(get(value, key)); ok {
			return &s
		}
	}
	if value == nil {
		return nil
	}
	s := string(mustValue(value))
	return &s
}

// parseJSON decodes one JSON value, numbers kept as json.Number (Rust
// serde_json::from_str::<Value>).
func parseJSON(line string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

// get reports a present key even when its value is null, so first stops at
// the first key that exists, as Rust's .get(a).or_else(|| .get(b)) does.
func get(v any, key string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	value, ok := m[key]
	return value, ok
}

func first(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		if value, ok := get(v, key); ok {
			return value, true
		}
	}
	return nil, false
}

func asStr(v any, present bool) (string, bool) {
	if !present {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// mustValue converts decoded JSON to a model.Value; absent becomes null.
func mustValue(v any) model.Value {
	value, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return value
}
