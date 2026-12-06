package muse

import (
	"errors"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
)

// Stream parser: the MSP item lifecycle becomes Jean stream items.

type streamItemKind int

const (
	itemText streamItemKind = iota
	itemThinking
	itemToolStart
	itemToolResult
)

// streamItem is one thing to show: text or thinking (text), a tool call
// starting (id, name, input), or its result (id, text as output, isError).
type streamItem struct {
	kind    streamItemKind
	text    string
	id      string
	name    string
	input   model.Value
	isError bool
}

type mspItemKind int

const (
	kindUnknown mspItemKind = iota // no kind field
	kindAgentMessage
	kindReasoning
	kindToolCall
	kindOther
)

func parseItemKind(item any) mspItemKind {
	kind, ok := getStr(item, "kind")
	switch {
	case !ok:
		return kindUnknown
	case kind == "agentMessage":
		return kindAgentMessage
	case kind == "reasoning":
		return kindReasoning
	case kind == "toolCall":
		return kindToolCall
	}
	return kindOther
}

type itemState struct {
	kind    mspItemKind
	kindSet bool
	// streamed is the text already emitted through deltas; item/completed
	// emits only the rest.
	streamed            string
	streamedSummaryPart *uint64
	output              string
	started             bool
	finished            bool
}

// streamParser parses one line at a time. It keeps per-item state so
// streamed deltas and the authoritative item/completed text never double up.
type streamParser struct {
	items     map[string]*itemState
	sessionID string
	usage     *model.UsageData
}

func newStreamParser() *streamParser {
	return &streamParser{items: map[string]*itemState{}}
}

func (p *streamParser) state(id string) *itemState {
	s, ok := p.items[id]
	if !ok {
		s = &itemState{}
		p.items[id] = s
	}
	return s
}

func usageFromMSP(usage any) *model.UsageData {
	read := func(key string) uint64 {
		field, _ := get(usage, key)
		n, _ := asU64(field)
		return n
	}
	cacheRead, ok := func() (uint64, bool) { field, _ := get(usage, "cacheReadTokens"); return asU64(field) }()
	if !ok {
		cacheRead = read("cachedTokens")
	}
	return &model.UsageData{
		InputTokens:              read("inputTokens"),
		OutputTokens:             read("outputTokens"),
		CacheReadInputTokens:     cacheRead,
		CacheCreationInputTokens: read("cacheWriteTokens"),
	}
}

// parseToolArgs: a JSON string is parsed (else kept as {"raw": ...}), null
// or missing (nil) is {}, anything else is kept.
func parseToolArgs(args any) model.Value {
	switch a := args.(type) {
	case string:
		if v, err := model.RawValue([]byte(a)); err == nil {
			return v
		}
		v, _ := model.NewValue(map[string]any{"raw": a})
		return v
	case nil:
		return model.Value("{}")
	}
	v, err := model.NewValue(args)
	if err != nil {
		return model.Value("{}")
	}
	return v
}

func isTerminalStatus(status string, ok bool) bool {
	return ok && status != "inProgress"
}

func (p *streamParser) parse(v any) []streamItem {
	method, ok := getStr(v, "method")
	if !ok {
		return nil
	}
	params, _ := get(v, "params")
	switch method {
	case "session/started":
		if raw, ok := pointer(params, "session", "sessionId"); ok {
			if id, ok := raw.(string); ok {
				p.sessionID = id
			}
		}
	case "session/tokenUsage", "turn/completed":
		if usage, ok := get(params, "usage"); ok && isObject(usage) {
			p.usage = usageFromMSP(usage)
		}
	case "item/started", "item/updated", "item/completed":
		if item, ok := get(params, "item"); ok {
			return p.applyItem(item)
		}
	case "item/delta":
		return p.applyDelta(params)
	}
	return nil
}

func (p *streamParser) applyItem(item any) []streamItem {
	id, ok := getStr(item, "itemId")
	if !ok {
		return nil
	}
	kind := parseItemKind(item)
	status, hasStatus := getStr(item, "status")
	state := p.state(id)
	if !state.kindSet {
		state.kind, state.kindSet = kind, true
	}
	var out []streamItem
	switch kind {
	case kindToolCall:
		if !state.started {
			state.started = true
			name, ok := getStr(item, "tool")
			if !ok {
				name = "Tool"
			}
			args, _ := get(item, "args")
			out = append(out, streamItem{kind: itemToolStart, id: id, name: name, input: parseToolArgs(args)})
		}
		if isTerminalStatus(status, hasStatus) && !state.finished {
			state.finished = true
			failure, failed := getStr(item, "failureReason")
			output, ok := getStr(item, "visibleOutput")
			if !ok {
				output = state.output
			}
			if output == "" {
				output = failure
			}
			isError := failed || (hasStatus && (status == "failed" || status == "rejected" || status == "timedOut" || status == "cancelled"))
			out = append(out, streamItem{kind: itemToolResult, id: id, text: output, isError: isError})
		}
	case kindAgentMessage, kindReasoning:
		if isTerminalStatus(status, hasStatus) && !state.finished {
			state.finished = true
			full, _ := getStr(item, "text")
			if full == "" && kind == kindReasoning {
				full = joinSummary(item)
			}
			remainder, found := strings.CutPrefix(full, state.streamed)
			if !found {
				remainder = ""
			}
			if remainder != "" {
				itemKind := itemThinking
				if kind == kindAgentMessage {
					itemKind = itemText
				}
				out = append(out, streamItem{kind: itemKind, text: remainder})
			}
		}
	}
	return out
}

