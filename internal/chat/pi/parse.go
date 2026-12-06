package pi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
)

// response is what one PI turn produced. Rust: PiResponse.
type response struct {
	content       string
	sessionID     string
	toolCalls     []model.ToolCall
	contentBlocks []model.ContentBlock
	cancelled     bool
	usage         *model.UsageData
}

// parseJSON is serde_json::from_str::<Value>: one JSON value, nothing after
// it, numbers kept exact.
func parseJSON(line string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return v, true
}

// get is serde_json's value.get(key): present when v is an object with key,
// a JSON null included.
func get(v any, key string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	x, ok := m[key]
	return x, ok
}

// first is value.get(a).or_else(|| value.get(b))...: the first key present.
func first(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		if x, ok := get(v, key); ok {
			return x, true
		}
	}
	return nil, false
}

// str is value.get(key).and_then(Value::as_str).
func str(v any, key string) (string, bool) {
	x, _ := get(v, key)
	s, ok := x.(string)
	return s, ok
}

// firstStr is first(...).and_then(Value::as_str).
func firstStr(v any, keys ...string) (string, bool) {
	x, _ := first(v, keys...)
	s, ok := x.(string)
	return s, ok
}

// asU64 is Value::as_u64: a non-negative integer that fits.
func asU64(v any) uint64 {
	n, ok := v.(json.Number)
	if !ok || strings.ContainsAny(string(n), ".eE-") {
		return 0
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	if err != nil {
		return 0
	}
	return u
}

// toValue is a serde_json::Value clone: sorted keys, Rust number format.
func toValue(v any) model.Value {
	value, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return value
}

func normalizeToolName(name string) string {
	switch name {
	case "read":
		return "Read"
	case "write":
		return "Write"
	case "edit":
		return "Edit"
	case "bash", "shell", "terminal":
		return "Bash"
	case "grep", "search":
		return "Grep"
	case "find", "glob", "ls", "list":
		return "Glob"
	}
	return name
}

func usageFromValue(v any) *model.UsageData {
	usage, ok := first(v, "usage", "token_usage")
	if !ok {
		return nil
	}
	tokens := func(keys ...string) uint64 {
		x, _ := first(usage, keys...)
		return asU64(x)
	}
	return &model.UsageData{
		InputTokens:              tokens("input_tokens", "inputTokens", "input"),
		OutputTokens:             tokens("output_tokens", "outputTokens", "output"),
		CacheReadInputTokens:     tokens("cache_read_input_tokens", "cacheReadInputTokens", "cacheRead"),
		CacheCreationInputTokens: tokens("cache_creation_input_tokens", "cacheCreationInputTokens", "cacheWrite"),
	}
}

func contentBlocksOf(v any) []any {
	x, _ := get(v, "content")
	blocks, _ := x.([]any)
	return blocks
}

func textContentFromBlocks(v any) string {
	var b strings.Builder
	for _, block := range contentBlocksOf(v) {
		if t, _ := str(block, "type"); t != "text" {
			continue
		}
		if text, ok := str(block, "text"); ok {
			b.WriteString(text)
		}
	}
	return b.String()
}

func textDeltaFromValue(v any) (string, bool) {
	if event, ok := get(v, "assistantMessageEvent"); ok {
		if t, _ := str(event, "type"); t == "text_delta" {
			if delta, ok := str(event, "delta"); ok {
				return delta, true
			}
		}
	}
	if d, ok := get(v, "delta"); ok {
		if t, _ := str(d, "type"); t == "text_delta" {
			if text, ok := str(d, "text"); ok {
				return text, true
			}
		} else if s, ok := d.(string); ok {
			return s, true
		}
	}
	return str(v, "text")
}

// thinkingDeltaFromValue is the thinking text streamed by one line.
func thinkingDeltaFromValue(v any) (string, bool) {
	if d, ok := get(v, "delta"); ok {
		if t, _ := str(d, "type"); t == "thinking_delta" {
			if text, ok := str(d, "text"); ok {
				return text, true
			}
		}
	}
	return str(v, "thinking")
}

func (r *response) lastText() *model.ContentBlock {
	if n := len(r.contentBlocks); n > 0 && r.contentBlocks[n-1].Type == model.BlockText {
		return &r.contentBlocks[n-1]
	}
	return nil
}

// pushTextBlock appends text to the trailing text block, or starts one.
func (r *response) pushTextBlock(text string) {
	if text == "" {
		return
	}
	if last := r.lastText(); last != nil {
		last.Text += text
		return
	}
	r.contentBlocks = append(r.contentBlocks, model.TextBlock(text))
}

// appendText is streamed assistant text.
func (r *response) appendText(text string) {
	r.content += text
	r.pushTextBlock(text)
}

// mergeAssistantText adds a final text block, skipping what the stream
// already delivered.
func (r *response) mergeAssistantText(text string) {
	if text == "" {
		return
	}
	if last := r.lastText(); last != nil {
		if text == last.Text {
			return
		}
		if suffix, ok := strings.CutPrefix(text, last.Text); ok {
			r.content += suffix
			last.Text += suffix
			return
		}
	}
	r.appendText(text)
}

// isReplayedTurnSnapshot detects the whole-turn assistant snapshot older Jean
// builds appended after PI's own stream (append_synthetic_reply). Its text
// equals the text already streamed, and it uses tool_use blocks, which PI
// never emits. Merging it again would duplicate the turn.
func (r *response) isReplayedTurnSnapshot(message any) bool {
	var snapshot strings.Builder
	for _, block := range contentBlocksOf(message) {
		switch t, _ := str(block, "type"); t {
		case "tool_use":
			return true
		case "text":
			if text, ok := str(block, "text"); ok {
				snapshot.WriteString(text)
			}
		}
	}
	return snapshot.Len() > 0 && strings.HasSuffix(r.content, snapshot.String())
}

func (r *response) addToolCall(id, rawName string, input any) {
	r.toolCalls = append(r.toolCalls, model.ToolCall{
		ID:    id,
		Name:  normalizeToolName(rawName),
		Input: toValue(input),
	})
	r.contentBlocks = append(r.contentBlocks, model.ToolUseBlock(id))
}

func (r *response) setToolOutput(id, output string) {
	for i := range r.toolCalls {
		if r.toolCalls[i].ID == id {
			r.toolCalls[i].Output = &output
			return
		}
	}
}

func (r *response) toolOutput(id string) (string, bool) {
	for i := range r.toolCalls {
		if r.toolCalls[i].ID == id {
			if out := r.toolCalls[i].Output; out != nil {
				return *out, true
			}
			return "", false
		}
	}
	return "", false
}

func (r *response) mergeAssistantMessage(message any) {
	for _, block := range contentBlocksOf(message) {
		switch t, _ := str(block, "type"); t {
		case "text":
			if text, ok := str(block, "text"); ok {
				r.mergeAssistantText(text)
			}
		case "thinking":
			if thinking, ok := str(block, "thinking"); ok {
				r.contentBlocks = append(r.contentBlocks, model.ThinkingBlock(thinking))
			}
		case "toolCall":
			id, _ := str(block, "id")
			if id == "" {
				continue
			}
			name, _ := str(block, "name")
			input, _ := first(block, "arguments", "input")
			r.addToolCall(id, name, input)
		}
	}
	if usage := usageFromValue(message); usage != nil {
		r.usage = usage
	}
}

func sessionIDFromValue(v any) (string, bool) {
	id, ok := first(v, "session_id", "sessionId")
	if !ok {
		switch t, _ := str(v, "type"); t {
		case "session":
			id, ok = get(v, "id")
		case "response":
			if command, _ := str(v, "command"); command == "get_state" {
				if data, has := get(v, "data"); has {
					id, ok = first(data, "sessionId", "session_id")
				}
			}
		}
	}
	if !ok {
		return "", false
	}
	s, _ := id.(string)
	s = strings.TrimSpace(s)
	return s, s != ""
}

func toolCallID(v any) (string, bool) {
	id, ok := firstStr(v, "toolCallId", "tool_call_id", "id", "tool_use_id")
	return id, ok && id != ""
}

func toolOutputFromValue(v any) string {
	output, ok := first(v, "result", "partialResult", "output", "content")
	if !ok {
		return ""
	}
	if s, ok := output.(string); ok {
		return s
	}
	if blocks, ok := get(output, "content"); ok {
		if _, isArray := blocks.([]any); isArray {
			if text := textContentFromBlocks(output); text != "" {
				return text
			}
		}
	}
	if text, ok := str(output, "text"); ok {
		return text
	}
	return string(toValue(output))
}

// mergeLine merges one parsed PI JSON line into r. Both the batch parser and
// the live stream call it once per line, so a long session is never
// re-parsed (O(n), not O(n²)). Rust: merge_pi_line.
func (r *response) mergeLine(v any) {
	if id, ok := sessionIDFromValue(v); ok {
		r.sessionID = id
	}
	t, _ := str(v, "type")
	switch t {
	case "steered_user_message":
		// Written by Jean when the PI host accepted a steer.
		if text, ok := str(v, "text"); ok {
			r.contentBlocks = append(r.contentBlocks, model.UserInputBlock(text))
		}
	case "message":
		message, ok := get(v, "message")
		if !ok {
			return
		}
		switch role, _ := str(message, "role"); role {
		case "assistant":
			r.mergeAssistantMessage(message)
		case "toolResult":
			id, _ := firstStr(message, "toolCallId", "tool_call_id")
			r.setToolOutput(id, textContentFromBlocks(message))
		}
	case "message_update":
		if role, _ := str(v, "role"); role != "user" {
			if text, ok := textDeltaFromValue(v); ok {
				r.appendText(text)
			}
		}
	case "assistant":
		if message, ok := get(v, "message"); ok {
			if r.isReplayedTurnSnapshot(message) {
				if usage := usageFromValue(message); usage != nil {
					r.usage = usage
				}
			} else {
				r.mergeAssistantMessage(message)
			}
		} else if text, ok := textDeltaFromValue(v); ok {
			r.appendText(text)
		}
	case "tool_execution_start", "tool_call":
		id, ok := toolCallID(v)
		if !ok {
			return
		}
		name, _ := firstStr(v, "toolName", "tool_name", "name")
		input, _ := first(v, "args", "input")
		r.addToolCall(id, name, input)
	case "tool_execution_update", "tool_execution_end", "tool_result":
		if id, ok := toolCallID(v); ok {
			r.setToolOutput(id, toolOutputFromValue(v))
		}
	case "message_end", "turn_end":
		if message, ok := get(v, "message"); ok {
			if usage := usageFromValue(message); usage != nil {
				r.usage = usage
			}
		}
	case "agent_end", "result":
		if usage := usageFromValue(v); usage != nil {
			r.usage = usage
		}
	}
}

// parseJSONStream parses a whole PI JSONL text. Rust:
// parse_pi_json_stream_inner.
func parseJSONStream(input string) *response {
	r := &response{}
	for _, line := range strings.Split(input, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if v, ok := parseJSON(line); ok {
			r.mergeLine(v)
		}
	}
	return r
}

// parseRunToMessage rebuilds a PI run's assistant message from its run log.
// Rust: parse_pi_run_to_message.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	r := parseJSONStream(strings.Join(lines, "\n"))
	id := "assistant-" + run.RunID
	if run.AssistantMessageID != nil {
		id = *run.AssistantMessageID
	}
	timestamp := run.StartedAt
	if run.EndedAt != nil {
		timestamp = *run.EndedAt
	}
	usage := r.usage
	if usage == nil {
		usage = run.Usage
	}
	toolCalls := r.toolCalls
	if toolCalls == nil {
		toolCalls = []model.ToolCall{}
	}
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       r.content,
		Timestamp:     timestamp,
		ToolCalls:     toolCalls,
		ContentBlocks: r.contentBlocks,
		Cancelled:     run.Cancelled || r.cancelled,
		Model:         run.Model,
		ExecutionMode: run.ExecutionMode,
		ThinkingLevel: run.ThinkingLevel,
		EffortLevel:   run.EffortLevel,
		Recovered:     run.Recovered,
		Usage:         usage,
	}, nil
}

