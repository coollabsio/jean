package antigravity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/core"
)

// response accumulates one turn of `agy --output-format stream-json`.
// Rust: AntigravityResponse.
type response struct {
	content       string
	sessionID     string
	toolCalls     []model.ToolCall
	blocks        []model.ContentBlock
	cancelled     bool
	usage         *model.UsageData
	terminalError string // "" when the result event reported no failure
	diagnostics   []string
}

func (r *response) turnResult() *backend.TurnResult {
	return &backend.TurnResult{
		Content:       r.content,
		ResumeID:      r.sessionID,
		ToolCalls:     r.toolCalls,
		ContentBlocks: r.blocks,
		Cancelled:     r.cancelled,
		Usage:         r.usage,
	}
}

// permissionDiagnostic is the first unparsed CLI line reporting a denied
// permission.
func (r *response) permissionDiagnostic() (string, bool) {
	for _, line := range r.diagnostics {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "soft-denied") || (strings.Contains(lower, "permission") && strings.Contains(lower, "denied")) {
			return line, true
		}
	}
	return "", false
}

// failure is the error of a turn that reached its result event.
func (r *response) failure() error {
	if r.terminalError != "" {
		return errors.New(r.terminalError)
	}
	if denial, ok := r.permissionDiagnostic(); ok {
		return fmt.Errorf("Antigravity permission denied: %s", denial)
	}
	return nil
}

// exitWithoutResultError is the error for a CLI that exited with no terminal
// event and no output, with the last few unparsed lines, where a startup or
// auth failure prints.
func exitWithoutResultError(diagnostics []string) string {
	const maxDiagnosticLines = 5
	base := "Antigravity CLI exited before it produced a result. Open Settings → Antigravity CLI to check authentication and permissions."
	tail := strings.Join(diagnostics[max(0, len(diagnostics)-maxDiagnosticLines):], "\n")
	if tail == "" {
		return base
	}
	return base + "\n\n" + tail
}

// finalizeDeadProcess handles a process that is gone without a result event:
// it runs the result-event checks, then fails when nothing was produced, so
// a crashed run does not report success.
func finalizeDeadProcess(r *response) (*response, error) {
	r.content = strings.TrimSpace(r.content)
	if err := r.failure(); err != nil {
		return nil, err
	}
	if !r.cancelled && r.content == "" && len(r.toolCalls) == 0 {
		return nil, errors.New(exitWithoutResultError(r.diagnostics))
	}
	return r, nil
}

// merge folds one stream-json event into r. It reports whether the event is
// the terminal result. Rust: merge_event.
func (r *response) merge(value any) bool {
	event, _ := asStr(get(value, "event"))
	switch event {
	case "init":
		id, ok := get(value, "conversation_id")
		if !ok {
			id, _ = at(value, "init", "conversation_id")
		}
		if s, ok := asStr(id, true); ok {
			r.sessionID = s
		}
	case "step_update":
		r.mergeStep(orSelf(value, "step_update"))
	case "result":
		r.mergeResult(orSelf(value, "result"))
		return true
	}
	return false
}

func (r *response) mergeStep(step any) {
	if s, ok := asStr(get(step, "conversation_id")); ok {
		r.sessionID = s
	}
	mergeUsage(&r.usage, usage(step))
	kind, _ := asStr(get(step, "step_type"))
	switch {
	case kind == "agent_response":
		if text, ok := asStr(first(step, "text_delta", "text")); ok {
			r.content += text
			r.blocks = append(r.blocks, model.TextBlock(text))
		}
	case strings.Contains(kind, "thinking") || strings.Contains(kind, "reasoning"):
		if text, ok := asStr(first(step, "text_delta", "text")); ok {
			r.blocks = append(r.blocks, model.ThinkingBlock(text))
		}
	case strings.Contains(kind, "tool") || kind == "command" || kind == "command_execution":
		r.mergeTool(step, kind)
	}
}

func (r *response) mergeTool(step any, kind string) {
	id := core.NewUUID()
	if v, ok := first(step, "tool_call_id", "step_id", "step_index"); ok {
		id = valueString(v)
	}
	name := kind
	nameValue, ok := at(step, "tool_info", "name")
	if !ok {
		nameValue, ok = first(step, "tool_name", "name", "title")
	}
	if s, isStr := asStr(nameValue, ok); isStr {
		name = s
	}
	input, ok := at(step, "tool_info", "parameters")
	if !ok {
		input, _ = first(step, "input", "tool_input", "args")
	}
	subagentsValue, _ := at(step, "subagent_info", "subagents")
	if subagents, isArray := subagentsValue.([]any); isArray {
		name = "SpawnAgent"
		input = subagentActivity(subagents)
	}
	var output *string
	out, ok := at(step, "tool_info", "output")
	if !ok {
		out, ok = at(step, "tool_info", "error", "message")
	}
	if !ok {
		out, ok = first(step, "output", "result")
	}
	if ok {
		s := valueString(out)
		output = &s
	}
	for i := range r.toolCalls {
		if r.toolCalls[i].ID == id {
			if output != nil {
				r.toolCalls[i].Output = output
			}
			return
		}
	}
	r.blocks = append(r.blocks, model.ToolUseBlock(id))
	r.toolCalls = append(r.toolCalls, model.ToolCall{ID: id, Name: name, Input: mustValue(input), Output: output})
}

