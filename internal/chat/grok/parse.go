package grok

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// grokResponse is Rust GrokResponse.
type grokResponse struct {
	Content       string
	SessionID     string // "" when none yet
	ToolCalls     []model.ToolCall
	ContentBlocks []model.ContentBlock
	Cancelled     bool
	Usage         *model.UsageData
	// Error is a host- or stream-recorded failure (rate limit, auth,
	// JSON-RPC error). When set the turn surfaces chat:error instead of
	// completing empty. nil is Rust's None.
	Error *string
}

// parsedToolCall is Rust ParsedToolCall. Input is decoded JSON
// (map[string]any, []any, string, json.Number, bool, nil).
type parsedToolCall struct {
	ID    string
	Name  string
	Input any
}

// streamCallbacks are the on_chunk / on_tool_use / on_tool_result closures of
// parse_grok_stream_inner_with_callbacks. A nil func is a no-op.
type streamCallbacks struct {
	OnChunk      func(text string)
	OnToolUse    func(tool parsedToolCall)
	OnToolResult func(toolUseID, output string)
}

func (cb streamCallbacks) chunk(text string) {
	if cb.OnChunk != nil {
		cb.OnChunk(text)
	}
}

func (cb streamCallbacks) toolUse(tool parsedToolCall) {
	if cb.OnToolUse != nil {
		cb.OnToolUse(tool)
	}
}

func (cb streamCallbacks) toolResult(id, output string) {
	if cb.OnToolResult != nil {
		cb.OnToolResult(id, output)
	}
}

// --- decoded-JSON helpers (serde_json::Value semantics) ---

// decodeJSON parses one JSON value with json.Number numbers.
func decodeJSON(text string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return value, true
}

