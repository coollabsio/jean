package grok

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Grok tool normalization: Grok ACP often titles a tool with a human summary
// (grep pattern, "Read `path`", "Execute `cmd`") and puts the real tool type
// in rawInput.variant. Jean maps both onto its display tool names so the UI
// can render Read/Bash/Grep affordances. Rust: grok.rs map_grok_tool_name
// through normalize_grok_tool_call.

const grokSyntheticPlanToolName = "ExitPlanMode"

var grokToolNames = func() map[string]string {
	m := map[string]string{}
	add := func(name string, raws ...string) {
		for _, raw := range raws {
			m[raw] = name
		}
	}
	add("Bash", "Bash", "bash", "Shell", "shell", "CursorShell", "run_terminal_cmd", "run_terminal_command", "shell_command", "Execute")
	add("Grep", "Grep", "grep", "CursorGrep")
	add("Glob", "Glob", "glob", "CursorGlob")
	add("Read", "Read", "ReadFile", "CursorRead", "read_file", "readFile")
	add("Write", "Write", "write", "WriteFile", "CursorWrite", "write_file", "writeFile")
	add("Edit", "Edit", "EditFile", "edit_file", "SearchReplace", "search_replace", "StrReplace", "str_replace", "CursorStrReplace")
	add("Delete", "Delete", "DeleteFile", "delete_file")
	add("List", "List", "ListDir", "list_dir", "LS", "ls", "read_directory")
	add("WebFetch", "WebFetch", "web_fetch", "WebFetchTool", "Fetch")
	add("WebSearch", "WebSearch", "web_search", "WebSearchTool", "Web search")
	add("Task", "Task", "task", "spawn_subagent")
	add("WaitForAgents", "TaskOutput", "get_command_or_subagent_output")
	add("Agent", "Agent", "agent", "SubAgent", "subagent")
	add("TodoWrite", "TodoWrite", "CursorTodoWrite", "todo_write", "todowrite", "Todo", "Todos", "todo")
	add("EnterPlanMode", "EnterPlanMode", "enter_plan_mode")
	add(grokSyntheticPlanToolName, "ExitPlanMode", "exit_plan_mode")
	return m
}()

// mapGrokToolName is map_grok_tool_name; ok false is None.
func mapGrokToolName(raw string) (string, bool) {
	name, ok := grokToolNames[strings.TrimSpace(raw)]
	return name, ok
}

func normalizeTodoStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "completed", "complete", "done", "finished":
		return "completed"
	case "in_progress", "in-progress", "inprogress", "running", "active":
		return "in_progress"
	case "cancelled", "canceled", "skipped":
		return "cancelled"
	}
	return "pending"
}

// firstPresent is Rust's map.get(a).or_else(|| map.get(b))...: the first key
// that exists (a JSON null counts as present).
func firstPresent(object map[string]any, keys ...string) any {
	for _, key := range keys {
		if v, ok := object[key]; ok {
			return v
		}
	}
	return nil
}

func trimmedNonEmpty(value any) (string, bool) {
	s, ok := value.(string)
	if !ok {
		return "", false
	}
	s = strings.TrimSpace(s)
	return s, s != ""
}

// normalizeTodoItem shapes one todo as Jean's {id?, content, activeForm,
// status}. Status-only merge patches (id + status, null content) are kept.
// Rust: normalize_todo_item_value.
func normalizeTodoItem(item any) (map[string]any, bool) {
	object, ok := item.(map[string]any)
	if !ok {
		return nil, false
	}
	id, hasID := object["id"]
	hasID = hasID && id != nil
	content, hasContent := trimmedNonEmpty(firstPresent(object, "content", "text", "title"))
	if !hasContent && !hasID {
		return nil, false
	}
	activeForm, ok := trimmedNonEmpty(firstPresent(object, "activeForm", "active_form"))
	if !ok {
		activeForm = content
	}
	status := "pending"
	if s, ok := object["status"].(string); ok {
		status = normalizeTodoStatus(s)
	}
	out := map[string]any{"content": content, "activeForm": activeForm, "status": status}
	if hasID {
		out["id"] = id
	}
	return out, true
}

// normalizeTodosArray is normalize_todos_array: non-arrays pass through.
func normalizeTodosArray(todos any) any {
	items, ok := todos.([]any)
	if !ok {
		return todos
	}
	out := []any{}
	for _, item := range items {
		if normalized, ok := normalizeTodoItem(item); ok {
			out = append(out, normalized)
		}
	}
	return out
}

func nonEmptyString(value any) bool {
	s, ok := value.(string)
	return ok && s != ""
}