// subagentActivity is the SpawnAgent input the frontend renders as sub-agent
// activity.
func subagentActivity(subagents []any) map[string]any {
	ids := []any{}
	states := map[string]any{}
	for _, agent := range subagents {
		if id, ok := asStr(get(agent, "conversation_id")); ok {
			ids = append(ids, id)
			states[id] = map[string]any{"status": "running", "message": nil}
		}
	}
	prompt := "Antigravity subagents"
	if len(subagents) > 0 {
		if role, ok := asStr(get(subagents[0], "role")); ok {
			prompt = role
		}
	}
	return map[string]any{
		"type":                "sub_agent_activity",
		"kind":                "started",
		"prompt":              prompt,
		"receiver_thread_ids": ids,
		"agents_states":       states,
		"subagents":           subagents,
		"status":              "completed",
	}
}

func (r *response) mergeResult(result any) {
	status, _ := asStr(get(result, "status"))
	switch status {
	case "CANCELED", "INTERRUPTED":
		r.cancelled = true
	case "ERROR", "INVALID", "WAITING", "RUNNING":
		r.terminalError = "Antigravity did not complete the turn"
		if s, ok := asStr(get(result, "error")); ok {
			r.terminalError = s
		}
	}
	if s, ok := asStr(get(result, "conversation_id")); ok {
		r.sessionID = s
	}
	if r.content == "" {
		if text, ok := asStr(get(result, "response")); ok {
			r.content = text
			r.blocks = append(r.blocks, model.TextBlock(text))
		}
	}
	mergeUsage(&r.usage, usage(result))
	if r.terminalError != "" {
		return
	}
	for i := range r.toolCalls {
		if r.toolCalls[i].Name == "SpawnAgent" {
			r.toolCalls[i].Input = completeAgentStates(r.toolCalls[i].Input)
		}
	}
}

// completeAgentStates marks every sub-agent of a SpawnAgent input completed.
func completeAgentStates(input model.Value) model.Value {
	decoded, ok := input.Any().(map[string]any)
	if !ok {
		return input
	}
	states, ok := decoded["agents_states"].(map[string]any)
	if !ok {
		return input
	}
	for _, state := range states {
		if state, ok := state.(map[string]any); ok {
			state["status"] = "completed"
		}
	}
	return mustValue(decoded)
}

func usage(value any) *model.UsageData {
	value = orSelf(value, "usage")
	number := func(snake, camel string) uint64 {
		v, ok := get(value, snake)
		if !ok {
			v, _ = get(value, camel)
		}
		n, ok := v.(json.Number)
		if !ok {
			return 0
		}
		u, err := strconv.ParseUint(string(n), 10, 64)
		if err != nil {
			return 0
		}
		return u
	}
	u := model.UsageData{
		InputTokens:          number("input_tokens", "inputTokens"),
		OutputTokens:         number("output_tokens", "outputTokens"),
		CacheReadInputTokens: number("cache_read_tokens", "cacheReadTokens"),
	}
	if u.InputTokens+u.OutputTokens+u.CacheReadInputTokens == 0 {
		return nil
	}
	return &u
}

// mergeUsage keeps the largest count of each kind: the CLI reports running
// totals.
func mergeUsage(current **model.UsageData, next *model.UsageData) {
	if next == nil {
		return
	}
	if *current == nil {
		*current = next
		return
	}
	c := *current
	c.InputTokens = max(c.InputTokens, next.InputTokens)
	c.OutputTokens = max(c.OutputTokens, next.OutputTokens)
	c.CacheReadInputTokens = max(c.CacheReadInputTokens, next.CacheReadInputTokens)
}

