package transcript

import (
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// ErrorWillRetry reads willRetry of an error notification.
func ErrorWillRetry(params any) bool { return jv.True(params, "willRetry") }

var itemTypeNames = map[string]string{
	"commandExecution":    "command_execution",
	"fileChange":          "file_change",
	"mcpToolCall":         "mcp_tool_call",
	"agentMessage":        "agent_message",
	"collabAgentToolCall": "collab_tool_call",
	"subAgentActivity":    "sub_agent_activity",
	"todoList":            "todo_list",
	"webSearch":           "web_search",
	"imageGeneration":     "image_generation",
	"imageView":           "image_view",
	"contextCompaction":   "context_compaction",
	"userMessage":         "user_message",
	"dynamicToolCall":     "dynamic_tool_call",
	"hookPrompt":          "hook_prompt",
	"enteredReviewMode":   "entered_review_mode",
	"exitedReviewMode":    "exited_review_mode",
}

var itemFieldNames = [][2]string{
	{"aggregatedOutput", "aggregated_output"},
	{"agentsStates", "agents_states"},
	{"agentThreadId", "agent_thread_id"},
	{"agentPath", "agent_path"},
	{"revisedPrompt", "revised_prompt"},
	{"savedPath", "saved_path"},
}

// NormalizeItemTypes copies an app-server item with its camelCase type and
// fields renamed to the snake_case names the event code uses. Rust:
// normalize_item_types.
func NormalizeItemTypes(item any) any {
	obj, ok := jv.Clone(item).(map[string]any)
	if !ok {
		return jv.Clone(item)
	}
	if itemType, ok := jv.Str(obj, "type"); ok {
		if normalized, ok := itemTypeNames[itemType]; ok {
			itemType = normalized
		}
		obj["type"] = itemType
	}
	for _, names := range itemFieldNames {
		if value, ok := obj[names[0]]; ok {
			delete(obj, names[0])
			obj[names[1]] = value
		}
	}
	return obj
}

// InformationalToolName is the tool name of an informational item (web
// search, image tools, compaction), "" for other items.
func InformationalToolName(itemType string) string {
	switch itemType {
	case "web_search":
		return "CodexWebSearch"
	case "image_generation":
		return "CodexImageGeneration"
	case "image_view":
		return "CodexImageView"
	case "context_compaction":
		return "CodexContextCompaction"
	}
	return ""
}

// InformationalToolInput keeps the useful top-level fields of an
// informational item (its payload is not under `arguments`).
func InformationalToolInput(itemType string, item any) any {
	out := map[string]any{}
	copyField := func(src, dst string, skipNull bool) {
		if !jv.Has(item, src) {
			return
		}
		value := jv.Get(item, src)
		if skipNull && value == nil {
			return
		}
		out[dst] = jv.Clone(value)
	}
	switch itemType {
	case "web_search":
		copyField("query", "query", false)
		copyField("action", "action", true)
		copyField("results", "results", true)
	case "image_view":
		copyField("path", "path", false)
	case "image_generation":
		for _, pair := range [][2]string{
			{"prompt", "prompt"}, {"status", "status"}, {"result", "result"},
			{"revised_prompt", "revised_prompt"}, {"revisedPrompt", "revised_prompt"},
			{"saved_path", "saved_path"}, {"savedPath", "saved_path"},
		} {
			copyField(pair[0], pair[1], true)
		}
	case "context_compaction":
		copyField("summary", "summary", true)
	default:
		return jv.Clone(item)
	}
	return out
}

// InformationalToolOutput is a readable output for an informational item.
func InformationalToolOutput(itemType string, item any) string {
	switch itemType {
	case "web_search":
		if results := jv.Get(item, "results"); results != nil {
			if s, ok := results.(string); ok {
				if s != "" {
					return s
				}
			} else if pretty := jv.Pretty(results); pretty != "null" && pretty != "[]" {
				return pretty
			}
		}
		if action := jv.Get(item, "action"); action != nil {
			if url, ok := jv.Str(action, "url"); ok && url != "" {
				return "Opened " + url
			}
			if pattern, ok := jv.Str(action, "pattern"); ok && pattern != "" {
				return "Find in page: " + pattern
			}
		}
		if query, ok := jv.Str(item, "query"); ok && query != "" {
			return "Searched: " + query
		}
		return ""
	case "image_view":
		return jv.StrOr(item, "path", "")
	case "image_generation":
		if path, ok := jv.AsStr(jv.First(item, "saved_path", "savedPath")); ok && path != "" {
			return path
		}
		if jv.Has(item, "result") {
			result := jv.Get(item, "result")
			if s, ok := result.(string); ok {
				if s != "" {
					return s
				}
			} else if pretty := jv.Pretty(result); pretty != "null" {
				return pretty
			}
		}
		return jv.StrOr(item, "status", "")
	case "context_compaction":
		if s, ok := jv.Str(item, "summary"); ok && s != "" {
			return s
		}
		return "Context compacted"
	}
	return ""
}

// SubAgentActivityTool maps a subAgentActivity item to a collab tool name
// and input; ok is false for kinds Jean does not show.
func SubAgentActivityTool(item any) (name string, input map[string]any, ok bool) {
	kind, ok := jv.Str(item, "kind")
	if !ok {
		return "", nil, false
	}
	threadID, ok := jv.AsStr(jv.First(item, "agent_thread_id", "agentThreadId"))
	if !ok {
		return "", nil, false
	}
	agentPath, ok := jv.AsStr(jv.First(item, "agent_path", "agentPath"))
	if !ok {
		agentPath = threadID
	}
	var status string
	switch kind {
	case "started":
		name, status = "SpawnAgent", "running"
	case "interacted":
		name, status = "SendInput", "running"
	case "interrupted":
		name, status = "CloseAgent", "interrupted"
	default:
		return "", nil, false
	}
	// prompt stays the agent path for older readers; agent_path is the
	// explicit field the UI names the agent from.
	input = map[string]any{
		"id":                  jv.Clone(jv.Get(item, "id")),
		"type":                "sub_agent_activity",
		"kind":                kind,
		"prompt":              agentPath,
		"agent_path":          agentPath,
		"receiver_thread_ids": []any{threadID},
		"agents_states":       map[string]any{threadID: map[string]any{"status": status, "message": nil}},
		"status":              "completed",
	}
	if m, ok := jv.Str(item, "model"); ok && strings.TrimSpace(m) != "" {
		input["model"] = m
	}
	if effort := jv.First(item, "reasoning_effort", "reasoningEffort"); effort != nil {
		input["reasoning_effort"] = jv.Clone(effort)
	}
	return name, input, true
}

func agentStatusIsUnsettled(status string) bool {
	switch status {
	case "", "running", "pendingInit", "pending_init":
		return true
	}
	return false
}

// SettleFinishedAgents marks the unsettled sub-agents of a finished run
// completed (or interrupted for cancelled and crashed runs): Codex has no
// completed kind for subAgentActivity. Running and resumable runs are left
// alone. Rust: settle_finished_codex_agents.
func SettleFinishedAgents(toolCalls []model.ToolCall, run *model.RunEntry) {
	var terminal string
	switch run.Status {
	case model.RunRunning, model.RunResumable:
		return
	case model.RunCancelled, model.RunCrashed:
		terminal = "interrupted"
	default:
		terminal = "completed"
		if run.Cancelled {
			terminal = "interrupted"
		}
	}
	for i := range toolCalls {
		input, ok := Input(&toolCalls[i]).(map[string]any)
		if !ok {
			continue
		}
		key := ""
		if _, ok := input["agents_states"]; ok {
			key = "agents_states"
		} else if _, ok := input["agentsStates"]; ok {
			key = "agentsStates"
		} else {
			continue
		}
		states, ok := input[key].(map[string]any)
		if !ok {
			continue
		}
		changed := false
		for _, rawState := range states {
			state, ok := rawState.(map[string]any)
			if !ok {
				continue
			}
			status, _ := jv.Str(state, "status")
			if !agentStatusIsUnsettled(status) {
				continue
			}
			state["status"] = terminal
			changed = true
			if terminal == "interrupted" {
				if msg, ok := jv.Str(state, "message"); !ok || msg == "" {
					state["message"] = "Interrupted before completion"
				}
			}
		}
		if changed {
			toolCalls[i].Input = jv.ToValue(input)
		}
	}
}

// ErrorMessage reads the error of an error event: a string, an object's
// message, or the JSON of anything else. Rust: extract_codex_error_message.
func ErrorMessage(msg any) (string, bool) {
	if !jv.Has(msg, "error") {
		return "", false
	}
	errValue := jv.Get(msg, "error")
	if s, ok := errValue.(string); ok {
		return s, true
	}
	if s, ok := jv.Str(errValue, "message"); ok {
		return s, true
	}
	return jv.Marshal(errValue), true
}

// FormatUserError turns a raw Codex error into the text shown to the user,
// with sign-in guidance for auth failures. Rust: format_codex_user_error.
func FormatUserError(errorMsg string) string {
	switch {
	case strings.Contains(errorMsg, "refresh_token_invalidated") ||
		strings.Contains(errorMsg, "refresh token has been invalidated"):
		return "Your Codex login session has expired. Please sign in again in Settings > General."
	case strings.Contains(errorMsg, "401 Unauthorized") || strings.Contains(errorMsg, "invalidated oauth token"):
		return "Codex authentication failed. Please sign in again in Settings > General."
	}
	return fmt.Sprintf("Codex error: %s", errorMsg)
}

// UpsertFileChangeToolCall sets the changes of the FileChange tool of
// itemID, adding the tool when missing, and remembers it as pending. It
// returns the tool id (a new UUID when itemID is "").
func UpsertFileChangeToolCall(toolCalls *[]model.ToolCall, blocks *[]model.ContentBlock, pendingToolIDs map[string]string, itemID string, changes any) string {
	toolID := itemID
	if toolID == "" {
		toolID = core.NewUUID()
	}
	if tool := findTool(*toolCalls, toolID); tool != nil {
		tool.Input = jv.ToValue(changes)
	} else {
		*toolCalls = append(*toolCalls, model.ToolCall{ID: toolID, Name: "FileChange", Input: jv.ToValue(changes)})
		*blocks = append(*blocks, model.ToolUseBlock(toolID))
	}
	if itemID != "" {
		pendingToolIDs[itemID] = toolID
	}
	return toolID
}