func asObject(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

// lookup is Rust's value_at_path: the value at path and whether every step
// exists (a JSON null at the end counts as present).
func lookup(value any, path ...string) (any, bool) {
	for _, key := range path {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = object[key]; !ok {
			return nil, false
		}
	}
	return value, true
}

// get is lookup without the flag; nil for missing or JSON null.
func get(value any, path ...string) any {
	v, _ := lookup(value, path...)
	return v
}

func getString(value any, path ...string) (string, bool) {
	s, ok := get(value, path...).(string)
	return s, ok
}

// firstString is first_string: the first path holding a non-empty string
// after trimming.
func firstString(value any, paths ...[]string) (string, bool) {
	for _, path := range paths {
		if s, ok := getString(value, path...); ok {
			if s = strings.TrimSpace(s); s != "" {
				return s, true
			}
		}
	}
	return "", false
}

// firstValue is first_value: the first path that exists.
func firstValue(value any, paths ...[]string) (any, bool) {
	for _, path := range paths {
		if v, ok := lookup(value, path...); ok {
			return v, true
		}
	}
	return nil, false
}

func asU64(value any) uint64 {
	if n, ok := value.(json.Number); ok {
		if u, err := strconv.ParseUint(string(n), 10, 64); err == nil {
			return u
		}
	}
	return 0
}

func asI64(value any) (int64, bool) {
	if n, ok := value.(json.Number); ok {
		i, err := strconv.ParseInt(string(n), 10, 64)
		return i, err == nil
	}
	return 0, false
}

// toValue converts decoded JSON to a model.Value (serde_json's canonical
// form, sorted keys).
func toValue(value any) model.Value {
	v, err := model.NewValue(value)
	if err != nil {
		return model.Value("null")
	}
	return v
}

// jsonText is serde_json's Display of a value (compact, sorted keys).
func jsonText(value any) string {
	return string(bytes.TrimSpace(toValue(value)))
}

func jsonEqual(a, b any) bool { return jsonText(a) == jsonText(b) }

// pick is `v.get(a).or_else(|| v.get(b)).and_then(as_u64).unwrap_or(0)`.
func pick(object any, keys ...string) uint64 {
	for _, key := range keys {
		if v, ok := lookup(object, key); ok {
			return asU64(v)
		}
	}
	return 0
}

// --- extraction (Rust: extract_* helpers) ---

func extractSessionID(value any) (string, bool) {
	return firstString(value, []string{"session_id"}, []string{"sessionId"}, []string{"id"},
		[]string{"session", "id"}, []string{"result", "session_id"}, []string{"result", "sessionId"})
}

func extractUsage(value any) *model.UsageData {
	usage, ok := lookup(value, "usage")
	if !ok {
		if usage, ok = lookup(value, "result", "usage"); !ok {
			return nil
		}
	}
	u := model.UsageData{
		InputTokens:              pick(usage, "input_tokens", "inputTokens"),
		OutputTokens:             pick(usage, "output_tokens", "outputTokens"),
		CacheReadInputTokens:     pick(usage, "cache_read_input_tokens", "cacheReadInputTokens"),
		CacheCreationInputTokens: pick(usage, "cache_creation_input_tokens", "cacheCreationInputTokens"),
	}
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadInputTokens == 0 && u.CacheCreationInputTokens == 0 {
		return nil
	}
	return &u
}

func extractTextDelta(value any) (string, bool) {
	for _, path := range [][]string{{"delta"}, {"text"}, {"content"}, {"message", "delta"}, {"message", "text"},
		{"update", "content", "text"}, {"params", "update", "content", "text"}} {
		if s, ok := getString(value, path...); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

func extractTextFromBlock(block any) (string, bool) {
	if t, _ := getString(block, "type"); t != "text" {
		return "", false
	}
	return getString(block, "text")
}

func extractMessageBlocks(value any) ([]any, bool) {
	for _, path := range [][]string{{"message", "content"}, {"content"}, {"result", "message", "content"}} {
		if blocks, ok := get(value, path...).([]any); ok {
			return blocks, true
		}
	}
	return nil, false
}

func extractToolCallFromBlock(block any) (parsedToolCall, bool) {
	if t, _ := getString(block, "type"); t != "tool_use" {
		return parsedToolCall{}, false
	}
	id, ok := firstString(block, []string{"id"}, []string{"tool_call_id"}, []string{"toolCallId"}, []string{"tool_use_id"})
	if !ok {
		return parsedToolCall{}, false
	}
	name, ok := firstString(block, []string{"name"}, []string{"tool_name"}, []string{"toolName"})
	if !ok {
		return parsedToolCall{}, false
	}
	input, _ := firstValue(block, []string{"input"}, []string{"args"}, []string{"arguments"}, []string{"parameters"})
	return normalizeGrokToolCall(parsedToolCall{ID: id, Name: name, Input: input}), true
}

func extractToolCallEvent(value any) (parsedToolCall, bool) {
	id, ok := firstString(value, []string{"id"}, []string{"tool_call_id"}, []string{"toolCallId"},
		[]string{"tool_use_id"}, []string{"toolUseId"}, []string{"call_id"})
	if !ok {
		return parsedToolCall{}, false
	}
	name, ok := firstString(value, []string{"name"}, []string{"tool_name"}, []string{"toolName"},
		[]string{"tool", "name"}, []string{"tool_call", "name"})
	if !ok {
		return parsedToolCall{}, false
	}
	input, _ := firstValue(value, []string{"input"}, []string{"args"}, []string{"arguments"}, []string{"parameters"},
		[]string{"tool", "input"}, []string{"tool_call", "input"})
	return normalizeGrokToolCall(parsedToolCall{ID: id, Name: name, Input: input}), true
}

func extractToolResultEvent(value any) (string, string, bool) {
	id, ok := firstString(value, []string{"tool_use_id"}, []string{"toolUseId"}, []string{"tool_call_id"},
		[]string{"toolCallId"}, []string{"call_id"})
	if !ok {
		return "", "", false
	}
	outputValue, ok := firstValue(value, []string{"output"}, []string{"result"}, []string{"content"}, []string{"text"}, []string{"tool_result"})
	if !ok {
		return "", "", false
	}
	output, ok := valueToOutputText(outputValue)
	return id, output, ok
}

func extractToolResultFromBlock(block any) (string, string, bool) {
	if t, _ := getString(block, "type"); t != "tool_result" {
		return "", "", false
	}
	id, ok := firstString(block, []string{"tool_use_id"}, []string{"toolUseId"}, []string{"tool_call_id"},
		[]string{"toolCallId"}, []string{"id"})
	if !ok {
		return "", "", false
	}
	outputValue, ok := firstValue(block, []string{"content"}, []string{"output"}, []string{"result"}, []string{"text"})
	if !ok {
		return "", "", false
	}
	output, ok := valueToOutputText(outputValue)
	return id, output, ok
}

func extractFinalResultText(value any) (string, bool) {
	result, ok := lookup(value, "result")
	if !ok {
		return "", false
	}
	if text, ok := result.(string); ok {
		return text, true
	}
	if text, ok := firstString(result, []string{"text"}, []string{"content"}, []string{"output_text"}); ok {
		return text, true
	}
	blocks, ok := get(result, "message", "content").([]any)
	if !ok {
		return "", false
	}
	var b strings.Builder
	for _, block := range blocks {
		if text, ok := extractTextFromBlock(block); ok {
			b.WriteString(text)
		}
	}
	return b.String(), b.Len() > 0
}

func pushTextBlock(blocks *[]model.ContentBlock, text string) {
	if text == "" {
		return
	}
	if n := len(*blocks); n > 0 && (*blocks)[n-1].Type == model.BlockText {
		(*blocks)[n-1].Text += text
		return
	}
	*blocks = append(*blocks, model.TextBlock(text))
}

func ensureToolUse(blocks *[]model.ContentBlock, toolCallID string) {
	for _, block := range *blocks {
		if block.Type == model.BlockToolUse && block.ToolCallID == toolCallID {
			return
		}
	}
	*blocks = append(*blocks, model.ToolUseBlock(toolCallID))
}

func upsertToolCall(calls *[]model.ToolCall, parsed parsedToolCall) {
	for i := range *calls {
		if (*calls)[i].ID == parsed.ID {
			(*calls)[i].Name = parsed.Name
			(*calls)[i].Input = toValue(parsed.Input)
			return
		}
	}
	*calls = append(*calls, model.ToolCall{ID: parsed.ID, Name: parsed.Name, Input: toValue(parsed.Input)})
}

func setToolResult(calls []model.ToolCall, toolUseID, output string) {
	for i := range calls {
		if calls[i].ID == toolUseID {
			calls[i].Output = &output
			return
		}
	}
}

func processMessageBlocks(blocks []any, content *string, contentBlocks *[]model.ContentBlock, toolCalls *[]model.ToolCall, cb streamCallbacks) {
	for _, block := range blocks {
		if text, ok := extractTextFromBlock(block); ok {
			*content += text
			pushTextBlock(contentBlocks, text)
			cb.chunk(text)
			continue
		}
		if tool, ok := extractToolCallFromBlock(block); ok {
			upsertToolCall(toolCalls, tool)
			ensureToolUse(contentBlocks, tool.ID)
			cb.toolUse(tool)
			continue
		}
		if id, output, ok := extractToolResultFromBlock(block); ok {
			setToolResult(*toolCalls, id, output)
			cb.toolResult(id, output)
		}
	}
}

// extractACPUpdate is params.update; ok false is None.
func extractACPUpdate(value any) (any, bool) {
	return lookup(value, "params", "update")
}

// acpUpdateKind is the sessionUpdate of params.update; "" is None.
func acpUpdateKind(value any) string {
	kind, _ := getString(value, "params", "update", "sessionUpdate")
	return kind
}

// joinResumedText adds the space Grok drops between two assistant messages:
// only when the text resumed after a non-text update, the previous text
// ends a sentence, and the new text starts uppercase. Within one message
// "." + uppercase is usually code and stays glued. Rust: join_resumed_text.
func joinResumedText(existing, delta string, resumed bool) string {
	if !resumed || !strings.HasSuffix(existing, ".") && !strings.HasSuffix(existing, "!") && !strings.HasSuffix(existing, "?") {
		return delta
	}
	if r, _ := utf8.DecodeRuneInString(delta); delta != "" && unicode.IsUpper(r) {
		return " " + delta
	}
	return delta
}

func extractACPSessionID(value any) (string, bool) {
	return firstString(value, []string{"params", "sessionId"}, []string{"result", "_meta", "sessionId"})
}

func extractTextFromACPContent(content any) (string, bool) {
	if text, ok := content.(string); ok {
		return text, true
	}
	if t, _ := getString(content, "type"); t != "text" {
		return "", false
	}
	return getString(content, "text")
}

// extractACPToolCall is extract_acp_tool_call: a tool_call(_update) with a
// title, kind, name, or rawInput.
func extractACPToolCall(update any) (parsedToolCall, bool) {
	id, ok := firstString(update, []string{"toolCallId"}, []string{"tool_call_id"})
	if !ok {
		return parsedToolCall{}, false
	}
	object := asObject(update)
	_, title := object["title"]
	_, kind := object["kind"]
	_, name := object["name"]
	_, rawInput := object["rawInput"]
	if !title && !kind && !name && !rawInput {
		return parsedToolCall{}, false
	}
	toolName, ok := firstString(update, []string{"name"}, []string{"kind"}, []string{"title"})
	if !ok {
		toolName = "Tool"
	}
	input, ok := object["rawInput"]
	if !ok {
		input = object["input"]
	}
	return normalizeGrokToolCall(parsedToolCall{ID: id, Name: toolName, Input: input}), true
}

func acpToolOutput(update any) (string, bool) {
	rawOutput, ok := lookup(update, "rawOutput")
	if !ok {
		return "", false
	}
	if text, ok := firstString(rawOutput, []string{"output_for_prompt"}, []string{"outputForPrompt"},
		[]string{"raw_output"}, []string{"rawOutput"}, []string{"content"}, []string{"text"}); ok {
		return text, text != ""
	}
	if output, ok := lookup(rawOutput, "output"); ok {
		return valueToOutputText(output)
	}
	return valueToOutputText(rawOutput)
}

func valueToOutputText(value any) (string, bool) {
	var text string
	switch v := value.(type) {
	case string:
		text = v
	case []any:
		bytesOut := make([]byte, 0, len(v))
		allBytes := true
		for _, item := range v {
			n, ok := item.(json.Number)
			u, err := strconv.ParseUint(string(n), 10, 64)
			if !ok || err != nil || u > 255 {
				allBytes = false
				break
			}
			bytesOut = append(bytesOut, byte(u))
		}
		if allBytes {
			text = strings.ToValidUTF8(string(bytesOut), "�")
		} else {
			var b strings.Builder
			for _, item := range v {
				if s, ok := item.(string); ok {
					b.WriteString(s)
				} else if s, ok := extractTextFromBlock(item); ok {
					b.WriteString(s)
				}
			}
			text = b.String()
			if text == "" {
				text = jsonText(value)
			}
		}
	case nil:
		return "", false
	default:
		text = jsonText(value)
	}
	return text, text != ""
}

func usageFromACPMeta(meta any) *model.UsageData {
	u := model.UsageData{
		InputTokens:          pick(meta, "inputTokens", "input_tokens"),
		OutputTokens:         pick(meta, "outputTokens", "output_tokens"),
		CacheReadInputTokens: pick(meta, "cachedReadTokens", "cache_read_input_tokens"),
	}
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadInputTokens == 0 {
		return nil
	}
	return &u
}

// parseGrokStream parses every line of r. initialSessionID "" is None.
// Rust: parse_grok_stream_inner_with_callbacks.
func parseGrokStream(r io.Reader, initialSessionID string, cb streamCallbacks) (*grokResponse, error) {
	resp := &grokResponse{SessionID: initialSessionID}
	// The accumulated todo list, so merge patches and ACP plan updates keep
	// full labels across the turn.
	var todoSnapshot []any
	textResumes := false
	addTool := func(tool parsedToolCall) {
		applyTodoWriteSnapshot(&tool, &todoSnapshot)
		upsertToolCall(&resp.ToolCalls, tool)
		ensureToolUse(&resp.ContentBlocks, tool.ID)
		cb.toolUse(tool)
	}
	addText := func(text string) {
		resp.Content += text
		pushTextBlock(&resp.ContentBlocks, text)
		cb.chunk(text)
	}

	reader := bufio.NewReader(r)
	for {
		raw, readErr := reader.ReadString('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, fmt.Errorf("Failed to read Grok CLI output: %v", readErr)
		}
		line := strings.TrimSpace(raw)
		if line != "" {
			parseGrokLine(line, resp, &todoSnapshot, &textResumes, addTool, addText, cb)
		}
		if readErr != nil {
			break
		}
	}
	return resp, nil
}

func parseGrokLine(line string, resp *grokResponse, todoSnapshot *[]any, textResumes *bool,
	addTool func(parsedToolCall), addText func(string), cb streamCallbacks) {
	parsed, ok := decodeJSON(line)
	if !ok {
		return
	}
	lineType, _ := getString(parsed, "type")

	// Jean run-log marker of a mid-turn steer: never assistant text.
	if lineType == "steered_user_message" {
		if text, ok := getString(parsed, "text"); ok {
			if text = strings.TrimSpace(text); text != "" {
				resp.ContentBlocks = append(resp.ContentBlocks, model.UserInputBlock(text))
			}
		}
		return
	}
	// Host terminal error marker (#580): keep scanning so a legacy trailing
	// result does not wipe the failure.
	if lineType == "error" {
		message := "Unknown Grok error"
		if errValue, ok := lookup(parsed, "error"); ok {
			message = extractGrokErrorMessage(errValue)
		}
		resp.Error = &message
		if sid, ok := getString(parsed, "session_id"); ok && sid != "" {
			resp.SessionID = sid
		}
		return
	}

	if sid, ok := extractSessionID(parsed); ok {
		resp.SessionID = sid
	}
	if sid, ok := extractACPSessionID(parsed); ok {
		resp.SessionID = sid
	}
	if resp.Usage == nil {
		resp.Usage = extractUsage(parsed)
		if resp.Usage == nil {
			if meta, ok := lookup(parsed, "result", "_meta"); ok {
				resp.Usage = usageFromACPMeta(meta)
			}
		}
	}

	if update, ok := extractACPUpdate(parsed); ok {
		kind, _ := getString(update, "sessionUpdate")
		resumed := *textResumes
		*textResumes = kind != "agent_message_chunk"
		switch kind {
		case "agent_message_chunk":
			if content, ok := lookup(update, "content"); ok {
				if text, ok := extractTextFromACPContent(content); ok && text != "" {
					addText(joinResumedText(resp.Content, text, resumed))
				}
			}
		case "tool_call":
			if tool, ok := extractACPToolCall(update); ok {
				addTool(tool)
			}
		case "tool_call_update":
			if tool, ok := extractACPToolCall(update); ok {
				addTool(tool)
			}
			id, idOK := firstString(update, []string{"toolCallId"}, []string{"tool_call_id"})
			output, outputOK := acpToolOutput(update)
			if idOK && outputOK {
				setToolResult(resp.ToolCalls, id, output)
				cb.toolResult(id, output)
			}
		case "plan":
			if tool, ok := extractACPPlanTodoWrite(update); ok {
				addTool(tool)
			}
		}
	} else if blocks, ok := extractMessageBlocks(parsed); ok {
		processMessageBlocks(blocks, &resp.Content, &resp.ContentBlocks, &resp.ToolCalls, cb)
	} else if delta, ok := extractTextDelta(parsed); ok {
		addText(delta)
	}

	eventType := lineType
	if _, isString := get(parsed, "type").(string); !isString {
		eventType, _ = getString(parsed, "event")
	}
	switch eventType {
	case "text":
		// Streaming-json deltas: {"type":"text","data":"..."}. `thought`
		// (reasoning) events are ignored on purpose.
		if text, ok := getString(parsed, "data"); ok && text != "" {
			addText(text)
		}
	case "tool_call", "tool_use", "tool":
		if tool, ok := extractToolCallEvent(parsed); ok {
			addTool(tool)
		}
	case "tool_result", "tool_output":
		if id, output, ok := extractToolResultEvent(parsed); ok {
			setToolResult(resp.ToolCalls, id, output)
			cb.toolResult(id, output)
		}
	case "result", "complete", "completion":
		if text, ok := extractFinalResultText(parsed); ok && resp.Content == "" {
			pushTextBlock(&resp.ContentBlocks, text)
			cb.chunk(text)
			resp.Content = text
		}
	}
}

// looksLikePlanContent is grok::looks_like_plan_content.
func looksLikePlanContent(content string) bool { return store.LooksLikePlanContent(content) }

// injectSyntheticPlan makes a plan-mode turn end with one ExitPlanMode tool
// holding the full plan text. It returns the plan tool id, "" when the turn
// has no plan. Rust: inject_synthetic_plan.
func injectSyntheticPlan(response *grokResponse) string {
	if strings.TrimSpace(response.Content) == "" || !looksLikePlanContent(response.Content) {
		return ""
	}
	planBody := response.Content
	planInput := toValue(map[string]any{"source": "grok", "plan": planBody})
	for i := range response.ToolCalls {
		tool := &response.ToolCalls[i]
		if tool.Name != grokSyntheticPlanToolName {
			continue
		}
		id := tool.ID
		existingPlan, _ := getString(tool.Input.Any(), "plan")
		if len(strings.TrimSpace(existingPlan)) < len(strings.TrimSpace(planBody)) {
			tool.Input = planInput
		}
		kept := response.ContentBlocks[:0]
		for _, block := range response.ContentBlocks {
			if !(block.Type == model.BlockToolUse && block.ToolCallID == id) {
				kept = append(kept, block)
			}
		}
		response.ContentBlocks = append(kept, model.ToolUseBlock(id))
		return id
	}
	id := "grok-plan"
	response.ToolCalls = append(response.ToolCalls, model.ToolCall{ID: id, Name: grokSyntheticPlanToolName, Input: planInput})
	response.ContentBlocks = append(response.ContentBlocks, model.ToolUseBlock(id))
	return id
}

func logDebug(format string, args ...any) {
	if debugLogging {
		log.Printf(format, args...)
	}
}

// debugLogging mirrors Rust's log::debug! lines (off by default).
var debugLogging = false
