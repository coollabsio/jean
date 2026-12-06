package devin

import (
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// One session/update notification as Jean uses it. Rust: DevinStreamItem.
type itemKind int

const (
	itemText itemKind = iota
	itemThinking
	itemToolStart  // tool_call: name and input are always set
	itemToolUpdate // tool_call_update: nil fields leave the call unchanged
)

type streamItem struct {
	kind itemKind
	// text is the delta of itemText and itemThinking.
	text   string
	id     string
	name   *string
	input  model.Value // nil: unchanged
	output *string
	status string // "" when absent
}

func (item streamItem) terminal() bool {
	return item.status == "completed" || item.status == "failed"
}

// response accumulates one turn. Rust: DevinResponse.
type response struct {
	content       string
	sessionID     string
	toolCalls     []model.ToolCall
	contentBlocks []model.ContentBlock
	cancelled     bool
	usage         *model.UsageData
}

func (r *response) tool(id string) *model.ToolCall {
	for i := range r.toolCalls {
		if r.toolCalls[i].ID == id {
			return &r.toolCalls[i]
		}
	}
	return nil
}

// textContent reads a content field: a string, an object's text, or an
// array of content items joined by newlines.
func textContent(v any) (string, bool) {
	if s, ok := asString(v); ok {
		return s, true
	}
	if s, ok := asString(get(v, "text")); ok {
		return s, true
	}
	items, ok := asArray(v)
	if !ok {
		return "", false
	}
	parts := []string{}
	for _, item := range items {
		if s, ok := asString(pointer(item, "content", "text")); ok {
			parts = append(parts, s)
		} else if s, ok := asString(get(item, "text")); ok {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n"), true
}

// toolOutput prefers non-empty text content, then rawOutput (or output),
// with non-string outputs as JSON.
func toolOutput(update any) *string {
	if content, ok := lookup(update, "content"); ok {
		if text, ok := textContent(content); ok && text != "" {
			return &text
		}
	}
	raw, ok := getFirst(update, "rawOutput", "output")
	if !ok || raw == nil {
		return nil
	}
	text, isStr := asString(raw)
	if !isStr {
		text = encode(raw)
	}
	return &text
}

// parseStreamItem reads a session/update notification. Rust:
// parse_devin_stream_item.
func parseStreamItem(value any) (streamItem, bool) {
	if !isString(get(value, "method"), "session/update") {
		return streamItem{}, false
	}
	update, ok := lookup(get(value, "params"), "update")
	if !ok {
		return streamItem{}, false
	}
	kind, ok := asString(get(update, "sessionUpdate"))
	if !ok {
		return streamItem{}, false
	}
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk":
		content, ok := lookup(update, "content")
		if !ok {
			return streamItem{}, false
		}
		text, ok := textContent(content)
		if !ok {
			return streamItem{}, false
		}
		if kind == "agent_thought_chunk" {
			return streamItem{kind: itemThinking, text: text}, true
		}
		return streamItem{kind: itemText, text: text}, true
	case "tool_call":
		item := streamItem{kind: itemToolStart, id: "tool", output: toolOutput(update)}
		if raw, ok := getFirst(update, "toolCallId", "id"); ok {
			if id, ok := asString(raw); ok {
				item.id = id
			}
		}
		name := "tool"
		if raw, ok := getFirst(update, "title", "name"); ok {
			if title, ok := asString(raw); ok {
				name = title
			}
		}
		item.name = &name
		input, _ := getFirst(update, "rawInput", "input")
		item.input = toValue(input)
		item.status, _ = asString(get(update, "status"))
		return item, true
	case "tool_call_update", "tool_call_result":
		item := streamItem{kind: itemToolUpdate, output: toolOutput(update)}
		item.status, _ = asString(get(update, "status"))
		if title, ok := asString(get(update, "title")); ok {
			item.name = &title
		}
		if input, ok := lookup(update, "rawInput"); ok {
			item.input = toValue(input)
		}
		if item.output == nil && item.name == nil && item.input == nil && !item.terminal() {
			return streamItem{}, false
		}
		raw, _ := getFirst(update, "toolCallId", "id")
		id, ok := asString(raw)
		if !ok {
			return streamItem{}, false
		}
		item.id = id
		return item, true
	}
	return streamItem{}, false
}

// apply merges an item into the response. A repeated tool_call for a known
// id only updates it. A terminal status without output records "" (or "Tool
// failed"), so the tool shows as finished.
func (r *response) apply(item streamItem) {
	switch item.kind {
	case itemText:
		r.content += item.text
		if last := len(r.contentBlocks) - 1; last >= 0 && r.contentBlocks[last].Type == model.BlockText {
			r.contentBlocks[last].Text += item.text
		} else {
			r.contentBlocks = append(r.contentBlocks, model.TextBlock(item.text))
		}
	case itemThinking:
		r.contentBlocks = append(r.contentBlocks, model.ThinkingBlock(item.text))
	case itemToolStart, itemToolUpdate:
		if item.kind == itemToolStart && r.tool(item.id) == nil {
			r.contentBlocks = append(r.contentBlocks, model.ToolUseBlock(item.id))
			r.toolCalls = append(r.toolCalls, model.ToolCall{ID: item.id, Name: *item.name, Input: item.input})
		}
		tool := r.tool(item.id)
		if tool == nil {
			return
		}
		if item.name != nil {
			tool.Name = *item.name
		}
		if item.input != nil {
			tool.Input = item.input
		}
		if item.output != nil {
			output := *item.output
			tool.Output = &output
		}
		if item.status == "failed" {
			failed := true
			tool.IsError = &failed
		}
		if item.terminal() && tool.Output == nil {
			output := ""
			if tool.IsError != nil && *tool.IsError {
				output = "Tool failed"
			}
			tool.Output = &output
		}
	}
}

func usageFromValue(usage any) *model.UsageData {
	field := func(snake, camel string) uint64 {
		value, _ := getFirst(usage, snake, camel)
		return asUint64(value)
	}
	return &model.UsageData{
		InputTokens:              field("input_tokens", "inputTokens"),
		OutputTokens:             field("output_tokens", "outputTokens"),
		CacheReadInputTokens:     field("cache_read_input_tokens", "cacheReadInputTokens"),
		CacheCreationInputTokens: field("cache_creation_input_tokens", "cacheCreationInputTokens"),
	}
}

// usageFromResult reads the prompt result's _meta.usage, else its usage.
func usageFromResult(value any) *model.UsageData {
	if usage, ok := lookup(pointer(value, "result", "_meta"), "usage"); ok {
		return usageFromValue(usage)
	}
	if usage, ok := lookup(get(value, "result"), "usage"); ok {
		return usageFromValue(usage)
	}
	return nil
}

// parseRunToMessage rebuilds a Devin run's assistant message from its run
// log: the session/update notifications and Jean's result line. Logs
// without any notification come from older Devin runs, which used Jean's
// synthetic assistant records and parse as Claude logs. Rust:
// parse_devin_run_to_message.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	values := make([]any, 0, len(lines))
	hasUpdates := false
	for _, line := range lines {
		value, ok := parseJSON(line)
		if !ok {
			continue
		}
		values = append(values, value)
		hasUpdates = hasUpdates || isString(get(value, "method"), "session/update")
	}
	if !hasUpdates {
		return store.ParseRunToMessage(lines, run)
	}
	var r response
	for _, value := range values {
		if item, ok := parseStreamItem(value); ok {
			r.apply(item)
		}
		if isString(get(value, "type"), "result") {
			r.cancelled = isTrue(get(value, "cancelled"))
			r.usage = nil
			if usage := get(value, "usage"); usage != nil {
				r.usage = usageFromValue(usage)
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
	usage := r.usage
	if usage == nil && run.Usage != nil {
		copied := *run.Usage
		usage = &copied
	}
	devin := model.BackendDevin
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       strings.TrimSpace(r.content),
		Timestamp:     timestamp,
		ToolCalls:     r.toolCalls,
		ContentBlocks: r.contentBlocks,
		Cancelled:     run.Cancelled || r.cancelled,
		Model:         run.Model,
		Backend:       &devin,
		ExecutionMode: run.ExecutionMode,
		ThinkingLevel: run.ThinkingLevel,
		EffortLevel:   run.EffortLevel,
		Recovered:     run.Recovered,
		Usage:         usage,
	}, nil
}