// emitNew emits the events of the blocks appended since before. Text is
// coalesced; buffered text is flushed before any other event so the UI order
// holds.
func (r *response) emitNew(ev backend.Events, before int, co *proc.ChunkCoalescer) {
	for _, block := range r.blocks[before:] {
		if block.Type == model.BlockText {
			if batch := co.Push(block.Text); batch != "" {
				ev.Chunk(batch, "")
			}
			continue
		}
		flush(ev, co)
		switch block.Type {
		case model.BlockThinking:
			ev.Thinking(block.Thinking)
		case model.BlockToolUse:
			for _, tool := range r.toolCalls {
				if tool.ID != block.ToolCallID {
					continue
				}
				ev.ToolUse(tool.ID, tool.Name, tool.Input, "")
				if tool.Output != nil {
					ev.ToolResult(tool.ID, *tool.Output, nil)
				}
				break
			}
		}
	}
}

func flush(ev backend.Events, co *proc.ChunkCoalescer) {
	if batch := co.Flush(); batch != "" {
		ev.Chunk(batch, "")
	}
}

// finish adds the plan-approval tool in plan mode and emits chat:done,
// unless the turn was cancelled. Rust: finish_antigravity_response.
func finish(ev backend.Events, executionMode string, r *response) {
	if r.cancelled {
		return
	}
	waiting := executionMode == "plan"
	if waiting {
		if tool, ok := r.injectPlan(); ok {
			ev.ToolUse(tool.ID, tool.Name, tool.Input, "")
			ev.ToolBlock(tool.ID)
		}
	}
	ev.Done(waiting)
}

// injectPlan appends a synthetic ExitPlanMode call holding the reply, so the
// plan gets Jean's Approve/YOLO controls.
func (r *response) injectPlan() (model.ToolCall, bool) {
	plan := strings.TrimSpace(r.content)
	if plan == "" {
		return model.ToolCall{}, false
	}
	tool := model.ToolCall{
		ID:    "antigravity-plan-" + core.NewUUID(),
		Name:  "ExitPlanMode",
		Input: mustValue(map[string]any{"plan": plan, "source": "antigravity"}),
	}
	r.blocks = append(r.blocks, model.ToolUseBlock(tool.ID))
	r.toolCalls = append(r.toolCalls, tool)
	return tool, true
}

// parseRunToMessage rebuilds a run's assistant message from its run log.
// Rust: parse_antigravity_run_to_message.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	r := &response{}
	for _, line := range lines {
		if value, ok := parseLine(line); ok {
			r.merge(value)
		}
	}
	id := "assistant-" + run.RunID
	if run.AssistantMessageID != nil {
		id = *run.AssistantMessageID
	}
	timestamp := run.StartedAt
	if run.EndedAt != nil {
		timestamp = *run.EndedAt
	}
	u := r.usage
	if u == nil {
		u = run.Usage
	}
	toolCalls := r.toolCalls
	if toolCalls == nil {
		toolCalls = []model.ToolCall{}
	}
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       strings.TrimSpace(r.content),
		Timestamp:     timestamp,
		ToolCalls:     toolCalls,
		ContentBlocks: r.blocks,
		Cancelled:     run.Cancelled || r.cancelled,
		Model:         run.Model,
		ExecutionMode: run.ExecutionMode,
		ThinkingLevel: run.ThinkingLevel,
		EffortLevel:   run.EffortLevel,
		Recovered:     run.Recovered,
		Usage:         u,
	}, nil
}

// parseLine decodes one JSON value, numbers kept as json.Number. Rust:
// serde_json::from_str::<Value>(line.trim()).
func parseLine(line string) (any, bool) {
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

// The helpers below read decoded JSON like serde_json::Value does. get
// reports a present key even when its value is null, so a chain of
// alternatives stops at the first key that exists, as Rust's
// .get(a).or_else(|| .get(b)) does.

func get(v any, key string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	value, ok := m[key]
	return value, ok
}

// first is the value of the first present key.
func first(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		if value, ok := get(v, key); ok {
			return value, true
		}
	}
	return nil, false
}

// orSelf is v[key] when present, else v (Rust value.get(key).unwrap_or(value)).
func orSelf(v any, key string) any {
	if value, ok := get(v, key); ok {
		return value
	}
	return v
}

// at follows a path of keys (Rust value.pointer("/a/b")).
func at(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		var ok bool
		if v, ok = get(v, key); !ok {
			return nil, false
		}
	}
	return v, true
}

// asStr is Value::as_str on a lookup result.
func asStr(v any, present bool) (string, bool) {
	if !present {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// valueString is a string value itself, else its JSON text (Rust
// v.as_str().map(str::to_string).unwrap_or_else(|| v.to_string())).
func valueString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return string(mustValue(v))
}

// mustValue converts decoded JSON back to a model.Value. Decoded JSON always
// converts; nil (absent) becomes null as in Rust's unwrap_or(Value::Null).
func mustValue(v any) model.Value {
	value, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return value
}