func joinSummary(item any) string {
	raw, _ := get(item, "summary")
	parts, ok := raw.([]any)
	if !ok {
		return ""
	}
	var texts []string
	for _, part := range parts {
		if s, ok := part.(string); ok {
			texts = append(texts, s)
		}
	}
	return strings.Join(texts, "\n")
}

func (p *streamParser) applyDelta(params any) []streamItem {
	id, okID := getStr(params, "itemId")
	delta, okDelta := getStr(params, "delta")
	if !okID || !okDelta {
		return nil
	}
	field, ok := getStr(params, "field")
	if !ok {
		field = "text"
	}
	state := p.state(id)
	switch {
	case state.kind == kindAgentMessage && field == "text":
		state.streamed += delta
		return []streamItem{{kind: itemText, text: delta}}
	case state.kind == kindReasoning && field == "text":
		state.streamed += delta
		return []streamItem{{kind: itemThinking, text: delta}}
	case state.kind == kindReasoning && strings.HasPrefix(field, "summary."):
		var part *uint64
		if n, err := strconv.ParseUint(strings.TrimPrefix(field, "summary."), 10, 64); err == nil {
			part = &n
		}
		emitted := ""
		if state.streamedSummaryPart != nil && (part == nil || *part != *state.streamedSummaryPart) {
			emitted = "\n"
		}
		state.streamedSummaryPart = part
		emitted += delta
		state.streamed += emitted
		return []streamItem{{kind: itemThinking, text: emitted}}
	case state.kind == kindToolCall && field == "output":
		state.output += delta
	}
	return nil
}

// ---------------------------------------------------------------------------
// Folding stream items into a response and emitting UI events
// ---------------------------------------------------------------------------

// response is what one Muse turn produced (Rust MuseResponse).
type response struct {
	content   string
	sessionID string
	toolCalls []model.ToolCall
	blocks    []model.ContentBlock
	cancelled bool
	usage     *model.UsageData
}

func (r *response) apply(item streamItem) {
	switch item.kind {
	case itemText:
		r.content += item.text
		if n := len(r.blocks); n > 0 && r.blocks[n-1].Type == model.BlockText {
			r.blocks[n-1].Text += item.text
		} else {
			r.blocks = append(r.blocks, model.TextBlock(item.text))
		}
	case itemThinking:
		r.blocks = append(r.blocks, model.ThinkingBlock(item.text))
	case itemToolStart:
		if r.toolCall(item.id) == nil {
			r.blocks = append(r.blocks, model.ToolUseBlock(item.id))
			r.toolCalls = append(r.toolCalls, model.ToolCall{ID: item.id, Name: item.name, Input: item.input})
		}
	case itemToolResult:
		if tool := r.toolCall(item.id); tool != nil {
			output := item.text
			tool.Output = &output
			tool.IsError = nil
			if item.isError {
				isError := true
				tool.IsError = &isError
			}
		}
	}
}

func (r *response) toolCall(id string) *model.ToolCall {
	for i := range r.toolCalls {
		if r.toolCalls[i].ID == id {
			return &r.toolCalls[i]
		}
	}
	return nil
}

// turnSink is the parser, chunk coalescer and response of one live turn.
// The tailer and the attached fallback share it so both emit the same
// events.
type turnSink struct {
	parser    *streamParser
	coalescer *proc.ChunkCoalescer
	response  response
	events    backend.Events
}

func newTurnSink(events backend.Events) *turnSink {
	return &turnSink{parser: newStreamParser(), coalescer: proc.NewChunkCoalescer(), events: events}
}

// flush emits buffered text. It runs before any other event so the UI order
// holds.
func (s *turnSink) flush() {
	if batch := s.coalescer.Flush(); batch != "" {
		s.events.Chunk(batch, "")
	}
}

