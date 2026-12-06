package kimi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// Kimi Code speaks ACP (JSON-RPC over stdio). This file holds the pure
// parts: stream items, host markers, plan injection, prompt blocks.

// streamItem is Rust KimiStreamItem: one session/update Jean shows.
type streamItem struct {
	kind   itemKind
	text   string // itemText, itemThinking
	id     string // itemToolStart, itemToolResult
	name   string // itemToolStart
	input  model.Value
	output string // itemToolResult
}

type itemKind int

const (
	itemText itemKind = iota
	itemThinking
	itemToolStart
	itemToolResult
)

// kimiResponse is Rust KimiResponse.
type kimiResponse struct {
	Content       string
	SessionID     string
	ToolCalls     []model.ToolCall
	ContentBlocks []model.ContentBlock
	Cancelled     bool
	Usage         *model.UsageData
}

// kimiMode maps a Jean execution mode ("" = None) to a Kimi ACP mode.
func kimiMode(mode string) string {
	if mode == "" {
		mode = "build"
	}
	switch mode {
	case "auto":
		return "auto"
	case "build", "supervised":
		return "default"
	case "yolo":
		return "yolo"
	}
	return "plan"
}

// kimiModel strips the "kimi/" prefix; "" (and "default") means Kimi's
// configured default.
func kimiModel(m string) string {
	m = strings.TrimPrefix(m, "kimi/")
	if m == "default" {
		return ""
	}
	return m
}

// kimiThinking maps an effort value ("" = None) to Kimi's thinking switch.
func kimiThinking(effort string) string {
	switch effort {
	case "":
		return ""
	case "off":
		return "off"
	}
	return "on"
}

// updateFromMessage is params.update of a session/update notification.
func updateFromMessage(value any) any {
	return get(get(value, "params"), "update")
}

