package acpwire

import (
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// ItemKind is the kind of one session/update notification as Jean uses it.
type ItemKind int

const (
	ItemText ItemKind = iota
	ItemThinking
	ItemToolStart  // tool_call: Name and Input are always set
	ItemToolUpdate // tool_call_update: nil fields leave the call unchanged
)

// StreamItem is one session/update notification as Jean uses it.
type StreamItem struct {
	Kind ItemKind
	// Text is the delta of ItemText and ItemThinking.
	Text   string
	ID     string
	Name   *string
	Input  model.Value // nil: unchanged
	Output *string
	Status string // "" when absent
}

// Terminal reports a completed or failed tool status.
func (item StreamItem) Terminal() bool {
	return item.Status == "completed" || item.Status == "failed"
}

// Response accumulates one turn.
type Response struct {
	Content       string
	SessionID     string
	ToolCalls     []model.ToolCall
	ContentBlocks []model.ContentBlock
	Cancelled     bool
	Usage         *model.UsageData
}

// Tool returns the tool call with id, nil when unknown.
func (r *Response) Tool(id string) *model.ToolCall {
	for i := range r.ToolCalls {
		if r.ToolCalls[i].ID == id {
			return &r.ToolCalls[i]
		}
	}
	return nil
}

// Result is the turn result of the response.
func (r *Response) Result() *backend.TurnResult {
	return &backend.TurnResult{
		Content:       r.Content,
		ResumeID:      r.SessionID,
		ToolCalls:     r.ToolCalls,
		ContentBlocks: r.ContentBlocks,
		Cancelled:     r.Cancelled,
		Usage:         r.Usage,
	}
}

// TextContent reads a content field: a string, an object's text, or an
// array of content items joined by newlines.
func TextContent(v any) (string, bool) {
	if s, ok := AsString(v); ok {
		return s, true
	}
	if s, ok := AsString(Get(v, "text")); ok {
		return s, true
	}
	items, ok := AsArray(v)
	if !ok {
		return "", false
	}
	parts := []string{}
	for _, item := range items {
		if s, ok := AsString(Pointer(item, "content", "text")); ok {
			parts = append(parts, s)
		} else if s, ok := AsString(Get(item, "text")); ok {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n"), true
}

// ToolOutput prefers non-empty text content, then rawOutput (or output),
// with non-string outputs as JSON.
func ToolOutput(update any) *string {
	if content, ok := Lookup(update, "content"); ok {
		if text, ok := TextContent(content); ok && text != "" {
			return &text
		}
	}
	raw, ok := GetFirst(update, "rawOutput", "output")
	if !ok || raw == nil {
		return nil
	}
	text, isStr := AsString(raw)
	if !isStr {
		text = Encode(raw)
	}
	return &text
}

// ParseStreamItem reads a session/update notification. Unknown
// sessionUpdate kinds are ignored.
func ParseStreamItem(value any) (StreamItem, bool) {
	if !IsString(Get(value, "method"), "session/update") {
		return StreamItem{}, false
	}
	update, ok := Lookup(Get(value, "params"), "update")
	if !ok {
		return StreamItem{}, false
	}
	kind, ok := AsString(Get(update, "sessionUpdate"))
	if !ok {
		return StreamItem{}, false
	}
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk":
		content, ok := Lookup(update, "content")
		if !ok {
			return StreamItem{}, false
		}
		text, ok := TextContent(content)
		if !ok {
			return StreamItem{}, false
		}
		if kind == "agent_thought_chunk" {
			return StreamItem{Kind: ItemThinking, Text: text}, true
		}
		return StreamItem{Kind: ItemText, Text: text}, true
	case "tool_call":
		item := StreamItem{Kind: ItemToolStart, ID: "tool", Output: ToolOutput(update)}
		if raw, ok := GetFirst(update, "toolCallId", "id"); ok {
			if id, ok := AsString(raw); ok {
				item.ID = id
			}
		}
		name := "tool"
		if raw, ok := GetFirst(update, "title", "name"); ok {
			if title, ok := AsString(raw); ok {
				name = title
			}
		}
		item.Name = &name
		input, _ := GetFirst(update, "rawInput", "input")
		item.Input = ToValue(input)
		item.Status, _ = AsString(Get(update, "status"))
		return item, true
	case "tool_call_update", "tool_call_result":
		item := StreamItem{Kind: ItemToolUpdate, Output: ToolOutput(update)}
		item.Status, _ = AsString(Get(update, "status"))
		if title, ok := AsString(Get(update, "title")); ok {
			item.Name = &title
		}
		if input, ok := Lookup(update, "rawInput"); ok {
			item.Input = ToValue(input)
		}
		if item.Output == nil && item.Name == nil && item.Input == nil && !item.Terminal() {
			return StreamItem{}, false
		}
		raw, _ := GetFirst(update, "toolCallId", "id")
		id, ok := AsString(raw)
		if !ok {
			return StreamItem{}, false
		}
		item.ID = id
		return item, true
	}
	return StreamItem{}, false
}

// Apply merges an item into the response. A repeated tool_call for a known
// id only updates it. A terminal status without output records "" (or "Tool
// failed"), so the tool shows as finished.
func (r *Response) Apply(item StreamItem) {
	switch item.Kind {
	case ItemText:
		r.Content += item.Text
		if last := len(r.ContentBlocks) - 1; last >= 0 && r.ContentBlocks[last].Type == model.BlockText {
			r.ContentBlocks[last].Text += item.Text
		} else {
			r.ContentBlocks = append(r.ContentBlocks, model.TextBlock(item.Text))
		}
	case ItemThinking:
		// Agents stream thought chunks word by word: one block per thought.
		if last := len(r.ContentBlocks) - 1; last >= 0 && r.ContentBlocks[last].Type == model.BlockThinking {
			r.ContentBlocks[last].Thinking += item.Text
		} else {
			r.ContentBlocks = append(r.ContentBlocks, model.ThinkingBlock(item.Text))
		}
	case ItemToolStart, ItemToolUpdate:
		if item.Kind == ItemToolStart && r.Tool(item.ID) == nil {
			r.ContentBlocks = append(r.ContentBlocks, model.ToolUseBlock(item.ID))
			r.ToolCalls = append(r.ToolCalls, model.ToolCall{ID: item.ID, Name: *item.Name, Input: item.Input})
		}
		tool := r.Tool(item.ID)
		if tool == nil {
			return
		}
		if item.Name != nil {
			tool.Name = *item.Name
		}
		if item.Input != nil {
			tool.Input = item.Input
		}
		if item.Output != nil {
			output := *item.Output
			tool.Output = &output
		}
		if item.Status == "failed" {
			failed := true
			tool.IsError = &failed
		}
		if item.Terminal() && tool.Output == nil {
			output := ""
			if tool.IsError != nil && *tool.IsError {
				output = "Tool failed"
			}
			tool.Output = &output
		}
	}
}

// UsageFromValue reads token counts in snake_case or camelCase.
func UsageFromValue(usage any) *model.UsageData {
	field := func(snake, camel string) uint64 {
		value, _ := GetFirst(usage, snake, camel)
		return AsUint64(value)
	}
	return &model.UsageData{
		InputTokens:              field("input_tokens", "inputTokens"),
		OutputTokens:             field("output_tokens", "outputTokens"),
		CacheReadInputTokens:     field("cache_read_input_tokens", "cacheReadInputTokens"),
		CacheCreationInputTokens: field("cache_creation_input_tokens", "cacheCreationInputTokens"),
	}
}

// UsageFromResult reads the prompt result's _meta.usage, else its usage.
func UsageFromResult(value any) *model.UsageData {
	if usage, ok := Lookup(Pointer(value, "result", "_meta"), "usage"); ok {
		return UsageFromValue(usage)
	}
	if usage, ok := Lookup(Get(value, "result"), "usage"); ok {
		return UsageFromValue(usage)
	}
	return nil
}

// ParseRunToMessage rebuilds an ACP run's assistant message from its run
// log: the session/update notifications and Jean's result line. The message
// is stamped with backend b. Logs without any notification come from older
// runs, which used Jean's synthetic assistant records and parse as Claude
// logs.
func ParseRunToMessage(lines []string, run *model.RunEntry, b model.Backend) (model.ChatMessage, error) {
	values := make([]any, 0, len(lines))
	hasUpdates := false
	for _, line := range lines {
		value, ok := ParseJSON(line)
		if !ok {
			continue
		}
		values = append(values, value)
		hasUpdates = hasUpdates || IsString(Get(value, "method"), "session/update")
	}
	if !hasUpdates {
		return store.ParseRunToMessage(lines, run)
	}
	var r Response
	for _, value := range values {
		if item, ok := ParseStreamItem(value); ok {
			r.Apply(item)
		}
		if IsString(Get(value, "type"), "result") {
			r.Cancelled = IsTrue(Get(value, "cancelled"))
			r.Usage = nil
			if usage := Get(value, "usage"); usage != nil {
				r.Usage = UsageFromValue(usage)
			}
		}
	}
	id := fmt.Sprintf("assistant-%s", run.RunID)
	if run.AssistantMessageID != nil {
		id = *run.AssistantMessageID
	}
	timestamp := run.StartedAt
	if run.EndedAt != nil {
		timestamp = *run.EndedAt
	}
	usage := r.Usage
	if usage == nil && run.Usage != nil {
		copied := *run.Usage
		usage = &copied
	}
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       strings.TrimSpace(r.Content),
		Timestamp:     timestamp,
		ToolCalls:     r.ToolCalls,
		ContentBlocks: r.ContentBlocks,
		Cancelled:     run.Cancelled || r.Cancelled,
		Model:         run.Model,
		Backend:       &b,
		ExecutionMode: run.ExecutionMode,
		ThinkingLevel: run.ThinkingLevel,
		EffortLevel:   run.EffortLevel,
		Recovered:     run.Recovered,
		Usage:         usage,
	}, nil
}