func (s *turnSink) handle(v any) {
	for _, item := range s.parser.parse(v) {
		s.response.apply(item)
		switch item.kind {
		case itemText:
			if batch := s.coalescer.Push(item.text); batch != "" {
				s.events.Chunk(batch, "")
			}
		case itemThinking:
			s.flush()
			s.events.Thinking(item.text)
		case itemToolStart:
			s.flush()
			s.events.ToolUse(item.id, item.name, item.input, "")
			s.events.ToolBlock(item.id)
		case itemToolResult:
			s.flush()
			s.events.ToolResult(item.id, item.text, nil)
		}
	}
	if s.parser.usage != nil {
		usage := *s.parser.usage
		s.response.usage = &usage
	}
	if s.response.sessionID == "" {
		s.response.sessionID = s.parser.sessionID
	}
}

func (s *turnSink) finish() response {
	s.flush()
	s.response.content = strings.TrimSpace(s.response.content)
	return s.response
}

// Host markers in the run JSONL. They have the Kimi host's shape so the
// generic run-log scanners recognize them.
const (
	markerSession = "session"
	markerResult  = "result"
	markerError   = "error"
)

// mergeHostLine applies a host marker. terminal is true on the result
// marker; an error marker is the run's error.
func mergeHostLine(r *response, v any) (terminal bool, err error) {
	markerType, _ := getStr(v, "type")
	switch markerType {
	case markerSession:
		if id, ok := getStr(v, "session_id"); ok {
			r.sessionID = id
		}
	case markerResult:
		if id, ok := getStr(v, "session_id"); ok {
			r.sessionID = id
		}
		if usage, ok := get(v, "usage"); ok && isObject(usage) {
			r.usage = usageFromMSP(usage)
		}
		cancelled, _ := get(v, "cancelled")
		r.cancelled = cancelled == true
		return true, nil
	case markerError:
		raw, ok := get(v, "error")
		if !ok {
			return false, errors.New("Muse MSP host failed")
		}
		if message, ok := raw.(string); ok {
			return false, errors.New(message)
		}
		return false, errors.New(compact(raw))
	}
	return false, nil
}

const syntheticPlanToolID = "muse-plan"

// injectSyntheticPlan adds an ExitPlanMode tool call carrying the plan text,
// unless the reply is empty or already has a plan tool.
func injectSyntheticPlan(r *response) *model.ToolCall {
	if strings.TrimSpace(r.content) == "" {
		return nil
	}
	for _, tool := range r.toolCalls {
		if tool.Name == "ExitPlanMode" || tool.Name == "CodexPlan" {
			return nil
		}
	}
	input, _ := model.NewValue(map[string]any{"source": "muse", "plan": r.content})
	tool := model.ToolCall{ID: syntheticPlanToolID, Name: "ExitPlanMode", Input: input}
	r.blocks = append(r.blocks, model.ToolUseBlock(tool.ID))
	r.toolCalls = append(r.toolCalls, tool)
	return &tool
}

// finishResponse ends a turn that was not cancelled: in plan mode it adds
// the plan tool, then it emits chat:done.
func finishResponse(events backend.Events, executionMode string, r response) response {
	if r.cancelled {
		return r
	}
	waitingForPlan := executionMode == "plan"
	if waitingForPlan {
		if tool := injectSyntheticPlan(&r); tool != nil {
			events.ToolUse(tool.ID, tool.Name, tool.Input, "")
			events.ToolBlock(tool.ID)
		}
	}
	events.Done(waitingForPlan)
	return r
}

// parseLines folds run-log lines (server lines and host markers) into a
// response.
func parseLines(lines []string) (response, error) {
	parser := newStreamParser()
	var r response
	for _, line := range lines {
		v, ok := decodeLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		if _, err := mergeHostLine(&r, v); err != nil {
			return response{}, err
		}
		for _, item := range parser.parse(v) {
			r.apply(item)
		}
	}
	if r.usage == nil {
		r.usage = parser.usage
	}
	if r.sessionID == "" {
		r.sessionID = parser.sessionID
	}
	return r, nil
}

// parseRunToMessage rebuilds a run's assistant message from its run log.
// Rust: parse_muse_run_to_message.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	r, err := parseLines(lines)
	if err != nil {
		return model.ChatMessage{}, err
	}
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
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       strings.TrimSpace(r.content),
		Timestamp:     timestamp,
		ToolCalls:     r.toolCalls,
		ContentBlocks: r.blocks,
		Cancelled:     run.Cancelled || r.cancelled,
		Model:         run.Model,
		ExecutionMode: run.ExecutionMode,
		ThinkingLevel: run.ThinkingLevel,
		EffortLevel:   run.EffortLevel,
		Recovered:     run.Recovered,
		Usage:         usage,
	}, nil
}