func textContent(value any) (string, bool) {
	if text, ok := value.(string); ok {
		return text, true
	}
	if text, ok := get(value, "text").(string); ok {
		return text, true
	}
	items, ok := value.([]any)
	if !ok {
		return "", false
	}
	var parts []string
	for _, item := range items {
		if text, ok := get(get(item, "content"), "text").(string); ok {
			parts = append(parts, text)
		} else if text, ok := get(item, "text").(string); ok {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n"), true
}

func parseStreamItem(value any) (streamItem, bool) {
	update := updateFromMessage(value)
	if update == nil {
		return streamItem{}, false
	}
	kind, _ := get(update, "sessionUpdate").(string)
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk":
		content := get(update, "content")
		if content == nil {
			return streamItem{}, false
		}
		text, ok := textContent(content)
		if !ok {
			return streamItem{}, false
		}
		if kind == "agent_message_chunk" {
			return streamItem{kind: itemText, text: text}, true
		}
		return streamItem{kind: itemThinking, text: text}, true
	case "tool_call":
		id, ok := get(update, "toolCallId").(string)
		if !ok {
			return streamItem{}, false
		}
		name, ok := get(update, "title").(string)
		if !ok {
			name = "Tool"
		}
		input := model.Value("null")
		if raw, present := field(update, "rawInput"); present {
			input = toValue(raw)
		}
		return streamItem{kind: itemToolStart, id: id, name: name, input: input}, true
	case "tool_call_update":
		status, _ := get(update, "status").(string)
		if status != "completed" && status != "failed" {
			return streamItem{}, false
		}
		output, ok := "", false
		if raw := get(update, "rawOutput"); raw != nil {
			output, ok = textContent(raw)
		}
		if !ok {
			if content := get(update, "content"); content != nil {
				output, _ = textContent(content)
			}
		}
		id, isString := get(update, "toolCallId").(string)
		if !isString {
			return streamItem{}, false
		}
		return streamItem{kind: itemToolResult, id: id, output: output}, true
	}
	return streamItem{}, false
}

func pushTextBlock(blocks *[]model.ContentBlock, text string) {
	if n := len(*blocks); n > 0 && (*blocks)[n-1].Type == model.BlockText {
		(*blocks)[n-1].Text += text
		return
	}
	*blocks = append(*blocks, model.TextBlock(text))
}

func usageFromValue(usage any) *model.UsageData {
	pick := func(snake, camel string) uint64 {
		value, present := field(usage, snake)
		if !present {
			value = get(usage, camel)
		}
		n, _ := asU64(value)
		return n
	}
	return &model.UsageData{
		InputTokens:              pick("input_tokens", "inputTokens"),
		OutputTokens:             pick("output_tokens", "outputTokens"),
		CacheReadInputTokens:     pick("cache_read_input_tokens", "cacheReadInputTokens"),
		CacheCreationInputTokens: pick("cache_creation_input_tokens", "cacheCreationInputTokens"),
	}
}

func usageFromResult(value any) *model.UsageData {
	if usage, present := field(get(get(value, "result"), "_meta"), "usage"); present {
		return usageFromValue(usage)
	}
	if usage, present := field(get(value, "result"), "usage"); present {
		return usageFromValue(usage)
	}
	return nil
}

// mergeHostLine applies a host marker line (session, result, error) to
// response. It reports true for the result marker that ends the run. Rust:
// merge_kimi_host_line.
func mergeHostLine(response *kimiResponse, value any) (bool, error) {
	switch get(value, "type") {
	case "session":
		if id, ok := get(value, "session_id").(string); ok {
			response.SessionID = id
		}
		return false, nil
	case "result":
		if id, ok := get(value, "session_id").(string); ok {
			response.SessionID = id
		}
		if usage := get(value, "usage"); usage != nil {
			response.Usage = usageFromValue(usage)
		}
		cancelled, _ := get(value, "cancelled").(bool)
		response.Cancelled = cancelled
		return true, nil
	case "error":
		if raw, present := field(value, "error"); present {
			return false, fmt.Errorf("%s", jsonText(raw))
		}
		return false, fmt.Errorf("Kimi ACP host failed")
	}
	return false, nil
}

func applyStreamItem(response *kimiResponse, item streamItem) {
	switch item.kind {
	case itemText:
		response.Content += item.text
		pushTextBlock(&response.ContentBlocks, item.text)
	case itemThinking:
		response.ContentBlocks = append(response.ContentBlocks, model.ThinkingBlock(item.text))
	case itemToolStart:
		addToolStart(response, item)
	case itemToolResult:
		setToolOutput(response, item)
	}
}

func addToolStart(response *kimiResponse, item streamItem) {
	for _, tool := range response.ToolCalls {
		if tool.ID == item.id {
			return
		}
	}
	response.ContentBlocks = append(response.ContentBlocks, model.ToolUseBlock(item.id))
	response.ToolCalls = append(response.ToolCalls, model.ToolCall{ID: item.id, Name: item.name, Input: item.input})
}

func setToolOutput(response *kimiResponse, item streamItem) {
	for i := range response.ToolCalls {
		if response.ToolCalls[i].ID == item.id {
			output := item.output
			response.ToolCalls[i].Output = &output
			return
		}
	}
}

// injectSyntheticPlan adds Jean's ExitPlanMode tool with the plan text when
// a plan-mode turn has content and no plan tool. Rust: inject_synthetic_plan.
func injectSyntheticPlan(response *kimiResponse) (model.ToolCall, bool) {
	if strings.TrimSpace(response.Content) == "" {
		return model.ToolCall{}, false
	}
	for _, tool := range response.ToolCalls {
		if tool.Name == "ExitPlanMode" || tool.Name == "CodexPlan" {
			return model.ToolCall{}, false
		}
	}
	tool := model.ToolCall{
		ID:    "kimi-plan",
		Name:  "ExitPlanMode",
		Input: toValue(map[string]any{"source": "kimi", "plan": response.Content}),
	}
	response.ContentBlocks = append(response.ContentBlocks, model.ToolUseBlock(tool.ID))
	response.ToolCalls = append(response.ToolCalls, tool)
	return tool, true
}

// promptBlocks is the ACP prompt of a message: its text without the image
// markers, then each attached image inline. Rust: prompt_blocks.
func promptBlocks(message string) ([]any, error) {
	imagePaths := store.ExtractImagePaths(message)
	cleaned := message
	blocks := []any{nil}
	for _, path := range imagePaths {
		cleaned = strings.ReplaceAll(cleaned, "[Image attached: "+path+" - Use the Read tool to view this image]", "")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("Failed to read Kimi image attachment %s: %v", path, err)
		}
		mime := "image/png"
		switch strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
		case "jpg", "jpeg":
			mime = "image/jpeg"
		case "gif":
			mime = "image/gif"
		case "webp":
			mime = "image/webp"
		}
		blocks = append(blocks, map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(data), "mimeType": mime})
	}
	blocks[0] = map[string]any{"type": "text", "text": strings.TrimSpace(cleaned)}
	return blocks, nil
}

// preparedMessage wraps the system prompt ("" = none) around message.
func preparedMessage(message, systemPrompt string) string {
	prompt := strings.TrimSpace(systemPrompt)
	if prompt == "" {
		return message
	}
	return "<system_instructions>\n" + prompt + "\n</system_instructions>\n\n" + message
}

// serializeHostCommand is one host socket command line. message "" is None
// (Rust callers never send an empty prompt).
func serializeHostCommand(commandType string, message *string) string {
	value := map[string]any{"type": commandType}
	if message != nil {
		value["message"] = *message
	}
	return jsonText(value) + "\n"
}

// --- JSON helpers over decoded serde_json-like values ---

// decodeLine parses one JSON value with json.Number numbers; ok is false
// for invalid JSON.
func decodeLine(line string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	if dec.More() {
		return nil, false
	}
	return value, true
}

// field is Rust's value.get(key) (or a pointer step): the value and whether
// key exists, a JSON null included.
func field(value any, key string) (any, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	v, ok := object[key]
	return v, ok
}

// get is field without the presence flag; a JSON null reads as nil.
func get(value any, key string) any {
	v, _ := field(value, key)
	return v
}

func asU64(value any) (uint64, bool) {
	n, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

func asI64(value any) (int64, bool) {
	n, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(string(n), 10, 64)
	return i, err == nil
}

// toValue converts decoded JSON to a model.Value (serde_json canonical form).
func toValue(value any) model.Value {
	v, err := model.NewValue(value)
	if err != nil {
		return model.Value("null")
	}
	return v
}

// jsonText is serde_json's Display of a value: compact, sorted keys.
func jsonText(value any) string {
	return string(bytes.TrimSpace(toValue(value)))
}
