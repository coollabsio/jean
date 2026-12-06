package cursor

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

// syntheticPlanToolName is the tool name Jean gives Cursor's createPlan tool
// call, so the plan approval UI shows it.
const syntheticPlanToolName = "ExitPlanMode"

// response is one parsed Cursor turn. Rust: CursorResponse.
type response struct {
	content       string
	chatID        string
	toolCalls     []model.ToolCall
	contentBlocks []model.ContentBlock
	cancelled     bool
	usage         *model.UsageData
}

// parsedToolCall is a tool call read from one stream line. input is a JSON
// tree decoded with UseNumber.
type parsedToolCall struct {
	id    string
	name  string
	input any
}

// streamCallbacks receive live events while the stream is parsed. Nil
// callbacks are skipped.
type streamCallbacks struct {
	onChunk      func(chunk string)
	onToolUse    func(tool parsedToolCall)
	onToolResult func(toolUseID, output string)
}

var errInvalidUTF8 = errors.New("stream did not contain valid UTF-8")

// parseStream reads Cursor's stream-json output to EOF. Rust:
// parse_cursor_stream_inner.
func parseStream(r io.Reader, initialChatID string, cb streamCallbacks) (*response, error) {
	p := &streamParser{chatID: initialChatID, cb: cb}
	br := bufio.NewReader(r)
	for {
		raw, err := br.ReadString('\n')
		if raw != "" {
			if !utf8.ValidString(raw) {
				return nil, fmt.Errorf("Failed to read Cursor CLI output: %v", errInvalidUTF8)
			}
			if parsed, ok := parseJSONLine(strings.TrimSpace(raw)); ok {
				p.line(parsed)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("Failed to read Cursor CLI output: %v", err)
		}
	}
	return p.finish(), nil
}

// parseJSONLine parses one line like serde_json::from_str: one JSON value,
// nothing after it. Numbers stay json.Number.
func parseJSONLine(line string) (any, bool) {
	if line == "" {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

type streamParser struct {
	content         string
	contentBlocks   []model.ContentBlock
	toolCalls       []model.ToolCall
	chatID          string
	usage           *model.UsageData
	sawPartialText  bool
	finalResultText *string
	textSnapshots   []string
	cb              streamCallbacks
}

func (p *streamParser) chunk(s string) {
	if p.cb.onChunk != nil {
		p.cb.onChunk(s)
	}
}

func (p *streamParser) toolUse(tool parsedToolCall) {
	p.upsertToolCall(tool)
	p.ensureToolUse(tool.id)
	if p.cb.onToolUse != nil {
		p.cb.onToolUse(tool)
	}
}

func (p *streamParser) toolResult(toolUseID, output string) {
	for i := range p.toolCalls {
		if p.toolCalls[i].ID == toolUseID {
			out := output
			p.toolCalls[i].Output = &out
			break
		}
	}
	if p.cb.onToolResult != nil {
		p.cb.onToolResult(toolUseID, output)
	}
}

// mergeText merges streamed text into content and emits the new suffix.
func (p *streamParser) mergeText(text string) {
	if suffix, ok := mergeStreamText(&p.content, text); ok {
		p.sawPartialText = true
		p.chunk(suffix)
	}
}

func (p *streamParser) line(parsed any) {
	if id, ok := extractChatID(parsed); ok {
		p.chatID = id
	}
	if p.usage == nil {
		p.usage = extractUsage(parsed)
	}

	eventType, ok := stringAt(parsed, "type")
	if !ok {
		eventType = "unknown"
	}
	switch eventType {
	case "assistant":
		if delta, ok := extractTextDelta(parsed); ok {
			p.mergeText(delta)
		}
		if blocks, ok := extractMessageBlocks(parsed); ok {
			p.processMessageBlocks(blocks)
		}
	case "tool_call":
		subtype, _ := stringAt(parsed, "subtype")
		tool, ok := extractToolCallEvent(parsed)
		if !ok {
			tool, ok = extractCursorToolCallEvent(parsed)
		}
		if ok {
			p.toolUse(tool)
		}
		if subtype == "completed" {
			if id, output, ok := extractCursorToolResult(parsed); ok {
				p.toolResult(id, output)
			}
		}
	case "interaction_query":
		tool, ok := extractToolCallEvent(parsed)
		if !ok {
			return
		}
		if plan, ok := stringAt(tool.input, "plan"); ok {
			if existing, ok := p.existingPlanToolID(plan); ok && existing != tool.id {
				return
			}
		}
		p.toolUse(tool)
	case "result":
		if id, output, ok := extractToolResultEvent(parsed); ok {
			p.toolResult(id, output)
			return
		}
		if result, ok := get(parsed, "result"); ok {
			if blocks, ok := extractMessageBlocks(result); ok {
				p.processMessageBlocks(blocks)
			}
		}
		if text, ok := extractFinalResultText(parsed); ok {
			p.finalResultText = &text
			p.mergeText(text)
		}
	}
}

// processMessageBlocks handles a full assistant message. Its text counts as
// streamed only when no partial deltas arrived; it is always kept as a
// snapshot for the final reconcile.
func (p *streamParser) processMessageBlocks(blocks []any) {
	var snapshot strings.Builder
	for _, block := range blocks {
		if text, ok := extractTextFromBlock(block); ok {
			snapshot.WriteString(text)
			if !p.sawPartialText {
				if suffix, ok := mergeStreamText(&p.content, text); ok {
					p.chunk(suffix)
					p.pushTextBlock(suffix)
				}
			}
		} else if tool, ok := extractToolCallFromBlock(block); ok {
			p.toolUse(tool)
		}
	}
	if snapshot.Len() > 0 {
		p.textSnapshots = append(p.textSnapshots, snapshot.String())
	}
}

func (p *streamParser) pushTextBlock(text string) {
	if text == "" {
		return
	}
	if n := len(p.contentBlocks); n > 0 && p.contentBlocks[n-1].Type == model.BlockText {
		p.contentBlocks[n-1].Text += text
		return
	}
	p.contentBlocks = append(p.contentBlocks, model.TextBlock(text))
}

func (p *streamParser) ensureToolUse(id string) {
	for _, b := range p.contentBlocks {
		if b.Type == model.BlockToolUse && b.ToolCallID == id {
			return
		}
	}
	p.contentBlocks = append(p.contentBlocks, model.ToolUseBlock(id))
}

func (p *streamParser) upsertToolCall(tool parsedToolCall) {
	input := toValue(tool.input)
	for i := range p.toolCalls {
		if p.toolCalls[i].ID == tool.id {
			p.toolCalls[i].Name = tool.name
			p.toolCalls[i].Input = input
			return
		}
	}
	p.toolCalls = append(p.toolCalls, model.ToolCall{ID: tool.id, Name: tool.name, Input: input})
}

func (p *streamParser) existingPlanToolID(plan string) (string, bool) {
	for _, tool := range p.toolCalls {
		if tool.Name != syntheticPlanToolName {
			continue
		}
		if existing, ok := stringAt(tool.Input.Any(), "plan"); ok && existing == plan {
			return tool.ID, true
		}
	}
	return "", false
}

func (p *streamParser) finish() *response {
	content := p.content
	if content == "" && p.finalResultText != nil {
		content = *p.finalResultText
	}
	if p.sawPartialText && len(p.textSnapshots) > 0 {
		if normalized := store.NormalizeCursorContent(p.textSnapshots[len(p.textSnapshots)-1]); normalized != "" {
			content = normalized
		}
	}
	snapshots := p.textSnapshots
	if p.finalResultText != nil {
		snapshots = append(slices.Clone(snapshots), *p.finalResultText)
	}
	for _, snapshot := range snapshots {
		if reconciled, ok := reconcileCursorText(content, snapshot); ok {
			content = reconciled
		}
	}
	content = store.NormalizeCursorContent(content)

	hasText := slices.ContainsFunc(p.contentBlocks, func(b model.ContentBlock) bool {
		return b.Type == model.BlockText && b.Text != ""
	})
	if content != "" && !hasText && !hasPlanTool(p.toolCalls) {
		p.pushTextBlock(content)
	}

	return &response{
		content:       strings.TrimSpace(content),
		chatID:        p.chatID,
		toolCalls:     p.toolCalls,
		contentBlocks: p.contentBlocks,
		usage:         p.usage,
	}
}

func hasPlanTool(tools []model.ToolCall) bool {
	return slices.ContainsFunc(tools, func(t model.ToolCall) bool { return t.Name == syntheticPlanToolName })
}

// JSON tree access with serde_json::Value semantics: get on a non-object is
// absent, as_str only matches strings.

func get(v any, key string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	x, ok := m[key]
	return x, ok
}

func valueAtPath(v any, path ...string) (any, bool) {
	for _, key := range path {
		var ok bool
		if v, ok = get(v, key); !ok {
			return nil, false
		}
	}
	return v, true
}

func stringAt(v any, path ...string) (string, bool) {
	x, ok := valueAtPath(v, path...)
	if !ok {
		return "", false
	}
	s, ok := x.(string)
	return s, ok
}

// firstString is the first path holding a string that is not blank, trimmed.
func firstString(v any, paths ...[]string) (string, bool) {
	for _, path := range paths {
		if s, ok := stringAt(v, path...); ok {
			if s = strings.TrimSpace(s); s != "" {
				return s, true
			}
		}
	}
	return "", false
}

// firstValue is the value at the first path present, null included.
func firstValue(v any, paths ...[]string) (any, bool) {
	for _, path := range paths {
		if x, ok := valueAtPath(v, path...); ok {
			return x, true
		}
	}
	return nil, false
}

// toValue converts a JSON tree to the serde_json form (sorted keys, Rust
// number format).
func toValue(v any) model.Value {
	value, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return value
}

// jsonString is serde_json's Value::to_string.
func jsonString(v any) string {
	return string(toValue(v))
}

// asU64 is serde_json's Value::as_u64: a non-negative integer that fits.
func asU64(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := string(n)
	if strings.ContainsAny(s, ".eE-") {
		return 0, false
	}
	u, err := strconv.ParseUint(s, 10, 64)
	return u, err == nil
}

func keys(k ...string) []string { return k }

func extractChatID(v any) (string, bool) {
	return firstString(v,
		keys("chat_id"), keys("chatId"), keys("session_id"), keys("sessionId"),
		keys("chat", "id"), keys("session", "id"),
		keys("result", "chat_id"), keys("result", "chatId"),
		keys("result", "session_id"), keys("result", "sessionId"),
	)
}

func extractUsage(v any) *model.UsageData {
	usage, ok := get(v, "usage")
	if !ok {
		if usage, ok = valueAtPath(v, "result", "usage"); !ok {
			return nil
		}
	}
	field := func(snake, camel string) uint64 {
		x, ok := get(usage, snake)
		if !ok {
			x, ok = get(usage, camel)
		}
		if !ok {
			return 0
		}
		n, _ := asU64(x)
		return n
	}
	u := model.UsageData{
		InputTokens:              field("input_tokens", "inputTokens"),
		OutputTokens:             field("output_tokens", "outputTokens"),
		CacheReadInputTokens:     field("cache_read_input_tokens", "cacheReadInputTokens"),
		CacheCreationInputTokens: field("cache_creation_input_tokens", "cacheCreationInputTokens"),
	}
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadInputTokens == 0 && u.CacheCreationInputTokens == 0 {
		return nil
	}
	return &u
}

func extractTextDelta(v any) (string, bool) {
	for _, path := range [][]string{keys("delta"), keys("text"), keys("content"), keys("message", "delta"), keys("message", "text")} {
		if s, ok := stringAt(v, path...); ok && s != "" {
			return s, true
		}
	}
	return "", false
}

func extractTextFromBlock(block any) (string, bool) {
	if t, _ := stringAt(block, "type"); t != "text" {
		return "", false
	}
	return stringAt(block, "text")
}

func extractToolCallFromBlock(block any) (parsedToolCall, bool) {
	if t, _ := stringAt(block, "type"); t != "tool_use" {
		return parsedToolCall{}, false
	}
	id, ok := firstString(block, keys("id"), keys("tool_call_id"), keys("toolCallId"), keys("tool_use_id"))
	if !ok {
		return parsedToolCall{}, false
	}
	name, ok := firstString(block, keys("name"), keys("tool_name"), keys("toolName"))
	if !ok {
		return parsedToolCall{}, false
	}
	input, _ := firstValue(block, keys("input"), keys("args"), keys("arguments"), keys("parameters"))
	return parsedToolCall{id: id, name: name, input: input}, true
}

func extractMessageBlocks(v any) ([]any, bool) {
	if content, ok := valueAtPath(v, "message", "content"); ok {
		if blocks, ok := content.([]any); ok {
			return blocks, true
		}
	}
	content, _ := get(v, "content")
	blocks, ok := content.([]any)
	return blocks, ok
}

// extractToolCallEvent reads a createPlan tool call or query as the
// synthetic ExitPlanMode tool, else a generic tool call.
func extractToolCallEvent(v any) (parsedToolCall, bool) {
	if plan, ok := firstString(v,
		keys("tool_call", "createPlanToolCall", "args", "plan"),
		keys("query", "createPlanRequestQuery", "args", "plan"),
	); ok {
		id, ok := firstString(v,
			keys("call_id"),
			keys("tool_call", "createPlanToolCall", "args", "toolCallId"),
			keys("query", "createPlanRequestQuery", "args", "toolCallId"),
		)
		if !ok {
			id = "cursor-create-plan"
		}
		return parsedToolCall{
			id:    id,
			name:  syntheticPlanToolName,
			input: map[string]any{"source": "cursor", "plan": plan},
		}, true
	}

	id, ok := firstString(v, keys("id"), keys("tool_call_id"), keys("toolCallId"), keys("tool_use_id"), keys("toolUseId"))
	if !ok {
		return parsedToolCall{}, false
	}
	name, ok := firstString(v, keys("name"), keys("tool_name"), keys("toolName"), keys("tool", "name"))
	if !ok {
		return parsedToolCall{}, false
	}
	input, _ := firstValue(v, keys("input"), keys("args"), keys("arguments"), keys("parameters"), keys("tool", "input"))
	return parsedToolCall{id: id, name: name, input: input}, true
}

// cursorToolNames maps Cursor's tool_call keys to Jean tool names. Keys not
// here (createPlanToolCall included) are not shown as tools.
var cursorToolNames = map[string]string{
	"editToolCall":    "Edit",
	"shellToolCall":   "Bash",
	"readToolCall":    "Read",
	"writeToolCall":   "Write",
	"grepToolCall":    "Grep",
	"searchToolCall":  "Grep",
	"globToolCall":    "Glob",
	"listToolCall":    "Glob",
	"listDirToolCall": "Glob",
}

// cursorToolCall returns the call id (up to the first newline) and the first
// entry of the tool_call object. serde_json keeps objects in a BTreeMap, so
// Rust's "first entry" is the smallest key.
func cursorToolCall(v any) (id, key string, data any, ok bool) {
	rawID, ok := stringAt(v, "call_id")
	if !ok {
		return "", "", nil, false
	}
	id, _, _ = strings.Cut(rawID, "\n")
	raw, _ := get(v, "tool_call")
	obj, isObj := raw.(map[string]any)
	if !isObj || len(obj) == 0 {
		return "", "", nil, false
	}
	key = slices.Min(slices.Collect(maps.Keys(obj)))
	return id, key, obj[key], true
}

func extractCursorToolCallEvent(v any) (parsedToolCall, bool) {
	id, key, data, ok := cursorToolCall(v)
	if !ok {
		return parsedToolCall{}, false
	}
	name, ok := cursorToolNames[key]
	if !ok {
		return parsedToolCall{}, false
	}
	input, _ := get(data, "args")
	if args, isObj := input.(map[string]any); isObj && (name == "Edit" || name == "Read" || name == "Write") {
		if path, hasPath := args["path"]; hasPath {
			args = maps.Clone(args)
			delete(args, "path")
			if _, exists := args["file_path"]; !exists {
				args["file_path"] = path
			}
			input = args
		}
	}
	return parsedToolCall{id: id, name: name, input: input}, true
}

func extractCursorToolResult(v any) (id, output string, ok bool) {
	id, _, data, ok := cursorToolCall(v)
	if !ok {
		return "", "", false
	}
	result, ok := get(data, "result")
	if !ok {
		return "", "", false
	}
	if success, ok := get(result, "success"); ok {
		return id, jsonString(success), true
	}
	if errValue, ok := get(result, "error"); ok {
		return id, "Error: " + jsonString(errValue), true
	}
	return id, jsonString(result), true
}

func extractToolResultEvent(v any) (id, output string, ok bool) {
	id, ok = firstString(v, keys("tool_use_id"), keys("toolUseId"), keys("tool_call_id"), keys("toolCallId"))
	if !ok {
		return "", "", false
	}
	out, ok := firstValue(v, keys("output"), keys("result"), keys("content"), keys("text"), keys("tool_result"))
	if !ok {
		return "", "", false
	}
	if s, isString := out.(string); isString {
		return id, s, true
	}
	return id, jsonString(out), true
}

func extractFinalResultText(v any) (string, bool) {
	result, ok := get(v, "result")
	if !ok {
		return "", false
	}
	if s, isString := result.(string); isString {
		return s, true
	}
	if s, ok := firstString(result, keys("text"), keys("content")); ok {
		return s, true
	}
	if content, ok := valueAtPath(result, "message", "content"); ok {
		if blocks, isArray := content.([]any); isArray {
			var text strings.Builder
			for _, block := range blocks {
				if s, ok := extractTextFromBlock(block); ok {
					text.WriteString(s)
				}
			}
			if text.Len() > 0 {
				return text.String(), true
			}
		}
	}
	switch result.(type) {
	case map[string]any, []any:
		return jsonString(result), true
	}
	return "", false
}

// Text merging. Cursor sends cumulative snapshots, deltas, and garbled
// partials; these helpers keep content clean. Offsets are bytes on UTF-8
// rune boundaries, like the Rust char-based helpers.

func longestSuffixPrefixOverlap(existing, incoming string) int {
	candidates := make([]int, 0, len(incoming)+1)
	for i := range incoming {
		candidates = append(candidates, i)
	}
	candidates = append(candidates, len(incoming))
	for i := len(candidates) - 1; i >= 0; i-- {
		overlap := candidates[i]
		if overlap == 0 || overlap > len(existing) {
			continue
		}
		if strings.HasSuffix(existing, incoming[:overlap]) {
			return overlap
		}
	}
	return 0
}

func commonPrefixLen(existing, incoming string) int {
	n := 0
	for existing != "" && incoming != "" {
		a, sa := utf8.DecodeRuneInString(existing)
		b, _ := utf8.DecodeRuneInString(incoming)
		if a != b {
			break
		}
		n += sa
		existing, incoming = existing[sa:], incoming[sa:]
	}
	return n
}

func commonSuffixLen(existing, incoming string, prefixLen int) int {
	existing = existing[min(prefixLen, len(existing)):]
	incoming = incoming[min(prefixLen, len(incoming)):]
	n := 0
	for existing != "" && incoming != "" {
		a, sa := utf8.DecodeLastRuneInString(existing)
		b, _ := utf8.DecodeLastRuneInString(incoming)
		if a != b {
			break
		}
		n += sa
		existing, incoming = existing[:len(existing)-sa], incoming[:len(incoming)-sa]
	}
	return n
}

func isNearDuplicateSnapshot(existing, incoming string) bool {
	if existing == "" || incoming == "" {
		return false
	}
	prefix := commonPrefixLen(existing, incoming)
	suffix := commonSuffixLen(existing, incoming, prefix)
	minLen := min(len(existing), len(incoming))
	return prefix > 0 && suffix > 0 && prefix+suffix >= max(minLen-8, 0)
}

func reconcileCursorText(current, candidate string) (string, bool) {
	normalizedCurrent := store.NormalizeCursorContent(current)
	normalizedCandidate := store.NormalizeCursorContent(candidate)
	currentChanged := normalizedCurrent != strings.TrimSpace(current)

	if normalizedCandidate == "" || normalizedCurrent == normalizedCandidate {
		return normalizedCurrent, currentChanged
	}
	if normalizedCurrent == "" {
		return normalizedCandidate, true
	}
	if strings.Contains(normalizedCandidate, normalizedCurrent) ||
		isNearDuplicateSnapshot(normalizedCurrent, normalizedCandidate) {
		return normalizedCandidate, true
	}
	return normalizedCurrent, currentChanged
}

// mergeStreamText merges incoming into existing and returns the text that
// is new to the stream, if any.
func mergeStreamText(existing *string, incoming string) (string, bool) {
	if incoming == "" {
		return "", false
	}
	if *existing == "" {
		*existing = incoming
		return incoming, true
	}
	if strings.Contains(*existing, incoming) {
		if reconciled, ok := reconcileCursorText(*existing, incoming); ok {
			*existing = reconciled
		}
		return "", false
	}
	if strings.HasPrefix(incoming, *existing) {
		suffix := incoming[len(*existing):]
		*existing += suffix
		return suffix, suffix != ""
	}
	if isNearDuplicateSnapshot(*existing, incoming) {
		*existing = incoming
		return "", false
	}
	suffix := incoming[longestSuffixPrefixOverlap(*existing, incoming):]
	*existing += suffix
	return suffix, suffix != ""
}