// mergeTodoSnapshot merges TodoWrite patches into the running snapshot.
// Without merge the incoming list replaces it; with merge items upsert by id
// (status always updates; empty content keeps the old label). Rust:
// merge_todo_snapshot.
func mergeTodoSnapshot(existing []any, incoming any, merge bool) []any {
	incomingItems, _ := normalizeTodosArray(incoming).([]any)
	if !merge || len(existing) == 0 {
		result := []any{}
		for _, item := range incomingItems {
			if nonEmptyString(get(item, "content")) {
				result = append(result, item)
			}
		}
		return result
	}
	result := append([]any{}, existing...)
	for _, item := range incomingItems {
		object := item.(map[string]any)
		id, hasID := object["id"]
		newContentEmpty := !nonEmptyString(object["content"])
		if !hasID {
			if !newContentEmpty {
				result = append(result, item)
			}
			continue
		}
		pos := -1
		for i, existingItem := range result {
			if existingID, ok := asObject(existingItem)["id"]; ok && jsonEqual(existingID, id) {
				pos = i
				break
			}
		}
		if pos < 0 {
			if !newContentEmpty {
				result = append(result, item)
			}
			continue
		}
		merged := map[string]any{}
		for k, v := range asObject(result[pos]) {
			merged[k] = v
		}
		if status, ok := object["status"]; ok {
			merged["status"] = status
		}
		if !newContentEmpty {
			if content, ok := object["content"]; ok {
				merged["content"] = content
				if active, ok := object["activeForm"]; ok {
					merged["activeForm"] = active
				} else {
					merged["activeForm"] = content
				}
			}
		}
		result[pos] = merged
	}
	return result
}

const grokACPPlanTodoToolID = "grok-acp-plan"

// extractACPPlanTodoWrite turns an ACP `plan` update into a synthetic
// TodoWrite call. Rust: extract_acp_plan_todo_write.
func extractACPPlanTodoWrite(update any) (parsedToolCall, bool) {
	entries, ok := get(update, "entries").([]any)
	if !ok || len(entries) == 0 {
		return parsedToolCall{}, false
	}
	todos := []any{}
	for idx, entry := range entries {
		object, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		content, ok := trimmedNonEmpty(firstPresent(object, "content", "text", "title"))
		if !ok {
			continue
		}
		status := "pending"
		if s, ok := object["status"].(string); ok {
			status = normalizeTodoStatus(s)
		}
		id := strconv.Itoa(idx + 1)
		switch v := object["id"].(type) {
		case string:
			if v != "" {
				id = v
			}
		case json.Number:
			id = v.String()
		}
		todos = append(todos, map[string]any{"id": id, "content": content, "activeForm": content, "status": status})
	}
	if len(todos) == 0 {
		return parsedToolCall{}, false
	}
	return parsedToolCall{
		ID:    grokACPPlanTodoToolID,
		Name:  "TodoWrite",
		Input: map[string]any{"todos": todos, "merge": false},
	}, true
}

// applyTodoWriteSnapshot folds a TodoWrite call into the snapshot and
// rewrites its input to the full merged list. Rust: apply_todo_write_snapshot.
func applyTodoWriteSnapshot(tool *parsedToolCall, snapshot *[]any) {
	if tool.Name != "TodoWrite" {
		return
	}
	merge, _ := get(tool.Input, "merge").(bool)
	incoming, ok := asObject(tool.Input)["todos"]
	if !ok {
		incoming = []any{}
	}
	*snapshot = mergeTodoSnapshot(*snapshot, incoming, merge)
	input := inputAsObject(&tool.Input)
	input["todos"] = append([]any{}, *snapshot...)
	input["merge"] = false
}

// inputAsObject makes *input an object (replacing a non-object) and returns it.
func inputAsObject(input *any) map[string]any {
	object, ok := (*input).(map[string]any)
	if !ok {
		object = map[string]any{}
		*input = object
	}
	return object
}

// takeStringField is take_string_field: it removes the first present key
// and returns its value as text. A non-string, non-null value goes back
// under its key and ends the search.
func takeStringField(object map[string]any, keys ...string) (string, bool) {
	for _, key := range keys {
		value, ok := object[key]
		if !ok {
			continue
		}
		delete(object, key)
		switch v := value.(type) {
		case string:
			if v != "" {
				return v, true
			}
		case json.Number:
			return v.String(), true
		case bool:
			return strconv.FormatBool(v), true
		case nil:
		default:
			object[key] = value
			return "", false
		}
	}
	return "", false
}

func ensureStringField(object map[string]any, target string, sources ...string) {
	if nonEmptyString(object[target]) {
		return
	}
	if value, ok := takeStringField(object, sources...); ok {
		object[target] = value
	}
}

func stripVariantFields(object map[string]any) {
	delete(object, "variant")
	if t, ok := object["type"].(string); ok {
		if _, mapped := mapGrokToolName(t); mapped {
			delete(object, "type")
		}
	}
}

// inferNameFromTitle infers a tool from a Grok ACP display title.
func inferNameFromTitle(title string) (string, bool) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return "", false
	}
	if mapped, ok := mapGrokToolName(trimmed); ok {
		return mapped, true
	}
	lower := strings.ToLower(trimmed)
	prefix := func(prefixes ...string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(lower, p) {
				return true
			}
		}
		return false
	}
	switch {
	case prefix("web search"):
		return "WebSearch", true
	case prefix("fetch:", "fetch "):
		return "WebFetch", true
	case prefix("execute ", "execute`", "run "):
		return "Bash", true
	case prefix("read ", "read`"):
		return "Read", true
	case prefix("write ", "write`"):
		return "Write", true
	case prefix("edit ", "edit`"):
		return "Edit", true
	case prefix("list ", "list`"):
		return "List", true
	case prefix("grep ", "search "):
		return "Grep", true
	case strings.Contains(lower, "todo") || lower == "updating plan" || prefix("update plan", "updating tasks", "update tasks"):
		return "TodoWrite", true
	}
	return "", false
}