// lineEndsRun reports whether a PI RPC stdout line ends the Jean run, so the
// host can stop PI. agent_end only ends one low-level agent run: PI can still
// retry, recover from overflow, compact, or run queued follow-ups after it.
// agent_settled (PI 0.80.4+) is the documented end of all automatic work.
// Older PI has no agent_settled, so there agent_end ends the run unless it
// reports willRetry: true (issue #966). Rust: pi_line_ends_run.
func lineEndsRun(line []byte, emitsAgentSettled bool) bool {
	v, ok := parseJSON(string(line))
	if !ok {
		return false
	}
	switch t, _ := str(v, "type"); t {
	case "agent_settled":
		return true
	case "agent_end":
		willRetry, _ := get(v, "willRetry")
		return !emitsAgentSettled && willRetry != true
	}
	return false
}

// lineIsHostResult reports whether a run log line is the host's synthetic
// result marker, written after PI settles. The tailer stops on it only.
func lineIsHostResult(line string) bool {
	v, ok := parseJSON(line)
	if !ok {
		return false
	}
	t, _ := str(v, "type")
	return t == "result"
}

func lineSessionID(line []byte) (string, bool) {
	v, ok := parseJSON(string(line))
	if !ok {
		return "", false
	}
	return sessionIDFromValue(v)
}

// rpcCommand is one PI RPC command line, LF-terminated. Rust:
// serialize_pi_rpc_command (serde_json without preserve_order: sorted keys).
func rpcCommand(commandType string, message *string, id string) string {
	type command struct {
		ID      string  `json:"id,omitempty"`
		Message *string `json:"message,omitempty"`
		Type    string  `json:"type"`
	}
	return marshalLine(command{ID: id, Message: message, Type: commandType})
}

// autoCompactionLine sets PI auto-compaction before the prompt, in the same
// host write so PI reads it first. PI saves the value in its global
// settings; nil keeps PI's own setting.
func autoCompactionLine(enabled *bool) string {
	if enabled == nil {
		return ""
	}
	return marshalLine(struct {
		Enabled bool   `json:"enabled"`
		Type    string `json:"type"`
	}{*enabled, "set_auto_compaction"})
}

func marshalLine(v any) string {
	data, err := model.MarshalCompact(v)
	if err != nil {
		// Only strings and bools: cannot fail.
		panic(err)
	}
	return string(bytes.TrimRight(data, "\n")) + "\n"
}