func restAfterPrefix(title string, prefixes ...string) (string, bool) {
	trimmed := strings.TrimSpace(title)
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(trimmed, p); ok {
			if rest = strings.TrimSpace(rest); rest != "" {
				return rest, true
			}
		}
	}
	return "", false
}

// normalizeGrokToolCall maps a Grok tool call onto Jean's tool names and
// Claude-style input keys. Rust: normalize_grok_tool_call.
func normalizeGrokToolCall(tool parsedToolCall) parsedToolCall {
	originalName := tool.Name
	input := tool.Input
	name := originalName
	variant := ""
	if object, ok := input.(map[string]any); ok {
		if v, ok := firstPresent(object, "variant", "type").(string); ok {
			variant = v
		}
	}
	if mapped, ok := mapGrokToolName(variant); ok && variant != "" {
		name = mapped
	} else if mapped, ok := mapGrokToolName(originalName); ok {
		name = mapped
	} else if mapped, ok := inferNameFromTitle(originalName); ok {
		name = mapped
	}

	object := inputAsObject(&input)
	stripVariantFields(object)
	filePathKeys := []string{"file_path", "target_file", "path", "filePath", "absolutePath"}
	switch name {
	case "Read":
		ensureStringField(object, "file_path", filePathKeys...)
	case "Write", "Edit", "Delete":
		ensureStringField(object, "file_path", filePathKeys...)
		ensureStringField(object, "old_string", "old_string", "oldText", "old_text")
		ensureStringField(object, "new_string", "new_string", "newText", "new_text")
		if name == "Write" {
			ensureStringField(object, "content", "content", "contents")
		}
	case "List":
		ensureStringField(object, "path", "path", "target_directory", "targetDirectory", "directory")
	case "Bash":
		ensureStringField(object, "command", "command", "cmd", "shell")
	case "Grep":
		ensureStringField(object, "pattern", "pattern", "query", "regex")
		ensureStringField(object, "path", "path", "target_directory", "directory")
		ensureStringField(object, "glob", "glob", "include")
		if _, ok := object["case_insensitive"]; !ok {
			if flag, _ := object["-i"].(bool); flag {
				object["case_insensitive"] = true
			}
		}
	case "Glob":
		ensureStringField(object, "pattern", "pattern", "glob_pattern", "glob")
		ensureStringField(object, "path", "path", "target_directory", "targetDirectory", "directory")
	case "WebSearch":
		if !nonEmptyString(object["query"]) {
			if query, ok := restAfterPrefix(originalName, "Web search:", "Web search", "WebSearch:", "web_search:"); ok {
				object["query"] = query
			}
		}
	case "WebFetch":
		ensureStringField(object, "url", "url", "uri", "href")
		if !nonEmptyString(object["url"]) {
			if url, ok := restAfterPrefix(originalName, "Fetch:", "Fetch", "WebFetch:"); ok {
				object["url"] = url
			}
		}
	case "TodoWrite":
		if todos, ok := object["todos"]; ok {
			object["todos"] = normalizeTodosArray(todos)
		} else if items, ok := object["items"]; ok {
			object["todos"] = normalizeTodosArray(items)
			delete(object, "items")
		}
	case "WaitForAgents":
		if _, ok := object["receiver_thread_ids"]; !ok {
			if ids, ok := object["task_ids"]; ok {
				delete(object, "task_ids")
				object["receiver_thread_ids"] = ids
			}
		}
	}
	tool.Name = name
	tool.Input = input
	return tool
}

// stripANSI removes CSI escape sequences (and lone ESC characters).
func stripANSI(input string) string {
	var out strings.Builder
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		if runes[i] != 0x1b {
			out.WriteRune(runes[i])
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '[' {
			i++
			for i+1 < len(runes) {
				i++
				if runes[i] >= '@' && runes[i] <= '~' {
					break
				}
			}
		}
	}
	return out.String()
}

// grokDefaultModel is used when no Grok model is supplied.
const grokDefaultModel = "grok-4.6"

// rawGrokModel strips "grok/" and maps legacy CLI defaults; "" is None.
func rawGrokModel(m string) string {
	m = strings.TrimPrefix(m, "grok/")
	switch m {
	case "grok-build-0.1", "grok-composer-2.5-fast":
		return "grok-4.5"
	}
	return m
}

// resolveOneShotGrokModel coerces non-Grok model ids (the magic prompts
// share a Claude default) to the Grok default.
func resolveOneShotGrokModel(m string) string {
	if strings.HasPrefix(strings.TrimPrefix(m, "grok/"), "grok") {
		return m
	}
	return grokDefaultModel
}
